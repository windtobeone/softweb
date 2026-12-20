package fetcher

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/netutil"
)

func TestBrewCaskFetcher_SyncCatalog(t *testing.T) {
	netutil.SetAllowPrivateForTest(t, true)
	casks := []CaskItem{
		{
			Token:    "visual-studio-code",
			Name:     []string{"Microsoft Visual Studio Code", "VS Code"},
			Desc:     "Open-source code editor",
			Homepage: "https://code.visualstudio.com/",
			Version:  "1.87.0",
			URL:      "https://update.code.visualstudio.com/1.87.0/darwin/stable",
			SHA256:   "8f3c7e1a9d000000000000000000000000000000000000000000000000000000",
		},
		{
			Token:    "iterm2",
			Name:     []string{"iTerm2"},
			Desc:     "Terminal emulator",
			Homepage: "https://iterm2.com/",
			Version:  "3.4.23",
			URL:      "https://iterm2.com/downloads/stable/iTerm2-3_4_23.zip",
			SHA256:   "1111111111111111111111111111111111111111111111111111111111111111",
		},
	}

	data, _ := json.Marshal(casks)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}))
	defer server.Close()

	eb := bus.NewEventBus(5)
	defer eb.Close()

	cfg := config.DefaultConfig()
	cfg.Sources.BrewCask.APIURL = server.URL

	f := NewBrewCaskFetcher(eb, cfg, nil, nil)
	items, err := f.fetchCaskIndex(context.Background())
	if err != nil {
		t.Fatalf("failed to fetch cask index: %v", err)
	}

	if len(items) != 2 {
		t.Fatalf("expected 2 casks, got %d", len(items))
	}
	if items[0].Token != "visual-studio-code" {
		t.Errorf("expected token visual-studio-code, got %s", items[0].Token)
	}
}
