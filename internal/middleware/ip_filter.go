package middleware

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"

	"softweb/internal/config"
)

type IPFilter struct {
	cfg          *config.Config
	allowedCIDRs []*net.IPNet
}

func NewIPFilter(cfg *config.Config) *IPFilter {
	filter := &IPFilter{
		cfg:          cfg,
		allowedCIDRs: make([]*net.IPNet, 0),
	}

	for _, cidr := range cfg.Server.AllowedCIDRs {
		_, ipNet, err := net.ParseCIDR(cidr)
		if err == nil {
			filter.allowedCIDRs = append(filter.allowedCIDRs, ipNet)
		}
	}

	return filter
}

func (f *IPFilter) GetClientIP(r *http.Request) string {
	if f.cfg.Server.TrustProxyHeaders {
		xForwardedFor := r.Header.Get("X-Forwarded-For")
		if xForwardedFor != "" {
			parts := strings.Split(xForwardedFor, ",")
			clientIP := strings.TrimSpace(parts[0])
			if clientIP != "" {
				return clientIP
			}
		}

		xRealIP := r.Header.Get("X-Real-IP")
		if xRealIP != "" {
			return strings.TrimSpace(xRealIP)
		}
	}

	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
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
