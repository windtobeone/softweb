package parser

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"softweb/internal/database"
	"softweb/internal/model"
)

func TestCheckPackageUpToDate_ExactMatchAndAntiDowngrade(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_parser.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer rawDB.Close()

	if _, err := rawDB.Exec(model.SchemaSQL); err != nil {
		t.Fatalf("schema failed: %v", err)
	}
	db := &database.DB{DB: rawDB}

	rootDir := filepath.Join(tmpDir, "files")
	pkgDir := filepath.Join(rootDir, "windows", "VSCode", "2.0.0")
	if err := os.MkdirAll(pkgDir, 0755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	pkgFile := filepath.Join(pkgDir, "vscode.exe")
	if err := os.WriteFile(pkgFile, []byte("installer-bytes"), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}

	_, _ = db.Exec(`INSERT INTO tool_category (id, name, sort, status) VALUES (1, '开发工具', 1, 1)`)
	_, _ = db.Exec(`INSERT INTO tool_software (id, category_id, name, latest_ver, status, source, source_software_id) VALUES (1, 1, 'VS Code 定制名', '2.0.0', 1, 'winget', 'Microsoft.VisualStudioCode')`)
	_, _ = db.Exec(`INSERT INTO tool_package (software_id, version, os, arch, size, size_bytes, sha256, local_file_path, local_file_name, file_status, tag_type, publish_time) VALUES (1, '2.0.0', 'Windows', 'x64', '15 B', 15, 'abc123', 'windows/VSCode/2.0.0/vscode.exe', 'vscode.exe', 1, 1, '2026-12-09')`)

	// 1. Exact version + SHA match via source_software_id (even though display name changed)
	skip, reason := checkPackageUpToDate(db, versionCheckParams{
		SourceSoftwareID: "Microsoft.VisualStudioCode",
		SoftwareName:     "Visual Studio Code",
		Version:          "2.0.0",
		Arch:             "x64",
		SHA256:           "abc123",
		RootDir:          rootDir,
	})
	if !skip || reason != "already_exists" {
		t.Fatalf("expected skip=true reason=already_exists, got skip=%v reason=%q", skip, reason)
	}

	// 2. Older version is skipped as downgrade
	skipDown, reasonDown := checkPackageUpToDate(db, versionCheckParams{
		SourceSoftwareID: "Microsoft.VisualStudioCode",
		SoftwareName:     "Visual Studio Code",
		Version:          "1.9.5",
		Arch:             "x64",
		SHA256:           "oldsha",
		RootDir:          rootDir,
	})
	if !skipDown || reasonDown != "downgrade_skipped" {
		t.Fatalf("expected skip=true reason=downgrade_skipped, got skip=%v reason=%q", skipDown, reasonDown)
	}

	// 3. Newer version is NOT skipped
	skipNew, reasonNew := checkPackageUpToDate(db, versionCheckParams{
		SourceSoftwareID: "Microsoft.VisualStudioCode",
		SoftwareName:     "Visual Studio Code",
		Version:          "2.1.0",
		Arch:             "x64",
		SHA256:           "newsha",
		RootDir:          rootDir,
	})
	if skipNew {
		t.Fatalf("expected newer version 2.1.0 not to be skipped, got reason=%q", reasonNew)
	}
}

