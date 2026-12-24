package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"softweb/internal/bus"

	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/model"
	"softweb/internal/parser"
	"softweb/internal/pinyin"
	"softweb/internal/service"
)


type CaskItem struct {
	Token         string                   `json:"token"`
	Name          []string                 `json:"name"`
	Desc          string                   `json:"desc"`
	Homepage      string                   `json:"homepage"`
	Version       string                   `json:"version"`
	URL           string                   `json:"url"`
	SHA256        string                   `json:"sha256"`
	Disabled      bool                     `json:"disabled,omitempty"`
	DisableReason string                   `json:"disable_reason,omitempty"`
	DisableDate   string                   `json:"disable_date,omitempty"`
	Variations    map[string]CaskVariation `json:"variations,omitempty"`
}

type CaskVariation struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

type BrewCaskFetcher struct {
	eb      bus.EventBus
	cfg     *config.Config
	db      *database.DB
	syncSvc *service.SyncService
	client  *http.Client
}

func NewBrewCaskFetcher(eb bus.EventBus, cfg *config.Config, db *database.DB, syncSvc *service.SyncService) *BrewCaskFetcher {
	f := &BrewCaskFetcher{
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

func (f *BrewCaskFetcher) Name() string {
	return "brew_cask"
}

// handleSyncStart 响应 EventSyncStart 事件
func (f *BrewCaskFetcher) handleSyncStart(ctx context.Context, event bus.Event) error {
	f.cfg.RLock()
	enabled := f.cfg.Sources.BrewCask.Enabled
	f.cfg.RUnlock()
	if !enabled {
		return nil
	}

	payload, ok := event.Payload.(*bus.SyncStartPayload)
	if !ok || payload == nil {
		return fmt.Errorf("invalid SyncStartPayload")
	}

	return f.Fetch(ctx, payload.BatchID, payload.TargetSoftwareIDs)
}

func (f *BrewCaskFetcher) publishCaskRawMeta(ctx context.Context, batchID string, cask CaskItem) {
	rawBytes, _ := json.Marshal(cask)
	name := formatCaskDisplayName(cask)
	f.eb.Publish(ctx, bus.NewEvent(bus.EventRawMetaReady, &bus.RawMetaPayload{
		BatchID:      batchID,
		Source:       "brew_cask",
		SoftwareID:   cask.Token,
		SoftwareName: name,
		RawBytes:     rawBytes,
		Format:       "json",
		MetaVersion:  cask.Version,
		CreatedAt:    time.Now(),
	}))
}

// readCaskFromLocalCatalog 从本地大盘 raw_meta 缓存中读取 Cask 元数据作为容错降级
func (f *BrewCaskFetcher) readCaskFromLocalCatalog(token string) (*CaskItem, bool) {
	if f.db == nil || strings.TrimSpace(token) == "" {
		return nil, false
	}
	var rawMeta string
	err := f.db.QueryRow(
		`SELECT COALESCE(raw_meta, '') FROM tool_sync_catalog WHERE LOWER(id) = LOWER(?) AND source = 'brew_cask' LIMIT 1`,
		token,
	).Scan(&rawMeta)
	if err != nil || strings.TrimSpace(rawMeta) == "" {
		return nil, false
	}
	var cask CaskItem
	if err := json.Unmarshal([]byte(rawMeta), &cask); err != nil {
		return nil, false
	}
	if cask.Token == "" {
		cask.Token = token
	}
	if cask.URL == "" && len(cask.Variations) == 0 {
		return nil, false
	}
	return &cask, true
}

// Fetch 拉取指定 macOS Cask 目标软件的元数据
func (f *BrewCaskFetcher) Fetch(ctx context.Context, batchID string, targetIDs []string) error {
	brewTargets := filterTargetsBySource(
		f.db,
		f.syncSvc,
		targetIDs,
		"brew_cask",
		nil,
		func(sub *model.SyncSubscription) bool {
			return sub.Source == "brew_cask" || (sub.Source == "" && sub.OS == "macOS")
		},
	)
	if len(brewTargets) == 0 {
		return nil
	}

	targets := brewTargets
	log.Printf("[BrewCaskFetcher] Starting fetch for %d macOS targets in batch [%s]...", len(targets), batchID)

	// 少量目标（单包/小批量，≤20 款）优先走 2~3 KB 单包轻量 API，避免反复下载 20MB 全量 cask.json；
	// 若单包镜像临时不可达，自动降级复用本地大盘 raw_meta 缓存。
	if len(targets) <= 20 {
		for _, token := range targets {
			cask, err := f.fetchSingleCask(ctx, token)
			if err != nil {
				if cached, ok := f.readCaskFromLocalCatalog(token); ok {
					log.Printf("[BrewCaskFetcher] Single-cask API failed for [%s] (%v), falling back to local catalog cache (v%s)", token, err, cached.Version)
					f.publishCaskRawMeta(ctx, batchID, *cached)
					continue
				}
				log.Printf("[BrewCaskFetcher] Failed to fetch single cask [%s]: %v", token, err)
				f.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadFailed, &bus.DownloadFailedPayload{
					BatchID:      batchID,
					SoftwareID:   token,
					SoftwareName: token,
					Stage:        "fetch",
					ErrorMsg:     fmt.Sprintf("拉取 Homebrew Cask 单包元数据失败: %v", err),
					FailedAt:     time.Now(),
				}))
				continue
			}
			f.publishCaskRawMeta(ctx, batchID, *cask)
		}
		return nil
	}

	targetMap := make(map[string]bool)
	for _, t := range targets {
		targetMap[strings.ToLower(t)] = true
	}

	casks, err := f.fetchCaskIndex(ctx)
	if err != nil {
		log.Printf("[BrewCaskFetcher] Failed to fetch cask index: %v", err)
		usedCache := false
		for _, t := range targets {
			if cached, ok := f.readCaskFromLocalCatalog(t); ok {
				usedCache = true
				f.publishCaskRawMeta(ctx, batchID, *cached)
			} else {
				f.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadFailed, &bus.DownloadFailedPayload{
					BatchID:      batchID,
					SoftwareID:   t,
					SoftwareName: t,
					Stage:        "fetch",
					ErrorMsg:     fmt.Sprintf("拉取 Homebrew Cask 镜像索引失败: %v", err),
					FailedAt:     time.Now(),
				}))
			}
		}

		f.cfg.RLock()
		apiURL := f.cfg.Sources.BrewCask.APIURL
		f.cfg.RUnlock()
		f.eb.Publish(ctx, bus.NewEvent(bus.EventMetaRefreshFailed, &bus.MetaRefreshFailedPayload{
			Source:      "brew_cask",
			RepoURL:     apiURL,
			ErrorMsg:    err.Error(),
			UsingCache:  usedCache,
			TriggeredAt: time.Now(),
		}))
		return err
	}

	foundMap := make(map[string]bool)
	for _, cask := range casks {
		if targetMap[strings.ToLower(cask.Token)] {
			foundMap[strings.ToLower(cask.Token)] = true
			f.publishCaskRawMeta(ctx, batchID, cask)
		}
	}

	// 对于在 Homebrew 官方源中未收录的目标，发出明确的失败原因
	for _, t := range targets {
		if !foundMap[strings.ToLower(t)] {
			f.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadFailed, &bus.DownloadFailedPayload{
				BatchID:      batchID,
				SoftwareID:   t,
				SoftwareName: t,
				Stage:        "fetch",
				ErrorMsg:     fmt.Sprintf("在 Homebrew Cask 官方源中未检索到此软件 [%s]", t),
				FailedAt:     time.Now(),
			}))
		}
	}

	return nil
}

// formatCaskDisplayName 提取并聚合多别名与中文官方名称
func formatCaskDisplayName(c CaskItem) string {
	if len(c.Name) == 0 || (len(c.Name) == 1 && c.Name[0] == "") {
		return c.Token
	}

	var uniqueNames []string
	seen := make(map[string]bool)
	var chineseName string
	var englishName string

	for _, n := range c.Name {
		n = strings.TrimSpace(n)
		if n == "" || seen[strings.ToLower(n)] {
			continue
		}
		seen[strings.ToLower(n)] = true
		uniqueNames = append(uniqueNames, n)

		// 探测是否含有中文字符
		hasChinese := false
		for _, r := range n {
			if unicode.Is(unicode.Han, r) {
				hasChinese = true
				break
			}
		}
		if hasChinese && chineseName == "" {
			chineseName = n
		} else if !hasChinese && englishName == "" {
			englishName = n
		}
	}

	if len(uniqueNames) == 0 {
		return c.Token
	}

	// 如果同时包含中文名与英文名，中文名优先呈现: 如 "微信输入法 (WeType)" 或 "企业微信 (WeChat Work)"
	if chineseName != "" && englishName != "" && !strings.EqualFold(chineseName, englishName) {
		return fmt.Sprintf("%s (%s)", chineseName, englishName)
	}

	return strings.Join(uniqueNames, " / ")
}

// SyncCatalog 请求清华/中科大/官方 Cask 镜像并将全量 5000+ 款 Mac 软件大盘入库
func (f *BrewCaskFetcher) SyncCatalog(ctx context.Context) error {
	LogProgress("⏳ [BrewCaskFetcher] 正在从镜像站拉取 Homebrew Cask 官方索引源...")

	casks, err := f.fetchCaskIndex(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch cask index: %w", err)
	}

	LogProgress("💾 [BrewCaskFetcher] 成功解析 %d 款 Mac 软件包，正在批量同步至大盘数据库...", len(casks))

	var catalogBatch []*model.SyncCatalog
	var disabledTokens []string
	for _, c := range casks {
		if c.Disabled {
			if tok := strings.TrimSpace(c.Token); tok != "" {
				disabledTokens = append(disabledTokens, tok)
			}
			continue
		}

		name := formatCaskDisplayName(c)

		if parser.IsStableVersion(c.Version) {
			rawBytes, _ := json.Marshal(c)
			catalogBatch = append(catalogBatch, &model.SyncCatalog{
				ID:            c.Token,
				Name:          name,
				Publisher:     "Homebrew Cask Community",
				LatestVersion: c.Version,
				OS:            "macOS",
				Source:        "brew_cask",
				Description:   c.Desc,
				Homepage:      c.Homepage,
				NormNames:     pinyin.GenerateIndex(name),
				RawMeta:       string(rawBytes),
			})
		}

		if len(catalogBatch) >= 500 {
			if f.syncSvc != nil {
				_ = f.syncSvc.SaveCatalogBatch(catalogBatch)
			}
			catalogBatch = catalogBatch[:0]
		}
	}

	if len(catalogBatch) > 0 && f.syncSvc != nil {
		_ = f.syncSvc.SaveCatalogBatch(catalogBatch)
	}

	prunedDisabled, cleanErr := CleanupDisabledBrewCatalogEntries(f.db, disabledTokens)
	if cleanErr != nil {
		log.Printf("[BrewCaskFetcher] Warning: failed to prune disabled brew casks: %v", cleanErr)
	} else if len(disabledTokens) > 0 || prunedDisabled > 0 {
		LogProgress("🧹 [BrewCaskFetcher] 已过滤 %d 款官方已停用软件，清理历史失效条目 %d 条（已订阅项已豁免保护）", len(disabledTokens), prunedDisabled)
	}

	LogProgress("✅ [BrewCaskFetcher] Homebrew Cask 大盘目录全部同步入库完毕！")
	return nil
}


func (f *BrewCaskFetcher) configuredAPIURL() string {
	if f.cfg == nil {
		return ""
	}
	f.cfg.RLock()
	apiURL := strings.TrimSpace(f.cfg.Sources.BrewCask.APIURL)
	f.cfg.RUnlock()
	return apiURL
}

func buildSingleCaskEndpoints(primaryIndexURL, token string) []string {
	escaped := url.PathEscape(strings.TrimSpace(token))
	candidates := make([]string, 0, 4)
	seen := make(map[string]bool)
	add := func(u string) {
		if u != "" && !seen[u] {
			seen[u] = true
			candidates = append(candidates, u)
		}
	}

	if strings.HasSuffix(primaryIndexURL, "/cask.json") {
		add(strings.TrimSuffix(primaryIndexURL, "/cask.json") + "/cask/" + escaped + ".json")
	}
	add("https://mirrors.tuna.tsinghua.edu.cn/homebrew-bottles/api/cask/" + escaped + ".json")
	add("https://mirrors.ustc.edu.cn/homebrew-bottles/api/cask/" + escaped + ".json")
	add("https://formulae.brew.sh/api/cask/" + escaped + ".json")
	return candidates
}

func (f *BrewCaskFetcher) fetchSingleCask(ctx context.Context, token string) (*CaskItem, error) {
	endpoints := buildSingleCaskEndpoints(f.configuredAPIURL(), token)
	data, err := f.httpGetEndpoints(ctx, endpoints, 2<<20, 15*time.Second)
	if err != nil {
		return nil, err
	}
	var cask CaskItem
	if err := json.Unmarshal(data, &cask); err != nil {
		return nil, fmt.Errorf("failed to unmarshal single cask json: %w", err)
	}
	if cask.Token == "" {
		cask.Token = token
	}
	return &cask, nil
}

func (f *BrewCaskFetcher) fetchCaskIndex(ctx context.Context) ([]CaskItem, error) {
	primaryURL := f.configuredAPIURL()
	if primaryURL == "" {
		primaryURL = "https://mirrors.tuna.tsinghua.edu.cn/homebrew-bottles/api/cask.json"
	}
	endpoints := make([]string, 0, 3)
	seen := make(map[string]bool)
	for _, u := range []string{
		primaryURL,
		"https://mirrors.ustc.edu.cn/homebrew-bottles/api/cask.json",
		"https://formulae.brew.sh/api/cask.json",
	} {
		if u != "" && !seen[u] {
			seen[u] = true
			endpoints = append(endpoints, u)
		}
	}

	data, err := f.httpGetEndpoints(ctx, endpoints, 64<<20, 60*time.Second)
	if err != nil {
		return nil, err
	}

	var casks []CaskItem
	if err := json.Unmarshal(data, &casks); err != nil {
		return nil, fmt.Errorf("failed to unmarshal cask json: %w", err)
	}

	return casks, nil
}

func (f *BrewCaskFetcher) httpGetEndpoints(ctx context.Context, endpoints []string, maxBytes int64, perAttemptTimeout time.Duration) ([]byte, error) {
	var errs []string
	for idx, endpoint := range endpoints {
		attemptCtx, cancel := context.WithTimeout(ctx, perAttemptTimeout)
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, endpoint, nil)
		if err != nil {
			cancel()
			errs = append(errs, fmt.Sprintf("%s: %v", endpoint, err))
			continue
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) soft-sync/1.0")
		resp, err := f.client.Do(req)
		if err != nil {
			cancel()
			errs = append(errs, fmt.Sprintf("%s: %v", endpoint, err))
			if idx < len(endpoints)-1 {
				log.Printf("[BrewCaskFetcher] Endpoint %s failed (%v), trying next mirror...", endpoint, err)
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			status := resp.Status
			resp.Body.Close()
			cancel()
			errs = append(errs, fmt.Sprintf("%s: HTTP %s", endpoint, status))
			if idx < len(endpoints)-1 {
				log.Printf("[BrewCaskFetcher] Endpoint %s returned HTTP %s, trying next mirror...", endpoint, status)
			}
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
		resp.Body.Close()
		cancel()
		if readErr != nil {
			errs = append(errs, fmt.Sprintf("%s: read error: %v", endpoint, readErr))
			if idx < len(endpoints)-1 {
				log.Printf("[BrewCaskFetcher] Endpoint %s read failed (%v), trying next mirror...", endpoint, readErr)
			}
			continue
		}
		return body, nil
	}
	return nil, fmt.Errorf("all cask endpoints failed: %s", strings.Join(errs, " | "))
}
