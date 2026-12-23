package fetcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestIsHealthyWingetGitRepo_RejectsPartialCloneAndCleanRecovers(t *testing.T) {
	cacheDir := t.TempDir()

	// Simulate an interrupted git clone: .git directory exists, but manifests/ is missing
	if err := os.MkdirAll(filepath.Join(cacheDir, ".git"), 0755); err != nil {
		t.Fatalf("mkdir .git failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, ".git", "HEAD"), []byte("ref: refs/heads/master\n"), 0644); err != nil {
		t.Fatalf("write HEAD failed: %v", err)
	}

	healthy, head := isHealthyWingetGitRepo(context.Background(), "git", cacheDir)
	if healthy || head != "" {
		t.Fatalf("expected partial .git without manifests to be unhealthy, got healthy=%v head=%q", healthy, head)
	}

	// Self-healing cleanup should empty cacheDir while keeping cacheDir itself intact
	if err := cleanDirectoryContents(cacheDir); err != nil {
		t.Fatalf("cleanDirectoryContents failed: %v", err)
	}
	if fi, err := os.Stat(cacheDir); err != nil || !fi.IsDir() {
		t.Fatalf("expected cacheDir itself to still exist after cleanup, err=%v", err)
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected cacheDir to be empty after cleanup, found %d entries", len(entries))
	}
}

