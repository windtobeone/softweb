package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"softweb/internal/config"
	"softweb/internal/middleware"
	"softweb/internal/model"
	"softweb/internal/service"
)

type PackageHandler struct {
	cfg             *config.Config
	packageService  *service.PackageService
	storageService  *service.StorageService
	softwareService *service.SoftwareService
	ipFilter        *middleware.IPFilter
	sessions        *middleware.SessionStore
}

func NewPackageHandler(
	cfg *config.Config,
	ps *service.PackageService,
	st *service.StorageService,
	sw *service.SoftwareService,
	ip *middleware.IPFilter,
	sessions ...*middleware.SessionStore,
) *PackageHandler {
	var sess *middleware.SessionStore
	if len(sessions) > 0 {
		sess = sessions[0]
	}
	return &PackageHandler{
		cfg:             cfg,
		packageService:  ps,
		storageService:  st,
		softwareService: sw,
		ipFilter:        ip,
		sessions:        sess,
	}
}

// ListAdmin 获取版本包列表 (支持根据软件ID过滤)
// 路由: GET /api/v1/admin/package/list?software_id=xxx
func (h *PackageHandler) ListAdmin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		MethodNotAllowed(w, http.MethodGet)
		return
	}

	swIDStr := r.URL.Query().Get("software_id")
	var swID int64
	if swIDStr != "" {
		swID, _ = strconv.ParseInt(swIDStr, 10, 64)
	}

	list, err := h.packageService.List(swID)
	if err != nil {
		ServerError(w, "获取版本包列表失败: "+err.Error())
		return
	}
	Success(w, list)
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

	swID, err := h.packageService.CanPublicDownload(pkg.ID)
	if err != nil {
		ServerError(w, "校验下载权限失败: "+err.Error())
		return
	}
	if !swID && (h.sessions == nil || !h.sessions.IsRequestAuthenticated(r)) {
		NotFound(w, "该软件或安装包已下架或暂不对外提供下载")
		return
	}

	// Resolve and validate local file path stays strictly within storage boundaries
	absPath, err := h.storageService.ResolveSafePath(pkg.LocalFilePath)
	if err != nil {
		JSONResponse(w, http.StatusForbidden, 403, "非法的文件存储路径", nil)
		return
	}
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

	// Set headers for download & High performance caching
	downloadFileName := pkg.LocalFileName
	if pkg.SoftwareName != "" {
		ext := ""
		if dotIdx := strings.LastIndex(pkg.LocalFileName, "."); dotIdx != -1 {
			ext = pkg.LocalFileName[dotIdx:]
		}
		downloadFileName = fmt.Sprintf("%s_%s_%s_%s%s", pkg.SoftwareName, pkg.Version, pkg.OS, pkg.Arch, ext)
	}

	encodedFileName := url.PathEscape(downloadFileName)
	asciiFallback := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, downloadFileName)
	if asciiFallback == "" {
		asciiFallback = "package.bin"
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"; filename*=UTF-8''%s", asciiFallback, encodedFileName))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Accept-Ranges", "bytes")
	if pkg.SHA256 != "" {
		w.Header().Set("X-Content-SHA256", pkg.SHA256)
		// 局域网极速分发与协商缓存加速: 仅在存在有效 SHA256 时设置强 ETag
		etag := fmt.Sprintf(`"%s"`, pkg.SHA256)
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "public, max-age=604800, immutable")

		// 客户端条件请求命中 (If-None-Match) 时直接返回 304 Not Modified，不重复计次
		if match := r.Header.Get("If-None-Match"); match != "" && (match == etag || match == "*") {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	// 放宽流式大文件下载写入截止时间
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	// 仅对 GET 完整请求或 Range 起始分片 (bytes=0-) 计次，防止 HEAD/304/多线程分片重复放大下载统计
	if shouldCountDownload(r) {
		clientIP := h.ipFilter.GetClientIP(r)
		userAgent := r.UserAgent()
		h.packageService.RecordDownload(pkg.ID, pkg.SoftwareID, clientIP, userAgent)
	}

	// ServeContent handles Range headers (resumable downloads, multi-thread downloaders) natively
	http.ServeContent(w, r, downloadFileName, fileInfo.ModTime(), file)
}

func shouldCountDownload(r *http.Request) bool {
	if r == nil || r.Method != http.MethodGet {
		return false
	}
	rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
	if rangeHeader == "" {
		return true
	}
	lowerRange := strings.ToLower(rangeHeader)
	return strings.HasPrefix(lowerRange, "bytes=0-")
}

// Upload handles streaming file upload and package creation
func (h *PackageHandler) Upload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	h.cfg.RLock()
	maxUploadMB := h.cfg.Storage.MaxUploadSizeMB
	h.cfg.RUnlock()
	if maxUploadMB <= 0 {
		maxUploadMB = 4096
	}
	maxUploadBytes := maxUploadMB * 1024 * 1024
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})

	// 32MB in-memory buffer, rest streamed to temporary files on disk
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		BadRequest(w, "解析上传文件失败或文件超过大小限制: "+err.Error())
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	softwareIDStr := strings.TrimSpace(r.FormValue("software_id"))
	var softwareID int64
	if softwareIDStr != "" && softwareIDStr != "0" {
		parsedID, err := strconv.ParseInt(softwareIDStr, 10, 64)
		if err != nil || parsedID <= 0 {
			BadRequest(w, "软件ID格式无效")
			return
		}
		softwareID = parsedID
	}

	softwareName := strings.TrimSpace(r.FormValue("software_name"))
	if softwareID <= 0 && softwareName == "" {
		BadRequest(w, "请选择已有软件或填写新软件名称")
		return
	}
	categoryID, _ := strconv.ParseInt(strings.TrimSpace(r.FormValue("category_id")), 10, 64)
	softwareIcon := strings.TrimSpace(r.FormValue("software_icon"))
	softwareDesc := strings.TrimSpace(r.FormValue("software_desc"))
	softwareRemark := strings.TrimSpace(r.FormValue("software_remark"))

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

	createdPkg, err := h.packageService.UploadAndCreate(service.UploadPackageInput{
		FileHeader:     header,
		SoftwareID:     softwareID,
		SoftwareName:   softwareName,
		CategoryID:     categoryID,
		SoftwareIcon:   softwareIcon,
		SoftwareDesc:   softwareDesc,
		SoftwareRemark: softwareRemark,
		Version:        version,
		OS:             osName,
		Arch:           arch,
		TagType:        tagType,
		Changelog:      changelog,
		PublishTime:    publishTime,
	})
	if err != nil {
		ServerError(w, err.Error())
		return
	}

	if h.softwareService != nil && createdPkg != nil && createdPkg.SoftwareID > 0 {
		go h.softwareService.EnsureSoftwareIcon(context.Background(), createdPkg.SoftwareID)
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

// CheckFile checks local file integrity (state-mutating operation, POST only)
func (h *PackageHandler) CheckFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}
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
	if err := DecodeJSON(w, r, &req); err != nil {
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

type ScanLocalRequest struct {
	Path string `json:"path"`
}

type ScannedCandidate struct {
	*service.ScannedFile
	MatchedSoftwareID   int64  `json:"matched_software_id"`
	MatchedSoftwareName string `json:"matched_software_name"`
	IsImported          bool   `json:"is_imported"`
	ImportedPackageID   int64  `json:"imported_package_id"`
	ImportedVersion     string `json:"imported_version"`
}

func (h *PackageHandler) ScanLocal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var req ScanLocalRequest
	_ = DecodeJSON(w, r, &req)

	files, err := h.storageService.ScanDirectory(req.Path)
	if err != nil {
		BadRequest(w, err.Error())
		return
	}

	// Fetch existing packages to detect already-imported files
	existingPkgs, _ := h.packageService.List(0)
	existingMap := make(map[string]*model.Package)
	for _, p := range existingPkgs {
		if p.LocalFilePath != "" {
			existingMap[filepath.Clean(p.LocalFilePath)] = p
			existingMap[filepath.Clean(h.storageService.ResolveAbsolutePath(p.LocalFilePath))] = p
		}
		if p.LocalFileName != "" {
			existingMap[strings.ToLower(p.LocalFileName)] = p
		}
	}

	// Fetch software list to match suggestions
	softwares, _ := h.softwareService.List("", 0, false)

	candidates := make([]*ScannedCandidate, 0, len(files))
	newCount := 0
	importedCount := 0

	for _, f := range files {
		cand := &ScannedCandidate{
			ScannedFile: f,
		}

		// 1. Check if already imported
		cleanAbs := filepath.Clean(f.AbsolutePath)
		lowerName := strings.ToLower(f.FileName)
		if existPkg, ok := existingMap[cleanAbs]; ok {
			cand.IsImported = true
			cand.ImportedPackageID = existPkg.ID
			cand.ImportedVersion = existPkg.Version
			cand.MatchedSoftwareID = existPkg.SoftwareID
			cand.MatchedSoftwareName = existPkg.SoftwareName
			importedCount++
		} else if existPkg, ok := existingMap[lowerName]; ok {
			cand.IsImported = true
			cand.ImportedPackageID = existPkg.ID
			cand.ImportedVersion = existPkg.Version
			cand.MatchedSoftwareID = existPkg.SoftwareID
			cand.MatchedSoftwareName = existPkg.SoftwareName
			importedCount++
		} else {
			cand.IsImported = false
			newCount++
			// Match software by name heuristics
			for _, sw := range softwares {
				swLower := strings.ToLower(sw.Name)
				fNameLower := strings.ToLower(f.FileName)
				sNameLower := strings.ToLower(f.SuggestedName)
				if (sNameLower != "" && strings.Contains(swLower, sNameLower)) || strings.Contains(fNameLower, swLower) {
					cand.MatchedSoftwareID = sw.ID
					cand.MatchedSoftwareName = sw.Name
					break
				}
			}
		}

		candidates = append(candidates, cand)
	}

	SuccessMsg(w, fmt.Sprintf("扫描完成，共发现 %d 个文件 (%d 个新文件, %d 个已入库)", len(candidates), newCount, importedCount), map[string]interface{}{
		"scanned_path":   req.Path,
		"default_path":   h.cfg.Storage.IncomingDir,
		"total_count":    len(candidates),
		"new_count":      newCount,
		"imported_count": importedCount,
		"files":          candidates,
	})
}

type BatchImportLocalReq struct {
	Items []service.LocalImportItem `json:"items"`
}

func (h *PackageHandler) ImportLocal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var req BatchImportLocalReq
	if err := DecodeJSON(w, r, &req); err != nil || len(req.Items) == 0 {
		BadRequest(w, "请至少选择一个待导入的文件")
		return
	}

	successList := make([]*model.Package, 0)
	errorsList := make([]string, 0)
	seenSoftIDs := make(map[int64]bool)

	for _, item := range req.Items {
		pkg, err := h.packageService.ImportLocalFile(item)
		if err != nil {
			errorsList = append(errorsList, fmt.Sprintf("[%s]: %v", item.AbsolutePath, err))
		} else {
			successList = append(successList, pkg)
			if pkg != nil && pkg.SoftwareID > 0 {
				seenSoftIDs[pkg.SoftwareID] = true
			}
		}
	}

	if h.softwareService != nil && len(seenSoftIDs) > 0 {
		ids := make([]int64, 0, len(seenSoftIDs))
		for swID := range seenSoftIDs {
			ids = append(ids, swID)
		}
		go func(targetIDs []int64) {
			for _, swID := range targetIDs {
				h.softwareService.EnsureSoftwareIcon(context.Background(), swID)
			}
		}(ids)
	}

	SuccessMsg(w, fmt.Sprintf("批量导入完成：成功 %d 个，失败 %d 个", len(successList), len(errorsList)), map[string]interface{}{
		"success_count": len(successList),
		"fail_count":    len(errorsList),
		"success_items": successList,
		"errors":        errorsList,
	})
}
