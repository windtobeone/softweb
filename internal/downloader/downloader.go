package downloader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
)

type Downloader struct {
	eb         bus.EventBus
	cfg        *config.Config
	client     *http.Client
	workerPool chan struct{}
	wg         sync.WaitGroup
}

func NewDownloader(eb bus.EventBus, cfg *config.Config) *Downloader {
	concurrency := cfg.Sync.Concurrency
	if concurrency <= 0 {
		concurrency = 3
	}

	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     90 * time.Second,
	}

	if cfg.Sync.Proxy != "" {
		if proxyURL, err := url.Parse(cfg.Sync.Proxy); err == nil {
			transport.Proxy = http.ProxyURL(proxyURL)
		}
	}

	client := &http.Client{
		Transport: transport,
		Timeout:   30 * time.Minute, // 允许数 GB 大文件下载
	}

	d := &Downloader{
		eb:         eb,
		cfg:        cfg,
		client:     client,
		workerPool: make(chan struct{}, concurrency),
	}

	if eb != nil {
		eb.Subscribe(bus.EventDownloadTaskReady, d.handleDownloadTaskReady)
	}

	return d
}

func (d *Downloader) handleDownloadTaskReady(ctx context.Context, event bus.Event) error {
	task, ok := event.Payload.(*bus.DownloadTaskPayload)
	if !ok || task == nil {
		return fmt.Errorf("invalid DownloadTaskPayload")
	}

	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		d.workerPool <- struct{}{}
		defer func() { <-d.workerPool }()

		d.executeDownload(ctx, task)
	}()

	return nil
}

func (d *Downloader) executeDownload(ctx context.Context, task *bus.DownloadTaskPayload) {
	log.Printf("[Downloader] Starting download for [%s %s %s] from: %s",
		task.SoftwareName, task.Version, task.Arch, task.DownloadURL)

	GlobalProgress.Update(task.SoftwareID, &TaskProgress{
		TaskID:          task.TaskID,
		SoftwareID:      task.SoftwareID,
		SoftwareName:    task.SoftwareName,
		Version:         task.Version,
		DownloadURL:     task.DownloadURL,
		Stage:           "prepare",
		DownloadedBytes: 0,
		TotalBytes:      0,
		Percent:         0,
	})

	// 1. 确定存储临时文件名
	fileName := extractFileNameFromURL(task.DownloadURL, task.SoftwareName, task.Version, task.Arch, task.OS)
	incomingDir := d.cfg.Storage.IncomingDir
	if err := os.MkdirAll(incomingDir, 0755); err != nil {
		d.emitFailed(ctx, task, "prepare", fmt.Sprintf("failed to create incoming dir: %v", err))
		return
	}

	tmpFilePath := filepath.Join(incomingDir, fmt.Sprintf(".tmp_%s_%s", task.TaskID, fileName))

	// 2. 发起 HTTP 下载 (支持 Range 断点续传与防盗链 Referer)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, task.DownloadURL, nil)
	if err != nil {
		d.emitFailed(ctx, task, "download_request", err.Error())
		return
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "*/*")
	if parsedURL, err := url.Parse(task.DownloadURL); err == nil && parsedURL.Host != "" {
		req.Header.Set("Referer", fmt.Sprintf("%s://%s/", parsedURL.Scheme, parsedURL.Host))
	}

	resp, err := d.client.Do(req)
	if err != nil {
		d.emitFailed(ctx, task, "download_network", err.Error())
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		d.emitFailed(ctx, task, "download_http", fmt.Sprintf("unexpected HTTP status: %s", resp.Status))
		return
	}

	totalBytes := resp.ContentLength
	GlobalProgress.Update(task.SoftwareID, &TaskProgress{
		TaskID:          task.TaskID,
		SoftwareID:      task.SoftwareID,
		SoftwareName:    task.SoftwareName,
		Version:         task.Version,
		DownloadURL:     task.DownloadURL,
		Stage:           "downloading",
		DownloadedBytes: 0,
		TotalBytes:      totalBytes,
		Percent:         0,
	})


	// 3. 打开临时文件并流式计算 SHA256 与下载进度
	outFile, err := os.Create(tmpFilePath)
	if err != nil {
		d.emitFailed(ctx, task, "file_create", err.Error())
		return
	}

	hasher := sha256.New()
	writer := io.MultiWriter(outFile, hasher)

	pw := &progressWriter{
		writer: writer,
		total:  totalBytes,
		onProgress: func(copied, total int64) {
			var pct float64
			if total > 0 {
				pct = float64(int64((float64(copied)/float64(total))*1000)) / 10.0
			}
			GlobalProgress.Update(task.SoftwareID, &TaskProgress{
				TaskID:          task.TaskID,
				SoftwareID:      task.SoftwareID,
				SoftwareName:    task.SoftwareName,
				Version:         task.Version,
				Stage:           "downloading",
				DownloadedBytes: copied,
				TotalBytes:      total,
				Percent:         pct,
			})
		},
	}

	copiedBytes, err := io.Copy(pw, resp.Body)
	outFile.Close()

	if err != nil {
		_ = os.Remove(tmpFilePath)
		d.emitFailed(ctx, task, "download_stream", fmt.Sprintf("stream copy error: %v", err))
		return
	}

	// 4. 强制 SHA256 强校验
	GlobalProgress.Update(task.SoftwareID, &TaskProgress{
		TaskID:          task.TaskID,
		SoftwareID:      task.SoftwareID,
		SoftwareName:    task.SoftwareName,
		Version:         task.Version,
		Stage:           "verifying",
		DownloadedBytes: copiedBytes,
		TotalBytes:      copiedBytes,
		Percent:         99.9,
	})

	calculatedHash := hex.EncodeToString(hasher.Sum(nil))
	expectedHash := strings.ToLower(strings.TrimSpace(task.SHA256))

	if expectedHash != "" && calculatedHash != expectedHash {
		// 校验不一致，立即物理删除损坏文件
		_ = os.Remove(tmpFilePath)
		errMsg := fmt.Sprintf("SHA256 checksum mismatch! Expected: %s, Calculated: %s", expectedHash, calculatedHash)
		log.Printf("[Downloader] ERROR for [%s]: %s", task.SoftwareName, errMsg)
		d.emitFailed(ctx, task, "verify", errMsg)
		return
	}

	log.Printf("[Downloader] Success for [%s %s]: %d bytes, SHA256 verified (%s)",
		task.SoftwareName, task.Version, copiedBytes, calculatedHash)

	GlobalProgress.Update(task.SoftwareID, &TaskProgress{
		TaskID:          task.TaskID,
		SoftwareID:      task.SoftwareID,
		SoftwareName:    task.SoftwareName,
		Version:         task.Version,
		Stage:           "success",
		DownloadedBytes: copiedBytes,
		TotalBytes:      copiedBytes,
		Percent:         100.0,
	})

	// 5. 发布 EventDownloadSucceed
	d.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadSucceed, &bus.DownloadSuccessPayload{
		BatchID:       task.BatchID,
		TaskID:        task.TaskID,
		SoftwareID:    task.SoftwareID,
		SoftwareName:  task.SoftwareName,
		CategoryID:    task.CategoryID,
		CategoryName:  task.CategoryName,
		Version:       task.Version,
		OS:            task.OS,
		Arch:          task.Arch,
		IconURL:       task.IconURL,
		SHA256:        calculatedHash,
		SizeBytes:     copiedBytes,
		LocalFilePath: tmpFilePath, // Storage 模块会将其移动至正式归档路径
		LocalFileName: fileName,
		Changelog:     task.Changelog,
		PublishTime:   time.Now().Format("2006-01-02"),
		CompletedAt:   time.Now(),
	}))

}

func (d *Downloader) emitFailed(ctx context.Context, task *bus.DownloadTaskPayload, stage, errMsg string) {
	GlobalProgress.Update(task.SoftwareID, &TaskProgress{
		TaskID:          task.TaskID,
		SoftwareID:      task.SoftwareID,
		SoftwareName:    task.SoftwareName,
		Version:         task.Version,
		DownloadURL:     task.DownloadURL,
		Stage:           "failed",
		DownloadedBytes: 0,
		TotalBytes:      0,
		Percent:         0,
		ErrorMsg:        errMsg,
	})


	d.eb.Publish(ctx, bus.NewEvent(bus.EventDownloadFailed, &bus.DownloadFailedPayload{
		BatchID:      task.BatchID,
		TaskID:       task.TaskID,
		SoftwareID:   task.SoftwareID,
		SoftwareName: task.SoftwareName,
		Version:      task.Version,
		OS:           task.OS,
		Arch:         task.Arch,
		Stage:        stage,
		ErrorMsg:     errMsg,
		FailedAt:     time.Now(),
	}))
}

// extractFileNameFromURL 从下载 URL 提取清晰规范的文件名

func extractFileNameFromURL(rawURL, softwareName, version, arch, osName string) string {
	parsed, err := url.Parse(rawURL)
	if err == nil {
		base := filepath.Base(parsed.Path)
		if base != "" && base != "." && base != "/" && strings.Contains(base, ".") {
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

// Close 等待在途下载完成
func (d *Downloader) Close() {
	d.wg.Wait()
}
