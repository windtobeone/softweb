package watchdog

import (
	"database/sql"
	"testing"

	"softweb/internal/config"
	"softweb/internal/database"
	_ "modernc.org/sqlite"
)

func TestWatchdog_RecoverStartupState(t *testing.T) {
	rawDB, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	defer rawDB.Close()

	_, err = rawDB.Exec(`
		CREATE TABLE tool_sync_state (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			software_id TEXT,
			version TEXT,
			os TEXT,
			arch TEXT,
			sha256 TEXT,
			status TEXT,
			error_message TEXT
		);
		CREATE TABLE tool_sync_subscription (
			software_id TEXT PRIMARY KEY,
			last_sync_status TEXT,
			error_msg TEXT
		);
		CREATE TABLE tool_catalog_sync_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			status TEXT,
			error_msg TEXT
		);
		CREATE TABLE tool_package (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			local_file_path TEXT,
			file_status INTEGER
		);

		INSERT INTO tool_sync_state (software_id, version, os, arch, sha256, status, error_message) VALUES ('app1', '1.0', 'Windows', 'x64', '', 'RUNNING', ''), ('app2', '1.0', 'Windows', 'x64', '', 'SUCCESS', '');
		INSERT INTO tool_sync_subscription (software_id, last_sync_status, error_msg) VALUES ('app1', 'RUNNING', '');
		INSERT INTO tool_catalog_sync_log (status, error_msg) VALUES ('running', ''), ('success', '');
		INSERT INTO tool_package (local_file_path, file_status) VALUES ('non_existent.exe', 0);
	`)
	if err != nil {
		t.Fatalf("failed to create schema: %v", err)
	}

	db := &database.DB{DB: rawDB}
	cfg := &config.Config{}
	cfg.Storage.RootDir = t.TempDir()

	RecoverStartupState(db, cfg)

	var syncStatus, syncErrMsg string
	_ = rawDB.QueryRow("SELECT status, error_message FROM tool_sync_state WHERE id = 1").Scan(&syncStatus, &syncErrMsg)
	if syncStatus != "INTERRUPTED" {
		t.Errorf("expected INTERRUPTED, got %s", syncStatus)
	}

	var subStatus string
	_ = rawDB.QueryRow("SELECT last_sync_status FROM tool_sync_subscription WHERE software_id = 'app1'").Scan(&subStatus)
	if subStatus != "INTERRUPTED" {
		t.Errorf("expected subscription status INTERRUPTED, got %s", subStatus)
	}

	var catStatus string
	_ = rawDB.QueryRow("SELECT status FROM tool_catalog_sync_log WHERE id = 1").Scan(&catStatus)
	if catStatus != "interrupted" {
		t.Errorf("expected interrupted, got %s", catStatus)
	}

	var pkgStatus int
	_ = rawDB.QueryRow("SELECT file_status FROM tool_package WHERE id = 1").Scan(&pkgStatus)
	if pkgStatus != 2 {
		t.Errorf("expected file_status = 2 (missing), got %d", pkgStatus)
	}
}
