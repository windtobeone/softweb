package netutil

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var (
	allowPrivateForTest atomic.Bool

	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")
	benchPrefix = netip.MustParsePrefix("198.18.0.0/15")
)

// SetAllowPrivateForTest relaxes private/loopback IP blocking strictly for the lifetime
// of a unit test that uses httptest.NewServer on 127.0.0.1. Production code cannot call
// this because it requires testing.TB.
func SetAllowPrivateForTest(tb testing.TB, allow bool) {
	tb.Helper()
	prev := allowPrivateForTest.Swap(allow)
	tb.Cleanup(func() {
		allowPrivateForTest.Store(prev)
	})
}

// IsBlockedIP reports whether ip is loopback, private (RFC1918 / IPv6 ULA), link-local
// (including cloud metadata 169.254.0.0/16), CGNAT, multicast, or unspecified.
// IPv4-mapped IPv6 addresses (e.g. ::ffff:127.0.0.1) are unmapped before checking.
func IsBlockedIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return true
	}
	if addr.Is4() {
		if cgnatPrefix.Contains(addr) || benchPrefix.Contains(addr) {
			return true
		}
	}
	return false
}

// isBlockedResolvedIP checks IPs returned from DNS resolution of a hostname.
// It permits RFC 2544 (198.18.0.0/15) solely for DNS-resolved hostnames so hosts
// running transparent Fake-IP TUN proxies (e.g. Clash/Mihomo/Sing-box) can still
// reach public domains, while continuing to block loopback, RFC1918 LAN, IPv6 ULA,
// link-local/cloud-metadata (169.254.0.0/16), CGNAT, multicast, and unspecified IPs.
func isBlockedResolvedIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()
	if addr.Is4() && benchPrefix.Contains(addr) {
		return false
	}
	return IsBlockedIP(addr)
}

// ValidateTargetURL checks that rawURL uses http or https and that its host does not
// resolve to a blocked internal/loopback/metadata IP address.
func ValidateTargetURL(ctx context.Context, rawURL string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("unsupported URL scheme: %q", parsed.Scheme)
	}
	host := strings.TrimSpace(parsed.Hostname())
	if host == "" {
		return nil, errors.New("URL host is empty")
	}
	if allowPrivateForTest.Load() {
		return parsed, nil
	}
	lowerHost := strings.ToLower(strings.TrimSuffix(host, "."))
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") || strings.HasSuffix(lowerHost, ".internal") {
		return nil, fmt.Errorf("blocked internal hostname: %s", host)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if IsBlockedIP(ip) {
			return nil, fmt.Errorf("blocked internal IP target: %s", ip.Unmap())
		}
		return parsed, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(resolveCtx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve host %s: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("host %s resolved to no IP addresses", host)
	}
	for _, ip := range addrs {
		if isBlockedResolvedIP(ip) {
			return nil, fmt.Errorf("host %s resolves to blocked IP %s", host, ip.Unmap())
		}
	}
	return parsed, nil
}

// SafeDialContext resolves hostnames via DNS and dials only validated public IP addresses,
// preventing SSRF and DNS rebinding attacks.
func SafeDialContext(base *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if base == nil {
		base = &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if allowPrivateForTest.Load() {
			return base.DialContext(ctx, network, addr)
		}
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("invalid dial address: %w", err)
		}
		if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
			if IsBlockedIP(ip) {
				return nil, fmt.Errorf("ssrf blocked: refusing connection to internal IP %s", ip.Unmap())
			}
			return base.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		}
		lowerHost := strings.ToLower(strings.TrimSuffix(host, "."))
		if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") {
			return nil, fmt.Errorf("ssrf blocked: refusing connection to %s", host)
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("no IP addresses resolved for %s", host)
		}
		var safeIPs []netip.Addr
		for _, ip := range ips {
			if isBlockedResolvedIP(ip) {
				return nil, fmt.Errorf("ssrf blocked: host %s resolved to internal IP %s", host, ip.Unmap())
			}
			safeIPs = append(safeIPs, ip.Unmap())
		}
		var lastErr error
		for _, ip := range safeIPs {
			conn, dialErr := base.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		return nil, lastErr
	}
}

// SafeRoundTripper wraps an http.Transport so that even when an admin-configured
// local HTTP proxy (e.g. 127.0.0.1:7890) is active, the destination request URL is
// validated against SSRF rules before dialing the proxy; direct requests use SafeDialContext.
type SafeRoundTripper struct {
	Direct  *http.Transport
	Proxied *http.Transport
	ProxyFn func(*http.Request) (*url.URL, error)
}

func (rt *SafeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("nil request")
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("ssrf blocked: unsupported scheme %q", req.URL.Scheme)
	}
	if rt.ProxyFn != nil {
		if proxyURL, err := rt.ProxyFn(req); err == nil && proxyURL != nil {
			// When going through an explicit proxy, validate destination URL target before forwarding.
			if _, err := ValidateTargetURL(req.Context(), req.URL.String()); err != nil {
				return nil, fmt.Errorf("ssrf blocked: %w", err)
			}
			return rt.Proxied.RoundTrip(req)
		}
	}
	return rt.Direct.RoundTrip(req)
}

// CloseIdleConnections releases idle sockets on both underlying transports.
func (rt *SafeRoundTripper) CloseIdleConnections() {
	if rt.Direct != nil {
		rt.Direct.CloseIdleConnections()
	}
	if rt.Proxied != nil {
		rt.Proxied.CloseIdleConnections()
	}
}

// NewSafeHTTPClient builds a pooled HTTP client enforcing SSRF IP checks, redirect limits,
// and dynamic proxy resolution.
func NewSafeHTTPClient(timeout time.Duration, proxyFn func(*http.Request) (*url.URL, error)) *http.Client {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	responseHeaderTimeout := 30 * time.Second
	if timeout > 0 && timeout < responseHeaderTimeout {
		responseHeaderTimeout = timeout
	}
	directTransport := &http.Transport{
		Proxy:                 nil,
		DialContext:           SafeDialContext(dialer),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   25,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: responseHeaderTimeout,
		ExpectContinueTimeout: 1 * time.Second,
	}
	proxiedTransport := &http.Transport{
		Proxy:                 proxyFn,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          50,
		MaxIdleConnsPerHost:   15,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: responseHeaderTimeout,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &SafeRoundTripper{
			Direct:  directTransport,
			Proxied: proxiedTransport,
			ProxyFn: proxyFn,
		},
		CheckRedirect: SafeCheckRedirect(10),
	}
}

// SafeCheckRedirect enforces redirect hop caps and HTTP/HTTPS scheme + target validation on every hop.
func SafeCheckRedirect(maxHops int) func(req *http.Request, via []*http.Request) error {
	if maxHops <= 0 {
		maxHops = 10
	}
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxHops {
			return fmt.Errorf("stopped after %d redirects", maxHops)
		}
		if req.URL == nil {
			return errors.New("redirect missing URL")
		}
		scheme := strings.ToLower(req.URL.Scheme)
		if scheme != "http" && scheme != "https" {
			return fmt.Errorf("blocked redirect to unsupported scheme %q", req.URL.Scheme)
		}
		if !allowPrivateForTest.Load() {
			host := strings.TrimSpace(req.URL.Hostname())
			if ip, err := netip.ParseAddr(host); err == nil && IsBlockedIP(ip) {
				return fmt.Errorf("blocked redirect to internal IP %s", ip.Unmap())
			}
			lowerHost := strings.ToLower(strings.TrimSuffix(host, "."))
			if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") {
				return fmt.Errorf("blocked redirect to internal host %s", host)
			}
		}
		// Never leak Authorization / Cookie headers on cross-host redirects.
		if len(via) > 0 && via[0].URL != nil && !strings.EqualFold(via[0].URL.Host, req.URL.Host) {
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
		}
		return nil
	}
}

// SanitizeURLForLog strips query parameters, fragments, and userinfo credentials from a URL
// so webhook tokens or proxy passwords are never leaked in logs or API error messages.
func SanitizeURLForLog(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "[invalid-url]"
	}
	parsed.User = nil
	if parsed.RawQuery != "" {
		parsed.RawQuery = "redacted"
	}
	parsed.Fragment = ""
	return parsed.String()
}

// SanitizeError scrubs embedded URLs inside *url.Error so secret query tokens never leak.
func SanitizeError(err error) string {
	if err == nil {
		return ""
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Sprintf("%s %s: %v", urlErr.Op, SanitizeURLForLog(urlErr.URL), urlErr.Err)
	}
	return err.Error()
}
