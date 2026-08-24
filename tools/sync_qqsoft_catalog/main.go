package main

import (
	"context"
	"log"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/fetcher"
	"softweb/internal/service"
)

func main() {
	log.Println("==================================================================")
	log.Println("  执行腾讯软件中心 17 个大分类全量元数据极速同步入库")
	log.Println("==================================================================")

	cfg, err := config.LoadConfig("config.yaml")
	if err != nil {
		log.Fatalf("加载配置失败: %v", err)
	}

	db, err := database.InitDB(cfg)
	if err != nil {
		log.Fatalf("初始化数据库失败: %v", err)
	}
	defer db.Close()

	eb := bus.NewEventBus(10)
	defer eb.Close()

	storageSvc := service.NewStorageService(cfg)
	softwareSvc := service.NewSoftwareService(db, storageSvc)
	syncSvc := service.NewSyncService(db, storageSvc, softwareSvc)

	qqFetcher := fetcher.NewQQSoftFetcher(eb, cfg, db, syncSvc)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	if err := qqFetcher.SyncCatalog(ctx); err != nil {
		log.Fatalf("同步大盘失败: %v", err)
	}

	// 统计入库结果
	var qqCount int
	_ = db.QueryRow("SELECT COUNT(1) FROM tool_sync_catalog WHERE source = 'qq_soft'").Scan(&qqCount)

	var totalCount int
	_ = db.QueryRow("SELECT COUNT(1) FROM tool_sync_catalog").Scan(&totalCount)

	log.Println("==================================================================")
	log.Printf("  🎉 腾讯源大盘全量同步大获成功！")
	log.Printf("  📊 腾讯软件库总计收录: %d 款软件 (带官方原厂高清 Logo)", qqCount)
	log.Printf("  🌐 SoftWeb 全平台总大盘收录: %d 款软件", totalCount)
	log.Println("==================================================================")
}
