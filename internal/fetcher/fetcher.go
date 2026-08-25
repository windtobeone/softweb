package fetcher

import (
	"context"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Fetcher 数据获取器接口
type Fetcher interface {
	Name() string
	Fetch(ctx context.Context, batchID string, targetIDs []string) error
	SyncCatalog(ctx context.Context) error
}

type LogFunc func(format string, args ...interface{})

var (
	globalLogMu sync.RWMutex
	globalLogFn LogFunc = func(format string, args ...interface{}) {
		log.Printf(format, args...)
	}
)

func SetGlobalLogFunc(fn LogFunc) {
	globalLogMu.Lock()
	defer globalLogMu.Unlock()
	globalLogFn = fn
}

func LogProgress(format string, args ...interface{}) {
	globalLogMu.RLock()
	fn := globalLogFn
	globalLogMu.RUnlock()
	if fn != nil {
		fn(format, args...)
	}
}

// NewPooledHTTPClient 创建支持高吞吐连接池与 Keep-Alive 长连接复用的高性能 HTTP 客户端
func NewPooledHTTPClient(timeout time.Duration, proxyStr ...string) *http.Client {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          200,
		MaxIdleConnsPerHost:   50,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DisableCompression:   false,
	}

	if len(proxyStr) > 0 && strings.TrimSpace(proxyStr[0]) != "" {
		if proxyURL, err := url.Parse(strings.TrimSpace(proxyStr[0])); err == nil {
			transport.Proxy = http.ProxyURL(proxyURL)
		}
	}

	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
	}
}
