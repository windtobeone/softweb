package fetcher

import (
	"context"
	"database/sql"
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
	// 1. 确定本次同步的目标软件清单 (前置过滤，0ms 快速跳过非 Winget 目标)
	var wingetTargets []string
	if len(targetIDs) > 0 {
		for _, id := range targetIDs {
			// 若明确属于腾讯软件源或全数字，直接跳过
			if strings.HasPrefix(id, "qqsoft.") || isAllDigits(id) {
				continue
			}
			var src string
			_ = f.db.QueryRow(`SELECT source FROM tool_sync_catalog WHERE id = ? LIMIT 1`, id).Scan(&src)
			if src == "winget" || src == "" {
				wingetTargets = append(wingetTargets, id)
			}
		}
		if len(wingetTargets) == 0 {
			// 本次同步无任何 Winget 目标，0ms 立即退出，彻底避免盲目触发 Git Pull 阻塞！
			return nil
		}
	} else if f.syncSvc != nil {
		subs, err := f.syncSvc.GetEnabledSubscriptions()
		if err == nil {
			for _, sub := range subs {
				if sub.Source == "winget" || (sub.OS == "Windows" && sub.Source != "qq_soft") {
					wingetTargets = append(wingetTargets, sub.SoftwareID)
				}
			}
		}
		if len(wingetTargets) == 0 {
			return nil
		}
	}

	targets := wingetTargets

	// 2. 仅在确实存在 Winget 目标时，才在后台更新本地 Git 元数据缓存
	err := f.updateGitRepo(ctx)
	if err != nil {
		log.Printf("[WingetFetcher] Git update warning: %v", err)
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
		cmd = exec.CommandContext(timeoutCtx, "git", "-C", cacheDir, "pull", "--depth=1", "--allow-unrelated-histories")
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

// syncFromIndexDB 直接秒级解析微软 index.db 高度优化的多维关联索引库
func (f *WingetFetcher) syncFromIndexDB(ctx context.Context, indexDBPath string) error {
	LogProgress("📦 [WingetFetcher] 发现预编译 index.db 索引库 (%s)，正在执行秒级批量全量同步...", indexDBPath)
	db, err := sql.Open("sqlite", indexDBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	// 1. 查询全部 packages
	query := "SELECT p.rowid, p.id, p.name, coalesce(p.moniker, ''), p.latest_version FROM packages p"
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return fmt.Errorf("failed to query packages from index.db: %w", err)
	}
	defer rows.Close()

	type pkgTemp struct {
		rowid   int64
		id      string
		name    string
		moniker string
		version string
	}

	var pkgs []pkgTemp
	for rows.Next() {
		var p pkgTemp
		if err := rows.Scan(&p.rowid, &p.id, &p.name, &p.moniker, &p.version); err == nil {
			pkgs = append(pkgs, p)
		}
	}
	rows.Close()

	LogProgress("💾 [WingetFetcher] 成功读取 %d 款 Winget 软件包元数据，正在批量写入大盘数据库...", len(pkgs))

	// 2. 构建 norm_names 映射 (含中文本地化名与 ProductCodes)
	normNamesMap := make(map[int64][]string)
	nnRows, err := db.QueryContext(ctx, "SELECT package, norm_name FROM norm_names2")
	if err == nil {
		for nnRows.Next() {
			var pkgID int64
			var nn string
			if err := nnRows.Scan(&pkgID, &nn); err == nil {
				normNamesMap[pkgID] = append(normNamesMap[pkgID], nn)
			}
		}
		nnRows.Close()
	}

	pcRows, err := db.QueryContext(ctx, "SELECT package, productcode FROM productcodes2")
	if err == nil {
		for pcRows.Next() {
			var pkgID int64
			var pc string
			if err := pcRows.Scan(&pkgID, &pc); err == nil {
				normNamesMap[pkgID] = append(normNamesMap[pkgID], pc)
			}
		}
		pcRows.Close()
	}

	// 3. 构建 tags 标签映射
	tagsMap := make(map[int64][]string)
	tRows, err := db.QueryContext(ctx, "SELECT tm.package, t.tag FROM tags2 t JOIN tags2_map tm ON t.rowid = tm.tag")
	if err == nil {
		for tRows.Next() {
			var pkgID int64
			var tag string
			if err := tRows.Scan(&pkgID, &tag); err == nil {
				tagsMap[pkgID] = append(tagsMap[pkgID], tag)
			}
		}
		tRows.Close()
	}

	// 4. 构建 commands 命令映射
	cmdMap := make(map[int64][]string)
	cRows, err := db.QueryContext(ctx, "SELECT cm.package, c.command FROM commands2 c JOIN commands2_map cm ON c.rowid = cm.command")
	if err == nil {
		for cRows.Next() {
			var pkgID int64
			var cmd string
			if err := cRows.Scan(&pkgID, &cmd); err == nil {
				cmdMap[pkgID] = append(cmdMap[pkgID], cmd)
			}
		}
		cRows.Close()
	}

	log.Printf("[WingetFetcher] Loaded %d packages, %d normalized aliases, %d tags from index.db", len(pkgs), len(normNamesMap), len(tagsMap))

	var catalogBatch []*model.SyncCatalog
	for _, p := range pkgs {
		publisher := ""
		if parts := strings.Split(p.id, "."); len(parts) > 1 {
			publisher = parts[0]
		}

		// 去重合并别名
		var uniqueNN []string
		nnSeen := make(map[string]bool)
		for _, n := range normNamesMap[p.rowid] {
			n = strings.TrimSpace(n)
			if n != "" && !nnSeen[strings.ToLower(n)] && !strings.EqualFold(n, p.name) {
				nnSeen[strings.ToLower(n)] = true
				uniqueNN = append(uniqueNN, n)
			}
		}

		// 去重合并标签
		var uniqueTags []string
		tagSeen := make(map[string]bool)
		for _, t := range tagsMap[p.rowid] {
			t = strings.TrimSpace(t)
			if t != "" && !tagSeen[strings.ToLower(t)] {
				tagSeen[strings.ToLower(t)] = true
				uniqueTags = append(uniqueTags, t)
			}
		}

		commands := strings.Join(cmdMap[p.rowid], ", ")

		catalogBatch = append(catalogBatch, &model.SyncCatalog{
			ID:            p.id,
			Name:          p.name,
			Publisher:     publisher,
			LatestVersion: p.version,
			OS:            "Windows",
			Source:        "winget",
			Moniker:       p.moniker,
			Tags:          strings.Join(uniqueTags, ", "),
			NormNames:     strings.Join(uniqueNN, ", "),
			Commands:      commands,
			Description:   fmt.Sprintf("%s by %s (Winget Package)", p.name, publisher),
		})

		if len(catalogBatch) >= 1000 {
			if f.syncSvc != nil {
				_ = f.syncSvc.SaveCatalogBatch(catalogBatch)
			}
			catalogBatch = catalogBatch[:0]
		}
	}

	if len(catalogBatch) > 0 && f.syncSvc != nil {
		_ = f.syncSvc.SaveCatalogBatch(catalogBatch)
	}

	LogProgress("✅ [WingetFetcher] 成功将 %d 款 Winget 官方软件包同步写入大盘！", len(pkgs))
	return nil
}

// SyncCatalog 扫描本地 index.db 或 manifests 目录并更新全量大盘表 tool_sync_catalog
func (f *WingetFetcher) SyncCatalog(ctx context.Context) error {
	cacheDir := f.cfg.Sources.Winget.CacheDir

	// 1. 优先探测是否已有 pre-compiled index.db 索引数据库
	candidates := []string{
		"D:/dev/index.db",
		filepath.Join(cacheDir, "index.db"),
		filepath.Join("./storage/cache", "index.db"),
		"index.db",
	}

	for _, cand := range candidates {
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			if err := f.syncFromIndexDB(ctx, cand); err == nil {
				return nil
			}
		}
	}

	// 2. 回落到扫描本地 manifests 目录树
	manifestsDir := filepath.Join(cacheDir, "manifests")
	if _, err := os.Stat(manifestsDir); err != nil {
		return fmt.Errorf("neither index.db nor manifests directory found in %s", cacheDir)
	}

	log.Println("[WingetFetcher] Scanning winget manifests to populate tool_sync_catalog...")

	var catalogBatch []*model.SyncCatalog
	err := filepath.Walk(manifestsDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || !info.IsDir() {
			return nil
		}

		rel, err := filepath.Rel(manifestsDir, path)
		if err != nil {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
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

