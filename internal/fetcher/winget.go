package fetcher

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/model"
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
	cloudAPIURL := ""
	if f.cfg != nil {
		f.cfg.RLock()
		cloudAPIURL = strings.TrimSpace(f.cfg.Sources.Winget.APIURL)
		f.cfg.RUnlock()
	}
	hasCloudAPI := cloudAPIURL != ""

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
	cloudRefreshedInBatch := false
	for _, targetID := range targets {
		rawMeta, err := f.ReadSoftwareRawMeta(batchID, targetID)
		if err != nil && isTargeted {
			if hasCloudAPI {
				if !cloudRefreshedInBatch {
					cloudRefreshedInBatch = true
					log.Printf("[WingetFetcher] 软件 [%s] 本地 raw_meta 缺失，优先通过云端聚合源 [%s] 补齐索引...", targetID, cloudAPIURL)
					if syncErr := f.syncCatalogFromCloudAPI(ctx, cloudAPIURL); syncErr != nil {
						log.Printf("[WingetFetcher] Cloud API backfill failed for [%s]: %v", targetID, syncErr)
					}
				}
				rawMeta, err = f.ReadSoftwareRawMeta(batchID, targetID)
			} else {
				// 仅在未配置云端聚合源时，按需触发一次本地 Git 兜底拉取
				log.Printf("[WingetFetcher] 软件 [%s] 本地清单未命中，正在执行按需 Git 兜底...", targetID)
				_, _, _ = f.updateGitRepo(ctx)
				rawMeta, err = f.ReadSoftwareRawMeta(batchID, targetID)
			}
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

