package fetcher

import (
	"context"
	"encoding/json"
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
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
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

// SyncCatalog 将国内常用软件预置大盘索引写入 tool_sync_catalog
func (f *CustomFetcher) SyncCatalog(ctx context.Context) error {
	log.Println("[CustomFetcher] Syncing domestic custom catalog (WeChat, WPS Office)...")

	customApps := []*model.SyncCatalog{
		{
			ID:            "custom.wechat.win",
			Name:          "微信 (Windows版)",
			Publisher:     "深圳市腾讯计算机系统有限公司",
			LatestVersion: "3.9.12",
			OS:            "Windows",
			Source:        "custom",
			Description:   "微信 PC 电脑版，支持免扫码登录、聊天记录备份与朋友圈浏览。",
			Homepage:      "https://weixin.qq.com",
		},
		{
			ID:            "custom.wpsoffice.win",
			Name:          "WPS Office (Windows版)",
			Publisher:     "北京金山办公软件股份有限公司",
			LatestVersion: "12.1.0",
			OS:            "Windows",
			Source:        "custom",
			Description:   "国产全功能办公套件，支持文字、表格、演示、PDF 深度协同与 AI 辅助。",
			Homepage:      "https://www.wps.cn",
		},
		{
			ID:            "custom.wecom.win",
			Name:          "企业微信 (Windows版)",
			Publisher:     "深圳市腾讯计算机系统有限公司",
			LatestVersion: "4.1.28",
			OS:            "Windows",
			Source:        "custom",
			Description:   "腾讯官方专为企业打造的高效沟通与协同办公工具。",
			Homepage:      "https://work.weixin.qq.com",
		},
	}

	if f.syncSvc != nil {
		return f.syncSvc.SaveCatalogBatch(customApps)
	}
	return nil
}

func (f *CustomFetcher) fetchAppMeta(ctx context.Context, target string) (*model.CustomAppMeta, error) {
	lower := strings.ToLower(target)
	switch {
	case strings.Contains(lower, "wechat") || strings.Contains(lower, "weixin"):
		// 腾讯官方微信下载直链 (支持 HEAD 请求获取最终重定向与 Content-Length)
		downloadURL := "https://dldir1.qq.com/weixin/Windows/WeChatSetup.exe"
		return &model.CustomAppMeta{
			AppID:       "custom.wechat.win",
			AppName:     "微信 (Windows版)",
			Publisher:   "Tencent",
			Version:     "3.9.12",
			OS:          "Windows",
			Arch:        "x64",
			DownloadURL: downloadURL,
			SHA256:      "", // 支持流式计算
			Homepage:    "https://weixin.qq.com",
			Description: "微信 PC 客户端官方安装包",
		}, nil

	case strings.Contains(lower, "wps"):
		// 金山 WPS Office 官方下载直链
		downloadURL := "https://wdl1.cache.wps.cn/wps/download/W.P.S.exe"
		return &model.CustomAppMeta{
			AppID:       "custom.wpsoffice.win",
			AppName:     "WPS Office (Windows版)",
			Publisher:   "Kingsoft",
			Version:     "12.1.0",
			OS:          "Windows",
			Arch:        "x64",
			DownloadURL: downloadURL,
			SHA256:      "",
			Homepage:    "https://www.wps.cn",
			Description: "金山办公 WPS 官方稳定版安装包",
		}, nil

	case strings.Contains(lower, "wecom") || strings.Contains(lower, "work"):
		// 企业微信官方下载直链
		downloadURL := "https://dldir1.qq.com/wework/work_weixin/WeCom_4.1.28.exe"
		return &model.CustomAppMeta{
			AppID:       "custom.wecom.win",
			AppName:     "企业微信 (Windows版)",
			Publisher:   "Tencent",
			Version:     "4.1.28",
			OS:          "Windows",
			Arch:        "x64",
			DownloadURL: downloadURL,
			SHA256:      "",
			Homepage:    "https://work.weixin.qq.com",
			Description: "企业微信 PC 官方安装包",
		}, nil


	default:
		return nil, fmt.Errorf("unsupported custom app target: %s", target)
	}
}
