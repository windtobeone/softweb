package netutil

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestIsBlockedIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"127.255.255.254",
		"::1",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
		"::ffff:10.0.0.1",
		"10.0.0.5",
		"172.16.0.1",
		"192.168.1.10",
		"169.254.169.254",
		"100.64.0.1",
		"0.0.0.0",
		"::",
		"fc00::1",
		"fd12:3456::1",
		"fe80::1",
		"224.0.0.1",
	}
	for _, raw := range blocked {
		addr := netip.MustParseAddr(raw)
		if !IsBlockedIP(addr) {
			t.Errorf("expected IP %s to be blocked", raw)
		}
	}

	allowed := []string{
		"1.1.1.1",
		"8.8.8.8",
		"93.184.216.34",
		"2606:2800:220:1:248:1893:25c8:1946",
	}
	for _, raw := range allowed {
		addr := netip.MustParseAddr(raw)
		if IsBlockedIP(addr) {
			t.Errorf("expected public IP %s to be allowed", raw)
		}
	}
}

func TestSafeHTTPClientBlocksLoopbackByDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := NewSafeHTTPClient(3*time.Second, nil)
	_, err := client.Get(srv.URL)
	if err == nil {
		t.Fatalf("expected SafeHTTPClient to block loopback URL %s", srv.URL)
	}
	if !strings.Contains(err.Error(), "ssrf blocked") {
		t.Fatalf("expected ssrf blocked error, got: %v", err)
	}
}

func TestValidateTargetURLBlocksMetadataAndSchemes(t *testing.T) {
	cases := []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://[::ffff:127.0.0.1]:8080/",
		"http://localhost:8080/admin",
		"file:///etc/passwd",
		"gopher://127.0.0.1:6379/",
	}
	for _, u := range cases {
		if _, err := ValidateTargetURL(context.Background(), u); err == nil {
			t.Errorf("expected ValidateTargetURL to block %q", u)
		}
	}
}

func TestSanitizeURLForLog(t *testing.T) {
	got := SanitizeURLForLog("https://user:secretpass@qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc-123-secret#frag")
	if strings.Contains(got, "secretpass") || strings.Contains(got, "abc-123-secret") || strings.Contains(got, "frag") {
		t.Fatalf("SanitizeURLForLog leaked secret components: %s", got)
	}
	if !strings.HasPrefix(got, "https://qyapi.weixin.qq.com/cgi-bin/webhook/send") {
		t.Fatalf("unexpected sanitized URL: %s", got)
	}
}

func TestSafeHTTPClientResponseHeaderTimeout(t *testing.T) {
	cLong := NewSafeHTTPClient(30*time.Minute, nil)
	rtLong, ok := cLong.Transport.(*SafeRoundTripper)
	if !ok {
		t.Fatalf("expected *SafeRoundTripper")
	}
	if rtLong.Direct.ResponseHeaderTimeout != 30*time.Second || rtLong.Proxied.ResponseHeaderTimeout != 30*time.Second {
		t.Fatalf("expected 30s ResponseHeaderTimeout on both transports, got direct=%v proxied=%v",
			rtLong.Direct.ResponseHeaderTimeout, rtLong.Proxied.ResponseHeaderTimeout)
	}

	cShort := NewSafeHTTPClient(5*time.Second, nil)
	rtShort := cShort.Transport.(*SafeRoundTripper)
	if rtShort.Direct.ResponseHeaderTimeout != 5*time.Second || rtShort.Proxied.ResponseHeaderTimeout != 5*time.Second {
		t.Fatalf("expected clamped 5s ResponseHeaderTimeout, got direct=%v proxied=%v",
			rtShort.Direct.ResponseHeaderTimeout, rtShort.Proxied.ResponseHeaderTimeout)
	}
}

