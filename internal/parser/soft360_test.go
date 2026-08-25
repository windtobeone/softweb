package parser

import (
	"encoding/json"
	"testing"
	"time"

	"softweb/internal/bus"
)

func TestSoft360Parser_ParseSoft360Meta(t *testing.T) {
	p := &Soft360Parser{}

	meta := Soft360MetaPayload{
		ID:          "360soft.2000004474",
		PureID:      "2000004474",
		Name:        "融易汇",
		Version:     "3.29",
		Platform:    "WinAll",
		DownloadURL: "https://cds-big.360tpcdn.com/auto/20230321/2000004474.exe",
		IconURL:     "https://p0.qhimg.com/logo.png",
		Desc:        "融易汇证券交易",
	}
	rawBytes, _ := json.Marshal(meta)

	rawPayload := &bus.RawMetaPayload{
		BatchID:      "batch-test-360",
		Source:       "360_soft",
		SoftwareID:   "360soft.2000004474",
		SoftwareName: "融易汇",
		RawBytes:     rawBytes,
		Format:       "json",
		MetaVersion:  "3.29",
		CreatedAt:    time.Now(),
	}

	task, err := p.ParseSoft360Meta(rawPayload)
	if err != nil {
		t.Fatalf("ParseSoft360Meta failed: %v", err)
	}

	if task.SoftwareID != "360soft.2000004474" {
		t.Errorf("SoftwareID mismatch: got %s, want 360soft.2000004474", task.SoftwareID)
	}
	if task.Version != "3.29" {
		t.Errorf("Version mismatch: got %s, want 3.29", task.Version)
	}
	if task.DownloadURL != "https://cds-big.360tpcdn.com/auto/20230321/2000004474.exe" {
		t.Errorf("DownloadURL mismatch: got %s", task.DownloadURL)
	}
}
