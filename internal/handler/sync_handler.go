package handler

import (
	"context"
	"crypto/subtle"
	"fmt"
	"log"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/downloader"
	"softweb/internal/fetcher"
	"softweb/internal/scheduler"
	"softweb/internal/service"
)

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

type SyncHandler struct {
	cfg       *config.Config
	db        *database.DB
	syncSvc   *service.SyncService
	scheduler *scheduler.Scheduler
	fetchers  []fetcher.Fetcher
	tracker   *CatalogSyncTracker
}

func NewSyncHandler(cfg *config.Config, db *database.DB, syncSvc *service.SyncService, scheduler *scheduler.Scheduler, fetchers ...fetcher.Fetcher) *SyncHandler {
	tracker := &CatalogSyncTracker{}
	fetcher.SetGlobalLogFunc(tracker.Log)
	return &SyncHandler{
		cfg:       cfg,
		db:        db,
		syncSvc:   syncSvc,
		scheduler: scheduler,
		fetchers:  fetchers,
		tracker:   tracker,
	}
}

// IngestPackage 处理 soft-sync 发送的实时入库 Webhook 请求
// 路由: POST /api/v1/internal/package/ingest
func (h *SyncHandler) IngestPackage(w http.ResponseWriter, r *http.Request) {
	// 1. 仅允许 POST
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	// 1. 鉴权：Fail-Closed 恒定时间校验 X-Internal-Secret 请求头
	clientSecret := strings.TrimSpace(r.Header.Get("X-Internal-Secret"))
	h.cfg.RLock()
	configuredSecret := strings.TrimSpace(h.cfg.Webhook.InternalSecret)
	h.cfg.RUnlock()
	if configuredSecret == "" || subtle.ConstantTimeCompare([]byte(clientSecret), []byte(configuredSecret)) != 1 {
		Unauthorized(w, "invalid or missing X-Internal-Secret token")
		return
	}

	// 2. 解析 Payload (限流 2MB)
	var req service.IngestPackageRequest
	if err := DecodeJSON(w, r, &req); err != nil {
		BadRequest(w, "invalid json payload: "+err.Error())
		return
	}

	// 3. 执行原子入库
	pkg, err := h.syncSvc.IngestPackage(&req)
	if err != nil {
		ServerError(w, "failed to ingest package: "+err.Error())
		return
	}

	SuccessMsg(w, "package successfully ingested into SoftWeb catalog", pkg)
}

// ListCatalog 管理后台查询软件大盘列表
// 路由: GET /api/v1/admin/sync/catalog?keyword=&os=&source=&page=1&page_size=20
func (h *SyncHandler) ListCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		BadRequest(w, "Method not allowed")
		return
	}

	q := r.URL.Query()
	keyword := strings.TrimSpace(q.Get("keyword"))
	osFilter := strings.TrimSpace(q.Get("os"))
	sourceFilter := strings.TrimSpace(q.Get("source"))
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("page_size"))
	page, pageSize = normalizePagination(page, pageSize, 20)

	list, total, err := h.syncSvc.ListCatalog(keyword, osFilter, sourceFilter, page, pageSize)
	if err != nil {
		ServerError(w, "failed to query sync catalog: "+err.Error())
		return
	}

	Success(w, map[string]interface{}{
		"list":      list,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// Subscribe 开启订阅
// 路由: POST /api/v1/admin/sync/subscribe
func (h *SyncHandler) Subscribe(w http.ResponseWriter, r *http.Request) {
	// 1. 仅允许 POST
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var body struct {
		SoftwareID   string `json:"software_id"`
		CategoryID   int64  `json:"category_id"`
		KeepVersions int    `json:"keep_versions"`
	}
	if err := DecodeJSON(w, r, &body); err != nil {
		BadRequest(w, "invalid json: "+err.Error())
		return
	}

	if err := h.syncSvc.Subscribe(body.SoftwareID, body.CategoryID, body.KeepVersions); err != nil {
		ServerError(w, "failed to subscribe: "+err.Error())
		return
	}

	SuccessMsg(w, "software successfully subscribed for automatic sync", nil)
}

// Unsubscribe 取消订阅
// 路由: POST /api/v1/admin/sync/unsubscribe
func (h *SyncHandler) Unsubscribe(w http.ResponseWriter, r *http.Request) {
	// 1. 仅允许 POST
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var body struct {
		SoftwareID string `json:"software_id"`
	}
	if err := DecodeJSON(w, r, &body); err != nil {
		BadRequest(w, "invalid json: "+err.Error())
		return
	}

	if err := h.syncSvc.Unsubscribe(body.SoftwareID); err != nil {
		ServerError(w, "failed to unsubscribe: "+err.Error())
		return
	}

	SuccessMsg(w, "software subscription removed", nil)
}

// ListSubscriptions 管理后台查询已订阅清单
// 路由: GET /api/v1/admin/sync/subscriptions
func (h *SyncHandler) ListSubscriptions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		BadRequest(w, "Method not allowed")
		return
	}

	list, err := h.syncSvc.ListSubscriptions()
	if err != nil {
		ServerError(w, "failed to list subscriptions: "+err.Error())
		return
	}

	Success(w, list)
}

// TriggerSync 手动触发一轮同步任务
// 路由: POST /api/v1/admin/sync/trigger
func (h *SyncHandler) TriggerSync(w http.ResponseWriter, r *http.Request) {
	// 1. 仅允许 POST
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	if h.scheduler == nil {
		ServerError(w, "scheduler is not initialized")
		return
	}

	var body struct {
		TargetSoftwareIDs []string `json:"target_software_ids"`
	}
	_ = DecodeJSON(w, r, &body)

	// 校验全部目标软件所属的数据源是否已在系统配置中开启（覆盖全部 5 大数据源，防止禁用源在 GlobalProgress 永久卡死在 prepare）
	type resolvedTarget struct {
		id     string
		name   string
		ver    string
		osName string
		source string
	}
	resolvedTargets := make([]resolvedTarget, 0, len(body.TargetSoftwareIDs))
	for _, tid := range body.TargetSoftwareIDs {
		var name, ver, osName, source string
		if h.db != nil {
			_ = h.db.QueryRow(`SELECT name, latest_version, os, source FROM tool_sync_catalog WHERE id = ? LIMIT 1`, tid).Scan(&name, &ver, &osName, &source)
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
		if !h.isSourceEnabled(source) {
			BadRequest(w, fmt.Sprintf("软件 [%s] 所属的数据源 (%s) 已在系统配置中心禁用，请先开启后再同步！", name, source))
			return
		}
		resolvedTargets = append(resolvedTargets, resolvedTarget{
			id:     tid,
			name:   name,
			ver:    ver,
			osName: osName,
			source: source,
		})
	}

	// 1. 在 API 入口处，0ms 瞬间在 GlobalProgress 挂号，并补齐软件名、系统与数据源元数据
	for _, rt := range resolvedTargets {
		tid := rt.id
		downloader.GlobalProgress.UnmarkCanceled(tid)
		if strings.HasPrefix(tid, "360soft.") {
			downloader.GlobalProgress.UnmarkCanceled(strings.TrimPrefix(tid, "360soft."))
		}
		if strings.HasPrefix(tid, "qqsoft.") {
			downloader.GlobalProgress.UnmarkCanceled(strings.TrimPrefix(tid, "qqsoft."))
		}

		downloader.GlobalProgress.Update(tid, &downloader.TaskProgress{
			SoftwareID:   tid,
			SoftwareName: rt.name,
			Version:      rt.ver,
			OS:           rt.osName,
			Arch:         "x64",
			Source:       rt.source,
			Stage:        "prepare",
			Percent:      0.0,
		})
	}

	// 使用独立的后台长周期上下文，彻底与单次短命的 HTTP 请求断开，避免 net/http 自动取消上下文导致下载被误杀
	bgCtx := context.Background()

	payload, err := h.scheduler.TriggerSync(bgCtx, "manual_api", body.TargetSoftwareIDs...)
	if err != nil {
		if err == scheduler.ErrSyncAlreadyRunning {
			BadRequest(w, "同步任务已在执行中，请等待本轮结束")
			return
		}
		ServerError(w, "failed to trigger sync: "+err.Error())
		return
	}

	SuccessMsg(w, "sync task triggered successfully", payload)
}


// GetStatus 查询调度器与同步状态
// 路由: GET /api/v1/admin/sync/status
func (h *SyncHandler) GetStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		BadRequest(w, "Method not allowed")
		return
	}

	if h.scheduler == nil {
		Success(w, map[string]interface{}{"is_running": false})
		return
	}

	Success(w, h.scheduler.GetStatus())
}

// GetProgress 获取当前所有下载任务实时进度与流式百分比
// 路由: GET /api/v1/admin/sync/progress
func (h *SyncHandler) GetProgress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		BadRequest(w, "Method not allowed")
		return
	}

	progressList := downloader.GlobalProgress.GetAll()
	Success(w, progressList)
}

// PauseSync 暂停指定软件下载
// 路由: POST /api/v1/admin/sync/pause
func (h *SyncHandler) PauseSync(w http.ResponseWriter, r *http.Request) {
	// 1. 仅允许 POST
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var body struct {
		SoftwareID string `json:"software_id"`
	}
	_ = DecodeJSON(w, r, &body)
	if body.SoftwareID == "" {
		BadRequest(w, "software_id is required")
		return
	}

	downloader.PauseDownload(body.SoftwareID)

	SuccessMsg(w, "任务已成功暂停", map[string]interface{}{
		"software_id": body.SoftwareID,
		"paused":      true,
	})
}

// ResumeSync 恢复已暂停或中断的软件下载
// 路由: POST /api/v1/admin/sync/resume
func (h *SyncHandler) ResumeSync(w http.ResponseWriter, r *http.Request) {
	// 1. 仅允许 POST
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var body struct {
		SoftwareID string `json:"software_id"`
	}
	_ = DecodeJSON(w, r, &body)
	if body.SoftwareID == "" {
		BadRequest(w, "software_id is required")
		return
	}

	// 1. 优先尝试内存直连续传 (0ms 极速响应，跳过上游解析往返)
	if downloader.ResumeDownload(body.SoftwareID) {
		SuccessMsg(w, "任务已瞬间恢复并在后台继续断点续传", map[string]interface{}{
			"software_id": body.SoftwareID,
			"resumed":     true,
			"direct":      true,
		})
		return
	}

	// 2. 若内存未命中缓存，原子预先提升状态并走常规调度器异步重新拉起（完整保留已有进度）
	var currentPct float64 = 0
	var dlBytes, totBytes int64
	if oldP, ok := downloader.GlobalProgress.Get(body.SoftwareID); ok && oldP != nil {
		currentPct = oldP.Percent
		dlBytes = oldP.DownloadedBytes
		totBytes = oldP.TotalBytes
	}
	downloader.GlobalProgress.Update(body.SoftwareID, &downloader.TaskProgress{
		SoftwareID:      body.SoftwareID,
		Stage:           "prepare",
		DownloadedBytes: dlBytes,
		TotalBytes:      totBytes,
		Percent:         currentPct,
	})

	bgCtx := context.Background()
	_, err := h.scheduler.TriggerSync(bgCtx, "manual_resume", body.SoftwareID)
	if err != nil {
		ServerError(w, "恢复任务失败: "+err.Error())
		return
	}

	SuccessMsg(w, "任务已恢复下载并在后台继续断点续传", map[string]interface{}{
		"software_id": body.SoftwareID,
		"resumed":     true,
	})
}

// CancelSync 取消软件下载并清除未完成的临时文件
// 路由: POST /api/v1/admin/sync/cancel
func (h *SyncHandler) CancelSync(w http.ResponseWriter, r *http.Request) {
	// 1. 仅允许 POST
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var body struct {
		SoftwareID string `json:"software_id"`
	}
	_ = DecodeJSON(w, r, &body)
	if body.SoftwareID == "" {
		BadRequest(w, "software_id is required")
		return
	}

	downloader.CancelDownload(body.SoftwareID)
	downloader.GlobalProgress.Clear(body.SoftwareID)

	SuccessMsg(w, "任务已成功取消并清理临时分片", map[string]interface{}{
		"software_id": body.SoftwareID,
		"canceled":    true,
	})
}

func (h *SyncHandler) isSourceEnabled(name string) bool {
	if h.cfg == nil {
		return true
	}
	h.cfg.RLock()
	defer h.cfg.RUnlock()
	switch strings.ToLower(name) {
	case "360_soft", "soft360", "360":
		return h.cfg.Sources.Soft360.Enabled
	case "qq_soft", "qq":
		return h.cfg.Sources.QQSoft.Enabled
	case "winget":
		return h.cfg.Sources.Winget.Enabled
	case "brew_cask", "brew":
		return h.cfg.Sources.BrewCask.Enabled
	case "custom":
		return h.cfg.Sources.Custom.Enabled
	default:
		return true
	}
}

// RefreshCatalog Web 后台触发全量、单源或多源自由组合大盘元数据同步
// 路由: POST /api/v1/admin/sync/catalog/refresh
func (h *SyncHandler) RefreshCatalog(w http.ResponseWriter, r *http.Request) {
	// 1. 仅允许 POST
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var req struct {
		Source  string   `json:"source"`
		Sources []string `json:"sources"`
	}
	_ = DecodeJSON(w, r, &req)

	var selectedSources []string
	if len(req.Sources) > 0 {
		for _, s := range req.Sources {
			s = strings.ToLower(strings.TrimSpace(s))
			if s != "" {
				selectedSources = append(selectedSources, s)
			}
		}
	} else if req.Source != "" {
		s := strings.ToLower(strings.TrimSpace(req.Source))
		if s != "" {
			selectedSources = append(selectedSources, s)
		}
	}

	if len(selectedSources) == 0 {
		selectedSources = []string{"all"}
	}

	// 检查是否包含 all 全选
	isAll := false
	for _, s := range selectedSources {
		if s == "all" {
			isAll = true
			break
		}
	}

	// 校验数据源启用状态
	var validSources []string
	if isAll {
		validSources = []string{"all"}
	} else {
		for _, s := range selectedSources {
			if h.isSourceEnabled(s) {
				validSources = append(validSources, s)
			}
		}
		if len(validSources) == 0 {
			BadRequest(w, "所选的数据源当前均处于禁用状态，请先在「系统配置中心」开启后再同步！")
			return
		}
	}

	// 格式化展示标签
	var displayNames []string
	if isAll {
		displayNames = append(displayNames, "全量已开启源")
	} else {
		for _, s := range validSources {
			switch s {
			case "360", "360_soft", "soft360":
				displayNames = append(displayNames, "360软件宝库")
			case "qq", "qq_soft":
				displayNames = append(displayNames, "腾讯软件中心")
			case "winget":
				displayNames = append(displayNames, "Winget微软源")
			case "brew", "brew_cask":
				displayNames = append(displayNames, "Homebrew Cask")
			default:
				displayNames = append(displayNames, s)
			}
		}
	}
	sourceDesc := strings.Join(displayNames, " + ")

	if !h.tracker.Start(sourceDesc) {
		BadRequest(w, "大盘元数据同步任务正在后台运行中，请等待其完成...")
		return
	}

	go func(targets []string, isAllSources bool, title string) {
		defer h.tracker.Finish()
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[CatalogSync] Panic recovered in background task: %v\n%s", r, debug.Stack())
				h.tracker.Log("❌ 大盘同步任务遇到未捕获异常并已自动拦截恢复: %v", r)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()

		h.tracker.Log("🚀 正在启动大盘元数据同步任务 (目标源: %s)...", title)
		startTime := time.Now()
		var beforeCount int
		if h.db != nil {
			_ = h.db.QueryRow("SELECT COUNT(*) FROM tool_sync_catalog").Scan(&beforeCount)
		}

		attemptedSources := 0
		failedSources := 0
		var errMsgs []string

		for _, f := range h.fetchers {
			name := f.Name()
			if !h.isSourceEnabled(name) {
				if isAllSources {
					h.tracker.Log("⏭️ 数据源 [%s] 已在系统设置中禁用 (Enabled=false)，跳过本次采集.", name)
				}
				continue
			}

			shouldRun := false
			if isAllSources {
				shouldRun = true
			} else {
				for _, t := range targets {
					if (t == "360" || t == "360_soft" || t == "soft360") && (name == "360_soft" || name == "soft360") {
						shouldRun = true
						break
					} else if (t == "qq" || t == "qq_soft") && (name == "qq_soft") {
						shouldRun = true
						break
					} else if t == "winget" && (name == "winget") {
						shouldRun = true
						break
					} else if (t == "brew" || t == "brew_cask") && (name == "brew_cask") {
						shouldRun = true
						break
					} else if t == name {
						shouldRun = true
						break
					}
				}
			}

			if !shouldRun {
				continue
			}

			attemptedSources++
			h.tracker.Log("⏳ 正在采集并同步数据源 [%s] 的全量软件目录...", name)
			fStart := time.Now()
			if err := f.SyncCatalog(ctx); err != nil {
				failedSources++
				errMsgs = append(errMsgs, fmt.Sprintf("[%s] %v", name, err))
				h.tracker.Log("❌ 数据源 [%s] 同步异常: %v", name, err)
			} else {
				h.tracker.Log("✅ 数据源 [%s] 大盘元数据同步完成，耗时 %v.", name, time.Since(fStart).Round(time.Millisecond))
			}
		}

		totalDuration := time.Since(startTime)
		if h.syncSvc != nil {
			if ftsErr := h.syncSvc.RebuildCatalogFTSIndex(); ftsErr != nil {
				log.Printf("[CatalogSync] Failed to rebuild FTS index: %v", ftsErr)
			} else {
				h.tracker.Log("🔍 已极速重建 FTS5 全文检索索引，搜索数据 100%% 保持同步无重复！")
			}
		}

		finalStatus := "success"
		if failedSources > 0 {
			if attemptedSources > 0 && failedSources >= attemptedSources {
				finalStatus = "failed"
			} else {
				finalStatus = "partial"
			}
			h.tracker.Log("⚠️ 大盘元数据同步结束（存在 %d/%d 个源异常），总耗时 %v", failedSources, attemptedSources, totalDuration.Round(time.Millisecond))
		} else {
			h.tracker.Log("🎉 所选大盘元数据同步全部执行完毕，总耗时 %v！", totalDuration.Round(time.Millisecond))
		}

		// 持久化记录到 SQLite 历史审计表（如实记录最终状态、错误详情与当次更新/存量计数）
		if h.db != nil {
			var afterCount int
			_ = h.db.QueryRow("SELECT COUNT(*) FROM tool_sync_catalog").Scan(&afterCount)
			collected := afterCount - beforeCount
			if collected <= 0 {
				// 存量覆盖刷新时统计本次目标源的目录总条目数
				var updatedRecently int
				_ = h.db.QueryRow("SELECT COUNT(*) FROM tool_sync_catalog WHERE update_time >= ?", startTime.UTC().Format("2006-01-02 15:04:05")).Scan(&updatedRecently)
				if updatedRecently > 0 {
					collected = updatedRecently
				} else {
					collected = afterCount
				}
			}

			_, _, logs := h.tracker.GetState()
			detailLogs := strings.Join(logs, "\n")
			batchID := fmt.Sprintf("cat-%s", startTime.Format("20060102150405"))
			errSummary := strings.Join(errMsgs, "; ")

			_, insertErr := h.db.Exec(`
				INSERT INTO tool_catalog_sync_log (
					batch_id, source, status, collected_count, duration_ms, detail_logs, error_msg, created_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			`, batchID, title, finalStatus, collected, totalDuration.Milliseconds(), detailLogs, errSummary, startTime.Format("2006-01-02 15:04:05"))
			if insertErr != nil {
				log.Printf("[CatalogSync] Failed to persist sync log: %v", insertErr)
			}
		}
	}(validSources, isAll, sourceDesc)

	SuccessMsg(w, fmt.Sprintf("大盘元数据同步任务已在后台启动 (目标源: %s)", sourceDesc), map[string]interface{}{
		"target_source": sourceDesc,
		"status":        "running",
	})
}

// ClearCatalogLogs 清空大盘实时控制台日志
// 路由: POST /api/v1/admin/sync/catalog/clear
func (h *SyncHandler) ClearCatalogLogs(w http.ResponseWriter, r *http.Request) {
	// 1. 仅允许 POST
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}
	h.tracker.Clear()
	SuccessMsg(w, "控制台日志已清空", nil)
}

// GetCatalogLogs 获取当前正在执行或最近一次的大盘同步实时日志
// 路由: GET /api/v1/admin/sync/catalog/logs
func (h *SyncHandler) GetCatalogLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		BadRequest(w, "Method not allowed")
		return
	}

	isRunning, currentSource, logs := h.tracker.GetState()
	Success(w, map[string]interface{}{
		"is_running":     isRunning,
		"current_source": currentSource,
		"logs":           logs,
	})
}

// GetCatalogHistory 获取大盘采集历史审计分页列表
// 路由: GET /api/v1/admin/sync/catalog/history
func (h *SyncHandler) GetCatalogHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		BadRequest(w, "Method not allowed")
		return
	}

	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page <= 0 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 10
	}
	offset := (page - 1) * pageSize

	var total int
	if h.db != nil {
		_ = h.db.QueryRow("SELECT COUNT(*) FROM tool_catalog_sync_log").Scan(&total)
	}

	var list []map[string]interface{}
	if h.db != nil {
		rows, err := h.db.Query(`
			SELECT id, batch_id, source, status, collected_count, duration_ms, error_msg, created_at
			FROM tool_catalog_sync_log
			ORDER BY id DESC
			LIMIT ? OFFSET ?
		`, pageSize, offset)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id int64
				var batchID, source, status, errorMsg, createdAt string
				var count int
				var durationMs int64

				if err := rows.Scan(&id, &batchID, &source, &status, &count, &durationMs, &errorMsg, &createdAt); err == nil {
					list = append(list, map[string]interface{}{
						"id":              id,
						"batch_id":        batchID,
						"source":          source,
						"status":          status,
						"collected_count": count,
						"duration_ms":     durationMs,
						"error_msg":       errorMsg,
						"created_at":      createdAt,
					})
				}
			}
		}
	}

	Success(w, map[string]interface{}{
		"items":     list,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// GetCatalogHistoryDetail 获取某次历史大盘采集的完整流水日志
// 路由: GET /api/v1/admin/sync/catalog/history/detail?id=xxx
func (h *SyncHandler) GetCatalogHistoryDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		BadRequest(w, "Method not allowed")
		return
	}

	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if id <= 0 {
		BadRequest(w, "invalid id")
		return
	}

	if h.db == nil {
		BadRequest(w, "db unavailable")
		return
	}

	var batchID, source, status, detailLogs, errorMsg, createdAt string
	var count int
	var durationMs int64

	err := h.db.QueryRow(`
		SELECT batch_id, source, status, collected_count, duration_ms, detail_logs, error_msg, created_at
		FROM tool_catalog_sync_log
		WHERE id = ?
	`, id).Scan(&batchID, &source, &status, &count, &durationMs, &detailLogs, &errorMsg, &createdAt)
	if err != nil {
		BadRequest(w, "record not found")
		return
	}

	Success(w, map[string]interface{}{
		"id":              id,
		"batch_id":        batchID,
		"source":          source,
		"status":          status,
		"collected_count": count,
		"duration_ms":     durationMs,
		"detail_logs":     detailLogs,
		"error_msg":       errorMsg,
		"created_at":      createdAt,
	})
}



