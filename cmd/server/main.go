package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/kardianos/service"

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
	svc "softweb/internal/service"
	"softweb/internal/storage"
	"softweb/internal/watchdog"
	"softweb/web"
)

// program 结构体实现 kardianos/service 的 Service 接口
type program struct {
	configPath string
	port       int
	host       string

	server   *http.Server
	sch      *scheduler.Scheduler
	db       *database.DB
	eb       bus.EventBus
	sessions *middleware.SessionStore
}

func (p *program) Start(s service.Service) error {
	go p.run()
	return nil
}

func (p *program) Stop(s service.Service) error {
	log.Println("[Server] Shutting down SoftWeb server...")
	if p.sch != nil {
		p.sch.Stop()
	}
	if p.sessions != nil {
		p.sessions.Close()
	}
	if p.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = p.server.Shutdown(ctx)
	}
	if p.eb != nil {
		p.eb.Close()
	}
	if p.db != nil {
		_ = p.db.Close()
	}
	log.Println("[Server] SoftWeb stopped.")
	return nil
}

func isContainerStdoutMode() bool {
	if v := os.Getenv("SOFTWEB_LOG_STDOUT"); v == "true" || v == "1" {
		return true
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return false
}

func (p *program) run() {
	// 容器环境下保留日志输出到 stdout 以便 docker logs 采集；
	// 仅在非容器后台守护模式下将日志写入 logs/softweb.log
	if !service.Interactive() && !isContainerStdoutMode() {
		_ = os.MkdirAll("logs", 0755)
		logFile, err := os.OpenFile(filepath.Join("logs", "softweb.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err == nil {
			log.SetOutput(logFile)
		}
	}

	log.Println("==========================================================")
	log.Println("  SoftWeb - 局域网本地软件分发中心 (LAN Distribution Hub)  ")
	log.Println("==========================================================")

	// 1. Load Configuration
	cfg, err := config.LoadConfig(p.configPath)
	if err != nil {
		log.Fatalf("[Config] Failed to load config: %v", err)
	}

	if p.port > 0 {
		cfg.Server.Port = p.port
	}
	if p.host != "" {
		cfg.Server.Host = p.host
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
	p.db = db
	log.Println("[Database] SQLite initialized and schema verified successfully.")

	// 启动自愈看门狗：自动扫描并修复因断电、崩溃遗留的死锁任务与日志
	watchdog.RecoverStartupState(db, cfg)

	// 启动时自动清理国内源历史残留的同名重复大盘记录及 Homebrew 已停用记录（豁免已订阅项）
	for _, src := range []string{"qq_soft", "360_soft"} {
		if _, err := fetcher.CleanupDuplicateCatalogEntries(db, src); err != nil {
			log.Printf("[Startup] Warning: failed to deduplicate %s catalog: %v", src, err)
		}
	}
	if _, err := fetcher.CleanupDisabledBrewCatalogEntries(db, nil); err != nil {
		log.Printf("[Startup] Warning: failed to cleanup disabled brew_cask catalog: %v", err)
	}

	// 3. Initialize Core Services
	storageSvc := svc.NewStorageService(cfg)
	categorySvc := svc.NewCategoryService(db)
	softwareSvc := svc.NewSoftwareService(db, storageSvc, cfg)
	packageSvc := svc.NewPackageService(db, storageSvc, softwareSvc)
	noticeSvc := svc.NewNoticeService(db)
	statsSvc := svc.NewStatsService(db)
	syncSvc := svc.NewSyncService(db, storageSvc, softwareSvc, cfg)

	// 异步后台补全/本地化存量软件缺失或外网遗留图标
	go func() {
		softwareSvc.BackfillMissingIcons(context.Background())
	}()

	// 4. Initialize EventBus & Automated Sync Pipeline
	eb := bus.NewEventBus(cfg.Sync.Concurrency * 10)
	p.eb = eb

	logger.NewEventLogger(eb)

	// 先注册 Coordinator 与核心消费链：StorageArchiver 必须先于 IngesterClient 订阅 EventDownloadSucceed，
	// 以便归档器将临时文件移入正式目录并更新 payload.LocalFilePath 后，再由 IngesterClient 执行同进程入库。
	coordinator.NewCoordinator(eb)
	downloader.NewDownloader(eb, cfg)
	storage.NewStorageArchiver(eb, cfg, db)
	ingester_client.NewIngesterClient(eb, cfg, syncSvc.IngestPackage)
	notifier := notify.NewNotifier(eb, cfg)

	// Fetchers: Winget, BrewCask, QQSoft, Soft360
	wingetFetcher := fetcher.NewWingetFetcher(eb, cfg, db, syncSvc)
	brewCaskFetcher := fetcher.NewBrewCaskFetcher(eb, cfg, db, syncSvc)
	qqSoftFetcher := fetcher.NewQQSoftFetcher(eb, cfg, db, syncSvc)
	soft360Fetcher := fetcher.NewSoft360Fetcher(eb, cfg, db, syncSvc)

	// Parsers: Winget, BrewCask, QQSoft, Soft360
	parser.NewWingetParser(eb, db, cfg)
	parser.NewBrewCaskParser(eb, db, cfg)
	parser.NewQQSoftParser(eb, db, cfg)
	parser.NewSoft360Parser(eb, db, cfg)

	// Scheduler (内置 Cron 定时自动巡检刷新与新版下载)
	sch := scheduler.NewScheduler(eb, cfg, db)
	p.sch = sch
	sch.Start(context.Background(), func(ctx context.Context) {
		if cfg.Sources.Winget.Enabled {
			_ = wingetFetcher.SyncCatalog(ctx)
		}
		if cfg.Sources.BrewCask.Enabled {
			_ = brewCaskFetcher.SyncCatalog(ctx)
		}
		if cfg.Sources.QQSoft.Enabled {
			_ = qqSoftFetcher.SyncCatalog(ctx)
		}
		if cfg.Sources.Soft360.Enabled {
			_ = soft360Fetcher.SyncCatalog(ctx)
		}
	})

	// 5. Initialize Middlewares & Handlers
	ipFilter := middleware.NewIPFilter(cfg)
	sessionStore := middleware.NewSessionStore(cfg)
	p.sessions = sessionStore
	logSvc := svc.NewLogService(db, cfg, notifier)

	authHandler := handler.NewAuthHandler(cfg, sessionStore, ipFilter)
	categoryHandler := handler.NewCategoryHandler(categorySvc)
	softwareHandler := handler.NewSoftwareHandler(softwareSvc, storageSvc)
	packageHandler := handler.NewPackageHandler(cfg, packageSvc, storageSvc, softwareSvc, ipFilter, sessionStore)
	noticeHandler := handler.NewNoticeHandler(noticeSvc)
	statsHandler := handler.NewStatsHandler(statsSvc)
	syncHandler := handler.NewSyncHandler(cfg, db, syncSvc, sch, soft360Fetcher, qqSoftFetcher, wingetFetcher, brewCaskFetcher)
	configHandler := handler.NewConfigHandler(p.configPath, cfg, sch)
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
	p.server = &http.Server{
		Addr:              serverAddr,
		Handler:           router.Setup(),
		ReadHeaderTimeout: 10 * time.Second, // Prevent Slowloris header-drip DoS
		MaxHeaderBytes:    1 << 20,          // 1 MB header cap
		IdleTimeout:       120 * time.Second,
	}

	log.Printf("[Server] SoftWeb listening on http://%s (LAN Distribution Hub Ready)", serverAddr)
	if err := p.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[Server] Failed to listen: %v", err)
	}
}

func main() {
	// 自动将当前工作目录纠偏为 softweb.exe 所在物理目录（防止 Windows 服务开机时默认为 C:\Windows\System32）
	exePath, err := os.Executable()
	if err == nil {
		_ = os.Chdir(filepath.Dir(exePath))
	}

	configPathFlag := flag.String("config", "config.yaml", "配置文件路径 (可选)")
	portFlag := flag.Int("port", 0, "自定义启动端口 (覆盖配置文件)")
	hostFlag := flag.String("host", "", "自定义监听地址 (覆盖配置文件)")
	serviceFlag := flag.String("service", "", "服务控制命令: install, uninstall, start, stop, restart, status")

	flag.Parse()

	// 支持位置参数指令: softweb.exe install / softweb.exe service install 等
	serviceAction := *serviceFlag
	args := flag.Args()
	if serviceAction == "" && len(args) > 0 {
		if args[0] == "service" && len(args) > 1 {
			serviceAction = args[1]
		} else if args[0] == "install" || args[0] == "uninstall" || args[0] == "remove" || args[0] == "start" || args[0] == "stop" || args[0] == "restart" || args[0] == "status" {
			serviceAction = args[0]
		}
	}
	if serviceAction == "remove" {
		serviceAction = "uninstall"
	}

	prg := &program{
		configPath: *configPathFlag,
		port:       *portFlag,
		host:       *hostFlag,
	}

	svcConfig := &service.Config{
		Name:        "SoftWeb",
		DisplayName: "SoftWeb 局域网软件分发与同步服务",
		Description: "局域网本地软件同步、分发与流式直传服务，支持断点续传与多源版本自动追踪。",
	}

	s, err := service.New(prg, svcConfig)
	if err != nil {
		log.Fatalf("[Service] Failed to initialize service: %v", err)
	}

	// 如果指定了服务控制指令（install / uninstall / start / stop / restart / status）
	if serviceAction != "" {
		handleServiceControl(s, serviceAction)
		return
	}

	// 正常运行服务（若在终端中直接运行则为交互模式，若被系统服务管理器拉起则为静默后台模式）
	if err = s.Run(); err != nil {
		log.Fatalf("[Service] Error running service: %v", err)
	}
}

func handleServiceControl(s service.Service, action string) {
	switch action {
	case "install":
		err := s.Install()
		if err != nil {
			log.Fatalf("❌ 注册服务失败: %v (请确认是否以管理员身份运行)", err)
		}
		fmt.Println("==========================================================")
		fmt.Println("✅ SoftWeb 系统服务已成功注册！(已配置为随系统开机自动启动)")
		fmt.Println("👉 您可执行: .\\softweb.exe service start  立即启动服务")
		fmt.Println("👉 或者使用: services.msc 在 Windows 服务列表中管理该服务")
		fmt.Println("==========================================================")
	case "uninstall":
		_ = s.Stop()
		err := s.Uninstall()
		if err != nil {
			log.Fatalf("❌ 卸载服务失败: %v (请确认是否以管理员身份运行)", err)
		}
		fmt.Println("==========================================================")
		fmt.Println("✅ SoftWeb 系统服务已成功停止并卸载清除！")
		fmt.Println("==========================================================")
	case "start":
		err := s.Start()
		if err != nil {
			log.Fatalf("❌ 启动服务失败: %v", err)
		}
		fmt.Println("✅ SoftWeb 系统服务已成功启动！")
	case "stop":
		err := s.Stop()
		if err != nil {
			log.Fatalf("❌ 停止服务失败: %v", err)
		}
		fmt.Println("✅ SoftWeb 系统服务已成功停止！")
	case "restart":
		err := s.Restart()
		if err != nil {
			log.Fatalf("❌ 重启服务失败: %v", err)
		}
		fmt.Println("✅ SoftWeb 系统服务已成功重启！")
	case "status":
		status, err := s.Status()
		if err != nil {
			log.Fatalf("❌ 获取服务状态失败: %v", err)
		}
		switch status {
		case service.StatusRunning:
			fmt.Println("🟢 SoftWeb 服务状态: 正在运行 (Running)")
		case service.StatusStopped:
			fmt.Println("⚪ SoftWeb 服务状态: 已停止 (Stopped)")
		default:
			fmt.Printf("🟡 SoftWeb 服务状态: %v\n", status)
		}
	default:
		log.Fatalf("❌ 未知的服务指令: %s (支持: install, uninstall, start, stop, restart, status)", action)
	}
}
