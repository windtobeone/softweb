package config

import (
	"path/filepath"
	"testing"
)

func TestNormalizeVisiblePlatforms(t *testing.T) {
	got := NormalizeVisiblePlatforms([]string{"linux", "WIN", "darwin", "Windows", "unknown"})
	want := []string{"Windows", "macOS", "Linux"}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("at %d: expected %q, got %q", i, want[i], got[i])
		}
	}

	empty := NormalizeVisiblePlatforms([]string{})
	if len(empty) != 0 {
		t.Fatalf("expected empty slice, got %v", empty)
	}
}

func TestLoadConfig_DefaultsPortalVisiblePlatforms(t *testing.T) {
	tmpDir := t.TempDir()
	cfg, err := LoadConfig(filepath.Join(tmpDir, "nonexistent.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if len(cfg.Portal.VisiblePlatforms) != 2 || cfg.Portal.VisiblePlatforms[0] != "Windows" || cfg.Portal.VisiblePlatforms[1] != "macOS" {
		t.Fatalf("expected default [Windows macOS], got %v", cfg.Portal.VisiblePlatforms)
	}
}

