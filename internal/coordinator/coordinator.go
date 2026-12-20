package coordinator

import (
	"context"
	"log"
	"sync"
	"time"

	"softweb/internal/bus"
)

type batchState struct {
	batchID           string
	startTime         time.Time
	totalTasks        int
	succeedTasks      int
	failedTasks       int
	awaitDispatchDone bool
	dispatchDone      bool
	timer             *time.Timer
}

type Coordinator struct {
	mu               sync.Mutex
	eb               bus.EventBus
	batches          map[string]*batchState
	completedBatches map[string]time.Time
}

func NewCoordinator(eb bus.EventBus) *Coordinator {
	c := &Coordinator{
		eb:               eb,
		batches:          make(map[string]*batchState),
		completedBatches: make(map[string]time.Time),
	}

	if eb != nil {
		eb.Subscribe(bus.EventSyncStart, c.handleSyncStart)
		eb.Subscribe(bus.EventSyncDispatchDone, c.handleSyncDispatchDone)
		eb.Subscribe(bus.EventDownloadTaskReady, c.handleTaskReady)
		eb.Subscribe(bus.EventDownloadSucceed, c.handleTaskSucceed)
		eb.Subscribe(bus.EventDownloadFailed, c.handleTaskFailed)
	}

	return c
}

func (c *Coordinator) pruneCompletedLocked(now time.Time) {
	for id, ts := range c.completedBatches {
		if now.Sub(ts) > 1*time.Hour {
			delete(c.completedBatches, id)
		}
	}
}

func (c *Coordinator) isBatchCompletedLocked(batchID string) bool {
	if batchID == "" || batchID == "default" {
		return false
	}
	_, done := c.completedBatches[batchID]
	return done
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
	awaitDispatch := false
	if payload != nil {
		batchID = payload.BatchID
		awaitDispatch = payload.AwaitDispatchDone
	}
	if batchID == "" {
		batchID = "default"
	}
	delete(c.completedBatches, batchID)

	bs := c.getOrCreateBatch(batchID)
	bs.awaitDispatchDone = awaitDispatch
	if bs.totalTasks == 0 && bs.succeedTasks == 0 && bs.failedTasks == 0 {
		bs.startTime = time.Now()
	}

	// 设立阶段兜底超时（避免长耗时抓取被 15 秒误杀；派发完成后由 EventSyncDispatchDone 即时裁决空批次）
	if bs.timer != nil {
		bs.timer.Stop()
	}
	fallbackDur := 15 * time.Second
	if awaitDispatch {
		fallbackDur = 20 * time.Minute
	}
	targetBatchID := batchID
	bs.timer = time.AfterFunc(fallbackDur, func() {
		c.checkAndEmitDone(context.Background(), targetBatchID, true)
	})

	return nil
}

func (c *Coordinator) handleSyncDispatchDone(ctx context.Context, event bus.Event) error {
	payload, _ := event.Payload.(*bus.SyncDispatchDonePayload)
	batchID := ""
	if payload != nil {
		batchID = payload.BatchID
	}
	if batchID == "" {
		batchID = "default"
	}

	c.mu.Lock()
	if c.isBatchCompletedLocked(batchID) {
		c.mu.Unlock()
		return nil
	}
	bs := c.getOrCreateBatch(batchID)
	bs.dispatchDone = true
	c.mu.Unlock()

	c.checkAndEmitDone(ctx, batchID, false)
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
	if c.isBatchCompletedLocked(batchID) {
		return nil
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
	payload, _ := event.Payload.(*bus.DownloadSuccessPayload)
	batchID := ""
	if payload != nil {
		batchID = payload.BatchID
	}
	if batchID == "" {
		batchID = "default"
	}

	c.mu.Lock()
	if c.isBatchCompletedLocked(batchID) {
		c.mu.Unlock()
		return nil
	}
	bs := c.getOrCreateBatch(batchID)
	bs.succeedTasks++
	c.mu.Unlock()

	c.checkAndEmitDone(ctx, batchID, false)
	return nil
}

func (c *Coordinator) handleTaskFailed(ctx context.Context, event bus.Event) error {
	payload, _ := event.Payload.(*bus.DownloadFailedPayload)
	batchID := ""
	if payload != nil {
		batchID = payload.BatchID
	}
	if batchID == "" {
		batchID = "default"
	}

	c.mu.Lock()
	if c.isBatchCompletedLocked(batchID) {
		c.mu.Unlock()
		return nil
	}
	bs := c.getOrCreateBatch(batchID)
	bs.failedTasks++
	c.mu.Unlock()

	c.checkAndEmitDone(ctx, batchID, false)
	return nil
}

func (c *Coordinator) checkAndEmitDone(ctx context.Context, batchID string, force bool) {
	c.mu.Lock()
	bs, exists := c.batches[batchID]
	if !exists || bs == nil {
		c.mu.Unlock()
		return
	}

	done := force
	if !done {
		if bs.awaitDispatchDone {
			done = bs.dispatchDone && (bs.totalTasks == 0 || (bs.succeedTasks+bs.failedTasks) >= bs.totalTasks)
		} else {
			done = bs.totalTasks > 0 && (bs.succeedTasks+bs.failedTasks) >= bs.totalTasks
		}
	}
	if !done {
		c.mu.Unlock()
		return
	}

	if bs.timer != nil {
		bs.timer.Stop()
		bs.timer = nil
	}

	now := time.Now()
	duration := now.Sub(bs.startTime)
	payload := &bus.SyncDonePayload{
		BatchID:      bs.batchID,
		StartTime:    bs.startTime,
		EndTime:      now,
		Duration:     duration,
		TotalTasks:   bs.totalTasks,
		SucceedTasks: bs.succeedTasks,
		FailedTasks:  bs.failedTasks,
	}

	delete(c.batches, batchID)
	if batchID != "default" {
		c.pruneCompletedLocked(now)
		c.completedBatches[batchID] = now
	}
	remaining := len(c.batches)
	c.mu.Unlock()

	log.Printf("[Coordinator] Batch [%s] finished: Total=%d, Success=%d, Failed=%d, Duration=%v (Remaining active batches: %d)",
		batchID, payload.TotalTasks, payload.SucceedTasks, payload.FailedTasks, duration, remaining)

	// Publish AFTER releasing c.mu to eliminate lock-reentry deadlock if any EventSyncDone subscriber re-enters Coordinator
	if c.eb != nil {
		c.eb.Publish(ctx, bus.NewEvent(bus.EventSyncDone, payload))
	}
}
