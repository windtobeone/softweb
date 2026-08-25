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
		CREATE TABLE tool_sync_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			status TEXT,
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

		INSERT INTO tool_sync_log (status, error_msg) VALUES ('running', ''), ('success', '');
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
	_ = rawDB.QueryRow("SELECT status, error_msg FROM tool_sync_log WHERE id = 1").Scan(&syncStatus, &syncErrMsg)
	if syncStatus != "interrupted" {
		t.Errorf("expected interrupted, got %s", syncStatus)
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
