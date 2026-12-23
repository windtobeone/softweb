package downloader

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// TaskProgress 描述单个下载任务的实时进度模型
type TaskProgress struct {
	TaskID          string    `json:"task_id"`
	SoftwareID      string    `json:"software_id"`
	SoftwareName    string    `json:"software_name"`
	Version         string    `json:"version"`
	OS              string    `json:"os,omitempty"`
	Arch            string    `json:"arch,omitempty"`
	Source          string    `json:"source,omitempty"`
	DownloadURL     string    `json:"download_url,omitempty"`
	Stage           string    `json:"stage"` // "prepare", "downloading", "verifying", "success", "failed", "paused"
	DownloadedBytes int64     `json:"downloaded_bytes"`
	TotalBytes      int64     `json:"total_bytes"`
	DownloadedStr   string    `json:"downloaded_str,omitempty"`
	TotalStr        string    `json:"total_str,omitempty"`
	SpeedStr        string    `json:"speed_str,omitempty"`
	Percent         float64   `json:"percent"`
	ErrorMsg        string    `json:"error_msg,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func formatProgressBytes(bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	const (
		KB = 1024
		MB = 1024 * KB
		GB = 1024 * MB
	)
	switch {
	case bytes >= GB:
		return fmt.Sprintf("%.2f GB", float64(bytes)/float64(GB))
	case bytes >= MB:
		return fmt.Sprintf("%.1f MB", float64(bytes)/float64(MB))
	case bytes >= KB:
		return fmt.Sprintf("%.1f KB", float64(bytes)/float64(KB))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

type ProgressTracker struct {
	mu          sync.RWMutex
	tasks       map[string]*TaskProgress
	canceledMap map[string]time.Time
}

var GlobalProgress = NewProgressTracker()

func NewProgressTracker() *ProgressTracker {
	return &ProgressTracker{
		tasks:       make(map[string]*TaskProgress),
		canceledMap: make(map[string]time.Time),
	}
}

func (pt *ProgressTracker) evictExpiredCanceledLocked(now time.Time) {
	for id, ts := range pt.canceledMap {
		if now.Sub(ts) > 5*time.Minute {
			delete(pt.canceledMap, id)
		}
	}
}

func (pt *ProgressTracker) MarkCanceled(softwareID string) {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	now := time.Now()
	if pt.canceledMap == nil {
		pt.canceledMap = make(map[string]time.Time)
	}
	pt.evictExpiredCanceledLocked(now)
	pt.canceledMap[softwareID] = now
	delete(pt.tasks, softwareID)
}

func (pt *ProgressTracker) UnmarkCanceled(softwareID string) {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	if pt.canceledMap != nil {
		delete(pt.canceledMap, softwareID)
	}
}

func (pt *ProgressTracker) IsCanceled(softwareID string) bool {
	pt.mu.RLock()
	defer pt.mu.RUnlock()
	if pt.canceledMap == nil {
		return false
	}
	t, ok := pt.canceledMap[softwareID]
	if !ok {
		return false
	}
	// 5 分钟内保留取消标记，之后自动过期
	if time.Since(t) > 5*time.Minute {
		return false
	}
	return true
}

// IsTaskCanceled 全局便捷查询任务是否已被用户取消
func IsTaskCanceled(softwareID string) bool {
	return GlobalProgress.IsCanceled(softwareID)
}

func (pt *ProgressTracker) Update(softwareID string, p *TaskProgress) {
	if p == nil {
		return
	}
	cp := *p
	now := time.Now()
	cp.UpdatedAt = now
	if cp.DownloadedBytes > 0 {
		cp.DownloadedStr = formatProgressBytes(cp.DownloadedBytes)
	}
	if cp.TotalBytes > 0 {
		cp.TotalStr = formatProgressBytes(cp.TotalBytes)
	}

	pt.mu.Lock()
	defer pt.mu.Unlock()
	if old, ok := pt.tasks[softwareID]; ok && old != nil {
		if cp.OS == "" {
			cp.OS = old.OS
		}
		if cp.Arch == "" {
			cp.Arch = old.Arch
		}
		if cp.Source == "" {
			cp.Source = old.Source
		}
		if cp.SoftwareName == "" || cp.SoftwareName == cp.SoftwareID {
			if old.SoftwareName != "" && old.SoftwareName != old.SoftwareID {
				cp.SoftwareName = old.SoftwareName
			}
		}
		if cp.Version == "" {
			cp.Version = old.Version
		}
		// Only inherit DownloadURL within the same active run; when restarting from a
		// terminal stage (failed/success/canceled) into prepare/queued, clear stale URLs.
		isFreshRestart := (cp.Stage == "prepare" || cp.Stage == "queued") &&
			(old.Stage == "failed" || old.Stage == "success" || old.Stage == "canceled")
		if !isFreshRestart && cp.DownloadURL == "" {
			cp.DownloadURL = old.DownloadURL
		}
		if cp.Stage == "downloading" && !old.UpdatedAt.IsZero() && cp.DownloadedBytes > old.DownloadedBytes {
			dt := now.Sub(old.UpdatedAt).Seconds()
			if dt > 0.02 {
				bps := int64(float64(cp.DownloadedBytes-old.DownloadedBytes) / dt)
				if bps > 0 {
					cp.SpeedStr = formatProgressBytes(bps) + "/s"
				}
			}
		}
		if cp.Stage == "downloading" && cp.SpeedStr == "" {
			cp.SpeedStr = old.SpeedStr
		}
	}
	if cp.Stage != "downloading" {
		cp.SpeedStr = ""
	}
	pt.tasks[softwareID] = &cp
}

func (pt *ProgressTracker) GetAll() []*TaskProgress {
	pt.mu.Lock()
	defer pt.mu.Unlock()

	now := time.Now()
	pt.evictExpiredCanceledLocked(now)

	list := make([]*TaskProgress, 0, len(pt.tasks))
	for id, t := range pt.tasks {
		if t == nil {
			delete(pt.tasks, id)
			continue
		}
		// Evict terminal tasks older than 24h to keep memory bounded
		if (t.Stage == "failed" || t.Stage == "success") && !t.UpdatedAt.IsZero() && now.Sub(t.UpdatedAt) > 24*time.Hour {
			delete(pt.tasks, id)
			continue
		}
		// 🛡️ 看门狗超时熔断保护：放宽防假死阈值至 120 秒，避免误杀正常排队和海外弱网握手任务
		if (t.Stage == "prepare" || t.Stage == "connecting") && !t.UpdatedAt.IsZero() && now.Sub(t.UpdatedAt) > 120*time.Second {
			t.Stage = "failed"
			t.ErrorMsg = "连接目标服务器超时 (超过 120 秒无响应，源站无响应或该软件在官方已下架)"
			t.UpdatedAt = now
		}
		// Return value copy so callers/JSON encoders never race with concurrent Update()
		cp := *t
		list = append(list, &cp)
	}
	return list
}

func (pt *ProgressTracker) Get(softwareID string) (*TaskProgress, bool) {
	pt.mu.RLock()
	defer pt.mu.RUnlock()
	p, ok := pt.tasks[softwareID]
	if !ok || p == nil {
		return nil, false
	}
	// 返回副本防止外部并发修改
	cp := *p
	return &cp, true
}

func (pt *ProgressTracker) Clear(softwareID string) {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	delete(pt.tasks, softwareID)
}

// progressWriter 流式写入计数器
type progressWriter struct {
	writer     io.Writer
	total      int64
	copied     int64
	lastUpdate time.Time
	onProgress func(copied, total int64)
}

func (pw *progressWriter) Write(p []byte) (int, error) {
	n, err := pw.writer.Write(p)
	if n > 0 {
		pw.copied += int64(n)
		now := time.Now()
		// 限制更新频率约每 100ms 触发一次
		if pw.onProgress != nil && (now.Sub(pw.lastUpdate) >= 100*time.Millisecond || pw.copied == pw.total) {
			pw.lastUpdate = now
			pw.onProgress(pw.copied, pw.total)
		}
	}
	return n, err
}
