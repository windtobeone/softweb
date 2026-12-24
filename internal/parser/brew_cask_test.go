package parser

import (
	"encoding/json"
	"testing"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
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

func TestBrewCaskParser_NoCheckSHAAndArchPolicy(t *testing.T) {
	cask := caskItemModel{
		Token:   "demo-dual",
		Name:    []string{"Demo Dual"},
		Desc:    "Dual arch app with no_check",
		Version: "2.0.0",
		URL:     "https://example.com/demo-2.0.0-arm64.dmg",
		SHA256:  "no_check",
		Variations: map[string]caskVariation{
			"ventura": {
				URL:    "https://example.com/demo-2.0.0-x86_64.dmg",
				SHA256: "NO_CHECK",
			},
		},
	}
	rawBytes, _ := json.Marshal(cask)
	raw := &bus.RawMetaPayload{
		BatchID:      "batch-policy",
		Source:       "brew_cask",
		SoftwareID:   "demo-dual",
		SoftwareName: "Demo Dual",
		RawBytes:     rawBytes,
		Format:       "json",
	}

	// 1. Default "both" emits both arm64 & x64 with normalized empty SHA256 (skipping "no_check")
	cfgBoth := config.DefaultConfig()
	cfgBoth.Sources.BrewCask.ArchPolicy = "both"
	tasksBoth, err := NewBrewCaskParser(nil, nil, cfgBoth).ParseCaskJSON(raw)
	if err != nil || len(tasksBoth) != 2 {
		t.Fatalf("expected 2 tasks for policy=both, got len=%d err=%v", len(tasksBoth), err)
	}
	for _, tk := range tasksBoth {
		if tk.SHA256 != "" {
			t.Fatalf("expected no_check sha256 to normalize to empty string, got %q", tk.SHA256)
		}
	}

	// 2. Policy "arm64" emits ONLY arm64
	cfgArm := config.DefaultConfig()
	cfgArm.Sources.BrewCask.ArchPolicy = "arm64"
	tasksArm, err := NewBrewCaskParser(nil, nil, cfgArm).ParseCaskJSON(raw)
	if err != nil || len(tasksArm) != 1 || tasksArm[0].Arch != "arm64" {
		t.Fatalf("expected only arm64 task for policy=arm64, got %+v err=%v", tasksArm, err)
	}

	// 3. Policy "x64" emits ONLY x64
	cfgX64 := config.DefaultConfig()
	cfgX64.Sources.BrewCask.ArchPolicy = "x64"
	tasksX64, err := NewBrewCaskParser(nil, nil, cfgX64).ParseCaskJSON(raw)
	if err != nil || len(tasksX64) != 1 || tasksX64[0].Arch != "x64" {
		t.Fatalf("expected only x64 task for policy=x64, got %+v err=%v", tasksX64, err)
	}

	// 4. Universal single-package cask still downloads regardless of arch policy
	uniCask := caskItemModel{
		Token:   "wechat",
		Name:    []string{"WeChat"},
		Version: "4.2.1",
		URL:     "https://example.com/WeChat_universal.dmg",
		SHA256:  "no_check",
	}
	uniBytes, _ := json.Marshal(uniCask)
	tasksUni, err := NewBrewCaskParser(nil, nil, cfgArm).ParseCaskJSON(&bus.RawMetaPayload{
		Source:     "brew_cask",
		SoftwareID: "wechat",
		RawBytes:   uniBytes,
	})
	if err != nil || len(tasksUni) != 1 || tasksUni[0].Arch != "all" || tasksUni[0].SHA256 != "" {
		t.Fatalf("expected 1 universal task with empty sha256, got %+v err=%v", tasksUni, err)
	}
}
