package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"softweb/internal/config"
)

const SessionCookieName = "softweb_session"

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

// GenerateSessionToken creates a cryptographically signed HMAC token
func (s *SessionStore) GenerateSessionToken(username string) string {
	ts := time.Now().Unix()
	payload := fmt.Sprintf("%s:%d", username, ts)
	mac := hmac.New(sha256.New, []byte(s.cfg.Auth.SessionSecret))
	mac.Write([]byte(payload))
	signature := hex.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("%s:%s", payload, signature)
}

func (s *SessionStore) ValidateToken(token string) bool {
	if token == "" {
		return false
	}

	// Check fixed admin token if configured
	if s.cfg.Auth.AdminToken != "" && token == s.cfg.Auth.AdminToken {
		return true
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
	mac := hmac.New(sha256.New, []byte(s.cfg.Auth.SessionSecret))
	mac.Write([]byte(payload))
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
		// 1. Check X-Admin-Token header
		token := r.Header.Get("X-Admin-Token")
		if token != "" && s.ValidateToken(token) {
			next.ServeHTTP(w, r)
			return
		}

		// 2. Check Authorization header (Bearer token)
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			bearerToken := strings.TrimPrefix(authHeader, "Bearer ")
			if s.ValidateToken(bearerToken) {
				next.ServeHTTP(w, r)
				return
			}
		}

		// 3. Check Session Cookie
		cookie, err := r.Cookie(SessionCookieName)
		if err == nil && cookie.Value != "" && s.ValidateToken(cookie.Value) {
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
