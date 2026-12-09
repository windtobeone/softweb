package model

import "time"

// Category 分类表模型
type Category struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	Sort       int       `json:"sort"`
	Status     int       `json:"status"` // 1: 启用, 0: 禁用
	CreateTime time.Time `json:"create_time"`
}

// Software 软件主表模型
type Software struct {
	ID            int64      `json:"id"`
	CategoryID    int64      `json:"category_id"`
	CategoryName  string     `json:"category_name,omitempty"`
	Name          string     `json:"name"`
	Icon          string     `json:"icon"`
	Desc          string     `json:"desc"`
	LatestVer     string     `json:"latest_ver"`
	DownloadCount int64      `json:"download_count"`
	Remark             string     `json:"remark"`
	Status             int        `json:"status"` // 1: 前台展示, 0: 前台隐藏
	Source             string     `json:"source,omitempty"`
	SourceSoftwareID   string     `json:"source_software_id,omitempty"`
	UpdateTime         time.Time  `json:"update_time"`
	Platforms          []string   `json:"platforms,omitempty"`
	LatestSize         string     `json:"latest_size,omitempty"`
	TotalVersionsCount int        `json:"total_versions_count,omitempty"`
	Packages           []*Package `json:"packages,omitempty"`
}

// Package 软件版本包模型
type Package struct {
	ID            int64     `json:"id"`
	SoftwareID    int64     `json:"software_id"`
	SoftwareName  string    `json:"software_name,omitempty"`
	Version       string    `json:"version"`
	OS            string    `json:"os"`   // Windows / macOS / Linux / All
	Arch          string    `json:"arch"` // x64 / arm64 / amd64 / all
	Size          string    `json:"size"` // 人类可读格式 (e.g. 45.2 MB)
	SizeBytes     int64     `json:"size_bytes"`
	SHA256        string    `json:"sha256"`
	LocalFilePath string    `json:"local_file_path"` // 绝对或相对存储路径
	LocalFileName string    `json:"local_file_name"` // 存储文件名
	FileStatus    int       `json:"file_status"`     // 1: 正常, 2: 缺失, 3: 损坏
	TagType       int       `json:"tag_type"`        // 1: 稳定版, 2: 测试版, 3: 废弃版
	Changelog     string    `json:"changelog"`       // 更新日志说明
	PublishTime   string    `json:"publish_time"`    // 发布日期 YYYY-MM-DD
	DownloadCount int64     `json:"download_count"`
}

// Notice 公告模型
type Notice struct {
	ID         int64     `json:"id"`
	Content    string    `json:"content"`
	Status     int       `json:"status"` // 1: 前台展示, 0: 隐藏
	CreateTime time.Time `json:"create_time"`
}

// DownloadLog 下载日志
type DownloadLog struct {
	ID           int64     `json:"id"`
	PackageID    int64     `json:"package_id"`
	SoftwareID   int64     `json:"software_id"`
	ClientIP     string    `json:"client_ip"`
	UserAgent    string    `json:"user_agent"`
	DownloadedAt time.Time `json:"downloaded_at"`
}

// SyncCatalog 软件全量大盘元数据模型
type SyncCatalog struct {
	ID             string    `json:"id"`                        // 如 Microsoft.VisualStudioCode / wechat / qqsoft.34631
	Name           string    `json:"name"`                      // 软件名称
	Publisher      string    `json:"publisher"`                 // 厂商/作者
	LatestVersion  string    `json:"latest_version"`            // 最新版本号
	OS             string    `json:"os"`                        // Windows / macOS / Custom
	Source         string    `json:"source"`                    // winget / brew_cask / qq_soft
	Description    string    `json:"description"`
	Homepage       string    `json:"homepage"`
	IconURL        string    `json:"icon_url,omitempty"`        // 官方高清 Logo 图标
	Moniker        string    `json:"moniker,omitempty"`         // 命令行或官方简写别名 (如 wecom, code, 7z)
	Tags           string    `json:"tags,omitempty"`            // 分类标签 (如 360, browser, chat)
	NormNames      string    `json:"norm_names,omitempty"`      // 多语言规范名/同义词 (如 微信键盘, 微信输入法)
	Commands       string    `json:"commands,omitempty"`        // 快捷命令 (如 code, 7z)
	RawMeta        string    `json:"raw_meta,omitempty"`        // 原始元数据 JSON
	UpdateTime     time.Time `json:"update_time"`
	IsSubscribed   bool      `json:"is_subscribed,omitempty"`   // 辅助字段: 当前是否已订阅
	DownloadedSize string    `json:"downloaded_size,omitempty"` // 辅助字段: 本地已入库的安装包物理大小 (如 "1.62 MB")
	UpstreamSize   string    `json:"upstream_size,omitempty"`   // 辅助字段: 上游官方声明的安装包体积 (如 "300.53 MB")
	MatchReason    string    `json:"match_reason,omitempty"`    // 辅助字段: 搜索命中原因 (如 "ProductCode: 企业微信", "Tag: 360")
}





// SyncSubscription 软件同步订阅模型
type SyncSubscription struct {
	SoftwareID     string     `json:"software_id"`
	SoftwareName   string     `json:"software_name,omitempty"`
	OS             string     `json:"os,omitempty"`
	Source         string     `json:"source,omitempty"`
	LatestVersion  string     `json:"latest_version,omitempty"`
	Enabled        int        `json:"enabled"`       // 1: 启用, 0: 暂停
	CategoryID     int64      `json:"category_id"`   // 关联到 SoftWeb 的分类 ID
	CategoryName   string     `json:"category_name,omitempty"`
	KeepVersions   int        `json:"keep_versions"` // 保留历史版本数
	LastSyncTime   *time.Time `json:"last_sync_time"`
	LastSyncStatus string     `json:"last_sync_status"` // PENDING / RUNNING / SUCCESS / FAILED
	ErrorMsg       string     `json:"error_msg"`
}

// SyncState 同步状态与历史记录模型
type SyncState struct {
	ID           int64     `json:"id"`
	SoftwareID   string    `json:"software_id"`
	Version      string    `json:"version"`
	OS           string    `json:"os"`
	Arch         string    `json:"arch"`
	SHA256       string    `json:"sha256"`
	Status       string    `json:"status"` // SUCCESS / FAILED
	ErrorMessage string    `json:"error_message"`
	SyncedAt     time.Time `json:"synced_at"`
}

// CustomAppMeta 国内自定义源元数据模型
type CustomAppMeta struct {
	AppID       string `json:"app_id"`       // wechat / wpsoffice
	AppName     string `json:"app_name"`     // 微信 / WPS Office
	Publisher   string `json:"publisher"`    // Tencent / Kingsoft
	Version     string `json:"version"`      // 3.9.11 / 12.1.0
	OS          string `json:"os"`           // Windows / macOS
	Arch        string `json:"arch"`         // x64 / all
	DownloadURL string `json:"download_url"`
	SHA256      string `json:"sha256"`
	Homepage    string `json:"homepage"`
	Description string `json:"description"`
}

// CatalogSyncLog 官方大盘元数据采集历史审计模型
type CatalogSyncLog struct {
	ID             int64     `json:"id"`
	BatchID        string    `json:"batch_id"`
	Source         string    `json:"source"`
	Status         string    `json:"status"`
	CollectedCount int       `json:"collected_count"`
	DurationMs     int64     `json:"duration_ms"`
	DetailLogs     string    `json:"detail_logs"`
	ErrorMsg       string    `json:"error_msg"`
	CreatedAt      time.Time `json:"created_at"`
}


