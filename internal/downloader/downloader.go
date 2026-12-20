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
	"softweb/internal/netutil"
)

var (
	DefaultDownloader *Downloader
)

type activeDownload struct {
	mu          sync.Mutex
	cancel      context.CancelFunc
	task        *bus.DownloadTaskPayload
	tmpFilePath string
	isPaused    bool
	isCanceled  bool
}

func (a *activeDownload) flags() (paused, canceled bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.isPaused, a.isCanceled
}

type dynamicSemaphore struct {
	mu      sync.Mutex
	cond    *sync.Cond
	active  int
	limitFn func() int
}

func newDynamicSemaphore(limitFn func() int) *dynamicSemaphore {
	s := &dynamicSemaphore{limitFn: limitFn}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *dynamicSemaphore) Acquire() {
	s.mu.Lock()
	for {
		limit := s.limitFn()
		if limit < 1 {
			limit = 1
		}
		if s.active < limit {
			s.active++
			s.mu.Unlock()
			return
		}
		s.cond.Wait()
	}
}

func (s *dynamicSemaphore) Release() {
	s.mu.Lock()
	if s.active > 0 {
		s.active--
	}
	s.cond.Broadcast()
	s.mu.Unlock()
}

func (s *dynamicSemaphore) Notify() {
	s.mu.Lock()
	s.cond.Broadcast()
	s.mu.Unlock()
}

type Downloader struct {
	eb            bus.EventBus
	cfg           *config.Config
	client        *http.Client
	sem           *dynamicSemaphore
	activeMu      sync.Mutex
	activeBySoft  map[string]map[string]*activeDownload          // softwareID -> taskKey -> activeDownload
	payloadMu     sync.Mutex
	payloadBySoft map[string]map[string]*bus.DownloadTaskPayload // softwareID -> archKey -> payload
	wg            sync.WaitGroup
}

func taskArchKey(task *bus.DownloadTaskPayload) string {
	if task == nil {
		return "default"
	}
	k := strings.ToLower(strings.TrimSpace(task.Arch))
	if k == "" {
		return "default"
	}
	return k
}

func (d *Downloader) storeTaskPayload(task *bus.DownloadTaskPayload) {
	if d == nil || task == nil {
		return
	}
	d.payloadMu.Lock()
	defer d.payloadMu.Unlock()
	if d.payloadBySoft[task.SoftwareID] == nil {
		d.payloadBySoft[task.SoftwareID] = make(map[string]*bus.DownloadTaskPayload)
	}
	d.payloadBySoft[task.SoftwareID][taskArchKey(task)] = task
}

func (d *Downloader) hasTaskPayload(softwareID, archKey string) bool {
	if d == nil {
		return false
	}
	d.payloadMu.Lock()
	defer d.payloadMu.Unlock()
	m := d.payloadBySoft[softwareID]
	if m == nil {
		return false
	}
	_, ok := m[archKey]
	return ok
}

func (d *Downloader) removeTaskPayload(softwareID, archKey string) {
	if d == nil {
		return
	}
	d.payloadMu.Lock()
	defer d.payloadMu.Unlock()
	if m := d.payloadBySoft[softwareID]; m != nil {
		delete(m, archKey)
		if len(m) == 0 {
			delete(d.payloadBySoft, softwareID)
		}
	}
}

func (d *Downloader) clearTaskPayloads(softwareID string) {
	if d == nil {
		return
	}
	d.payloadMu.Lock()
	defer d.payloadMu.Unlock()
	delete(d.payloadBySoft, softwareID)
}

func (d *Downloader) listTaskPayloads(softwareID string) []*bus.DownloadTaskPayload {
	if d == nil {
		return nil
	}
	d.payloadMu.Lock()
	defer d.payloadMu.Unlock()
	m := d.payloadBySoft[softwareID]
	if len(m) == 0 {
		return nil
	}
	res := make([]*bus.DownloadTaskPayload, 0, len(m))
	for _, t := range m {
		res = append(res, t)
	}
	return res
}

func (d *Downloader) registerActive(softwareID, taskKey string, act *activeDownload) {
	d.activeMu.Lock()
	defer d.activeMu.Unlock()
	if d.activeBySoft[softwareID] == nil {
		d.activeBySoft[softwareID] = make(map[string]*activeDownload)
	}
	d.activeBySoft[softwareID][taskKey] = act
}

func (d *Downloader) unregisterActive(softwareID, taskKey string, act *activeDownload) {
	d.activeMu.Lock()
	defer d.activeMu.Unlock()
	if m := d.activeBySoft[softwareID]; m != nil {
		if m[taskKey] == act {
			delete(m, taskKey)
		}
		if len(m) == 0 {
			delete(d.activeBySoft, softwareID)
		}
	}
}

func (d *Downloader) hasRemainingTasks(softwareID string) bool {
	d.activeMu.Lock()
	hasActive := len(d.activeBySoft[softwareID]) > 0
	d.activeMu.Unlock()
	if hasActive {
		return true
	}
	d.payloadMu.Lock()
	hasQueued := len(d.payloadBySoft[softwareID]) > 0
	d.payloadMu.Unlock()
	return hasQueued
}

func NewDownloader(eb bus.EventBus, cfg *config.Config) *Downloader {
	client := netutil.NewSafeHTTPClient(30*time.Minute, config.DynamicProxyFunc(cfg))

	d := &Downloader{
		eb:            eb,
		cfg:           cfg,
		client:        client,
		activeBySoft:  make(map[string]map[string]*activeDownload),
		payloadBySoft: make(map[string]map[string]*bus.DownloadTaskPayload),
		sem: newDynamicSemaphore(func() int {
			return cfg.GetConcurrency()
		}),
	}

	DefaultDownloader = d

	// 触发冷启动断点自愈巡检
	RecoverInterrupted(cfg)

	if eb != nil {
		eb.Subscribe(bus.EventDownloadTaskReady, d.handleDownloadTaskReady)
		eb.Subscribe(bus.EventDownloadFailed, d.handleDownloadFailedEvent)
		eb.Subscribe(bus.EventDownloadSucceed, d.handleDownloadSucceedEvent)
	}

	return d
}

// ReloadConfig 在后台修改并发数或代理配置后热通知下载器刷新调度额度与连接池。
func (d *Downloader) ReloadConfig() {
	if d == nil {
		return
	}
	if d.sem != nil {
		d.sem.Notify()
	}
	if d.client != nil {
		d.client.CloseIdleConnections()
	}
}

// ReloadConfig 通知全局默认下载器应用最新的热配置。
func ReloadConfig() {
	if DefaultDownloader != nil {
		DefaultDownloader.ReloadConfig()
	}
}

// PauseDownload 暂停指定软件下载
func PauseDownload(softwareID string) bool {
	if DefaultDownloader != nil {
		return DefaultDownloader.Pause(softwareID)
	}
	return false
}

// ResumeDownload 优先尝试内存直连续传 (0ms 延迟，跳过上游解析管道)
func ResumeDownload(softwareID string) bool {
	if DefaultDownloader != nil {
		return DefaultDownloader.Resume(softwareID)
	}
	return false
}

// CancelDownload 取消指定软件下载并清理临时文件
func CancelDownload(softwareID string) bool {
	if DefaultDownloader != nil {
		return DefaultDownloader.Cancel(softwareID)
	}
	return false
}

func (d *Downloader) Pause(softwareID string) bool {
	// 🚀 0ms 瞬间在主线程将全局状态原子锁定为 paused，杜绝任何网络断开延迟造成的旧状态外溢！
	var currentPct float64 = 0
	var dlBytes, totBytes int64
	var swName, ver, dlURL string
	if oldP, ok := GlobalProgress.Get(softwareID); ok && oldP != nil {
		currentPct = oldP.Percent
		dlBytes = oldP.DownloadedBytes
		totBytes = oldP.TotalBytes
		swName = oldP.SoftwareName
		ver = oldP.Version
		dlURL = oldP.DownloadURL
	}
	GlobalProgress.Update(softwareID, &TaskProgress{
		SoftwareID:      softwareID,
		SoftwareName:    swName,
		Version:         ver,
		DownloadURL:     dlURL,
		Stage:           "paused",
		DownloadedBytes: dlBytes,
		TotalBytes:      totBytes,
		Percent:         currentPct,
	})

	d.activeMu.Lock()
	var acts []*activeDownload
	for _, act := range d.activeBySoft[softwareID] {
		acts = append(acts, act)
	}
	d.activeMu.Unlock()

	for _, act := range acts {
		act.mu.Lock()
		act.isPaused = true
		act.cancel()
		act.mu.Unlock()
	}
	return true
}

func (d *Downloader) Resume(softwareID string) bool {
	tasks := d.listTaskPayloads(softwareID)
	if len(tasks) == 0 {
		return false
	}

	var currentPct float64 = 0
	var dlBytes, totBytes int64
	if oldP, ok := GlobalProgress.Get(softwareID); ok && oldP != nil {
		currentPct = oldP.Percent
		dlBytes = oldP.DownloadedBytes
		totBytes = oldP.TotalBytes
	}

	resumedAny := false
	for _, task := range tasks {
		archKey := taskArchKey(task)
		d.activeMu.Lock()
		act := d.activeBySoft[softwareID][archKey]
		d.activeMu.Unlock()
		if act != nil {
			act.mu.Lock()
			stillRunning := !act.isPaused
			act.mu.Unlock()
			if stillRunning {
				resumedAny = true
				continue
			}
		}

		resumedAny = true
		GlobalProgress.Update(softwareID, &TaskProgress{
			TaskID:          task.TaskID,
			SoftwareID:      task.SoftwareID,
			SoftwareName:    task.SoftwareName,
			Version:         task.Version,
			OS:              task.OS,
			Arch:            task.Arch,
			DownloadURL:     task.DownloadURL,
			Stage:           "downloading",
			DownloadedBytes: dlBytes,
			TotalBytes:      totBytes,
			Percent:         currentPct,
		})

		log.Printf("[Downloader] ⚡ [内存直连续传] 软件 [%s %s %s] 直接拉起 HTTP Range 断点续传流 (0ms)", task.SoftwareName, task.Version, task.Arch)
		t := task
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			d.sem.Acquire()
			defer d.sem.Release()

			if !d.hasTaskPayload(t.SoftwareID, taskArchKey(t)) {
				log.Printf("[Downloader] 🛑 软件 [%s %s] 在续传排队期间已被取消，放弃执行", t.SoftwareName, t.Version)
				GlobalProgress.Clear(t.SoftwareID)
				return
			}
			if p, ok := GlobalProgress.Get(t.SoftwareID); ok && p != nil && p.Stage == "paused" {
				log.Printf("[Downloader] ⏸️ 软件 [%s %s] 在排队期间已置为暂停，放弃执行", t.SoftwareName, t.Version)
				return
			}

			d.executeDownload(context.Background(), t)
		}()
	}

	return resumedAny
}

func (d *Downloader) Cancel(softwareID string) bool {
	d.clearTaskPayloads(softwareID)
	GlobalProgress.MarkCanceled(softwareID)
	// 同时处理潜在的前缀别名
	if strings.HasPrefix(softwareID, "360soft.") {
		GlobalProgress.MarkCanceled(strings.TrimPrefix(softwareID, "360soft."))
	}
	if strings.HasPrefix(softwareID, "qqsoft.") {
		GlobalProgress.MarkCanceled(strings.TrimPrefix(softwareID, "qqsoft."))
	}

	d.activeMu.Lock()
	var acts []*activeDownload
	for _, act := range d.activeBySoft[softwareID] {
		acts = append(acts, act)
	}
	d.activeMu.Unlock()

	for _, act := range acts {
		act.mu.Lock()
		act.isCanceled = true
		act.cancel()
		if act.tmpFilePath != "" {
			_ = os.Remove(act.tmpFilePath)
		}
		act.mu.Unlock()
	}

	// 同时安全扫描删除磁盘中的 .tmp 分片（覆盖多架构残留）
	cleanSoftID := config.SanitizePathSegment(softwareID, "unknown")
	pattern := filepath.Join(d.cfg.Storage.IncomingDir, fmt.Sprintf(".tmp_%s_*", cleanSoftID))
	matches, _ := filepath.Glob(pattern)
	for _, m := range matches {
		if config.IsPathWithinBase(m, d.cfg.Storage.IncomingDir) {
			_ = os.Remove(m)
		}
	}
	GlobalProgress.Clear(softwareID)
	return true
}

// RecoverInterrupted 宕机冷启动自愈巡检：扫描 incoming 目录中未完成的 .tmp 分片，自动登记到进度管理器中
func RecoverInterrupted(cfg *config.Config) {
	incomingDir := cfg.Storage.IncomingDir
	if fi, err := os.Stat(incomingDir); err != nil || !fi.IsDir() {
		return
	}

	files, err := os.ReadDir(incomingDir)
	if err != nil {
		return
	}

	count := 0
	for _, file := range files {
		if file.IsDir() || !strings.HasPrefix(file.Name(), ".tmp_") {
			continue
		}

		info, err := file.Info()
		if err != nil || info.Size() <= 0 {
			continue
		}

		parts := strings.SplitN(file.Name(), "_", 4)
		if len(parts) >= 3 {
			cleanSoftID := parts[1]
			version := parts[2]
			softID := strings.ReplaceAll(cleanSoftID, "_", ".")

			GlobalProgress.Update(softID, &TaskProgress{
				SoftwareID:      softID,
				SoftwareName:    softID,
				Version:         version,
				Stage:           "paused",
				DownloadedBytes: info.Size(),
				TotalBytes:      info.Size(),
				Percent:         50.0,
			})
			count++
			log.Printf("[Downloader] 🛡️ [冷启动自愈] 发现未完成分片 [%s %s] (已缓存 %d 字节)，已就绪支持断点续传！", softID, version, info.Size())
		}
	}
	if count > 0 {
		log.Printf("[Downloader] 🛡️ [冷启动自愈] 共恢复 %d 个未完成分片任务，已保留断点数据！", count)
	}
}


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

	// 🚀 立即更新直链并推进为 downloading 准备态，杜绝被看门狗误判超时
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
		DownloadedBytes: 0,
		TotalBytes:      0,
		Percent:         0.0,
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
		DownloadedBytes: 0,
		TotalBytes:      0,
		Percent:         0,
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
		errMsg := fmt.Sprintf("SHA256 checksum mismatch! Expected: %s, Calculated: %s", expectedHash, calculatedHash)
		log.Printf("[Downloader] ERROR for [%s]: %s", task.SoftwareName, errMsg)
		d.emitFailed(ctx, task, "verify", errMsg)
		return
	}

	log.Printf("[Downloader] Success for [%s %s %s]: %d bytes, SHA256 verified (%s)",
		task.SoftwareName, task.Version, task.Arch, verifiedSize, calculatedHash)

	// 先释放当前架构的活跃与缓存记录，确保 handleDownloadSucceedEvent 能准确判断是否还有其他架构在途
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

