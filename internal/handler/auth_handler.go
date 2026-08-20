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

	if req.Username != h.cfg.Auth.AdminUser || req.Password != h.cfg.Auth.AdminPass {
		Unauthorized(w, "用户名或密码错误")
		return
	}

	token := h.sessions.GenerateSessionToken(req.Username)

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
	cookie, err := r.Cookie(middleware.SessionCookieName)
	if err == nil && cookie.Value != "" {
		h.sessions.DestroySession(cookie.Value)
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
	// Check if authenticated
	cookie, err := r.Cookie(middleware.SessionCookieName)
	token := r.Header.Get("X-Admin-Token")
	if token == "" && err == nil {
		token = cookie.Value
	}

	if h.sessions.ValidateToken(token) {
		Success(w, map[string]interface{}{
			"authenticated": true,
			"username":      h.cfg.Auth.AdminUser,
		})
		return
	}

	Unauthorized(w, "未登录或登录已过期")
}
