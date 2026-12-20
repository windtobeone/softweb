package service

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"softweb/internal/config"
	"softweb/internal/database"
)

const (
	MaxIconSizeBytes                = 2 << 20 // 2 MB
	IconRoutePrefix                 = "/api/v1/icons/"
	DefaultDashboardIconsMetaURL    = "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons@main/metadata.json"
	DefaultDashboardIconsPNGBaseURL = "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons@main/png"
	DefaultITunesSearchURL          = "https://itunes.apple.com/search"
	dashboardIndexTTL               = 24 * time.Hour
)


type IconLookupInput struct {
	DirectIconURL    string
	SoftwareName     string
	Source           string
	SourceSoftwareID string
	OS               string
	Homepage         string
}

// IconResolver 封装 4 级软件图标自动补全流水线并统一落盘为 `/api/v1/icons/...`。
type IconResolver struct {
	db      *database.DB
	storage *StorageService
	cfg     *config.Config
	client  *http.Client

	dashboardMetaURL    string
	dashboardPNGBaseURL string
	itunesSearchURL     string

	dashMu        sync.Mutex
	dashFetchedAt time.Time
	dashSlugMap   map[string]string // normalized token/alias -> canonical dashboard-icons slug
}

func NewIconResolver(db *database.DB, storage *StorageService, cfg *config.Config) *IconResolver {
	return &IconResolver{
		db:                  db,
		storage:             storage,
		cfg:                 cfg,
		client:              newDynamicIconHTTPClient(cfg, 10*time.Second),
		dashboardMetaURL:    DefaultDashboardIconsMetaURL,
		dashboardPNGBaseURL: DefaultDashboardIconsPNGBaseURL,
		itunesSearchURL:     DefaultITunesSearchURL,
		dashSlugMap:         make(map[string]string),
	}
}

// ResolveAndCacheIcon 按优先级尝试：直传图标 -> 本地大盘别名反查 -> dashboard-icons -> Apple iTunes API -> 官网主页提取。
// 成功命中即下载落盘到本地 IconsDir 并返回 `/api/v1/icons/...`；全部失败返回 ""。
func (r *IconResolver) ResolveAndCacheIcon(ctx context.Context, input IconLookupInput) string {
	if r == nil || r.storage == nil {
		return ""
	}
	if ctx == nil {
		ctx = context.Background()
	}

	// 0. 直传图标优先本地化
	if direct := strings.TrimSpace(input.DirectIconURL); direct != "" {
		if strings.HasPrefix(direct, IconRoutePrefix) {
			return direct
		}
		if cached := r.storage.cacheRemoteIconWithClient(ctx, direct, r.client); cached != "" {
			return cached
		}
	}

	tokens := buildCandidateIconTokens(input.SoftwareName, input.SourceSoftwareID)

	// 1. 本地大盘目录跨源别名匹配（优先国内 qq_soft / 360_soft 高清图标）
	if catalogIconURL := r.lookupCatalogIcon(input.SoftwareName, input.SourceSoftwareID, tokens); catalogIconURL != "" {
		if cached := r.storage.cacheRemoteIconWithClient(ctx, catalogIconURL, r.client); cached != "" {
			return cached
		}
	}

	// 2. homarr-labs/dashboard-icons 在线索引匹配
	if dashURL := r.lookupDashboardIconURL(ctx, tokens); dashURL != "" {
		if cached := r.storage.cacheRemoteIconWithClient(ctx, dashURL, r.client); cached != "" {
			return cached
		}
	}

	// 3. Apple iTunes Search API（macOS 应用及大厂跨平台桌面应用）
	if itunesURL := r.lookupITunesIconURL(ctx, input.SoftwareName, input.OS, input.Source, tokens); itunesURL != "" {
		if cached := r.storage.cacheRemoteIconWithClient(ctx, itunesURL, r.client); cached != "" {
			return cached
		}
	}

	// 4. 软件官方 Homepage 主页提取 apple-touch-icon / 高清 icon
	homepage := strings.TrimSpace(input.Homepage)
	if homepage == "" {
		homepage = r.lookupCatalogHomepage(input.SoftwareName, input.SourceSoftwareID)
	}
	if homepage != "" {
		for _, candidateURL := range r.extractHomepageIconCandidates(ctx, homepage) {
			if cached := r.storage.cacheRemoteIconWithClient(ctx, candidateURL, r.client); cached != "" {
				return cached
			}
		}
	}

	return ""
}

