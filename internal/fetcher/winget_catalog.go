package fetcher

import (
	"bufio"
	"bytes"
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

	"softweb/internal/model"
	"softweb/internal/parser"
	"softweb/internal/pinyin"
)

// downloadCloudCatalogBytes 下载云端聚合目录文件；当单次流被代理/Nginx 提前截断且服务端支持 Range 时，
// 自动切换为 512KB 分片 Range 续传拼齐完整文件。
func (f *WingetFetcher) downloadCloudCatalogBytes(ctx context.Context, apiURL string, maxBytes int64) ([]byte, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", "SoftWeb-Sync/2.0")

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("http request failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		status := resp.Status
		resp.Body.Close()
		return nil, false, fmt.Errorf("unexpected http status: %s", status)
	}

	isGzip := strings.HasSuffix(strings.ToLower(apiURL), ".gz") || strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip")
	totalLen := resp.ContentLength
	if totalLen > maxBytes {
		resp.Body.Close()
		return nil, false, fmt.Errorf("cloud catalog size %d exceeds limit %d", totalLen, maxBytes)
	}

	var buf bytes.Buffer
	if totalLen > 0 && totalLen <= 32<<20 {
		buf.Grow(int(totalLen))
	}
	_, readErr := io.Copy(&buf, io.LimitReader(resp.Body, maxBytes))
	resp.Body.Close()

	// 正常完整读取完毕
	if readErr == nil && (totalLen <= 0 || int64(buf.Len()) >= totalLen) {
		return buf.Bytes(), isGzip, nil
	}

	// 若服务端未告知总长度，无法安全按 Range 拼接，直接返回错误
	if totalLen <= 0 {
		if readErr != nil {
			return nil, false, fmt.Errorf("stream read failed: %w", readErr)
		}
		return buf.Bytes(), isGzip, nil
	}

	LogProgress("⚠️ [WingetFetcher] 云端流在 %d / %d 字节处中断 (%v)，自动切换 Range 分片续传模式...", buf.Len(), totalLen, readErr)

	const chunkSize int64 = 512 << 10 // 512 KB per Range request
	const maxChunkRetries = 3

	for int64(buf.Len()) < totalLen {
		start := int64(buf.Len())
		end := start + chunkSize - 1
		if end >= totalLen {
			end = totalLen - 1
		}
		expected := end - start + 1

		var chunkData []byte
		var lastErr error
		for attempt := 0; attempt < maxChunkRetries; attempt++ {
			if attempt > 0 {
				select {
				case <-ctx.Done():
					return nil, false, ctx.Err()
				case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
				}
			}

			rReq, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
			if err != nil {
				return nil, false, err
			}
			rReq.Header.Set("User-Agent", "SoftWeb-Sync/2.0")
			rReq.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))

			rResp, err := f.client.Do(rReq)
			if err != nil {
				lastErr = err
				continue
			}
			if rResp.StatusCode != http.StatusPartialContent {
				status := rResp.Status
				rResp.Body.Close()
				return nil, false, fmt.Errorf("range resume unsupported (expected 206, got %s) after stream error: %v", status, readErr)
			}

			part, err := io.ReadAll(io.LimitReader(rResp.Body, expected+1))
			rResp.Body.Close()
			if err != nil {
				lastErr = err
				continue
			}
			if int64(len(part)) != expected {
				lastErr = fmt.Errorf("short range chunk %d-%d: got %d bytes, want %d", start, end, len(part), expected)
				continue
			}
			chunkData = part
			lastErr = nil
			break
		}
		if lastErr != nil {
			return nil, false, fmt.Errorf("range resume failed at offset %d/%d: %w", start, totalLen, lastErr)
		}
		buf.Write(chunkData)
	}

	LogProgress("✅ [WingetFetcher] Range 分片续传成功，已完整接收 %.2f MB 云端元数据包！", float64(buf.Len())/(1024*1024))
	return buf.Bytes(), isGzip, nil
}

// syncCatalogFromCloudAPI 从云端静态 Gzip 聚合源拉取并极速导入大盘 (方案 A)
func (f *WingetFetcher) syncCatalogFromCloudAPI(ctx context.Context, apiURL string) error {
	const maxCloudCatalogBytes = 256 << 20 // 256 MB decompression/read cap
	rawData, isGzip, err := f.downloadCloudCatalogBytes(ctx, apiURL, maxCloudCatalogBytes)
	if err != nil {
		return err
	}

	// 自动识别 Gzip（后缀 / Content-Encoding / Gzip 魔数 0x1f 0x8b）
	var reader io.Reader = bytes.NewReader(rawData)
	if isGzip || (len(rawData) >= 2 && rawData[0] == 0x1f && rawData[1] == 0x8b) {
		gzReader, err := gzip.NewReader(bytes.NewReader(rawData))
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
	f.cfg.RLock()
	apiURL := strings.TrimSpace(f.cfg.Sources.Winget.APIURL)
	cacheDir := f.cfg.Sources.Winget.CacheDir
	f.cfg.RUnlock()

	// 0. 【方案 A 云端静态聚合源优先路径】
	if apiURL != "" {
		LogProgress("🚀 [WingetFetcher] 正在从云端静态聚合源 [%s] 拉取微软 Winget 全量大盘...", apiURL)
		if err := f.syncCatalogFromCloudAPI(ctx, apiURL); err == nil {
			return nil
		} else {
			LogProgress("⚠️ [WingetFetcher] 云端聚合源同步失败: %v，将尝试降级为本地 Git 模式", err)
		}
	}

	// 1. 检查数据库中现有 Winget 大盘记录数
	var existingCount int
	if f.db != nil {
		_ = f.db.QueryRow(`SELECT COUNT(*) FROM tool_sync_catalog WHERE source = 'winget'`).Scan(&existingCount)
	}

	// 2. 增量拉取微软官方最新 Git 提交，并获取拉取前后的 Commit Hash
	oldCommit, newCommit, gitErr := f.updateGitRepo(ctx)
	if gitErr != nil {
		log.Printf("[WingetFetcher] Git update warning: %v", gitErr)
		LogProgress("⚠️ [WingetFetcher] Git 同步异常: %v", gitErr)
	}

	manifestsDir := filepath.Join(cacheDir, "manifests")
	if _, err := os.Stat(manifestsDir); err != nil {
		if gitErr != nil {
			return fmt.Errorf("winget Git 同步失败且无本地缓存: %w（建议在「系统配置中心 → 官方数据源」配置 Winget 聚合源 API URL 或网络代理）", gitErr)
		}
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
		diffCmd := exec.CommandContext(ctx, gitExe, "-c", "safe.directory=*", "-C", cacheDir, "diff", "--name-only", oldCommit, newCommit, "--", "manifests")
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

	cmd := exec.CommandContext(ctx, gitExe, "-c", "safe.directory=*", "-C", cacheDir, "ls-files", "manifests")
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
