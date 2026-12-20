package handler

import (
	"crypto/subtle"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"softweb/internal/config"
	"softweb/internal/middleware"
)

const (
	loginRateWindow       = 10 * time.Minute
	loginMaxFailures      = 10
	loginLimiterMaxKeys   = 4096
	minAdminPasswordChars = 10
)

type loginAttemptRecord struct {
	failures    int
	windowStart time.Time
	lockedUntil time.Time
}

type loginRateLimiter struct {
	mu      sync.Mutex
	records map[string]*loginAttemptRecord
}

func newLoginRateLimiter() *loginRateLimiter {
	return &loginRateLimiter{
		records: make(map[string]*loginAttemptRecord),
	}
}

func (l *loginRateLimiter) checkBlocked(ip string) (bool, int) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	rec, ok := l.records[ip]
	if !ok {
		return false, 0
	}
	if !rec.lockedUntil.IsZero() && now.Before(rec.lockedUntil) {
		sec := int(time.Until(rec.lockedUntil).Seconds())
		if sec < 1 {
			sec = 1
		}
		return true, sec
	}
	if now.Sub(rec.windowStart) > loginRateWindow {
		delete(l.records, ip)
	}
	return false, 0
}

func (l *loginRateLimiter) recordFailure(ip string) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.records) >= loginLimiterMaxKeys {
		for k, r := range l.records {
			if now.Sub(r.windowStart) > loginRateWindow && now.After(r.lockedUntil) {
				delete(l.records, k)
			}
		}
		if len(l.records) >= loginLimiterMaxKeys {
			l.records = make(map[string]*loginAttemptRecord)
		}
	}
	rec, ok := l.records[ip]
	if !ok || now.Sub(rec.windowStart) > loginRateWindow {
		rec = &loginAttemptRecord{windowStart: now}
		l.records[ip] = rec
	}
	rec.failures++
	if rec.failures >= loginMaxFailures {
		rec.lockedUntil = now.Add(loginRateWindow)
	}
}

func (l *loginRateLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.records, ip)
}

type AuthHandler struct {
	cfg      *config.Config
	sessions *middleware.SessionStore
	ipFilter *middleware.IPFilter
	limiter  *loginRateLimiter
}

func NewAuthHandler(cfg *config.Config, sessions *middleware.SessionStore, ipFilters ...*middleware.IPFilter) *AuthHandler {
	var ipf *middleware.IPFilter
	if len(ipFilters) > 0 {
		ipf = ipFilters[0]
	}
	return &AuthHandler{
		cfg:      cfg,
		sessions: sessions,
		ipFilter: ipf,
		limiter:  newLoginRateLimiter(),
	}
}

func (h *AuthHandler) clientIP(r *http.Request) string {
	if h.ipFilter != nil {
		return h.ipFilter.GetClientIP(r)
	}
	return r.RemoteAddr
}

func (h *AuthHandler) isSecureRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	if h.ipFilter != nil && h.ipFilter.IsTrustedProxyRequest(r) {
		proto := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")))
		if proto == "https" {
			return true
		}
	}
	return false
}

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	ip := h.clientIP(r)
	if blocked, retrySec := h.limiter.checkBlocked(ip); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(retrySec))
		JSONResponse(w, http.StatusTooManyRequests, 429,
			fmt.Sprintf("登录尝试过于频繁，请在 %d 秒后重试", retrySec), nil)
		return
	}

	var req LoginRequest
	if err := DecodeJSON(w, r, &req); err != nil {
		BadRequest(w, "无效的请求参数")
		return
	}

	h.cfg.RLock()
	adminUser := h.cfg.Auth.AdminUser
	adminPass := h.cfg.Auth.AdminPass
	h.cfg.RUnlock()

	if adminPass == "" {
		Unauthorized(w, "管理员密码尚未初始化，请通过 SOFTWEB_ADMIN_PASS 或 config.yaml 配置后重试")
		return
	}

	userOK := subtle.ConstantTimeCompare([]byte(req.Username), []byte(adminUser)) == 1
	passOK, needsUpgrade := middleware.VerifyPassword(req.Password, adminPass)
	if !userOK || !passOK {
		h.limiter.recordFailure(ip)
		Unauthorized(w, "用户名或密码错误")
		return
	}
	h.limiter.reset(ip)

	// Transparently upgrade legacy plaintext password to salted PBKDF2-HMAC-SHA256 hash on login
	if needsUpgrade {
		if hashed, err := middleware.HashPassword(req.Password); err == nil {
			h.cfg.Lock()
			if h.cfg.Auth.AdminPass == adminPass {
				h.cfg.Auth.AdminPass = hashed
				if saveErr := h.cfg.SaveLocked(); saveErr != nil {
					log.Printf("[Auth] Warning: failed to persist upgraded password hash: %v", saveErr)
				}
			}
			h.cfg.Unlock()
		}
	}

	token := h.sessions.GenerateSessionToken(req.Username)
	if token == "" {
		ServerError(w, "会话密钥未初始化，无法签发登录会话")
		return
	}

	// Set HttpOnly Cookie (with Secure flag automatically enabled behind TLS / HTTPS reverse proxy)
	http.SetCookie(w, &http.Cookie{
		Name:     middleware.SessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   86400, // 24 hours
		HttpOnly: true,
		Secure:   h.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
	})

	SuccessMsg(w, "登录成功", map[string]interface{}{
		"username": req.Username,
	})
}

func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	if token := h.sessions.ExtractTokenFromRequest(r); token != "" && h.sessions.ValidateToken(token) {
		h.sessions.DestroySession(token)
	}

	http.SetCookie(w, &http.Cookie{
		Name:     middleware.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
	})

	SuccessMsg(w, "已成功登出", nil)
}

func (h *AuthHandler) CheckAuth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		MethodNotAllowed(w, http.MethodGet)
		return
	}

	if h.sessions.IsRequestAuthenticated(r) {
		h.cfg.RLock()
		adminUser := h.cfg.Auth.AdminUser
		h.cfg.RUnlock()
		Success(w, map[string]interface{}{
			"authenticated": true,
			"username":      adminUser,
		})
		return
	}

	Unauthorized(w, "未登录或登录已过期")
}

type ChangePasswordRequest struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

func (h *AuthHandler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w, http.MethodPost)
		return
	}

	var req ChangePasswordRequest
	if err := DecodeJSON(w, r, &req); err != nil {
		BadRequest(w, "无效的请求参数")
		return
	}

	if len(req.NewPassword) < minAdminPasswordChars {
		BadRequest(w, fmt.Sprintf("新密码长度不能少于 %d 位字符", minAdminPasswordChars))
		return
	}

	if req.NewPassword == req.OldPassword {
		BadRequest(w, "新密码不能与原密码相同")
		return
	}

	h.cfg.Lock()
	oldOK, _ := middleware.VerifyPassword(req.OldPassword, h.cfg.Auth.AdminPass)
	if !oldOK {
		h.cfg.Unlock()
		BadRequest(w, "原密码输入错误")
		return
	}

	hashedNew, err := middleware.HashPassword(req.NewPassword)
	if err != nil {
		h.cfg.Unlock()
		ServerError(w, "密码加密失败")
		return
	}

	h.cfg.Auth.AdminPass = hashedNew
	err = h.cfg.SaveLocked()
	h.cfg.Unlock()
	if err != nil {
		ServerError(w, "保存新密码至配置文件失败: "+err.Error())
		return
	}

	// 销毁当前请求会话并清除浏览器 Cookie（同时因 SessionStore 密钥绑定了最新密码哈希，所有其他设备历史会话已自动失效）
	if token := h.sessions.ExtractTokenFromRequest(r); token != "" {
		h.sessions.DestroySession(token)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     middleware.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
	})

	SuccessMsg(w, "密码修改成功，请使用新密码重新登录", nil)
}
