package parser

import (
	"testing"
	"time"

	"softweb/internal/bus"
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
