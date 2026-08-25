package fetcher

import (
	"context"
	"log"
	"sync"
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
