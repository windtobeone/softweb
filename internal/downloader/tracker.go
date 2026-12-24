package downloader

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// SubTaskProgress 描述单个架构子任务的实时下载进度（用于 macOS M / Intel 双轨独立展示）
type SubTaskProgress struct {
	Arch            string    `json:"arch"`
	Label           string    `json:"label"`
	Stage           string    `json:"stage"`
	DownloadURL     string    `json:"download_url,omitempty"`
	DownloadedBytes int64     `json:"downloaded_bytes"`
	TotalBytes      int64     `json:"total_bytes"`
	Percent         float64   `json:"percent"`
	SpeedStr        string    `json:"speed_str,omitempty"`
	ErrorMsg        string    `json:"error_msg,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// TaskProgress 描述单个下载任务的实时进度模型
type TaskProgress struct {
	TaskID          string            `json:"task_id"`
	SoftwareID      string            `json:"software_id"`
	SoftwareName    string            `json:"software_name"`
	Version         string            `json:"version"`
	OS              string            `json:"os,omitempty"`
	Arch            string            `json:"arch,omitempty"`
	Source          string            `json:"source,omitempty"`
	DownloadURL     string            `json:"download_url,omitempty"`
	Stage           string            `json:"stage"` // "prepare", "downloading", "verifying", "success", "failed", "paused"
	DownloadedBytes int64             `json:"downloaded_bytes"`
	TotalBytes      int64             `json:"total_bytes"`
	DownloadedStr   string            `json:"downloaded_str,omitempty"`
	TotalStr        string            `json:"total_str,omitempty"`
	SpeedStr        string            `json:"speed_str,omitempty"`
	Percent         float64           `json:"percent"`
	ErrorMsg        string            `json:"error_msg,omitempty"`
	SubTasks        []SubTaskProgress `json:"sub_tasks,omitempty"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

func archDisplayLabel(arch string) string {
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "arm64", "aarch64", "apple":
		return "M"
	case "x64", "amd64", "x86_64", "intel":
		return "Intel"
	case "x86", "386":
		return "x86"
	case "all", "universal", "", "default":
		return "通用"
	default:
		return strings.TrimSpace(arch)
	}
}

func archSortOrder(arch string) int {
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "arm64", "aarch64", "apple":
		return 0
	case "x64", "amd64", "x86_64", "intel":
		return 1
	default:
		return 2
	}
}

func cloneTaskProgress(t *TaskProgress) *TaskProgress {
	if t == nil {
		return nil
	}
	cp := *t
	if len(t.SubTasks) > 0 {
		cp.SubTasks = make([]SubTaskProgress, len(t.SubTasks))
		copy(cp.SubTasks, t.SubTasks)
	}
	return &cp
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
		// terminal stage (failed/success/canceled) into prepare/queued, clear stale URLs & SubTasks.
		isFreshRestart := (cp.Stage == "prepare" || cp.Stage == "queued") &&
			(old.Stage == "failed" || old.Stage == "success" || old.Stage == "canceled")
		if !isFreshRestart && cp.DownloadURL == "" {
			cp.DownloadURL = old.DownloadURL
		}
		if isFreshRestart {
			cp.SubTasks = nil
		} else if len(cp.SubTasks) == 0 && len(old.SubTasks) > 0 {
			cp.SubTasks = make([]SubTaskProgress, len(old.SubTasks))
			copy(cp.SubTasks, old.SubTasks)
			if cp.Stage == "paused" {
				for i := range cp.SubTasks {
					if cp.SubTasks[i].Stage != "success" && cp.SubTasks[i].Stage != "failed" {
						cp.SubTasks[i].Stage = "paused"
						cp.SubTasks[i].SpeedStr = ""
						cp.SubTasks[i].UpdatedAt = now
					}
				}
			} else if cp.Stage == "prepare" {
				for i := range cp.SubTasks {
					if cp.SubTasks[i].Stage == "paused" {
						cp.SubTasks[i].Stage = "prepare"
						cp.SubTasks[i].SpeedStr = ""
						cp.SubTasks[i].UpdatedAt = now
					}
				}
			}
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

// UpdateSubTask 按架构独立更新进度并重算父级汇总状态，彻底避免双架构并发下载时进度互相覆盖。
func (pt *ProgressTracker) UpdateSubTask(softwareID string, parentMeta *TaskProgress, sub SubTaskProgress) {
	if softwareID == "" {
		return
	}
	archKey := strings.ToLower(strings.TrimSpace(sub.Arch))
	if archKey == "" {
		archKey = "default"
	}
	sub.Arch = archKey
	if sub.Label == "" {
		sub.Label = archDisplayLabel(archKey)
	}
	now := time.Now()
	sub.UpdatedAt = now

	pt.mu.Lock()
	defer pt.mu.Unlock()

	cur, exists := pt.tasks[softwareID]
	if !exists || cur == nil {
		cur = &TaskProgress{SoftwareID: softwareID}
	} else {
		cur = cloneTaskProgress(cur)
	}

	// 新一轮下载启动时（之前已处于终态），清理上一轮残留的子任务记录
	isNewRunStart := (cur.Stage == "failed" || cur.Stage == "success" || cur.Stage == "canceled") &&
		(sub.Stage == "prepare" || sub.Stage == "queued" || sub.Stage == "connecting" || sub.Stage == "downloading")
	if isNewRunStart {
		cur.SubTasks = nil
		cur.ErrorMsg = ""
		cur.DownloadURL = ""
	}

	if parentMeta != nil {
		if parentMeta.TaskID != "" {
			cur.TaskID = parentMeta.TaskID
		}
		if parentMeta.SoftwareName != "" && (cur.SoftwareName == "" || cur.SoftwareName == cur.SoftwareID || parentMeta.SoftwareName != softwareID) {
			cur.SoftwareName = parentMeta.SoftwareName
		}
		if parentMeta.Version != "" {
			cur.Version = parentMeta.Version
		}
		if parentMeta.OS != "" {
			cur.OS = parentMeta.OS
		}
		if parentMeta.Source != "" {
			cur.Source = parentMeta.Source
		}
	}
	if cur.SoftwareName == "" {
		cur.SoftwareName = softwareID
	}

	// 定位或追加当前架构子任务
	idx := -1
	for i := range cur.SubTasks {
		if strings.EqualFold(cur.SubTasks[i].Arch, archKey) {
			idx = i
			break
		}
	}

	if idx >= 0 {
		oldSub := cur.SubTasks[idx]
		if sub.DownloadURL == "" {
			sub.DownloadURL = oldSub.DownloadURL
		}
		// 续传连接/启动瞬间保留已下载进度，防止单轨进度条闪回 0%
		if (sub.Stage == "prepare" || sub.Stage == "connecting" || sub.Stage == "downloading" || sub.Stage == "paused") &&
			sub.DownloadedBytes == 0 && oldSub.DownloadedBytes > 0 &&
			(oldSub.Stage == "paused" || oldSub.Stage == "prepare" || oldSub.Stage == "connecting" || oldSub.Stage == "downloading") {
			sub.DownloadedBytes = oldSub.DownloadedBytes
			if sub.TotalBytes == 0 {
				sub.TotalBytes = oldSub.TotalBytes
			}
			if sub.Percent == 0 {
				sub.Percent = oldSub.Percent
			}
		}
		if sub.Stage == "downloading" && !oldSub.UpdatedAt.IsZero() && sub.DownloadedBytes > oldSub.DownloadedBytes {
			dt := now.Sub(oldSub.UpdatedAt).Seconds()
			if dt > 0.02 {
				bps := int64(float64(sub.DownloadedBytes-oldSub.DownloadedBytes) / dt)
				if bps > 0 {
					sub.SpeedStr = formatProgressBytes(bps) + "/s"
				}
			}
		}
		if sub.Stage == "downloading" && sub.SpeedStr == "" {
			sub.SpeedStr = oldSub.SpeedStr
		}
		if sub.Stage != "downloading" {
			sub.SpeedStr = ""
		}
		cur.SubTasks[idx] = sub
	} else {
		if sub.Stage != "downloading" {
			sub.SpeedStr = ""
		}
		cur.SubTasks = append(cur.SubTasks, sub)
	}

	sort.SliceStable(cur.SubTasks, func(i, j int) bool {
		oi, oj := archSortOrder(cur.SubTasks[i].Arch), archSortOrder(cur.SubTasks[j].Arch)
		if oi != oj {
			return oi < oj
		}
		return cur.SubTasks[i].Arch < cur.SubTasks[j].Arch
	})

	recomputeParentFromSubTasks(cur, now)
	pt.tasks[softwareID] = cur
}

func recomputeParentFromSubTasks(cur *TaskProgress, now time.Time) {
	if cur == nil || len(cur.SubTasks) == 0 {
		return
	}
	var sumDL, sumTot int64
	allHaveTot := true
	var pctSum float64
	var hasDownloading, hasVerifying, hasConnecting, hasPaused, hasFailed bool
	allSuccess := true
	var activeSpeed string
	var firstURL string
	var failedURL string
	var failedMsgs []string
	var succeededLabels []string

	for _, s := range cur.SubTasks {
		sumDL += s.DownloadedBytes
		if s.TotalBytes > 0 {
			sumTot += s.TotalBytes
		} else if s.Stage == "success" && s.DownloadedBytes > 0 {
			sumTot += s.DownloadedBytes
		} else {
			allHaveTot = false
		}
		pctSum += s.Percent

		if firstURL == "" && s.DownloadURL != "" {
			firstURL = s.DownloadURL
		}
		if s.Stage == "downloading" && activeSpeed == "" && s.SpeedStr != "" {
			activeSpeed = s.SpeedStr
		}

		switch s.Stage {
		case "downloading":
			hasDownloading = true
			allSuccess = false
		case "verifying":
			hasVerifying = true
			allSuccess = false
		case "connecting", "prepare", "queued":
			hasConnecting = true
			allSuccess = false
		case "paused":
			hasPaused = true
			allSuccess = false
		case "failed":
			hasFailed = true
			allSuccess = false
			if failedURL == "" && s.DownloadURL != "" {
				failedURL = s.DownloadURL
			}
			msg := strings.TrimSpace(s.ErrorMsg)
			if msg != "" {
				if len(cur.SubTasks) > 1 {
					failedMsgs = append(failedMsgs, fmt.Sprintf("[%s] %s", s.Label, msg))
				} else {
					failedMsgs = append(failedMsgs, msg)
				}
			}
		case "success":
			succeededLabels = append(succeededLabels, s.Label)
		default:
			allSuccess = false
		}
	}

	cur.DownloadedBytes = sumDL
	if allHaveTot && sumTot > 0 {
		cur.TotalBytes = sumTot
		pct := float64(int64((float64(sumDL)/float64(sumTot))*1000)) / 10.0
		if !allSuccess && pct >= 100.0 {
			pct = 99.9
		}
		cur.Percent = pct
	} else {
		cur.TotalBytes = sumTot
		cur.Percent = float64(int64((pctSum/float64(len(cur.SubTasks)))*10)) / 10.0
	}

	cur.DownloadedStr = formatProgressBytes(cur.DownloadedBytes)
	cur.TotalStr = formatProgressBytes(cur.TotalBytes)
	cur.UpdatedAt = now

	if len(cur.SubTasks) == 1 {
		cur.Arch = cur.SubTasks[0].Arch
	} else {
		cur.Arch = "arm64+x64"
	}

	switch {
	case hasDownloading:
		cur.Stage = "downloading"
		cur.SpeedStr = activeSpeed
		if firstURL != "" {
			cur.DownloadURL = firstURL
		}
	case hasVerifying:
		cur.Stage = "verifying"
		cur.SpeedStr = ""
	case hasConnecting:
		cur.Stage = "connecting"
		cur.SpeedStr = ""
		if firstURL != "" {
			cur.DownloadURL = firstURL
		}
	case hasPaused:
		cur.Stage = "paused"
		cur.SpeedStr = ""
	case allSuccess:
		cur.Stage = "success"
		cur.Percent = 100.0
		cur.SpeedStr = ""
		cur.ErrorMsg = ""
	case hasFailed:
		cur.Stage = "failed"
		cur.SpeedStr = ""
		if failedURL != "" {
			cur.DownloadURL = failedURL
		} else if firstURL != "" {
			cur.DownloadURL = firstURL
		}
		errSummary := strings.Join(failedMsgs, "\n")
		if len(succeededLabels) > 0 && len(cur.SubTasks) > 1 {
			if errSummary != "" {
				errSummary += "\n"
			}
			errSummary += fmt.Sprintf("（注：%s 版本已成功下载并入库）", strings.Join(succeededLabels, " / "))
		}
		cur.ErrorMsg = errSummary
	}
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
		// Return deep copy so callers/JSON encoders never race with concurrent Update/UpdateSubTask
		list = append(list, cloneTaskProgress(t))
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
	// 返回深拷贝副本防止外部并发修改
	return cloneTaskProgress(p), true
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
