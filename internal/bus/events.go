package bus

import (
	"time"
)

// EventType 定义全局事件类型
type EventType string

const (
	// EventSyncStart 调度器 -> 获取器：开启一轮完整同步任务
	EventSyncStart EventType = "EventSyncStart"

	// EventRawMetaReady 获取器 -> 分析器：原始元数据读取完成
	EventRawMetaReady EventType = "EventRawMetaReady"

	// EventDownloadTaskReady 分析器 -> 下载器、数据库：生成标准化可执行下载任务
	EventDownloadTaskReady EventType = "EventDownloadTaskReady"

	// EventDownloadSucceed 下载器 -> 存储、通知、数据库、日志：文件下载+哈希校验成功
	EventDownloadSucceed EventType = "EventDownloadSucceed"

	// EventDownloadFailed 下载器/分析器/获取器 -> 数据库、日志、告警：任务失败
	EventDownloadFailed EventType = "EventDownloadFailed"

	// EventMetaRefreshFailed 获取器 -> 日志、告警：Git元数据更新失败，降级使用旧缓存
	EventMetaRefreshFailed EventType = "EventMetaRefreshFailed"

	// EventSyncDone 任务协调器 -> 调度器：一轮同步所有任务执行完毕
	EventSyncDone EventType = "EventSyncDone"

	// EventSyncDispatchDone 调度器 -> 协调器：本轮所有 Fetcher/Parser 派发完毕
	EventSyncDispatchDone EventType = "EventSyncDispatchDone"
)

// Event 全局事件包装对象
type Event struct {
	Type      EventType   `json:"type"`
	Timestamp time.Time   `json:"timestamp"`
	Payload   interface{} `json:"payload"`
}

// -------------------------------------------------------------
// 7大核心事件强类型 Payload 定义 (禁止使用裸 any)
// -------------------------------------------------------------

// SyncStartPayload EventSyncStart 的数据载荷
type SyncStartPayload struct {
	BatchID           string    `json:"batch_id"`                      // 批次唯一标识 (UUID / Timestamp)
	TriggerType       string    `json:"trigger_type"`                  // cron / manual / api
	StartTime         time.Time `json:"start_time"`                    // 启动时间
	TargetSoftwareIDs []string  `json:"target_software_ids,omitempty"` // 指定软件ID列表 (为空表示根据订阅全量触发)
	AwaitDispatchDone bool      `json:"await_dispatch_done,omitempty"` // 是否等待 EventSyncDispatchDone 再裁决空批/结束
}

// SyncDispatchDonePayload EventSyncDispatchDone 的数据载荷
type SyncDispatchDonePayload struct {
	BatchID string `json:"batch_id"`
}

// RawMetaPayload EventRawMetaReady 的数据载荷
type RawMetaPayload struct {
	BatchID      string    `json:"batch_id"`
	Source       string    `json:"source"`        // winget / brew_cask / custom
	SoftwareID   string    `json:"software_id"`   // 如 Microsoft.VisualStudioCode / wechat
	SoftwareName string    `json:"software_name"` // 规范化名称
	RawBytes     []byte    `json:"raw_bytes"`     // 原始 YAML / JSON / HTML 内容
	Format       string    `json:"format"`        // yaml / json / html
	MetaVersion  string    `json:"meta_version"`  // 元数据中的版本标识
	CreatedAt    time.Time `json:"created_at"`
}

// DownloadTaskPayload EventDownloadTaskReady 的数据载荷
type DownloadTaskPayload struct {
	BatchID      string `json:"batch_id"`
	TaskID       string `json:"task_id"`       // 任务唯一ID
	SoftwareID   string `json:"software_id"`   // 软件ID
	SoftwareName string `json:"software_name"` // 软件规范名
	CategoryID   int64  `json:"category_id"`   // 分类ID
	CategoryName string `json:"category_name"` // 分类名
	Version      string `json:"version"`       // 目标下载版本
	OS           string `json:"os"`            // Windows / macOS / Linux
	Arch         string `json:"arch"`          // x64 / arm64 / x86 / all
	Source       string `json:"source"`        // qq_soft / 360_soft / winget / brew_cask / custom
	DownloadURL  string `json:"download_url"`  // 官方下载URL
	SHA256       string `json:"sha256"`        // 官方声明的预期哈希 (小写)
	IconURL      string `json:"icon_url"`      // 官方高清 Logo 图标 URL
	Changelog    string `json:"changelog"`     // 更新日志说明
	KeepVersions int    `json:"keep_versions"` // 历史版本保留数
}

// DownloadSuccessPayload EventDownloadSucceed 的数据载荷
type DownloadSuccessPayload struct {
	BatchID       string    `json:"batch_id"`
	TaskID        string    `json:"task_id"`
	SoftwareID    string    `json:"software_id"`
	SoftwareName  string    `json:"software_name"`
	CategoryID    int64     `json:"category_id"`
	CategoryName  string    `json:"category_name"`
	Version       string    `json:"version"`
	OS            string    `json:"os"`
	Arch          string    `json:"arch"`
	Source        string    `json:"source"`
	IconURL       string    `json:"icon_url"`        // 官方高清 Logo 图标 URL
	SHA256        string    `json:"sha256"`          // 本地校验一致的哈希值
	SizeBytes     int64     `json:"size_bytes"`      // 文件实际大小
	LocalFilePath string    `json:"local_file_path"` // 规范化存储相对路径: windows/vscode/1.87.0/xxx.exe
	LocalFileName string    `json:"local_file_name"` // 规范化存储文件名
	Changelog     string    `json:"changelog"`
	PublishTime   string    `json:"publish_time"`    // 发布日期
	CompletedAt   time.Time `json:"completed_at"`
}


// DownloadFailedPayload EventDownloadFailed 的数据载荷
type DownloadFailedPayload struct {
	BatchID      string    `json:"batch_id"`
	TaskID       string    `json:"task_id"`
	SoftwareID   string    `json:"software_id"`
	SoftwareName string    `json:"software_name"`
	Version      string    `json:"version"`
	OS           string    `json:"os"`
	Arch         string    `json:"arch"`
	Stage        string    `json:"stage"` // fetch / parse / download / verify / archive
	ErrorMsg     string    `json:"error_msg"`
	FailedAt     time.Time `json:"failed_at"`
}

// MetaRefreshFailedPayload EventMetaRefreshFailed 的数据载荷
type MetaRefreshFailedPayload struct {
	Source      string    `json:"source"` // winget / brew_cask
	RepoURL     string    `json:"repo_url"`
	ErrorMsg    string    `json:"error_msg"`
	UsingCache  bool      `json:"using_cache"` // 是否已自动降级使用本地旧缓存
	CachePath   string    `json:"cache_path"`
	TriggeredAt time.Time `json:"triggered_at"`
}

// SyncDonePayload EventSyncDone 的数据载荷
type SyncDonePayload struct {
	BatchID      string        `json:"batch_id"`
	StartTime    time.Time     `json:"start_time"`
	EndTime      time.Time     `json:"end_time"`
	Duration     time.Duration `json:"duration"`
	TotalTasks   int           `json:"total_tasks"`
	SucceedTasks int           `json:"succeed_tasks"`
	FailedTasks  int           `json:"failed_tasks"`
	SkippedTasks int           `json:"skipped_tasks"`
}
