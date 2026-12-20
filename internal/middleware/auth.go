package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"softweb/internal/config"
)

const (
	SessionCookieName    = "softweb_session"
	sessionPurposePrefix = "softweb-session:v1:"
)

type SessionStore struct {
	mu        sync.RWMutex
	destroyed map[string]time.Time
	cfg       *config.Config
}

func NewSessionStore(cfg *config.Config) *SessionStore {
	store := &SessionStore{
		destroyed: make(map[string]time.Time),
		cfg:       cfg,
	}

	// Periodic cleanup of expired destroyed sessions
	go func() {
		ticker := time.NewTicker(30 * time.Minute)
		for range ticker.C {
			store.cleanup()
		}
	}()

	return store
}

func (s *SessionStore) cleanup() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for token, exp := range s.destroyed {
		if now.After(exp) {
			delete(s.destroyed, token)
		}
	}
}

func (s *SessionStore) signingKey() []byte {
	if s.cfg == nil {
		return nil
	}
	s.cfg.RLock()
	secret := strings.TrimSpace(s.cfg.Auth.SessionSecret)
	pass := s.cfg.Auth.AdminPass
	s.cfg.RUnlock()
	if secret == "" {
		return nil
	}
	// 绑定当前管理员密码与显式用途前缀：修改密码后历史会话立即失效，且无法与其他用途令牌混淆
	return []byte(sessionPurposePrefix + secret + ":" + pass)
}

// GenerateSessionToken creates a cryptographically signed HMAC token
func (s *SessionStore) GenerateSessionToken(username string) string {
	key := s.signingKey()
	if len(key) == 0 {
		return ""
	}
	ts := time.Now().Unix()
	payload := fmt.Sprintf("%s:%d", username, ts)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(sessionPurposePrefix + payload))
	signature := hex.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("%s:%s", payload, signature)
}

func (s *SessionStore) ValidateToken(token string) bool {
	if token == "" {
		return false
	}

	// Check fixed admin token if configured (constant-time)
	var adminToken string
	if s.cfg != nil {
		s.cfg.RLock()
		adminToken = s.cfg.Auth.AdminToken
		s.cfg.RUnlock()
	}
	if adminToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(adminToken)) == 1 {
		return true
	}

	key := s.signingKey()
	if len(key) == 0 {
		return false
	}

	// 1. Verify token structure: username:timestamp:signature
	parts := strings.Split(token, ":")
	if len(parts) != 3 {
		return false
	}
	username := parts[0]
	tsStr := parts[1]
	sig := parts[2]

	var ts int64
	_, err := fmt.Sscanf(tsStr, "%d", &ts)
	if err != nil {
		return false
	}

	// 2. Check 24-hour expiration window
	tokenTime := time.Unix(ts, 0)
	if time.Since(tokenTime) > 24*time.Hour || time.Until(tokenTime) > 10*time.Minute {
		return false
	}

	// 3. Verify HMAC cryptographic signature
	payload := fmt.Sprintf("%s:%s", username, tsStr)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(sessionPurposePrefix + payload))
	expectedSig := hex.EncodeToString(mac.Sum(nil))

	if !hmac.Equal([]byte(sig), []byte(expectedSig)) {
		return false
	}

	// 4. Check if session was explicitly destroyed/logged out
	s.mu.RLock()
	exp, isDestroyed := s.destroyed[token]
	s.mu.RUnlock()
	if isDestroyed && time.Now().Before(exp) {
		return false
	}

	return true
}

// ExtractTokenFromRequest extracts an admin token from header, bearer auth, or session cookie.
func (s *SessionStore) ExtractTokenFromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	if token := r.Header.Get("X-Admin-Token"); token != "" {
		return token
	}
	if authHeader := r.Header.Get("Authorization"); strings.HasPrefix(authHeader, "Bearer ") {
		if bearerToken := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer ")); bearerToken != "" {
			return bearerToken
		}
	}
	if cookie, err := r.Cookie(SessionCookieName); err == nil && cookie.Value != "" {
		return cookie.Value
	}
	return ""
}

// IsRequestAuthenticated checks whether an HTTP request carries a valid admin credential.
func (s *SessionStore) IsRequestAuthenticated(r *http.Request) bool {
	if s == nil || r == nil {
		return false
	}
	if token := r.Header.Get("X-Admin-Token"); token != "" && s.ValidateToken(token) {
		return true
	}
	if authHeader := r.Header.Get("Authorization"); strings.HasPrefix(authHeader, "Bearer ") {
		if bearerToken := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer ")); s.ValidateToken(bearerToken) {
			return true
		}
	}
	if cookie, err := r.Cookie(SessionCookieName); err == nil && cookie.Value != "" && s.ValidateToken(cookie.Value) {
		return true
	}
	return false
}

func (s *SessionStore) DestroySession(token string) {
	if token == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Keep in destroyed blacklist for 24 hours until natural expiry
	s.destroyed[token] = time.Now().Add(24 * time.Hour)
}

func (s *SessionStore) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.IsRequestAuthenticated(r) {
			next.ServeHTTP(w, r)
			return
		}

		// Unauthorized
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": http.StatusUnauthorized,
			"msg":  "未授权访问：请先登录管理员账号",
			"data": nil,
		})
	})
}
