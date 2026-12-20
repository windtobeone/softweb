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
	"softweb/internal/netutil"
)

func TestNotifier_BroadcastOnFailure(t *testing.T) {
	netutil.SetAllowPrivateForTest(t, true)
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

func TestNotifier_SendTestValidationAndErrorChecking(t *testing.T) {
	netutil.SetAllowPrivateForTest(t, true)
	cfg := config.DefaultConfig()
	n := NewNotifier(nil, cfg)

	// 1. 未配置任何通道时不得返回“假成功”
	if _, err := n.SendTest("全部已启用通道", "test", "body"); err == nil {
		t.Fatalf("expected error when no notify channels configured")
	}

	// 2. 飞书未支持时应返回明确错误
	if _, err := n.SendTest("飞书群机器人 (FeiShu)", "test", "body"); err == nil {
		t.Fatalf("expected error for unsupported feishu channel")
	}

	// 3. 远端网关返回非 0 errcode 时应报错
	errServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":93000,"errmsg":"invalid webhook"}`))
	}))
	defer errServer.Close()

	cfg.Notify.WeComWebhook = errServer.URL
	if _, err := n.SendTest("企业微信机器人 (WeCom)", "test", "body"); err == nil {
		t.Fatalf("expected error when webhook returns errcode != 0")
	}

	// 4. 指定通道仅发往对应通道且校验真实成功
	var wecomHits, dingHits int32
	okWeCom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&wecomHits, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer okWeCom.Close()
	okDing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&dingHits, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer okDing.Close()

	cfg.Notify.WeComWebhook = okWeCom.URL
	cfg.Notify.DingTalkWebhook = okDing.URL
	msg, err := n.SendTest("钉钉群机器人 (DingTalk)", "test", "body")
	if err != nil {
		t.Fatalf("expected dingtalk test success, got err: %v", err)
	}
	if msg == "" || atomic.LoadInt32(&dingHits) != 1 || atomic.LoadInt32(&wecomHits) != 0 {
		t.Fatalf("expected only dingtalk hit=1 wecom=0, got ding=%d wecom=%d msg=%q", dingHits, wecomHits, msg)
	}
}
