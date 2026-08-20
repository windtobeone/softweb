package handler

import (
	"encoding/json"
	"net/http"
	"strconv"

	"softweb/internal/service"
)

type CategoryHandler struct {
	service *service.CategoryService
}

func NewCategoryHandler(service *service.CategoryService) *CategoryHandler {
	return &CategoryHandler{service: service}
}

func (h *CategoryHandler) ListPublic(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.List(true) // only active
	if err != nil {
		ServerError(w, err.Error())
		return
	}
	Success(w, list)
}

func (h *CategoryHandler) ListAdmin(w http.ResponseWriter, r *http.Request) {
	list, err := h.service.List(false) // all
	if err != nil {
		ServerError(w, err.Error())
		return
	}
	Success(w, list)
}

type CreateCategoryReq struct {
	Name   string `json:"name"`
	Sort   int    `json:"sort"`
	Status int    `json:"status"`
}

func (h *CategoryHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req CreateCategoryReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		BadRequest(w, "无效的请求参数")
		return
	}
	if req.Name == "" {
		BadRequest(w, "分类名称不能为空")
		return
	}
	if req.Status == 0 {
		req.Status = 1
	}

	created, err := h.service.Create(req.Name, req.Sort, req.Status)
	if err != nil {
		ServerError(w, err.Error())
		return
	}
	SuccessMsg(w, "分类创建成功", created)
}

type UpdateCategoryReq struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Sort   int    `json:"sort"`
	Status int    `json:"status"`
}

func (h *CategoryHandler) Update(w http.ResponseWriter, r *http.Request) {
	var req UpdateCategoryReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		BadRequest(w, "无效的请求参数")
		return
	}
	if req.ID <= 0 || req.Name == "" {
		BadRequest(w, "分类ID与名称不能为空")
		return
	}

	if err := h.service.Update(req.ID, req.Name, req.Sort, req.Status); err != nil {
		ServerError(w, err.Error())
		return
	}
	SuccessMsg(w, "分类修改成功", nil)
}

func (h *CategoryHandler) Delete(w http.ResponseWriter, r *http.Request) {
	idStr := r.URL.Query().Get("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		BadRequest(w, "无效的分类ID")
		return
	}

	if err := h.service.Delete(id); err != nil {
		BadRequest(w, err.Error())
		return
	}
	SuccessMsg(w, "分类删除成功", nil)
}
