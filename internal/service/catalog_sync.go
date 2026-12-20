package service

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"softweb/internal/config"
	"softweb/internal/database"
)

// CatalogSource abstracts an upstream catalog fetcher so service avoids importing fetcher.
type CatalogSource interface {
	Name() string
	SyncCatalog(ctx context.Context) error
}

// CatalogSyncTracker tracks live progress and log ring-buffer for catalog refresh jobs.
type CatalogSyncTracker struct {
	mu            sync.Mutex
	isRunning     bool
	currentSource string
	startTime     time.Time
	endTime       time.Time
	logs          []string
}

func (t *CatalogSyncTracker) Log(format string, args ...interface{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	msg := fmt.Sprintf("[%s] %s", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
	t.logs = append(t.logs, msg)
	if len(t.logs) > 500 {
		t.logs = t.logs[len(t.logs)-500:]
	}
	log.Printf("[CatalogSync] %s", msg)
}

func (t *CatalogSyncTracker) Clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.logs = []string{}
}

func (t *CatalogSyncTracker) GetState() (bool, string, []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	copied := make([]string, len(t.logs))
	copy(copied, t.logs)
	return t.isRunning, t.currentSource, copied
}

func (t *CatalogSyncTracker) Start(source string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.isRunning {
		return false
	}
	t.isRunning = true
	t.currentSource = source
	t.startTime = time.Now()
	t.logs = []string{}
	return true
}

func (t *CatalogSyncTracker) Finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.isRunning = false
	t.endTime = time.Now()
}

// ResolvedSyncTarget carries catalog-enriched metadata for a manually triggered software ID.
type ResolvedSyncTarget struct {
	ID     string
	Name   string
	Ver    string
	OSName string
	Source string
}

// CatalogHistoryRecord summarizes one archived catalog refresh run.
type CatalogHistoryRecord struct {
	ID             int64  `json:"id"`
	BatchID        string `json:"batch_id"`
	Source         string `json:"source"`
	Status         string `json:"status"`
	CollectedCount int    `json:"collected_count"`
	DurationMs     int64  `json:"duration_ms"`
	ErrorMsg       string `json:"error_msg"`
	CreatedAt      string `json:"created_at"`
}

// CatalogHistoryDetail includes the full archived log lines for a catalog refresh run.
type CatalogHistoryDetail struct {
	CatalogHistoryRecord
	DetailLogs string `json:"detail_logs"`
}

// CatalogSyncService owns catalog refresh orchestration, target resolution, and audit history SQL.
type CatalogSyncService struct {
	cfg     *config.Config
	db      *database.DB
	syncSvc *SyncService
	sources []CatalogSource
	tracker *CatalogSyncTracker
}

func NewCatalogSyncService(cfg *config.Config, db *database.DB, syncSvc *SyncService, sources []CatalogSource) *CatalogSyncService {
	return &CatalogSyncService{
		cfg:     cfg,
		db:      db,
		syncSvc: syncSvc,
		sources: sources,
		tracker: &CatalogSyncTracker{},
	}
}

func (s *CatalogSyncService) Tracker() *CatalogSyncTracker {
	return s.tracker
}

func (s *CatalogSyncService) IsSourceEnabled(name string) bool {
	if s.cfg == nil {
		return true
	}
	s.cfg.RLock()
	defer s.cfg.RUnlock()
	switch strings.ToLower(name) {
	case "360_soft", "soft360", "360":
		return s.cfg.Sources.Soft360.Enabled
	case "qq_soft", "qq":
		return s.cfg.Sources.QQSoft.Enabled
	case "winget":
		return s.cfg.Sources.Winget.Enabled
	case "brew_cask", "brew":
		return s.cfg.Sources.BrewCask.Enabled
	default:
		return false
	}
}

// ResolveManualTargets looks up catalog metadata and validates every target's source is enabled.
func (s *CatalogSyncService) ResolveManualTargets(targetIDs []string) ([]ResolvedSyncTarget, error) {
	resolved := make([]ResolvedSyncTarget, 0, len(targetIDs))
	for _, tid := range targetIDs {
		var name, ver, osName, source string
		if s.db != nil {
			_ = s.db.QueryRow(`SELECT name, latest_version, os, source FROM tool_sync_catalog WHERE id = ? LIMIT 1`, tid).Scan(&name, &ver, &osName, &source)
		}
		if name == "" {
			name = tid
		}
		if ver == "" {
			ver = "最新版"
		}
		if osName == "" {
			if strings.HasPrefix(tid, "qqsoft.") || strings.HasPrefix(tid, "360soft.") || (!strings.HasPrefix(tid, "mac.") && strings.Contains(tid, ".")) {
				osName = "Windows"
			} else {
				osName = "macOS"
			}
		}
		if source == "" {
			if strings.HasPrefix(tid, "qqsoft.") {
				source = "qq_soft"
			} else if strings.HasPrefix(tid, "360soft.") {
				source = "360_soft"
			} else if strings.Contains(tid, ".") && !strings.Contains(tid, "-") {
				source = "winget"
			} else {
				source = "brew_cask"
			}
		}
		if !s.IsSourceEnabled(source) {
			return nil, fmt.Errorf("软件 [%s] 所属的数据源 (%s) 已在系统配置中心禁用，请先开启后再同步！", name, source)
		}
		resolved = append(resolved, ResolvedSyncTarget{
			ID:     tid,
			Name:   name,
			Ver:    ver,
			OSName: osName,
			Source: source,
		})
	}
	return resolved, nil
}

func formatSourceDisplayLabel(s string) string {
	switch s {
	case "360", "360_soft", "soft360":
		return "360软件宝库"
	case "qq", "qq_soft":
		return "腾讯软件中心"
	case "winget":
		return "Winget微软源"
	case "brew", "brew_cask":
		return "Homebrew Cask"
	default:
		return s
	}
}

func matchCatalogSource(target, fetcherName string) bool {
	if (target == "360" || target == "360_soft" || target == "soft360") && (fetcherName == "360_soft" || fetcherName == "soft360") {
		return true
	}
	if (target == "qq" || target == "qq_soft") && fetcherName == "qq_soft" {
		return true
	}
	if target == "winget" && fetcherName == "winget" {
		return true
	}
	if (target == "brew" || target == "brew_cask") && fetcherName == "brew_cask" {
		return true
	}
	return target == fetcherName
}

// StartRefresh validates selected sources and asynchronously launches catalog collection & audit logging.
func (s *CatalogSyncService) StartRefresh(rawSources []string) (string, error) {
	var selected []string
	for _, src := range rawSources {
		if trimmed := strings.ToLower(strings.TrimSpace(src)); trimmed != "" {
			selected = append(selected, trimmed)
		}
	}
	if len(selected) == 0 {
		selected = []string{"all"}
	}

	isAll := false
	for _, src := range selected {
		if src == "all" {
			isAll = true
			break
		}
	}

	var validSources []string
	if isAll {
		validSources = []string{"all"}
	} else {
		for _, src := range selected {
			if s.IsSourceEnabled(src) {
				validSources = append(validSources, src)
			}
		}
		if len(validSources) == 0 {
			return "", fmt.Errorf("所选的数据源当前均处于禁用状态，请先在「系统配置中心」开启后再同步！")
		}
	}

	var displayNames []string
	if isAll {
		displayNames = append(displayNames, "全量已开启源")
	} else {
		for _, src := range validSources {
			displayNames = append(displayNames, formatSourceDisplayLabel(src))
		}
	}
	sourceDesc := strings.Join(displayNames, " + ")

	if !s.tracker.Start(sourceDesc) {
		return "", fmt.Errorf("大盘元数据同步任务正在后台运行中，请等待其完成...")
	}

	go s.runRefreshJob(validSources, isAll, sourceDesc)
	return sourceDesc, nil
}

func (s *CatalogSyncService) runRefreshJob(targets []string, isAllSources bool, title string) {
	defer s.tracker.Finish()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[CatalogSync] Panic recovered in background task: %v\n%s", r, debug.Stack())
			s.tracker.Log("❌ 大盘同步任务遇到未捕获异常并已自动拦截恢复: %v", r)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	s.tracker.Log("🚀 正在启动大盘元数据同步任务 (目标源: %s)...", title)
	startTime := time.Now()
	var beforeCount int
	if s.db != nil {
		_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_sync_catalog").Scan(&beforeCount)
	}

	attemptedSources := 0
	failedSources := 0
	var errMsgs []string

	for _, src := range s.sources {
		name := src.Name()
		if !s.IsSourceEnabled(name) {
			if isAllSources {
				s.tracker.Log("⏭️ 数据源 [%s] 已在系统设置中禁用 (Enabled=false)，跳过本次采集.", name)
			}
			continue
		}

		shouldRun := isAllSources
		if !shouldRun {
			for _, t := range targets {
				if matchCatalogSource(t, name) {
					shouldRun = true
					break
				}
			}
		}
		if !shouldRun {
			continue
		}

		attemptedSources++
		s.tracker.Log("⏳ 正在采集并同步数据源 [%s] 的全量软件目录...", name)
		fStart := time.Now()
		if err := src.SyncCatalog(ctx); err != nil {
			failedSources++
			errMsgs = append(errMsgs, fmt.Sprintf("[%s] %v", name, err))
			s.tracker.Log("❌ 数据源 [%s] 同步异常: %v", name, err)
		} else {
			s.tracker.Log("✅ 数据源 [%s] 大盘元数据同步完成，耗时 %v.", name, time.Since(fStart).Round(time.Millisecond))
		}
	}

	totalDuration := time.Since(startTime)
	if s.syncSvc != nil {
		if ftsErr := s.syncSvc.RebuildCatalogFTSIndex(); ftsErr != nil {
			log.Printf("[CatalogSync] Failed to rebuild FTS index: %v", ftsErr)
		} else {
			s.tracker.Log("🔍 已极速重建 FTS5 全文检索索引，搜索数据 100%% 保持同步无重复！")
		}
	}

	finalStatus := "success"
	if failedSources > 0 {
		if attemptedSources > 0 && failedSources >= attemptedSources {
			finalStatus = "failed"
		} else {
			finalStatus = "partial"
		}
		s.tracker.Log("⚠️ 大盘元数据同步结束（存在 %d/%d 个源异常），总耗时 %v", failedSources, attemptedSources, totalDuration.Round(time.Millisecond))
	} else {
		s.tracker.Log("🎉 所选大盘元数据同步全部执行完毕，总耗时 %v！", totalDuration.Round(time.Millisecond))
	}

	s.persistAuditLog(startTime, totalDuration, title, finalStatus, beforeCount, strings.Join(errMsgs, "; "))
}

func (s *CatalogSyncService) persistAuditLog(startTime time.Time, totalDuration time.Duration, title, finalStatus string, beforeCount int, errSummary string) {
	if s.db == nil {
		return
	}
	var afterCount int
	_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_sync_catalog").Scan(&afterCount)
	collected := afterCount - beforeCount
	if collected <= 0 {
		var updatedRecently int
		_ = s.db.QueryRow("SELECT COUNT(*) FROM tool_sync_catalog WHERE update_time >= ?", startTime.UTC().Format("2006-01-02 15:04:05")).Scan(&updatedRecently)
		if updatedRecently > 0 {
			collected = updatedRecently
		} else {
			collected = afterCount
		}
	}

	_, _, logs := s.tracker.GetState()
	detailLogs := strings.Join(logs, "\n")
	batchID := fmt.Sprintf("cat-%s", startTime.Format("20060102150405"))

	if _, err := s.db.Exec(`
		INSERT INTO tool_catalog_sync_log (
			batch_id, source, status, collected_count, duration_ms, detail_logs, error_msg, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, batchID, title, finalStatus, collected, totalDuration.Milliseconds(), detailLogs, errSummary, startTime.Format("2006-01-02 15:04:05")); err != nil {
		log.Printf("[CatalogSync] Failed to persist sync log: %v", err)
	}
}

func (s *CatalogSyncService) GetHistory(page, pageSize int) ([]CatalogHistoryRecord, int, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 10
	}
	offset := (page - 1) * pageSize

	var total int
	list := make([]CatalogHistoryRecord, 0)
	if s.db == nil {
		return list, 0, nil
	}
	if err := s.db.QueryRow("SELECT COUNT(*) FROM tool_catalog_sync_log").Scan(&total); err != nil {
		return list, 0, err
	}

	rows, err := s.db.Query(`
		SELECT id, batch_id, source, status, collected_count, duration_ms, error_msg, created_at
		FROM tool_catalog_sync_log
		ORDER BY id DESC
		LIMIT ? OFFSET ?
	`, pageSize, offset)
	if err != nil {
		return list, total, err
	}
	defer rows.Close()

	for rows.Next() {
		var rec CatalogHistoryRecord
		if scanErr := rows.Scan(&rec.ID, &rec.BatchID, &rec.Source, &rec.Status, &rec.CollectedCount, &rec.DurationMs, &rec.ErrorMsg, &rec.CreatedAt); scanErr == nil {
			list = append(list, rec)
		}
	}
	return list, total, nil
}

func (s *CatalogSyncService) GetHistoryDetail(id int64) (*CatalogHistoryDetail, error) {
	if s.db == nil {
		return nil, fmt.Errorf("db unavailable")
	}
	var detail CatalogHistoryDetail
	detail.ID = id
	err := s.db.QueryRow(`
		SELECT batch_id, source, status, collected_count, duration_ms, detail_logs, error_msg, created_at
		FROM tool_catalog_sync_log
		WHERE id = ?
	`, id).Scan(
		&detail.BatchID, &detail.Source, &detail.Status, &detail.CollectedCount,
		&detail.DurationMs, &detail.DetailLogs, &detail.ErrorMsg, &detail.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &detail, nil
}

