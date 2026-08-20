package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"softweb/internal/config"
)

const SessionCookieName = "softweb_session"

type SessionStore struct {
	mu       sync.RWMutex
	sessions map[string]time.Time
	cfg      *config.Config
}

func NewSessionStore(cfg *config.Config) *SessionStore {
	store := &SessionStore{
		sessions: make(map[string]time.Time),
		cfg:      cfg,
	}

	// Periodic cleanup of expired sessions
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
	for token, exp := range s.sessions {
		if now.After(exp) {
			delete(s.sessions, token)
		}
	}
}

// GenerateSessionToken creates a signed token
func (s *SessionStore) GenerateSessionToken(username string) string {
	ts := time.Now().Unix()
	payload := fmt.Sprintf("%s:%d", username, ts)
	mac := hmac.New(sha256.New, []byte(s.cfg.Auth.SessionSecret))
	mac.Write([]byte(payload))
	signature := hex.EncodeToString(mac.Sum(nil))
	token := fmt.Sprintf("%s:%s", payload, signature)

	s.mu.Lock()
	defer s.mu.Unlock()
	// Session expires in 24 hours
	s.sessions[token] = time.Now().Add(24 * time.Hour)
	return token
}

func (s *SessionStore) ValidateToken(token string) bool {
	if token == "" {
		return false
	}

	// Check fixed admin token if configured
	if s.cfg.Auth.AdminToken != "" && token == s.cfg.Auth.AdminToken {
		return true
	}

	// Check session store
	s.mu.RLock()
	exp, exists := s.sessions[token]
	s.mu.RUnlock()
	if !exists || time.Now().After(exp) {
		return false
	}

	// Verify HMAC signature
	parts := strings.Split(token, ":")
	if len(parts) != 3 {
		return false
	}
	username := parts[0]
	tsStr := parts[1]
	sig := parts[2]

	payload := fmt.Sprintf("%s:%s", username, tsStr)
	mac := hmac.New(sha256.New, []byte(s.cfg.Auth.SessionSecret))
	mac.Write([]byte(payload))
	expectedSig := hex.EncodeToString(mac.Sum(nil))

	return hmac.Equal([]byte(sig), []byte(expectedSig))
}

func (s *SessionStore) DestroySession(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, token)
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
