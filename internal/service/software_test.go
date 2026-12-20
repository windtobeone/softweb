package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"softweb/internal/config"
	"softweb/internal/netutil"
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

func TestSoftwareService_PublicDetailVisibilityManifestCleanupAndSubscriptionCategory(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	tmpBase := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Storage.RootDir = filepath.Join(tmpBase, "root")
	cfg.Storage.IconsDir = filepath.Join(tmpBase, "icons")
	cfg.Sync.KeepVersionsDefault = 1
	cfg.Portal.VisiblePlatforms = []string{"Windows"}
	_ = os.MkdirAll(cfg.Storage.RootDir, 0755)
	_ = os.MkdirAll(cfg.Storage.IconsDir, 0755)

	storageSvc := NewStorageService(cfg)
	softwareSvc := NewSoftwareService(db, storageSvc, cfg)
	syncSvc := NewSyncService(db, storageSvc, softwareSvc, cfg)

	_, _ = db.Exec(`INSERT INTO tool_category (id, name, sort, status) VALUES (10, '办公工具', 1, 1), (20, '开发工具', 2, 1), (30, '停用分类', 3, 0)`)
	_, _ = db.Exec(`INSERT INTO tool_sync_catalog (id, name, publisher, latest_version, os, source) VALUES ('winget.vscode', 'VS Code', 'Microsoft', '1.96.0', 'Windows', 'winget')`)
	_, _ = db.Exec(`INSERT INTO tool_sync_subscription (software_id, enabled, category_id, keep_versions) VALUES ('winget.vscode', 1, 20, 1)`)

	// 1. IngestPackage 应自动继承订阅指定的 category_id (20: 开发工具)
	pkg, err := syncSvc.IngestPackage(&IngestPackageRequest{
		SoftwareName:     "VS Code",
		Source:           "winget",
		SourceSoftwareID: "winget.vscode",
		Version:          "1.96.0",
		OS:               "Windows",
		Arch:             "x64",
		SHA256:           "abc",
		SizeBytes:        100,
		LocalFilePath:    "windows/VS_Code/1.96.0/vscode.exe",
		LocalFileName:    "vscode.exe",
	})
	if err != nil {
		t.Fatalf("IngestPackage failed: %v", err)
	}
	var assignedCat int64
	_ = db.QueryRow(`SELECT category_id FROM tool_software WHERE id = ?`, pkg.SoftwareID).Scan(&assignedCat)
	if assignedCat != 20 {
		t.Fatalf("expected ingested software to inherit subscription category_id=20, got %d", assignedCat)
	}

	// 2. 添加 Linux 包，验证前台详情页按 visible_platforms=["Windows"] 过滤隐藏平台
	_, _ = db.Exec(`
		INSERT INTO tool_package (software_id, version, os, arch, size, size_bytes, sha256, local_file_path, local_file_name, file_status, tag_type, publish_time)
		VALUES (?, '1.97.0', 'Linux', 'x64', '10 MB', 100, 'def', 'linux/VS_Code/1.97.0/code.deb', 'code.deb', 1, 1, '2026-12-09')
	`, pkg.SoftwareID)
	pubDetail, err := softwareSvc.GetByID(pkg.SoftwareID, true)
	if err != nil {
		t.Fatalf("GetByID public failed: %v", err)
	}
	if len(pubDetail.Packages) != 1 || pubDetail.Packages[0].OS != "Windows" {
		t.Fatalf("expected public detail to hide Linux packages, got %+v", pubDetail.Packages)
	}

	// 3. 下架软件后，公开详情页必须拒绝访问
	_, _ = db.Exec(`UPDATE tool_software SET status = 0 WHERE id = ?`, pkg.SoftwareID)
	if _, err := softwareSvc.GetByID(pkg.SoftwareID, true); err == nil {
		t.Fatalf("expected GetByID(onlyActive=true) to fail for unpublished software")
	}
	if _, err := softwareSvc.GetByID(pkg.SoftwareID, false); err != nil {
		t.Fatalf("expected GetByID(onlyActive=false) to still work for admin: %v", err)
	}

	// 4. PruneSupersededPackages 应一并清理仅剩 manifest.json 的超期空版本目录
	oldDir := filepath.Join(cfg.Storage.RootDir, "windows", "PruneApp", "1.0.0")
	newDir := filepath.Join(cfg.Storage.RootDir, "windows", "PruneApp", "2.0.0")
	_ = os.MkdirAll(oldDir, 0755)
	_ = os.MkdirAll(newDir, 0755)
	_ = os.WriteFile(filepath.Join(oldDir, "app.exe"), []byte("old"), 0644)
	_ = os.WriteFile(filepath.Join(oldDir, "manifest.json"), []byte("{}"), 0644)
	_ = os.WriteFile(filepath.Join(newDir, "app.exe"), []byte("new"), 0644)
	_, _ = db.Exec(`INSERT INTO tool_software (id, category_id, name, latest_ver, status) VALUES (50, 10, 'PruneApp', '2.0.0', 1)`)
	_, _ = db.Exec(`INSERT INTO tool_package (software_id, version, os, arch, size, size_bytes, sha256, local_file_path, local_file_name, file_status, tag_type, publish_time) VALUES (50, '1.0.0', 'Windows', 'x64', '3 B', 3, 'a', 'windows/PruneApp/1.0.0/app.exe', 'app.exe', 1, 1, '2026-12-08'), (50, '2.0.0', 'Windows', 'x64', '3 B', 3, 'b', 'windows/PruneApp/2.0.0/app.exe', 'app.exe', 1, 1, '2026-12-09')`)
	softwareSvc.PruneSupersededPackages(50)
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("expected pruned version directory containing only manifest.json to be removed")
	}

	// 5. CleanupEmptySoftwares 应保留刚手工新建的空草稿，但清理含缺失包的空壳软件及其图标
	_ = os.WriteFile(filepath.Join(cfg.Storage.IconsDir, "dead.png"), []byte("png"), 0644)
	_, _ = db.Exec(`INSERT INTO tool_software (id, category_id, name, latest_ver, status) VALUES (60, 10, 'FreshManualDraft', '', 1)`)
	_, _ = db.Exec(`INSERT INTO tool_software (id, category_id, name, icon, latest_ver, status) VALUES (61, 10, 'MissingPkgShell', '/api/v1/icons/dead.png', '1.0', 1)`)
	_, _ = db.Exec(`INSERT INTO tool_package (software_id, version, os, arch, size, size_bytes, sha256, local_file_path, local_file_name, file_status, tag_type, publish_time) VALUES (61, '1.0', 'Windows', 'x64', '1 B', 1, 'x', 'missing.exe', 'missing.exe', 2, 1, '2026-12-09')`)

	cleanRes, err := softwareSvc.CleanupEmptySoftwares()
	if err != nil {
		t.Fatalf("CleanupEmptySoftwares failed: %v", err)
	}
	if cleanRes.DeletedPackages != 1 || cleanRes.DeletedSoftwares != 1 {
		t.Fatalf("expected deletedPkgs=1 deletedSws=1, got %+v", cleanRes)
	}
	var draftExists int
	_ = db.QueryRow(`SELECT COUNT(*) FROM tool_software WHERE id = 60`).Scan(&draftExists)
	if draftExists != 1 {
		t.Fatalf("expected freshly created manual software draft (id=60) to be preserved")
	}
	if _, err := os.Stat(filepath.Join(cfg.Storage.IconsDir, "dead.png")); !os.IsNotExist(err) {
		t.Fatalf("expected orphan icon of cleaned software to be removed")
	}
}

func TestPackageService_UploadAndCreate_InlineNewSoftwareAndEnsureIcon(t *testing.T) {
	netutil.SetAllowPrivateForTest(t, true)
	db, cleanup := setupTestDB(t)
	defer cleanup()

	tmpBase := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Storage.RootDir = filepath.Join(tmpBase, "root")
	cfg.Storage.IncomingDir = filepath.Join(tmpBase, "incoming")
	cfg.Storage.IconsDir = filepath.Join(tmpBase, "icons")
	_ = os.MkdirAll(cfg.Storage.RootDir, 0755)
	_ = os.MkdirAll(cfg.Storage.IncomingDir, 0755)
	_ = os.MkdirAll(cfg.Storage.IconsDir, 0755)

	storageSvc := NewStorageService(cfg)
	softwareSvc := NewSoftwareService(db, storageSvc, cfg)
	pkgSvc := NewPackageService(db, storageSvc, softwareSvc)

	_, _ = db.Exec(`INSERT INTO tool_category (id, name, sort, status) VALUES (10, '开发工具', 1, 1)`)

	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}
	iconServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer iconServer.Close()

	// 1. 随包新建软件（传入 software_id=0 + software_name + 外网图标 URL）
	hdr := makeMultipartFileHeader(t, "file", "MyTool-2.1.0-x64.exe", []byte("FAKE-INSTALLER-PAYLOAD"))
	pkg, err := pkgSvc.UploadAndCreate(UploadPackageInput{
		FileHeader:   hdr,
		SoftwareID:   0,
		SoftwareName: "MyTool",
		CategoryID:   10,
		SoftwareIcon: iconServer.URL + "/mytool.png",
		SoftwareDesc: "内网自研工具",
		Version:      "2.1.0",
		OS:           "Windows",
		Arch:         "x64",
		TagType:      1,
	})
	if err != nil {
		t.Fatalf("UploadAndCreate with new software failed: %v", err)
	}
	if pkg.SoftwareID <= 0 || pkg.SoftwareName != "MyTool" {
		t.Fatalf("unexpected created pkg metadata: %+v", pkg)
	}

	// 2. EnsureSoftwareIcon 应将外网图标本地化为 /api/v1/icons/...
	softwareSvc.EnsureSoftwareIcon(context.Background(), pkg.SoftwareID)
	var storedIcon string
	_ = db.QueryRow(`SELECT icon FROM tool_software WHERE id = ?`, pkg.SoftwareID).Scan(&storedIcon)
	if len(storedIcon) <= len(IconRoutePrefix) || storedIcon[:len(IconRoutePrefix)] != IconRoutePrefix {
		t.Fatalf("expected localized icon path starting with %s, got %q", IconRoutePrefix, storedIcon)
	}

	// 3. 再次以同名新建模式上传另一架构包，应自动复用现有 software_id 而非新建重复软件
	hdr2 := makeMultipartFileHeader(t, "file", "MyTool-2.1.0-arm64.exe", []byte("FAKE-ARM64-PAYLOAD"))
	pkg2, err := pkgSvc.UploadAndCreate(UploadPackageInput{
		FileHeader:   hdr2,
		SoftwareID:   0,
		SoftwareName: "mytool",
		Version:      "2.1.0",
		OS:           "Windows",
		Arch:         "arm64",
		TagType:      1,
	})
	if err != nil {
		t.Fatalf("UploadAndCreate reuse existing software failed: %v", err)
	}
	if pkg2.SoftwareID != pkg.SoftwareID {
		t.Fatalf("expected case-insensitive reuse of software_id=%d, got %d", pkg.SoftwareID, pkg2.SoftwareID)
	}
}

func TestSubscription_KeepVersionsInheritsGlobalAndPackageListSemVer(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	cfg := config.DefaultConfig()
	cfg.Storage.RootDir = t.TempDir()
	cfg.Sync.KeepVersionsDefault = 4

	storageSvc := NewStorageService(cfg)
	softwareSvc := NewSoftwareService(db, storageSvc, cfg)
	pkgSvc := NewPackageService(db, storageSvc, softwareSvc)
	syncSvc := NewSyncService(db, storageSvc, softwareSvc, cfg)

	_, _ = db.Exec(`INSERT INTO tool_category (id, name, sort, status) VALUES (10, '办公工具', 1, 1)`)
	_, _ = db.Exec(`INSERT INTO tool_sync_catalog (id, name, publisher, latest_version, os, source) VALUES ('demo.keep', 'KeepApp', 'Pub', '4.0.0', 'Windows', 'winget')`)

	// 1. Subscribe with keep_versions=0 (follow global default = 4)
	if err := syncSvc.Subscribe("demo.keep", 10, 0); err != nil {
		t.Fatalf("Subscribe(0) failed: %v", err)
	}
	var dbKeep int
	_ = db.QueryRow(`SELECT keep_versions FROM tool_sync_subscription WHERE software_id = 'demo.keep'`).Scan(&dbKeep)
	if dbKeep != 0 {
		t.Fatalf("expected keep_versions=0 stored for global inheritance, got %d", dbKeep)
	}

	_, _ = db.Exec(`INSERT INTO tool_software (id, category_id, name, latest_ver, status, source, source_software_id) VALUES (88, 10, 'KeepApp', '4.0.0', 1, 'winget', 'demo.keep')`)
	for _, v := range []string{"1.0.0", "2.0.0", "3.0.0", "4.0.0", "5.0.0"} {
		_, _ = db.Exec(`INSERT INTO tool_package (software_id, version, os, arch, size, size_bytes, sha256, local_file_path, local_file_name, file_status, tag_type, publish_time) VALUES (88, ?, 'Windows', 'x64', '1 B', 1, 'sha', ?, 'a.exe', 1, 1, '2026-12-09')`, v, "p_"+v+".exe")
	}

	// Global KeepVersionsDefault=4 should prune only 1.0.0, keeping 5.0.0..2.0.0
	softwareSvc.PruneSupersededPackages(88)

	pkgs, err := pkgSvc.List(88)
	if err != nil {
		t.Fatalf("PackageService.List failed: %v", err)
	}
	if len(pkgs) != 4 {
		t.Fatalf("expected 4 retained versions inheriting global KeepVersionsDefault=4, got %d", len(pkgs))
	}
	if pkgs[0].Version != "5.0.0" || pkgs[3].Version != "2.0.0" {
		t.Fatalf("expected SemVer descending order [5.0.0..2.0.0], got first=%s last=%s", pkgs[0].Version, pkgs[3].Version)
	}

	// SoftwareService.List should report TotalVersionsCount=4 and SourceSoftwareID='demo.keep'
	swList, err := softwareSvc.List("", 0, false)
	if err != nil || len(swList) != 1 {
		t.Fatalf("SoftwareService.List failed: %v (len=%d)", err, len(swList))
	}
	if swList[0].TotalVersionsCount != 4 || swList[0].SourceSoftwareID != "demo.keep" {
		t.Fatalf("expected TotalVersionsCount=4 and SourceSoftwareID='demo.keep', got %d / %q", swList[0].TotalVersionsCount, swList[0].SourceSoftwareID)
	}
}

func TestSyncService_IngestPackage_CrossSourceSameOSMergeAndCrossOSIsolation(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	cfg := config.DefaultConfig()
	cfg.Storage.RootDir = t.TempDir()
	cfg.Sync.KeepVersionsDefault = 10
	storageSvc := NewStorageService(cfg)
	softwareSvc := NewSoftwareService(db, storageSvc, cfg)
	syncSvc := NewSyncService(db, storageSvc, softwareSvc, cfg)
	syncSvc.iconResolver = nil // avoid external HTTP calls in unit test

	// 1. 腾讯源拉取 Windows 版「微信」4.0.1
	pkg1, err := syncSvc.IngestPackage(&IngestPackageRequest{
		SoftwareName:     "微信",
		Source:           "qq_soft",
		SourceSoftwareID: "qqsoft.100",
		CategoryName:     "社交通讯",
		Version:          "4.0.1",
		OS:               "Windows",
		Arch:             "x64",
		SHA256:           "sha111",
		SizeBytes:        1048576,
		LocalFilePath:    "Windows/WeChat/4.0.1/x64/WeChatSetup.exe",
		LocalFileName:    "WeChatSetup.exe",
	})
	if err != nil {
		t.Fatalf("ingest qq_soft wechat failed: %v", err)
	}

	// 2. Winget 源拉取 Windows 版「WeChat」4.0.5 -> 同平台(Windows)跨源不同中英文名，应自动合并到同一软件主体
	pkg2, err := syncSvc.IngestPackage(&IngestPackageRequest{
		SoftwareName:     "WeChat",
		Source:           "winget",
		SourceSoftwareID: "Tencent.WeChat",
		CategoryName:     "社交通讯",
		Version:          "4.0.5",
		OS:               "Windows",
		Arch:             "x64",
		SHA256:           "sha222",
		SizeBytes:        2097152,
		LocalFilePath:    "Windows/WeChat/4.0.5/x64/WeChatWin.exe",
		LocalFileName:    "WeChatWin.exe",
	})
	if err != nil {
		t.Fatalf("ingest winget wechat failed: %v", err)
	}
	if pkg2.SoftwareID != pkg1.SoftwareID {
		t.Fatalf("expected winget Windows WeChat to merge into qq_soft software_id=%d, got software_id=%d", pkg1.SoftwareID, pkg2.SoftwareID)
	}

	// 3. Homebrew 源拉取 macOS 版「WeChat」4.2.1 -> 不同操作系统，必须严格分端独立入库
	pkg3, err := syncSvc.IngestPackage(&IngestPackageRequest{
		SoftwareName:     "WeChat",
		Source:           "brew_cask",
		SourceSoftwareID: "homebrew.cask.wechat",
		CategoryName:     "社交通讯",
		Version:          "4.2.1",
		OS:               "macOS",
		Arch:             "arm64",
		SHA256:           "sha333",
		SizeBytes:        5242880,
		LocalFilePath:    "macOS/WeChat/4.2.1/arm64/WeChat.dmg",
		LocalFileName:    "WeChat.dmg",
	})
	if err != nil {
		t.Fatalf("ingest brew_cask wechat failed: %v", err)
	}
	if pkg3.SoftwareID == pkg1.SoftwareID {
		t.Fatalf("expected macOS WeChat to stay separate from Windows WeChat (both got software_id=%d)", pkg3.SoftwareID)
	}

	list, err := softwareSvc.List("", 0, false)
	if err != nil {
		t.Fatalf("SoftwareService.List failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 distinct OS softwares (Windows merged + macOS separate), got %d", len(list))
	}

	winSw, err := softwareSvc.GetByID(pkg1.SoftwareID, false)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if winSw.LatestVer != "4.0.5" || len(winSw.Packages) != 2 {
		t.Fatalf("expected merged Windows WeChat LatestVer=4.0.5 with 2 packages, got ver=%q pkgs=%d", winSw.LatestVer, len(winSw.Packages))
	}
}

func TestSoftwareService_MergeSoftware_AndLatestSizeSemVer(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	cfg := config.DefaultConfig()
	cfg.Storage.RootDir = t.TempDir()
	cfg.Sync.KeepVersionsDefault = 10
	storageSvc := NewStorageService(cfg)
	softwareSvc := NewSoftwareService(db, storageSvc, cfg)

	_, err := db.Exec(`INSERT INTO tool_category (id, name, sort, status) VALUES (10, '办公工具', 1, 1)`)
	if err != nil {
		t.Fatalf("insert category failed: %v", err)
	}
	// 创建两条同平台冗余软件：101(旧/并出) 与 102(主/保留)
	_, err = db.Exec(`
		INSERT INTO tool_software (id, category_id, name, icon, desc, latest_ver, download_count, status, source, source_software_id)
		VALUES
			(101, 10, '++乐-360源', '/api/v1/icons/local_a.png', '补充简介', '0.9.5.0', 7, 1, '360_soft', '360soft.101'),
			(102, 10, '++乐', '', '', '1.0.0.0', 3, 1, 'manual', '')
	`)
	if err != nil {
		t.Fatalf("insert softwares failed: %v", err)
	}
	// 注意先插入 1.0.0.0 (id=10, 677.71 KB) 再插入 0.9.5.0 (id=11, 245 B)，验证 SemVer 优先级高于 id 倒序
	_, err = db.Exec(`
		INSERT INTO tool_package (id, software_id, version, os, arch, size, size_bytes, sha256, local_file_path, local_file_name, file_status, tag_type, download_count, publish_time)
		VALUES
			(10, 102, '1.0.0.0', 'Windows', 'x64', '677.71 KB', 693975, 'sha10', 'Windows/a/1.0.0.0/setup.exe', 'setup.exe', 1, 1, 2, '2026-12-09'),
			(11, 101, '0.9.5.0', 'Windows', 'x64', '245 B', 245, 'sha11', 'Windows/a/0.9.5.0/setup_old.exe', 'setup_old.exe', 1, 1, 5, '2026-12-01'),
			(12, 101, '1.0.0.0', 'Windows', 'x64', '677.71 KB', 693975, 'sha10', 'Windows/a/1.0.0.0/setup.exe', 'setup.exe', 1, 1, 4, '2026-12-09')
	`)
	if err != nil {
		t.Fatalf("insert packages failed: %v", err)
	}

	if err := softwareSvc.MergeSoftware(101, 102); err != nil {
		t.Fatalf("MergeSoftware failed: %v", err)
	}

	// 101 应被删除
	if _, err := softwareSvc.GetByID(101, false); err == nil {
		t.Fatalf("expected source software 101 to be deleted after merge")
	}

	// 102 应累计下载量(7+3=10)、继承图标/简介，并在 List 中按 SemVer 1.0.0.0 返回 677.71 KB（而非 id 更高的 0.9.5.0 的 245 B）
	swList, err := softwareSvc.List("", 0, false)
	if err != nil || len(swList) != 1 {
		t.Fatalf("expected 1 software after merge, got err=%v len=%d", err, len(swList))
	}
	got := swList[0]
	if got.ID != 102 || got.DownloadCount != 10 || got.Icon != "/api/v1/icons/local_a.png" || got.Desc != "补充简介" {
		t.Fatalf("unexpected merged software metadata: %+v", got)
	}
	if got.LatestVer != "1.0.0.0" || got.LatestSize != "677.71 KB" || got.TotalVersionsCount != 2 {
		t.Fatalf("expected LatestVer=1.0.0.0, LatestSize=677.71 KB, TotalVersionsCount=2, got ver=%q size=%q count=%d",
			got.LatestVer, got.LatestSize, got.TotalVersionsCount)
	}
}


