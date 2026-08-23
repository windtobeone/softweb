package parser

import (
	"encoding/json"
	"testing"
	"time"

	"softweb/internal/bus"
)

func TestBrewCaskParser_ParseCaskJSON(t *testing.T) {
	cask := caskItemModel{
		Token:    "visual-studio-code",
		Name:     []string{"Visual Studio Code"},
		Desc:     "Code editor",
		Homepage: "https://code.visualstudio.com/",
		Version:  "1.87.0",
		URL:      "https://update.code.visualstudio.com/1.87.0/darwin/stable",
		SHA256:   "8f3c7e1a9d000000000000000000000000000000000000000000000000000000",
		Variations: map[string]caskVariation{
			"arm64_ventura": {
				URL:    "https://update.code.visualstudio.com/1.87.0/darwin-arm64/stable",
				SHA256: "4b68e9a2b8000000000000000000000000000000000000000000000000000000",
			},
		},
	}

	rawBytes, _ := json.Marshal(cask)
	raw := &bus.RawMetaPayload{
		BatchID:      "batch-cask-1",
		Source:       "brew_cask",
		SoftwareID:   "visual-studio-code",
		SoftwareName: "Visual Studio Code",
		RawBytes:     rawBytes,
		Format:       "json",
		MetaVersion:  "1.87.0",
		CreatedAt:    time.Now(),
	}

	p := NewBrewCaskParser(nil, nil)
	tasks, err := p.ParseCaskJSON(raw)
	if err != nil {
		t.Fatalf("failed to parse cask JSON: %v", err)
	}

	if len(tasks) != 2 {
		t.Fatalf("expected 2 tasks (arm64 and intel), got %d", len(tasks))
	}

	hasArm64 := false
	hasX64 := false
	for _, task := range tasks {
		if task.Arch == "arm64" {
			hasArm64 = true
		}
		if task.Arch == "x64" || task.Arch == "all" {
			hasX64 = true
		}
		if task.OS != "macOS" {
			t.Errorf("expected OS macOS, got %s", task.OS)
		}
	}

	if !hasArm64 || !hasX64 {
		t.Fatalf("expected both arm64 and x64 tasks generated, got arm64=%v, x64=%v", hasArm64, hasX64)
	}
}
