package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/coordinator"
	"softweb/internal/database"
	"softweb/internal/downloader"
	"softweb/internal/fetcher"
	"softweb/internal/ingester_client"
	"softweb/internal/logger"
	"softweb/internal/notify"
	"softweb/internal/parser"
	"softweb/internal/scheduler"
	"softweb/internal/service"
	"softweb/internal/storage"
	"softweb/internal/watchdog"
)

const AppVersion = "v1.0.0"

func main() {
	configPath := flag.String("config", "config.yaml", "配置文件路径")
	runOnce := flag.Bool("run-once", false, "单次运行模式 (执行一轮同步后退出)")
	targetsFlag := flag.String("targets", "", "指定同步的软件ID列表 (逗号分隔，如: 7zip.7zip,Microsoft.VisualStudioCode)")
	syncCatalog := flag.Bool("sync-catalog", false, "仅扫描本地元数据并更新大盘表 tool_sync_catalog 后退出")
	sourceFlag := flag.String("source", "", "指定扫描数据源 (支持: 360, qq, winget, brew, custom 或留空表示全量)")
	showVer := flag.Bool("version", false, "查看版本号")
	flag.Parse()

	if *showVer {
		fmt.Printf("soft-sync %s (Cross-Platform Software Sync Engine)\n", AppVersion)
		return
	}

	log.Println("==================================================================")
	log.Printf("  soft-sync %s - 全平台软件自动化同步引擎 (Sync Engine)  \n", AppVersion)
	log.Println("==================================================================")

	// 1. 加载全局配置
	cfg, err := config.LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("[Config] Failed to load config: %v", err)
	}
	log.Printf("[Config] Storage root: %s", cfg.Storage.RootDir)
	log.Printf("[Config] SoftWeb Ingest URL: %s", cfg.Webhook.SoftWebIngestURL)
	log.Printf("[Config] Winget Cache Dir: %s", cfg.Sources.Winget.CacheDir)
	log.Printf("[Config] Max Concurrency: %d", cfg.Sync.Concurrency)

	// 2. 初始化 SQLite 状态数据库
	db, err := database.InitDB(cfg)
	if err != nil {
		log.Fatalf("[Database] Failed to init database: %v", err)
	}
	defer db.Close()

	// 启动自愈看门狗：自动扫描并修复因断电、崩溃遗留的死锁任务与日志
	watchdog.RecoverStartupState(db, cfg)

	// 3. 初始化事件驱动总线 (EventBus)
	eb := bus.NewEventBus(cfg.Sync.Concurrency * 10)
	defer eb.Close()

	// 4. 注册全局事件日志记录器
	logger.NewEventLogger(eb)

	// 5. 初始化业务组件并挂载到 EventBus
	storageSvc := service.NewStorageService(cfg)
	softwareSvc := service.NewSoftwareService(db, storageSvc, cfg)
	syncSvc := service.NewSyncService(db, storageSvc, softwareSvc, cfg)

	// Fetchers: Winget, BrewCask, Custom, QQSoft, Soft360
	wingetFetcher := fetcher.NewWingetFetcher(eb, cfg, db, syncSvc)
	brewCaskFetcher := fetcher.NewBrewCaskFetcher(eb, cfg, db, syncSvc)
	customFetcher := fetcher.NewCustomFetcher(eb, cfg, db, syncSvc)
	qqSoftFetcher := fetcher.NewQQSoftFetcher(eb, cfg, db, syncSvc)
	soft360Fetcher := fetcher.NewSoft360Fetcher(eb, cfg, db, syncSvc)

	// Parsers: Winget, BrewCask, Custom, QQSoft, Soft360
	parser.NewWingetParser(eb, db, cfg)
	parser.NewBrewCaskParser(eb, db, cfg)
	parser.NewCustomParser(eb, db, cfg)
	parser.NewQQSoftParser(eb, db, cfg)
	parser.NewSoft360Parser(eb, db, cfg)

	// Downloader
	downloader.NewDownloader(eb, cfg)

	// Storage Archiver
	storage.NewStorageArchiver(eb, cfg, db)

	// Ingester Webhook Client (向 SoftWeb 即时推送上架)
	ingester_client.NewIngesterClient(eb, cfg)

	// Task Coordinator (统计本轮任务进度并广播 EventSyncDone)
	coordinator.NewCoordinator(eb)

	// Notifier (多渠道异常告警与汇总推送)
	notify.NewNotifier(eb, cfg)

	// Scheduler
	sch := scheduler.NewScheduler(eb, cfg, db)


	// 6. 如果是纯扫描大盘模式
	if *syncCatalog {
		src := strings.ToLower(strings.TrimSpace(*sourceFlag))
		log.Printf("[Main] Running catalog sync mode (Target filter: '%s')...\n", src)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()

		if (src == "" || src == "winget") && cfg.Sources.Winget.Enabled {
			_ = wingetFetcher.SyncCatalog(ctx)
		}
		if (src == "" || src == "brew" || src == "brew_cask") && cfg.Sources.BrewCask.Enabled {
			_ = brewCaskFetcher.SyncCatalog(ctx)
		}
		if (src == "" || src == "qq" || src == "qq_soft") && cfg.Sources.QQSoft.Enabled {
			_ = qqSoftFetcher.SyncCatalog(ctx)
		}
		if (src == "" || src == "360" || src == "360_soft" || src == "soft360") && cfg.Sources.Soft360.Enabled {
			_ = soft360Fetcher.SyncCatalog(ctx)
		}
		if (src == "" || src == "custom") && cfg.Sources.Custom.Enabled {
			_ = customFetcher.SyncCatalog(ctx)
		}

		log.Println("[Main] Target platform catalog sync completed successfully.")
		return
	}



	var targetList []string
	if *targetsFlag != "" {
		for _, t := range strings.Split(*targetsFlag, ",") {
			t = strings.TrimSpace(t)
			if t != "" {
				targetList = append(targetList, t)
			}
		}
	}

	// 7. 单次执行模式
	if *runOnce {
		log.Println("[Main] Starting single-run sync mode...")
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()

		doneChan := make(chan *bus.SyncDonePayload, 1)
		eb.Subscribe(bus.EventSyncDone, func(ctx context.Context, event bus.Event) error {
			if payload, ok := event.Payload.(*bus.SyncDonePayload); ok {
				doneChan <- payload
			}
			return nil
		})

		_, err := sch.TriggerSync(ctx, "cli_run_once", targetList...)
		if err != nil {
			log.Fatalf("[Main] Failed to trigger sync: %v", err)
		}

		select {
		case donePayload := <-doneChan:
			log.Printf("[Main] Sync cycle completed: Total=%d, Success=%d, Failed=%d in %v",
				donePayload.TotalTasks, donePayload.SucceedTasks, donePayload.FailedTasks, donePayload.Duration)
		case <-ctx.Done():
			log.Fatalf("[Main] Sync run-once timed out after 30 minutes")
		}
		return
	}

	// 8. 常驻 Daemon 模式
	sch.Start(context.Background(), func(ctx context.Context) {
		if cfg.Sources.Winget.Enabled {
			_ = wingetFetcher.SyncCatalog(ctx)
		}
		if cfg.Sources.BrewCask.Enabled {
			_ = brewCaskFetcher.SyncCatalog(ctx)
		}
	})
	log.Printf("[Main] soft-sync daemon started (Cron schedule: %s)", cfg.Sync.Cron)
	stopChan := make(chan os.Signal, 1)
	signal.Notify(stopChan, os.Interrupt, syscall.SIGTERM)

	<-stopChan
	log.Println("[Main] Shutting down soft-sync daemon...")
	sch.Stop()
	log.Println("[Main] soft-sync exited cleanly.")
}
