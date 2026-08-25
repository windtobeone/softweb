package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"


	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/model"
	"softweb/internal/service"
)

type CustomFetcher struct {
	eb      bus.EventBus
	cfg     *config.Config
	db      *database.DB

	syncSvc *service.SyncService
	client  *http.Client
}

func NewCustomFetcher(eb bus.EventBus, cfg *config.Config, db *database.DB, syncSvc *service.SyncService) *CustomFetcher {
	f := &CustomFetcher{
		eb:      eb,
		cfg:     cfg,
		db:      db,
		syncSvc: syncSvc,
		client:  NewPooledHTTPClient(30*time.Second, cfg.Sync.Proxy),
	}

	if eb != nil {
		eb.Subscribe(bus.EventSyncStart, f.handleSyncStart)
	}

	return f
}

func (f *CustomFetcher) Name() string {
	return "custom"
}

func (f *CustomFetcher) handleSyncStart(ctx context.Context, event bus.Event) error {
	if !f.cfg.Sources.Custom.Enabled {
		return nil
	}

	payload, ok := event.Payload.(*bus.SyncStartPayload)
	if !ok || payload == nil {
		return fmt.Errorf("invalid SyncStartPayload")
	}

	return f.Fetch(ctx, payload.BatchID, payload.TargetSoftwareIDs)
}

// Fetch 抓取国内常用软件（微信、WPS等）最新下载元数据
func (f *CustomFetcher) Fetch(ctx context.Context, batchID string, targetIDs []string) error {
	targets := targetIDs
	if len(targets) == 0 && f.syncSvc != nil {
		subs, err := f.syncSvc.GetEnabledSubscriptions()
		if err == nil {
			for _, sub := range subs {
				if sub.Source == "custom" {
					targets = append(targets, sub.SoftwareID)
				}
			}
		}
	}

	if len(targets) == 0 {
		return nil
	}

	log.Printf("[CustomFetcher] Starting fetch for %d custom domestic apps in batch [%s]...", len(targets), batchID)

	for _, target := range targets {
		appMeta, err := f.fetchAppMeta(ctx, target)
		if err != nil {
			log.Printf("[CustomFetcher] Warning: failed to fetch custom meta for [%s]: %v", target, err)
			continue
		}

		rawBytes, _ := json.Marshal(appMeta)
		f.eb.Publish(ctx, bus.NewEvent(bus.EventRawMetaReady, &bus.RawMetaPayload{
			BatchID:      batchID,
			Source:       "custom",
			SoftwareID:   appMeta.AppID,
			SoftwareName: appMeta.AppName,
			RawBytes:     rawBytes,
			Format:       "json",
			MetaVersion:  appMeta.Version,
			CreatedAt:    time.Now(),
		}))
	}

	return nil
}

// SyncCatalog 清空旧版硬编码规则（所有软件统一走 Winget 与 Homebrew 全量官方大盘）
func (f *CustomFetcher) SyncCatalog(ctx context.Context) error {
	log.Println("[CustomFetcher] Custom domestic source is disabled/cleared.")
	return nil
}

func (f *CustomFetcher) fetchAppMeta(ctx context.Context, target string) (*model.CustomAppMeta, error) {
	return nil, fmt.Errorf("custom domestic source [%s] has been deprecated/cleared", target)
}

