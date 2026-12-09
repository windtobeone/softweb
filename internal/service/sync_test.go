package service

import (
	"database/sql"
	"os"
	"testing"

	_ "modernc.org/sqlite"

	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/model"
)

func setupTestDB(t *testing.T) (*database.DB, func()) {
	tmpFile, err := os.CreateTemp("", "test_sync_*.db")
	if err != nil {
		t.Fatalf("failed to create temp db: %v", err)
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()

	db, err := sql.Open("sqlite", tmpPath)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	_, err = db.Exec(model.SchemaSQL)
	if err != nil {
		t.Fatalf("failed to execute schema SQL: %v", err)
	}

	wrapped := &database.DB{DB: db}
	cleanup := func() {
		db.Close()
		os.Remove(tmpPath)
	}
	return wrapped, cleanup
}

func TestSyncService_IngestPackage(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	cfg := config.DefaultConfig()
	cfg.Storage.IconsDir = t.TempDir()
	storageSvc := NewStorageService(cfg)
	softwareSvc := NewSoftwareService(db, storageSvc)
	syncSvc := NewSyncService(db, storageSvc, softwareSvc)
	if syncSvc.iconResolver != nil {
		syncSvc.iconResolver.dashboardMetaURL = ""
		syncSvc.iconResolver.itunesSearchURL = ""
	}


	req := &IngestPackageRequest{
		SoftwareName:  "Visual Studio Code",
		CategoryName:  "开发工具",
		Version:       "1.87.0",
		OS:            "Windows",
		Arch:          "x64",
		SHA256:        "A3F5C9E2B1D4E7F8",
		SizeBytes:     95420120,
		LocalFilePath: "windows/vscode/1.87.0/VSCodeUserSetup-x64-1.87.0.exe",
		LocalFileName: "VSCodeUserSetup-x64-1.87.0.exe",
		Changelog:     "1.87.0 稳定版",
		PublishTime:   "2026-08-23",
		TagType:       1,
	}

	// 1. Ingest new package
	pkg, err := syncSvc.IngestPackage(req)
	if err != nil {
		t.Fatalf("failed to ingest package: %v", err)
	}
	if pkg.SoftwareName != "Visual Studio Code" || pkg.Version != "1.87.0" {
		t.Fatalf("unexpected package ingested: %+v", pkg)
	}
	if pkg.SHA256 != "a3f5c9e2b1d4e7f8" { // lowercase
		t.Fatalf("expected lowercase SHA256, got: %s", pkg.SHA256)
	}

	// 2. Ingest duplicate/update -> should update gracefully
	req.SizeBytes = 95420999
	pkg2, err := syncSvc.IngestPackage(req)
	if err != nil {
		t.Fatalf("failed to re-ingest package: %v", err)
	}
	if pkg2.SizeBytes != 95420999 {
		t.Fatalf("expected updated size bytes, got: %d", pkg2.SizeBytes)
	}
}

func TestSyncService_CatalogAndSubscription(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	cfg := config.DefaultConfig()
	cfg.Storage.IconsDir = t.TempDir()
	storageSvc := NewStorageService(cfg)
	softwareSvc := NewSoftwareService(db, storageSvc)
	syncSvc := NewSyncService(db, storageSvc, softwareSvc)
	if syncSvc.iconResolver != nil {
		syncSvc.iconResolver.dashboardMetaURL = ""
		syncSvc.iconResolver.itunesSearchURL = ""
	}

	// 1. Save Catalog items
	items := []*model.SyncCatalog{
		{
			ID:            "Microsoft.VisualStudioCode",
			Name:          "Visual Studio Code",
			Publisher:     "Microsoft",
			LatestVersion: "1.87.0",
			OS:            "Windows",
			Source:        "winget",
			Description:   "Code editing. Redefined.",
		},
		{
			ID:            "Google.Chrome",
			Name:          "Google Chrome",
			Publisher:     "Google LLC",
			LatestVersion: "122.0.6261.95",
			OS:            "Windows",
			Source:        "winget",
			Description:   "Fast, secure web browser.",
		},
		{
			ID:            "wechat",
			Name:          "WeChat",
			Publisher:     "Tencent",
			LatestVersion: "3.8.7",
			OS:            "macOS",
			Source:        "brew_cask",
			Description:   "Free messaging and calling app.",
		},
	}

	if err := syncSvc.SaveCatalogBatch(items); err != nil {
		t.Fatalf("failed to save catalog batch: %v", err)
	}

	// 2. List Catalog with search
	list, total, err := syncSvc.ListCatalog("Chrome", "Windows", "all", 1, 10)
	if err != nil {
		t.Fatalf("failed to list catalog: %v", err)
	}
	if total != 1 || len(list) != 1 || list[0].Name != "Google Chrome" {
		t.Fatalf("unexpected catalog list result: total=%d, len=%d", total, len(list))
	}
	if list[0].IsSubscribed {
		t.Fatalf("item should not be subscribed initially")
	}

	// 3. Subscribe to VSCode
	if err := syncSvc.Subscribe("Microsoft.VisualStudioCode", 1, 3); err != nil {
		t.Fatalf("failed to subscribe: %v", err)
	}

	// 4. Verify subscription listed
	subs, err := syncSvc.ListSubscriptions()
	if err != nil {
		t.Fatalf("failed to list subscriptions: %v", err)
	}
	if len(subs) != 1 || subs[0].SoftwareID != "Microsoft.VisualStudioCode" {
		t.Fatalf("unexpected subscriptions: %+v", subs)
	}

	enabled, err := syncSvc.GetEnabledSubscriptions()
	if err != nil {
		t.Fatalf("failed to get enabled subscriptions: %v", err)
	}
	if len(enabled) != 1 {
		t.Fatalf("expected 1 enabled subscription, got %d", len(enabled))
	}

	// 5. Verify catalog shows is_subscribed = true for VSCode
	listVS, _, err := syncSvc.ListCatalog("VisualStudioCode", "all", "all", 1, 10)
	if err != nil {
		t.Fatalf("failed to list catalog: %v", err)
	}
	if len(listVS) != 1 || !listVS[0].IsSubscribed {
		t.Fatalf("VSCode should be marked as is_subscribed=true")
	}

	// 6. Unsubscribe
	if err := syncSvc.Unsubscribe("Microsoft.VisualStudioCode"); err != nil {
		t.Fatalf("failed to unsubscribe: %v", err)
	}

	subsAfter, _ := syncSvc.ListSubscriptions()
	if len(subsAfter) != 0 {
		t.Fatalf("expected 0 subscriptions after unsubscribe, got %d", len(subsAfter))
	}
}
