package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"softweb/internal/config"
)

func TestIPFilter_SpoofingProtectionAndTrustedProxy(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Server.AllowedCIDRs = []string{"10.0.0.0/8", "127.0.0.1/32"}
	cfg.Server.TrustProxyHeaders = true
	cfg.Server.TrustedProxyCIDRs = []string{"127.0.0.1/32"}
	f := NewIPFilter(cfg)

	// 1. Direct untrusted peer spoofing X-Forwarded-For MUST be ignored
	reqSpoof := httptest.NewRequest(http.MethodGet, "/", nil)
	reqSpoof.RemoteAddr = "203.0.113.55:12345"
	reqSpoof.Header.Set("X-Forwarded-For", "10.0.0.5")
	if got := f.GetClientIP(reqSpoof); got != "203.0.113.55" {
		t.Fatalf("untrusted peer spoofed IP: got %q, want 203.0.113.55", got)
	}
	if f.IsIPAllowed(f.GetClientIP(reqSpoof)) {
		t.Fatalf("spoofed untrusted peer should NOT be allowed")
	}

	// 2. Trusted proxy appending real client IP to spoofed XFF header -> right-to-left picks true peer 198.51.100.7
	reqChain := httptest.NewRequest(http.MethodGet, "/", nil)
	reqChain.RemoteAddr = "127.0.0.1:54321"
	reqChain.Header.Set("X-Forwarded-For", "10.0.0.5, 198.51.100.7")
	if got := f.GetClientIP(reqChain); got != "198.51.100.7" {
		t.Fatalf("expected rightmost untrusted IP 198.51.100.7, got %q", got)
	}

	// 3. Trusted proxy forwarding real LAN client
	reqLAN := httptest.NewRequest(http.MethodGet, "/", nil)
	reqLAN.RemoteAddr = "127.0.0.1:54321"
	reqLAN.Header.Set("X-Forwarded-For", "10.20.30.40")
	if got := f.GetClientIP(reqLAN); got != "10.20.30.40" {
		t.Fatalf("expected LAN client IP 10.20.30.40, got %q", got)
	}
	if !f.IsIPAllowed(f.GetClientIP(reqLAN)) {
		t.Fatalf("expected LAN client IP to be allowed")
	}
}

