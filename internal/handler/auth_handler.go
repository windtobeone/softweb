package handler

import (
	"encoding/json"
	"net/http"

	"softweb/internal/config"
	"softweb/internal/middleware"
)

type AuthHandler struct {
	cfg      *config.Config
	sessions *middleware.SessionStore
}

func NewAuthHandler(cfg *config.Config, sessions *middleware.SessionStore) *AuthHandler {
	return &AuthHandler{
		cfg:      cfg,
		sessions: sessions,
	}
}

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		BadRequest(w, "Method not allowed")
		return
	}

	var req LoginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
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
	if req.Username != adminUser || req.Password != adminPass {
		Unauthorized(w, "用户名或密码错误")
		return
	}

	token := h.sessions.GenerateSessionToken(req.Username)
	if token == "" {
		ServerError(w, "会话密钥未初始化，无法签发登录会话")
		return
	}

	// Set HttpOnly Cookie
	http.SetCookie(w, &http.Cookie{
		Name:     middleware.SessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   86400, // 24 hours
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})

	SuccessMsg(w, "登录成功", map[string]interface{}{
		"token":    token,
		"username": req.Username,
	})
}

func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	if token := h.sessions.ExtractTokenFromRequest(r); token != "" {
		h.sessions.DestroySession(token)
	}

	http.SetCookie(w, &http.Cookie{
		Name:     middleware.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
	})

	SuccessMsg(w, "已成功登出", nil)
}

func (h *AuthHandler) CheckAuth(w http.ResponseWriter, r *http.Request) {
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
		BadRequest(w, "Method not allowed")
		return
	}

	var req ChangePasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		BadRequest(w, "无效的请求参数")
		return
	}

	h.cfg.Lock()
	if req.OldPassword != h.cfg.Auth.AdminPass {
		h.cfg.Unlock()
		BadRequest(w, "原密码输入错误")
		return
	}

	if len(req.NewPassword) < 5 {
		h.cfg.Unlock()
		BadRequest(w, "新密码长度不能少于5位字符")
		return
	}

	if req.NewPassword == req.OldPassword {
		h.cfg.Unlock()
		BadRequest(w, "新密码不能与原密码相同")
		return
	}

	h.cfg.Auth.AdminPass = req.NewPassword
	err := h.cfg.SaveLocked()
	h.cfg.Unlock()
	if err != nil {
		ServerError(w, "保存新密码至配置文件失败: "+err.Error())
		return
	}

	// 销毁当前请求会话并清除浏览器 Cookie（同时因 SessionStore 密钥绑定了最新密码，所有其他设备历史会话已自动失效）
	if token := h.sessions.ExtractTokenFromRequest(r); token != "" {
		h.sessions.DestroySession(token)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     middleware.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
	})

	SuccessMsg(w, "密码修改成功，请使用新密码重新登录", nil)
}
