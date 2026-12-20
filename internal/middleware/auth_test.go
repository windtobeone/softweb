package middleware

import (
	"testing"

	"softweb/internal/config"
)

func TestPasswordHashAndVerify(t *testing.T) {
	hashed, err := HashPassword("Sup3rS3cret!Pass")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !IsHashedPassword(hashed) {
		t.Fatalf("expected hashed password format, got %q", hashed)
	}

	ok, upgrade := VerifyPassword("Sup3rS3cret!Pass", hashed)
	if !ok || upgrade {
		t.Fatalf("expected valid hash match with upgrade=false, got ok=%v upgrade=%v", ok, upgrade)
	}

	ok, _ = VerifyPassword("wrong-pass", hashed)
	if ok {
		t.Fatalf("expected wrong password to fail verification")
	}

	// Legacy plaintext auto-upgrade path
	ok, upgrade = VerifyPassword("legacy-plain-pw", "legacy-plain-pw")
	if !ok || !upgrade {
		t.Fatalf("expected legacy plaintext match with upgrade=true, got ok=%v upgrade=%v", ok, upgrade)
	}

	// Empty password fail-closed
	if ok, _ := VerifyPassword("", ""); ok {
		t.Fatalf("expected empty password to fail closed")
	}
}

func TestSessionStore_FailClosedAndRevocation(t *testing.T) {
	cfg := config.DefaultConfig()
	// Empty SessionSecret must fail closed
	store := NewSessionStore(cfg)
	defer store.Close()

	if tok := store.GenerateSessionToken("admin"); tok != "" {
		t.Fatalf("expected empty token when SessionSecret is unset, got %q", tok)
	}
	if store.ValidateToken("admin:1700000000:deadbeef") {
		t.Fatalf("expected token validation to fail closed when SessionSecret is unset")
	}

	// Set real secret and verify lifecycle
	cfg.Auth.SessionSecret = "0123456789abcdef0123456789abcdef"
	cfg.Auth.AdminPass = "hashed-secret-value"

	tok := store.GenerateSessionToken("admin")
	if tok == "" {
		t.Fatalf("expected valid session token")
	}
	if !store.ValidateToken(tok) {
		t.Fatalf("expected freshly issued token to validate")
	}

	// Unauthenticated forged token cannot pollute blacklist
	store.DestroySession("forged:token:garbage")
	store.mu.RLock()
	forgedLen := len(store.destroyed)
	store.mu.RUnlock()
	if forgedLen != 0 {
		t.Fatalf("expected invalid token not to be added to blacklist, got len=%d", forgedLen)
	}

	// Valid token revocation invalidates immediately
	store.DestroySession(tok)
	if store.ValidateToken(tok) {
		t.Fatalf("expected destroyed token to be rejected")
	}
}

