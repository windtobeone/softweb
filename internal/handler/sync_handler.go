package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"softweb/internal/config"
	"softweb/internal/downloader"
	"softweb/internal/scheduler"
	"softweb/internal/service"
)


type SyncHandler struct {
	cfg       *config.Config
	syncSvc   *service.SyncService
	scheduler *scheduler.Scheduler
}

func NewSyncHandler(cfg *config.Config, syncSvc *service.SyncService, scheduler *scheduler.Scheduler) *SyncHandler {
	return &SyncHandler{
		cfg:       cfg,
		syncSvc:   syncSvc,
		scheduler: scheduler,
	}
}

// IngestPackage 处理 soft-sync 发送的实时入库 Webhook 请求
// 路由: POST /api/v1/internal/package/ingest
func (h *SyncHandler) IngestPackage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		BadRequest(w, "Method not allowed")
		return
	}

	// 1. 鉴权：校验 X-Internal-Secret 请求头
	clientSecret := strings.TrimSpace(r.Header.Get("X-Internal-Secret"))
	configuredSecret := strings.TrimSpace(h.cfg.Webhook.InternalSecret)
	if configuredSecret != "" && clientSecret != configuredSecret {
		Unauthorized(w, "invalid or missing X-Internal-Secret token")
		return
	}

	// 2. 解析 Payload
	var req service.IngestPackageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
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
		BadRequest(w, "Method not allowed")
		return
	}

	var body struct {
		SoftwareID   string `json:"software_id"`
		CategoryID   int64  `json:"category_id"`
		KeepVersions int    `json:"keep_versions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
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
		BadRequest(w, "Method not allowed")
		return
	}

	var body struct {
		SoftwareID string `json:"software_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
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
	if r.Method != http.MethodPost {
		BadRequest(w, "Method not allowed")
		return
	}

	if h.scheduler == nil {
		ServerError(w, "scheduler is not initialized")
		return
	}

	var body struct {
		TargetSoftwareIDs []string `json:"target_software_ids"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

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

