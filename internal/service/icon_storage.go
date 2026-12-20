package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"softweb/internal/config"
	"softweb/internal/netutil"
)

// DetectValidImageExt 校验二进制内容是否为受支持的真实图片，并返回规范扩展名。
func DetectValidImageExt(data []byte, origExt string) (string, bool) {
	if len(data) == 0 || len(data) > MaxIconSizeBytes {
		return "", false
	}

	// PNG: 89 50 4E 47 0D 0A 1A 0A
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}) {
		return ".png", true
	}
	// JPEG: FF D8 FF
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return ".jpg", true
	}
	// GIF
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return ".gif", true
	}
	// WebP: RIFF....WEBP
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return ".webp", true
	}
	// ICO: 00 00 01 00 (or CUR 00 00 02 00)
	if len(data) >= 4 && data[0] == 0x00 && data[1] == 0x00 && (data[2] == 0x01 || data[2] == 0x02) && data[3] == 0x00 {
		return ".ico", true
	}

	// Reject SVG outright to eliminate XML/XXE/foreignObject/event-handler XSS attack surface.
	contentType := strings.ToLower(http.DetectContentType(data))
	switch {
	case strings.HasPrefix(contentType, "image/png"):
		return ".png", true
	case strings.HasPrefix(contentType, "image/jpeg"):
		return ".jpg", true
	case strings.HasPrefix(contentType, "image/webp"):
		return ".webp", true
	case strings.HasPrefix(contentType, "image/gif"):
		return ".gif", true
	case strings.HasPrefix(contentType, "image/x-icon"), strings.HasPrefix(contentType, "image/vnd.microsoft.icon"):
		return ".ico", true
	}
	_ = origExt
	return "", false
}

func newDynamicIconHTTPClient(cfg *config.Config, timeout time.Duration) *http.Client {
	return netutil.NewSafeHTTPClient(timeout, config.DynamicProxyFunc(cfg))
}

func (s *StorageService) IconsDirPath() string {
	if s != nil && s.cfg != nil && strings.TrimSpace(s.cfg.Storage.IconsDir) != "" {
		return strings.TrimSpace(s.cfg.Storage.IconsDir)
	}
	return "./storage/icons"
}

func writeIconBytesAtomically(iconsDir, targetName string, data []byte) error {
	if err := os.MkdirAll(iconsDir, 0755); err != nil {
		return fmt.Errorf("failed to create icons directory: %w", err)
	}
	targetPath := filepath.Join(iconsDir, targetName)
	tmpFile, err := os.CreateTemp(iconsDir, ".tmp_icon_*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		_ = tmpFile.Close()
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(data); err != nil {
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

// CacheRemoteIcon 下载外网软件图标到本地 IconsDir 并返回本地路由 `/api/v1/icons/...`；
// 失败或非真实图片返回空字符串，不影响主入库流程。
func (s *StorageService) CacheRemoteIcon(ctx context.Context, rawURL string) string {
	return s.cacheRemoteIconWithClient(ctx, rawURL, nil)
}

func (s *StorageService) cacheRemoteIconWithClient(ctx context.Context, rawURL string, client *http.Client) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, IconRoutePrefix) {
		return trimmed
	}

	if ctx == nil {
		ctx = context.Background()
	}

	parsed, err := netutil.ValidateTargetURL(ctx, trimmed)
	if err != nil {
		log.Printf("[IconCache] Blocked icon URL %s: %v", netutil.SanitizeURLForLog(trimmed), err)
		return ""
	}

	iconsDir := s.IconsDirPath()
	sum := sha256.Sum256([]byte(trimmed))
	hashPrefix := hex.EncodeToString(sum[:])[:20]
	basePrefix := "remote_" + hashPrefix

	// 命中本地已有缓存时直接 0ms 复用
	if matches, err := filepath.Glob(filepath.Join(iconsDir, basePrefix+".*")); err == nil {
		for _, m := range matches {
			if strings.HasSuffix(m, ".tmp") {
				continue
			}
			if info, statErr := os.Stat(m); statErr == nil && !info.IsDir() && info.Size() > 0 {
				return IconRoutePrefix + filepath.Base(m)
			}
		}
	}

	if client == nil {
		var cfg *config.Config
		if s != nil {
			cfg = s.cfg
		}
		client = newDynamicIconHTTPClient(cfg, 10*time.Second)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, trimmed, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "image/webp,image/png,image/jpeg,image/*,*/*;q=0.8")
	hostLower := strings.ToLower(parsed.Host)
	switch {
	case strings.Contains(hostLower, "qq.com") || strings.Contains(hostLower, "gtimg.com"):
		req.Header.Set("Referer", "https://pc.qq.com/")
	case strings.Contains(hostLower, "360.cn") || strings.Contains(hostLower, "qhimg.com") || strings.Contains(hostLower, "360tpcdn.com"):
		req.Header.Set("Referer", "https://baoku.360.cn/")
	}

	resp, err := client.Do(req)
	if err != nil {
		log.Printf("[IconCache] Failed to fetch icon %s: %s", netutil.SanitizeURLForLog(trimmed), netutil.SanitizeError(err))
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("[IconCache] Icon endpoint returned HTTP %d for %s", resp.StatusCode, netutil.SanitizeURLForLog(trimmed))
		return ""
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxIconSizeBytes+1))
	if err != nil || len(data) == 0 || len(data) > MaxIconSizeBytes {
		return ""
	}

	ext, ok := DetectValidImageExt(data, filepath.Ext(parsed.Path))
	if !ok {
		log.Printf("[IconCache] Rejected non-image icon response from %s", trimmed)
		return ""
	}

	targetName := basePrefix + ext
	if err := writeIconBytesAtomically(iconsDir, targetName, data); err != nil {
		log.Printf("[IconCache] Failed to save cached icon %s: %v", targetName, err)
		return ""
	}
	return IconRoutePrefix + targetName
}

// IconLookupInput 描述多级自动补图流水线的输入线索。
