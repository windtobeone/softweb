package downloader

import (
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
	Percent         float64   `json:"percent"`
	ErrorMsg        string    `json:"error_msg,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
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

func (pt *ProgressTracker) MarkCanceled(softwareID string) {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	if pt.canceledMap == nil {
		pt.canceledMap = make(map[string]time.Time)
	}
	pt.canceledMap[softwareID] = time.Now()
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
	pt.mu.Lock()
	defer pt.mu.Unlock()
	p.UpdatedAt = time.Now()
	if old, ok := pt.tasks[softwareID]; ok && old != nil {
		if p.OS == "" {
			p.OS = old.OS
		}
		if p.Arch == "" {
			p.Arch = old.Arch
		}
		if p.Source == "" {
			p.Source = old.Source
		}
		if p.SoftwareName == "" || p.SoftwareName == p.SoftwareID {
			if old.SoftwareName != "" && old.SoftwareName != old.SoftwareID {
				p.SoftwareName = old.SoftwareName
			}
		}
		if p.Version == "" {
			p.Version = old.Version
		}
		if p.DownloadURL == "" {
			p.DownloadURL = old.DownloadURL
		}
	}
	pt.tasks[softwareID] = p
}

func (pt *ProgressTracker) GetAll() []*TaskProgress {
	pt.mu.Lock()
	defer pt.mu.Unlock()

	now := time.Now()
	list := make([]*TaskProgress, 0, len(pt.tasks))
	for _, t := range pt.tasks {
		// 🛡️ 看门狗超时熔断保护：放宽防假死阈值至 120 秒，避免误杀正常排队和海外弱网握手任务
		if (t.Stage == "prepare" || t.Stage == "connecting") && !t.UpdatedAt.IsZero() && now.Sub(t.UpdatedAt) > 120*time.Second {
			t.Stage = "failed"
			t.ErrorMsg = "连接目标服务器超时 (超过 120 秒无响应，源站无响应或该软件在官方已下架)"
			t.UpdatedAt = now
		}
		list = append(list, t)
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
