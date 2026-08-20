package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"softweb/internal/config"
	"softweb/internal/middleware"
	"softweb/internal/model"
	"softweb/internal/service"
)

type PackageHandler struct {
	cfg            *config.Config
	packageService *service.PackageService
	storageService *service.StorageService
	ipFilter       *middleware.IPFilter
}

func NewPackageHandler(
	cfg *config.Config,
	ps *service.PackageService,
	st *service.StorageService,
	ip *middleware.IPFilter,
) *PackageHandler {
	return &PackageHandler{
		cfg:            cfg,
		packageService: ps,
		storageService: st,
		ipFilter:       ip,
	}
}

// Download handles high performance streaming downloads with HTTP Range support
func (h *PackageHandler) Download(w http.ResponseWriter, r *http.Request) {
	pkgIDStr := r.URL.Query().Get("package_id")
	if pkgIDStr == "" {
		pkgIDStr = r.URL.Query().Get("id")
	}
	pkgID, err := strconv.ParseInt(pkgIDStr, 10, 64)
	if err != nil || pkgID <= 0 {
		BadRequest(w, "缺少有效版本包ID")
		return
	}

	pkg, err := h.packageService.GetByID(pkgID)
	if err != nil {
		NotFound(w, "版本包不存在")
		return
	}

	// Resolve local file path
	absPath := h.storageService.ResolveAbsolutePath(pkg.LocalFilePath)
	fileInfo, err := os.Stat(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			_, _ = h.packageService.CheckSingleFile(pkgID)
			JSONResponse(w, http.StatusNotFound, 404, "文件在服务器本地缺失或已被移动", nil)
			return
		}
		ServerError(w, "读取文件失败: "+err.Error())
		return
	}

	file, err := os.Open(absPath)
	if err != nil {
		ServerError(w, "无法打开本地文件: "+err.Error())
		return
	}
	defer file.Close()

	// Record download statistics asynchronously
	clientIP := h.ipFilter.GetClientIP(r)
	userAgent := r.UserAgent()
	h.packageService.RecordDownload(pkg.ID, pkg.SoftwareID, clientIP, userAgent)

	// Set headers for download
	downloadFileName := pkg.LocalFileName
	if pkg.SoftwareName != "" {
		ext := ""
		if dotIdx := strings.LastIndex(pkg.LocalFileName, "."); dotIdx != -1 {
			ext = pkg.LocalFileName[dotIdx:]
		}
		downloadFileName = fmt.Sprintf("%s_%s_%s_%s%s", pkg.SoftwareName, pkg.Version, pkg.OS, pkg.Arch, ext)
	}

	encodedFileName := url.QueryEscape(downloadFileName)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"; filename*=UTF-8''%s", encodedFileName, encodedFileName))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("X-Content-SHA256", pkg.SHA256)

	// ServeContent handles Range headers (resumable downloads, multi-thread downloaders) natively
	http.ServeContent(w, r, downloadFileName, fileInfo.ModTime(), file)
}

// Upload handles streaming file upload and package creation
func (h *PackageHandler) Upload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		BadRequest(w, "Method not allowed")
		return
	}

	maxUploadBytes := h.cfg.Storage.MaxUploadSizeMB * 1024 * 1024
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)

	// 32MB in-memory buffer, rest streamed to temporary files on disk
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		BadRequest(w, "解析上传文件失败或文件超过大小限制: "+err.Error())
		return
	}

	softwareIDStr := r.FormValue("software_id")
	softwareID, err := strconv.ParseInt(softwareIDStr, 10, 64)
	if err != nil || softwareID <= 0 {
		BadRequest(w, "软件ID不能为空且必须为正整数")
		return
	}

	version := strings.TrimSpace(r.FormValue("version"))
	if version == "" {
		BadRequest(w, "版本号不能为空")
		return
	}

	osName := strings.TrimSpace(r.FormValue("os"))
	if osName == "" {
		osName = "Windows"
	}

	arch := strings.TrimSpace(r.FormValue("arch"))
	if arch == "" {
		arch = "x64"
	}

	tagTypeStr := r.FormValue("tag_type")
	tagType, _ := strconv.Atoi(tagTypeStr)
	if tagType <= 0 {
		tagType = 1 // Default stable
	}

	changelog := r.FormValue("changelog")
	publishTime := r.FormValue("publish_time")

	file, header, err := r.FormFile("file")
	if err != nil {
		BadRequest(w, "缺少上传的安装包文件 (表单字段: file)")
		return
	}
	_ = file.Close()

	createdPkg, err := h.packageService.UploadAndCreate(
		header, softwareID, version, osName, arch, tagType, changelog, publishTime,
	)
	if err != nil {
		ServerError(w, err.Error())
		return
	}

	SuccessMsg(w, "安装包上传并入库成功", createdPkg)
}

// List packages
func (h *PackageHandler) List(w http.ResponseWriter, r *http.Request) {
	swIDStr := r.URL.Query().Get("software_id")
	swID, _ := strconv.ParseInt(swIDStr, 10, 64)

	list, err := h.packageService.List(swID)
	if err != nil {
		ServerError(w, err.Error())
		return
	}
	Success(w, list)
}

// CheckFile checks local file integrity
func (h *PackageHandler) CheckFile(w http.ResponseWriter, r *http.Request) {
	pkgIDStr := r.URL.Query().Get("id")
	if pkgIDStr != "" {
		pkgID, err := strconv.ParseInt(pkgIDStr, 10, 64)
		if err == nil && pkgID > 0 {
			status, err := h.packageService.CheckSingleFile(pkgID)
			if err != nil {
				ServerError(w, "文件校验出错: "+err.Error())
				return
			}
			statusText := "正常"
			if status == 2 {
				statusText = "物理文件缺失"
			} else if status == 3 {
				statusText = "文件哈希校验失败/文件损坏"
			}
			Success(w, map[string]interface{}{
				"package_id":  pkgID,
				"file_status": status,
				"status_text": statusText,
			})
			return
		}
	}

	// Batch check all
	results, err := h.packageService.CheckAllFiles()
	if err != nil {
		ServerError(w, err.Error())
		return
	}
	SuccessMsg(w, "批量文件完整性检测完成", results)
}

type UpdatePackageReq struct {
	ID          int64  `json:"id"`
	Version     string `json:"version"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	TagType     int    `json:"tag_type"`
	Changelog   string `json:"changelog"`
	PublishTime string `json:"publish_time"`
}

func (h *PackageHandler) Update(w http.ResponseWriter, r *http.Request) {
	var req UpdatePackageReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		BadRequest(w, "无效的请求参数")
		return
	}
	if req.ID <= 0 || req.Version == "" {
		BadRequest(w, "参数不完整")
		return
	}

	pkg, err := h.packageService.GetByID(req.ID)
	if err != nil {
		NotFound(w, "版本包不存在")
		return
	}

	pkg.Version = req.Version
	if req.OS != "" {
		pkg.OS = req.OS
	}
	if req.Arch != "" {
		pkg.Arch = req.Arch
	}
	if req.TagType > 0 {
		pkg.TagType = req.TagType
	}
	pkg.Changelog = req.Changelog
	if req.PublishTime != "" {
		pkg.PublishTime = req.PublishTime
	}

	if err := h.packageService.Update(pkg); err != nil {
		ServerError(w, err.Error())
		return
	}
	SuccessMsg(w, "版本信息更新成功", nil)
}

func (h *PackageHandler) Delete(w http.ResponseWriter, r *http.Request) {
	idStr := r.URL.Query().Get("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		BadRequest(w, "无效的版本包ID")
		return
	}

	deleteFile := r.URL.Query().Get("delete_file") == "true" || r.URL.Query().Get("delete_file") == "1"

	if err := h.packageService.Delete(id, deleteFile); err != nil {
		ServerError(w, err.Error())
		return
	}
	SuccessMsg(w, "版本包删除成功", nil)
}
