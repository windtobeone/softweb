package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
)

func TestStorageArchiver_ArchiveAndManifest(t *testing.T) {
	eb := bus.NewEventBus(5)
	defer eb.Close()

	cfg := config.DefaultConfig()
	tmpRoot, err := os.MkdirTemp("", "test_arch_root_*")
	if err != nil {
		t.Fatalf("failed to create temp root: %v", err)
	}
	defer os.RemoveAll(tmpRoot)
	cfg.Storage.RootDir = tmpRoot

	tmpIncoming, _ := os.MkdirTemp("", "test_arch_incoming_*")
	defer os.RemoveAll(tmpIncoming)
	cfg.Storage.IncomingDir = tmpIncoming

	// Create a dummy incoming file
	tmpFile := filepath.Join(tmpIncoming, ".tmp_task1_7z2407-x64.exe")
	_ = os.WriteFile(tmpFile, []byte("binary installer content"), 0644)

	archiver := NewStorageArchiver(eb, cfg, nil)
	if archiver == nil {
		t.Fatalf("failed to create archiver")
	}

	payload := &bus.DownloadSuccessPayload{
		BatchID:       "batch-1",
		TaskID:        "task-1",
		SoftwareID:    "7zip.7zip",
		SoftwareName:  "7-Zip",
		Version:       "24.07",
		OS:            "Windows",
		Arch:          "x64",
		SHA256:        "66f36611598f828a11b6be91e92c2b3e8e2b79a32c25345a3089d44f6f8bb932",
		SizeBytes:     24,
		LocalFilePath: tmpFile,
		LocalFileName: "7z2407-x64.exe",
		PublishTime:   "2026-08-23",
		CompletedAt:   time.Now(),
	}

	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadSucceed, payload))

	// Verify archived file exists at destination
	expectedFile := filepath.Join(tmpRoot, "windows", "7-Zip", "24.07", "7z2407-x64.exe")
	if _, err := os.Stat(expectedFile); os.IsNotExist(err) {
		t.Fatalf("expected archived file at %s, not found", expectedFile)
	}

	// Verify manifest.json exists
	expectedManifest := filepath.Join(tmpRoot, "windows", "7-Zip", "24.07", "manifest.json")
	if _, err := os.Stat(expectedManifest); os.IsNotExist(err) {
		t.Fatalf("expected manifest.json at %s, not found", expectedManifest)
	}
}

func TestStorageArchiver_DBPersistence(t *testing.T) {
	eb := bus.NewEventBus(5)
	defer eb.Close()

	cfg := config.DefaultConfig()
	tmpRoot, err := os.MkdirTemp("", "test_arch_db_root_*")
	if err != nil {
		t.Fatalf("failed to create temp root: %v", err)
	}
	defer os.RemoveAll(tmpRoot)
	cfg.Storage.RootDir = tmpRoot

	// 临时数据库
	tmpDBFile, err := os.CreateTemp("", "test_arch_*.db")
	if err != nil {
		t.Fatalf("failed to create temp db: %v", err)
	}
	tmpDBPath := tmpDBFile.Name()
	tmpDBFile.Close()
	defer os.Remove(tmpDBPath)

	cfg.Storage.DBPath = tmpDBPath
	db, err := database.InitDB(cfg)
	if err != nil {
		t.Fatalf("failed to init db: %v", err)
	}
	defer db.Close()

	// 初始化基础 catalog 和 subscription
	_, _ = db.Exec(`
		INSERT INTO tool_sync_catalog (id, name, latest_version, os, source)
		VALUES ('test.failed.app', 'Test Failed App', '1.0.0', 'Windows', 'winget')
	`)
	_, _ = db.Exec(`
		INSERT INTO tool_sync_subscription (software_id, enabled)
		VALUES ('test.failed.app', 1)
	`)

	archiver := NewStorageArchiver(eb, cfg, db)
	if archiver == nil {
		t.Fatalf("failed to create archiver")
	}

	// 1. 测试 EventDownloadFailed 自动持久化落库
	failedPayload := &bus.DownloadFailedPayload{
		BatchID:      "batch-f-1",
		TaskID:       "task-f-1",
		SoftwareID:   "test.failed.app",
		SoftwareName: "Test Failed App",
		Version:      "1.0.0",
		OS:           "Windows",
		Arch:         "x64",
		Stage:        "download",
		ErrorMsg:     "连接超时 (Connection timeout)",
		FailedAt:     time.Now(),
	}

	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadFailed, failedPayload))

	// 验证 tool_sync_state 记录
	var stateCount int
	var status, errorMsg string
	err = db.QueryRow("SELECT COUNT(*), status, error_message FROM tool_sync_state WHERE software_id = ?", "test.failed.app").Scan(&stateCount, &status, &errorMsg)
	if err != nil || stateCount != 1 {
		t.Fatalf("expected 1 record in tool_sync_state, got %d, err: %v", stateCount, err)
	}
	if status != "FAILED" {
		t.Fatalf("expected status FAILED, got %s", status)
	}
	if errorMsg != "[download] 连接超时 (Connection timeout)" {
		t.Fatalf("unexpected errorMsg: %s", errorMsg)
	}

	// 验证 tool_sync_subscription 状态
	var subStatus, subError string
	err = db.QueryRow("SELECT last_sync_status, error_msg FROM tool_sync_subscription WHERE software_id = ?", "test.failed.app").Scan(&subStatus, &subError)
	if err != nil || subStatus != "FAILED" {
		t.Fatalf("expected subscription status FAILED, got %s, err: %v", subStatus, err)
	}

	// 2. 测试 EventDownloadSucceed 成功入库
	tmpIncoming, _ := os.MkdirTemp("", "test_arch_incoming_success_*")
	defer os.RemoveAll(tmpIncoming)
	cfg.Storage.IncomingDir = tmpIncoming
	tmpFile := filepath.Join(tmpIncoming, "app.exe")
	_ = os.WriteFile(tmpFile, []byte("ok content"), 0644)

	successPayload := &bus.DownloadSuccessPayload{
		BatchID:       "batch-s-1",
		TaskID:        "task-s-1",
		SoftwareID:    "test.failed.app",
		SoftwareName:  "Test Failed App",
		Version:       "1.0.0",
		OS:            "Windows",
		Arch:          "x64",
		SHA256:        "abc123456",
		SizeBytes:     10,
		LocalFilePath: tmpFile,
		LocalFileName: "app.exe",
		PublishTime:   "2026-08-26",
		CompletedAt:   time.Now(),
	}

	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadSucceed, successPayload))

	// 验证 tool_sync_state 是否新增了 SUCCESS 记录
	var totalStateCount int
	_ = db.QueryRow("SELECT COUNT(*) FROM tool_sync_state WHERE software_id = ?", "test.failed.app").Scan(&totalStateCount)
	if totalStateCount != 2 {
		t.Fatalf("expected 2 records in tool_sync_state (1 failed, 1 success), got %d", totalStateCount)
	}

	// 验证 subscription 状态已翻转为 SUCCESS
	_ = db.QueryRow("SELECT last_sync_status, error_msg FROM tool_sync_subscription WHERE software_id = ?", "test.failed.app").Scan(&subStatus, &subError)
	if subStatus != "SUCCESS" || subError != "" {
		t.Fatalf("expected subscription status SUCCESS and empty error, got status=%s, error=%s", subStatus, subError)
	}
}
