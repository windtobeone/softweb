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
	ErrSyncAlreadyRunning = errors.New("cron sync task is already running, please wait for it to finish")
)

// Scheduler 同步任务调度器 (支持手动多任务并发派发与定时巡检防重入)
type Scheduler struct {
	mu            sync.Mutex
	eb            bus.EventBus
	cfg           *config.Config
	isCronRunning bool
	activeBatches map[string]string // batchID -> triggerType
	lastSyncTime  time.Time
	stopChan      chan struct{}
}

// NewScheduler 创建调度器实例并订阅 EventSyncDone 释放锁
func NewScheduler(eb bus.EventBus, cfg *config.Config) *Scheduler {
	s := &Scheduler{
		eb:            eb,
		cfg:           cfg,
		activeBatches: make(map[string]string),
		stopChan:      make(chan struct{}),
	}

	// 订阅同步完成事件，自动释放对应批次的活动状态
	if eb != nil {
		eb.Subscribe(bus.EventSyncDone, s.handleSyncDone)
	}

	return s
}

// TriggerSync 手动或接口触发一轮同步 (Cron 定时任务保持防重入，手动点选支持高并发多任务独立派发)
func (s *Scheduler) TriggerSync(ctx context.Context, triggerType string, targetSoftwareIDs ...string) (*bus.SyncStartPayload, error) {
	s.mu.Lock()

	// 仅对全量定时巡检任务（cron）进行防重入互斥锁定
	if triggerType == "cron" {
		if s.isCronRunning {
			s.mu.Unlock()
			return nil, ErrSyncAlreadyRunning
		}
		s.isCronRunning = true
	}

	batchID := fmt.Sprintf("batch-%s-%d", triggerType, time.Now().UnixMilli())
	s.activeBatches[batchID] = triggerType
	s.lastSyncTime = time.Now()
	activeCount := len(s.activeBatches)
	s.mu.Unlock()

	payload := &bus.SyncStartPayload{
		BatchID:           batchID,
		TriggerType:       triggerType,
		StartTime:         time.Now(),
		TargetSoftwareIDs: targetSoftwareIDs,
	}

	log.Printf("[Scheduler] Triggering sync round: BatchID=%s, TriggerType=%s, Targets=%v (Active Batches: %d)",
		batchID, triggerType, targetSoftwareIDs, activeCount)

	// 异步向事件总线广播 EventSyncStart (非阻塞，API 在 1ms 内瞬间向前端返回 200 OK)
	go func() {
		bgCtx := context.Background()
		s.eb.Publish(bgCtx, bus.NewEvent(bus.EventSyncStart, payload))
	}()

	return payload, nil
}

// handleSyncDone 响应 EventSyncDone，释放对应批次状态
func (s *Scheduler) handleSyncDone(ctx context.Context, event bus.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	payload, ok := event.Payload.(*bus.SyncDonePayload)
	if ok && payload != nil {
		log.Printf("[Scheduler] Received EventSyncDone for Batch [%s]: Total=%d, Succeed=%d, Failed=%d, Duration=%v",
			payload.BatchID, payload.TotalTasks, payload.SucceedTasks, payload.FailedTasks, payload.Duration)

		if triggerType, exists := s.activeBatches[payload.BatchID]; exists {
			if triggerType == "cron" {
				s.isCronRunning = false
			}
			delete(s.activeBatches, payload.BatchID)
		}
	}

	return nil
}

// IsRunning 返回当前是否有正在执行的同步任务 (包含定时与手动并发任务)
func (s *Scheduler) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.isCronRunning || len(s.activeBatches) > 0
}

// GetStatus 返回调度器当前运行状态
func (s *Scheduler) GetStatus() map[string]interface{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]interface{}{
		"is_running":      s.isCronRunning || len(s.activeBatches) > 0,
		"active_batches":  len(s.activeBatches),
		"is_cron_running": s.isCronRunning,
		"last_sync_time":  s.lastSyncTime.Format(time.RFC3339),
		"cron":            s.cfg.Sync.Cron,
	}
}

// Stop 停止调度器常驻任务
func (s *Scheduler) Stop() {
	close(s.stopChan)
}

