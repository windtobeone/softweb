package downloader

import (
	"context"
	"fmt"
	"log"
	"net/http"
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


