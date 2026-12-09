package service

import (
	"os"
	"path/filepath"
	"testing"

	"softweb/internal/config"
)

func TestSoftwareService_List_AggregatesPlatformsAndLatestSize(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	cfg := config.DefaultConfig()
	storageSvc := NewStorageService(cfg)
	softwareSvc := NewSoftwareService(db, storageSvc)

	_, err := db.Exec(`INSERT INTO tool_category (id, name, sort, status) VALUES (10, '办公工具', 1, 1)`)
	if err != nil {
		t.Fatalf("insert category failed: %v", err)
	}
	_, err = db.Exec(`INSERT INTO tool_software (id, category_id, name, desc, latest_ver, status) VALUES (1, 10, 'VST下载器', '工具', '1.0', 1)`)
	if err != nil {
		t.Fatalf("insert software failed: %v", err)
	}
	_, err = db.Exec(`
		INSERT INTO tool_package (id, software_id, version, os, arch, size, size_bytes, sha256, local_file_path, local_file_name, file_status, tag_type, publish_time)
		VALUES
			(1, 1, '0.9', 'win', 'x64', '12.0 MB', 12000000, 'aaa', 'a.exe', 'a.exe', 1, 1, '2026-12-08'),
			(2, 1, '1.0', 'darwin', 'arm64', '24.5 MB', 24500000, 'bbb', 'b.dmg', 'b.dmg', 1, 1, '2026-12-09'),
			(3, 1, '1.1-bad', 'linux', 'amd64', '99.0 MB', 99000000, 'ccc', 'c.deb', 'c.deb', 2, 1, '2026-12-09'),
			(4, 1, '1.2-dep', 'linux', 'amd64', '88.0 MB', 88000000, 'ddd', 'd.deb', 'd.deb', 1, 3, '2026-12-09')
	`)
	if err != nil {
		t.Fatalf("insert packages failed: %v", err)
	}

	publicList, err := softwareSvc.List("", 0, true)
	if err != nil {
		t.Fatalf("List(onlyActive=true) failed: %v", err)
	}
	if len(publicList) != 1 {
		t.Fatalf("expected 1 software, got %d", len(publicList))
	}
	sw := publicList[0]
	if sw.LatestSize != "24.5 MB" {
		t.Fatalf("expected LatestSize '24.5 MB', got %q", sw.LatestSize)
	}
	if len(sw.Platforms) != 2 || sw.Platforms[0] != "macOS" || sw.Platforms[1] != "Windows" {
		t.Fatalf("expected Platforms [macOS Windows], got %v", sw.Platforms)
	}

	adminList, err := softwareSvc.List("", 0, false)
	if err != nil {
		t.Fatalf("List(onlyActive=false) failed: %v", err)
	}
	if len(adminList[0].Platforms) != 3 {
		t.Fatalf("expected 3 unique platforms in admin list, got %v", adminList[0].Platforms)
	}
}

func TestSoftwareService_SemVerOrderingDisplayLimitAndRetention(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	tmpRoot := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Storage.RootDir = tmpRoot
	cfg.Sync.KeepVersionsDefault = 3
	cfg.Portal.DisplayVersionsLimit = 2

	storageSvc := NewStorageService(cfg)
	softwareSvc := NewSoftwareService(db, storageSvc, cfg)

	_, _ = db.Exec(`INSERT INTO tool_category (id, name, sort, status) VALUES (10, '办公工具', 1, 1)`)
	_, _ = db.Exec(`INSERT INTO tool_software (id, category_id, name, desc, latest_ver, status) VALUES (1, 10, 'MultiVerApp', 'desc', '1.0', 1)`)

	// Insert versions out of order (1.2, 1.10, 1.1, 1.3 across multiple OS)
	vers := []struct {
		id  int
		ver string
		os  string
		fn  string
	}{
		{1, "1.2.0", "Windows", "app-1.2.0.exe"},
		{2, "1.10.0", "Windows", "app-1.10.0.exe"},
		{3, "1.10.0", "macOS", "app-1.10.0.dmg"},
		{4, "1.1.0", "Windows", "app-1.1.0.exe"},
		{5, "1.3.0", "Windows", "app-1.3.0.exe"},
	}
	for _, v := range vers {
		rel := filepath.Join("windows", "MultiVerApp", v.ver, v.fn)
		abs := filepath.Join(tmpRoot, rel)
		_ = os.MkdirAll(filepath.Dir(abs), 0755)
		_ = os.WriteFile(abs, []byte("bin"), 0644)
		_, err := db.Exec(`
			INSERT INTO tool_package (id, software_id, version, os, arch, size, size_bytes, sha256, local_file_path, local_file_name, file_status, tag_type, publish_time)
			VALUES (?, 1, ?, ?, 'x64', '3 B', 3, 'sha', ?, ?, 1, 1, '2026-12-09')
		`, v.id, v.ver, v.os, filepath.ToSlash(rel), v.fn)
		if err != nil {
			t.Fatalf("insert pkg %v failed: %v", v, err)
		}
	}

	// Prune keeping 3 distinct versions -> 1.10.0, 1.3.0, 1.2.0 survive; 1.1.0 is pruned.
	softwareSvc.PruneSupersededPackages(1)

	adminDetail, err := softwareSvc.GetByID(1, false)
	if err != nil {
		t.Fatalf("GetByID admin failed: %v", err)
	}
	if adminDetail.LatestVer != "1.10.0" {
		t.Fatalf("expected LatestVer '1.10.0', got %q", adminDetail.LatestVer)
	}
	if adminDetail.TotalVersionsCount != 3 {
		t.Fatalf("expected TotalVersionsCount=3, got %d", adminDetail.TotalVersionsCount)
	}
	if len(adminDetail.Packages) != 4 { // 1.10.0 (Win+Mac), 1.3.0, 1.2.0
		t.Fatalf("expected 4 retained packages across 3 distinct versions, got %d", len(adminDetail.Packages))
	}
	if _, err := os.Stat(filepath.Join(tmpRoot, "windows", "MultiVerApp", "1.1.0", "app-1.1.0.exe")); !os.IsNotExist(err) {
		t.Fatalf("expected pruned version 1.1.0 file to be removed from disk")
	}

	// Public detail limits display to top 2 distinct versions -> 1.10.0 (2 pkgs) + 1.3.0 (1 pkg) = 3 pkgs
	publicDetail, err := softwareSvc.GetByID(1, true)
	if err != nil {
		t.Fatalf("GetByID public failed: %v", err)
	}
	if publicDetail.TotalVersionsCount != 3 {
		t.Fatalf("expected TotalVersionsCount=3, got %d", publicDetail.TotalVersionsCount)
	}
	if len(publicDetail.Packages) != 3 {
		t.Fatalf("expected 3 packages for top 2 distinct versions, got %d", len(publicDetail.Packages))
	}
	if publicDetail.Packages[0].Version != "1.10.0" || publicDetail.Packages[2].Version != "1.3.0" {
		t.Fatalf("unexpected SemVer order: %+v", publicDetail.Packages)
	}
}

func TestSoftwareService_DeleteUnsubscribesAndStoragePathBoundary(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	tmpBase := t.TempDir()
	incomingDir := filepath.Join(tmpBase, "incoming")
	rootDir := filepath.Join(tmpBase, "root")
	outsideDir := filepath.Join(tmpBase, "outside")
	_ = os.MkdirAll(incomingDir, 0755)
	_ = os.MkdirAll(rootDir, 0755)
	_ = os.MkdirAll(outsideDir, 0755)
	_ = os.WriteFile(filepath.Join(incomingDir, "DemoApp_1.0.0_x64.exe"), []byte("ok"), 0644)
	_ = os.WriteFile(filepath.Join(outsideDir, "secret.exe"), []byte("no"), 0644)

	cfg := config.DefaultConfig()
	cfg.Storage.IncomingDir = incomingDir
	cfg.Storage.RootDir = rootDir
	storageSvc := NewStorageService(cfg)
	softwareSvc := NewSoftwareService(db, storageSvc, cfg)

	_, _ = db.Exec(`INSERT INTO tool_category (id, name, sort, status) VALUES (10, '办公工具', 1, 1)`)
	_, _ = db.Exec(`INSERT INTO tool_sync_catalog (id, name, publisher, latest_version, os, source) VALUES ('demo.app', 'DemoApp', 'Pub', '1.0.0', 'Windows', 'winget')`)
	_, _ = db.Exec(`INSERT INTO tool_sync_subscription (software_id, enabled, category_id, keep_versions) VALUES ('demo.app', 1, 10, 3)`)
	_, _ = db.Exec(`INSERT INTO tool_software (id, category_id, name, desc, latest_ver, status, source, source_software_id) VALUES (99, 10, 'DemoApp', 'desc', '1.0.0', 1, 'winget', 'demo.app')`)

	if err := softwareSvc.Delete(99, false); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	var subCount int
	_ = db.QueryRow(`SELECT COUNT(*) FROM tool_sync_subscription WHERE software_id = 'demo.app'`).Scan(&subCount)
	if subCount != 0 {
		t.Fatalf("expected subscription for deleted software to be removed, got count=%d", subCount)
	}

	if _, err := storageSvc.ScanDirectory(outsideDir); err == nil {
		t.Fatalf("expected ScanDirectory outside allowed storage to fail")
	}
	scanned, err := storageSvc.ScanDirectory(incomingDir)
	if err != nil || len(scanned) != 1 {
		t.Fatalf("expected 1 scanned file in incomingDir, got len=%d err=%v", len(scanned), err)
	}
	if _, _, _, _, err := storageSvc.ArchiveLocalFile(filepath.Join(outsideDir, "secret.exe"), 1, "DemoApp", "Windows", "1.0.0", "x64", true); err == nil {
		t.Fatalf("expected ArchiveLocalFile outside allowed storage to fail")
	}
}

