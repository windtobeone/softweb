package handler

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/downloader"
	"softweb/internal/fetcher"
	"softweb/internal/scheduler"
	"softweb/internal/service"
)

type SyncHandler struct {
	cfg        *config.Config
	syncSvc    *service.SyncService
	catalogSvc *service.CatalogSyncService
	scheduler  *scheduler.Scheduler
}

func NewSyncHandler(cfg *config.Config, db *database.DB, syncSvc *service.SyncService, scheduler *scheduler.Scheduler, fetchers ...fetcher.Fetcher) *SyncHandler {
	sources := make([]service.CatalogSource, 0, len(fetchers))
	for _, f := range fetchers {
		if f != nil {
			sources = append(sources, f)
		}
	}
	catalogSvc := service.NewCatalogSyncService(cfg, db, syncSvc, sources)
	fetcher.SetGlobalLogFunc(catalogSvc.Tracker().Log)
	return &SyncHandler{
		cfg:        cfg,
		syncSvc:    syncSvc,
		catalogSvc: catalogSvc,
		scheduler:  scheduler,
	}
}

// IngestPackage 处理内部入库 Webhook 请求
// 路由: POST /api/v1/internal/package/ingest
func (h *SyncHandler) IngestPackage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	clientSecret := strings.TrimSpace(r.Header.Get("X-Internal-Secret"))
	h.cfg.RLock()
	configuredSecret := strings.TrimSpace(h.cfg.Webhook.InternalSecret)
	h.cfg.RUnlock()
	if configuredSecret == "" || subtle.ConstantTimeCompare([]byte(clientSecret), []byte(configuredSecret)) != 1 {
		Unauthorized(w, "invalid or missing X-Internal-Secret token")
		return
	}

	var req service.IngestPackageRequest
	if err := DecodeJSON(w, r, &req); err != nil {
		BadRequest(w, "invalid json payload: "+err.Error())
		return
	}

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
		MethodNotAllowed(w, http.MethodGet)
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
		MethodNotAllowed(w, http.MethodGet)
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

	resolvedTargets, err := h.catalogSvc.ResolveManualTargets(body.TargetSoftwareIDs)
	if err != nil {
		BadRequest(w, err.Error())
		return
	}

	// 在 API 入口处 0ms 瞬间挂号进度，并补齐软件名、系统与数据源元数据
	for _, rt := range resolvedTargets {
		tid := rt.ID
		downloader.GlobalProgress.UnmarkCanceled(tid)
		if strings.HasPrefix(tid, "360soft.") {
			downloader.GlobalProgress.UnmarkCanceled(strings.TrimPrefix(tid, "360soft."))
		}
		if strings.HasPrefix(tid, "qqsoft.") {
			downloader.GlobalProgress.UnmarkCanceled(strings.TrimPrefix(tid, "qqsoft."))
		}

		downloader.GlobalProgress.Update(tid, &downloader.TaskProgress{
			SoftwareID:   tid,
			SoftwareName: rt.Name,
			Version:      rt.Ver,
			OS:           rt.OSName,
			Arch:         "x64",
			Source:       rt.Source,
			Stage:        "prepare",
			Percent:      0.0,
		})
	}

	payload, err := h.scheduler.TriggerSync(context.Background(), "manual_api", body.TargetSoftwareIDs...)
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
		MethodNotAllowed(w, http.MethodGet)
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
		MethodNotAllowed(w, http.MethodGet)
		return
	}

	Success(w, downloader.GlobalProgress.GetAll())
}

// PauseSync 暂停指定软件下载
// 路由: POST /api/v1/admin/sync/pause
func (h *SyncHandler) PauseSync(w http.ResponseWriter, r *http.Request) {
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

	if downloader.ResumeDownload(body.SoftwareID) {
		SuccessMsg(w, "任务已瞬间恢复并在后台继续断点续传", map[string]interface{}{
			"software_id": body.SoftwareID,
			"resumed":     true,
			"direct":      true,
		})
		return
	}

	var currentPct float64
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

	if _, err := h.scheduler.TriggerSync(context.Background(), "manual_resume", body.SoftwareID); err != nil {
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

// RefreshCatalog Web 后台触发全量、单源或多源自由组合大盘元数据同步
// 路由: POST /api/v1/admin/sync/catalog/refresh
func (h *SyncHandler) RefreshCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var req struct {
		Source  string   `json:"source"`
		Sources []string `json:"sources"`
	}
	_ = DecodeJSON(w, r, &req)

	rawSources := req.Sources
	if len(rawSources) == 0 && req.Source != "" {
		rawSources = []string{req.Source}
	}

	sourceDesc, err := h.catalogSvc.StartRefresh(rawSources)
	if err != nil {
		BadRequest(w, err.Error())
		return
	}

	SuccessMsg(w, fmt.Sprintf("大盘元数据同步任务已在后台启动 (目标源: %s)", sourceDesc), map[string]interface{}{
		"target_source": sourceDesc,
		"status":        "running",
	})
}

// ClearCatalogLogs 清空大盘实时控制台日志
// 路由: POST /api/v1/admin/sync/catalog/clear
func (h *SyncHandler) ClearCatalogLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}
	h.catalogSvc.Tracker().Clear()
	SuccessMsg(w, "控制台日志已清空", nil)
}

// GetCatalogLogs 获取当前正在执行或最近一次的大盘同步实时日志
// 路由: GET /api/v1/admin/sync/catalog/logs
func (h *SyncHandler) GetCatalogLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		MethodNotAllowed(w, http.MethodGet)
		return
	}

	isRunning, currentSource, logs := h.catalogSvc.Tracker().GetState()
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
		MethodNotAllowed(w, http.MethodGet)
		return
	}

	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	page, pageSize = normalizePagination(page, pageSize, 10)

	items, total, err := h.catalogSvc.GetHistory(page, pageSize)
	if err != nil {
		ServerError(w, "获取大盘采集历史失败: "+err.Error())
		return
	}

	Success(w, map[string]interface{}{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// GetCatalogHistoryDetail 获取某次历史大盘采集的完整流水日志
// 路由: GET /api/v1/admin/sync/catalog/history/detail?id=xxx
func (h *SyncHandler) GetCatalogHistoryDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		MethodNotAllowed(w, http.MethodGet)
		return
	}

	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if id <= 0 {
		BadRequest(w, "invalid id")
		return
	}

	detail, err := h.catalogSvc.GetHistoryDetail(id)
	if err != nil {
		NotFound(w, "record not found")
		return
	}

	Success(w, detail)
}
