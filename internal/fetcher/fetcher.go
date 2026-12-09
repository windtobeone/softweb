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

	"softweb/internal/config"
	"softweb/internal/database"
	"softweb/internal/model"
	"softweb/internal/service"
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
	proxyFn := http.ProxyFromEnvironment
	if len(proxyStr) > 0 && strings.TrimSpace(proxyStr[0]) != "" {
		if proxyURL, err := url.Parse(strings.TrimSpace(proxyStr[0])); err == nil {
			proxyFn = http.ProxyURL(proxyURL)
		}
	}
	return newPooledHTTPClientWithProxy(timeout, proxyFn)
}

// NewPooledHTTPClientFromConfig 创建支持按热配置实时动态切换代理的高性能 HTTP 客户端。
func NewPooledHTTPClientFromConfig(timeout time.Duration, cfg *config.Config) *http.Client {
	return newPooledHTTPClientWithProxy(timeout, config.DynamicProxyFunc(cfg))
}

func newPooledHTTPClientWithProxy(timeout time.Duration, proxyFn func(*http.Request) (*url.URL, error)) *http.Client {
	transport := &http.Transport{
		Proxy: proxyFn,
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

	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
	}
}

// filterTargetsBySource 按数据源、目录归属及启用订阅严格筛选待抓取软件 ID，避免跨源串扰。
func filterTargetsBySource(
	db *database.DB,
	syncSvc *service.SyncService,
	targetIDs []string,
	source string,
	allowUnseededTarget func(id string) bool,
	matchSub func(sub *model.SyncSubscription) bool,
) []string {
	var targets []string
	if len(targetIDs) > 0 {
		for _, rawID := range targetIDs {
			id := strings.TrimSpace(rawID)
			if id == "" || strings.HasPrefix(id, "qqsoft.") || strings.HasPrefix(id, "360soft.") || isAllDigits(id) {
				continue
			}
			var src string
			if db != nil {
				_ = db.QueryRow(`SELECT source FROM tool_sync_catalog WHERE id = ? LIMIT 1`, id).Scan(&src)
			}
			if src == source || (src == "" && allowUnseededTarget != nil && allowUnseededTarget(id)) {
				targets = append(targets, id)
			}
		}
		return targets
	}

	if syncSvc == nil || matchSub == nil {
		return nil
	}
	subs, err := syncSvc.GetEnabledSubscriptions()
	if err != nil {
		return nil
	}
	for _, sub := range subs {
		if sub != nil && matchSub(sub) {
			targets = append(targets, sub.SoftwareID)
		}
	}
	return targets
}
