package downloader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
)

func TestCheckpoint_RecoverOrphansAndMultiArchAggregation(t *testing.T) {
	tmpIncoming := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Storage.IncomingDir = tmpIncoming

	// 清理测试可能影响到的全局进度槽位
	defer func() {
		GlobalProgress.Clear("orphan.app")
		GlobalProgress.Clear("zero.app")
		GlobalProgress.Clear("wechat")
	}()

	// 1. 孤儿 .meta.json (无对应 .tmp_) -> 应被自动清理
	orphanTmp := filepath.Join(tmpIncoming, ".tmp_orphan.app_1.0_x64_app.exe")
	saveDownloadCheckpoint(orphanTmp, &downloadCheckpoint{
		SoftwareID:   "orphan.app",
		SoftwareName: "Orphan App",
		Version:      "1.0",
		TotalBytes:   1000,
	})

	// 2. 0 字节空分片 + .meta.json -> 两者都应被自动清理
	zeroTmp := filepath.Join(tmpIncoming, ".tmp_zero.app_1.0_x64_zero.exe")
	if err := os.WriteFile(zeroTmp, nil, 0644); err != nil {
		t.Fatalf("write zero tmp: %v", err)
	}
	saveDownloadCheckpoint(zeroTmp, &downloadCheckpoint{
		SoftwareID:   "zero.app",
		SoftwareName: "Zero App",
		Version:      "1.0",
		TotalBytes:   1000,
	})

	// 3. 多架构未完成分片 (arm64: 200/1000, x64: 300/1000 -> 合计 500/2000 = 25.0%)
	armTmp := filepath.Join(tmpIncoming, ".tmp_wechat_4.2.1_arm64_WeChat_arm64.dmg")
	x64Tmp := filepath.Join(tmpIncoming, ".tmp_wechat_4.2.1_x64_WeChat_x64.dmg")
	if err := os.WriteFile(armTmp, make([]byte, 200), 0644); err != nil {
		t.Fatalf("write armTmp: %v", err)
	}
	if err := os.WriteFile(x64Tmp, make([]byte, 300), 0644); err != nil {
		t.Fatalf("write x64Tmp: %v", err)
	}
	saveDownloadCheckpoint(armTmp, &downloadCheckpoint{
		SoftwareID:   "wechat",
		SoftwareName: "微信 Mac 版",
		Version:      "4.2.1",
		OS:           "macos",
		Arch:         "arm64",
		Source:       "brew_cask",
		TotalBytes:   1000,
	})
	saveDownloadCheckpoint(x64Tmp, &downloadCheckpoint{
		SoftwareID:   "wechat",
		SoftwareName: "微信 Mac 版",
		Version:      "4.2.1",
		OS:           "macos",
		Arch:         "x64",
		Source:       "brew_cask",
		TotalBytes:   1000,
	})

	RecoverInterrupted(cfg)

	// 验证孤儿元数据与 0 字节分片已被清理
	if _, err := os.Stat(checkpointMetaPath(orphanTmp)); !os.IsNotExist(err) {
		t.Fatalf("expected orphan meta to be deleted")
	}
	if _, err := os.Stat(zeroTmp); !os.IsNotExist(err) {
		t.Fatalf("expected 0-byte tmp file to be deleted")
	}
	if _, err := os.Stat(checkpointMetaPath(zeroTmp)); !os.IsNotExist(err) {
		t.Fatalf("expected 0-byte meta file to be deleted")
	}

	// 验证多架构聚合进度精确还原
	p, ok := GlobalProgress.Get("wechat")
	if !ok || p == nil {
		t.Fatalf("expected wechat to be recovered into GlobalProgress")
	}
	if p.Stage != "paused" {
		t.Fatalf("expected stage paused, got %q", p.Stage)
	}
	if p.SoftwareName != "微信 Mac 版" || p.Version != "4.2.1" || p.Source != "brew_cask" {
		t.Fatalf("unexpected recovered metadata: %+v", p)
	}
	if p.DownloadedBytes != 500 || p.TotalBytes != 2000 || p.Percent != 25.0 {
		t.Fatalf("expected 500/2000 (25.0%%), got %d/%d (%.1f%%)", p.DownloadedBytes, p.TotalBytes, p.Percent)
	}
}

func TestCheckpoint_PauseRestartResumeAndCancel(t *testing.T) {
	tmpIncoming := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Storage.IncomingDir = tmpIncoming

	// 构造 256 KB 确定性数据并计算 SHA256
	payload := bytes.Repeat([]byte("SOFTWEB-RESUME-DATA-0123456789AB"), 8*1024)
	sum := sha256.Sum256(payload)
	expectedHash := hex.EncodeToString(sum[:])

	firstChunkSent := make(chan struct{}, 1)
	allowRelease := make(chan struct{})
	var sawRangeHeader atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rangeHdr := r.Header.Get("Range")
		if strings.HasPrefix(rangeHdr, "bytes=") {
			sawRangeHeader.Store(true)
			startStr := strings.TrimSuffix(strings.TrimPrefix(rangeHdr, "bytes="), "-")
			start, _ := strconv.Atoi(startStr)
			if start < 0 || start >= len(payload) {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			rem := payload[start:]
			w.Header().Set("Content-Length", strconv.Itoa(len(rem)))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(rem)
			return
		}

		// 首次请求先发前 64 KB 后阻塞，等待测试调用 Pause
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload[:64*1024])
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case firstChunkSent <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-allowRelease:
		}
	}))
	defer srv.Close()
	defer close(allowRelease)

	eb := bus.NewEventBus(4)
	defer eb.Close()

	succeedCh := make(chan *bus.DownloadSuccessPayload, 1)
	eb.Subscribe(bus.EventDownloadSucceed, func(ctx context.Context, ev bus.Event) error {
		if p, ok := ev.Payload.(*bus.DownloadSuccessPayload); ok {
			succeedCh <- p
		}
		return nil
	})

	d := NewDownloader(eb, cfg)
	// 允许连接到本机 httptest.Server
	d.client = srv.Client()

	softID := "qqsoft.22554"
	defer GlobalProgress.Clear(softID)

	task := &bus.DownloadTaskPayload{
		BatchID:      "batch-1",
		TaskID:       "task-1",
		SoftwareID:   softID,
		SoftwareName: "企业微信",
		Version:      "5.0.0",
		OS:           "windows",
		Arch:         "x64",
		Source:       "qq_soft",
		DownloadURL:  srv.URL + "/WeCom_5.0.0.exe",
		SHA256:       expectedHash,
	}

	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadTaskReady, task))

	select {
	case <-firstChunkSent:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for first chunk")
	}

	// 等待少量字节落盘后暂停
	time.Sleep(80 * time.Millisecond)
	d.Pause(softID)
	d.wg.Wait()

	// 模拟服务重启：清空内存进度并执行冷启动自愈
	GlobalProgress.Clear(softID)
	RecoverInterrupted(cfg)

	recovered, ok := GlobalProgress.Get(softID)
	if !ok || recovered == nil {
		t.Fatalf("expected paused task %s to be recovered after simulated restart", softID)
	}
	if recovered.Stage != "paused" || recovered.SoftwareName != "企业微信" || recovered.Version != "5.0.0" {
		t.Fatalf("unexpected recovered task: %+v", recovered)
	}
	if recovered.DownloadedBytes <= 0 || recovered.TotalBytes != int64(len(payload)) || recovered.Percent <= 0 || recovered.Percent >= 100 {
		t.Fatalf("expected partial progress >0%% and <100%%, got %d/%d (%.1f%%)",
			recovered.DownloadedBytes, recovered.TotalBytes, recovered.Percent)
	}

	// 模拟重启后点击“继续”：清空旧内存 payload，派发重新解析后的任务触发 HTTP Range 续传
	d.clearTaskPayloads(softID)
	GlobalProgress.Update(softID, &TaskProgress{
		SoftwareID:      softID,
		Stage:           "prepare",
		DownloadedBytes: recovered.DownloadedBytes,
		TotalBytes:      recovered.TotalBytes,
		Percent:         recovered.Percent,
	})
	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadTaskReady, task))

	select {
	case succ := <-succeedCh:
		if succ.SHA256 != expectedHash || succ.SizeBytes != int64(len(payload)) {
			t.Fatalf("unexpected resumed download result: size=%d hash=%s", succ.SizeBytes, succ.SHA256)
		}
		if !sawRangeHeader.Load() {
			t.Fatalf("expected resumed download to issue HTTP Range request")
		}
		// 完成后伴随 .meta.json 必须已被自动删除
		if _, err := os.Stat(checkpointMetaPath(succ.LocalFilePath)); !os.IsNotExist(err) {
			t.Fatalf("expected sidecar .meta.json to be removed after download succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for resumed download to complete")
	}

	// 验证重启后点击“取消”会同时删除 .tmp_ 与 .meta.json
	cancelID := "qqsoft.99999"
	cancelTmp := filepath.Join(tmpIncoming, ".tmp_qqsoft.99999_1.0_x64_demo.exe")
	if err := os.WriteFile(cancelTmp, []byte("partial"), 0644); err != nil {
		t.Fatalf("write cancelTmp: %v", err)
	}
	saveDownloadCheckpoint(cancelTmp, &downloadCheckpoint{
		SoftwareID:   cancelID,
		SoftwareName: "测试取消软件",
		Version:      "1.0",
		TotalBytes:   1024,
	})
	d.Cancel(cancelID)
	if _, err := os.Stat(cancelTmp); !os.IsNotExist(err) {
		t.Fatalf("expected cancel to delete .tmp_ file")
	}
	if _, err := os.Stat(checkpointMetaPath(cancelTmp)); !os.IsNotExist(err) {
		t.Fatalf("expected cancel to delete sidecar .meta.json file")
	}
}

func TestDownloader_StallTimeoutAndAutoRangeResume(t *testing.T) {
	origStall := defaultStreamStallTimeout
	origDelays := defaultDownloadRetryDelays
	defaultStreamStallTimeout = 150 * time.Millisecond
	defaultDownloadRetryDelays = []time.Duration{25 * time.Millisecond, 25 * time.Millisecond}
	defer func() {
		defaultStreamStallTimeout = origStall
		defaultDownloadRetryDelays = origDelays
	}()

	tmpIncoming := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Storage.IncomingDir = tmpIncoming

	payload := bytes.Repeat([]byte("NETWORK-SWITCH-AUTO-RESUME-TEST!"), 6*1024) // 192 KB
	sum := sha256.Sum256(payload)
	expectedHash := hex.EncodeToString(sum[:])

	var attemptNum atomic.Int32
	var sawRangeResume atomic.Bool
	unblockStalled := make(chan struct{})
	defer close(unblockStalled)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attemptNum.Add(1)
		// Attempt 1: 模拟瞬时 503 源站抖动
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		// Attempt 2: 发送前 64 KB 后静默黑洞挂起，模拟下载途中切换网络
		if n == 2 {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload[:64*1024])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-r.Context().Done():
			case <-unblockStalled:
			}
			return
		}
		// Attempt 3: 收到自动 Range 续传请求，补齐剩余 128 KB
		rangeHdr := r.Header.Get("Range")
		if !strings.HasPrefix(rangeHdr, "bytes=") {
			t.Errorf("attempt 3 expected Range header, got %q", rangeHdr)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		sawRangeResume.Store(true)
		startStr := strings.TrimSuffix(strings.TrimPrefix(rangeHdr, "bytes="), "-")
		start, _ := strconv.Atoi(startStr)
		rem := payload[start:]
		w.Header().Set("Content-Length", strconv.Itoa(len(rem)))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(rem)
	}))
	defer srv.Close()

	eb := bus.NewEventBus(4)
	defer eb.Close()

	succeedCh := make(chan *bus.DownloadSuccessPayload, 1)
	failCh := make(chan *bus.DownloadFailedPayload, 1)
	eb.Subscribe(bus.EventDownloadSucceed, func(ctx context.Context, ev bus.Event) error {
		if p, ok := ev.Payload.(*bus.DownloadSuccessPayload); ok {
			succeedCh <- p
		}
		return nil
	})
	eb.Subscribe(bus.EventDownloadFailed, func(ctx context.Context, ev bus.Event) error {
		if p, ok := ev.Payload.(*bus.DownloadFailedPayload); ok {
			failCh <- p
		}
		return nil
	})

	d := NewDownloader(eb, cfg)
	d.client = srv.Client()

	softID := "SweetScape.010Editor"
	defer GlobalProgress.Clear(softID)

	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadTaskReady, &bus.DownloadTaskPayload{
		BatchID:      "batch-stall",
		TaskID:       "task-stall",
		SoftwareID:   softID,
		SoftwareName: "010 Editor",
		Version:      "17.0.3",
		OS:           "Windows",
		Arch:         "x64",
		Source:       "winget",
		DownloadURL:  srv.URL + "/010EditorWin64Installer17.0.3.exe",
		SHA256:       expectedHash,
	}))

	select {
	case succ := <-succeedCh:
		if succ.SHA256 != expectedHash || succ.SizeBytes != int64(len(payload)) {
			t.Fatalf("unexpected auto-resumed download result: size=%d hash=%s", succ.SizeBytes, succ.SHA256)
		}
		if !sawRangeResume.Load() {
			t.Fatalf("expected auto-retry after stall to issue HTTP Range resume")
		}
		if attemptNum.Load() != 3 {
			t.Fatalf("expected exactly 3 attempts (503 -> stall -> range resume), got %d", attemptNum.Load())
		}
	case fail := <-failCh:
		t.Fatalf("expected stall + 503 to auto-recover, got failed: %+v", fail)
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for stall auto-resume download to complete")
	}
}

