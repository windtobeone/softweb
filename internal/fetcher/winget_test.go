package fetcher

import (
	"os"
	"path/filepath"
	"testing"

	"softweb/internal/bus"
	"softweb/internal/config"
)

func TestWingetFetcher_LocateAndReadRawMeta(t *testing.T) {
	eb := bus.NewEventBus(5)
	defer eb.Close()

	cfg := config.DefaultConfig()
	tmpCache, err := os.MkdirTemp("", "test_winget_cache_*")
	if err != nil {
		t.Fatalf("failed to create temp cache dir: %v", err)
	}
	defer os.RemoveAll(tmpCache)
	cfg.Sources.Winget.CacheDir = tmpCache

	// Mock winget directory structure: manifests/7/7zip/7zip/24.07/7zip.7zip.installer.yaml
	verDir := filepath.Join(tmpCache, "manifests", "7", "7zip", "7zip", "24.07")
	_ = os.MkdirAll(verDir, 0755)

	yamlData := `
PackageIdentifier: 7zip.7zip
PackageVersion: 24.07
PackageName: 7-Zip
---
Installers:
  - Architecture: x64
    InstallerUrl: https://www.7-zip.org/a/7z2407-x64.exe
    InstallerSha256: 66f36611598f828a11b6be91e92c2b3e8e2b79a32c25345a3089d44f6f8bb932
`
	_ = os.WriteFile(filepath.Join(verDir, "7zip.7zip.installer.yaml"), []byte(yamlData), 0644)

	wf := NewWingetFetcher(eb, cfg, nil, nil)
	raw, err := wf.ReadSoftwareRawMeta("batch-test", "7zip.7zip")
	if err != nil {
		t.Fatalf("failed to read raw meta: %v", err)
	}

	if raw.SoftwareID != "7zip.7zip" {
		t.Errorf("expected 7zip.7zip, got %s", raw.SoftwareID)
	}
	if raw.MetaVersion != "24.07" {
		t.Errorf("expected version 24.07, got %s", raw.MetaVersion)
	}
}
