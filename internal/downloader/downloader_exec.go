package downloader

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/netutil"
)
func (d *Downloader) handleDownloadTaskReady(ctx context.Context, event bus.Event) error {
	task, ok := event.Payload.(*bus.DownloadTaskPayload)
	if !ok || task == nil {
		return fmt.Errorf("invalid DownloadTaskPayload")
	}

	// 🛑 核心修复：如果在派发前已被用户取消，直接丢弃
	if IsTaskCanceled(task.SoftwareID) {
		log.Printf("[Downloader] 🛑 软件 [%s %s] 在派发前已被用户取消，跳过下载任务创建", task.SoftwareName, task.Version)
		GlobalProgress.Clear(task.SoftwareID)
		return nil
	}

	// 存入内存任务缓存（按 softwareID + arch 隔离，支持双架构并发），供后续毫秒级断点直连使用
	archKey := taskArchKey(task)
	d.storeTaskPayload(task)

	// 🚀 立即更新直链并推进为 downloading 准备态（若此前处于续传/准备态则保留已下载进度避免进度条闪回 0%）
	var prevDL, prevTot int64
	var prevPct float64
	if oldP, ok := GlobalProgress.Get(task.SoftwareID); ok && oldP != nil &&
		(oldP.Stage == "prepare" || oldP.Stage == "paused" || oldP.Stage == "connecting") {
		prevDL = oldP.DownloadedBytes
		prevTot = oldP.TotalBytes
		prevPct = oldP.Percent
	}
	GlobalProgress.Update(task.SoftwareID, &TaskProgress{
		TaskID:          task.TaskID,
		SoftwareID:      task.SoftwareID,
		SoftwareName:    task.SoftwareName,
		Version:         task.Version,
		OS:              task.OS,
		Arch:            task.Arch,
		Source:          task.Source,
		DownloadURL:     task.DownloadURL,
		Stage:           "downloading",
		DownloadedBytes: prevDL,
		TotalBytes:      prevTot,
		Percent:         prevPct,
	})

	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		d.sem.Acquire()
		defer d.sem.Release()

		// 🛡️ 队列唤醒熔断校验：检查在等待并发槽位期间是否已被用户取消或暂停
		if !d.hasTaskPayload(task.SoftwareID, archKey) {
			log.Printf("[Downloader] 🛑 软件 [%s %s %s] 在排队等待并发槽位期间已被用户取消，放弃启动下载", task.SoftwareName, task.Version, task.Arch)
			if !d.hasRemainingTasks(task.SoftwareID) {
				GlobalProgress.Clear(task.SoftwareID)
			}
			return
		}
		if p, ok := GlobalProgress.Get(task.SoftwareID); ok && p != nil && p.Stage == "paused" {
			log.Printf("[Downloader] ⏸️ 软件 [%s %s %s] 在排队等待期间已置为暂停，放弃启动下载", task.SoftwareName, task.Version, task.Arch)
			return
		}

		d.executeDownload(ctx, task)
	}()

	return nil
}

func (d *Downloader) handleDownloadSucceedEvent(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.DownloadSuccessPayload)
	if !ok || payload == nil || payload.SoftwareID == "" {
		return nil
	}

	log.Printf("[Downloader] ✅ 收到成功事件: 软件 [%s (%s) %s %s] 已成功上架",
		payload.SoftwareName, payload.SoftwareID, payload.Version, payload.Arch)

	// 若同一软件仍有另一架构（如 macOS arm64 + x64）正在下载，不提前标记整体完成或清屏
	if d.hasRemainingTasks(payload.SoftwareID) {
		return nil
	}

	GlobalProgress.Update(payload.SoftwareID, &TaskProgress{
		TaskID:          payload.TaskID,
		SoftwareID:      payload.SoftwareID,
		SoftwareName:    payload.SoftwareName,
		Version:         payload.Version,
		OS:              payload.OS,
		Arch:            payload.Arch,
		Stage:           "success",
		DownloadedBytes: payload.SizeBytes,
		TotalBytes:      payload.SizeBytes,
		Percent:         100.0,
	})

	// 3 秒后从全局活跃任务中自动退出（二次校验确保无新任务/未完成架构）
	swID := payload.SoftwareID
	time.AfterFunc(3*time.Second, func() {
		if d.hasRemainingTasks(swID) {
			return
		}
		if cur, ok := GlobalProgress.Get(swID); ok && cur != nil && cur.Stage == "success" {
			GlobalProgress.Clear(swID)
		}
	})
	return nil
}

func (d *Downloader) handleDownloadFailedEvent(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.DownloadFailedPayload)
	if !ok || payload == nil || payload.SoftwareID == "" {
		return nil
	}

	errMsg := payload.ErrorMsg
	if errMsg == "" {
		errMsg = "获取官网下载直链失败（软件可能已下架或网络不可达）"
	}

	log.Printf("[Downloader] ❌ 收到失败事件: 软件 [%s (%s)] 在 [%s] 阶段失败: %s",
		payload.SoftwareName, payload.SoftwareID, payload.Stage, errMsg)

	GlobalProgress.Update(payload.SoftwareID, &TaskProgress{
		SoftwareID:   payload.SoftwareID,
		SoftwareName: payload.SoftwareName,
		Stage:        "failed",
		ErrorMsg:     errMsg,
		Percent:      0,
	})

	return nil
}

func (d *Downloader) executeDownload(ctx context.Context, task *bus.DownloadTaskPayload) {
	archKey := taskArchKey(task)
	// 二次确认是否仍处于有效下载缓存中（防止极端竞态）
	if !d.hasTaskPayload(task.SoftwareID, archKey) {
		log.Printf("[Downloader] 🛑 软件 [%s %s %s] 下载已被取消，放弃执行", task.SoftwareName, task.Version, task.Arch)
		if !d.hasRemainingTasks(task.SoftwareID) {
			GlobalProgress.Clear(task.SoftwareID)
		}
		return
	}
	if p, ok := GlobalProgress.Get(task.SoftwareID); ok && p != nil && p.Stage == "paused" {
		log.Printf("[Downloader] ⏸️ 软件 [%s %s %s] 处于暂停状态，放弃启动下载", task.SoftwareName, task.Version, task.Arch)
		return
	}

	log.Printf("[Downloader] Starting download for [%s %s %s] from: %s",
		task.SoftwareName, task.Version, task.Arch, task.DownloadURL)

	downloadCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var connDL, connTot int64
	var connPct float64
	if oldP, ok := GlobalProgress.Get(task.SoftwareID); ok && oldP != nil &&
		(oldP.Stage == "prepare" || oldP.Stage == "paused" || oldP.Stage == "downloading") {
		connDL = oldP.DownloadedBytes
		connTot = oldP.TotalBytes
		connPct = oldP.Percent
	}
	GlobalProgress.Update(task.SoftwareID, &TaskProgress{
		TaskID:          task.TaskID,
		SoftwareID:      task.SoftwareID,
		SoftwareName:    task.SoftwareName,
		Version:         task.Version,
		OS:              task.OS,
		Arch:            task.Arch,
		Source:          task.Source,
		DownloadURL:     task.DownloadURL,
		Stage:           "connecting",
		DownloadedBytes: connDL,
		TotalBytes:      connTot,
		Percent:         connPct,
	})

	// 1. 确定存储临时文件名 (基于软件ID+版本+架构+文件名，支持多架构并发与跨轮次断点续传)
	fileName := extractFileNameFromURL(task.DownloadURL, task.SoftwareName, task.Version, task.Arch, task.OS)
	incomingDir := d.cfg.Storage.IncomingDir
	if err := os.MkdirAll(incomingDir, 0755); err != nil {
		d.emitFailed(ctx, task, "prepare", fmt.Sprintf("failed to create incoming dir: %v", err))
		return
	}

	cleanSoftID := config.SanitizePathSegment(task.SoftwareID, "unknown")
	safeVer := config.SanitizePathSegment(task.Version, "latest")
	safeArch := config.SanitizePathSegment(archKey, "default")
	safeFileName := config.SanitizePathSegment(filepath.Base(strings.ReplaceAll(fileName, "\\", "/")), "installer.bin")
	tmpFilePath := filepath.Join(incomingDir, fmt.Sprintf(".tmp_%s_%s_%s_%s", cleanSoftID, safeVer, safeArch, safeFileName))
	if !config.IsPathWithinBase(tmpFilePath, incomingDir) {
		d.emitFailed(ctx, task, "prepare", "安全限制：临时下载文件路径越出允许目录边界")
		return
	}

	act := &activeDownload{
		cancel:      cancel,
		task:        task,
		tmpFilePath: tmpFilePath,
	}
	d.registerActive(task.SoftwareID, archKey, act)
	unregistered := false
	cleanupActive := func() {
		if !unregistered {
			unregistered = true
			d.unregisterActive(task.SoftwareID, archKey, act)
		}
	}
	defer cleanupActive()

	var existingBytes int64 = 0
	if fi, err := os.Stat(tmpFilePath); err == nil && fi.Size() > 0 {
		existingBytes = fi.Size()
	}

	// 2. 发起 HTTP 下载 (支持 Range 断点续传与防盗链 Referer)
	req, err := http.NewRequestWithContext(downloadCtx, http.MethodGet, task.DownloadURL, nil)
	if err != nil {
		if paused, canceled := act.flags(); paused || canceled {
			return
		}
		d.emitFailed(ctx, task, "download_request", err.Error())
		return
	}

	d.setDownloadHeaders(req, task.DownloadURL, task.SoftwareID)

	if existingBytes > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existingBytes))
		log.Printf("[Downloader] Resuming download for [%s %s] from byte %d (HTTP Range)", task.SoftwareName, task.Version, existingBytes)
	}

	resp, err := d.client.Do(req)
	if err != nil {
		paused, canceled := act.flags()
		if paused {
			log.Printf("[Downloader] ⏸️ 任务已手动暂停: [%s %s]", task.SoftwareName, task.Version)
			var currentPct float64 = 0
			var totBytes int64 = existingBytes
			if oldP, ok := GlobalProgress.Get(task.SoftwareID); ok && oldP != nil {
				currentPct = oldP.Percent
				if oldP.TotalBytes > 0 {
					totBytes = oldP.TotalBytes
				}
			}
			GlobalProgress.Update(task.SoftwareID, &TaskProgress{
				TaskID:          task.TaskID,
				SoftwareID:      task.SoftwareID,
				SoftwareName:    task.SoftwareName,
				Version:         task.Version,
				DownloadURL:     task.DownloadURL,
				Stage:           "paused",
				DownloadedBytes: existingBytes,
				TotalBytes:      totBytes,
				Percent:         currentPct,
			})
			return
		}
		if canceled {
			log.Printf("[Downloader] ⏹️ 任务已手动取消并彻底清理临时分片: [%s %s]", task.SoftwareName, task.Version)
			_ = os.Remove(tmpFilePath)
			removeDownloadCheckpoint(tmpFilePath)
			GlobalProgress.Clear(task.SoftwareID)
			return
		}
		errMsg := fmt.Sprintf("连接官网下载直链失败: %s", netutil.SanitizeError(err))
		log.Printf("[Downloader] ❌ 下载请求失败 [%s %s]: %s", task.SoftwareName, task.Version, netutil.SanitizeError(err))
		d.emitFailed(ctx, task, "download_network", errMsg)
		return
	}
	defer resp.Body.Close()

	var outFile *os.File
	var totalBytes int64

	if resp.StatusCode == http.StatusPartialContent {
		// 上游支持断点续传 (HTTP 206)
		if resp.ContentLength > 0 {
			totalBytes = existingBytes + resp.ContentLength
		} else {
			totalBytes = -1
		}
		outFile, err = os.OpenFile(tmpFilePath, os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			d.emitFailed(ctx, task, "file_open_append", err.Error())
			return
		}
	} else if resp.StatusCode == http.StatusOK {
		// 上游返回全量包 (HTTP 200)
		existingBytes = 0
		totalBytes = resp.ContentLength
		outFile, err = os.Create(tmpFilePath)
		if err != nil {
			d.emitFailed(ctx, task, "file_create", err.Error())
			return
		}
	} else if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		// 416 Range 不满足，重置临时文件并重新全量拉取
		_ = os.Remove(tmpFilePath)
		removeDownloadCheckpoint(tmpFilePath)
		existingBytes = 0
		req2, _ := http.NewRequestWithContext(downloadCtx, http.MethodGet, task.DownloadURL, nil)
		d.setDownloadHeaders(req2, task.DownloadURL, task.SoftwareID)
		resp2, err2 := d.client.Do(req2)
		if err2 != nil || resp2.StatusCode < 200 || resp2.StatusCode >= 300 {
			if resp2 != nil {
				resp2.Body.Close()
			}
			if paused, canceled := act.flags(); paused || canceled {
				return
			}
			d.emitFailed(ctx, task, "download_http", fmt.Sprintf("status: %s after 416 retry", resp.Status))
			return
		}
		defer resp2.Body.Close()
		resp = resp2
		totalBytes = resp.ContentLength
		outFile, err = os.Create(tmpFilePath)
		if err != nil {
			d.emitFailed(ctx, task, "file_create", err.Error())
			return
		}
	} else if (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound) && existingBytes > 0 {
		// 签名 URL/Token 过期，自动向事件总线重新派发刷新直链请求 (优雅降级自愈)
		log.Printf("[Downloader] 🔄 Live URL token expired (%s) for [%s %s], auto refreshing fresh JIT download URL...", resp.Status, task.SoftwareName, task.Version)
		go func() {
			bgCtx := context.Background()
			d.eb.Publish(bgCtx, bus.NewEvent(bus.EventSyncStart, &bus.SyncStartPayload{
				BatchID:           fmt.Sprintf("batch-token-refresh-%d", time.Now().UnixMilli()),
				TriggerType:       "auto_token_refresh",
				StartTime:         time.Now(),
				TargetSoftwareIDs: []string{task.SoftwareID},
			}))
		}()
		return
	} else {
		d.emitFailed(ctx, task, "download_http", fmt.Sprintf("下载源站响应异常: HTTP %s", resp.Status))
		return
	}

	// 轻量落盘 1 次伴随元数据 (.meta.json)，支持重启/断电后精确恢复暂停态与真实进度（流拷贝期 0 额外写盘）
	saveDownloadCheckpoint(tmpFilePath, &downloadCheckpoint{
		TaskID:       task.TaskID,
		SoftwareID:   task.SoftwareID,
		SoftwareName: task.SoftwareName,
		Version:      task.Version,
		OS:           task.OS,
		Arch:         task.Arch,
		Source:       task.Source,
		DownloadURL:  task.DownloadURL,
		TotalBytes:   totalBytes,
	})

	initialPct := float64(0)
	if totalBytes > 0 {
		initialPct = float64(int64((float64(existingBytes)/float64(totalBytes))*1000)) / 10.0
	}

	GlobalProgress.Update(task.SoftwareID, &TaskProgress{
		TaskID:          task.TaskID,
		SoftwareID:      task.SoftwareID,
		SoftwareName:    task.SoftwareName,
		Version:         task.Version,
		DownloadURL:     task.DownloadURL,
		Stage:           "downloading",
		DownloadedBytes: existingBytes,
		TotalBytes:      totalBytes,
		Percent:         initialPct,
	})

	pw := &progressWriter{
		writer: outFile,
		total:  totalBytes,
		onProgress: func(copied, total int64) {
			currentTotalDownloaded := existingBytes + copied
			var pct float64
			if total > 0 {
				pct = float64(int64((float64(currentTotalDownloaded)/float64(total))*1000)) / 10.0
			}
			GlobalProgress.Update(task.SoftwareID, &TaskProgress{
				TaskID:          task.TaskID,
				SoftwareID:      task.SoftwareID,
				SoftwareName:    task.SoftwareName,
				Version:         task.Version,
				Stage:           "downloading",
				DownloadedBytes: currentTotalDownloaded,
				TotalBytes:      total,
				Percent:         pct,
			})
		},
	}

	copiedStreamBytes, err := io.Copy(pw, resp.Body)
	outFile.Close()

	if err != nil {
		paused, canceled := act.flags()
		if paused {
			currentSaved := existingBytes + copiedStreamBytes
			var pct float64
			if totalBytes > 0 {
				pct = float64(int64((float64(currentSaved)/float64(totalBytes))*1000)) / 10.0
			}
			log.Printf("[Downloader] ⏸️ 任务已手动暂停: [%s %s], 已安全保留分片 %d 字节 (进度: %.1f%%)", task.SoftwareName, task.Version, currentSaved, pct)
			GlobalProgress.Update(task.SoftwareID, &TaskProgress{
				TaskID:          task.TaskID,
				SoftwareID:      task.SoftwareID,
				SoftwareName:    task.SoftwareName,
				Version:         task.Version,
				Stage:           "paused",
				DownloadedBytes: currentSaved,
				TotalBytes:      totalBytes,
				Percent:         pct,
			})
			return
		}
		if canceled {
			log.Printf("[Downloader] ⏹️ 任务已手动取消并彻底清理临时分片: [%s %s]", task.SoftwareName, task.Version)
			_ = os.Remove(tmpFilePath)
			removeDownloadCheckpoint(tmpFilePath)
			GlobalProgress.Clear(task.SoftwareID)
			return
		}

		// 遭遇网络波动中断时，保留已下载部分 tmpFilePath，下一次无缝断点续传！
		d.emitFailed(ctx, task, "download_stream", fmt.Sprintf("stream copy interrupted (saved %d bytes for resume): %v", existingBytes+copiedStreamBytes, err))
		return
	}

	// 4. 校验预期长度与 SHA256 强校验
	finalFileBytes := existingBytes + copiedStreamBytes
	if totalBytes > 0 && finalFileBytes != totalBytes {
		if finalFileBytes > totalBytes {
			_ = os.Remove(tmpFilePath)
			removeDownloadCheckpoint(tmpFilePath)
		}
		d.emitFailed(ctx, task, "download_truncated", fmt.Sprintf("downloaded size mismatch (got %d bytes, expected %d bytes)", finalFileBytes, totalBytes))
		return
	}
	GlobalProgress.Update(task.SoftwareID, &TaskProgress{
		TaskID:          task.TaskID,
		SoftwareID:      task.SoftwareID,
		SoftwareName:    task.SoftwareName,
		Version:         task.Version,
		Stage:           "verifying",
		DownloadedBytes: finalFileBytes,
		TotalBytes:      finalFileBytes,
		Percent:         99.9,
	})

	calculatedHash, verifiedSize, err := calculateFileSHA256(tmpFilePath)
	if err != nil {
		d.emitFailed(ctx, task, "verify", fmt.Sprintf("failed to hash downloaded file: %v", err))
		return
	}

	expectedHash := strings.ToLower(strings.TrimSpace(task.SHA256))

	if expectedHash != "" && calculatedHash != expectedHash {
		// 校验不一致，立即物理删除损坏文件
		_ = os.Remove(tmpFilePath)
		removeDownloadCheckpoint(tmpFilePath)
		errMsg := fmt.Sprintf("SHA256 checksum mismatch! Expected: %s, Calculated: %s", expectedHash, calculatedHash)
		log.Printf("[Downloader] ERROR for [%s]: %s", task.SoftwareName, errMsg)
		d.emitFailed(ctx, task, "verify", errMsg)
		return
	}

	log.Printf("[Downloader] Success for [%s %s %s]: %d bytes, SHA256 verified (%s)",
		task.SoftwareName, task.Version, task.Arch, verifiedSize, calculatedHash)

	// 先清理伴随断点元数据并释放当前架构的活跃与缓存记录，确保 handleDownloadSucceedEvent 能准确判断是否还有其他架构在途
	removeDownloadCheckpoint(tmpFilePath)
	cleanupActive()
	d.removeTaskPayload(task.SoftwareID, archKey)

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
		Source:        task.Source,
		IconURL:       task.IconURL,
		SHA256:        calculatedHash,
		SizeBytes:     verifiedSize,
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

