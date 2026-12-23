package fetcher

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/netutil"
)

func TestWingetCloudCatalog_RangeResumeOnTruncatedStream(t *testing.T) {
	netutil.SetAllowPrivateForTest(t, true)

	// Build a valid gzipped JSON payload > 600KB so Range resume spans multiple chunks
	type pkg struct {
		ID      string `json:"package_identifier"`
		Name    string `json:"package_name"`
		Version string `json:"package_version"`
		Desc    string `json:"description"`
	}
	padding := strings.Repeat("A", 4096)
	var items []pkg
	for i := 0; i < 300; i++ {
		items = append(items, pkg{
			ID:      fmt.Sprintf("Test.App%d", i),
			Name:    fmt.Sprintf("App %d", i),
			Version: "1.0.0",
			Desc:    padding,
		})
	}
	rawJSON, err := json.Marshal(items)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if _, err := gw.Write(rawJSON); err != nil {
		t.Fatalf("gzip write failed: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close failed: %v", err)
	}
	payload := gzBuf.Bytes()
	if len(payload) < 1024 {
		t.Fatalf("expected non-trivial gzip payload, got %d", len(payload))
	}

	truncateAt := len(payload) / 3
	rangeHits := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rangeHdr := r.Header.Get("Range")
		if rangeHdr == "" {
			// Simulate Nginx cutting the initial full response prematurely
			w.Header().Set("Content-Type", "application/gzip")
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload[:truncateAt])
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
			return
		}
		rangeHits++
		var start, end int
		if _, err := fmt.Sscanf(rangeHdr, "bytes=%d-%d", &start, &end); err != nil {
			http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if end >= len(payload) {
			end = len(payload) - 1
		}
		chunk := payload[start : end+1]
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.Itoa(len(chunk)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(chunk)
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	f := NewWingetFetcher(nil, cfg, nil, nil)

	got, isGzip, err := f.downloadCloudCatalogBytes(context.Background(), srv.URL+"/winget.json.gz", 64<<20)
	if err != nil {
		t.Fatalf("expected Range resume to recover truncated stream, got err: %v", err)
	}
	if !isGzip {
		t.Fatalf("expected isGzip=true")
	}
	if rangeHits == 0 {
		t.Fatalf("expected Range resume requests to be issued")
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("reassembled bytes mismatch: got %d bytes, want %d bytes", len(got), len(payload))
	}
}

func TestBrewCaskFetcher_SingleCaskEndpointAndLocalCacheFallback(t *testing.T) {
	netutil.SetAllowPrivateForTest(t, true)

	singleRequested := false
	bulkRequested := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/cask/wechat.json" {
			singleRequested = true
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token":"wechat","name":["WeChat","微信"],"version":"4.2.1.100,270692","url":"https://dldir1.qq.com/weixin/Universal/Mac/xWeChatMac_universal_4.2.1.100_270692.dmg","sha256":"abc123"}`))
			return
		}
		if r.URL.Path == "/api/cask.json" {
			bulkRequested = true
		}
		http.Error(w, "mirror unavailable", http.StatusBadGateway)
	}))
	defer srv.Close()

	eb := bus.NewEventBus(4)
	defer eb.Close()
	gotCh := make(chan *bus.RawMetaPayload, 2)
	eb.Subscribe(bus.EventRawMetaReady, func(ctx context.Context, event bus.Event) error {
		if p, ok := event.Payload.(*bus.RawMetaPayload); ok {
			gotCh <- p
		}
		return nil
	})

	cfg := config.DefaultConfig()
	cfg.Storage.DBPath = filepath.Join(t.TempDir(), "brew.db")
	cfg.Sources.BrewCask.Enabled = true
	cfg.Sources.BrewCask.APIURL = srv.URL + "/api/cask.json"

	db, err := database.InitDB(cfg)
	if err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	defer db.Close()

	// Pre-populate catalog with raw_meta for fallback test
	cachedItem := CaskItem{
		Token:   "wechat",
		Name:    []string{"微信", "WeChat"},
		Version: "4.2.1.100,270692",
		URL:     "https://dldir1.qq.com/weixin/Universal/Mac/xWeChatMac_universal_4.2.1.100_270692.dmg",
		SHA256:  "abc123",
	}
	cachedBytes, _ := json.Marshal(cachedItem)
	_, err = db.Exec(
		`INSERT INTO tool_sync_catalog (id, name, publisher, latest_version, os, source, raw_meta) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"wechat", "微信 (WeChat)", "Homebrew", cachedItem.Version, "macOS", "brew_cask", string(cachedBytes),
	)
	if err != nil {
		t.Fatalf("insert catalog failed: %v", err)
	}

	f := NewBrewCaskFetcher(eb, cfg, db, nil)

	// 1. Single-target Fetch should hit /api/cask/wechat.json directly, NOT bulk /api/cask.json
	if err := f.Fetch(context.Background(), "batch-1", []string{"wechat"}); err != nil {
		t.Fatalf("Fetch single cask failed: %v", err)
	}
	select {
	case p := <-gotCh:
		if p.SoftwareID != "wechat" || p.MetaVersion != "4.2.1.100,270692" {
			t.Fatalf("unexpected RawMetaPayload: %+v", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for EventRawMetaReady")
	}
	if !singleRequested {
		t.Fatalf("expected single-cask endpoint /api/cask/wechat.json to be requested")
	}
	if bulkRequested {
		t.Fatalf("did not expect bulk /api/cask.json to be requested for a single target")
	}

	// 2. Local raw_meta cache read works cleanly as fallback
	cached, ok := f.readCaskFromLocalCatalog("wechat")
	if !ok || cached == nil || cached.URL != cachedItem.URL {
		t.Fatalf("expected local catalog fallback to return cached CaskItem, got ok=%v item=%+v", ok, cached)
	}
}

