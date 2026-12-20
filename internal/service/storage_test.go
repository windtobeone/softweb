package service

import (
	"os"
	"path/filepath"
	"testing"

	"softweb/internal/config"
)

func TestStorageService_ResolveSafePathAndTraversalRejection(t *testing.T) {
	tmp := t.TempDir()
	rootDir := filepath.Join(tmp, "root")
	incomingDir := filepath.Join(tmp, "incoming")
	outsideDir := filepath.Join(tmp, "outside")
	_ = os.MkdirAll(rootDir, 0755)
	_ = os.MkdirAll(incomingDir, 0755)
	_ = os.MkdirAll(outsideDir, 0755)

	cfg := config.DefaultConfig()
	cfg.Storage.RootDir = rootDir
	cfg.Storage.IncomingDir = incomingDir
	st := NewStorageService(cfg)

	// Valid relative path inside rootDir
	insideFile := filepath.Join(rootDir, "app.exe")
	_ = os.WriteFile(insideFile, []byte("ok"), 0644)
	resolved, err := st.ResolveSafePath("app.exe")
	if err != nil || resolved != insideFile {
		t.Fatalf("expected valid path inside rootDir, got (%q, %v)", resolved, err)
	}

	// Path traversal via ..
	if _, err := st.ResolveSafePath("../outside/secret.txt"); err == nil {
		t.Fatalf("expected traversal path to be rejected")
	}

	// Absolute path outside root/incoming
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	_ = os.WriteFile(outsideFile, []byte("secret"), 0644)
	if _, err := st.ResolveSafePath(outsideFile); err == nil {
		t.Fatalf("expected absolute path outside storage root to be rejected")
	}

	// Symlink escape inside rootDir pointing outside
	symlinkPath := filepath.Join(rootDir, "escape.exe")
	if err := os.Symlink(outsideFile, symlinkPath); err == nil {
		if _, err := st.ResolveSafePath("escape.exe"); err == nil {
			t.Fatalf("expected symlink escape outside storage root to be rejected")
		}
		if err := st.DeleteFile("escape.exe"); err == nil {
			t.Fatalf("expected DeleteFile on symlink escape to be rejected")
		}
	}
}

