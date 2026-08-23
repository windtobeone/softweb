package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
)

var (
	ErrSyncAlreadyRunning = errors.New("sync task is already running, please wait for it to finish")
)

// Scheduler 同步任务调度器 (极薄设计，仅防重入与触发 EventSyncStart)
type Scheduler struct {
	mu           sync.Mutex
	eb           bus.EventBus
	cfg          *config.Config
	isRunning    bool
	currentBatch string
	lastSyncTime time.Time
	stopChan     chan struct{}
}

// NewScheduler 创建调度器实例并订阅 EventSyncDone 释放锁
func NewScheduler(eb bus.EventBus, cfg *config.Config) *Scheduler {
	s := &Scheduler{
		eb:       eb,
		cfg:      cfg,
		stopChan: make(chan struct{}),
	}

	// 订阅同步完成事件，自动释放防重入锁
	if eb != nil {
		eb.Subscribe(bus.EventSyncDone, s.handleSyncDone)
	}

	return s
}

// TriggerSync 手动或接口触发一轮同步 (内置防重入锁)
func (s *Scheduler) TriggerSync(ctx context.Context, triggerType string, targetSoftwareIDs ...string) (*bus.SyncStartPayload, error) {
	s.mu.Lock()
	if s.isRunning {
		s.mu.Unlock()
		return nil, ErrSyncAlreadyRunning
	}

	batchID := fmt.Sprintf("batch-%d", time.Now().UnixMilli())
	s.isRunning = true
	s.currentBatch = batchID
	s.lastSyncTime = time.Now()
	s.mu.Unlock()

	payload := &bus.SyncStartPayload{
		BatchID:           batchID,
		TriggerType:       triggerType,
		StartTime:         time.Now(),
		TargetSoftwareIDs: targetSoftwareIDs,
	}

	log.Printf("[Scheduler] Triggering sync round: BatchID=%s, TriggerType=%s, Targets=%v",
		batchID, triggerType, targetSoftwareIDs)

	// 向事件总线广播 EventSyncStart
	s.eb.Publish(ctx, bus.NewEvent(bus.EventSyncStart, payload))

	return payload, nil
}

// handleSyncDone 响应 EventSyncDone，释放互斥锁
func (s *Scheduler) handleSyncDone(ctx context.Context, event bus.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	payload, ok := event.Payload.(*bus.SyncDonePayload)
	if ok && payload != nil {
		log.Printf("[Scheduler] Received EventSyncDone for Batch [%s]: Total=%d, Succeed=%d, Failed=%d, Duration=%v",
			payload.BatchID, payload.TotalTasks, payload.SucceedTasks, payload.FailedTasks, payload.Duration)
	} else {
		log.Printf("[Scheduler] Received EventSyncDone, releasing reentrant lock.")
	}

	s.isRunning = false
	s.currentBatch = ""
	return nil
}

// IsRunning 返回当前是否正在执行同步
func (s *Scheduler) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.isRunning
}

// GetStatus 返回调度器当前运行状态
func (s *Scheduler) GetStatus() map[string]interface{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]interface{}{
		"is_running":     s.isRunning,
		"current_batch":  s.currentBatch,
		"last_sync_time": s.lastSyncTime.Format(time.RFC3339),
		"cron":           s.cfg.Sync.Cron,
	}
}

// Stop 停止调度器常驻任务
func (s *Scheduler) Stop() {
	close(s.stopChan)
}
