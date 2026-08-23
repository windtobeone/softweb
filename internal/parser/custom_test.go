package parser

import (
	"encoding/json"
	"testing"
	"time"

	"softweb/internal/bus"
	"softweb/internal/model"
)

func TestCustomParser_ParseCustomMeta(t *testing.T) {
	meta := model.CustomAppMeta{

		AppID:       "custom.wechat.win",
		AppName:     "微信 (Windows版)",
		Publisher:   "Tencent",
		Version:     "3.9.12",
		OS:          "Windows",
		Arch:        "x64",
		DownloadURL: "https://dldir1.qq.com/weixin/Windows/WeChatSetup.exe",
		SHA256:      "",
		Homepage:    "https://weixin.qq.com",
		Description: "微信 PC 客户端官方安装包",
	}

	data, _ := json.Marshal(meta)
	raw := &bus.RawMetaPayload{
		BatchID:      "batch-cust-1",
		Source:       "custom",
		SoftwareID:   meta.AppID,
		SoftwareName: meta.AppName,
		RawBytes:     data,
		Format:       "json",
		MetaVersion:  meta.Version,
		CreatedAt:    time.Now(),
	}

	p := NewCustomParser(nil, nil)
	task, err := p.ParseCustomMeta(raw)
	if err != nil {
		t.Fatalf("failed to parse custom meta: %v", err)
	}

	if task.SoftwareID != "custom.wechat.win" {
		t.Errorf("expected software id custom.wechat.win, got %s", task.SoftwareID)
	}
	if task.DownloadURL != "https://dldir1.qq.com/weixin/Windows/WeChatSetup.exe" {
		t.Errorf("unexpected download url: %s", task.DownloadURL)
	}
}
