package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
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

// DetectValidImageExt 校验二进制内容是否为受支持的真实图片，并返回规范扩展名。
func DetectValidImageExt(data []byte, origExt string) (string, bool) {
	if len(data) == 0 || len(data) > MaxIconSizeBytes {
		return "", false
	}

	// PNG: 89 50 4E 47 0D 0A 1A 0A
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}) {
		return ".png", true
	}
	// JPEG: FF D8 FF
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return ".jpg", true
	}
	// GIF
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return ".gif", true
	}
	// WebP: RIFF....WEBP
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return ".webp", true
	}
	// ICO: 00 00 01 00 (or CUR 00 00 02 00)
	if len(data) >= 4 && data[0] == 0x00 && data[1] == 0x00 && (data[2] == 0x01 || data[2] == 0x02) && data[3] == 0x00 {
		return ".ico", true
	}

	// SVG: check sanitized XML/SVG prefix without script/event handlers
	prefixLen := len(data)
	if prefixLen > 8192 {
		prefixLen = 8192
	}
	lowerPrefix := strings.ToLower(strings.TrimSpace(string(data[:prefixLen])))
	if strings.Contains(lowerPrefix, "<svg") &&
		!strings.Contains(lowerPrefix, "<html") &&
		!strings.Contains(lowerPrefix, "<!doctype html") {
		fullLower := strings.ToLower(string(data))
		if !strings.Contains(fullLower, "<script") &&
			!strings.Contains(fullLower, "javascript:") &&
			!strings.Contains(fullLower, "onload=") &&
			!strings.Contains(fullLower, "onerror=") {
			return ".svg", true
		}
		return "", false
	}

	contentType := strings.ToLower(http.DetectContentType(data))
	switch {
	case strings.HasPrefix(contentType, "image/png"):
		return ".png", true
	case strings.HasPrefix(contentType, "image/jpeg"):
		return ".jpg", true
	case strings.HasPrefix(contentType, "image/webp"):
		return ".webp", true
	case strings.HasPrefix(contentType, "image/gif"):
		return ".gif", true
	case strings.HasPrefix(contentType, "image/x-icon"), strings.HasPrefix(contentType, "image/vnd.microsoft.icon"):
		return ".ico", true
	}
	_ = origExt
	return "", false
}

func newDynamicIconHTTPClient(cfg *config.Config, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: config.DynamicProxyFunc(cfg),
			DialContext: (&net.Dialer{
				Timeout:   8 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        50,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     60 * time.Second,
			TLSHandshakeTimeout: 8 * time.Second,
		},
	}
}

func (s *StorageService) IconsDirPath() string {
	if s != nil && s.cfg != nil && strings.TrimSpace(s.cfg.Storage.IconsDir) != "" {
		return strings.TrimSpace(s.cfg.Storage.IconsDir)
	}
	return "./storage/icons"
}

func writeIconBytesAtomically(iconsDir, targetName string, data []byte) error {
	if err := os.MkdirAll(iconsDir, 0755); err != nil {
		return fmt.Errorf("failed to create icons directory: %w", err)
	}
	targetPath := filepath.Join(iconsDir, targetName)
	tmpFile, err := os.CreateTemp(iconsDir, ".tmp_icon_*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		_ = tmpFile.Close()
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(data); err != nil {
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

// CacheRemoteIcon 下载外网软件图标到本地 IconsDir 并返回本地路由 `/api/v1/icons/...`；
// 失败或非真实图片返回空字符串，不影响主入库流程。
func (s *StorageService) CacheRemoteIcon(ctx context.Context, rawURL string) string {
	return s.cacheRemoteIconWithClient(ctx, rawURL, nil)
}

func (s *StorageService) cacheRemoteIconWithClient(ctx context.Context, rawURL string, client *http.Client) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, IconRoutePrefix) {
		return trimmed
	}

	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ""
	}

	iconsDir := s.IconsDirPath()
	sum := sha256.Sum256([]byte(trimmed))
	hashPrefix := hex.EncodeToString(sum[:])[:20]
	basePrefix := "remote_" + hashPrefix

	// 命中本地已有缓存时直接 0ms 复用
	if matches, err := filepath.Glob(filepath.Join(iconsDir, basePrefix+".*")); err == nil {
		for _, m := range matches {
			if strings.HasSuffix(m, ".tmp") {
				continue
			}
			if info, statErr := os.Stat(m); statErr == nil && !info.IsDir() && info.Size() > 0 {
				return IconRoutePrefix + filepath.Base(m)
			}
		}
	}

	if client == nil {
		var cfg *config.Config
		if s != nil {
			cfg = s.cfg
		}
		client = newDynamicIconHTTPClient(cfg, 10*time.Second)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, trimmed, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "image/webp,image/png,image/jpeg,image/*,*/*;q=0.8")
	hostLower := strings.ToLower(parsed.Host)
	switch {
	case strings.Contains(hostLower, "qq.com") || strings.Contains(hostLower, "gtimg.com"):
		req.Header.Set("Referer", "https://pc.qq.com/")
	case strings.Contains(hostLower, "360.cn") || strings.Contains(hostLower, "qhimg.com") || strings.Contains(hostLower, "360tpcdn.com"):
		req.Header.Set("Referer", "https://baoku.360.cn/")
	}

	resp, err := client.Do(req)
	if err != nil {
		log.Printf("[IconCache] Failed to fetch icon %s: %v", trimmed, err)
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("[IconCache] Icon endpoint returned HTTP %d for %s", resp.StatusCode, trimmed)
		return ""
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxIconSizeBytes+1))
	if err != nil || len(data) == 0 || len(data) > MaxIconSizeBytes {
		return ""
	}

	ext, ok := DetectValidImageExt(data, filepath.Ext(parsed.Path))
	if !ok {
		log.Printf("[IconCache] Rejected non-image icon response from %s", trimmed)
		return ""
	}

	targetName := basePrefix + ext
	if err := writeIconBytesAtomically(iconsDir, targetName, data); err != nil {
		log.Printf("[IconCache] Failed to save cached icon %s: %v", targetName, err)
		return ""
	}
	return IconRoutePrefix + targetName
}

// IconLookupInput 描述多级自动补图流水线的输入线索。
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

var builtinIconAliases = map[string][]string{
	"visualstudiocode": {"vscode", "visual-studio-code", "vscode"},
	"vscode":           {"visual-studio-code", "vscode"},
	"wechat":           {"微信", "weixin", "wechat"},
	"weixin":           {"微信", "wechat"},
	"微信":               {"wechat", "weixin"},
	"qq":               {"腾讯qq", "qq"},
	"wps":              {"wpsoffice", "wps office", "wps"},
	"wpsoffice":        {"wps", "wps office"},
	"7zip":             {"7-zip", "7zip"},
	"googlechrome":     {"google-chrome", "chrome", "谷歌浏览器"},
	"chrome":           {"google-chrome", "谷歌浏览器"},
	"mozillafirefox":   {"firefox", "火狐浏览器"},
	"firefox":          {"firefox", "火狐浏览器"},
	"git":              {"git"},
	"docker":           {"docker", "docker-desktop"},
	"dockerdesktop":    {"docker"},
	"obsidian":         {"obsidian"},
	"vlc":              {"vlc", "vlc-media-player"},
	"telegram":         {"telegram", "telegram-desktop"},
	"telegramdesktop":  {"telegram"},
	"discord":          {"discord"},
	"notion":           {"notion"},
	"potplayer":        {"potplayer"},
	"bandizip":         {"bandizip"},
	"everything":       {"everything"},
	"notepad":          {"notepad-plus-plus", "notepad++"},
	"notepadplusplus":  {"notepad-plus-plus", "notepad++"},
	"dingtalk":         {"钉钉", "dingtalk"},
	"钉钉":               {"dingtalk"},
	"wecom":            {"企业微信", "wxwork"},
	"企业微信":             {"wecom", "wxwork"},
	"python":           {"python"},
	"nodejs":           {"nodejs", "node"},
	"postman":          {"postman"},
	"dbeaver":          {"dbeaver"},
	"wireshark":        {"wireshark"},
	"bitwarden":        {"bitwarden"},
	"1password":        {"1password"},
	"qbittorrent":      {"qbittorrent"},
	"tailscale":        {"tailscale"},
	"putty":            {"putty"},
	"winscp":           {"winscp"},
	"filezilla":        {"filezilla"},
	"obs":              {"obs-studio", "obs"},
	"obsstudio":        {"obs-studio", "obs"},
}

func normalizeTokenKey(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if lower == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var (
	aliasEquivOnce sync.Once
	aliasEquivMap  map[string][]string
)

func getAliasEquivMap() map[string][]string {
	aliasEquivOnce.Do(func() {
		// 构建基于 builtinIconAliases 的无向连通分量映射，使中英文别名（如 微信 <-> WeChat）双向互通
		adj := make(map[string]map[string]bool)
		addEdge := func(a, b string) {
			if a == "" || b == "" {
				return
			}
			if adj[a] == nil {
				adj[a] = make(map[string]bool)
			}
			if adj[b] == nil {
				adj[b] = make(map[string]bool)
			}
			adj[a][b] = true
			adj[b][a] = true
		}
		for k, vals := range builtinIconAliases {
			nk := normalizeTokenKey(k)
			for _, v := range vals {
				nv := normalizeTokenKey(v)
				addEdge(nk, nv)
			}
		}
		aliasEquivMap = make(map[string][]string, len(adj))
		for start := range adj {
			if _, done := aliasEquivMap[start]; done {
				continue
			}
			// BFS collecting full connected component
			comp := []string{start}
			visited := map[string]bool{start: true}
			for i := 0; i < len(comp); i++ {
				cur := comp[i]
				for nb := range adj[cur] {
					if !visited[nb] {
						visited[nb] = true
						comp = append(comp, nb)
					}
				}
			}
			for _, node := range comp {
				aliasEquivMap[node] = comp
			}
		}
	})
	return aliasEquivMap
}

func isGenericSegmentToken(norm string) bool {
	switch norm {
	case "", "win", "windows", "mac", "macos", "osx", "linux", "all",
		"x64", "x86", "arm64", "amd64", "32bit", "64bit", "x8664", "universal":
		return true
	default:
		return false
	}
}

// equivalentSoftwareNameKeys 生成软件名的归一化匹配键集合（含双向中英文别名），用于同平台跨源自动归并。
func equivalentSoftwareNameKeys(names ...string) map[string]bool {
	keys := make(map[string]bool)
	equiv := getAliasEquivMap()
	addKey := func(raw string) {
		norm := normalizeTokenKey(raw)
		if isGenericSegmentToken(norm) {
			return
		}
		keys[norm] = true
		if group, ok := equiv[norm]; ok {
			for _, g := range group {
				if !isGenericSegmentToken(g) {
					keys[g] = true
				}
			}
		}
	}

	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		addKey(name)
		if idx := strings.Index(name, "("); idx > 0 {
			addKey(name[:idx])
			if end := strings.Index(name[idx:], ")"); end > 1 {
				addKey(name[idx+1 : idx+end])
			}
		}
		for _, part := range strings.Split(name, "/") {
			addKey(part)
		}
	}
	return keys
}

func toKebabSlug(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func buildCandidateIconTokens(softwareName, sourceSoftwareID string) []string {
	seen := make(map[string]bool)
	var ordered []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		key := strings.ToLower(v)
		if !seen[key] {
			seen[key] = true
			ordered = append(ordered, v)
		}
	}

	add(softwareName)
	// Strip "(EnglishName)" or "A / B" segments
	if idx := strings.Index(softwareName, "("); idx > 0 {
		add(softwareName[:idx])
		if end := strings.Index(softwareName[idx:], ")"); end > 1 {
			add(softwareName[idx+1 : idx+end])
		}
	}
	for _, part := range strings.Split(softwareName, "/") {
		add(part)
	}

	if sourceSoftwareID != "" {
		cleanID := strings.TrimPrefix(strings.TrimPrefix(sourceSoftwareID, "qqsoft."), "360soft.")
		add(cleanID)
		if dot := strings.LastIndex(cleanID, "."); dot >= 0 && dot+1 < len(cleanID) {
			add(cleanID[dot+1:])
		}
	}

	// Expand normalized keys & kebab forms & builtin aliases
	snapshot := append([]string{}, ordered...)
	for _, item := range snapshot {
		if k := toKebabSlug(item); k != "" {
			add(k)
		}
		if norm := normalizeTokenKey(item); norm != "" {
			add(norm)
			if aliases, ok := builtinIconAliases[norm]; ok {
				for _, al := range aliases {
					add(al)
					if ak := toKebabSlug(al); ak != "" {
						add(ak)
					}
				}
			}
		}
	}

	return ordered
}

func (r *IconResolver) lookupCatalogIcon(softwareName, sourceSoftwareID string, tokens []string) string {
	if r.db == nil {
		return ""
	}
	var direct string
	if strings.TrimSpace(sourceSoftwareID) != "" {
		_ = r.db.QueryRow(`SELECT COALESCE(icon_url, '') FROM tool_sync_catalog WHERE id = ? AND icon_url != '' LIMIT 1`, sourceSoftwareID).Scan(&direct)
		if direct != "" {
			return direct
		}
	}

	// Build exact lower candidates
	lowerSeen := make(map[string]bool)
	var candidates []string
	for _, t := range tokens {
		lt := strings.ToLower(strings.TrimSpace(t))
		if lt != "" && !lowerSeen[lt] {
			lowerSeen[lt] = true
			candidates = append(candidates, lt)
		}
		if len(candidates) >= 12 {
			break
		}
	}
	if len(candidates) == 0 {
		return ""
	}

	placeholders := strings.Repeat("?,", len(candidates))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]interface{}, 0, len(candidates)*3)
	for _, c := range candidates {
		args = append(args, c)
	}
	for _, c := range candidates {
		args = append(args, c)
	}
	for _, c := range candidates {
		args = append(args, c)
	}

	query := fmt.Sprintf(`
		SELECT icon_url FROM tool_sync_catalog
		WHERE icon_url != '' AND (LOWER(name) IN (%s) OR LOWER(moniker) IN (%s) OR LOWER(id) IN (%s))
		ORDER BY CASE source WHEN 'qq_soft' THEN 1 WHEN '360_soft' THEN 2 ELSE 3 END
		LIMIT 1
	`, placeholders, placeholders, placeholders)

	var matched string
	if err := r.db.QueryRow(query, args...).Scan(&matched); err == nil && matched != "" {
		return matched
	}
	return ""
}

func (r *IconResolver) lookupCatalogHomepage(softwareName, sourceSoftwareID string) string {
	if r.db == nil {
		return ""
	}
	var hp string
	if strings.TrimSpace(sourceSoftwareID) != "" {
		_ = r.db.QueryRow(`SELECT COALESCE(homepage, '') FROM tool_sync_catalog WHERE id = ? AND homepage != '' LIMIT 1`, sourceSoftwareID).Scan(&hp)
		if hp != "" {
			return hp
		}
	}
	if strings.TrimSpace(softwareName) != "" {
		_ = r.db.QueryRow(`SELECT COALESCE(homepage, '') FROM tool_sync_catalog WHERE LOWER(name) = LOWER(?) AND homepage != '' LIMIT 1`, softwareName).Scan(&hp)
	}
	return strings.TrimSpace(hp)
}

type dashboardMetadataEntry struct {
	Aliases []string `json:"aliases"`
	Colors  struct {
		Dark  string `json:"dark"`
		Light string `json:"light"`
	} `json:"colors"`
	Base string `json:"base"`
}

func (r *IconResolver) ensureDashboardIndex(ctx context.Context) map[string]string {
	r.dashMu.Lock()
	if len(r.dashSlugMap) > 0 && time.Since(r.dashFetchedAt) < dashboardIndexTTL {
		copied := r.dashSlugMap
		r.dashMu.Unlock()
		return copied
	}
	r.dashMu.Unlock()

	if strings.TrimSpace(r.dashboardMetaURL) == "" {
		return nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, r.dashboardMetaURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		log.Printf("[IconResolver] Dashboard icons index fetch failed: %v", err)
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil
	}

	var parsed map[string]dashboardMetadataEntry
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}

	slugMap := make(map[string]string, len(parsed)*2)
	for slug, entry := range parsed {
		if norm := normalizeTokenKey(slug); norm != "" {
			if _, exists := slugMap[norm]; !exists {
				slugMap[norm] = slug
			}
		}
		if kebab := toKebabSlug(slug); kebab != "" {
			if _, exists := slugMap[kebab]; !exists {
				slugMap[kebab] = slug
			}
		}
		for _, alias := range entry.Aliases {
			if norm := normalizeTokenKey(alias); norm != "" {
				if _, exists := slugMap[norm]; !exists {
					slugMap[norm] = slug
				}
			}
		}
	}

	r.dashMu.Lock()
	r.dashSlugMap = slugMap
	r.dashFetchedAt = time.Now()
	r.dashMu.Unlock()
	return slugMap
}

func (r *IconResolver) lookupDashboardIconURL(ctx context.Context, tokens []string) string {
	slugMap := r.ensureDashboardIndex(ctx)
	if len(slugMap) == 0 || strings.TrimSpace(r.dashboardPNGBaseURL) == "" {
		return ""
	}
	base := strings.TrimRight(r.dashboardPNGBaseURL, "/")
	for _, tok := range tokens {
		if slug, ok := slugMap[toKebabSlug(tok)]; ok {
			return fmt.Sprintf("%s/%s.png", base, slug)
		}
		if slug, ok := slugMap[normalizeTokenKey(tok)]; ok {
			return fmt.Sprintf("%s/%s.png", base, slug)
		}
	}
	return ""
}

type itunesSearchResponse struct {
	ResultCount int `json:"resultCount"`
	Results     []struct {
		TrackName     string `json:"trackName"`
		BundleID      string `json:"bundleId"`
		ArtworkUrl512 string `json:"artworkUrl512"`
		ArtworkUrl100 string `json:"artworkUrl100"`
	} `json:"results"`
}

func (r *IconResolver) lookupITunesIconURL(ctx context.Context, softwareName, osName, source string, tokens []string) string {
	if strings.TrimSpace(r.itunesSearchURL) == "" {
		return ""
	}
	// 仅在 macOS / brew_cask 或非纯数字内部名时查询苹果商店
	isMac := strings.EqualFold(osName, "macOS") || strings.EqualFold(source, "brew_cask")
	term := strings.TrimSpace(softwareName)
	if idx := strings.Index(term, "("); idx > 0 {
		term = strings.TrimSpace(term[:idx])
	}
	if term == "" || (!isMac && len([]rune(term)) < 2) {
		return ""
	}

	u, err := url.Parse(r.itunesSearchURL)
	if err != nil {
		return ""
	}
	q := u.Query()
	q.Set("term", term)
	if isMac {
		q.Set("entity", "macSoftware")
	} else {
		q.Set("entity", "macSoftware")
	}
	q.Set("limit", "5")
	u.RawQuery = q.Encode()

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return ""
	}

	resp, err := r.client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		return ""
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ""
	}
	var data itunesSearchResponse
	if err := json.Unmarshal(body, &data); err != nil {
		return ""
	}

	normTargets := make(map[string]bool)
	for _, tok := range tokens {
		if norm := normalizeTokenKey(tok); norm != "" {
			normTargets[norm] = true
		}
	}

	for _, item := range data.Results {
		trackNorm := normalizeTokenKey(item.TrackName)
		if trackNorm == "" {
			continue
		}
		matched := normTargets[trackNorm]
		if !matched {
			for nt := range normTargets {
				if len(nt) >= 3 && (strings.HasPrefix(trackNorm, nt) || strings.HasPrefix(nt, trackNorm)) {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}

		art := strings.TrimSpace(item.ArtworkUrl512)
		if art == "" && item.ArtworkUrl100 != "" {
			art = strings.Replace(item.ArtworkUrl100, "100x100bb", "512x512bb", 1)
		}
		if art != "" {
			return art
		}
	}
	return ""
}

var (
	htmlLinkTagRegex = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	htmlAttrRegex    = regexp.MustCompile(`(?is)([a-z0-9_-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

func (r *IconResolver) extractHomepageIconCandidates(ctx context.Context, homepage string) []string {
	baseURL, err := url.Parse(strings.TrimSpace(homepage))
	if err != nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Host == "" {
		return nil
	}

	type scoredCandidate struct {
		url   string
		score int
	}
	var candidates []scoredCandidate

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, baseURL.String(), nil)
	if err == nil {
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")
		if resp, err := r.client.Do(req); err == nil {
			func() {
				defer resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					body, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
					htmlStr := string(body)
					if headEnd := strings.Index(strings.ToLower(htmlStr), "</head>"); headEnd > 0 {
						htmlStr = htmlStr[:headEnd]
					}
					for _, tag := range htmlLinkTagRegex.FindAllString(htmlStr, 50) {
						attrs := map[string]string{}
						for _, m := range htmlAttrRegex.FindAllStringSubmatch(tag, -1) {
							k := strings.ToLower(m[1])
							val := m[2]
							if val == "" {
								val = m[3]
							}
							if val == "" {
								val = m[4]
							}
							attrs[k] = strings.TrimSpace(val)
						}
						rel := strings.ToLower(attrs["rel"])
						href := attrs["href"]
						if href == "" || rel == "" || strings.Contains(rel, "mask-icon") {
							continue
						}
						score := 0
						switch {
						case strings.Contains(rel, "apple-touch-icon"):
							score = 100
						case rel == "icon" || strings.Contains(rel, "shortcut icon") || strings.Contains(rel, "fluid-icon"):
							score = 50
						default:
							continue
						}
						if sizes := strings.ToLower(attrs["sizes"]); sizes != "" {
							parts := strings.Split(sizes, "x")
							if px, err := strconv.Atoi(parts[0]); err == nil && px > 0 {
								if px > 512 {
									px = 512
								}
								score += px / 10
							}
						}
						if ref, err := url.Parse(href); err == nil {
							abs := baseURL.ResolveReference(ref).String()
							candidates = append(candidates, scoredCandidate{url: abs, score: score})
						}
					}
				}
			}()
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].score > candidates[j].score
	})

	seen := make(map[string]bool)
	var out []string
	for _, c := range candidates {
		if !seen[c.url] {
			seen[c.url] = true
			out = append(out, c.url)
		}
	}

	defaultFavicon := fmt.Sprintf("%s://%s/favicon.ico", baseURL.Scheme, baseURL.Host)
	if !seen[defaultFavicon] {
		out = append(out, defaultFavicon)
	}
	return out
}

