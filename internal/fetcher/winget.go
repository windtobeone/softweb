package fetcher

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/model"
	"softweb/internal/parser"
	"softweb/internal/service"
)

type WingetFetcher struct {
	eb      bus.EventBus
	cfg     *config.Config
	db      *database.DB
	syncSvc *service.SyncService
}

func NewWingetFetcher(eb bus.EventBus, cfg *config.Config, db *database.DB, syncSvc *service.SyncService) *WingetFetcher {
	f := &WingetFetcher{
		eb:      eb,
		cfg:     cfg,
		db:      db,
		syncSvc: syncSvc,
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
	// 1. 更新或拉取本地 Git 元数据缓存
	err := f.updateGitRepo(ctx)
	if err != nil {
		log.Printf("[WingetFetcher] Git update warning: %v", err)
	}

	// 2. 确定本次同步的目标软件清单
	targets := targetIDs
	if len(targets) == 0 && f.syncSvc != nil {
		// 从订阅表中获取启用的软件
		subs, err := f.syncSvc.GetEnabledSubscriptions()
		if err == nil {
			for _, sub := range subs {
				if sub.OS == "Windows" || sub.Source == "winget" || sub.Source == "" {
					targets = append(targets, sub.SoftwareID)
				}
			}
		}
	}

	if len(targets) == 0 {
		log.Println("[WingetFetcher] No targets specified or subscribed for Winget sync.")
		return nil
	}

	log.Printf("[WingetFetcher] Starting fetch for %d targets in batch [%s]...", len(targets), batchID)

	// 3. 逐个读取目标软件的最新元数据
	for _, targetID := range targets {
		rawMeta, err := f.ReadSoftwareRawMeta(batchID, targetID)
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

// updateGitRepo 执行 Git 浅克隆或拉取，并在失败时触发降级
func (f *WingetFetcher) updateGitRepo(ctx context.Context) error {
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

	manifestsDir := filepath.Join(cacheDir, "manifests")
	hasManifests := false
	if fi, err := os.Stat(manifestsDir); err == nil && fi.IsDir() {
		hasManifests = true
	}

	// 如果没有 .git，但是已有本地 manifests/ 缓存，直接使用本地缓存，避免由于目录非空导致 git clone 报 128 错误
	if !hasGit && hasManifests {
		log.Printf("[WingetFetcher] Using existing local manifests cache in %s.", cacheDir)
		return nil
	}

	timeoutCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if !hasGit {
		log.Printf("[WingetFetcher] Cloning shallow winget-pkgs repo into %s...", cacheDir)
		_ = os.MkdirAll(cacheDir, 0755)
		cmd = exec.CommandContext(timeoutCtx, "git", "clone", "--depth=1", repoURL, cacheDir)
	} else {
		log.Printf("[WingetFetcher] Pulling latest winget-pkgs incremental changes...")
		cmd = exec.CommandContext(timeoutCtx, "git", "-C", cacheDir, "pull", "--depth=1")
	}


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
		// 检查本地是否存在已有 manifests 目录进行容错降级
		manifestsDir := filepath.Join(cacheDir, "manifests")
		usingCache := false
		if fi, statErr := os.Stat(manifestsDir); statErr == nil && fi.IsDir() {
			usingCache = true
		}

		errMsg := fmt.Sprintf("git execution failed: %v, output: %s", err, string(output))
		log.Printf("[WingetFetcher] Warning: %s (using local cache: %v)", errMsg, usingCache)

		// 发布元数据刷新失败事件
		f.eb.Publish(ctx, bus.NewEvent(bus.EventMetaRefreshFailed, &bus.MetaRefreshFailedPayload{
			Source:      "winget",
			RepoURL:     repoURL,
			ErrorMsg:    errMsg,
			UsingCache:  usingCache,
			CachePath:   cacheDir,
			TriggeredAt: time.Now(),
		}))

		if !usingCache {
			return fmt.Errorf("git pull failed and no local cache available: %w", err)
		}
		return nil
	}

	log.Printf("[WingetFetcher] Git metadata cache updated successfully.")
	return nil
}

// LocatePackageDir 定位指定 softwareID 的本地目录
// 规则: Microsoft.VisualStudioCode -> manifests/m/Microsoft/VisualStudioCode
func (f *WingetFetcher) LocatePackageDir(softwareID string) (string, error) {
	cacheDir := f.cfg.Sources.Winget.CacheDir
	manifestsDir := filepath.Join(cacheDir, "manifests")

	parts := strings.Split(softwareID, ".")
	if len(parts) < 2 {
		// 尝试直接查找
		directPath := filepath.Join(manifestsDir, strings.ToLower(softwareID[:1]), softwareID)
		if fi, err := os.Stat(directPath); err == nil && fi.IsDir() {
			return directPath, nil
		}
		return "", fmt.Errorf("invalid software_id format: %s", softwareID)
	}

	publisher := parts[0]
	firstChar := strings.ToLower(string(publisher[0]))
	appName := strings.Join(parts[1:], "/")

	targetPath := filepath.Join(manifestsDir, firstChar, publisher, appName)
	if fi, err := os.Stat(targetPath); err == nil && fi.IsDir() {
		return targetPath, nil
	}

	// 容错：有些包没有二级目录 (如 manifests/g/Git/Git)
	flatPath := filepath.Join(manifestsDir, firstChar, publisher, strings.Join(parts[1:], "."))
	if fi, err := os.Stat(flatPath); err == nil && fi.IsDir() {
		return flatPath, nil
	}

	return "", fmt.Errorf("package directory not found for ID [%s] at %s", softwareID, targetPath)
}

// ReadSoftwareRawMeta 读取指定软件的最新 YAML 原始内容
func (f *WingetFetcher) ReadSoftwareRawMeta(batchID string, softwareID string) (*bus.RawMetaPayload, error) {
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

	return &bus.RawMetaPayload{
		BatchID:      batchID,
		Source:       "winget",
		SoftwareID:   softwareID,
		SoftwareName: softwareID,
		RawBytes:     combinedBytes,
		Format:       "yaml",
		MetaVersion:  bestVersion,
		CreatedAt:    time.Now(),
	}, nil
}

// SyncCatalog 扫描本地 manifests 目录并更新全量大盘表 tool_sync_catalog
func (f *WingetFetcher) SyncCatalog(ctx context.Context) error {
	cacheDir := f.cfg.Sources.Winget.CacheDir
	manifestsDir := filepath.Join(cacheDir, "manifests")

	if _, err := os.Stat(manifestsDir); err != nil {
		return fmt.Errorf("manifests directory not found: %w", err)
	}

	log.Println("[WingetFetcher] Scanning winget manifests to populate tool_sync_catalog...")

	var catalogBatch []*model.SyncCatalog
	err := filepath.Walk(manifestsDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || !info.IsDir() {
			return nil
		}

		// 寻找包含 YAML 的版本目录
		rel, err := filepath.Rel(manifestsDir, path)
		if err != nil {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
		// 格式类似: m/Microsoft/VisualStudioCode/1.87.0 (4级及以上)
		if len(parts) >= 4 {
			version := parts[len(parts)-1]
			appName := parts[len(parts)-2]
			publisher := parts[1]
			pkgID := strings.Join(parts[1:len(parts)-1], ".")

			if parser.IsStableVersion(version) {
				catalogBatch = append(catalogBatch, &model.SyncCatalog{
					ID:            pkgID,
					Name:          appName,
					Publisher:     publisher,
					LatestVersion: version,
					OS:            "Windows",
					Source:        "winget",
					Description:   fmt.Sprintf("%s by %s (Winget Package)", appName, publisher),
					Homepage:      "",
				})
			}
		}


		if len(catalogBatch) >= 1000 {
			if f.syncSvc != nil {
				_ = f.syncSvc.SaveCatalogBatch(catalogBatch)
			}
			catalogBatch = catalogBatch[:0]
		}
		return nil
	})

	if len(catalogBatch) > 0 && f.syncSvc != nil {
		_ = f.syncSvc.SaveCatalogBatch(catalogBatch)
	}

	log.Println("[WingetFetcher] Finished scanning winget manifests.")
	return err
}
