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

	// First trigger -> should succeed
	payload1, err := s.TriggerSync(context.Background(), "test")
	if err != nil {
		t.Fatalf("first trigger failed: %v", err)
	}
	if payload1.BatchID == "" {
		t.Fatalf("empty batch id")
	}

	if !s.IsRunning() {
		t.Fatalf("scheduler should be running")
	}

	// Second trigger while running -> should return ErrSyncAlreadyRunning
	_, err2 := s.TriggerSync(context.Background(), "test")
	if err2 != ErrSyncAlreadyRunning {
		t.Fatalf("expected ErrSyncAlreadyRunning, got: %v", err2)
	}

	// Emit EventSyncDone -> should release lock
	eb.Publish(context.Background(), bus.NewEvent(bus.EventSyncDone, &bus.SyncDonePayload{
		BatchID:      payload1.BatchID,
		Duration:     100 * time.Millisecond,
		TotalTasks:   1,
		SucceedTasks: 1,
	}))

	// Lock should now be released
	if s.IsRunning() {
		t.Fatalf("scheduler should not be running after EventSyncDone")
	}

	// Third trigger -> should succeed now
	payload3, err3 := s.TriggerSync(context.Background(), "test-2")
	if err3 != nil {
		t.Fatalf("third trigger failed: %v", err3)
	}
	if payload3.BatchID == "" {
		t.Fatalf("empty batch id on third trigger")
	}
}
