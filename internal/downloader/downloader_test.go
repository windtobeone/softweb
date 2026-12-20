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
	"softweb/internal/netutil"
)

func TestDownloader_SuccessAndHashVerify(t *testing.T) {
	netutil.SetAllowPrivateForTest(t, true)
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
		Source:       "winget",
		DownloadURL:  server.URL + "/7z2407-x64.exe",
		SHA256:       expectedSHA256,
	}

	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadTaskReady, task))

	select {
	case successPayload := <-successChan:
		if successPayload.Source != "winget" {
			t.Fatalf("expected propagated source 'winget', got %q", successPayload.Source)
		}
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
	netutil.SetAllowPrivateForTest(t, true)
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

func TestDownloader_ReloadConfigUpdatesSemaphoreLimit(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Sync.Concurrency = 1
	cfg.Storage.IncomingDir = t.TempDir()
	d := NewDownloader(nil, cfg)
	defer d.Close()

	d.sem.Acquire()
	acquired := make(chan struct{})
	go func() {
		d.sem.Acquire()
		close(acquired)
	}()

	select {
	case <-acquired:
		t.Fatalf("second acquire should block while concurrency=1")
	case <-time.After(30 * time.Millisecond):
	}

	cfg.Lock()
	cfg.Sync.Concurrency = 2
	cfg.Unlock()
	d.ReloadConfig()

	select {
	case <-acquired:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected second acquire to unblock after ReloadConfig")
	}
	d.sem.Release()
	d.sem.Release()
}

func TestExtractFileNameFromURL_DualArchIsolation(t *testing.T) {
	armName := extractFileNameFromURL("https://desktop.docker.com/mac/main/arm64/1/Docker.dmg", "Docker", "4.35", "arm64", "macOS")
	x64Name := extractFileNameFromURL("https://desktop.docker.com/mac/main/amd64/1/Docker.dmg", "Docker", "4.35", "x64", "macOS")
	if armName != "Docker-arm64.dmg" || x64Name != "Docker-x64.dmg" {
		t.Fatalf("expected arch-qualified filenames, got arm=%q x64=%q", armName, x64Name)
	}
	alreadyArch := extractFileNameFromURL("https://example.com/7z2407-x64.exe", "7-Zip", "24.07", "x64", "Windows")
	if alreadyArch != "7z2407-x64.exe" {
		t.Fatalf("expected filename already containing arch hint to stay unchanged, got %q", alreadyArch)
	}
}

func TestDownloader_DualArchConcurrentIsolation(t *testing.T) {
	netutil.SetAllowPrivateForTest(t, true)
	armContent := []byte("APPLE-SILICON-BINARY-PAYLOAD-1234567890")
	x64Content := []byte("INTEL-X64-BINARY-PAYLOAD-ABCDEFGHIJKL")
	armSum := sha256.Sum256(armContent)
	x64Sum := sha256.Sum256(x64Content)
	armSHA := hex.EncodeToString(armSum[:])
	x64SHA := hex.EncodeToString(x64Sum[:])

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/arm64/Docker.dmg":
			w.Header().Set("Content-Length", strconv.Itoa(len(armContent)))
			_, _ = w.Write(armContent)
		case "/x64/Docker.dmg":
			w.Header().Set("Content-Length", strconv.Itoa(len(x64Content)))
			_, _ = w.Write(x64Content)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	eb := bus.NewEventBus(8)
	defer eb.Close()

	cfg := config.DefaultConfig()
	cfg.Sync.Concurrency = 4
	cfg.Storage.IncomingDir = t.TempDir()

	d := NewDownloader(eb, cfg)
	results := make(chan *bus.DownloadSuccessPayload, 2)
	eb.Subscribe(bus.EventDownloadSucceed, func(ctx context.Context, event bus.Event) error {
		if p, ok := event.Payload.(*bus.DownloadSuccessPayload); ok {
			results <- p
		}
		return nil
	})

	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadTaskReady, &bus.DownloadTaskPayload{
		BatchID:      "batch-dual",
		TaskID:       "docker-arm64",
		SoftwareID:   "docker",
		SoftwareName: "Docker",
		Version:      "4.35",
		OS:           "macOS",
		Arch:         "arm64",
		Source:       "brew_cask",
		DownloadURL:  server.URL + "/arm64/Docker.dmg",
		SHA256:       armSHA,
	}))
	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadTaskReady, &bus.DownloadTaskPayload{
		BatchID:      "batch-dual",
		TaskID:       "docker-x64",
		SoftwareID:   "docker",
		SoftwareName: "Docker",
		Version:      "4.35",
		OS:           "macOS",
		Arch:         "x64",
		Source:       "brew_cask",
		DownloadURL:  server.URL + "/x64/Docker.dmg",
		SHA256:       x64SHA,
	}))

	seen := make(map[string]string)
	for i := 0; i < 2; i++ {
		select {
		case p := <-results:
			seen[p.Arch] = p.LocalFileName
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for dual-arch downloads, got %v", seen)
		}
	}
	d.Close()

	if seen["arm64"] != "Docker-arm64.dmg" || seen["x64"] != "Docker-x64.dmg" {
		t.Fatalf("expected isolated dual-arch filenames, got %v", seen)
	}
}
