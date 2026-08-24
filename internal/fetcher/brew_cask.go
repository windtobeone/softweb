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
	Token      string                   `json:"token"`
	Name       []string                 `json:"name"`
	Desc       string                   `json:"desc"`
	Homepage   string                   `json:"homepage"`
	Version    string                   `json:"version"`
	URL        string                   `json:"url"`
	SHA256     string                   `json:"sha256"`
	Variations map[string]CaskVariation `json:"variations,omitempty"`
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
	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        50,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     60 * time.Second,
	}

	if cfg.Sync.Proxy != "" {
		if proxyURL, err := url.Parse(cfg.Sync.Proxy); err == nil {
			transport.Proxy = http.ProxyURL(proxyURL)
		}
	}

	f := &BrewCaskFetcher{
		eb:      eb,
		cfg:     cfg,
		db:      db,
		syncSvc: syncSvc,
		client: &http.Client{
			Transport: transport,
			Timeout:   60 * time.Second,
		},
	}

	if eb != nil {
		eb.Subscribe(bus.EventSyncStart, f.handleSyncStart)
	}

	return f
}

func (f *BrewCaskFetcher) Name() string {
	return "brew_cask"
}

func (f *BrewCaskFetcher) handleSyncStart(ctx context.Context, event bus.Event) error {
	if !f.cfg.Sources.BrewCask.Enabled {
		return nil
	}

	payload, ok := event.Payload.(*bus.SyncStartPayload)
	if !ok || payload == nil {
		return fmt.Errorf("invalid SyncStartPayload")
	}

	return f.Fetch(ctx, payload.BatchID, payload.TargetSoftwareIDs)
}

// Fetch 拉取指定 macOS Cask 目标软件的元数据
func (f *BrewCaskFetcher) Fetch(ctx context.Context, batchID string, targetIDs []string) error {
	var brewTargets []string
	if len(targetIDs) > 0 {
		for _, id := range targetIDs {
			if strings.HasPrefix(id, "qqsoft.") || isAllDigits(id) {
				continue
			}
			var src string
			_ = f.db.QueryRow(`SELECT source FROM tool_sync_catalog WHERE id = ? LIMIT 1`, id).Scan(&src)
			if src == "brew_cask" {
				brewTargets = append(brewTargets, id)
			}
		}
		if len(brewTargets) == 0 {
			return nil
		}
	} else if f.syncSvc != nil {
		subs, err := f.syncSvc.GetEnabledSubscriptions()
		if err == nil {
			for _, sub := range subs {
				if sub.OS == "macOS" || sub.Source == "brew_cask" {
					brewTargets = append(brewTargets, sub.SoftwareID)
				}
			}
		}
		if len(brewTargets) == 0 {
			return nil
		}
	}

	targets := brewTargets
	log.Printf("[BrewCaskFetcher] Starting fetch for %d macOS targets in batch [%s]...", len(targets), batchID)

	targetMap := make(map[string]bool)
	for _, t := range targets {
		targetMap[strings.ToLower(t)] = true
	}

	casks, err := f.fetchCaskIndex(ctx)
	if err != nil {
		log.Printf("[BrewCaskFetcher] Failed to fetch cask index: %v", err)
		f.eb.Publish(ctx, bus.NewEvent(bus.EventMetaRefreshFailed, &bus.MetaRefreshFailedPayload{
			Source:      "brew_cask",
			RepoURL:     f.cfg.Sources.BrewCask.APIURL,
			ErrorMsg:    err.Error(),
			UsingCache:  false,
			TriggeredAt: time.Now(),
		}))

		for _, t := range targets {
			f.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadFailed, &bus.DownloadFailedPayload{
				BatchID:      batchID,
				SoftwareID:   t,
				SoftwareName: t,
				Stage:        "fetch",
				ErrorMsg:     fmt.Sprintf("拉取清华 Homebrew Cask 镜像索引失败: %v", err),
				FailedAt:     time.Now(),
			}))
		}
		return err
	}

	foundMap := make(map[string]bool)
	for _, cask := range casks {
		if targetMap[strings.ToLower(cask.Token)] {
			foundMap[strings.ToLower(cask.Token)] = true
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
	log.Println("[BrewCaskFetcher] Fetching macOS Cask index to populate tool_sync_catalog...")

	casks, err := f.fetchCaskIndex(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch cask index: %w", err)
	}

	log.Printf("[BrewCaskFetcher] Processing %d casks from mirror...", len(casks))

	var catalogBatch []*model.SyncCatalog
	for _, c := range casks {
		name := formatCaskDisplayName(c)

		if parser.IsStableVersion(c.Version) {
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

	log.Println("[BrewCaskFetcher] Finished syncing macOS Cask catalog.")
	return nil
}


func (f *BrewCaskFetcher) fetchCaskIndex(ctx context.Context) ([]CaskItem, error) {
	primaryURL := f.cfg.Sources.BrewCask.APIURL
	if primaryURL == "" {
		primaryURL = "https://mirrors.tuna.tsinghua.edu.cn/homebrew-bottles/api/cask.json"
	}
	fallbackURL := "https://formulae.brew.sh/api/cask.json"

	data, err := f.httpGetWithFallback(ctx, primaryURL, fallbackURL)
	if err != nil {
		return nil, err
	}

	var casks []CaskItem
	if err := json.Unmarshal(data, &casks); err != nil {
		return nil, fmt.Errorf("failed to unmarshal cask json: %w", err)
	}

	return casks, nil
}

func (f *BrewCaskFetcher) httpGetWithFallback(ctx context.Context, primary, fallback string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, primary, nil)
	if err == nil {
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) soft-sync/1.0")
		resp, err := f.client.Do(req)
		if err == nil && resp.StatusCode == http.StatusOK {
			defer resp.Body.Close()
			return io.ReadAll(resp.Body)
		}
		if resp != nil {
			resp.Body.Close()
		}
	}

	log.Printf("[BrewCaskFetcher] Primary mirror %s failed, falling back to %s...", primary, fallback)
	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, fallback, nil)
	if err != nil {
		return nil, err
	}
	req2.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) soft-sync/1.0")
	resp2, err := f.client.Do(req2)
	if err != nil {
		return nil, fmt.Errorf("both primary and fallback cask endpoints failed: %w", err)
	}
	defer resp2.Body.Close()

	if resp2.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cask endpoint returned HTTP %s", resp2.Status)
	}

	return io.ReadAll(resp2.Body)
}
