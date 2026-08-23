package coordinator

import (
	"context"
	"log"
	"sync"
	"time"

	"softweb/internal/bus"
)

type Coordinator struct {
	mu           sync.Mutex
	eb           bus.EventBus
	currentBatch string
	startTime    time.Time
	totalTasks   int
	succeedTasks int
	failedTasks  int
	timer        *time.Timer
}

func NewCoordinator(eb bus.EventBus) *Coordinator {
	c := &Coordinator{
		eb: eb,
	}

	if eb != nil {
		eb.Subscribe(bus.EventSyncStart, c.handleSyncStart)
		eb.Subscribe(bus.EventDownloadTaskReady, c.handleTaskReady)
		eb.Subscribe(bus.EventDownloadSucceed, c.handleTaskSucceed)
		eb.Subscribe(bus.EventDownloadFailed, c.handleTaskFailed)
	}

	return c
}

func (c *Coordinator) handleSyncStart(ctx context.Context, event bus.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload, _ := event.Payload.(*bus.SyncStartPayload)
	batchID := ""
	if payload != nil {
		batchID = payload.BatchID
	}

	if c.currentBatch != batchID {
		c.currentBatch = batchID
		c.startTime = time.Now()
		c.totalTasks = 0
		c.succeedTasks = 0
		c.failedTasks = 0
	}

	// 设立 15 秒空闲兜底超时，防止没有任务派发时流程卡住
	if c.timer != nil {
		c.timer.Stop()
	}
	c.timer = time.AfterFunc(15*time.Second, func() {
		c.checkAndEmitDone(context.Background(), true)
	})

	return nil
}

func (c *Coordinator) handleTaskReady(ctx context.Context, event bus.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload, _ := event.Payload.(*bus.DownloadTaskPayload)
	if payload != nil && payload.BatchID != "" && c.currentBatch == "" {
		c.currentBatch = payload.BatchID
		c.startTime = time.Now()
	}

	c.totalTasks++
	// 重置兜底超时为大文件合理超时
	if c.timer != nil {
		c.timer.Stop()
		c.timer = time.AfterFunc(30*time.Minute, func() {
			c.checkAndEmitDone(context.Background(), true)
		})
	}
	return nil
}

func (c *Coordinator) handleTaskSucceed(ctx context.Context, event bus.Event) error {
	c.mu.Lock()
	c.succeedTasks++
	c.mu.Unlock()

	c.checkAndEmitDone(ctx, false)
	return nil
}

func (c *Coordinator) handleTaskFailed(ctx context.Context, event bus.Event) error {
	c.mu.Lock()
	c.failedTasks++
	c.mu.Unlock()

	c.checkAndEmitDone(ctx, false)
	return nil
}

func (c *Coordinator) checkAndEmitDone(ctx context.Context, force bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.currentBatch == "" {
		return
	}

	done := force || (c.totalTasks > 0 && (c.succeedTasks+c.failedTasks) >= c.totalTasks)
	if done {
		if c.timer != nil {
			c.timer.Stop()
			c.timer = nil
		}

		duration := time.Since(c.startTime)
		payload := &bus.SyncDonePayload{
			BatchID:      c.currentBatch,
			StartTime:    c.startTime,
			EndTime:      time.Now(),
			Duration:     duration,
			TotalTasks:   c.totalTasks,
			SucceedTasks: c.succeedTasks,
			FailedTasks:  c.failedTasks,
		}

		batchID := c.currentBatch
		c.currentBatch = "" // 清空当前批次，防止重复发布

		log.Printf("[Coordinator] Batch [%s] finished: Total=%d, Success=%d, Failed=%d, Duration=%v",
			batchID, payload.TotalTasks, payload.SucceedTasks, payload.FailedTasks, duration)

		c.eb.Publish(ctx, bus.NewEvent(bus.EventSyncDone, payload))
	}
}
