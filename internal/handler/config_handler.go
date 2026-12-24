package handler

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"

	"softweb/internal/config"
	"softweb/internal/downloader"
	"softweb/internal/netutil"
	"softweb/internal/scheduler"
)

const maskedSecretMarker = "********"

type ConfigHandler struct {
	configPath string
	cfg        *config.Config
	scheduler  *scheduler.Scheduler
}

func NewConfigHandler(configPath string, cfg *config.Config, scheduler *scheduler.Scheduler) *ConfigHandler {
	return &ConfigHandler{
		configPath: configPath,
		cfg:        cfg,
		scheduler:  scheduler,
	}
}

// ConfigDTO 用于安全传输给前端的配置对象（脱敏机密字段）
type ConfigDTO struct {
	Server struct {
		Host string `json:"host"`
		Port int    `json:"port"`
	} `json:"server"`
	Storage struct {
		RootDir         string `json:"root_dir"`
		IncomingDir     string `json:"incoming_dir"`
		DBPath          string `json:"db_path"`
		MaxUploadSizeMB int64  `json:"max_upload_size_mb"`
		IconsDir        string `json:"icons_dir"`
	} `json:"storage"`
	Sync struct {
		Cron                string `json:"cron"`
		Concurrency         int    `json:"concurrency"`
		KeepVersionsDefault int    `json:"keep_versions_default"`
		Proxy               string `json:"proxy"`
	} `json:"sync"`
	Sources struct {
		Soft360 struct {
			Enabled bool `json:"enabled"`
		} `json:"soft360"`
		QQSoft struct {
			Enabled bool `json:"enabled"`
		} `json:"qq_soft"`
		Winget struct {
			Enabled bool   `json:"enabled"`
			APIURL  string `json:"api_url"`
		} `json:"winget"`
		BrewCask struct {
			Enabled    bool   `json:"enabled"`
			ArchPolicy string `json:"arch_policy"`
		} `json:"brew_cask"`
	} `json:"sources"`
	Portal struct {
		VisiblePlatforms     []string `json:"visible_platforms"`
		DisplayVersionsLimit int      `json:"display_versions_limit"`
	} `json:"portal"`
	Notify struct {
		WeComWebhook      string `json:"wecom_webhook"`
		DingTalkWebhook   string `json:"dingtalk_webhook"`
		WeComConfigured   bool   `json:"wecom_configured"`
		DingConfigured    bool   `json:"dingtalk_configured"`
		EmailEnabled      bool   `json:"email_enabled"`
	} `json:"notify"`
}

func maskWebhookURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return maskedSecretMarker
	}
	q := u.Query()
	for k := range q {
		q.Set(k, maskedSecretMarker)
	}
	u.User = nil
	u.RawQuery = q.Encode()
	return u.String()
}

func maskProxyURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.User == nil {
		return trimmed
	}
	if _, hasPass := u.User.Password(); hasPass {
		u.User = url.UserPassword(u.User.Username(), maskedSecretMarker)
	}
	return u.String()
}

// GetPublicConfig 获取前台可见平台配置 (GET /api/v1/portal/config)
func (h *ConfigHandler) GetPublicConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		MethodNotAllowed(w, http.MethodGet)
		return
	}

	h.cfg.RLock()
	platforms := append([]string{}, h.cfg.Portal.VisiblePlatforms...)
	displayLimit := h.cfg.Portal.DisplayVersionsLimit
	h.cfg.RUnlock()

	if platforms == nil {
		platforms = []string{}
	}

	Success(w, map[string]interface{}{
		"visible_platforms":      platforms,
		"display_versions_limit": displayLimit,
	})
}

// GetConfig 获取当前系统配置 (GET /api/v1/admin/config)
func (h *ConfigHandler) GetConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		MethodNotAllowed(w, http.MethodGet)
		return
	}

	h.cfg.RLock()
	defer h.cfg.RUnlock()

	dto := ConfigDTO{}
	dto.Server.Host = h.cfg.Server.Host
	dto.Server.Port = h.cfg.Server.Port

	dto.Storage.RootDir = h.cfg.Storage.RootDir
	dto.Storage.IncomingDir = h.cfg.Storage.IncomingDir
	dto.Storage.DBPath = h.cfg.Storage.DBPath
	dto.Storage.MaxUploadSizeMB = h.cfg.Storage.MaxUploadSizeMB
	dto.Storage.IconsDir = h.cfg.Storage.IconsDir

	dto.Sync.Cron = h.cfg.Sync.Cron
	dto.Sync.Concurrency = h.cfg.Sync.Concurrency
	dto.Sync.KeepVersionsDefault = h.cfg.Sync.KeepVersionsDefault
	dto.Sync.Proxy = maskProxyURL(h.cfg.Sync.Proxy)

	dto.Sources.Soft360.Enabled = h.cfg.Sources.Soft360.Enabled
	dto.Sources.QQSoft.Enabled = h.cfg.Sources.QQSoft.Enabled
	dto.Sources.Winget.Enabled = h.cfg.Sources.Winget.Enabled
	dto.Sources.Winget.APIURL = strings.TrimSpace(h.cfg.Sources.Winget.APIURL)
	dto.Sources.BrewCask.Enabled = h.cfg.Sources.BrewCask.Enabled
	dto.Sources.BrewCask.ArchPolicy = config.NormalizeBrewArchPolicy(h.cfg.Sources.BrewCask.ArchPolicy)

	if h.cfg.Portal.VisiblePlatforms != nil {
		dto.Portal.VisiblePlatforms = append([]string{}, h.cfg.Portal.VisiblePlatforms...)
	} else {
		dto.Portal.VisiblePlatforms = []string{}
	}
	dto.Portal.DisplayVersionsLimit = h.cfg.Portal.DisplayVersionsLimit

	rawWeCom := strings.TrimSpace(h.cfg.Notify.WeComWebhook)
	if rawWeCom == "" {
		rawWeCom = strings.TrimSpace(h.cfg.Notify.WeCom.WebhookURL)
	}
	rawDing := strings.TrimSpace(h.cfg.Notify.DingTalkWebhook)
	if rawDing == "" {
		rawDing = strings.TrimSpace(h.cfg.Notify.DingTalk.WebhookURL)
	}
	dto.Notify.WeComConfigured = rawWeCom != ""
	dto.Notify.DingConfigured = rawDing != ""
	dto.Notify.WeComWebhook = maskWebhookURL(rawWeCom)
	dto.Notify.DingTalkWebhook = maskWebhookURL(rawDing)
	dto.Notify.EmailEnabled = h.cfg.Notify.Email.Enabled && strings.TrimSpace(h.cfg.Notify.Email.SMTPHost) != "" && len(h.cfg.Notify.Email.To) > 0

	Success(w, dto)
}

// UpdateConfig 保存并热应用系统配置 (PUT /api/v1/admin/config)
func (h *ConfigHandler) UpdateConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		MethodNotAllowed(w, "PUT, POST")
		return
	}

	var req ConfigDTO
	if err := DecodeJSON(w, r, &req); err != nil {
		BadRequest(w, "invalid json payload: "+err.Error())
		return
	}

	// Preserve existing secret values when the admin submits the unchanged masked display value
	h.cfg.RLock()
	existingProxy := h.cfg.Sync.Proxy
	existingWeCom := strings.TrimSpace(h.cfg.Notify.WeComWebhook)
	if existingWeCom == "" {
		existingWeCom = strings.TrimSpace(h.cfg.Notify.WeCom.WebhookURL)
	}
	existingDing := strings.TrimSpace(h.cfg.Notify.DingTalkWebhook)
	if existingDing == "" {
		existingDing = strings.TrimSpace(h.cfg.Notify.DingTalk.WebhookURL)
	}
	h.cfg.RUnlock()

	trimmedProxy := strings.TrimSpace(req.Sync.Proxy)
	if strings.Contains(trimmedProxy, maskedSecretMarker) {
		trimmedProxy = existingProxy
	}
	if trimmedProxy != "" {
		parsedProxy, err := url.Parse(trimmedProxy)
		if err != nil || parsedProxy.Host == "" {
			BadRequest(w, "代理地址格式无效，请使用如 http://127.0.0.1:7890 的完整 URL")
			return
		}
		scheme := strings.ToLower(parsedProxy.Scheme)
		if scheme != "http" && scheme != "https" && scheme != "socks5" && scheme != "socks5h" {
			BadRequest(w, "代理协议仅支持 http / https / socks5 / socks5h")
			return
		}
	}

	wingetAPIURL := strings.TrimSpace(req.Sources.Winget.APIURL)
	if wingetAPIURL != "" {
		if _, err := netutil.ValidateTargetURL(r.Context(), wingetAPIURL); err != nil {
			BadRequest(w, "Winget 聚合源 API URL 不合法或指向受限内网地址: "+err.Error())
			return
		}
	}

	wecomURL := strings.TrimSpace(req.Notify.WeComWebhook)
	if strings.Contains(wecomURL, maskedSecretMarker) {
		wecomURL = existingWeCom
	} else if wecomURL != "" {
		if _, err := netutil.ValidateTargetURL(r.Context(), wecomURL); err != nil {
			BadRequest(w, "企业微信 Webhook 地址不合法或指向内网地址: "+err.Error())
			return
		}
	}

	dingtalkURL := strings.TrimSpace(req.Notify.DingTalkWebhook)
	if strings.Contains(dingtalkURL, maskedSecretMarker) {
		dingtalkURL = existingDing
	} else if dingtalkURL != "" {
		if _, err := netutil.ValidateTargetURL(r.Context(), dingtalkURL); err != nil {
			BadRequest(w, "钉钉 Webhook 地址不合法或指向内网地址: "+err.Error())
			return
		}
	}

	h.cfg.Lock()
	defer h.cfg.Unlock()

	// 1. 验证关键参数
	if req.Sync.Concurrency <= 0 {
		req.Sync.Concurrency = 3
	}
	if req.Sync.Concurrency > 10 {
		req.Sync.Concurrency = 10
	}
	if req.Sync.KeepVersionsDefault <= 0 {
		req.Sync.KeepVersionsDefault = 2
	}
	if req.Sync.KeepVersionsDefault > 100 {
		req.Sync.KeepVersionsDefault = 100
	}
	if req.Sync.Cron == "" {
		req.Sync.Cron = "0 2 * * *"
	}
	if req.Portal.DisplayVersionsLimit < 0 {
		req.Portal.DisplayVersionsLimit = 0
	}
	if req.Portal.DisplayVersionsLimit > 100 {
		req.Portal.DisplayVersionsLimit = 100
	}

	// 2. 更新内存对象
	h.cfg.Sync.Cron = req.Sync.Cron
	h.cfg.Sync.Concurrency = req.Sync.Concurrency
	h.cfg.Sync.KeepVersionsDefault = req.Sync.KeepVersionsDefault
	h.cfg.Sync.Proxy = trimmedProxy

	h.cfg.Sources.Soft360.Enabled = req.Sources.Soft360.Enabled
	h.cfg.Sources.QQSoft.Enabled = req.Sources.QQSoft.Enabled
	h.cfg.Sources.Winget.Enabled = req.Sources.Winget.Enabled
	h.cfg.Sources.Winget.APIURL = wingetAPIURL
	h.cfg.Sources.BrewCask.Enabled = req.Sources.BrewCask.Enabled
	h.cfg.Sources.BrewCask.ArchPolicy = config.NormalizeBrewArchPolicy(req.Sources.BrewCask.ArchPolicy)

	if req.Portal.VisiblePlatforms != nil {
		h.cfg.Portal.VisiblePlatforms = config.NormalizeVisiblePlatforms(req.Portal.VisiblePlatforms)
	}
	h.cfg.Portal.DisplayVersionsLimit = req.Portal.DisplayVersionsLimit

	h.cfg.Notify.WeComWebhook = wecomURL
	h.cfg.Notify.WeCom.WebhookURL = wecomURL
	h.cfg.Notify.WeCom.Enabled = wecomURL != ""
	h.cfg.Notify.DingTalkWebhook = dingtalkURL
	h.cfg.Notify.DingTalk.WebhookURL = dingtalkURL
	h.cfg.Notify.DingTalk.Enabled = dingtalkURL != ""

	// 3. 安全写回磁盘 config.yaml（复用统一 Config.SaveLocked 互斥写盘）
	targetConfigPath := h.configPath
	if targetConfigPath == "" {
		targetConfigPath = h.cfg.ConfigPath
	}
	if targetConfigPath == "" {
		targetConfigPath = "config.yaml"
	}
	h.cfg.ConfigPath = targetConfigPath
	if err := h.cfg.SaveLocked(); err != nil {
		ServerError(w, "failed to write config.yaml to disk: "+err.Error())
		return
	}

	// 4. 通知调度器重置 Cron，同时通知下载器热切换并发槽位与连接池代理
	if h.scheduler != nil {
		h.scheduler.ReloadCron()
	}
	downloader.ReloadConfig()

	log.Printf("[ConfigHandler] Configuration successfully updated and saved to %s", targetConfigPath)
	SuccessMsg(w, fmt.Sprintf("系统配置已成功保存并立即生效（已安全写回 %s）", targetConfigPath), nil)
}
