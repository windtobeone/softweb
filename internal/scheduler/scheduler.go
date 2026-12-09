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
	"softweb/internal/database"
)

var (
	ErrSyncAlreadyRunning = errors.New("cron sync task is already running, please wait for it to finish")
)

// Scheduler 同步任务调度器 (支持 Cron 定时自动巡检、手动多任务并发派发、防重入与 SQLite 自动维护)
type Scheduler struct {
	mu            sync.Mutex
	eb            bus.EventBus
	cfg           *config.Config
	db            *database.DB
	isCronRunning bool
	activeBatches map[string]string // batchID -> triggerType
	lastSyncTime  time.Time
	nextSyncTime  time.Time
	cronStarted   bool
	reloadChan    chan struct{}
	stopChan      chan struct{}
	stopOnce      sync.Once
}

// NewScheduler 创建调度器实例并订阅 EventSyncDone 释放锁
func NewScheduler(eb bus.EventBus, cfg *config.Config, dbs ...*database.DB) *Scheduler {
	var dbInstance *database.DB
	if len(dbs) > 0 {
		dbInstance = dbs[0]
	}
	s := &Scheduler{
		eb:            eb,
		cfg:           cfg,
		db:            dbInstance,
		activeBatches: make(map[string]string),
		reloadChan:    make(chan struct{}, 1),
		stopChan:      make(chan struct{}),
	}

	// 订阅同步完成事件，自动释放对应批次的活动状态并在空闲时触发 DB 自动维护
	if eb != nil {
		eb.Subscribe(bus.EventSyncDone, s.handleSyncDone)
	}

	return s
}

// Start launches the background Cron auto-update loop. Safe to call once.
func (s *Scheduler) Start(ctx context.Context, onBeforeSync func(context.Context)) {
	s.mu.Lock()
	if s.cronStarted {
		s.mu.Unlock()
		return
	}
	s.cronStarted = true
	s.mu.Unlock()

	go s.runCronLoop(ctx, onBeforeSync)
}

// ReloadCron recalculates the next scheduled execution when config.Sync.Cron changes.
func (s *Scheduler) ReloadCron() {
	select {
	case s.reloadChan <- struct{}{}:
	default:
	}
}

func (s *Scheduler) runCronLoop(ctx context.Context, onBeforeSync func(context.Context)) {
	for {
		expr := "0 2 * * *"
		if s.cfg != nil {
			s.cfg.RLock()
			cronVal := s.cfg.Sync.Cron
			s.cfg.RUnlock()
			if cronVal != "" {
				expr = cronVal
			}
		}

		sched, err := ParseCron(expr)
		if err != nil {
			log.Printf("[Scheduler] Invalid cron expression %q (%v), falling back to '0 2 * * *'", expr, err)
			sched, _ = ParseCron("0 2 * * *")
		}

		now := time.Now()
		nextRun := sched.Next(now)

		s.mu.Lock()
		s.nextSyncTime = nextRun
		s.mu.Unlock()

		if nextRun.IsZero() {
			log.Printf("[Scheduler] Could not compute next run for cron %q, retrying in 1h", expr)
			nextRun = now.Add(time.Hour)
		} else {
			log.Printf("[Scheduler] ⏰ Cron 定时自动更新已就绪 (%s)，下次巡检时间: %s", expr, nextRun.Format("2006-01-02 15:04:05"))
		}

		waitDur := time.Until(nextRun)
		if waitDur < time.Second {
			waitDur = time.Second
		}
		timer := time.NewTimer(waitDur)

		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.stopChan:
			timer.Stop()
			return
		case <-s.reloadChan:
			timer.Stop()
			log.Println("[Scheduler] 检测到 Cron 配置热变更，正在重新计算下次巡检时间...")
			continue
		case <-timer.C:
			s.executeCronCycle(onBeforeSync)
		}
	}
}

func (s *Scheduler) executeCronCycle(onBeforeSync func(context.Context)) {
	log.Println("[Scheduler] ⏰ 触发周期性自动更新巡检任务...")

	// 1. 优先刷新上游目录大盘（例如 Winget / BrewCask）以感知新版本发布
	if onBeforeSync != nil {
		preCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		onBeforeSync(preCtx)
		cancel()
	}

	// 2. 检查是否有启用的订阅软件
	if s.db != nil {
		var enabledCount int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM tool_sync_subscription WHERE enabled = 1`).Scan(&enabledCount); err == nil && enabledCount == 0 {
			log.Println("[Scheduler] 本轮定时巡检跳过下载：当前暂无已启用的订阅软件。")
			return
		}
	}

	// 3. 触发定时同步（自动比对版本并下载更新）
	if _, err := s.TriggerSync(context.Background(), "cron"); err != nil {
		log.Printf("[Scheduler] ⚠️ 定时自动更新触发跳过: %v", err)
	}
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
		AwaitDispatchDone: true,
	}

	log.Printf("[Scheduler] Triggering sync round: BatchID=%s, TriggerType=%s, Targets=%v (Active Batches: %d)",
		batchID, triggerType, targetSoftwareIDs, activeCount)

	// 异步向事件总线广播 EventSyncStart，所有 Fetcher/Parser 派发完毕后发送 EventSyncDispatchDone
	go func() {
		bgCtx := context.Background()
		s.eb.Publish(bgCtx, bus.NewEvent(bus.EventSyncStart, payload))
		s.eb.Publish(bgCtx, bus.NewEvent(bus.EventSyncDispatchDone, &bus.SyncDispatchDonePayload{
			BatchID: batchID,
		}))
	}()

	return payload, nil
}

// handleSyncDone 响应 EventSyncDone，释放对应批次状态并在空闲时触发 SQLite 自动维护
func (s *Scheduler) handleSyncDone(ctx context.Context, event bus.Event) error {
	s.mu.Lock()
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
	remainingBatches := len(s.activeBatches)
	s.mu.Unlock()

	// 当所有并发同步批次均已完成且队列空闲时，异步执行 SQLite 物理 WAL 截断与查询优化器分析 (自动健康维护)
	if remainingBatches == 0 && s.db != nil {
		go s.runDatabaseMaintenance()
	}

	return nil
}

// runDatabaseMaintenance 执行 SQLite 自动检查点截断与查询优化
func (s *Scheduler) runDatabaseMaintenance() {
	if s.db == nil {
		return
	}
	start := time.Now()
	// 1. 物理截断 WAL 文件为 0 字节，将所有脏页全部同步写入主库
	if _, err := s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE);"); err != nil {
		log.Printf("[DB Maintenance] ⚠️ WAL checkpoint failed: %v", err)
	} else {
		log.Printf("[DB Maintenance] ✅ SQLite WAL checkpoint (TRUNCATE) completed in %v", time.Since(start))
	}

	// 2. 更新 SQLite 查询优化器内部直方图统计
	if _, err := s.db.Exec("PRAGMA optimize;"); err != nil {
		log.Printf("[DB Maintenance] ⚠️ PRAGMA optimize failed: %v", err)
	}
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
	nextStr := ""
	if !s.nextSyncTime.IsZero() {
		nextStr = s.nextSyncTime.Format("2006-01-02 15:04:05")
	}
	lastStr := ""
	if !s.lastSyncTime.IsZero() {
		lastStr = s.lastSyncTime.Format("2006-01-02 15:04:05")
	}
	cronExpr := ""
	if s.cfg != nil {
		cronExpr = s.cfg.Sync.Cron
	}
	return map[string]interface{}{
		"is_running":      s.isCronRunning || len(s.activeBatches) > 0,
		"active_batches":  len(s.activeBatches),
		"is_cron_running": s.isCronRunning,
		"last_sync_time":  lastStr,
		"next_sync_time":  nextStr,
		"cron_enabled":    s.cronStarted,
		"cron":            cronExpr,
	}
}

// Stop 停止调度器常驻任务
func (s *Scheduler) Stop() {
	s.stopOnce.Do(func() {
		close(s.stopChan)
	})
}

