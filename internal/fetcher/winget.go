package fetcher

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/model"
	"softweb/internal/parser"
	"softweb/internal/pinyin"
	"softweb/internal/service"
)

type WingetFetcher struct {
	eb      bus.EventBus
	cfg     *config.Config
	db      *database.DB
	syncSvc *service.SyncService
	client  *http.Client
}

func NewWingetFetcher(eb bus.EventBus, cfg *config.Config, db *database.DB, syncSvc *service.SyncService) *WingetFetcher {
	f := &WingetFetcher{
		eb:      eb,
		cfg:     cfg,
		db:      db,
		syncSvc: syncSvc,
		client:  NewPooledHTTPClientFromConfig(60*time.Second, cfg),
	}

	if eb != nil {
		eb.Subscribe(bus.EventSyncStart, f.handleSyncStart)
	}

	return f
}

func (f *WingetFetcher) Name() string {
	return "winget"
}

// handleSyncStart 响应 EventSyncStart 事件
func (f *WingetFetcher) handleSyncStart(ctx context.Context, event bus.Event) error {
	if !f.cfg.Sources.Winget.Enabled {
		return nil
	}

	payload, ok := event.Payload.(*bus.SyncStartPayload)
	if !ok || payload == nil {
		return fmt.Errorf("invalid SyncStartPayload")
	}

	return f.Fetch(ctx, payload.BatchID, payload.TargetSoftwareIDs)
}

// Fetch 执行 Winget 元数据拉取与读取
func (f *WingetFetcher) Fetch(ctx context.Context, batchID string, targetIDs []string) error {
	// 1. 确定本次同步的目标软件清单 (前置过滤，严格隔离非 Winget 目标，避免误吞 360_soft/custom/qq_soft)
	wingetTargets := filterTargetsBySource(
		f.db,
		f.syncSvc,
		targetIDs,
		"winget",
		func(id string) bool {
			return strings.Contains(id, ".")
		},
		func(sub *model.SyncSubscription) bool {
			return sub.Source == "winget"
		},
	)
	if len(wingetTargets) == 0 {
		return nil
	}

	targets := wingetTargets
	isTargeted := len(targetIDs) > 0
	hasCloudAPI := f.cfg != nil && strings.TrimSpace(f.cfg.Sources.Winget.APIURL) != ""

	// 2. 仅在未配置云端 APIURL 且为全量巡检时，才触发本地 Git 仓更新；单包直通车或已配置云端 Gzip API 时直接复用索引
	if !isTargeted && !hasCloudAPI {
		_, _, err := f.updateGitRepo(ctx)
		if err != nil {
			log.Printf("[WingetFetcher] Git update warning: %v", err)
		}
	} else if isTargeted {
		log.Printf("[WingetFetcher] ⚡ [极速直通车] 针对指定软件 %v 触发下载，直接复用本地清单索引，0ms 跳过全局 Git 检查！", targetIDs)
	} else {
		log.Printf("[WingetFetcher] 已配置云端预聚合源 (api_url)，跳过全量 Git 仓拉取，直接读取本地索引/缓存元数据。")
	}

	log.Printf("[WingetFetcher] Starting fetch for %d targets in batch [%s]...", len(targets), batchID)

	// 3. 逐个读取目标软件的最新元数据
	for _, targetID := range targets {
		rawMeta, err := f.ReadSoftwareRawMeta(batchID, targetID)
		if err != nil && isTargeted {
			// 若指定单包在本地索引中确实缺失，按需触发一次 Git 兜底拉取
			log.Printf("[WingetFetcher] 软件 [%s] 本地清单未命中，正在执行按需 Git 兜底...", targetID)
			_, _, _ = f.updateGitRepo(ctx)
			rawMeta, err = f.ReadSoftwareRawMeta(batchID, targetID)
		}
		if err != nil {
			log.Printf("[WingetFetcher] Failed to read raw meta for [%s]: %v", targetID, err)
			f.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadFailed, &bus.DownloadFailedPayload{
				BatchID:    batchID,
				SoftwareID: targetID,
				Stage:      "fetch",
				ErrorMsg:   err.Error(),
				FailedAt:   time.Now(),
			}))
			continue
		}

		// 发布 EventRawMetaReady
		f.eb.Publish(ctx, bus.NewEvent(bus.EventRawMetaReady, rawMeta))
	}

	return nil
}

// getGitExecutable 智能探测可用的 Git 命令路径
// 优先寻找本地携带的便携式 MinGit (./tools/git/cmd/git.exe)，未找到再自动降级为系统环境变量中的 git
func getGitExecutable() string {
	// 1. 尝试从当前正在运行的 softweb.exe 所在目录探测
	if execPath, err := os.Executable(); err == nil {
		execDir := filepath.Dir(execPath)
		candidates := []string{
			filepath.Join(execDir, "tools", "git", "cmd", "git.exe"),
			filepath.Join(execDir, "tools", "git", "bin", "git.exe"),
			filepath.Join(execDir, "bin", "git", "cmd", "git.exe"),
			filepath.Join(execDir, "bin", "git", "bin", "git.exe"),
		}
		for _, cand := range candidates {
			if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
				return cand
			}
		}
	}

	// 2. 尝试从当前工作目录探测
	if wd, err := os.Getwd(); err == nil {
		candidates := []string{
			filepath.Join(wd, "tools", "git", "cmd", "git.exe"),
			filepath.Join(wd, "tools", "git", "bin", "git.exe"),
			filepath.Join(wd, "bin", "git", "cmd", "git.exe"),
			filepath.Join(wd, "bin", "git", "bin", "git.exe"),
		}
		for _, cand := range candidates {
			if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
				return cand
			}
		}
	}

	// 3. 自动探测系统环境变量 PATH 中的 git (跨平台自动支持 git / git.exe)
	if p, err := exec.LookPath("git"); err == nil && p != "" {
		return p
	}

	return "git"
}

func getGitCommit(ctx context.Context, gitExe, cacheDir, ref string) string {
	cmd := exec.CommandContext(ctx, gitExe, "-C", cacheDir, "rev-parse", ref)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func extractPkgIDFromManifestPath(relPath string) string {
	if !strings.HasSuffix(relPath, ".yaml") && !strings.HasSuffix(relPath, ".yml") {
		return ""
	}
	base := filepath.Base(relPath)
	if strings.HasPrefix(base, ".") {
		return ""
	}
	base = strings.TrimSuffix(base, ".yaml")
	base = strings.TrimSuffix(base, ".yml")
	if idx := strings.Index(base, ".installer"); idx != -1 {
		base = base[:idx]
	} else if idx := strings.Index(base, ".locale"); idx != -1 {
		base = base[:idx]
	}
	base = strings.TrimSpace(base)
	if !strings.Contains(base, ".") {
		return ""
	}
	return base
}

func getRemoteCommit(ctx context.Context, gitExe, cacheDir, repoURL string, proxy string) string {
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, gitExe, "-C", cacheDir, "ls-remote", "--heads", "origin", "master")
	if proxy != "" {
		cmd.Env = append(os.Environ(),
			fmt.Sprintf("HTTP_PROXY=%s", proxy),
			fmt.Sprintf("HTTPS_PROXY=%s", proxy),
			fmt.Sprintf("http_proxy=%s", proxy),
			fmt.Sprintf("https_proxy=%s", proxy),
		)
	}
	out, err := cmd.Output()
	if err != nil {
		// 回退使用直连 repoURL 探测
		cmd2 := exec.CommandContext(probeCtx, gitExe, "ls-remote", "--heads", repoURL, "master")
		if proxy != "" {
			cmd2.Env = cmd.Env
		}
		out2, err2 := cmd2.Output()
		if err2 != nil {
			return ""
		}
		out = out2
	}

	fields := strings.Fields(string(out))
	if len(fields) > 0 && len(fields[0]) == 40 {
		return fields[0]
	}
	return ""
}

// updateGitRepo 执行 Git 浅克隆或增量拉取，并返回更新前后的 Commit Hash
func (f *WingetFetcher) updateGitRepo(ctx context.Context) (string, string, error) {
	cacheDir := f.cfg.Sources.Winget.CacheDir
	repoURL := f.cfg.Sources.Winget.RepoURL
	if repoURL == "" {
		repoURL = "https://github.com/microsoft/winget-pkgs.git"
	}

	gitDir := filepath.Join(cacheDir, ".git")
	hasGit := false
	if fi, err := os.Stat(gitDir); err == nil && fi.IsDir() {
		hasGit = true
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()

	gitExe := getGitExecutable()

	var oldCommit, newCommit string
	if hasGit {
		oldCommit = getGitCommit(timeoutCtx, gitExe, cacheDir, "HEAD")
		if oldCommit != "" {
			LogProgress("📡 [WingetFetcher] 正在执行轻量级远端 Commit 探针探测微软官方仓库最新提交...")
			remoteCommit := getRemoteCommit(timeoutCtx, gitExe, cacheDir, repoURL, f.cfg.Sync.Proxy)
			if remoteCommit != "" && remoteCommit == oldCommit {
				shortHash := oldCommit
				if len(shortHash) > 8 {
					shortHash = shortHash[:8]
				}
				LogProgress("⚡ [WingetFetcher] 远端探针检测完毕：本地已是微软官方最新提交 [%s]，无需重复拉取！", shortHash)
				return oldCommit, oldCommit, nil
			}
			if remoteCommit != "" {
				oldShort := oldCommit
				if len(oldShort) > 8 {
					oldShort = oldShort[:8]
				}
				remShort := remoteCommit
				if len(remShort) > 8 {
					remShort = remShort[:8]
				}
				LogProgress("⏳ [WingetFetcher] 远端探针检测到微软官方有新提交 [%s -> %s]，正在高速同步...", oldShort, remShort)
			}
		}
	}

	if !hasGit {
		LogProgress(fmt.Sprintf("⏳ [WingetFetcher] 首次同步：正在通过 Git [%s] 浅克隆微软 winget-pkgs 官方仓库 (depth=1)...", filepath.Base(gitExe)))
		_ = os.MkdirAll(cacheDir, 0755)
		cmd := exec.CommandContext(timeoutCtx, gitExe, "clone", "--depth=1", repoURL, cacheDir)
		if f.cfg.Sync.Proxy != "" {
			cmd.Env = append(os.Environ(),
				fmt.Sprintf("HTTP_PROXY=%s", f.cfg.Sync.Proxy),
				fmt.Sprintf("HTTPS_PROXY=%s", f.cfg.Sync.Proxy),
				fmt.Sprintf("http_proxy=%s", f.cfg.Sync.Proxy),
				fmt.Sprintf("https_proxy=%s", f.cfg.Sync.Proxy),
			)
		}
		output, err := cmd.CombinedOutput()
		if err != nil {
			return "", "", fmt.Errorf("git clone failed: %v (output: %s)", err, string(output))
		}
		newCommit = getGitCommit(timeoutCtx, gitExe, cacheDir, "HEAD")
	} else {
		LogProgress("⏳ [WingetFetcher] 正在执行 Git 增量拉取微软官方仓库最新提交 (depth=1)...")
		fetchCmd := exec.CommandContext(timeoutCtx, gitExe, "-C", cacheDir, "fetch", "--no-tags", "--no-recurse-submodules", "--depth=1", "origin", "master")
		if f.cfg.Sync.Proxy != "" {
			fetchCmd.Env = append(os.Environ(),
				fmt.Sprintf("HTTP_PROXY=%s", f.cfg.Sync.Proxy),
				fmt.Sprintf("HTTPS_PROXY=%s", f.cfg.Sync.Proxy),
				fmt.Sprintf("http_proxy=%s", f.cfg.Sync.Proxy),
				fmt.Sprintf("https_proxy=%s", f.cfg.Sync.Proxy),
			)
		}
		if output, err := fetchCmd.CombinedOutput(); err != nil {
			log.Printf("[WingetFetcher] Git fetch warning: %v (output: %s)", err, string(output))
			manifestsDir := filepath.Join(cacheDir, "manifests")
			if fi, statErr := os.Stat(manifestsDir); statErr == nil && fi.IsDir() {
				LogProgress("⚠️ [WingetFetcher] Git 增量拉取网络受限，将继续基于本地已有清单库同步")
				return oldCommit, oldCommit, nil
			}
			return "", "", fmt.Errorf("git fetch failed and no local cache available: %w", err)
		}

		resetCmd := exec.CommandContext(timeoutCtx, gitExe, "-C", cacheDir, "reset", "--hard", "FETCH_HEAD")
		if output, err := resetCmd.CombinedOutput(); err != nil {
			log.Printf("[WingetFetcher] Git reset warning: %v (output: %s)", err, string(output))
		}
		newCommit = getGitCommit(timeoutCtx, gitExe, cacheDir, "HEAD")
	}

	LogProgress("✅ [WingetFetcher] 微软 winget-pkgs 官方清单库增量拉取成功！")
	return oldCommit, newCommit, nil
}

// LocatePackageDir 定位指定 softwareID 的本地目录
// 规则: Altova.Authentic.2025.Enterprise -> manifests/a/Altova/Authentic/2025/Enterprise
func (f *WingetFetcher) LocatePackageDir(softwareID string) (string, error) {
	cacheDir := f.cfg.Sources.Winget.CacheDir
	manifestsDir := filepath.Join(cacheDir, "manifests")

	softwareID = strings.TrimSpace(softwareID)
	if softwareID == "" || strings.HasPrefix(softwareID, ".") ||
		strings.Contains(softwareID, "..") || strings.ContainsAny(softwareID, `/\`) {
		return "", fmt.Errorf("invalid software_id: %s", softwareID)
	}

	parts := strings.Split(softwareID, ".")
	if len(parts) < 2 || len(parts[0]) == 0 {
		directPath := filepath.Join(manifestsDir, strings.ToLower(softwareID[:1]), softwareID)
		if !config.IsPathWithinBase(directPath, manifestsDir) {
			return "", fmt.Errorf("invalid software_id path: %s", softwareID)
		}
		if fi, err := os.Stat(directPath); err == nil && fi.IsDir() {
			return directPath, nil
		}
		return "", fmt.Errorf("invalid software_id format: %s", softwareID)
	}

	publisher := parts[0]
	firstChar := strings.ToLower(string(publisher[0]))
	appName := filepath.Join(parts[1:]...)

	targetPath := filepath.Join(manifestsDir, firstChar, publisher, appName)
	if !config.IsPathWithinBase(targetPath, manifestsDir) {
		return "", fmt.Errorf("invalid software_id path: %s", softwareID)
	}
	if fi, err := os.Stat(targetPath); err == nil && fi.IsDir() {
		return targetPath, nil
	}

	// 容错：有些包没有二级目录 (如 manifests/g/Git/Git)
	flatPath := filepath.Join(manifestsDir, firstChar, publisher, strings.Join(parts[1:], "."))
	if !config.IsPathWithinBase(flatPath, manifestsDir) {
		return "", fmt.Errorf("invalid software_id path: %s", softwareID)
	}
	if fi, err := os.Stat(flatPath); err == nil && fi.IsDir() {
		return flatPath, nil
	}

	return "", fmt.Errorf("package directory not found for ID [%s] at %s", softwareID, targetPath)
}

// ReadSoftwareRawMeta 读取指定软件的最新原始内容 (优先从 SQLite raw_meta 中读取，缺失时回退到本地目录)
func (f *WingetFetcher) ReadSoftwareRawMeta(batchID string, softwareID string) (*bus.RawMetaPayload, error) {
	// 1. 优先尝试从本地数据库中获取已缓存的原始元数据 (适用于方案 A 云端聚合源模式)
	if f.db != nil {
		var swName, bestVer, rawMetaJSON string
		err := f.db.QueryRow(`SELECT name, latest_version, raw_meta FROM tool_sync_catalog WHERE id = ? LIMIT 1`, softwareID).Scan(&swName, &bestVer, &rawMetaJSON)
		if err == nil && rawMetaJSON != "" {
			if swName == "" {
				swName = softwareID
			}
			return &bus.RawMetaPayload{
				BatchID:      batchID,
				Source:       "winget",
				SoftwareID:   softwareID,
				SoftwareName: swName,
				RawBytes:     []byte(rawMetaJSON),
				Format:       "json",
				MetaVersion:  bestVer,
				CreatedAt:    time.Now(),
			}, nil
		}
	}

	// 2. 本地 Git 模式回退：从 manifests 本地磁盘读取
	pkgDir, err := f.LocatePackageDir(softwareID)
	if err != nil {
		return nil, err
	}

	// 遍历查找最新版本目录
	entries, err := os.ReadDir(pkgDir)
	if err != nil {
		return nil, fmt.Errorf("failed to read package dir %s: %w", pkgDir, err)
	}

	var bestVersion string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		verName := entry.Name()
		if !parser.IsStableVersion(verName) {
			continue
		}
		if bestVersion == "" || parser.CompareVersions(verName, bestVersion) > 0 {
			bestVersion = verName
		}
	}

	if bestVersion == "" {
		// 如果没有找到带语义化过滤的稳定版，尝试取最后一个目录
		for i := len(entries) - 1; i >= 0; i-- {
			if entries[i].IsDir() {
				bestVersion = entries[i].Name()
				break
			}
		}
	}

	if bestVersion == "" {
		return nil, fmt.Errorf("no version directories found in %s", pkgDir)
	}

	versionDir := filepath.Join(pkgDir, bestVersion)
	verFiles, err := os.ReadDir(versionDir)
	if err != nil {
		return nil, fmt.Errorf("failed to read version dir %s: %w", versionDir, err)
	}

	// 合并读取该版本目录下的所有 YAML 文件
	var combinedBytes []byte
	for _, vf := range verFiles {
		if strings.HasSuffix(vf.Name(), ".yaml") || strings.HasSuffix(vf.Name(), ".yml") {
			content, err := os.ReadFile(filepath.Join(versionDir, vf.Name()))
			if err == nil {
				combinedBytes = append(combinedBytes, []byte("\n---\n")...)
				combinedBytes = append(combinedBytes, content...)
			}
		}
	}

	if len(combinedBytes) == 0 {
		return nil, fmt.Errorf("no yaml installer manifests found in %s", versionDir)
	}

	swName := softwareID
	if f.db != nil {
		_ = f.db.QueryRow(`SELECT name FROM tool_sync_catalog WHERE id = ? LIMIT 1`, softwareID).Scan(&swName)
	}
	if swName == "" {
		swName = softwareID
	}

	return &bus.RawMetaPayload{
		BatchID:      batchID,
		Source:       "winget",
		SoftwareID:   softwareID,
		SoftwareName: swName,
		RawBytes:     combinedBytes,
		Format:       "yaml",
		MetaVersion:  bestVersion,
		CreatedAt:    time.Now(),
	}, nil
}

type wingetPackageMeta struct {
	PackageIdentifier string   `yaml:"PackageIdentifier"`
	PackageName       string   `yaml:"PackageName"`
	Moniker           string   `yaml:"Moniker"`
	ShortDescription  string   `yaml:"ShortDescription"`
	Description       string   `yaml:"Description"`
	Publisher         string   `yaml:"Publisher"`
	Tags              []string `yaml:"Tags"`
}

type wingetPkgTarget struct {
	pkgID      string
	version    string
	versionDir string
}

// parsePackageManifestDir 精准解析单个软件版本目录下的多语言元数据
func parsePackageManifestDir(fullVerDir string, pkgID string, version string) *model.SyncCatalog {
	files, err := os.ReadDir(fullVerDir)
	if err != nil {
		return nil
	}

	var (
		name        string
		pub         string
		moniker     string
		desc        string
		tags        []string
		defaultLang string
	)

	var rootFile, zhFile, enFile, defaultLocaleFile string
	var otherLocaleFiles []string

	for _, f := range files {
		fn := f.Name()
		if !strings.HasSuffix(fn, ".yaml") && !strings.HasSuffix(fn, ".yml") {
			continue
		}
		if strings.Contains(fn, ".installer.") {
			continue
		}
		if strings.Contains(fn, ".locale.") {
			if strings.HasSuffix(fn, ".locale.zh-CN.yaml") || strings.HasSuffix(fn, ".locale.zh-Hans.yaml") {
				zhFile = fn
			} else if strings.HasSuffix(fn, ".locale.en-US.yaml") {
				enFile = fn
			} else {
				otherLocaleFiles = append(otherLocaleFiles, fn)
			}
		} else {
			rootFile = fn
		}
	}

	// 1. 读取根 Manifest (提取 DefaultLocale 及基础元数据)
	if rootFile != "" {
		if b, err := os.ReadFile(filepath.Join(fullVerDir, rootFile)); err == nil {
			var m struct {
				wingetPackageMeta `yaml:",inline"`
				DefaultLocale     string `yaml:"DefaultLocale"`
			}
			if err := yaml.Unmarshal(b, &m); err == nil {
				defaultLang = m.DefaultLocale
				if m.PackageName != "" {
					name = m.PackageName
				}
				if m.Publisher != "" {
					pub = m.Publisher
				}
				if m.Moniker != "" {
					moniker = m.Moniker
				}
				if m.ShortDescription != "" {
					desc = m.ShortDescription
				} else if m.Description != "" {
					desc = m.Description
				}
				if len(m.Tags) > 0 {
					tags = m.Tags
				}
			}
		}
	}

	// 2. 匹配 DefaultLocale 对应的官方语言包文件
	if defaultLang != "" {
		targetSuffix := fmt.Sprintf(".locale.%s.yaml", defaultLang)
		for _, lf := range append([]string{enFile, zhFile}, otherLocaleFiles...) {
			if lf != "" && strings.HasSuffix(lf, targetSuffix) {
				defaultLocaleFile = lf
				break
			}
		}
	}

	// 3. 读取 defaultLocale 语言包 (提取官方原生命名)
	if defaultLocaleFile != "" {
		if b, err := os.ReadFile(filepath.Join(fullVerDir, defaultLocaleFile)); err == nil {
			var m wingetPackageMeta
			if err := yaml.Unmarshal(b, &m); err == nil {
				if m.PackageName != "" {
					name = m.PackageName
				}
				if m.Publisher != "" {
					pub = m.Publisher
				}
				if m.Moniker != "" {
					moniker = m.Moniker
				}
				if m.ShortDescription != "" {
					desc = m.ShortDescription
				} else if m.Description != "" {
					desc = m.Description
				}
				if len(tags) == 0 && len(m.Tags) > 0 {
					tags = m.Tags
				}
			}
		}
	}

	// 4. 若名称或厂商仍为空，逐一遍历其他语言包进行补全
	if name == "" || pub == "" {
		for _, lf := range append([]string{enFile}, otherLocaleFiles...) {
			if lf == "" || lf == defaultLocaleFile {
				continue
			}
			if b, err := os.ReadFile(filepath.Join(fullVerDir, lf)); err == nil {
				var m wingetPackageMeta
				if err := yaml.Unmarshal(b, &m); err == nil {
					if name == "" && m.PackageName != "" {
						name = m.PackageName
					}
					if pub == "" && m.Publisher != "" {
						pub = m.Publisher
					}
					if moniker == "" && m.Moniker != "" {
						moniker = m.Moniker
					}
					if desc == "" {
						if m.ShortDescription != "" {
							desc = m.ShortDescription
						} else if m.Description != "" {
							desc = m.Description
						}
					}
					if len(tags) == 0 && len(m.Tags) > 0 {
						tags = m.Tags
					}
				}
			}
			if name != "" && pub != "" {
				break
			}
		}
	}

	// 5. 若有 en-US 语言包，优先补全标准英文名称和简介
	if enFile != "" && enFile != defaultLocaleFile {
		if b, err := os.ReadFile(filepath.Join(fullVerDir, enFile)); err == nil {
			var m wingetPackageMeta
			if err := yaml.Unmarshal(b, &m); err == nil {
				if name == "" && m.PackageName != "" {
					name = m.PackageName
				}
				if pub == "" && m.Publisher != "" {
					pub = m.Publisher
				}
				if moniker == "" && m.Moniker != "" {
					moniker = m.Moniker
				}
				if desc == "" {
					if m.ShortDescription != "" {
						desc = m.ShortDescription
					} else if m.Description != "" {
						desc = m.Description
					}
				}
			}
		}
	}

	// 6. 中文语言包最高优先级覆盖
	if zhFile != "" {
		if b, err := os.ReadFile(filepath.Join(fullVerDir, zhFile)); err == nil {
			var m wingetPackageMeta
			if err := yaml.Unmarshal(b, &m); err == nil {
				if m.PackageName != "" {
					name = m.PackageName
				}
				if m.Publisher != "" {
					pub = m.Publisher
				}
				if m.Moniker != "" {
					moniker = m.Moniker
				}
				if m.ShortDescription != "" {
					desc = m.ShortDescription
				} else if m.Description != "" {
					desc = m.Description
				}
				if len(m.Tags) > 0 {
					tags = append(tags, m.Tags...)
				}
			}
		}
	}

	// 兜底策略
	if name == "" {
		parts := strings.Split(pkgID, ".")
		name = parts[len(parts)-1]
	}
	if pub == "" {
		parts := strings.Split(pkgID, ".")
		pub = parts[0]
	}
	if desc == "" {
		desc = fmt.Sprintf("%s by %s (Winget Package)", name, pub)
	}

	return &model.SyncCatalog{
		ID:            pkgID,
		Name:          name,
		Publisher:     pub,
		LatestVersion: version,
		OS:            "Windows",
		Source:        "winget",
		Moniker:       moniker,
		Tags:          strings.Join(tags, ", "),
		Description:   desc,
	}
}

// syncCatalogFromCloudAPI 从云端静态 Gzip 聚合源拉取并极速导入大盘 (方案 A)
func (f *WingetFetcher) syncCatalogFromCloudAPI(ctx context.Context, apiURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "SoftWeb-Sync/2.0")

	resp, err := f.client.Do(req)
	if err != nil {
		return fmt.Errorf("http request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected http status: %s", resp.Status)
	}

	const maxCloudCatalogBytes = 256 << 20 // 256 MB decompression/read cap
	var reader io.Reader = io.LimitReader(resp.Body, maxCloudCatalogBytes)

	// 自动识别 Gzip 压缩流 (URL 以 .gz 结尾，或 Content-Encoding 为 gzip)
	if strings.HasSuffix(strings.ToLower(apiURL), ".gz") || resp.Header.Get("Content-Encoding") == "gzip" {
		gzReader, err := gzip.NewReader(io.LimitReader(resp.Body, maxCloudCatalogBytes))
		if err != nil {
			return fmt.Errorf("gzip reader error: %w", err)
		}
		defer gzReader.Close()
		reader = io.LimitReader(gzReader, maxCloudCatalogBytes)
	}

	LogProgress("⏳ [WingetFetcher] 正在解析云端 Winget 静态元数据包并批量入库...")

	type cloudPackageItem struct {
		ID            string                   `json:"package_identifier"`
		Name          string                   `json:"package_name"`
		Publisher     string                   `json:"publisher"`
		LatestVersion string                   `json:"package_version"`
		ShortDesc     string                   `json:"short_description,omitempty"`
		Description   string                   `json:"description,omitempty"`
		Homepage      string                   `json:"homepage,omitempty"`
		Moniker       string                   `json:"moniker,omitempty"`
		Tags          []string                 `json:"tags,omitempty"`
		Installers    []parser.WingetInstaller `json:"installers,omitempty"`
	}

	var items []cloudPackageItem
	decoder := json.NewDecoder(reader)
	if err := decoder.Decode(&items); err != nil {
		return fmt.Errorf("json decode failed: %w", err)
	}

	LogProgress("💾 [WingetFetcher] 成功从云端解析 %d 款有效官方软件包，正在批量同步至大盘数据库...", len(items))

	var catalogBatch []*model.SyncCatalog
	totalSaved := 0
	for _, item := range items {
		desc := item.ShortDesc
		if desc == "" {
			desc = item.Description
		}
		rawBytes, _ := json.Marshal(item)

		cat := &model.SyncCatalog{
			ID:            item.ID,
			Name:          item.Name,
			Publisher:     item.Publisher,
			LatestVersion: item.LatestVersion,
			OS:            "Windows",
			Source:        "winget",
			Description:   desc,
			Homepage:      item.Homepage,
			Moniker:       item.Moniker,
			Tags:          strings.Join(item.Tags, ", "),
			NormNames:     pinyin.GenerateIndex(item.Name),
			RawMeta:       string(rawBytes),
		}
		catalogBatch = append(catalogBatch, cat)

		if len(catalogBatch) >= 1000 {
			if f.syncSvc != nil {
				_ = f.syncSvc.SaveCatalogBatch(catalogBatch)
			}
			totalSaved += len(catalogBatch)
			catalogBatch = catalogBatch[:0]
		}
	}

	if len(catalogBatch) > 0 && f.syncSvc != nil {
		_ = f.syncSvc.SaveCatalogBatch(catalogBatch)
		totalSaved += len(catalogBatch)
	}

	LogProgress("✅ [WingetFetcher] 云端 Winget 大盘极速同步完成！共精准更新 %d 款软件包！", totalSaved)
	return nil
}

// SyncCatalog 基于 Git 提交 Diff 智能秒级增量同步，并在首次时执行多协程全量建库
func (f *WingetFetcher) SyncCatalog(ctx context.Context) error {
	// 0. 【方案 A 云端静态聚合源优先路径】
	if f.cfg.Sources.Winget.APIURL != "" {
		LogProgress("🚀 [WingetFetcher] 正在从云端静态聚合源 [%s] 拉取微软 Winget 全量大盘...", f.cfg.Sources.Winget.APIURL)
		if err := f.syncCatalogFromCloudAPI(ctx, f.cfg.Sources.Winget.APIURL); err == nil {
			return nil
		} else {
			LogProgress("⚠️ [WingetFetcher] 云端聚合源同步失败: %v，将尝试降级为本地 Git 模式", err)
		}
	}
	cacheDir := f.cfg.Sources.Winget.CacheDir

	// 1. 检查数据库中现有 Winget 大盘记录数
	var existingCount int
	if f.db != nil {
		_ = f.db.QueryRow(`SELECT COUNT(*) FROM tool_sync_catalog WHERE source = 'winget'`).Scan(&existingCount)
	}

	// 2. 增量拉取微软官方最新 Git 提交，并获取拉取前后的 Commit Hash
	oldCommit, newCommit, err := f.updateGitRepo(ctx)
	if err != nil {
		log.Printf("[WingetFetcher] Git update warning: %v", err)
	}

	manifestsDir := filepath.Join(cacheDir, "manifests")
	if _, err := os.Stat(manifestsDir); err != nil {
		return fmt.Errorf("winget manifests directory not found in %s: %w", cacheDir, err)
	}

	gitExe := getGitExecutable()

	// 3. 【极速路径 1】：若大盘已有数据且前后 Commit 一致，直接秒级完成
	if existingCount > 0 && oldCommit != "" && newCommit != "" && oldCommit == newCommit {
		shortHash := newCommit
		if len(shortHash) > 8 {
			shortHash = shortHash[:8]
		}
		LogProgress("⚡ [WingetFetcher] 本地 Git 仓库已是微软最新提交 [%s]，大盘无新增变动，秒级完成！", shortHash)
		return nil
	}

	// 4. 【极速路径 2】：若大盘已有数据且前后 Commit 不同，通过 git diff 精准秒级更新变动软件
	if existingCount > 0 && oldCommit != "" && newCommit != "" && oldCommit != newCommit {
		diffCmd := exec.CommandContext(ctx, gitExe, "-C", cacheDir, "diff", "--name-only", oldCommit, newCommit, "--", "manifests")
		diffOutput, diffErr := diffCmd.Output()
		if diffErr == nil {
			changedPkgMap := make(map[string]bool)
			scanner := bufio.NewScanner(strings.NewReader(string(diffOutput)))
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == "" {
					continue
				}
				pkgID := extractPkgIDFromManifestPath(line)
				if pkgID != "" {
					changedPkgMap[pkgID] = true
				}
			}

			if len(changedPkgMap) == 0 {
				LogProgress("⚡ [WingetFetcher] Git 增量拉取完成，无 manifests 清单变动，秒级完成！")
				return nil
			}

			oldShort := oldCommit
			if len(oldShort) > 8 {
				oldShort = oldShort[:8]
			}
			newShort := newCommit
			if len(newShort) > 8 {
				newShort = newShort[:8]
			}
			LogProgress("⚡ [WingetFetcher] 检测到 Git 提交变动 [%s -> %s]，本次仅需精准增量更新 %d 款软件包！", oldShort, newShort, len(changedPkgMap))

			pkgList := make([]string, 0, len(changedPkgMap))
			for pkgID := range changedPkgMap {
				pkgList = append(pkgList, pkgID)
			}

			// 16 协程并发解析变动软件，告别单线程卡顿
			workers := 16
			if len(pkgList) < workers {
				workers = len(pkgList)
			}
			if workers <= 0 {
				workers = 1
			}

			pkgChan := make(chan string, len(pkgList))
			catChan := make(chan *model.SyncCatalog, len(pkgList))
			var wg sync.WaitGroup

			var processedCount int64
			totalCount := int64(len(pkgList))

			for i := 0; i < workers; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for pkgID := range pkgChan {
						pkgDir, err := f.LocatePackageDir(pkgID)
						if err == nil {
							entries, err := os.ReadDir(pkgDir)
							if err == nil {
								var bestVersion string
								for _, entry := range entries {
									if !entry.IsDir() {
										continue
									}
									verName := entry.Name()
									if !parser.IsStableVersion(verName) {
										continue
									}
									if bestVersion == "" || parser.CompareVersions(verName, bestVersion) > 0 {
										bestVersion = verName
									}
								}
								if bestVersion == "" && len(entries) > 0 {
									for idx := len(entries) - 1; idx >= 0; idx-- {
										if entries[idx].IsDir() {
											bestVersion = entries[idx].Name()
											break
										}
									}
								}
								if bestVersion != "" {
									cat := parsePackageManifestDir(filepath.Join(pkgDir, bestVersion), pkgID, bestVersion)
									if cat != nil {
										catChan <- cat
									}
								}
							}
						}
						c := atomic.AddInt64(&processedCount, 1)
						if c%500 == 0 || c == totalCount {
							pct := float64(c) / float64(totalCount) * 100
							LogProgress("⚙️ [WingetFetcher] 增量解析进度: %d / %d (%.1f%%)...", c, totalCount, pct)
						}
					}
				}()
			}

			for _, id := range pkgList {
				pkgChan <- id
			}
			close(pkgChan)

			go func() {
				wg.Wait()
				close(catChan)
			}()

			var changedCatalogs []*model.SyncCatalog
			for cat := range catChan {
				changedCatalogs = append(changedCatalogs, cat)
			}

			if len(changedCatalogs) > 0 && f.syncSvc != nil {
				_ = f.syncSvc.SaveCatalogBatch(changedCatalogs)
			}

			LogProgress("✅ [WingetFetcher] 极速增量同步完成，精准更新了 %d 款软件包元数据！", len(changedCatalogs))
			return nil
		}
	}

	// 5. 【全量初始化路径】：首次建库或大盘为空时执行全量多协程索引
	LogProgress("📂 [WingetFetcher] 首次同步大盘：正在通过 Git 索引秒级扫描全量 manifests 清单树...")

	cmd := exec.CommandContext(ctx, gitExe, "-C", cacheDir, "ls-files", "manifests")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to open git ls-files stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start git ls-files: %w", err)
	}

	pkgMap := make(map[string]wingetPkgTarget)
	scanner := bufio.NewScanner(stdout)
	buf := make([]byte, 1024*1024)
	scanner.Buffer(buf, 10*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		// 筛选根 Manifest 文件: *.yaml 且不包含 .installer. 和 .locale.
		if strings.HasSuffix(line, ".yaml") && !strings.Contains(line, ".installer.") && !strings.Contains(line, ".locale.") {
			base := filepath.Base(line)
			pkgID := strings.TrimSuffix(base, ".yaml")
			verDir := filepath.Dir(line)
			ver := filepath.Base(verDir)

			existing, exists := pkgMap[pkgID]
			if !exists {
				pkgMap[pkgID] = wingetPkgTarget{
					pkgID:      pkgID,
					version:    ver,
					versionDir: verDir,
				}
			} else {
				if parser.IsStableVersion(ver) && (!parser.IsStableVersion(existing.version) || parser.CompareVersions(ver, existing.version) > 0) {
					pkgMap[pkgID] = wingetPkgTarget{
						pkgID:      pkgID,
						version:    ver,
						versionDir: verDir,
					}
				}
			}
		}
	}
	_ = cmd.Wait()

	targets := make([]wingetPkgTarget, 0, len(pkgMap))
	for _, t := range pkgMap {
		targets = append(targets, t)
	}

	LogProgress("💾 [WingetFetcher] 成功定位 %d 款有效官方软件包，正在多协程并行提取完整官方名称与元数据...", len(targets))

	// 并发多语言回退解析各软件包最新版本清单 (32 协程加速)
	targetChan := make(chan wingetPkgTarget, 2000)
	catalogChan := make(chan *model.SyncCatalog, 2000)
	var wg sync.WaitGroup
	workers := 32

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range targetChan {
				fullVerDir := filepath.Join(cacheDir, t.versionDir)
				cat := parsePackageManifestDir(fullVerDir, t.pkgID, t.version)
				if cat != nil {
					catalogChan <- cat
				}
			}
		}()
	}

	go func() {
		for _, t := range targets {
			targetChan <- t
		}
		close(targetChan)
	}()

	go func() {
		wg.Wait()
		close(catalogChan)
	}()

	var catalogBatch []*model.SyncCatalog
	totalSaved := 0
	for item := range catalogChan {
		catalogBatch = append(catalogBatch, item)
		if len(catalogBatch) >= 1000 {
			if f.syncSvc != nil {
				_ = f.syncSvc.SaveCatalogBatch(catalogBatch)
			}
			totalSaved += len(catalogBatch)
			LogProgress("💾 [WingetFetcher] 已批量写入大盘 %d / %d 款软件包...", totalSaved, len(targets))
			catalogBatch = catalogBatch[:0]
		}
	}

	if len(catalogBatch) > 0 && f.syncSvc != nil {
		_ = f.syncSvc.SaveCatalogBatch(catalogBatch)
		totalSaved += len(catalogBatch)
	}

	LogProgress("✅ [WingetFetcher] 成功将 %d 款 Winget 官方软件包精准同步写入大盘！", totalSaved)
	return nil
}
