package scheduler

import (
	"context"
	"testing"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
)

func TestScheduler_AntiReentrantLock(t *testing.T) {
	eb := bus.NewEventBus(5)
	defer eb.Close()

	cfg := config.DefaultConfig()
	s := NewScheduler(eb, cfg)

	// 1. Cron Trigger -> should succeed
	payload1, err := s.TriggerSync(context.Background(), "cron")
	if err != nil {
		t.Fatalf("first cron trigger failed: %v", err)
	}
	if payload1.BatchID == "" {
		t.Fatalf("empty batch id")
	}

	if !s.IsRunning() {
		t.Fatalf("scheduler should be running")
	}

	// 2. Second Cron trigger while running -> should return ErrSyncAlreadyRunning
	_, err2 := s.TriggerSync(context.Background(), "cron")
	if err2 != ErrSyncAlreadyRunning {
		t.Fatalf("expected ErrSyncAlreadyRunning, got: %v", err2)
	}

	// 3. Manual triggers while Cron is running -> should succeed concurrently!
	payloadManual, errManual := s.TriggerSync(context.Background(), "manual_api", "qqsoft.1215")
	if errManual != nil {
		t.Fatalf("manual trigger should succeed concurrently: %v", errManual)
	}
	if payloadManual.BatchID == "" {
		t.Fatalf("empty manual batch id")
	}

	// 4. Emit EventSyncDone for Cron -> should release cron lock
	eb.Publish(context.Background(), bus.NewEvent(bus.EventSyncDone, &bus.SyncDonePayload{
		BatchID:      payload1.BatchID,
		Duration:     100 * time.Millisecond,
		TotalTasks:   1,
		SucceedTasks: 1,
	}))

	// 5. Emit EventSyncDone for Manual
	eb.Publish(context.Background(), bus.NewEvent(bus.EventSyncDone, &bus.SyncDonePayload{
		BatchID:      payloadManual.BatchID,
		Duration:     50 * time.Millisecond,
		TotalTasks:   1,
		SucceedTasks: 1,
	}))

	// Lock should now be released
	if s.IsRunning() {
		t.Fatalf("scheduler should not be running after all EventSyncDone")
	}

	// 6. Third trigger -> should succeed now
	payload3, err3 := s.TriggerSync(context.Background(), "cron")
	if err3 != nil {
		t.Fatalf("third trigger failed: %v", err3)
	}
	if payload3.BatchID == "" {
		t.Fatalf("empty batch id on third trigger")
	}
}

