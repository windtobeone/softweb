package downloader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
)

func TestDownloader_SuccessAndHashVerify(t *testing.T) {
	testContent := []byte("Hello, this is a simulated 7-Zip installation package binary content.")
	hasher := sha256.New()
	hasher.Write(testContent)
	expectedSHA256 := hex.EncodeToString(hasher.Sum(nil))

	// Mock HTTP Server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(testContent)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(testContent)
	}))
	defer server.Close()

	eb := bus.NewEventBus(5)
	defer eb.Close()

	cfg := config.DefaultConfig()
	tmpIncoming, err := os.MkdirTemp("", "test_incoming_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpIncoming)
	cfg.Storage.IncomingDir = tmpIncoming

	d := NewDownloader(eb, cfg)

	successChan := make(chan *bus.DownloadSuccessPayload, 1)
	eb.Subscribe(bus.EventDownloadSucceed, func(ctx context.Context, event bus.Event) error {
		if p, ok := event.Payload.(*bus.DownloadSuccessPayload); ok {
			successChan <- p
		}
		return nil
	})

	task := &bus.DownloadTaskPayload{
		BatchID:      "batch-dl-1",
		TaskID:       "task-7zip-1",
		SoftwareID:   "7zip.7zip",
		SoftwareName: "7-Zip",
		Version:      "24.07",
		OS:           "Windows",
		Arch:         "x64",
		DownloadURL:  server.URL + "/7z2407-x64.exe",
		SHA256:       expectedSHA256,
	}

	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadTaskReady, task))

	select {
	case successPayload := <-successChan:
		if successPayload.SHA256 != expectedSHA256 {
			t.Fatalf("expected sha256 %s, got %s", expectedSHA256, successPayload.SHA256)
		}
		if successPayload.SizeBytes != int64(len(testContent)) {
			t.Fatalf("expected size %d, got %d", len(testContent), successPayload.SizeBytes)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for EventDownloadSucceed")
	}

	d.Close()
}

func TestDownloader_HashMismatch(t *testing.T) {
	testContent := []byte("Different content for mismatch test")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(testContent)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(testContent)
	}))
	defer server.Close()

	eb := bus.NewEventBus(5)
	defer eb.Close()

	cfg := config.DefaultConfig()
	tmpIncoming, _ := os.MkdirTemp("", "test_incoming_*")
	defer os.RemoveAll(tmpIncoming)
	cfg.Storage.IncomingDir = tmpIncoming

	d := NewDownloader(eb, cfg)

	failedChan := make(chan *bus.DownloadFailedPayload, 1)
	eb.Subscribe(bus.EventDownloadFailed, func(ctx context.Context, event bus.Event) error {
		if p, ok := event.Payload.(*bus.DownloadFailedPayload); ok {
			failedChan <- p
		}
		return nil
	})

	task := &bus.DownloadTaskPayload{
		BatchID:      "batch-dl-2",
		TaskID:       "task-7zip-2",
		SoftwareID:   "7zip.7zip",
		SoftwareName: "7-Zip",
		Version:      "24.07",
		OS:           "Windows",
		Arch:         "x64",
		DownloadURL:  server.URL + "/7z.exe",
		SHA256:       "0000000000000000000000000000000000000000000000000000000000000000", // Intentional mismatch
	}

	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadTaskReady, task))

	select {
	case failedPayload := <-failedChan:
		if failedPayload.Stage != "verify" {
			t.Fatalf("expected stage 'verify', got %s", failedPayload.Stage)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for EventDownloadFailed")
	}

	d.Close()
}
