package fetcher

import (
	"path/filepath"
	"testing"

	"softweb/internal/config"
	"softweb/internal/database"
)

func TestDedupeCatalogCandidates_QQSoftWeComAndTies(t *testing.T) {
	candidates := []catalogDedupeCandidate{
		// 企业微信: 5.0 应胜出，淘汰两条 3.0 渠道旧版
		{ID: "qqsoft.26532", Name: "企业微信", Version: "3.0", SizeStr: "290.82 MB", Categories: []string{"办公"}},
		{ID: "qqsoft.22554", Name: "企业微信", Version: "5.0", SizeStr: "653.11 MB", Categories: []string{"腾讯专区", "办公"}},
		{ID: "qqsoft.26455", Name: "企业微信", Version: "3.0", SizeStr: "279.99 MB", Categories: []string{"办公"}},

		// QQ浏览器: 同版本 22.6 下优先腾讯专区 -> 多分类 -> 大包 -> 更小经典 ID
		{ID: "qqsoft.45592", Name: "QQ浏览器", Version: "22.6", SizeStr: "337.14 MB", Categories: []string{"浏览器"}},
		{ID: "qqsoft.570049", Name: "QQ浏览器", Version: "22.6", SizeStr: "337.14 MB", Categories: []string{"腾讯专区", "浏览器"}},
		{ID: "qqsoft.24345", Name: "QQ浏览器", Version: "22.6", SizeStr: "337.14 MB", Categories: []string{"腾讯专区", "浏览器"}},
		{ID: "qqsoft.351", Name: "QQ浏览器", Version: "22.6", SizeStr: "325.57 MB", Categories: []string{"浏览器"}},

		// 搜狗拼音输入法: 版本/分类/体积全相同时，更小的经典 ID (200) 胜出
		{ID: "qqsoft.12489", Name: "搜狗拼音输入法", Version: "16.11", SizeStr: "214.38 MB", Categories: []string{"输入法"}},
		{ID: "qqsoft.200", Name: "搜狗拼音输入法", Version: "16.11", SizeStr: "214.38 MB", Categories: []string{"输入法"}},
	}

	keep, drop := dedupeCatalogCandidates(candidates, nil)

	wantKeep := []string{"qqsoft.22554", "qqsoft.24345", "qqsoft.200"}
	for _, id := range wantKeep {
		if !keep[id] {
			t.Fatalf("expected %s to be kept, keep=%v", id, keep)
		}
	}
	if len(keep) != len(wantKeep) {
		t.Fatalf("expected exactly %d kept entries, got %d (%v)", len(wantKeep), len(keep), keep)
	}
	if len(drop) != len(candidates)-len(wantKeep) {
		t.Fatalf("expected %d dropped entries, got %d (%v)", len(candidates)-len(wantKeep), len(drop), drop)
	}
}

func TestDedupeCatalogCandidates_Soft360PlaceholderAndSize(t *testing.T) {
	candidates := []catalogDedupeCandidate{
		// 具体版本号应优于占位符 "最新版"
		{ID: "360soft.600001", Name: "测试工具", Version: "最新版", SizeStr: "120.00 MB", Categories: []string{"系统工具"}},
		{ID: "360soft.600099", Name: "测试工具", Version: "4.2.1", SizeStr: "95.00 MB", Categories: []string{"系统工具"}},

		// 同为 "最新版" 时，完整大包 (80 MB) 应优于在线小引导包 (21 MB)
		{ID: "360soft.2000003989", Name: "雷电云手机", Version: "最新版", SizeStr: "21.00 MB", Categories: []string{"手机数码"}},
		{ID: "360soft.600001093", Name: "雷电云手机", Version: "最新版", SizeStr: "80.00 MB", Categories: []string{"手机数码"}},
	}

	keep, _ := dedupeCatalogCandidates(candidates, nil)
	if !keep["360soft.600099"] || keep["360soft.600001"] {
		t.Fatalf("expected concrete version 360soft.600099 to win over placeholder, keep=%v", keep)
	}
	if !keep["360soft.600001093"] || keep["360soft.2000003989"] {
		t.Fatalf("expected larger installer 360soft.600001093 to win over small stub, keep=%v", keep)
	}
}

func TestCleanupDuplicateCatalogEntries_ProtectsSubscriptionsAndSyncsFTS(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Storage.RootDir = tmpDir
	cfg.Storage.DBPath = filepath.Join(tmpDir, "test_dedupe.db")

	db, err := database.InitDB(cfg)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	insertCatalog := func(id, name, ver, source, tags, rawMeta string) {
		t.Helper()
		_, err := db.Exec(`
			INSERT INTO tool_sync_catalog (
				id, name, publisher, latest_version, os, source, description, homepage, icon_url, tags, norm_names, raw_meta
			) VALUES (?, ?, 'pub', ?, 'windows', ?, 'desc', '', '', ?, ?, ?)
		`, id, name, ver, source, tags, name, rawMeta)
		if err != nil {
			t.Fatalf("insert catalog %s failed: %v", id, err)
		}
		_, err = db.Exec(`INSERT INTO tool_sync_catalog_fts (id, name, pinyin_initials, pinyin_full) VALUES (?, ?, ?, ?)`,
			id, name, name, name)
		if err != nil {
			t.Fatalf("insert fts %s failed: %v", id, err)
		}
	}

	// 插入 3 条 qq_soft 企业微信（其中 qqsoft.26455 已被订阅）
	insertCatalog("qqsoft.22554", "企业微信", "5.0", "qq_soft", "腾讯专区, 办公", `{"size":"653.11 MB"}`)
	insertCatalog("qqsoft.26455", "企业微信", "3.0", "qq_soft", "办公", `{"size":"279.99 MB"}`)
	insertCatalog("qqsoft.26532", "企业微信", "3.0", "qq_soft", "办公", `{"size":"290.82 MB"}`)

	// 插入 2 条同名 winget 记录以验证不受国内源去重影响
	insertCatalog("Tencent.WeCom", "企业微信", "5.0.0", "winget", "office", `{}`)
	insertCatalog("Tencent.WeCom.Beta", "企业微信", "4.9.0", "winget", "office", `{}`)

	if _, err := db.Exec(`INSERT INTO tool_sync_subscription (software_id, enabled, category_id) VALUES ('qqsoft.26455', 1, 1)`); err != nil {
		t.Fatalf("insert subscription failed: %v", err)
	}

	deleted, err := CleanupDuplicateCatalogEntries(db, "qq_soft")
	if err != nil {
		t.Fatalf("CleanupDuplicateCatalogEntries(qq_soft) failed: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("expected 1 unsubscribed duplicate deleted, got %d", deleted)
	}

	existsIn := func(table, id string) bool {
		var cnt int
		_ = db.QueryRow("SELECT COUNT(*) FROM "+table+" WHERE id = ?", id).Scan(&cnt)
		return cnt > 0
	}

	if !existsIn("tool_sync_catalog", "qqsoft.22554") {
		t.Fatalf("expected winner qqsoft.22554 to remain in tool_sync_catalog")
	}
	if !existsIn("tool_sync_catalog", "qqsoft.26455") {
		t.Fatalf("expected subscribed qqsoft.26455 to be protected in tool_sync_catalog")
	}
	if existsIn("tool_sync_catalog", "qqsoft.26532") {
		t.Fatalf("expected unsubscribed duplicate qqsoft.26532 to be deleted from tool_sync_catalog")
	}
	if existsIn("tool_sync_catalog_fts", "qqsoft.26532") {
		t.Fatalf("expected unsubscribed duplicate qqsoft.26532 to be deleted from tool_sync_catalog_fts")
	}

	var subCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tool_sync_subscription WHERE software_id = 'qqsoft.26455'`).Scan(&subCount); err != nil || subCount != 1 {
		t.Fatalf("expected subscription for qqsoft.26455 to remain intact, count=%d err=%v", subCount, err)
	}

	// 非国内源 (winget) 必须保持原样不误删
	wingetDeleted, err := CleanupDuplicateCatalogEntries(db, "winget")
	if err != nil || wingetDeleted != 0 {
		t.Fatalf("expected winget cleanup to be a no-op, deleted=%d err=%v", wingetDeleted, err)
	}
	if !existsIn("tool_sync_catalog", "Tencent.WeCom") || !existsIn("tool_sync_catalog", "Tencent.WeCom.Beta") {
		t.Fatalf("expected winget rows to remain untouched")
	}
}

func TestCleanupDisabledBrewCatalogEntries_ProtectsSubscriptionsAndSyncsFTS(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Storage.RootDir = tmpDir
	cfg.Storage.DBPath = filepath.Join(tmpDir, "test_disabled_brew.db")

	db, err := database.InitDB(cfg)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	insertBrew := func(id, name, rawMeta string) {
		t.Helper()
		_, err := db.Exec(`
			INSERT INTO tool_sync_catalog (
				id, name, publisher, latest_version, os, source, description, homepage, icon_url, tags, norm_names, raw_meta
			) VALUES (?, ?, 'Homebrew', '1.0.0', 'macOS', 'brew_cask', 'desc', '', '', '', ?, ?)
		`, id, name, name, rawMeta)
		if err != nil {
			t.Fatalf("insert brew %s failed: %v", id, err)
		}
		_, err = db.Exec(`INSERT INTO tool_sync_catalog_fts (id, name, pinyin_initials, pinyin_full) VALUES (?, ?, ?, ?)`,
			id, name, name, name)
		if err != nil {
			t.Fatalf("insert fts %s failed: %v", id, err)
		}
	}

	insertBrew("dotnet-reactor", ".NET Reactor", `{"token":"dotnet-reactor","disabled":true}`)
	insertBrew("old-legacy-app", "Old Legacy App", `{}`)
	insertBrew("subscribed-disabled", "Subscribed Disabled", `{"token":"subscribed-disabled","disabled":true}`)
	insertBrew("active-app", "Active App", `{"token":"active-app","disabled":false}`)

	if _, err := db.Exec(`INSERT INTO tool_sync_subscription (software_id, enabled, category_id) VALUES ('subscribed-disabled', 1, 1)`); err != nil {
		t.Fatalf("insert subscription failed: %v", err)
	}

	deleted, err := CleanupDisabledBrewCatalogEntries(db, []string{"old-legacy-app", "subscribed-disabled"})
	if err != nil {
		t.Fatalf("CleanupDisabledBrewCatalogEntries failed: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("expected 2 unsubscribed disabled casks deleted, got %d", deleted)
	}

	existsIn := func(table, id string) bool {
		var cnt int
		_ = db.QueryRow("SELECT COUNT(*) FROM "+table+" WHERE id = ?", id).Scan(&cnt)
		return cnt > 0
	}

	if existsIn("tool_sync_catalog", "dotnet-reactor") || existsIn("tool_sync_catalog_fts", "dotnet-reactor") {
		t.Fatalf("expected disabled dotnet-reactor removed from catalog and fts")
	}
	if existsIn("tool_sync_catalog", "old-legacy-app") || existsIn("tool_sync_catalog_fts", "old-legacy-app") {
		t.Fatalf("expected disabled old-legacy-app removed from catalog and fts")
	}
	if !existsIn("tool_sync_catalog", "subscribed-disabled") {
		t.Fatalf("expected subscribed disabled cask to be protected")
	}
	if !existsIn("tool_sync_catalog", "active-app") {
		t.Fatalf("expected active brew cask to remain")
	}
}

