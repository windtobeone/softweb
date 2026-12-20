package middleware

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"

	"softweb/internal/config"
)

type IPFilter struct {
	cfg               *config.Config
	allowedCIDRs      []*net.IPNet
	trustedProxyCIDRs []*net.IPNet
}

func NewIPFilter(cfg *config.Config) *IPFilter {
	filter := &IPFilter{
		cfg:               cfg,
		allowedCIDRs:      make([]*net.IPNet, 0),
		trustedProxyCIDRs: make([]*net.IPNet, 0),
	}

	if cfg == nil {
		return filter
	}

	for _, cidr := range cfg.Server.AllowedCIDRs {
		if _, ipNet, err := net.ParseCIDR(strings.TrimSpace(cidr)); err == nil {
			filter.allowedCIDRs = append(filter.allowedCIDRs, ipNet)
		}
	}

	if len(cfg.Server.TrustedProxyCIDRs) > 0 {
		for _, cidr := range cfg.Server.TrustedProxyCIDRs {
			trimmed := strings.TrimSpace(cidr)
			if trimmed == "" {
				continue
			}
			if _, ipNet, err := net.ParseCIDR(trimmed); err == nil {
				filter.trustedProxyCIDRs = append(filter.trustedProxyCIDRs, ipNet)
			} else if ip := net.ParseIP(trimmed); ip != nil {
				bits := 32
				if ip.To4() == nil {
					bits = 128
				}
				filter.trustedProxyCIDRs = append(filter.trustedProxyCIDRs, &net.IPNet{
					IP:   ip,
					Mask: net.CIDRMask(bits, bits),
				})
			}
		}
	} else if cfg.Server.TrustProxyHeaders {
		// Safe fallback when trust_proxy=true without explicit trusted_proxy_cidrs:
		// trust only local loopback reverse proxies (e.g. Caddy/Nginx on same host).
		for _, loopback := range []string{"127.0.0.1/32", "::1/128"} {
			if _, ipNet, err := net.ParseCIDR(loopback); err == nil {
				filter.trustedProxyCIDRs = append(filter.trustedProxyCIDRs, ipNet)
			}
		}
	}

	return filter
}

func extractRemoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		return strings.Trim(strings.TrimSpace(remoteAddr), "[]")
	}
	return host
}

func (f *IPFilter) isTrustedProxyIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, cidr := range f.trustedProxyCIDRs {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

// IsTrustedProxyRequest reports whether the direct TCP peer is a configured trusted reverse proxy.
func (f *IPFilter) IsTrustedProxyRequest(r *http.Request) bool {
	if f == nil || f.cfg == nil || r == nil || !f.cfg.Server.TrustProxyHeaders {
		return false
	}
	peerIP := net.ParseIP(extractRemoteIP(r.RemoteAddr))
	return f.isTrustedProxyIP(peerIP)
}

// GetClientIP resolves the true client IP safely. Proxy headers are ONLY honored when
// TrustProxyHeaders is enabled AND the direct TCP peer belongs to TrustedProxyCIDRs.
// X-Forwarded-For is parsed right-to-left, stripping trusted proxy hops to prevent spoofing.
func (f *IPFilter) GetClientIP(r *http.Request) string {
	peerStr := extractRemoteIP(r.RemoteAddr)
	if f == nil || f.cfg == nil || !f.cfg.Server.TrustProxyHeaders {
		return peerStr
	}

	peerIP := net.ParseIP(peerStr)
	if !f.isTrustedProxyIP(peerIP) {
		return peerStr
	}

	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			candidate := strings.TrimSpace(parts[i])
			ip := net.ParseIP(candidate)
			if ip == nil {
				continue
			}
			if !f.isTrustedProxyIP(ip) {
				return ip.String()
			}
		}
		// All hops were trusted proxies; fall back to left-most valid IP.
		for _, part := range parts {
			if ip := net.ParseIP(strings.TrimSpace(part)); ip != nil {
				return ip.String()
			}
		}
	}

	if xRealIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); xRealIP != "" {
		if ip := net.ParseIP(xRealIP); ip != nil {
			return ip.String()
		}
	}

	return peerStr
}

func (f *IPFilter) IsIPAllowed(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}

	for _, cidr := range f.allowedCIDRs {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

func (f *IPFilter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clientIP := f.GetClientIP(r)

		if !f.IsIPAllowed(clientIP) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"code": http.StatusForbidden,
				"msg":  "拒绝访问：您的IP不在内网允许访问列表中 (" + clientIP + ")",
				"data": nil,
			})
			return
		}

		next.ServeHTTP(w, r)
	})
}
