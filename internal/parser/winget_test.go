package parser

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
)

func TestWingetParser_ParseRawBytes(t *testing.T) {
	yamlContent := `
PackageIdentifier: 7zip.7zip
PackageVersion: 24.07
PackageName: 7-Zip
Publisher: Igor Pavlov
ShortDescription: Free and open-source file archiver
---
Installers:
  - Architecture: x86
    InstallerType: exe
    InstallerUrl: https://www.7-zip.org/a/7z2407.exe
    InstallerSha256: AAAAAAAAAAAAAAAA1111111111111111AAAAAAAAAAAA111111111111111111111111
  - Architecture: x64
    InstallerType: exe
    InstallerUrl: https://www.7-zip.org/a/7z2407-x64.exe
    InstallerSha256: 66f36611598f828a11b6be91e92c2b3e8e2b79a32c25345a3089d44f6f8bb932
`

	raw := &bus.RawMetaPayload{
		BatchID:      "batch-test",
		Source:       "winget",
		SoftwareID:   "7zip.7zip",
		RawBytes:     []byte(yamlContent),
		Format:       "yaml",
		MetaVersion:  "24.07",
		CreatedAt:    time.Now(),
	}

	p := NewWingetParser(nil, nil)
	tasks, err := p.ParseRawBytes(raw)
	if err != nil {
		t.Fatalf("failed to parse raw bytes: %v", err)
	}

	if len(tasks) != 1 {
		t.Fatalf("expected 1 task, got %d", len(tasks))
	}

	task := tasks[0]
	if task.SoftwareID != "7zip.7zip" {
		t.Errorf("expected software id 7zip.7zip, got %s", task.SoftwareID)
	}
	if task.SoftwareName != "7-Zip" {
		t.Errorf("expected software name 7-Zip, got %s", task.SoftwareName)
	}
	if task.Arch != "x64" {
		t.Errorf("expected preferred arch x64, got %s", task.Arch)
	}
	if task.SHA256 != "66f36611598f828a11b6be91e92c2b3e8e2b79a32c25345a3089d44f6f8bb932" {
		t.Errorf("unexpected sha256: %s", task.SHA256)
	}
	if task.DownloadURL != "https://www.7-zip.org/a/7z2407-x64.exe" {
		t.Errorf("unexpected download url: %s", task.DownloadURL)
	}
}

func TestWingetParser_Idempotency(t *testing.T) {
	cfg := config.DefaultConfig()
	tmpDBPath := filepath.Join(t.TempDir(), "test_idempotency.db")
	cfg.Storage.DBPath = tmpDBPath
	db, err := database.InitDB(cfg)
	if err != nil {
		t.Fatalf("failed to init db: %v", err)
	}
	defer db.Close()

	p := NewWingetParser(nil, db)

	// 1. 当 tool_sync_state 存在历史 SUCCESS，但磁盘无文件时，必须返回 false
	_, _ = db.Exec(`
		INSERT INTO tool_sync_state (software_id, version, os, arch, sha256, status, synced_at)
		VALUES ('test.app', '1.0.0', 'windows', 'x64', 'dummy_hash', 'SUCCESS', CURRENT_TIMESTAMP)
	`)
	if p.isAlreadyDownloaded("test.app", "1.0.0", "x64", "dummy_hash") {
		t.Errorf("expected isAlreadyDownloaded to return false when physical file does not exist, got true")
	}

	// 2. 当 tool_package 插入记录且物理文件真实存在时，必须返回 true
	tempDir := t.TempDir()
	realFile := filepath.Join(tempDir, "app.exe")
	if err := os.WriteFile(realFile, []byte("fake binary"), 0644); err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}

	res, err := db.Exec(`INSERT INTO tool_software (category_id, name, desc, latest_ver, status) VALUES (1, 'test.app', 'desc', '1.0.0', 1)`)
	if err != nil {
		t.Fatalf("failed to insert software: %v", err)
	}
	swID, _ := res.LastInsertId()
	_, err = db.Exec(`
		INSERT INTO tool_package (software_id, version, os, arch, size, size_bytes, sha256, local_file_path, local_file_name, publish_time, file_status)
		VALUES (?, '1.0.0', 'windows', 'x64', '100 B', 100, 'dummy_hash', ?, 'app.exe', '2026-08-26', 1)
	`, swID, realFile)
	if err != nil {
		t.Fatalf("failed to insert package: %v", err)
	}

	if !p.isAlreadyDownloaded("test.app", "1.0.0", "x64", "dummy_hash") {
		t.Errorf("expected isAlreadyDownloaded to return true when tool_package and real file exist, got false")
	}
}
