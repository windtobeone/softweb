package coordinator

import (
	"context"
	"log"
	"sync"
	"time"

	"softweb/internal/bus"
)

type batchState struct {
	batchID      string
	startTime    time.Time
	totalTasks   int
	succeedTasks int
	failedTasks  int
	timer        *time.Timer
}

type Coordinator struct {
	mu      sync.Mutex
	eb      bus.EventBus
	batches map[string]*batchState
}

func NewCoordinator(eb bus.EventBus) *Coordinator {
	c := &Coordinator{
		eb:      eb,
		batches: make(map[string]*batchState),
	}

	if eb != nil {
		eb.Subscribe(bus.EventSyncStart, c.handleSyncStart)
		eb.Subscribe(bus.EventDownloadTaskReady, c.handleTaskReady)
		eb.Subscribe(bus.EventDownloadSucceed, c.handleTaskSucceed)
		eb.Subscribe(bus.EventDownloadFailed, c.handleTaskFailed)
	}

	return c
}

func (c *Coordinator) getOrCreateBatch(batchID string) *batchState {
	if batchID == "" {
		batchID = "default"
	}
	bs, exists := c.batches[batchID]
	if !exists {
		bs = &batchState{
			batchID:   batchID,
			startTime: time.Now(),
		}
		c.batches[batchID] = bs
	}
	return bs
}

func (c *Coordinator) handleSyncStart(ctx context.Context, event bus.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload, _ := event.Payload.(*bus.SyncStartPayload)
	batchID := ""
	if payload != nil {
		batchID = payload.BatchID
	}
	if batchID == "" {
		batchID = "default"
	}

	bs := c.getOrCreateBatch(batchID)
	bs.startTime = time.Now()
	bs.totalTasks = 0
	bs.succeedTasks = 0
	bs.failedTasks = 0

	// 设立 15 秒空闲兜底超时，防止没有任务派发时流程卡住
	if bs.timer != nil {
		bs.timer.Stop()
	}
	targetBatchID := batchID
	bs.timer = time.AfterFunc(15*time.Second, func() {
		c.checkAndEmitDone(context.Background(), targetBatchID, true)
	})

	return nil
}

func (c *Coordinator) handleTaskReady(ctx context.Context, event bus.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload, _ := event.Payload.(*bus.DownloadTaskPayload)
	batchID := ""
	if payload != nil {
		batchID = payload.BatchID
	}
	if batchID == "" {
		batchID = "default"
	}

	bs := c.getOrCreateBatch(batchID)
	bs.totalTasks++

	// 重置兜底超时为大文件合理超时
	if bs.timer != nil {
		bs.timer.Stop()
	}
	targetBatchID := batchID
	bs.timer = time.AfterFunc(30*time.Minute, func() {
		c.checkAndEmitDone(context.Background(), targetBatchID, true)
	})

	return nil
}

func (c *Coordinator) handleTaskSucceed(ctx context.Context, event bus.Event) error {
	c.mu.Lock()
	payload, _ := event.Payload.(*bus.DownloadSuccessPayload)
	batchID := ""
	if payload != nil {
		batchID = payload.BatchID
	}
	if batchID == "" {
		batchID = "default"
	}

	bs := c.getOrCreateBatch(batchID)
	bs.succeedTasks++
	c.mu.Unlock()

	c.checkAndEmitDone(ctx, batchID, false)
	return nil
}

func (c *Coordinator) handleTaskFailed(ctx context.Context, event bus.Event) error {
	c.mu.Lock()
	payload, _ := event.Payload.(*bus.DownloadFailedPayload)
	batchID := ""
	if payload != nil {
		batchID = payload.BatchID
	}
	if batchID == "" {
		batchID = "default"
	}

	bs := c.getOrCreateBatch(batchID)
	bs.failedTasks++
	c.mu.Unlock()

	c.checkAndEmitDone(ctx, batchID, false)
	return nil
}

func (c *Coordinator) checkAndEmitDone(ctx context.Context, batchID string, force bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	bs, exists := c.batches[batchID]
	if !exists || bs == nil {
		return
	}

	done := force || (bs.totalTasks > 0 && (bs.succeedTasks+bs.failedTasks) >= bs.totalTasks)
	if done {
		if bs.timer != nil {
			bs.timer.Stop()
			bs.timer = nil
		}

		duration := time.Since(bs.startTime)
		payload := &bus.SyncDonePayload{
			BatchID:      bs.batchID,
			StartTime:    bs.startTime,
			EndTime:      time.Now(),
			Duration:     duration,
			TotalTasks:   bs.totalTasks,
			SucceedTasks: bs.succeedTasks,
			FailedTasks:  bs.failedTasks,
		}

		delete(c.batches, batchID)

		log.Printf("[Coordinator] Batch [%s] finished: Total=%d, Success=%d, Failed=%d, Duration=%v (Remaining active batches: %d)",
			batchID, payload.TotalTasks, payload.SucceedTasks, payload.FailedTasks, duration, len(c.batches))

		c.eb.Publish(ctx, bus.NewEvent(bus.EventSyncDone, payload))
	}
}

