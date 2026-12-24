package downloader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

var (
	defaultStreamStallTimeout  = 45 * time.Second
	defaultDownloadRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second}
)

type activityWriter struct {
	dst          io.Writer
	lastActivity *atomic.Int64
}

func (w *activityWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	if n > 0 {
		w.lastActivity.Store(time.Now().UnixNano())
	}
	return n, err
}

// copyWithStallTimeout copies src to dst and aborts the transfer if no bytes arrive for stallTimeout,
// preventing silent TCP blackholes (e.g. during network or proxy switching) from hanging for 30 minutes.
func copyWithStallTimeout(ctx context.Context, dst io.Writer, src io.ReadCloser, stallTimeout time.Duration, cancelReq context.CancelFunc) (int64, bool, error) {
	if stallTimeout <= 0 {
		n, err := io.Copy(dst, src)
		return n, false, err
	}

	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())
	var stalled atomic.Bool

	checkInterval := stallTimeout / 3
	if checkInterval > 5*time.Second {
		checkInterval = 5 * time.Second
	}
	if checkInterval < 20*time.Millisecond {
		checkInterval = 20 * time.Millisecond
	}

	done := make(chan struct{})
	watchdogDone := make(chan struct{})
	go func() {
		defer close(watchdogDone)
		ticker := time.NewTicker(checkInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				last := time.Unix(0, lastActivity.Load())
				if now.Sub(last) >= stallTimeout {
					stalled.Store(true)
					if cancelReq != nil {
						cancelReq()
					}
					_ = src.Close()
					return
				}
			}
		}
	}()

	aw := &activityWriter{dst: dst, lastActivity: &lastActivity}
	written, err := io.Copy(aw, src)
	close(done)
	<-watchdogDone
	return written, stalled.Load(), err
}

func isRetryableNetworkError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "ssrf blocked") || strings.Contains(lower, "unsupported scheme") {
		return false
	}
	return true
}

func isRetryableHTTPStatus(statusCode int) bool {
	return statusCode == http.StatusTooManyRequests || (statusCode >= 500 && statusCode <= 599)
}
func filenameContainsArchHint(name string) bool {
	lower := strings.ToLower(name)
	hints := []string{"arm64", "aarch64", "x64", "amd64", "x86_64", "x86-64", "x86", "ia32", "i386", "i686", "intel", "apple", "universal", "win64", "win32"}
	for _, h := range hints {
		if strings.Contains(lower, h) {
			return true
		}
	}
	return false
}

func extractFileNameFromURL(rawURL, softwareName, version, arch, osName string) string {
	archClean := strings.ToLower(strings.TrimSpace(arch))
	parsed, err := url.Parse(rawURL)
	if err == nil {
		base := filepath.Base(parsed.Path)
		if base != "" && base != "." && base != "/" && strings.Contains(base, ".") {
			if archClean != "" && archClean != "all" && archClean != "neutral" && !filenameContainsArchHint(base) {
				ext := filepath.Ext(base)
				stem := strings.TrimSuffix(base, ext)
				return fmt.Sprintf("%s-%s%s", stem, archClean, ext)
			}
			return base
		}
	}

	ext := ".exe"
	if strings.ToLower(osName) == "mac" || strings.ToLower(osName) == "macos" {
		ext = ".dmg"
	}
	cleanName := strings.ReplaceAll(softwareName, " ", "_")
	return fmt.Sprintf("%s-%s-%s%s", cleanName, version, arch, ext)
}

func (d *Downloader) setDownloadHeaders(req *http.Request, downloadURL, softwareID string) {
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")

	if parsedURL, err := url.Parse(downloadURL); err == nil && parsedURL.Host != "" {
		host := strings.ToLower(parsedURL.Host)
		if strings.Contains(host, "qq.com") || strings.Contains(host, "gtimg.com") || strings.HasPrefix(softwareID, "qqsoft.") {
			req.Header.Set("Referer", "https://pc.qq.com/")
			req.Header.Set("Origin", "https://pc.qq.com")
			req.Header.Set("sec-ch-ua", `"Not=A?Brand";v="99", "Google Chrome";v="151", "Chromium";v="151"`)
			req.Header.Set("sec-ch-ua-mobile", "?0")
			req.Header.Set("sec-ch-ua-platform", `"Windows"`)
			req.Header.Set("sec-fetch-dest", "empty")
			req.Header.Set("sec-fetch-mode", "cors")
			req.Header.Set("sec-fetch-site", "same-site")
		} else if strings.Contains(host, "360tpcdn.com") || strings.Contains(host, "360.cn") || strings.HasPrefix(softwareID, "360soft.") {
			req.Header.Set("Referer", "https://baoku.360.cn/")
			req.Header.Set("Origin", "https://baoku.360.cn")
			req.Header.Set("sec-ch-ua", `"Not=A?Brand";v="99", "Google Chrome";v="151", "Chromium";v="151"`)
			req.Header.Set("sec-ch-ua-mobile", "?0")
			req.Header.Set("sec-ch-ua-platform", `"Windows"`)
			req.Header.Set("sec-fetch-dest", "empty")
			req.Header.Set("sec-fetch-mode", "cors")
			req.Header.Set("sec-fetch-site", "same-site")
		} else if strings.Contains(host, "github.com") || strings.Contains(host, "githubusercontent.com") {
			req.Header.Set("Referer", "https://github.com/")
		} else {
			req.Header.Set("Referer", fmt.Sprintf("%s://%s/", parsedURL.Scheme, parsedURL.Host))
		}
	}
}

// Close 等待在途下载完成
func (d *Downloader) Close() {
	d.wg.Wait()
}

func calculateFileSHA256(filePath string) (string, int64, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	hasher := sha256.New()
	size, err := io.Copy(hasher, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hasher.Sum(nil)), size, nil
}

