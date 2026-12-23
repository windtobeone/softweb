package fetcher

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/downloader"
	"softweb/internal/parser"
	"softweb/internal/pinyin"
	"softweb/internal/service"
)

// Soft360Categories 19个核心高价值纯净软件分类映射表 (坚决排除游戏与股票网银)
var Soft360Categories = map[string]string{
	"bgrj": "办公软件",
	"llq":  "浏览器",
	"ltgj": "聊天工具",
	"txtx": "图形图像",
	"sprj": "视频软件",
	"yyrj": "音乐软件",
	"srf":  "输入法",
	"aqsd": "安全杀毒",
	"xzgj": "下载工具",
	"ydfy": "阅读翻译",
	"yskl": "压缩刻录",
	"xtgj": "系统工具",
	"wlyy": "网络应用",
	"bckf": "编程开发",
	"jyxx": "教育学习",
	"sjsm": "手机数码",
	"ztbz": "主题壁纸",
	"qtfl": "其他分类",
	"zjbb": "装机必备",
}

// 核心正则提取器（匹配 360 宝库 HTML 结构）
var (
	soft360UlRegex       = regexp.MustCompile(`(?s)<ul[^>]*class="[^"]*mainList[^"]*"[^>]*data-total="([^"]*)"[^>]*data-current-page="([^"]*)"[^>]*data-type="([^"]*)"[^>]*>([\s\S]*?)</ul>`)
	soft360ItemRegex     = regexp.MustCompile(`(?s)<a[^>]*href="(/[^"]+/\d+\.html)"[^>]*>([\s\S]*?)</a>`)
	soft360LogoRegex     = regexp.MustCompile(`(?s)<img[^>]*class="[^"]*mainListIcon[^"]*"[^>]*src="([^"]+)"|<img[^>]*src="([^"]+)"[^>]*class="[^"]*mainListIcon[^"]*"`)
	soft360H3TitleRegex  = regexp.MustCompile(`(?s)<h3[^>]*title="([^"]+)"`)
	soft360PTitleRegex   = regexp.MustCompile(`(?s)<p[^>]*title="([^"]+)"`)
	soft360SizeRegex         = regexp.MustCompile(`(?s)<div class="sizeViewer"[^>]*>[\s\S]*?<span>([^<]+)</span>`)
	soft360HeroVersionRegex  = regexp.MustCompile(`(?s)<div[^>]*class="[^"]*bk-hero-meta-value[^"]*"[^>]*>\s*([^<]+?)\s*</div>\s*<div[^>]*class="[^"]*bk-hero-meta-label[^"]*"[^>]*>\s*版本\s*</div>`)
	soft360HeroPlatformRegex = regexp.MustCompile(`(?s)<div[^>]*class="[^"]*bk-hero-meta-value[^"]*"[^>]*>\s*([^<]+?)\s*</div>\s*<div[^>]*class="[^"]*bk-hero-meta-label[^"]*"[^>]*>\s*(?:系统|平台)\s*</div>`)
	soft360VersionRegex      = regexp.MustCompile(`(?s)<span class="type-name">\s*版本\s*</span>\s*<span class="type-info">\s*([^<]+?)\s*</span>`)
	soft360PlatformRegex     = regexp.MustCompile(`(?s)<span class="type-name">\s*(?:平台|系统)\s*</span>\s*<span class="type-info">\s*([^<]+?)\s*</span>`)
	soft360MetaDescRegex     = regexp.MustCompile(`(?s)<meta[^>]*name="description"[^>]*content="([^"]+)"`)
	soft360URLVersionRegex   = regexp.MustCompile(`(\d+\.\d+(?:\.\d+){0,2})`)
	soft360BuDataRegex       = regexp.MustCompile(`(?s)<a[^>]*class="[^"]*normal-down-btn[^"]*"[^>]*bu-data="([^"]+)"|<a[^>]*bu-data="([^"]+)"[^>]*class="[^"]*normal-down-btn[^"]*"`)
	soft360H1NameRegex   = regexp.MustCompile(`(?s)<h1[^>]*class="[^"]*soft-name[^"]*"[^>]*>([^<]+)</h1>|<h1[^>]*>([^<]+)</h1>`)
	soft360TitleTagRegex = regexp.MustCompile(`(?s)<title>([^<_\-]+?)(?:\s*(?:正式版|免费下载|最新版|360软件宝库|下载).*?)?</title>`)
)

type Soft360Fetcher struct {
	eb      bus.EventBus
	cfg     *config.Config
	db      *database.DB
	syncSvc *service.SyncService
	client  *http.Client
}

func NewSoft360Fetcher(eb bus.EventBus, cfg *config.Config, db *database.DB, syncSvc *service.SyncService) *Soft360Fetcher {
	f := &Soft360Fetcher{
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

func (f *Soft360Fetcher) Name() string {
	return "360_soft"
}

func (f *Soft360Fetcher) handleSyncStart(ctx context.Context, event bus.Event) error {
	if !f.cfg.Sources.Soft360.Enabled {
		return nil
	}

	payload, ok := event.Payload.(*bus.SyncStartPayload)
	if !ok || payload == nil {
		return fmt.Errorf("invalid SyncStartPayload")
	}

	return f.Fetch(ctx, payload.BatchID, payload.TargetSoftwareIDs)
}

func (f *Soft360Fetcher) setHeaders(req *http.Request) {
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	req.Header.Set("Referer", "https://baoku.360.cn/")
}

// Decode360BuData 100% 逆向复刻 360 宝库前端 JS 普通下载解密算法
func Decode360BuData(buData string) string {
	parts := strings.Split(buData, "|||")
	var sb strings.Builder

	for _, part := range parts {
		if part == "" {
			sb.WriteString("/")
			continue
		}
		decodedBytes, err := base64.StdEncoding.DecodeString(part)
		if err != nil {
			sb.WriteString(part + "/")
		} else {
			sb.WriteString(string(decodedBytes) + "/")
		}
	}

	downloadURL := strings.TrimSuffix(sb.String(), "/")

	// 升级特定 CDN 域名为 HTTPS
	cdsDomains := []string{"cds-softdl.360tpcdn.com", "cds-big.360tpcdn.com", "cds.360tpcdn.com"}
	for _, domain := range cdsDomains {
		if strings.Contains(downloadURL, domain) {
			downloadURL = strings.ReplaceAll(downloadURL, "http://", "https://")
			break
		}
	}

	return downloadURL
}

// Fetch 实时按需（JIT）换取目标软件的官方纯净安装包直链并投递 RawMeta
func (f *Soft360Fetcher) Fetch(ctx context.Context, batchID string, targetIDs []string) error {
	targets := targetIDs
	if len(targets) == 0 && f.syncSvc != nil {
		subs, err := f.syncSvc.GetEnabledSubscriptions()
		if err == nil {
			for _, sub := range subs {
				if sub.Source == "360_soft" {
					targets = append(targets, sub.SoftwareID)
				}
			}
		}
	}

	var softTargets []string
	for _, id := range targets {
		if strings.HasPrefix(id, "360soft.") {
			softTargets = append(softTargets, id)
		}
	}

	if len(softTargets) == 0 {
		return nil
	}

	log.Printf("[Soft360Fetcher] Starting live JIT fetch for %d 360 apps in batch [%s]...", len(softTargets), batchID)

	for _, rawID := range softTargets {
		pureID := strings.TrimPrefix(rawID, "360soft.")
		canonicalID := "360soft." + pureID

		// 🛡️ 核心修复：解析前检查是否已被用户取消
		if downloader.IsTaskCanceled(canonicalID) || downloader.IsTaskCanceled(pureID) || downloader.IsTaskCanceled(rawID) {
			log.Printf("[Soft360Fetcher] 🛑 软件 [%s] 已被用户取消，跳过网络解析", canonicalID)
			downloader.GlobalProgress.Clear(canonicalID)
			continue
		}

		// 1. 从大盘检索已存的元数据（软件名、详情链接、图标、简介）
		var swName, latestVer, iconURL, desc, detailURL string
		err := f.db.QueryRow(`
			SELECT name, latest_version, icon_url, description, homepage 
			FROM tool_sync_catalog 
			WHERE id = ? LIMIT 1
		`, canonicalID).Scan(&swName, &latestVer, &iconURL, &desc, &detailURL)
		if err != nil {
			swName = "360Soft App " + pureID
			latestVer = "1.0.0"
		}

		// 2. 访问详情页提取 bu-data 并解密真实直链与真实名称
		dlURL, verName, liveDesc, livePlatform, liveName := f.getLiveSoftwareDetail(canonicalID, pureID, detailURL, 3)

		// 🛡️ 核心修复：解析后检查是否已被用户取消
		if downloader.IsTaskCanceled(canonicalID) || downloader.IsTaskCanceled(pureID) || downloader.IsTaskCanceled(rawID) {
			log.Printf("[Soft360Fetcher] 🛑 软件 [%s] 在抓取后检测到已被取消，丢弃直链", canonicalID)
			downloader.GlobalProgress.Clear(canonicalID)
			continue
		}

		if dlURL == "" {
			log.Printf("[Soft360Fetcher] ERROR: Failed to get live direct URL for 360 app [%s (%s)]", canonicalID, swName)
			f.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadFailed, &bus.DownloadFailedPayload{
				BatchID:      batchID,
				SoftwareID:   canonicalID,
				SoftwareName: swName,
				Stage:        "fetch",
				ErrorMsg:     "获取 360 官方实时纯净下载直链失败（可能已下架或页面结构变动）",
				FailedAt:     time.Now(),
			}))
			continue
		}

		// 名称智能修正：如果大盘名为空、是默认占位符或为纯数字，优先采用详情页提取的真实名称
		cleanSwName := strings.TrimSpace(swName)
		if liveName != "" {
			if cleanSwName == "" || strings.HasPrefix(cleanSwName, "360Soft App ") || cleanSwName == pureID || cleanSwName == "1" {
				swName = liveName
				_, _ = f.db.Exec(`UPDATE tool_sync_catalog SET name = ? WHERE id = ?`, liveName, canonicalID)
			}
		} else if cleanSwName == "" || cleanSwName == pureID || cleanSwName == "1" {
			if canonicalID == "360soft.1" {
				swName = "360安全卫士"
			} else {
				swName = "360软件 " + pureID
			}
			_, _ = f.db.Exec(`UPDATE tool_sync_catalog SET name = ? WHERE id = ?`, swName, canonicalID)
		}

		swName = strings.TrimSpace(swName)
		if swName == "" {
			swName = "360软件 " + pureID
		}

		effectiveVersion := choosePreferableVersion(latestVer, verName)
		if effectiveVersion != "" && effectiveVersion != latestVer {
			_, _ = f.db.Exec(`UPDATE tool_sync_catalog SET latest_version = ? WHERE id = ?`, effectiveVersion, canonicalID)
		}
		if liveDesc != "" {
			desc = liveDesc
		}

		// 3. 构建元数据载荷发布到 EventRawMetaReady
		metaMap := map[string]interface{}{
			"id":           canonicalID,
			"pure_id":      pureID,
			"name":         swName,
			"version":      effectiveVersion,
			"platform":     livePlatform,
			"download_url": dlURL,
			"icon_url":     iconURL,
			"desc":         desc,
		}
		rawBytes, _ := json.Marshal(metaMap)

		log.Printf("[Soft360Fetcher] Successfully fetched fresh live pure link for [%s (%s) %s]: %s",
			canonicalID, swName, effectiveVersion, dlURL)

		f.eb.Publish(ctx, bus.NewEvent(bus.EventRawMetaReady, &bus.RawMetaPayload{
			BatchID:      batchID,
			Source:       "360_soft",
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

// getLiveSoftwareDetail 请求详情页并解析 bu-data 与真实元数据
func (f *Soft360Fetcher) getLiveSoftwareDetail(canonicalID, pureID, detailURL string, retry int) (dlURL, verName, desc, platform, liveName string) {
	urlsToTry := []string{}
	if detailURL != "" {
		urlsToTry = append(urlsToTry, detailURL)
	}

	// 备选自动探测分类详情页
	for cat := range Soft360Categories {
		urlsToTry = append(urlsToTry, fmt.Sprintf("https://baoku.360.cn/%s/%s.html", cat, pureID))
	}

	for _, targetURL := range urlsToTry {
		for attempt := 1; attempt <= retry; attempt++ {
			req, err := http.NewRequest("GET", targetURL, nil)
			if err != nil {
				break
			}
			f.setHeaders(req)

			resp, err := f.client.Do(req)
			if err != nil {
				time.Sleep(time.Duration(300+rand.Intn(400)) * time.Millisecond)
				continue
			}

			bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
			resp.Body.Close()
			if err != nil || resp.StatusCode != http.StatusOK {
				break
			}

			htmlStr := string(bodyBytes)

			// 检查是否包含 normal-down-btn
			if m := soft360BuDataRegex.FindStringSubmatch(htmlStr); len(m) >= 2 {
				rawBuData := m[1]
				if rawBuData == "" && len(m) >= 3 {
					rawBuData = m[2]
				}
				if rawBuData != "" {
					dlURL = Decode360BuData(rawBuData)
				}
			}

			if dlURL != "" {
				verName, desc, platform, liveName = parse360DetailHTML(htmlStr, dlURL)
				return dlURL, verName, desc, platform, liveName
			}

			break
		}
	}

	return "", "", "", "", ""
}

// SyncCatalog 并发采集 360 宝库 18 个全量大分类元数据并入库 tool_sync_catalog
func (f *Soft360Fetcher) SyncCatalog(ctx context.Context) error {
	log.Println("[Soft360Fetcher] Starting robust full catalog sync for 18 360 categories...")
	startTime := time.Now()

	var mu sync.Mutex
	catalogMap := make(map[string]*domesticCatalogEntry)

	var wg sync.WaitGroup
	semaphore := make(chan struct{}, 3) // 3并发平稳防封采集

	for catSlug, catName := range Soft360Categories {
		wg.Add(1)
		go func(slug string, cname string) {
			defer wg.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			targetBase := fmt.Sprintf("https://baoku.360.cn/%s", slug)
			maxPages := 5 // 每个分类默认抓取前 5 页进行丰富沉淀

			for page := 1; page <= maxPages; page++ {
				select {
				case <-ctx.Done():
					return
				default:
				}

				pageURL := fmt.Sprintf("%s/", targetBase)
				if page > 1 {
					pageURL = fmt.Sprintf("%s_%d/", targetBase, page)
				}

				req, err := http.NewRequestWithContext(ctx, "GET", pageURL, nil)
				if err != nil {
					break
				}
				f.setHeaders(req)

				resp, err := f.client.Do(req)
				if err != nil {
					time.Sleep(1 * time.Second)
					continue
				}

				bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
				resp.Body.Close()
				if err != nil || resp.StatusCode != http.StatusOK {
					break
				}

				htmlContent := string(bodyBytes)
				// 仅在 mainList 容器内提取真实软件卡片，坚决排除顶部 headerLinkGroup 快捷导航
				listContent := htmlContent
				if ulMatch := soft360UlRegex.FindStringSubmatch(htmlContent); len(ulMatch) >= 5 {
					listContent = ulMatch[4]
				}

				itemMatches := soft360ItemRegex.FindAllStringSubmatch(listContent, -1)
				if len(itemMatches) == 0 {
					break
				}

				for _, match := range itemMatches {
					if len(match) < 3 {
						continue
					}
					rawHref := strings.TrimSpace(match[1])
					cardContent := match[2]

					detailURL := rawHref
					if !strings.HasPrefix(detailURL, "http") {
						detailURL = "https://baoku.360.cn" + detailURL
					}

					pureID := ""
					if idx := strings.LastIndex(rawHref, "/"); idx != -1 {
						idPart := rawHref[idx+1:]
						pureID = strings.TrimSuffix(idPart, ".html")
					}
					if pureID == "" {
						continue
					}

					canonicalID := "360soft." + pureID

					logoURL := ""
					if m := soft360LogoRegex.FindStringSubmatch(cardContent); len(m) >= 3 {
						if m[1] != "" {
							logoURL = m[1]
						} else {
							logoURL = m[2]
						}
					}
					if strings.HasPrefix(logoURL, "//") {
						logoURL = "https:" + logoURL
					}

					name := ""
					if m := soft360H3TitleRegex.FindStringSubmatch(cardContent); len(m) >= 2 {
						name = m[1]
					}
					desc := ""
					if m := soft360PTitleRegex.FindStringSubmatch(cardContent); len(m) >= 2 {
						desc = m[1]
					}
					size := ""
					if m := soft360SizeRegex.FindStringSubmatch(cardContent); len(m) >= 2 {
						size = strings.TrimSpace(m[1])
					}

					name = strings.TrimSpace(name)
					desc = strings.TrimSpace(desc)

					mu.Lock()
					if existing, exists := catalogMap[canonicalID]; exists {
						// 字段空值补全：若先前的项名称或描述为空，用当前完整项填补
						if existing.Name == "" && name != "" {
							existing.Name = name
						}
						if existing.Desc == "" && desc != "" {
							existing.Desc = desc
						}
						if existing.Size == "" && size != "" {
							existing.Size = size
						}
						if existing.IconURL == "" && logoURL != "" {
							existing.IconURL = logoURL
						}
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
							Name:       name,
							Version:    "最新版",
							Size:       size,
							Desc:       desc,
							IconURL:    logoURL,
							Categories: []string{cname},
							DetailURL:  detailURL,
						}
					}
					mu.Unlock()
				}

				time.Sleep(300 * time.Millisecond)
			}
			mu.Lock()
			currentTotal := len(catalogMap)
			mu.Unlock()
			LogProgress("⏳ [Soft360Fetcher] 分类 [%s] 采集完成 (当前累计 %d 款软件)", cname, currentTotal)
		}(catSlug, catName)
	}

	wg.Wait()

	for _, entry := range catalogMap {
		entryName := strings.TrimSpace(entry.Name)
		if entryName == "" || entryName == "1" {
			if entry.ID == "360soft.1" {
				entryName = "360安全卫士"
			} else {
				pureID := strings.TrimPrefix(entry.ID, "360soft.")
				entryName = "360软件 " + pureID
			}
		}
		entry.Name = entryName
	}

	existingVers := make(map[string]string)
	if vRows, vErr := f.db.Query(`SELECT id, COALESCE(latest_version, '') FROM tool_sync_catalog WHERE source = '360_soft'`); vErr == nil {
		for vRows.Next() {
			var vid, vver string
			if vRows.Scan(&vid, &vver) == nil {
				existingVers[vid] = vver
			}
		}
		vRows.Close()
	}
	if pruned := dedupeCatalogMapInPlace(catalogMap, existingVers, loadSubscribedCatalogIDs(f.db)); pruned > 0 {
		LogProgress("🧹 [Soft360Fetcher] 同名多条记录自动去重：淘汰 %d 条重复项，保留 %d 款主记录", pruned, len(catalogMap))
	}

	totalCollected := len(catalogMap)
	LogProgress("💾 [Soft360Fetcher] 19 个分类全部采集完毕，共 %d 款 360 软件。正在批量写入 SQLite...", totalCollected)

	tx, err := f.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin tx: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO tool_sync_catalog (
			id, name, publisher, latest_version, os, source, description, 
			homepage, icon_url, moniker, tags, norm_names, commands, raw_meta, update_time
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(id) DO UPDATE SET
			name = CASE WHEN excluded.name != '' THEN excluded.name ELSE tool_sync_catalog.name END,
			latest_version = CASE
				WHEN tool_sync_catalog.latest_version != '' AND tool_sync_catalog.latest_version != '最新版'
				     AND (excluded.latest_version = '' OR excluded.latest_version = '最新版')
				THEN tool_sync_catalog.latest_version
				ELSE excluded.latest_version
			END,
			icon_url = CASE WHEN excluded.icon_url != '' THEN excluded.icon_url ELSE tool_sync_catalog.icon_url END,
			description = CASE WHEN excluded.description != '' THEN excluded.description ELSE tool_sync_catalog.description END,
			homepage = excluded.homepage,
			tags = excluded.tags,
			norm_names = excluded.norm_names,
			raw_meta = excluded.raw_meta,
			update_time = CURRENT_TIMESTAMP
	`)
	if err != nil {
		return fmt.Errorf("failed to prepare stmt: %w", err)
	}
	defer stmt.Close()

	for _, entry := range catalogMap {
		entryName := entry.Name

		normNames := pinyin.GenerateIndex(entryName)
		tagsStr := strings.Join(entry.Categories, ",")

		rawMetaObj := map[string]interface{}{
			"id":         entry.ID,
			"name":       entryName,
			"categories": entry.Categories,
			"size":       entry.Size,
			"detail_url": entry.DetailURL,
		}
		rawMetaJSON, _ := json.Marshal(rawMetaObj)

		_, err := stmt.Exec(
			entry.ID,
			entryName,
			"360软件宝库",
			entry.Version,
			"windows",
			"360_soft",
			entry.Desc,
			entry.DetailURL,
			entry.IconURL,
			entry.ID,
			tagsStr,
			normNames,
			"",
			string(rawMetaJSON),
		)
		if err != nil {
			log.Printf("[Soft360Fetcher] Error inserting %s: %v", entry.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit catalog: %w", err)
	}

	if cleaned, cleanErr := CleanupDuplicateCatalogEntries(f.db, "360_soft"); cleanErr != nil {
		log.Printf("[Soft360Fetcher] Warning: failed to cleanup legacy duplicate entries: %v", cleanErr)
	} else if cleaned > 0 {
		LogProgress("🧹 [Soft360Fetcher] 已清理大盘历史残留的 %d 条同名重复记录", cleaned)
	}

	log.Printf("[Soft360Fetcher] Catalog sync completed successfully in %v. Total: %d apps.", time.Since(startTime), totalCollected)
	return nil
}

// extractVersionFromDownloadURL attempts to parse a numeric dotted version (e.g. 3.1.4 / 1.0.0.1001) from URL filename.
func extractVersionFromDownloadURL(dlURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(dlURL))
	if err != nil {
		return ""
	}
	base := filepath.Base(parsed.Path)
	if base == "" || base == "." || base == "/" {
		return ""
	}
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	matches := soft360URLVersionRegex.FindAllStringSubmatch(stem, -1)
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		cand := m[1]
		dotIdx := strings.IndexByte(cand, '.')
		if dotIdx <= 0 {
			continue
		}
		// 过滤明显像 8 位日期或超大整数前缀的片段
		major, err := strconv.Atoi(cand[:dotIdx])
		if err != nil || major > 9999 {
			continue
		}
		return cand
	}
	return ""
}

// parse360DetailHTML extracts version, description, platform, and display name from both
// baoku.360.cn's new bk-hero-meta layout and legacy detail-type layout.
func parse360DetailHTML(htmlStr, dlURL string) (verName, desc, platform, liveName string) {
	if m := soft360HeroVersionRegex.FindStringSubmatch(htmlStr); len(m) >= 2 {
		v := strings.TrimSpace(m[1])
		if !isPlaceholderVer(v) {
			verName = v
		}
	}
	if verName == "" {
		if m := soft360VersionRegex.FindStringSubmatch(htmlStr); len(m) >= 2 {
			v := strings.TrimSpace(m[1])
			if !isPlaceholderVer(v) {
				verName = v
			}
		}
	}
	if verName == "" && dlURL != "" {
		verName = extractVersionFromDownloadURL(dlURL)
	}

	if m := soft360HeroPlatformRegex.FindStringSubmatch(htmlStr); len(m) >= 2 {
		platform = strings.TrimSpace(m[1])
	}
	if platform == "" {
		if m := soft360PlatformRegex.FindStringSubmatch(htmlStr); len(m) >= 2 {
			platform = strings.TrimSpace(m[1])
		}
	}

	if m := soft360PTitleRegex.FindStringSubmatch(htmlStr); len(m) >= 2 {
		desc = strings.TrimSpace(m[1])
	}
	if desc == "" {
		if m := soft360MetaDescRegex.FindStringSubmatch(htmlStr); len(m) >= 2 {
			desc = strings.TrimSpace(m[1])
		}
	}

	if m := soft360H1NameRegex.FindStringSubmatch(htmlStr); len(m) >= 2 {
		if m[1] != "" {
			liveName = strings.TrimSpace(m[1])
		} else if len(m) >= 3 && m[2] != "" {
			liveName = strings.TrimSpace(m[2])
		}
	}
	if liveName == "" {
		if m := soft360TitleTagRegex.FindStringSubmatch(htmlStr); len(m) >= 2 {
			liveName = strings.TrimSpace(m[1])
		}
	}
	return verName, desc, platform, liveName
}

func isPlaceholderVer(v string) bool {
	lower := strings.ToLower(strings.TrimSpace(v))
	return lower == "" || lower == "latest" || lower == "最新版" || lower == "暂无" || lower == "未知"
}

func countVersionSegments(v string) int {
	clean := parser.CleanVersion(strings.TrimSpace(v))
	if clean == "" {
		return 0
	}
	return len(strings.Split(clean, "."))
}

// choosePreferableVersion preserves longer/more-detailed versions (e.g. 12.1.0.28043 or 1.0.0.0)
// against being overwritten by truncated display versions (e.g. 12.1 or 1.0) or placeholders,
// while still accepting genuine upstream upgrades (e.g. 13.0 > 12.1.0.28043).
func choosePreferableVersion(existingVer, incomingVer string) string {
	existing := strings.TrimSpace(existingVer)
	incoming := strings.TrimSpace(incomingVer)
	if isPlaceholderVer(existing) {
		if !isPlaceholderVer(incoming) {
			return incoming
		}
		if existing != "" {
			return existing
		}
		return incoming
	}
	if isPlaceholderVer(incoming) {
		return existing
	}

	cmp := parser.CompareVersions(existing, incoming)
	if cmp > 0 {
		return existing
	}
	if cmp == 0 && countVersionSegments(existing) > countVersionSegments(incoming) {
		return existing
	}
	return incoming
}
