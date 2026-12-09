package service

import (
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

