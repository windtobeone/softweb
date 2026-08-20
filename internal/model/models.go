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
	Remark        string     `json:"remark"`
	Status        int        `json:"status"` // 1: 前台展示, 0: 前台隐藏
	UpdateTime    time.Time  `json:"update_time"`
	Packages      []*Package `json:"packages,omitempty"`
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
