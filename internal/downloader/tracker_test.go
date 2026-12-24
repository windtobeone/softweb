package downloader

import (
	"strings"
	"testing"
)

func TestProgressTracker_ClearsStaleDownloadURLOnRetry(t *testing.T) {
	pt := NewProgressTracker()

	// Attempt 1 fails after obtaining a download URL
	pt.Update("wechat", &TaskProgress{
		SoftwareID:  "wechat",
		SoftwareName: "微信 Mac 版",
		Stage:       "downloading",
		DownloadURL: "https://example.com/old.dmg",
	})
	pt.Update("wechat", &TaskProgress{
		SoftwareID: "wechat",
		Stage:      "failed",
		ErrorMsg:   "network timeout",
	})

	p1, ok := pt.Get("wechat")
	if !ok || p1.DownloadURL != "https://example.com/old.dmg" {
		t.Fatalf("expected failed attempt 1 to preserve its DownloadURL, got %+v", p1)
	}

	// Attempt 2 restarts in prepare stage -> stale DownloadURL MUST be cleared
	pt.Update("wechat", &TaskProgress{
		SoftwareID: "wechat",
		Stage:      "prepare",
	})
	p2, ok := pt.Get("wechat")
	if !ok || p2.DownloadURL != "" {
		t.Fatalf("expected fresh retry prepare stage to clear stale DownloadURL, got %q", p2.DownloadURL)
	}

	// Attempt 2 fails at fetch stage (before getting any URL) -> DownloadURL stays empty
	pt.Update("wechat", &TaskProgress{
		SoftwareID: "wechat",
		Stage:      "failed",
		ErrorMsg:   "fetch error",
	})
	p3, ok := pt.Get("wechat")
	if !ok || p3.DownloadURL != "" {
		t.Fatalf("expected fetch-stage failure after retry to have empty DownloadURL, got %q", p3.DownloadURL)
	}
}

func TestProgressTracker_DualArchSubTasksIsolationAndConvergence(t *testing.T) {
	pt := NewProgressTracker()
	meta := &TaskProgress{
		SoftwareID:   "dotnet-reactor",
		SoftwareName: ".NET Reactor",
		Version:      "7.7.5.0",
		OS:           "macOS",
		Source:       "brew_cask",
	}

	// Register x64 first, then arm64 -> SubTasks must always sort M (arm64) top, Intel (x64) bottom
	pt.UpdateSubTask("dotnet-reactor", meta, SubTaskProgress{
		Arch:            "x64",
		Stage:           "downloading",
		DownloadURL:     "https://cdn.example.com/x64.zip",
		DownloadedBytes: 250,
		TotalBytes:      1000,
		Percent:         25.0,
	})
	pt.UpdateSubTask("dotnet-reactor", meta, SubTaskProgress{
		Arch:            "arm64",
		Stage:           "downloading",
		DownloadURL:     "https://cdn.example.com/arm64.zip",
		DownloadedBytes: 600,
		TotalBytes:      1000,
		Percent:         60.0,
	})

	p, ok := pt.Get("dotnet-reactor")
	if !ok || len(p.SubTasks) != 2 {
		t.Fatalf("expected 2 sub_tasks, got %+v", p)
	}
	if p.SubTasks[0].Arch != "arm64" || p.SubTasks[0].Label != "M" || p.SubTasks[1].Arch != "x64" || p.SubTasks[1].Label != "Intel" {
		t.Fatalf("unexpected sub_tasks order/labels: %+v", p.SubTasks)
	}
	if p.DownloadedBytes != 850 || p.TotalBytes != 2000 || p.Percent != 42.5 {
		t.Fatalf("expected aggregated 850/2000 (42.5%%), got %d/%d (%.1f%%)", p.DownloadedBytes, p.TotalBytes, p.Percent)
	}

	// arm64 succeeds while x64 still downloading -> parent remains downloading
	pt.UpdateSubTask("dotnet-reactor", meta, SubTaskProgress{
		Arch:            "arm64",
		Stage:           "success",
		DownloadedBytes: 1000,
		TotalBytes:      1000,
		Percent:         100.0,
	})
	pMid, _ := pt.Get("dotnet-reactor")
	if pMid.Stage != "downloading" || pMid.SubTasks[0].Stage != "success" || pMid.SubTasks[1].Stage != "downloading" {
		t.Fatalf("expected parent downloading while x64 continues, got %+v", pMid)
	}

	// x64 fails with SHA256 mismatch -> parent converges to failed with x64 URL and notes M succeeded
	pt.UpdateSubTask("dotnet-reactor", meta, SubTaskProgress{
		Arch:        "x64",
		Stage:       "failed",
		DownloadURL: "https://cdn.example.com/x64.zip",
		ErrorMsg:    "SHA256 checksum mismatch!",
	})
	pFail, _ := pt.Get("dotnet-reactor")
	if pFail.Stage != "failed" {
		t.Fatalf("expected parent stage failed, got %q", pFail.Stage)
	}
	if pFail.DownloadURL != "https://cdn.example.com/x64.zip" {
		t.Fatalf("expected failed DownloadURL to point to x64, got %q", pFail.DownloadURL)
	}
	if !strings.Contains(pFail.ErrorMsg, "[Intel]") || !strings.Contains(pFail.ErrorMsg, "M 版本已成功") {
		t.Fatalf("expected combined error message noting failed Intel and succeeded M, got %q", pFail.ErrorMsg)
	}
}

