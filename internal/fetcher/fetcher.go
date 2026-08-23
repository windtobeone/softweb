package fetcher

import (
	"context"
)

// Fetcher 数据获取器接口
type Fetcher interface {
	Name() string
	Fetch(ctx context.Context, batchID string, targetIDs []string) error
	SyncCatalog(ctx context.Context) error
}
