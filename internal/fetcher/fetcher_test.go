package fetcher

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/model"
	"softweb/internal/service"
)

func setupFetcherTestEnv(t *testing.T) (*database.DB, *config.Config, *service.SyncService) {
	t.Helper()
	tmpDir := t.TempDir()
	cfg := &config.Config{
		Storage: config.StorageConfig{
			DBPath: filepath.Join(tmpDir, "test.db"),
		},
		Sources: config.SourcesConfig{
			Winget: config.WingetSourceConfig{
				APIURL:   "https://example.invalid/winget.json.gz",
				RepoURL:  "https://127.0.0.1:1/unreachable-repo.git",
				CacheDir: filepath.Join(tmpDir, "winget-cache"),
			},
			BrewCask: config.BrewCaskSourceConfig{
				APIURL: "https://127.0.0.1:1/cask.json",
			},
		},
	}
	db, err := database.InitDB(cfg)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	syncSvc := service.NewSyncService(db, nil, nil, cfg)
	return db, cfg, syncSvc
}

func seedCatalogAndSub(t *testing.T, db *database.DB, id, name, osName, source, rawMeta string, subscribe bool) {
	t.Helper()
	if _, err := db.Exec(`
		INSERT INTO tool_sync_catalog (id, name, publisher, latest_version, os, source, raw_meta)
		VALUES (?, ?, 'TestPub', '1.0.0', ?, ?, ?)
	`, id, name, osName, source, rawMeta); err != nil {
		t.Fatalf("insert catalog %s failed: %v", id, err)
	}
	if subscribe {
		if _, err := db.Exec(`
			INSERT INTO tool_sync_subscription (software_id, enabled, category_id, keep_versions)
			VALUES (?, 1, 1, 3)
		`, id); err != nil {
			t.Fatalf("insert subscription %s failed: %v", id, err)
		}
	}
}

func TestFilterTargetsBySource_StrictIsolation(t *testing.T) {
	db, _, syncSvc := setupFetcherTestEnv(t)

	seedCatalogAndSub(t, db, "Microsoft.PowerToys", "PowerToys", "Windows", "winget", "", true)
	seedCatalogAndSub(t, db, "360soft.10001", "WeChat360", "Windows", "360_soft", "", true)
	seedCatalogAndSub(t, db, "qqsoft.10002", "QQApp", "Windows", "qq_soft", "", true)
	seedCatalogAndSub(t, db, "10003", "NumericQQ", "Windows", "qq_soft", "", true)
	seedCatalogAndSub(t, db, "custom.app", "LegacyCustom", "Windows", "custom", "", true)
	seedCatalogAndSub(t, db, "google-chrome", "Chrome", "macOS", "brew_cask", "", true)
	seedCatalogAndSub(t, db, "legacy-mac", "LegacyMac", "macOS", "", "", true)

	// 1. 订阅模式：Winget 仅允许 source == "winget"
	wingetSubs := filterTargetsBySource(db, syncSvc, nil, "winget",
		func(id string) bool { return strings.Contains(id, ".") },
		func(sub *model.SyncSubscription) bool { return sub.Source == "winget" },
	)
	if len(wingetSubs) != 1 || wingetSubs[0] != "Microsoft.PowerToys" {
		t.Fatalf("winget subscription filter leaked unexpected targets: got %v, want [Microsoft.PowerToys]", wingetSubs)
	}

	// 2. 订阅模式：BrewCask 仅允许 brew_cask 或 source 为空的 macOS 历史记录
	brewSubs := filterTargetsBySource(db, syncSvc, nil, "brew_cask", nil,
		func(sub *model.SyncSubscription) bool {
			return sub.Source == "brew_cask" || (sub.Source == "" && sub.OS == "macOS")
		},
	)
	if len(brewSubs) != 2 {
		t.Fatalf("brew_cask subscription filter mismatch: got %v, want 2 items", brewSubs)
	}
	brewMap := map[string]bool{}
	for _, id := range brewSubs {
		brewMap[id] = true
	}
	if !brewMap["google-chrome"] || !brewMap["legacy-mac"] {
		t.Fatalf("brew_cask subscription filter unexpected items: %v", brewSubs)
	}

	// 3. 定向模式：跳过 qqsoft. / 360soft. / 纯数字，按目录 source 隔离
	inputIDs := []string{"Microsoft.PowerToys", "360soft.10001", "qqsoft.10002", "10003", "Unseeded.WingetPkg", "google-chrome"}
	wingetTargeted := filterTargetsBySource(db, syncSvc, inputIDs, "winget",
		func(id string) bool { return strings.Contains(id, ".") },
		func(sub *model.SyncSubscription) bool { return sub.Source == "winget" },
	)
	if len(wingetTargeted) != 2 || wingetTargeted[0] != "Microsoft.PowerToys" || wingetTargeted[1] != "Unseeded.WingetPkg" {
		t.Fatalf("winget targeted filter mismatch: got %v", wingetTargeted)
	}

	brewTargeted := filterTargetsBySource(db, syncSvc, inputIDs, "brew_cask", nil, nil)
	if len(brewTargeted) != 1 || brewTargeted[0] != "google-chrome" {
		t.Fatalf("brew_cask targeted filter mismatch: got %v", brewTargeted)
	}

	// 4. db == nil 时安全跳过 360soft./qqsoft./数字且不 panic
	nilDBTargeted := filterTargetsBySource(nil, nil, []string{"360soft.10001", "qqsoft.10002", "12345", "Microsoft.Edge"}, "winget",
		func(id string) bool { return strings.Contains(id, ".") },
		nil,
	)
	if len(nilDBTargeted) != 1 || nilDBTargeted[0] != "Microsoft.Edge" {
		t.Fatalf("nil-db targeted filter mismatch: got %v", nilDBTargeted)
	}
}

func TestWingetFetcher_SkipsGitWhenCloudAPIAndIsolatesSources(t *testing.T) {
	db, cfg, syncSvc := setupFetcherTestEnv(t)
	eb := bus.NewEventBus(4)
	defer eb.Close()

	// 仅订阅 360_soft (Windows) 与 winget (Windows)，验证：
	// 1) 不会触碰 CacheDir 执行 git clone
	// 2) 只为 winget 发布 EventRawMetaReady，不会把 360soft.* 当作 winget
	wingetRawYAML := "PackageIdentifier: Microsoft.PowerToys\nPackageVersion: 0.80.0\nPackageName: PowerToys\nInstallers:\n- Architecture: x64\n  InstallerType: exe\n  InstallerUrl: https://example.invalid/pt.exe\n"
	seedCatalogAndSub(t, db, "360soft.9999", "360SoftPkg", "Windows", "360_soft", "", true)
	seedCatalogAndSub(t, db, "Microsoft.PowerToys", "PowerToys", "Windows", "winget", wingetRawYAML, true)

	var mu sync.Mutex
	var readyIDs []string
	var metaFailed int
	eb.Subscribe(bus.EventRawMetaReady, func(ctx context.Context, event bus.Event) error {
		mu.Lock()
		defer mu.Unlock()
		if meta, ok := event.Payload.(*bus.RawMetaPayload); ok {
			readyIDs = append(readyIDs, meta.SoftwareID)
		}
		return nil
	})
	eb.Subscribe(bus.EventMetaRefreshFailed, func(ctx context.Context, event bus.Event) error {
		mu.Lock()
		defer mu.Unlock()
		metaFailed++
		return nil
	})

	wf := NewWingetFetcher(eb, cfg, db, syncSvc)
	if err := wf.Fetch(context.Background(), "batch-test", nil); err != nil {
		t.Fatalf("WingetFetcher.Fetch failed: %v", err)
	}

	if _, err := os.Stat(cfg.Sources.Winget.CacheDir); !os.IsNotExist(err) {
		t.Fatalf("expected git cache dir %s not to be created when APIURL is set", cfg.Sources.Winget.CacheDir)
	}
	if metaFailed != 0 {
		t.Fatalf("expected 0 EventMetaRefreshFailed events, got %d", metaFailed)
	}
	if len(readyIDs) != 1 || readyIDs[0] != "Microsoft.PowerToys" {
		t.Fatalf("expected only Microsoft.PowerToys EventRawMetaReady, got %v", readyIDs)
	}
}

func TestBrewCaskFetcher_SkipsNonBrewTargetsWithoutNetwork(t *testing.T) {
	db, cfg, syncSvc := setupFetcherTestEnv(t)
	eb := bus.NewEventBus(4)
	defer eb.Close()

	seedCatalogAndSub(t, db, "360soft.8888", "Win360", "Windows", "360_soft", "", true)
	seedCatalogAndSub(t, db, "qqsoft.7777", "WinQQ", "Windows", "qq_soft", "", true)

	bf := NewBrewCaskFetcher(eb, cfg, db, syncSvc)
	// 若成功过滤，应直接返回 nil 且不请求 127.0.0.1:1/cask.json
	if err := bf.Fetch(context.Background(), "batch-brew-skip", []string{"360soft.8888", "qqsoft.7777", "99999"}); err != nil {
		t.Fatalf("expected nil when no brew_cask targets match, got: %v", err)
	}
	if err := bf.Fetch(context.Background(), "batch-brew-subs", nil); err != nil {
		t.Fatalf("expected nil when no brew_cask subscriptions exist, got: %v", err)
	}
}

func TestSoft360_Parse360DetailHTML_SupportsNewAndOldTemplatesAndURLFallback(t *testing.T) {
	newHeroHTML := `
		<h1 class="bk-hero-title">微信</h1>
		<div class="bk-hero-meta">
			<div class="bk-hero-meta-item">
				<div class="bk-hero-meta-value">4.2.1.52</div>
				<div class="bk-hero-meta-label">版本</div>
			</div>
			<div class="bk-hero-meta-item">
				<div class="bk-hero-meta-value">247.04 MB</div>
				<div class="bk-hero-meta-label">大小</div>
			</div>
			<div class="bk-hero-meta-item">
				<div class="bk-hero-meta-value">Windows 7/8/8.1/10/11（32/64位）</div>
				<div class="bk-hero-meta-label">系统</div>
			</div>
		</div>
	`
	ver, _, plat, name := parse360DetailHTML(newHeroHTML, "https://example.invalid/WeChatWin.exe")
	if ver != "4.2.1.52" || name != "微信" || !strings.Contains(plat, "32/64位") {
		t.Fatalf("unexpected new template parse result: ver=%q name=%q plat=%q", ver, name, plat)
	}

	legacyHTML := `
		<h1 class="soft-name" style="margin: 0;">SSA KeyLogger Clean</h1>
		<div class="detail-type">
			<span class="type-name">版本</span>
			<span class="type-info">1.1.0.1</span>
		</div>
		<div class="detail-type">
			<span class="type-name">平台</span>
			<span class="type-info">Win7/Win10</span>
		</div>
	`
	ver, _, plat, name = parse360DetailHTML(legacyHTML, "")
	if ver != "1.1.0.1" || name != "SSA KeyLogger Clean" || plat != "Win7/Win10" {
		t.Fatalf("unexpected legacy template parse result: ver=%q name=%q plat=%q", ver, name, plat)
	}

	// 页面版本是占位符或缺失时，从下载文件名提取版本（且不误抓 8 位日期目录）
	placeholderHTML := `<div class="bk-hero-meta-value">最新版</div><div class="bk-hero-meta-label">版本</div>`
	ver, _, _, _ = parse360DetailHTML(placeholderHTML, "https://assets.example.com/20260924/cgmz_3.1.4_x64.zip?sign=abc")
	if ver != "3.1.4" {
		t.Fatalf("expected URL fallback version 3.1.4, got %q", ver)
	}
}

func TestChoosePreferableVersion_PreservesLongVersions(t *testing.T) {
	cases := []struct {
		existing string
		incoming string
		want     string
	}{
		{"12.1.0.28043", "12.1", "12.1.0.28043"},
		{"1.0.0.0", "1.0", "1.0.0.0"},
		{"12.1.0.28043", "13.0", "13.0"},
		{"12.1", "12.1.0.28043", "12.1.0.28043"},
		{"最新版", "4.2.1.52", "4.2.1.52"},
		{"4.2.1.52", "最新版", "4.2.1.52"},
	}
	for _, tc := range cases {
		if got := choosePreferableVersion(tc.existing, tc.incoming); got != tc.want {
			t.Fatalf("choosePreferableVersion(%q, %q) = %q, want %q", tc.existing, tc.incoming, got, tc.want)
		}
	}
}


