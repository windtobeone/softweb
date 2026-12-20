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
	maxDestroyedSessions = 10000
)

type SessionStore struct {
	mu        sync.RWMutex
	destroyed map[string]time.Time // sha256(token) -> expiry
	cfg       *config.Config
	stopCh    chan struct{}
	closeOnce sync.Once
}

func NewSessionStore(cfg *config.Config) *SessionStore {
	store := &SessionStore{
		destroyed: make(map[string]time.Time),
		cfg:       cfg,
		stopCh:    make(chan struct{}),
	}

	// Periodic cleanup of expired destroyed sessions
	go func() {
		ticker := time.NewTicker(30 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				store.cleanup()
			case <-store.stopCh:
				return
			}
		}
	}()

	return store
}

// Close stops the background blacklist cleanup goroutine cleanly.
func (s *SessionStore) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		close(s.stopCh)
	})
}

func (s *SessionStore) cleanup() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked(time.Now())
}

func (s *SessionStore) cleanupLocked(now time.Time) {
	for tokenHash, exp := range s.destroyed {
		if now.After(exp) {
			delete(s.destroyed, tokenHash)
		}
	}
}

func hashTokenKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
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

// verifySignedTokenStructure verifies HMAC signature and time window without checking revocation blacklist.
func (s *SessionStore) verifySignedTokenStructure(token string) bool {
	key := s.signingKey()
	if len(key) == 0 {
		return false
	}

	parts := strings.Split(token, ":")
	if len(parts) != 3 {
		return false
	}
	username := parts[0]
	tsStr := parts[1]
	sig := parts[2]

	var ts int64
	if _, err := fmt.Sscanf(tsStr, "%d", &ts); err != nil {
		return false
	}

	tokenTime := time.Unix(ts, 0)
	if time.Since(tokenTime) > 24*time.Hour || time.Until(tokenTime) > 10*time.Minute {
		return false
	}

	payload := fmt.Sprintf("%s:%s", username, tsStr)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(sessionPurposePrefix + payload))
	expectedSig := hex.EncodeToString(mac.Sum(nil))

	return hmac.Equal([]byte(sig), []byte(expectedSig))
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

	if !s.verifySignedTokenStructure(token) {
		return false
	}

	// Check if session hash was explicitly destroyed/logged out
	h := hashTokenKey(token)
	s.mu.RLock()
	exp, isDestroyed := s.destroyed[h]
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

// DestroySession revokes a cryptographically valid session token (stored as SHA-256 hash
// with bounded capacity to prevent unauthenticated memory-exhaustion attacks).
func (s *SessionStore) DestroySession(token string) {
	if token == "" || !s.verifySignedTokenStructure(token) {
		return
	}
	h := hashTokenKey(token)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.destroyed) >= maxDestroyedSessions {
		s.cleanupLocked(now)
	}
	if len(s.destroyed) >= maxDestroyedSessions {
		// Evict oldest expiry to guarantee bounded memory
		var oldestKey string
		var oldestExp time.Time
		for k, exp := range s.destroyed {
			if oldestKey == "" || exp.Before(oldestExp) {
				oldestKey = k
				oldestExp = exp
			}
		}
		if oldestKey != "" {
			delete(s.destroyed, oldestKey)
		}
	}
	s.destroyed[h] = now.Add(24 * time.Hour)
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
