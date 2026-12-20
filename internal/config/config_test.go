package config

import (
	"net/http"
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
	t.Setenv("SOFTWEB_STORAGE_ROOT", filepath.Join(tmpDir, "files"))
	t.Setenv("SOFTWEB_INCOMING_DIR", filepath.Join(tmpDir, "incoming"))
	t.Setenv("SOFTWEB_ICONS_DIR", filepath.Join(tmpDir, "icons"))
	t.Setenv("SOFTWEB_DB_PATH", filepath.Join(tmpDir, "db", "soft.db"))
	t.Setenv("SOFTWEB_WINGET_CACHE_DIR", filepath.Join(tmpDir, "cache", "winget"))

	cfg, err := LoadConfig(filepath.Join(tmpDir, "nonexistent.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if len(cfg.Portal.VisiblePlatforms) != 2 || cfg.Portal.VisiblePlatforms[0] != "Windows" || cfg.Portal.VisiblePlatforms[1] != "macOS" {
		t.Fatalf("expected default [Windows macOS], got %v", cfg.Portal.VisiblePlatforms)
	}
}

func TestIsPathWithinBase(t *testing.T) {
	base := filepath.Join(t.TempDir(), "base")
	if !IsPathWithinBase(base, base) {
		t.Fatalf("expected base itself to be allowed")
	}
	if !IsPathWithinBase(filepath.Join(base, "sub", "a.png"), base) {
		t.Fatalf("expected nested file inside base to be allowed")
	}
	if IsPathWithinBase(filepath.Join(base, "..", "other", "a.png"), base) {
		t.Fatalf("expected traversal outside base to be rejected")
	}
	if IsPathWithinBase(base+"2/a.png", base) {
		t.Fatalf("expected sibling prefix trick to be rejected")
	}
	if IsPathWithinBase("", base) || IsPathWithinBase(base, "") {
		t.Fatalf("expected empty path to be rejected")
	}
}

func TestConfig_DynamicProxyAndConcurrency(t *testing.T) {
	cfg := DefaultConfig()
	proxyFn := DynamicProxyFunc(cfg)
	req, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)

	cfg.Lock()
	cfg.Sync.Proxy = "http://127.0.0.1:7890"
	cfg.Sync.Concurrency = 7
	cfg.Unlock()

	if cfg.GetConcurrency() != 7 {
		t.Fatalf("expected concurrency 7, got %d", cfg.GetConcurrency())
	}
	u, err := proxyFn(req)
	if err != nil || u == nil || u.String() != "http://127.0.0.1:7890" {
		t.Fatalf("expected dynamic proxy http://127.0.0.1:7890, got %v (err=%v)", u, err)
	}
}

