package downloader

import "testing"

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

