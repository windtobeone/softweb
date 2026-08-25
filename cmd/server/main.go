package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/coordinator"
	"softweb/internal/database"
	"softweb/internal/downloader"
	"softweb/internal/fetcher"
	"softweb/internal/handler"
	"softweb/internal/ingester_client"
	"softweb/internal/logger"
	"softweb/internal/middleware"
	"softweb/internal/notify"
	"softweb/internal/parser"
	"softweb/internal/scheduler"
	"softweb/internal/service"
	"softweb/internal/storage"
	"softweb/internal/watchdog"
	"softweb/web"
)

func main() {
	configPath := flag.String("config", "config.yaml", "配置文件路径 (可选)")
	portFlag := flag.Int("port", 0, "自定义启动端口 (覆盖配置文件)")
	hostFlag := flag.String("host", "", "自定义监听地址 (覆盖配置文件)")
	flag.Parse()

	log.Println("==========================================================")
	log.Println("  SoftWeb - 局域网本地软件分发中心 (LAN Distribution Hub)  ")
	log.Println("==========================================================")

	// 1. Load Configuration
	cfg, err := config.LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("[Config] Failed to load config: %v", err)
	}

	if *portFlag > 0 {
		cfg.Server.Port = *portFlag
	}
	if *hostFlag != "" {
		cfg.Server.Host = *hostFlag
	}

	log.Printf("[Config] Storage root: %s", cfg.Storage.RootDir)
	log.Printf("[Config] Database path: %s", cfg.Storage.DBPath)
	log.Printf("[Config] Admin user: %s", cfg.Auth.AdminUser)
	log.Printf("[Config] Max upload limit: %d MB", cfg.Storage.MaxUploadSizeMB)

	// 2. Initialize Database & Run Auto Migration & Seed Data
	db, err := database.InitDB(cfg)
	if err != nil {
		log.Fatalf("[Database] Failed to initialize SQLite: %v", err)
	}
	defer db.Close()
	log.Println("[Database] SQLite initialized and schema verified successfully.")

	// 启动自愈看门狗：自动扫描并修复因断电、崩溃遗留的死锁任务与日志
	watchdog.RecoverStartupState(db, cfg)

	// 3. Initialize Core Services
	storageSvc := service.NewStorageService(cfg)
	categorySvc := service.NewCategoryService(db)
	softwareSvc := service.NewSoftwareService(db, storageSvc)
	packageSvc := service.NewPackageService(db, storageSvc, softwareSvc)
	noticeSvc := service.NewNoticeService(db)
	statsSvc := service.NewStatsService(db, storageSvc)
	syncSvc := service.NewSyncService(db, storageSvc, softwareSvc, cfg)

	// 4. Initialize EventBus & Automated Sync Pipeline
	eb := bus.NewEventBus(cfg.Sync.Concurrency * 10)
	defer eb.Close()

	logger.NewEventLogger(eb)

	// Fetchers: Winget, BrewCask, Custom, QQSoft, Soft360
	wingetFetcher := fetcher.NewWingetFetcher(eb, cfg, db, syncSvc)
	brewCaskFetcher := fetcher.NewBrewCaskFetcher(eb, cfg, db, syncSvc)
	customFetcher := fetcher.NewCustomFetcher(eb, cfg, db, syncSvc)
	qqSoftFetcher := fetcher.NewQQSoftFetcher(eb, cfg, db, syncSvc)
	soft360Fetcher := fetcher.NewSoft360Fetcher(eb, cfg, db, syncSvc)

	// Parsers: Winget, BrewCask, Custom, QQSoft, Soft360
	parser.NewWingetParser(eb, db)
	parser.NewBrewCaskParser(eb, db)
	parser.NewCustomParser(eb, db)
	parser.NewQQSoftParser(eb, db)
	parser.NewSoft360Parser(eb, db)


	// Downloader & Archiver
	downloader.NewDownloader(eb, cfg)
	storage.NewStorageArchiver(eb, cfg, db)
	ingester_client.NewIngesterClient(eb, cfg)
	coordinator.NewCoordinator(eb)
	notifier := notify.NewNotifier(eb, cfg)

	// Scheduler
	sch := scheduler.NewScheduler(eb, cfg, db)

	// 5. Initialize Middlewares & Handlers
	ipFilter := middleware.NewIPFilter(cfg)
	sessionStore := middleware.NewSessionStore(cfg)

	logSvc := service.NewLogService(db, cfg, notifier)

	authHandler := handler.NewAuthHandler(cfg, sessionStore)
	categoryHandler := handler.NewCategoryHandler(categorySvc)
	softwareHandler := handler.NewSoftwareHandler(softwareSvc, storageSvc)
	packageHandler := handler.NewPackageHandler(cfg, packageSvc, storageSvc, softwareSvc, ipFilter)
	noticeHandler := handler.NewNoticeHandler(noticeSvc)
	statsHandler := handler.NewStatsHandler(statsSvc)
	syncHandler := handler.NewSyncHandler(cfg, db, syncSvc, sch, soft360Fetcher, qqSoftFetcher, wingetFetcher, brewCaskFetcher, customFetcher)
	configHandler := handler.NewConfigHandler(*configPath, cfg, sch)
	logHandler := handler.NewLogHandler(logSvc)

	// 6. Setup Router & Embedded Static Files
	router := handler.NewRouter(
		cfg,
		ipFilter,
		sessionStore,
		authHandler,
		categoryHandler,
		softwareHandler,
		packageHandler,
		noticeHandler,
		statsHandler,
		syncHandler,
		logHandler,
		configHandler,
		web.GetSubFS(),
	)

	serverAddr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
	srv := &http.Server{
		Addr:         serverAddr,
		Handler:      router.Setup(),
		ReadTimeout:  30 * time.Minute, // Allow large streaming uploads
		WriteTimeout: 30 * time.Minute, // Allow large streaming downloads
		IdleTimeout:  120 * time.Second,
	}

	// 7. Start HTTP Server with Graceful Shutdown
	go func() {
		log.Printf("[Server] SoftWeb listening on http://%s (LAN Distribution Hub Ready)", serverAddr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[Server] Failed to listen: %v", err)
		}
	}()

	// Wait for interrupt signal to gracefully shutdown the server
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("[Server] Shutting down SoftWeb server...")
	sch.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Fatalf("[Server] Forced to shutdown: %v", err)
	}

	log.Println("[Server] SoftWeb exited cleanly.")
}
