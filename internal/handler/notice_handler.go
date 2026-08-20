package handler

import (
	"encoding/json"
	"net/http"
	"strconv"

	"softweb/internal/service"
)

type NoticeHandler struct {
	service *service.NoticeService
}

func NewNoticeHandler(service *service.NoticeService) *NoticeHandler {
	return &NoticeHandler{service: service}
}

func (h *NoticeHandler) ListPublic(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.List(true)
	if err != nil {
		ServerError(w, err.Error())
		return
	}
	Success(w, list)
}

func (h *NoticeHandler) ListAdmin(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.List(false)
	if err != nil {
		ServerError(w, err.Error())
		return
	}
	Success(w, list)
}

type CreateNoticeReq struct {
	Content string `json:"content"`
	Status  int    `json:"status"`
}

func (h *NoticeHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req CreateNoticeReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		BadRequest(w, "无效的请求参数")
		return
	}
	if req.Content == "" {
		BadRequest(w, "公告内容不能为空")
		return
	}
	if req.Status == 0 {
		req.Status = 1
	}

	created, err := h.service.Create(req.Content, req.Status)
	if err != nil {
		ServerError(w, err.Error())
		return
	}
	SuccessMsg(w, "公告发布成功", created)
}

type UpdateNoticeReq struct {
	ID      int64  `json:"id"`
	Content string `json:"content"`
	Status  int    `json:"status"`
}

func (h *NoticeHandler) Update(w http.ResponseWriter, r *http.Request) {
	var req UpdateNoticeReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		BadRequest(w, "无效的请求参数")
		return
	}
	if req.ID <= 0 || req.Content == "" {
		BadRequest(w, "参数不完整")
		return
	}

	if err := h.service.Update(req.ID, req.Content, req.Status); err != nil {
		ServerError(w, err.Error())
		return
	}
	SuccessMsg(w, "公告更新成功", nil)
}

func (h *NoticeHandler) Delete(w http.ResponseWriter, r *http.Request) {
	idStr := r.URL.Query().Get("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		BadRequest(w, "无效的公告ID")
		return
	}

	if err := h.service.Delete(id); err != nil {
		ServerError(w, err.Error())
		return
	}
	SuccessMsg(w, "公告删除成功", nil)
}
