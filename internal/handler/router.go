package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"softweb/internal/config"
	"softweb/internal/middleware"
)

type Router struct {
	cfg             *config.Config
	ipFilter        *middleware.IPFilter
	sessionStore    *middleware.SessionStore
	authHandler     *AuthHandler
	categoryHandler *CategoryHandler
	softwareHandler *SoftwareHandler
	packageHandler  *PackageHandler
	noticeHandler   *NoticeHandler
	statsHandler    *StatsHandler
	syncHandler     *SyncHandler
	logHandler      *LogHandler
	configHandler   *ConfigHandler
	webFS           fs.FS
}

func NewRouter(
	cfg *config.Config,
	ipFilter *middleware.IPFilter,
	sessionStore *middleware.SessionStore,
	authHandler *AuthHandler,
	categoryHandler *CategoryHandler,
	softwareHandler *SoftwareHandler,
	packageHandler *PackageHandler,
	noticeHandler *NoticeHandler,
	statsHandler *StatsHandler,
	syncHandler *SyncHandler,
	logHandler *LogHandler,
	configHandler *ConfigHandler,
	webFS fs.FS,
) *Router {
	return &Router{
		cfg:             cfg,
		ipFilter:        ipFilter,
		sessionStore:    sessionStore,
		authHandler:     authHandler,
		categoryHandler: categoryHandler,
		softwareHandler: softwareHandler,
		packageHandler:  packageHandler,
		noticeHandler:   noticeHandler,
		statsHandler:    statsHandler,
		syncHandler:     syncHandler,
		logHandler:      logHandler,
		configHandler:   configHandler,
		webFS:           webFS,
	}
}

func (rt *Router) Setup() http.Handler {
	mux := http.NewServeMux()

	// 1. Public API Endpoints
	healthHandler := func(w http.ResponseWriter, r *http.Request) {
		Success(w, map[string]string{"status": "ok"})
	}
	mux.HandleFunc("/api/v1/health", healthHandler)
	mux.HandleFunc("/healthz", healthHandler)

	mux.HandleFunc("/api/v1/auth/login", rt.authHandler.Login)
	mux.HandleFunc("/api/v1/auth/logout", rt.authHandler.Logout)
	mux.HandleFunc("/api/v1/auth/me", rt.authHandler.CheckAuth)

	mux.HandleFunc("/api/v1/notice/list", rt.noticeHandler.ListPublic)
	mux.HandleFunc("/api/v1/category/list", rt.categoryHandler.ListPublic)
	mux.HandleFunc("/api/v1/software/list", rt.softwareHandler.ListPublic)
	mux.HandleFunc("/api/v1/software/detail", rt.softwareHandler.DetailPublic)
	mux.HandleFunc("/api/v1/package/local-download", rt.packageHandler.Download)
	if rt.configHandler != nil {
		mux.HandleFunc("/api/v1/portal/config", rt.configHandler.GetPublicConfig)
	}

	// 2. Internal Webhook Ingestion Endpoint (Protected by X-Internal-Secret)
	if rt.syncHandler != nil {
		mux.HandleFunc("/api/v1/internal/package/ingest", rt.syncHandler.IngestPackage)
	}

	// Custom icon file serving
	mux.HandleFunc("/api/v1/icons/", func(w http.ResponseWriter, r *http.Request) {
		iconFile := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/v1/icons/"))
		if iconFile == "" || strings.Contains(iconFile, "\x00") {
			http.NotFound(w, r)
			return
		}
		cleanPath := filepath.Clean(filepath.FromSlash(iconFile))
		fullPath := filepath.Join(rt.cfg.Storage.IconsDir, cleanPath)
		if !config.IsPathWithinBase(fullPath, rt.cfg.Storage.IconsDir) {
			http.NotFound(w, r)
			return
		}
		info, err := os.Stat(fullPath)
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "public, max-age=604800")
		http.ServeFile(w, r, fullPath)
	})

	// 3. Admin Protected API Routes (Requires Session / Admin Token)
	adminAuth := rt.sessionStore.AuthMiddleware

	// Admin Auth
	mux.Handle("/api/v1/admin/change-password", adminAuth(http.HandlerFunc(rt.authHandler.ChangePassword)))

	// Admin Categories
	categoryCRUD := adminAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			rt.categoryHandler.ListAdmin(w, r)
		case http.MethodPost:
			rt.categoryHandler.Create(w, r)
		case http.MethodPut:
			rt.categoryHandler.Update(w, r)
		case http.MethodDelete:
			rt.categoryHandler.Delete(w, r)
		default:
			MethodNotAllowed(w, "GET, POST, PUT, DELETE")
		}
	}))
	mux.Handle("/api/v1/admin/category/list", adminAuth(http.HandlerFunc(rt.categoryHandler.ListAdmin)))
	mux.Handle("/api/v1/category", categoryCRUD)
	mux.Handle("/api/v1/admin/category", categoryCRUD)

	// Admin Software
	mux.Handle("/api/v1/admin/software/list", adminAuth(http.HandlerFunc(rt.softwareHandler.ListAdmin)))
	mux.Handle("/api/v1/admin/software/cleanup-empty", adminAuth(http.HandlerFunc(rt.softwareHandler.CleanupEmpty)))
	mux.Handle("/api/v1/admin/software/refresh-icons", adminAuth(http.HandlerFunc(rt.softwareHandler.RefreshMissingIcons)))
	mux.Handle("/api/v1/admin/software/upload-icon", adminAuth(http.HandlerFunc(rt.softwareHandler.UploadIcon)))
	mux.Handle("/api/v1/admin/software/merge", adminAuth(http.HandlerFunc(rt.softwareHandler.Merge)))
	mux.Handle("/api/v1/software", adminAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {

		switch r.Method {
		case http.MethodGet:
			rt.softwareHandler.DetailAdmin(w, r)
		case http.MethodPost:
			rt.softwareHandler.Create(w, r)
		case http.MethodPut:
			rt.softwareHandler.Update(w, r)
		case http.MethodDelete:
			rt.softwareHandler.Delete(w, r)
		default:
			MethodNotAllowed(w, "GET, POST, PUT, DELETE")
		}
	})))

	// Admin Packages
	mux.Handle("/api/v1/admin/package/list", adminAuth(http.HandlerFunc(rt.packageHandler.ListAdmin)))
	mux.Handle("/api/v1/package/upload", adminAuth(http.HandlerFunc(rt.packageHandler.Upload)))
	mux.Handle("/api/v1/package/check-file", adminAuth(http.HandlerFunc(rt.packageHandler.CheckFile)))
	mux.Handle("/api/v1/package/scan-local", adminAuth(http.HandlerFunc(rt.packageHandler.ScanLocal)))
	mux.Handle("/api/v1/package/import-local", adminAuth(http.HandlerFunc(rt.packageHandler.ImportLocal)))
	mux.Handle("/api/v1/package", adminAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			rt.packageHandler.ListAdmin(w, r)
		case http.MethodPut:
			rt.packageHandler.Update(w, r)
		case http.MethodDelete:
			rt.packageHandler.Delete(w, r)
		default:
			MethodNotAllowed(w, "GET, PUT, DELETE")
		}
	})))


	// Admin Notices
	mux.Handle("/api/v1/admin/notice/list", adminAuth(http.HandlerFunc(rt.noticeHandler.ListAdmin)))
	mux.Handle("/api/v1/notice", adminAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			rt.noticeHandler.ListAdmin(w, r)
		case http.MethodPost:
			rt.noticeHandler.Create(w, r)
		case http.MethodPut:
			rt.noticeHandler.Update(w, r)
		case http.MethodDelete:
			rt.noticeHandler.Delete(w, r)
		default:
			MethodNotAllowed(w, "GET, POST, PUT, DELETE")
		}
	})))

	// Admin Stats
	mux.Handle("/api/v1/admin/stats", adminAuth(http.HandlerFunc(rt.statsHandler.GetStats)))

	// Admin Sync & Subscription Management
	if rt.syncHandler != nil {
		mux.Handle("/api/v1/admin/sync/catalog", adminAuth(http.HandlerFunc(rt.syncHandler.ListCatalog)))
		mux.Handle("/api/v1/admin/sync/catalog/refresh", adminAuth(http.HandlerFunc(rt.syncHandler.RefreshCatalog)))
		mux.Handle("/api/v1/admin/sync/catalog/clear", adminAuth(http.HandlerFunc(rt.syncHandler.ClearCatalogLogs)))
		mux.Handle("/api/v1/admin/sync/catalog/logs", adminAuth(http.HandlerFunc(rt.syncHandler.GetCatalogLogs)))
		mux.Handle("/api/v1/admin/sync/catalog/history", adminAuth(http.HandlerFunc(rt.syncHandler.GetCatalogHistory)))
		mux.Handle("/api/v1/admin/sync/catalog/history/detail", adminAuth(http.HandlerFunc(rt.syncHandler.GetCatalogHistoryDetail)))
		mux.Handle("/api/v1/admin/sync/subscribe", adminAuth(http.HandlerFunc(rt.syncHandler.Subscribe)))
		mux.Handle("/api/v1/admin/sync/unsubscribe", adminAuth(http.HandlerFunc(rt.syncHandler.Unsubscribe)))
		mux.Handle("/api/v1/admin/sync/subscriptions", adminAuth(http.HandlerFunc(rt.syncHandler.ListSubscriptions)))
		mux.Handle("/api/v1/admin/sync/trigger", adminAuth(http.HandlerFunc(rt.syncHandler.TriggerSync)))
		mux.Handle("/api/v1/admin/sync/status", adminAuth(http.HandlerFunc(rt.syncHandler.GetStatus)))
		mux.Handle("/api/v1/admin/sync/progress", adminAuth(http.HandlerFunc(rt.syncHandler.GetProgress)))
		mux.Handle("/api/v1/admin/sync/pause", adminAuth(http.HandlerFunc(rt.syncHandler.PauseSync)))
		mux.Handle("/api/v1/admin/sync/resume", adminAuth(http.HandlerFunc(rt.syncHandler.ResumeSync)))
		mux.Handle("/api/v1/admin/sync/cancel", adminAuth(http.HandlerFunc(rt.syncHandler.CancelSync)))
	}

	// Admin System Configuration
	if rt.configHandler != nil {
		mux.Handle("/api/v1/admin/config", adminAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				rt.configHandler.GetConfig(w, r)
			case http.MethodPut, http.MethodPost:
				rt.configHandler.UpdateConfig(w, r)
			default:
				MethodNotAllowed(w, "GET, PUT, POST")
			}
		})))
	}

	// Admin Logs & Auditing
	if rt.logHandler != nil {
		mux.Handle("/api/v1/admin/logs/download", adminAuth(http.HandlerFunc(rt.logHandler.ListDownloadLogs)))
		mux.Handle("/api/v1/admin/logs/download/clear", adminAuth(http.HandlerFunc(rt.logHandler.ClearDownloadLogs)))
		mux.Handle("/api/v1/admin/logs/sync", adminAuth(http.HandlerFunc(rt.logHandler.ListSyncLogs)))
		mux.Handle("/api/v1/admin/logs/sync/clear", adminAuth(http.HandlerFunc(rt.logHandler.ClearSyncLogs)))
		mux.Handle("/api/v1/admin/notify/test", adminAuth(http.HandlerFunc(rt.logHandler.TestNotification)))
	}

	// 4. Static Web Pages & Assets from embedded FS (with ETag/304 & split cache policy)
	if rt.webFS != nil {
		var etagMu sync.RWMutex
		staticETags := make(map[string]string)
		getETag := func(path string, data []byte) string {
			etagMu.RLock()
			if tag, ok := staticETags[path]; ok {
				etagMu.RUnlock()
				return tag
			}
			etagMu.RUnlock()
			sum := sha256.Sum256(data)
			tag := fmt.Sprintf(`"%s"`, hex.EncodeToString(sum[:16]))
			etagMu.Lock()
			staticETags[path] = tag
			etagMu.Unlock()
			return tag
		}

		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				MethodNotAllowed(w, "GET, HEAD")
				return
			}
			path := strings.TrimPrefix(r.URL.Path, "/")
			if path == "" || path == "index.html" || path == "index" {
				path = "index.html"
			} else if path == "detail" || path == "detail.html" {
				path = "detail.html"
			} else if path == "admin" || path == "admin.html" {
				path = "admin.html"
			} else if path == "login" || path == "login.html" {
				path = "login.html"
			}

			// 严格拦截隐藏点文件、路径穿越及源码文件（如 embed.go）
			cleanPath := strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+path)), "/")
			if cleanPath == "" || strings.HasSuffix(strings.ToLower(cleanPath), ".go") {
				http.NotFound(w, r)
				return
			}
			for _, seg := range strings.Split(cleanPath, "/") {
				if strings.HasPrefix(seg, ".") {
					http.NotFound(w, r)
					return
				}
			}
			path = cleanPath

			// 仅在显式开发模式环境变量 SOFTWEB_DEV_WEB_DIR=true 下允许本地磁盘 web/ 覆盖，生产环境严格仅读 embed.FS
			var data []byte
			var err error
			devMode := strings.EqualFold(os.Getenv("SOFTWEB_DEV_WEB_DIR"), "true")
			if devMode {
				diskPath := filepath.Join("web", filepath.FromSlash(path))
				if config.IsPathWithinBase(diskPath, "web") {
					if diskData, diskErr := os.ReadFile(diskPath); diskErr == nil {
						data = diskData
					}
				}
			}
			if data == nil {
				data, err = fs.ReadFile(rt.webFS, path)
				if err != nil {
					http.NotFound(w, r)
					return
				}
			}

			isHTML := strings.HasSuffix(path, ".html")
			switch {
			case isHTML:
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Content-Security-Policy", middleware.DefaultHTMLCSP)
				w.Header().Set("Cache-Control", "no-cache")
			case strings.HasSuffix(path, ".css"):
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
			case strings.HasSuffix(path, ".js"):
				w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			case strings.HasSuffix(path, ".png"):
				w.Header().Set("Content-Type", "image/png")
			case strings.HasSuffix(path, ".svg"):
				w.Header().Set("Content-Type", "image/svg+xml")
			case strings.HasSuffix(path, ".ico"):
				w.Header().Set("Content-Type", "image/x-icon")
			}

			if !isHTML && !devMode {
				etag := getETag(path, data)
				w.Header().Set("ETag", etag)
				if r.URL.Query().Get("v") != "" {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "public, max-age=86400")
				}
				if match := r.Header.Get("If-None-Match"); match != "" && (match == etag || match == "*") {
					w.WriteHeader(http.StatusNotModified)
					return
				}
			} else if devMode && !isHTML {
				w.Header().Set("Cache-Control", "no-cache")
			}

			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			_, _ = w.Write(data)
		})
	}

	// Apply global middlewares in order: Logger -> SecurityHeaders -> IPFilter -> Mux
	var handler http.Handler = mux
	handler = rt.ipFilter.Middleware(handler)
	handler = middleware.SecurityHeaders(handler)
	handler = middleware.Logger(handler)

	return handler
}
