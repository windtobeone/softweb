package handler

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"softweb/internal/model"
	"softweb/internal/service"
)

type SoftwareHandler struct {
	softwareService *service.SoftwareService
	storageService  *service.StorageService
}

func NewSoftwareHandler(sw *service.SoftwareService, st *service.StorageService) *SoftwareHandler {
	return &SoftwareHandler{
		softwareService: sw,
		storageService:  st,
	}
}

func (h *SoftwareHandler) ListPublic(w http.ResponseWriter, r *http.Request) {
	keyword := r.URL.Query().Get("keyword")
	catIDStr := r.URL.Query().Get("category_id")
	catID, _ := strconv.ParseInt(catIDStr, 10, 64)

	list, err := h.softwareService.List(keyword, catID, true)
	if err != nil {
		ServerError(w, err.Error())
		return
	}
	Success(w, list)
}

func (h *SoftwareHandler) ListAdmin(w http.ResponseWriter, r *http.Request) {
	keyword := r.URL.Query().Get("keyword")
	catIDStr := r.URL.Query().Get("category_id")
	catID, _ := strconv.ParseInt(catIDStr, 10, 64)

	list, err := h.softwareService.List(keyword, catID, false)
	if err != nil {
		ServerError(w, err.Error())
		return
	}
	Success(w, list)
}

func (h *SoftwareHandler) DetailPublic(w http.ResponseWriter, r *http.Request) {
	idStr := r.URL.Query().Get("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		BadRequest(w, "缺少有效软件ID")
		return
	}

	detail, err := h.softwareService.GetByID(id, true) // only active packages
	if err != nil {
		NotFound(w, err.Error())
		return
	}
	// 脱敏服务端内部存储路径，禁止向匿名门户暴露磁盘结构
	if detail != nil {
		for _, pkg := range detail.Packages {
			if pkg != nil {
				pkg.LocalFilePath = ""
			}
		}
	}
	Success(w, detail)
}

func (h *SoftwareHandler) DetailAdmin(w http.ResponseWriter, r *http.Request) {
	idStr := r.URL.Query().Get("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		BadRequest(w, "缺少有效软件ID")
		return
	}

	detail, err := h.softwareService.GetByID(id, false) // all packages including beta & deprecated
	if err != nil {
		NotFound(w, err.Error())
		return
	}
	Success(w, detail)
}

func (h *SoftwareHandler) Create(w http.ResponseWriter, r *http.Request) {
	var sw model.Software
	if err := DecodeJSON(w, r, &sw); err != nil {
		BadRequest(w, "无效的请求参数")
		return
	}
	if sw.Name == "" || sw.CategoryID <= 0 {
		BadRequest(w, "软件名称与所属分类不能为空")
		return
	}
	if sw.Status == 0 {
		sw.Status = 1
	}

	created, err := h.softwareService.Create(&sw)
	if err != nil {
		ServerError(w, err.Error())
		return
	}
	if created != nil && (strings.TrimSpace(created.Icon) == "" || strings.HasPrefix(strings.TrimSpace(created.Icon), "http://") || strings.HasPrefix(strings.TrimSpace(created.Icon), "https://")) {
		go h.softwareService.EnsureSoftwareIcon(context.Background(), created.ID)
	}
	SuccessMsg(w, "软件创建成功", created)
}

func (h *SoftwareHandler) Update(w http.ResponseWriter, r *http.Request) {
	var sw model.Software
	if err := DecodeJSON(w, r, &sw); err != nil {
		BadRequest(w, "无效的请求参数")
		return
	}
	if sw.ID <= 0 || sw.Name == "" || sw.CategoryID <= 0 {
		BadRequest(w, "参数不完整")
		return
	}

	if err := h.softwareService.Update(&sw); err != nil {
		ServerError(w, err.Error())
		return
	}
	if strings.TrimSpace(sw.Icon) == "" || strings.HasPrefix(strings.TrimSpace(sw.Icon), "http://") || strings.HasPrefix(strings.TrimSpace(sw.Icon), "https://") {
		go h.softwareService.EnsureSoftwareIcon(context.Background(), sw.ID)
	}
	SuccessMsg(w, "软件更新成功", nil)
}

func (h *SoftwareHandler) Delete(w http.ResponseWriter, r *http.Request) {
	idStr := r.URL.Query().Get("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		BadRequest(w, "无效的软件ID")
		return
	}

	deleteFiles := r.URL.Query().Get("delete_files") == "true" || r.URL.Query().Get("delete_files") == "1"

	if err := h.softwareService.Delete(id, deleteFiles); err != nil {
		ServerError(w, err.Error())
		return
	}
	SuccessMsg(w, "软件删除成功", nil)
}

func (h *SoftwareHandler) UploadIcon(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}
	// Hard cap request body to 4MB before parsing multipart payload
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		BadRequest(w, "解析图标文件失败或文件超过大小上限: "+err.Error())
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	file, header, err := r.FormFile("icon")
	if err != nil {
		BadRequest(w, "未检测到上传的图标文件 (字段名: icon)")
		return
	}
	_ = file.Close()

	iconURL, err := h.storageService.SaveUploadedIcon(header)
	if err != nil {
		BadRequest(w, err.Error())
		return
	}

	SuccessMsg(w, "图标上传成功", map[string]string{
		"url": iconURL,
	})
}

func (h *SoftwareHandler) RefreshMissingIcons(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	updated, failed := h.softwareService.BackfillMissingIcons(r.Context())
	SuccessMsg(w, fmt.Sprintf("图标补全执行完毕：成功本地化 %d 款，暂未命中 %d 款", updated, failed), map[string]int{
		"updated": updated,
		"failed":  failed,
	})
}

func (h *SoftwareHandler) CleanupEmpty(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		MethodNotAllowed(w, "POST, DELETE")
		return
	}

	result, err := h.softwareService.CleanupEmptySoftwares()
	if err != nil {
		ServerError(w, "清理失败: "+err.Error())
		return
	}

	msg := fmt.Sprintf("清理完成：成功移除 %d 个失效缺失版本包，清理 %d 个无可用包的空壳软件", result.DeletedPackages, result.DeletedSoftwares)
	SuccessMsg(w, msg, result)
}

func (h *SoftwareHandler) Merge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var req struct {
		SourceID int64 `json:"source_id"`
		TargetID int64 `json:"target_id"`
	}
	if err := DecodeJSON(w, r, &req); err != nil {
		BadRequest(w, "无效的合并请求参数: "+err.Error())
		return
	}
	if req.SourceID <= 0 || req.TargetID <= 0 || req.SourceID == req.TargetID {
		BadRequest(w, "请选择两个不同的有效软件进行合并")
		return
	}

	if err := h.softwareService.MergeSoftware(req.SourceID, req.TargetID); err != nil {
		ServerError(w, "合并失败: "+err.Error())
		return
	}
	SuccessMsg(w, "软件合并成功，已迁移版本包与累计下载量并刷新最新版本", nil)
}
