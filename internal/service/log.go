package service

import (
	"fmt"
	"strings"
	"time"

	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/notify"
)

// DownloadLogItem 用户下载审计日志项
type DownloadLogItem struct {
	ID           int64  `json:"id"`
	PackageID    int64  `json:"package_id"`
	SoftwareID   int64  `json:"software_id"`
	SoftwareName string `json:"software_name"`
	Version      string `json:"version"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	ClientIP     string `json:"client_ip"`
	UserAgent    string `json:"user_agent"`
	DownloadedAt string `json:"downloaded_at"`
}

// DownloadLogStats 下载统计概要
type DownloadLogStats struct {
	TodayDownloads int    `json:"today_downloads"`
	TotalDownloads int    `json:"total_downloads"`
	UniqueIPsCount int    `json:"unique_ips_count"`
	TopSoftware    string `json:"top_software"`
}

// SyncLogItem 同步调度运行日志项
type SyncLogItem struct {
	ID           int64  `json:"id"`
	SoftwareID   string `json:"software_id"`
	SoftwareName string `json:"software_name"`
	Version      string `json:"version"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	SHA256       string `json:"sha256"`
	Status       string `json:"status"`
	ErrorMessage string `json:"error_message"`
	SyncedAt     string `json:"synced_at"`
}

// SyncLogStats 同步统计概要
type SyncLogStats struct {
	TotalCount  int     `json:"total_count"`
	SuccessCount int    `json:"success_count"`
	FailedCount  int    `json:"failed_count"`
	SuccessRate  float64 `json:"success_rate"`
}

type LogService struct {
	db       *database.DB
	cfg      *config.Config
	notifier *notify.Notifier
}

func NewLogService(db *database.DB, cfg *config.Config, notifier *notify.Notifier) *LogService {
	return &LogService{
		db:       db,
		cfg:      cfg,
		notifier: notifier,
	}
}

// GetDownloadLogs 获取用户下载审计日志 (支持按关键词/IP筛选及分页)
func (s *LogService) GetDownloadLogs(keyword string, page, pageSize int) ([]*DownloadLogItem, int, *DownloadLogStats, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize

	var conditions []string
	var args []interface{}

	cleanKeyword := strings.TrimSpace(keyword)
	if cleanKeyword != "" {
		conditions = append(conditions, "(l.client_ip LIKE ? OR s.name LIKE ? OR p.version LIKE ? OR l.user_agent LIKE ?)")
		term := "%" + cleanKeyword + "%"
		args = append(args, term, term, term, term)
	}

	whereClause := ""
	if len(conditions) > 0 {
		whereClause = "WHERE " + strings.Join(conditions, " AND ")
	}

	// 1. 统计总条数
	countQuery := fmt.Sprintf(`
		SELECT COUNT(*) 
		FROM tool_download_log l
		LEFT JOIN tool_software s ON l.software_id = s.id
		LEFT JOIN tool_package p ON l.package_id = p.id
		%s
	`, whereClause)

	var total int
	if err := s.db.QueryRow(countQuery, args...).Scan(&total); err != nil {
		return nil, 0, nil, err
	}

	// 2. 统计概要指标 (今日下载、历史总下载、独立 IP 数、最热门软件)
	stats := &DownloadLogStats{}
	todayStr := time.Now().Format("2006-01-02")
	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_download_log WHERE downloaded_at >= ?", todayStr+" 00:00:00").Scan(&stats.TodayDownloads)
	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_download_log").Scan(&stats.TotalDownloads)
	_ = s.db.QueryRow("SELECT COUNT(DISTINCT client_ip) FROM tool_download_log").Scan(&stats.UniqueIPsCount)

	_ = s.db.QueryRow(`
		SELECT COALESCE(s.name, '暂无')
		FROM tool_download_log l
		JOIN tool_software s ON l.software_id = s.id
		GROUP BY l.software_id
		ORDER BY COUNT(*) DESC
		LIMIT 1
	`).Scan(&stats.TopSoftware)

	// 3. 分页查询明细
	query := fmt.Sprintf(`
		SELECT l.id, l.package_id, l.software_id, 
		       COALESCE(s.name, '已删除软件'), 
		       COALESCE(p.version, '-'), 
		       COALESCE(p.os, '-'), 
		       COALESCE(p.arch, '-'),
		       l.client_ip, COALESCE(l.user_agent, ''), l.downloaded_at
		FROM tool_download_log l
		LEFT JOIN tool_software s ON l.software_id = s.id
		LEFT JOIN tool_package p ON l.package_id = p.id
		%s
		ORDER BY l.id DESC
		LIMIT ? OFFSET ?
	`, whereClause)

	queryArgs := append(args, pageSize, offset)
	rows, err := s.db.Query(query, queryArgs...)
	if err != nil {
		return nil, 0, nil, err
	}
	defer rows.Close()

	var list []*DownloadLogItem
	for rows.Next() {
		var item DownloadLogItem
		if err := rows.Scan(
			&item.ID, &item.PackageID, &item.SoftwareID,
			&item.SoftwareName, &item.Version, &item.OS, &item.Arch,
			&item.ClientIP, &item.UserAgent, &item.DownloadedAt,
		); err != nil {
			return nil, 0, nil, err
		}
		list = append(list, &item)
	}

	return list, total, stats, nil
}

// GetSyncLogs 获取同步与调度执行日志 (支持按状态过滤、关键词搜索及分页)
func (s *LogService) GetSyncLogs(keyword, statusFilter string, page, pageSize int) ([]*SyncLogItem, int, *SyncLogStats, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize

	var conditions []string
	var args []interface{}

	cleanKeyword := strings.TrimSpace(keyword)
	if cleanKeyword != "" {
		conditions = append(conditions, "(st.software_id LIKE ? OR c.name LIKE ? OR st.version LIKE ? OR st.error_message LIKE ?)")
		term := "%" + cleanKeyword + "%"
		args = append(args, term, term, term, term)
	}

	if statusFilter != "" && statusFilter != "ALL" {
		conditions = append(conditions, "UPPER(st.status) = UPPER(?)")
		args = append(args, statusFilter)
	}

	whereClause := ""
	if len(conditions) > 0 {
		whereClause = "WHERE " + strings.Join(conditions, " AND ")
	}

	// 1. 统计总数
	countQuery := fmt.Sprintf(`
		SELECT COUNT(*) 
		FROM tool_sync_state st
		LEFT JOIN tool_sync_catalog c ON st.software_id = c.id
		%s
	`, whereClause)

	var total int
	if err := s.db.QueryRow(countQuery, args...).Scan(&total); err != nil {
		return nil, 0, nil, err
	}

	// 2. 统计概要指标 (总数、成功、失败、成功率)
	stats := &SyncLogStats{}
	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_sync_state").Scan(&stats.TotalCount)
	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_sync_state WHERE UPPER(status) = 'SUCCESS'").Scan(&stats.SuccessCount)
	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_sync_state WHERE UPPER(status) != 'SUCCESS'").Scan(&stats.FailedCount)
	if stats.TotalCount > 0 {
		stats.SuccessRate = float64(stats.SuccessCount) / float64(stats.TotalCount) * 100.0
	}

	// 3. 分页查询明细
	query := fmt.Sprintf(`
		SELECT st.id, st.software_id, COALESCE(c.name, st.software_id), 
		       st.version, st.os, st.arch, st.sha256, st.status, 
		       COALESCE(st.error_message, ''), st.synced_at
		FROM tool_sync_state st
		LEFT JOIN tool_sync_catalog c ON st.software_id = c.id
		%s
		ORDER BY st.id DESC
		LIMIT ? OFFSET ?
	`, whereClause)

	queryArgs := append(args, pageSize, offset)
	rows, err := s.db.Query(query, queryArgs...)
	if err != nil {
		return nil, 0, nil, err
	}
	defer rows.Close()

	var list []*SyncLogItem
	for rows.Next() {
		var item SyncLogItem
		if err := rows.Scan(
			&item.ID, &item.SoftwareID, &item.SoftwareName,
			&item.Version, &item.OS, &item.Arch, &item.SHA256,
			&item.Status, &item.ErrorMessage, &item.SyncedAt,
		); err != nil {
			return nil, 0, nil, err
		}
		list = append(list, &item)
	}

	return list, total, stats, nil
}

// ClearDownloadLogs 清理指定天数前的下载日志
func (s *LogService) ClearDownloadLogs(keepDays int) error {
	if keepDays <= 0 {
		_, err := s.db.Exec("DELETE FROM tool_download_log")
		return err
	}
	cutoff := time.Now().AddDate(0, 0, -keepDays).Format("2006-01-02 15:04:05")
	_, err := s.db.Exec("DELETE FROM tool_download_log WHERE downloaded_at < ?", cutoff)
	return err
}

// ClearSyncLogs 清理指定天数前的同步与调度日志
func (s *LogService) ClearSyncLogs(keepDays int) error {
	if keepDays <= 0 {
		_, err := s.db.Exec("DELETE FROM tool_sync_state")
		return err
	}
	cutoff := time.Now().AddDate(0, 0, -keepDays).Format("2006-01-02 15:04:05")
	_, err := s.db.Exec("DELETE FROM tool_sync_state WHERE synced_at < ?", cutoff)
	return err
}

// TestNotification 同步发送测试告警通知并返回实测结果
func (s *LogService) TestNotification(channel string) (string, error) {
	if s.notifier == nil {
		return "", fmt.Errorf("通知广播器未初始化")
	}

	nowStr := time.Now().Format("2006-01-02 15:04:05")
	title := "🔔 SoftWeb 告警通知连通性测试"
	content := fmt.Sprintf("### 🔔 SoftWeb 告警连通性测试成功\n- **测试目标**: `%s`\n- **发送时间**: `%s`\n- **状态**: ✅ 正常连通\n\n*这是一条来自 SoftWeb 管理后台的测试告警消息，如果您收到本消息，说明通知通道配置正确且工作正常。*", channel, nowStr)

	return s.notifier.SendTest(channel, title, content)
}
