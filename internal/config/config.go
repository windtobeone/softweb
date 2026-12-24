package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"gopkg.in/yaml.v3"
)

type ServerConfig struct {
	Port              int      `yaml:"port"`
	Host              string   `yaml:"host"`
	TrustProxyHeaders bool     `yaml:"trust_proxy_headers"`
	TrustedProxyCIDRs []string `yaml:"trusted_proxy_cidrs"`
	AllowedCIDRs      []string `yaml:"allowed_cidrs"`
}

type AuthConfig struct {
	AdminUser     string `yaml:"admin_user"`
	AdminPass     string `yaml:"admin_pass"`
	AdminToken    string `yaml:"admin_token"`
	SessionSecret string `yaml:"session_secret"`
}

type StorageConfig struct {
	RootDir         string `yaml:"root_dir"`
	IncomingDir     string `yaml:"incoming_dir"`
	DBPath          string `yaml:"db_path"`
	MaxUploadSizeMB int64  `yaml:"max_upload_size_mb"`
	IconsDir        string `yaml:"icons_dir"`
}

// SyncConfig 自动化同步全局调度配置
type SyncConfig struct {
	Cron                string `yaml:"cron"`                  // Cron 表达式, 如 "0 2 * * *"
	Concurrency         int    `yaml:"concurrency"`           // 最大并发下载任务数
	KeepVersionsDefault int    `yaml:"keep_versions_default"` // 默认历史版本保留数
	Proxy               string `yaml:"proxy"`                 // 可选备用代理: "http://127.0.0.1:7890" 或 SOCKS5
}

// WingetSourceConfig Winget 仓库配置
type WingetSourceConfig struct {
	Enabled  bool   `yaml:"enabled"`
	APIURL   string `yaml:"api_url"`   // 云端静态聚合源地址 (如 https://your-domain.com/winget.json.gz)，留空则走本地 Git
	RepoURL  string `yaml:"repo_url"`
	CacheDir string `yaml:"cache_dir"`
}

// BrewCaskSourceConfig Homebrew Cask 镜像配置
type BrewCaskSourceConfig struct {
	Enabled    bool   `yaml:"enabled"`
	APIURL     string `yaml:"api_url"`
	ArchPolicy string `yaml:"arch_policy"` // "both" (默认双架构), "arm64" (仅 Apple Silicon), "x64" (仅 Intel)
}

// NormalizeBrewArchPolicy 将 Homebrew 架构下载策略归一化为 "both" / "arm64" / "x64"。
func NormalizeBrewArchPolicy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "arm64", "apple", "apple_silicon", "m":
		return "arm64"
	case "x64", "intel", "amd64", "x86_64":
		return "x64"
	default:
		return "both"
	}
}

// QQSoftSourceConfig 腾讯软件中心官方源配置
type QQSoftSourceConfig struct {
	Enabled bool `yaml:"enabled"`
}

// Soft360SourceConfig 360软件宝库官方源配置
type Soft360SourceConfig struct {
	Enabled bool `yaml:"enabled"`
}

// SourcesConfig 多平台数据源配置
type SourcesConfig struct {
	Winget   WingetSourceConfig   `yaml:"winget"`
	BrewCask BrewCaskSourceConfig `yaml:"brew_cask"`
	QQSoft   QQSoftSourceConfig   `yaml:"qq_soft"`
	Soft360  Soft360SourceConfig  `yaml:"soft360"`
}


// WebhookConfig 内部通信 Webhook 配置
type WebhookConfig struct {
	SoftWebIngestURL string `yaml:"softweb_ingest_url"`
	InternalSecret   string `yaml:"internal_secret"`
}

// WeComNotifyConfig 企业微信机器人配置
type WeComNotifyConfig struct {
	Enabled    bool   `yaml:"enabled"`
	WebhookURL string `yaml:"webhook_url"`
}

// DingTalkNotifyConfig 钉钉机器人配置
type DingTalkNotifyConfig struct {
	Enabled    bool   `yaml:"enabled"`
	WebhookURL string `yaml:"webhook_url"`
}

// EmailNotifyConfig 邮件通知配置
type EmailNotifyConfig struct {
	Enabled  bool     `yaml:"enabled"`
	SMTPHost string   `yaml:"smtp_host"`
	SMTPPort int      `yaml:"smtp_port"`
	Username string   `yaml:"username"`
	Password string   `yaml:"password"`
	From     string   `yaml:"from"`
	To       []string `yaml:"to"`
}

// NotifyConfig 告警推送配置
type NotifyConfig struct {
	WeComWebhook    string               `yaml:"wecom_webhook"` // 兼容扁平字段
	DingTalkWebhook string               `yaml:"dingtalk_webhook"`
	WeCom           WeComNotifyConfig    `yaml:"wecom"`
	DingTalk        DingTalkNotifyConfig `yaml:"dingtalk"`
	Email           EmailNotifyConfig    `yaml:"email"`
}


type PortalConfig struct {
	VisiblePlatforms     []string `yaml:"visible_platforms"`
	DisplayVersionsLimit int      `yaml:"display_versions_limit"`
}

type Config struct {
	mu         sync.RWMutex  `yaml:"-"`
	ConfigPath string        `yaml:"-"`
	Server     ServerConfig  `yaml:"server"`
	Auth       AuthConfig    `yaml:"auth"`
	Storage    StorageConfig `yaml:"storage"`
	Sync       SyncConfig    `yaml:"sync"`
	Sources    SourcesConfig `yaml:"sources"`
	Portal     PortalConfig  `yaml:"portal"`
	Webhook    WebhookConfig `yaml:"webhook"`
	Notify     NotifyConfig  `yaml:"notify"`
}

// NormalizeVisiblePlatforms filters and orders supported portal platform identifiers.
func NormalizeVisiblePlatforms(raw []string) []string {
	allowed := map[string]string{
		"windows": "Windows",
		"win":     "Windows",
		"macos":   "macOS",
		"mac":     "macOS",
		"darwin":  "macOS",
		"linux":   "Linux",
	}
	order := []string{"Windows", "macOS", "Linux"}
	selected := make(map[string]bool)
	for _, item := range raw {
		if canonical, ok := allowed[strings.ToLower(strings.TrimSpace(item))]; ok {
			selected[canonical] = true
		}
	}
	res := make([]string, 0, len(selected))
	for _, p := range order {
		if selected[p] {
			res = append(res, p)
		}
	}
	return res
}

func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			Port:              8080,
			Host:              "0.0.0.0",
			TrustProxyHeaders: false,
			AllowedCIDRs: []string{
				"127.0.0.0/8",
				"::1/128",
				"10.0.0.0/8",
				"172.16.0.0/12",
				"192.168.0.0/16",
			},
		},
		Auth: AuthConfig{
			AdminUser:     "admin",
			AdminPass:     "",
			AdminToken:    "",
			SessionSecret: "",
		},
		Storage: StorageConfig{
			RootDir:         "./storage/local-software-files",
			IncomingDir:     "./storage/incoming",
			DBPath:          "./storage/db/soft.db",
			MaxUploadSizeMB: 4096, // 4GB
			IconsDir:        "./storage/icons",
		},
		Sync: SyncConfig{
			Cron:                "0 2 * * *",
			Concurrency:         3,
			KeepVersionsDefault: 2,
			Proxy:               "",
		},
		Sources: SourcesConfig{
			Winget: WingetSourceConfig{
				Enabled:  true,
				RepoURL:  "https://github.com/microsoft/winget-pkgs.git",
				CacheDir: "./storage/cache/winget-pkgs",
			},
			BrewCask: BrewCaskSourceConfig{
				Enabled:    true,
				APIURL:     "https://mirrors.tuna.tsinghua.edu.cn/homebrew-bottles/api/cask.json",
				ArchPolicy: "both",
			},
		},
		Portal: PortalConfig{
			VisiblePlatforms:     []string{"Windows", "macOS"},
			DisplayVersionsLimit: 3,
		},
		Webhook: WebhookConfig{
			SoftWebIngestURL: "http://127.0.0.1:8080/api/v1/internal/package/ingest",
			InternalSecret:   "",
		},
		Notify: NotifyConfig{
			WeComWebhook:    "",
			DingTalkWebhook: "",
		},
	}
}

func (c *Config) Lock() {
	if c != nil {
		c.mu.Lock()
	}
}

func (c *Config) Unlock() {
	if c != nil {
		c.mu.Unlock()
	}
}

func (c *Config) RLock() {
	if c != nil {
		c.mu.RLock()
	}
}

func (c *Config) RUnlock() {
	if c != nil {
		c.mu.RUnlock()
	}
}

// GetProxy 线程安全读取当前代理配置。
func (c *Config) GetProxy() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return strings.TrimSpace(c.Sync.Proxy)
}

// GetBrewArchPolicy 线程安全读取 Homebrew Cask 架构下载策略（"both" / "arm64" / "x64"）。
func (c *Config) GetBrewArchPolicy() string {
	if c == nil {
		return "both"
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return NormalizeBrewArchPolicy(c.Sources.BrewCask.ArchPolicy)
}

// GetConcurrency 线程安全读取当前并发下载数（最小为 1，默认 3）。
func (c *Config) GetConcurrency() int {
	if c == nil {
		return 3
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.Sync.Concurrency <= 0 {
		return 3
	}
	return c.Sync.Concurrency
}

// DynamicProxyFunc 返回按当前热配置实时解析代理的 http.Transport Proxy 函数。
func DynamicProxyFunc(cfg *Config) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		if cfg != nil {
			if proxyStr := cfg.GetProxy(); proxyStr != "" {
				if u, err := url.Parse(proxyStr); err == nil {
					return u, nil
				}
			}
		}
		return http.ProxyFromEnvironment(req)
	}
}

// SanitizePathSegment sanitizes a single path segment (version, arch, filename part)
// to prevent directory traversal (/, \, ..) and control character injection.
func SanitizePathSegment(raw, fallback string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for _, r := range trimmed {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('_')
		default:
			b.WriteRune('_')
		}
	}
	cleaned := strings.ReplaceAll(b.String(), "..", "_")
	cleaned = strings.Trim(cleaned, "._- ")
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return fallback
	}
	return cleaned
}

// resolveNearestExistingEval walks up targetPath until it finds an existing ancestor
// so symlinked parent directories cannot be bypassed when validating not-yet-created files.
func resolveNearestExistingEval(absPath string) string {
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		return resolved
	}
	var tail []string
	cur := absPath
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return absPath
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Join(parts...)
		}
	}
}

// IsPathWithinBase 校验目标路径是否严格位于允许基目录之内，防止目录穿越与符号链接逃逸。
func IsPathWithinBase(targetPath, basePath string) bool {
	if strings.TrimSpace(targetPath) == "" || strings.TrimSpace(basePath) == "" {
		return false
	}
	absBase, err := filepath.Abs(basePath)
	if err != nil {
		return false
	}
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return false
	}
	absBase = resolveNearestExistingEval(absBase)
	absTarget = resolveNearestExistingEval(absTarget)
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func generateRandomHex(numBytes int) string {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err))
	}
	return hex.EncodeToString(b)
}

func isWeakPlaceholderSecret(s string) bool {
	trimmed := strings.TrimSpace(s)
	return trimmed == "" ||
		trimmed == "softweb-internal-secret-change-in-prod-2026" ||
		trimmed == "softweb-secure-internal-secret-token" ||
		trimmed == "CHANGE_ME"
}

// SaveLocked 在调用方已持有 c.mu 锁的前提下原子且安全（0600）写回配置文件。
func (c *Config) SaveLocked() error {
	path := c.ConfigPath
	if path == "" {
		path = "config.yaml"
	}
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0750); err != nil {
			return err
		}
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	if dir == "" {
		dir = "."
	}
	tmp, err := os.CreateTemp(dir, ".config-*.yaml.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func LoadConfig(path string) (*Config, error) {
	cfg := DefaultConfig()
	cfg.ConfigPath = path

	if path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			if err := yaml.Unmarshal(data, cfg); err != nil {
				return nil, fmt.Errorf("failed to parse config file: %w", err)
			}
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("failed to read config file: %w", err)
		}
	}

	// Environment variable overrides
	if portStr := os.Getenv("SOFTWEB_SERVER_PORT"); portStr != "" {
		if p, err := strconv.Atoi(portStr); err == nil {
			cfg.Server.Port = p
		}
	}
	if host := os.Getenv("SOFTWEB_SERVER_HOST"); host != "" {
		cfg.Server.Host = host
	}
	if trustProxy := os.Getenv("SOFTWEB_TRUST_PROXY"); trustProxy != "" {
		cfg.Server.TrustProxyHeaders = strings.ToLower(trustProxy) == "true" || trustProxy == "1"
	}
	if cidrs := os.Getenv("SOFTWEB_ALLOWED_CIDRS"); cidrs != "" {
		var parsed []string
		for _, item := range strings.Split(cidrs, ",") {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				parsed = append(parsed, trimmed)
			}
		}
		if len(parsed) > 0 {
			cfg.Server.AllowedCIDRs = parsed
		}
	}
	if wingetAPI := os.Getenv("SOFTWEB_WINGET_API_URL"); wingetAPI != "" {
		cfg.Sources.Winget.APIURL = strings.TrimSpace(wingetAPI)
	}
	if wingetCache := os.Getenv("SOFTWEB_WINGET_CACHE_DIR"); wingetCache != "" {
		cfg.Sources.Winget.CacheDir = strings.TrimSpace(wingetCache)
	}
	if trustedProxies := os.Getenv("SOFTWEB_TRUSTED_PROXIES"); trustedProxies != "" {
		var parsed []string
		for _, item := range strings.Split(trustedProxies, ",") {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				parsed = append(parsed, trimmed)
			}
		}
		cfg.Server.TrustedProxyCIDRs = parsed
	}
	if limitStr := os.Getenv("SOFTWEB_DISPLAY_VERSIONS_LIMIT"); limitStr != "" {
		if n, err := strconv.Atoi(limitStr); err == nil && n >= 0 {
			cfg.Portal.DisplayVersionsLimit = n
		}
	}
	if user := os.Getenv("SOFTWEB_ADMIN_USER"); user != "" {
		cfg.Auth.AdminUser = user
	}
	if pass := os.Getenv("SOFTWEB_ADMIN_PASS"); pass != "" {
		cfg.Auth.AdminPass = pass
	}
	if token := os.Getenv("SOFTWEB_ADMIN_TOKEN"); token != "" {
		cfg.Auth.AdminToken = token
	}
	if secret := os.Getenv("SOFTWEB_SESSION_SECRET"); secret != "" {
		cfg.Auth.SessionSecret = secret
	}
	if root := os.Getenv("SOFTWEB_STORAGE_ROOT"); root != "" {
		cfg.Storage.RootDir = root
	}
	if incoming := os.Getenv("SOFTWEB_INCOMING_DIR"); incoming != "" {
		cfg.Storage.IncomingDir = incoming
	}
	if iconsDir := os.Getenv("SOFTWEB_ICONS_DIR"); iconsDir != "" {
		cfg.Storage.IconsDir = iconsDir
	}
	if db := os.Getenv("SOFTWEB_DB_PATH"); db != "" {
		cfg.Storage.DBPath = db
	}
	if secret := os.Getenv("SOFTWEB_INTERNAL_SECRET"); secret != "" {
		cfg.Webhook.InternalSecret = secret
	}
	if proxy := os.Getenv("SOFTWEB_SYNC_PROXY"); proxy != "" {
		cfg.Sync.Proxy = proxy
	}
	if brewArch := os.Getenv("SOFTWEB_BREW_ARCH_POLICY"); brewArch != "" {
		cfg.Sources.BrewCask.ArchPolicy = brewArch
	}
	cfg.Sources.BrewCask.ArchPolicy = NormalizeBrewArchPolicy(cfg.Sources.BrewCask.ArchPolicy)

	// 自动为缺失或占位默认密钥生成 CSPRNG 32 字节强密钥（Fail-Closed）
	secretsRotated := false
	if isWeakPlaceholderSecret(cfg.Auth.SessionSecret) {
		cfg.Auth.SessionSecret = generateRandomHex(32)
		secretsRotated = true
	}
	if isWeakPlaceholderSecret(cfg.Webhook.InternalSecret) {
		cfg.Webhook.InternalSecret = generateRandomHex(32)
		secretsRotated = true
	}
	if secretsRotated && path != "" {
		if _, statErr := os.Stat(path); statErr == nil {
			_ = cfg.SaveLocked()
		}
	}

	// Ensure directories exist
	if err := os.MkdirAll(cfg.Storage.RootDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create storage root directory %s: %w", cfg.Storage.RootDir, err)
	}
	if err := os.MkdirAll(cfg.Storage.IncomingDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create incoming directory %s: %w", cfg.Storage.IncomingDir, err)
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Storage.DBPath), 0755); err != nil {
		return nil, fmt.Errorf("failed to create db directory %s: %w", filepath.Dir(cfg.Storage.DBPath), err)
	}
	if err := os.MkdirAll(cfg.Storage.IconsDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create icons directory %s: %w", cfg.Storage.IconsDir, err)
	}
	if cfg.Sources.Winget.CacheDir != "" {
		if err := os.MkdirAll(cfg.Sources.Winget.CacheDir, 0755); err != nil {
			return nil, fmt.Errorf("failed to create winget cache directory %s: %w", cfg.Sources.Winget.CacheDir, err)
		}
	}

	return cfg, nil
}
