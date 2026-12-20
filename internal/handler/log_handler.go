package handler

import (
	"net/http"
	"strconv"

	"softweb/internal/service"
)

type LogHandler struct {
	logSvc *service.LogService
}

func NewLogHandler(logSvc *service.LogService) *LogHandler {
	return &LogHandler{
		logSvc: logSvc,
	}
}

func normalizePagination(page, pageSize, defaultSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = defaultSize
	}
	return page, pageSize
}

// ListDownloadLogs 获取用户下载审计日志
// GET /api/v1/admin/logs/download?keyword=...&page=1&page_size=20
func (h *LogHandler) ListDownloadLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		MethodNotAllowed(w, http.MethodGet)
		return
	}

	keyword := r.URL.Query().Get("keyword")
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	page, pageSize = normalizePagination(page, pageSize, 20)

	list, total, stats, err := h.logSvc.GetDownloadLogs(keyword, page, pageSize)
	if err != nil {
		ServerError(w, "获取下载日志失败: "+err.Error())
		return
	}

	Success(w, map[string]interface{}{
		"list":      list,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
		"stats":     stats,
	})
}

// ListSyncLogs 获取同步与调度执行日志
// GET /api/v1/admin/logs/sync?keyword=...&status=ALL&page=1&page_size=20
func (h *LogHandler) ListSyncLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		MethodNotAllowed(w, http.MethodGet)
		return
	}

	keyword := r.URL.Query().Get("keyword")
	status := r.URL.Query().Get("status")
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	page, pageSize = normalizePagination(page, pageSize, 20)

	list, total, stats, err := h.logSvc.GetSyncLogs(keyword, status, page, pageSize)
	if err != nil {
		ServerError(w, "获取同步日志失败: "+err.Error())
		return
	}

	Success(w, map[string]interface{}{
		"list":      list,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
		"stats":     stats,
	})
}

// ClearDownloadLogs 清理指定天数前的下载审计日志
// POST /api/v1/admin/logs/download/clear
func (h *LogHandler) ClearDownloadLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var req struct {
		KeepDays int `json:"keep_days"`
	}
	_ = DecodeJSON(w, r, &req)

	if err := h.logSvc.ClearDownloadLogs(req.KeepDays); err != nil {
		ServerError(w, "清理下载日志失败: "+err.Error())
		return
	}

	SuccessMsg(w, "下载日志清理成功", nil)
}

// ClearSyncLogs 清理指定天数前或所有同步调度执行日志
// POST /api/v1/admin/logs/sync/clear
func (h *LogHandler) ClearSyncLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var req struct {
		KeepDays int `json:"keep_days"`
	}
	_ = DecodeJSON(w, r, &req)

	if err := h.logSvc.ClearSyncLogs(req.KeepDays); err != nil {
		ServerError(w, "清理同步调度日志失败: "+err.Error())
		return
	}

	SuccessMsg(w, "同步调度日志清理成功", nil)
}

// TestNotification 发送测试告警通知
// POST /api/v1/admin/notify/test
func (h *LogHandler) TestNotification(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var req struct {
		Channel string `json:"channel"`
	}
	_ = DecodeJSON(w, r, &req)
	if req.Channel == "" {
		req.Channel = "所有已配置通道"
	}

	summary, err := h.logSvc.TestNotification(req.Channel)
	if err != nil {
		BadRequest(w, "测试通知发送失败: "+err.Error())
		return
	}

	SuccessMsg(w, summary, nil)
}
