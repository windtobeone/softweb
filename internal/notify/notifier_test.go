package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
)

func TestNotifier_BroadcastOnFailure(t *testing.T) {
	var alertCount int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&alertCount, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer server.Close()

	eb := bus.NewEventBus(5)
	defer eb.Close()

	cfg := config.DefaultConfig()
	cfg.Notify.WeCom.Enabled = true
	cfg.Notify.WeCom.WebhookURL = server.URL

	_ = NewNotifier(eb, cfg)

	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadFailed, &bus.DownloadFailedPayload{
		SoftwareID:   "7zip.7zip",
		SoftwareName: "7-Zip",
		Version:      "24.07",
		Stage:        "verify",
		ErrorMsg:     "SHA256 mismatch",
		FailedAt:     time.Now(),
	}))

	time.Sleep(100 * time.Millisecond)

	if atomic.LoadInt32(&alertCount) != 1 {
		t.Fatalf("expected 1 webhook notification sent, got %d", alertCount)
	}
}
