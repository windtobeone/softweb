package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/downloader"
	"softweb/internal/pinyin"
	"softweb/internal/service"
)



// QQSoftCategories 17个核心高价值纯净软件分类映射表 (排除 0:全部, 14:股票网银, 16:游戏)
var QQSoftCategories = map[int]string{
	1:  "聊天",
	2:  "输入法",
	3:  "浏览器",
	4:  "下载",
	5:  "视频",
	6:  "音乐",
	7:  "图片",
	8:  "安全",
	9:  "解压刻录",
	10: "系统",
	11: "驱动",
	12: "办公",
	13: "编程",
	15: "剪辑",
	17: "网络",
	18: "桌面",
	99: "腾讯专区",
}

var qqJsonpRegex = regexp.MustCompile(`loadList\(([\s\S]*)\)`)

// QQSoftRawItem 列表接口原始数据
type QQSoftRawItem struct {
	S         interface{} `json:"s"`         // 软件 ID (string 或 int)
	Sn        string      `json:"sn"`        // 软件名称
	Ver       string      `json:"ver"`       // 最新版本号
	Fs        string      `json:"fs"`        // 文件大小
	Fe        string      `json:"fe"`        // 简介
	DetailURL string      `json:"detailUrl"` // 详情页链接
	IC        string      `json:"ic"`        // 图标相对路径或名称
}

// QQSoftListPage 列表分页响应
type QQSoftListPage struct {
	Code  int             `json:"code"`
	Msg   string          `json:"msg"`
	Total int             `json:"total"`
	List  []QQSoftRawItem `json:"list"`
}

// QQSoftProxyItem 腾讯直链软件项
type QQSoftProxyItem struct {
	SoftID           interface{} `json:"soft_id"`
	DisplayName      string      `json:"display_name"`
	SoftName         string      `json:"soft_name"`
	VerName          string      `json:"ver_name"`
	FileName         string      `json:"file_name"`
	FileSize         interface{} `json:"file_size"`
	Logo48File       string      `json:"Logo48File"`
	DownloadHTTPSURL string      `json:"download_https_url"`
	DownloadURL      string      `json:"download_url"`
}

// QQSoftProxyResp 直链查询响应 (完全兼容外层/内层 retCode 及各种字段形态)
type QQSoftProxyResp struct {
	Code int `json:"code"`
	Resp struct {
		RetCode  int               `json:"retCode"`
		SoftList []QQSoftProxyItem `json:"soft_list"`
	} `json:"resp"`
}

// QQSoftFetcher 腾讯软件中心官方源获取器
type QQSoftFetcher struct {
	eb      bus.EventBus
	cfg     *config.Config
	db      *database.DB
	syncSvc *service.SyncService
	client  *http.Client
}

func NewQQSoftFetcher(eb bus.EventBus, cfg *config.Config, db *database.DB, syncSvc *service.SyncService) *QQSoftFetcher {
	f := &QQSoftFetcher{
		eb:      eb,
		cfg:     cfg,
		db:      db,
		syncSvc: syncSvc,
		client:  NewPooledHTTPClientFromConfig(30*time.Second, cfg),
	}

	if eb != nil {
		eb.Subscribe(bus.EventSyncStart, f.handleSyncStart)
	}

	return f
}

func (f *QQSoftFetcher) Name() string {
	return "qq_soft"
}

func (f *QQSoftFetcher) handleSyncStart(ctx context.Context, event bus.Event) error {
	if !f.cfg.Sources.QQSoft.Enabled {
		return nil
	}

	payload, ok := event.Payload.(*bus.SyncStartPayload)
	if !ok || payload == nil {
		return fmt.Errorf("invalid SyncStartPayload")
	}

	return f.Fetch(ctx, payload.BatchID, payload.TargetSoftwareIDs)
}

// setHeaders 1:1 对齐真实现代浏览器 Fetch 请求标头（完全遵循 credentials: omit 访客模式）
func (f *QQSoftFetcher) setHeaders(req *http.Request) {
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	req.Header.Set("Referer", "https://pc.qq.com/")
	req.Header.Set("Origin", "https://pc.qq.com")
	req.Header.Set("sec-ch-ua", `"Not=A?Brand";v="99", "Google Chrome";v="151", "Chromium";v="151"`)
	req.Header.Set("sec-ch-ua-mobile", "?0")
	req.Header.Set("sec-ch-ua-platform", `"Windows"`)
	req.Header.Set("sec-fetch-dest", "empty")
	req.Header.Set("sec-fetch-mode", "cors")
	req.Header.Set("sec-fetch-site", "same-site")
}

// Fetch 触发按需换取实时 CDN 直链 (JIT 实时授权，绝不过期)
func (f *QQSoftFetcher) Fetch(ctx context.Context, batchID string, targetIDs []string) error {
	targets := targetIDs
	if len(targets) == 0 && f.syncSvc != nil {
		subs, err := f.syncSvc.GetEnabledSubscriptions()
		if err == nil {
			for _, sub := range subs {
				if sub.Source == "qq_soft" {
					targets = append(targets, sub.SoftwareID)
				}
			}
		}
	}

	var qqTargets []string
	for _, id := range targets {
		if strings.HasPrefix(id, "qqsoft.") || isAllDigits(id) {
			qqTargets = append(qqTargets, id)
		}
	}

	if len(qqTargets) == 0 {
		return nil
	}

	log.Printf("[QQSoftFetcher] Starting live JIT fetch for %d Tencent apps in batch [%s]...", len(qqTargets), batchID)

	for _, rawID := range qqTargets {
		pureID := strings.TrimPrefix(rawID, "qqsoft.")
		canonicalID := "qqsoft." + pureID

		// 🛡️ 核心修复：解析前检查是否已被用户取消
		if downloader.IsTaskCanceled(canonicalID) || downloader.IsTaskCanceled(pureID) || downloader.IsTaskCanceled(rawID) {
			log.Printf("[QQSoftFetcher] 🛑 软件 [%s] 已被用户取消，跳过网络解析", canonicalID)
			downloader.GlobalProgress.Clear(canonicalID)
			continue
		}

		// 1. 从大盘获取元数据基本信息（软件名、版本、图标）
		var swName, latestVer, iconURL, desc string
		err := f.db.QueryRow(`
			SELECT name, latest_version, icon_url, description 
			FROM tool_sync_catalog 
			WHERE id = ? OR id = ? LIMIT 1
		`, canonicalID, pureID).Scan(&swName, &latestVer, &iconURL, &desc)
		if err != nil {
			swName = "QQSoft App " + pureID
			latestVer = "1.0.0"
		}

		// 2. 实时向腾讯请求最新带 Token 的官方 HTTPS 直链及完整细分版本号
		dlURL, verName, liveLogo := f.getLiveSoftwareDetail(pureID, 3)

		// 🛡️ 核心修复：解析后检查是否已被用户取消
		if downloader.IsTaskCanceled(canonicalID) || downloader.IsTaskCanceled(pureID) || downloader.IsTaskCanceled(rawID) {
			log.Printf("[QQSoftFetcher] 🛑 软件 [%s] 在抓取后检测到已被取消，丢弃直链", canonicalID)
			downloader.GlobalProgress.Clear(canonicalID)
			continue
		}

		if dlURL == "" {
			log.Printf("[QQSoftFetcher] ERROR: Failed to get live download URL for app [%s (%s)]", canonicalID, swName)
			f.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadFailed, &bus.DownloadFailedPayload{
				BatchID:      batchID,
				SoftwareID:   canonicalID,
				SoftwareName: swName,
				Stage:        "fetch",
				ErrorMsg:     "获取腾讯官方实时下载直链失败（可能已下架或风控拦截）",
				FailedAt:     time.Now(),
			}))
			continue
		}

		// 如果换链拿到了更精准的细分版本号 (如 12.1.0.28043)，优先采用并反向回填大盘（且不降级已有长版本）
		effectiveVersion := choosePreferableVersion(latestVer, verName)
		if effectiveVersion != "" && effectiveVersion != latestVer {
			_, _ = f.db.Exec(`UPDATE tool_sync_catalog SET latest_version = ? WHERE id = ?`, effectiveVersion, canonicalID)
			log.Printf("[QQSoftFetcher] Upgraded catalog version for [%s (%s)] from [%s] to full version [%s]",
				canonicalID, swName, latestVer, effectiveVersion)
		}

		if liveLogo != "" {
			iconURL = liveLogo
		} else if iconURL == "" {
			iconURL = fmt.Sprintf("https://pc3.gtimg.com/softmgr/logo/48/%s_48.png", pureID)
		}

		// 3. 构建元数据载荷发布到 EventRawMetaReady
		metaMap := map[string]interface{}{
			"id":           canonicalID,
			"pure_id":      pureID,
			"name":         swName,
			"version":      effectiveVersion,
			"download_url": dlURL,
			"icon_url":     iconURL,
			"desc":         desc,
		}
		rawBytes, _ := json.Marshal(metaMap)

		log.Printf("[QQSoftFetcher] Successfully fetched fresh live link for [%s (%s) %s]: %s",
			canonicalID, swName, effectiveVersion, dlURL)

		f.eb.Publish(ctx, bus.NewEvent(bus.EventRawMetaReady, &bus.RawMetaPayload{
			BatchID:      batchID,
			Source:       "qq_soft",
			SoftwareID:   canonicalID,
			SoftwareName: swName,
			RawBytes:     rawBytes,
			Format:       "json",
			MetaVersion:  effectiveVersion,
			CreatedAt:    time.Now(),
		}))
	}

	return nil
}

// getLiveSoftwareDetail 毫秒级换取腾讯实时带 Token 的 CDN 直链、完整细分版本号与高清图标
func (f *QQSoftFetcher) getLiveSoftwareDetail(pureID string, retry int) (dlURL, verName, logoFile string) {
	apiURL := "https://luban.m.qq.com/api/public/software-manager/softwareProxy"

	formData := url.Values{}
	formData.Set("cmdid", "3318")
	formData.Set("jprxReq[req][soft_id_list][]", pureID)

	for attempt := 1; attempt <= retry; attempt++ {
		req, err := http.NewRequest("POST", apiURL, strings.NewReader(formData.Encode()))
		if err != nil {
			return "", "", ""
		}
		f.setHeaders(req)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")

		resp, err := f.client.Do(req)
		if err != nil {
			time.Sleep(time.Duration(300+rand.Intn(400)) * time.Millisecond)
			continue
		}

		bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if err != nil {
			continue
		}

		var proxyResp QQSoftProxyResp
		if err := json.Unmarshal(bodyBytes, &proxyResp); err == nil {
			if len(proxyResp.Resp.SoftList) > 0 {
				item := proxyResp.Resp.SoftList[0]
				dl := item.DownloadHTTPSURL
				if dl == "" {
					dl = item.DownloadURL
				}
				if dl != "" {
					logo := item.Logo48File
					if strings.HasPrefix(logo, "//") {
						logo = "https:" + logo
					}
					return dl, item.VerName, logo
				}
			}
		}
		time.Sleep(time.Duration(300+rand.Intn(400)) * time.Millisecond)
	}

	return "", "", ""
}


func (f *QQSoftFetcher) fetchCategoryPage(ctx context.Context, cid int, offset, limit int) (*QQSoftListPage, error) {
	pageURL := fmt.Sprintf("https://luban.m.qq.com/api/public/softReportApi/getSoftList?callback=loadList&c=%d&sort=0&offset=%d&limit=%d&noplugin=0",
		cid, offset, limit)


	maxRetries := 5
	for attempt := 1; attempt <= maxRetries; attempt++ {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		req, err := http.NewRequestWithContext(ctx, "GET", pageURL, nil)
		if err != nil {
			return nil, err
		}
		f.setHeaders(req)

		resp, err := f.client.Do(req)
		if err != nil {
			time.Sleep(time.Duration(800+rand.Intn(800)) * time.Millisecond)
			continue
		}

		bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if err != nil {
			time.Sleep(time.Duration(800+rand.Intn(800)) * time.Millisecond)
			continue
		}

		matches := qqJsonpRegex.FindSubmatch(bodyBytes)
		if len(matches) < 2 {
			// 遇到客户端超时或者非JSONP响应，指数退避重试
			time.Sleep(time.Duration(1000+attempt*800) * time.Millisecond)
			continue
		}

		var pageData QQSoftListPage
		if err := json.Unmarshal(matches[1], &pageData); err != nil {
			time.Sleep(time.Duration(800+rand.Intn(800)) * time.Millisecond)
			continue
		}

		return &pageData, nil
	}

	return nil, fmt.Errorf("failed to fetch category %d offset %d after %d retries", cid, offset, maxRetries)
}

// SyncCatalog 极速秒级同步全量 17 个大分类元数据（ID、名称、版本、大小、介绍、Logo）
func (f *QQSoftFetcher) SyncCatalog(ctx context.Context) error {
	log.Println("[QQSoftFetcher] Starting robust full catalog sync for 17 categories with retry engine...")
	startTime := time.Now()

	var mu sync.Mutex
	catalogMap := make(map[string]*domesticCatalogEntry)

	var wg sync.WaitGroup
	semaphore := make(chan struct{}, 3) // 3并发平稳防封采集

	for catID, catName := range QQSoftCategories {
		wg.Add(1)
		go func(cid int, cname string) {
			defer wg.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			offset := 0
			limit := 28
			catTotal := -1
			fetchedInCat := 0

			for {
				select {
				case <-ctx.Done():
					return
				default:
				}

				pageData, err := f.fetchCategoryPage(ctx, cid, offset, limit)
				if err != nil {
					log.Printf("[QQSoftFetcher] Warning: failed to fetch cat [%d %s] offset %d: %v", cid, cname, offset, err)
					offset += limit
					if catTotal > 0 && offset >= catTotal {
						break
					}
					continue
				}

				catTotal = pageData.Total
				if len(pageData.List) == 0 {
					break
				}

				for _, raw := range pageData.List {
					pureID := fmt.Sprintf("%v", raw.S)
					if pureID == "" || pureID == "<nil>" || pureID == "0" {
						continue
					}

					canonicalID := "qqsoft." + pureID

					iconURL := ""
					if strings.HasPrefix(raw.IC, "http") {
						iconURL = raw.IC
					} else if raw.IC != "" {
						iconURL = "https://pc3.gtimg.com/" + raw.IC
					} else {
						iconURL = fmt.Sprintf("https://pc3.gtimg.com/softmgr/logo/48/%s_48.png", pureID)
					}

					mu.Lock()
					if existing, exists := catalogMap[canonicalID]; exists {
						// 跨分类追加分类名
						hasCat := false
						for _, c := range existing.Categories {
							if c == cname {
								hasCat = true
								break
							}
						}
						if !hasCat {
							existing.Categories = append(existing.Categories, cname)
						}
					} else {
						catalogMap[canonicalID] = &domesticCatalogEntry{
							ID:         canonicalID,
							Name:       strings.TrimSpace(raw.Sn),
							Version:    raw.Ver,
							Size:       raw.Fs,
							Desc:       raw.Fe,
							IconURL:    iconURL,
							Categories: []string{cname},
							DetailURL:  fmt.Sprintf("https://soft.qq.com%s", raw.DetailURL),
						}
					}
					mu.Unlock()
					fetchedInCat++
				}

				offset += limit
				if offset >= catTotal {
					break
				}
				time.Sleep(120 * time.Millisecond)
			}
			LogProgress("⏳ [QQSoftFetcher] 分类 [%s] 扫描完成: 采集到 %d/%d 款软件", cname, fetchedInCat, catTotal)
		}(catID, catName)
	}

	wg.Wait()

	LogProgress("💾 [QQSoftFetcher] 17 个分类全部采集完毕，共 %d 款软件。正在批量写入 SQLite...", len(catalogMap))


	// 预读现有长版本号以防止分类列表接口的截短版本号倒灌覆盖
	existingVers := make(map[string]string)
	if vRows, vErr := f.db.Query(`SELECT id, COALESCE(latest_version, '') FROM tool_sync_catalog WHERE source = 'qq_soft'`); vErr == nil {
		for vRows.Next() {
			var vid, vver string
			if vRows.Scan(&vid, &vver) == nil {
				existingVers[vid] = vver
			}
		}
		vRows.Close()
	}

	// 同名多条记录去重：优先保留高版本/官方专区/完整大包/经典主 ID，同时豁免已订阅项
	if pruned := dedupeCatalogMapInPlace(catalogMap, existingVers, loadSubscribedCatalogIDs(f.db)); pruned > 0 {
		LogProgress("🧹 [QQSoftFetcher] 同名多条记录自动去重：淘汰 %d 条旧版或重复渠道项，保留 %d 款主记录", pruned, len(catalogMap))
	}

	// 批量写入 SQLite 数据库
	tx, err := f.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO tool_sync_catalog (
			id, name, publisher, latest_version, os, source, description, homepage,
			icon_url, moniker, tags, norm_names, commands, raw_meta, update_time
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			publisher = excluded.publisher,
			latest_version = excluded.latest_version,
			os = excluded.os,
			source = excluded.source,
			description = excluded.description,
			homepage = excluded.homepage,
			icon_url = excluded.icon_url,
			tags = excluded.tags,
			norm_names = excluded.norm_names,
			raw_meta = excluded.raw_meta,
			update_time = excluded.update_time
	`)
	if err != nil {
		return fmt.Errorf("failed to prepare catalog insert stmt: %w", err)
	}
	defer stmt.Close()

	now := time.Now().Format("2006-01-02 15:04:05")
	for _, entry := range catalogMap {
		entry.Version = choosePreferableVersion(existingVers[entry.ID], entry.Version)
		catTag := strings.Join(entry.Categories, ", ")
		pinyinIndex := pinyin.GenerateIndex(entry.Name)

		rawMetaObj := map[string]interface{}{
			"id":         entry.ID,
			"name":       entry.Name,
			"categories": entry.Categories,
			"size":       entry.Size,
			"detail_url": entry.DetailURL,
		}
		rawMetaJSON, _ := json.Marshal(rawMetaObj)

		if _, err := stmt.Exec(
			entry.ID,
			entry.Name,
			"腾讯软件中心",
			entry.Version,
			"windows",
			"qq_soft",
			entry.Desc,
			entry.DetailURL,
			entry.IconURL,
			"",
			catTag,
			pinyinIndex,
			"",
			string(rawMetaJSON),
			now,
		); err != nil {
			log.Printf("[QQSoftFetcher] Warning: failed to insert item %s: %v", entry.ID, err)
		}
	}



	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit catalog transaction: %w", err)
	}

	if cleaned, cleanErr := CleanupDuplicateCatalogEntries(f.db, "qq_soft"); cleanErr != nil {
		log.Printf("[QQSoftFetcher] Warning: failed to cleanup legacy duplicate entries: %v", cleanErr)
	} else if cleaned > 0 {
		LogProgress("🧹 [QQSoftFetcher] 已清理大盘历史残留的 %d 条同名重复记录", cleaned)
	}

	log.Printf("[QQSoftFetcher] Successfully ingested %d Tencent software items into tool_sync_catalog in %v!",
		len(catalogMap), time.Since(startTime))

	return nil
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
