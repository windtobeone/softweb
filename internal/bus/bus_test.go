package bus

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestEventBus_SyncPublish(t *testing.T) {
	eb := NewEventBus(10)
	defer eb.Close()

	var receivedCount int32
	eb.Subscribe(EventSyncStart, func(ctx context.Context, event Event) error {
		payload, ok := event.Payload.(*SyncStartPayload)
		if !ok || payload.BatchID != "batch-001" {
			t.Errorf("unexpected payload: %+v", event.Payload)
		}
		atomic.AddInt32(&receivedCount, 1)
		return nil
	})

	eb.Publish(context.Background(), NewEvent(EventSyncStart, &SyncStartPayload{
		BatchID:     "batch-001",
		TriggerType: "manual",
	}))

	if atomic.LoadInt32(&receivedCount) != 1 {
		t.Fatalf("expected 1 received event, got %d", receivedCount)
	}
}

func TestEventBus_AsyncPublish(t *testing.T) {
	eb := NewEventBus(10)
	defer eb.Close()

	var count int32
	eb.Subscribe(EventDownloadSucceed, func(ctx context.Context, event Event) error {
		time.Sleep(10 * time.Millisecond)
		atomic.AddInt32(&count, 1)
		return nil
	})

	for i := 0; i < 5; i++ {
		eb.PublishAsync(context.Background(), NewEvent(EventDownloadSucceed, &DownloadSuccessPayload{
			TaskID: "task-test",
		}))
	}

	eb.Close() // waits for all async tasks

	if atomic.LoadInt32(&count) != 5 {
		t.Fatalf("expected 5 async handled events, got %d", count)
	}
}

func TestEventBus_PanicRecover(t *testing.T) {
	eb := NewEventBus(5)
	defer eb.Close()

	var nextHandlerExecuted int32

	// Handler 1: Panics
	eb.Subscribe(EventDownloadFailed, func(ctx context.Context, event Event) error {
		panic("simulated fatal component crash")
	})

	// Handler 2: Should still execute normally
	eb.Subscribe(EventDownloadFailed, func(ctx context.Context, event Event) error {
		atomic.AddInt32(&nextHandlerExecuted, 1)
		return nil
	})

	// Should not crash the test process
	eb.Publish(context.Background(), NewEvent(EventDownloadFailed, &DownloadFailedPayload{
		TaskID:   "task-panic",
		ErrorMsg: "test panic",
	}))

	if atomic.LoadInt32(&nextHandlerExecuted) != 1 {
		t.Fatalf("subsequent handler did not execute after panic")
	}
}

func TestEventBus_SubscribeAll(t *testing.T) {
	eb := NewEventBus(10)
	defer eb.Close()

	var allCount int32
	eb.SubscribeAll(func(ctx context.Context, event Event) error {
		atomic.AddInt32(&allCount, 1)
		return nil
	})

	eb.Publish(context.Background(), NewEvent(EventSyncStart, &SyncStartPayload{}))
	eb.Publish(context.Background(), NewEvent(EventSyncDone, &SyncDonePayload{}))

	if atomic.LoadInt32(&allCount) != 2 {
		t.Fatalf("expected 2 global events, got %d", allCount)
	}
}

func TestEventBus_HandlerError(t *testing.T) {
	eb := NewEventBus(5)
	defer eb.Close()

	eb.Subscribe(EventMetaRefreshFailed, func(ctx context.Context, event Event) error {
		return errors.New("network unreachable")
	})

	// Should safely log and not break
	eb.Publish(context.Background(), NewEvent(EventMetaRefreshFailed, &MetaRefreshFailedPayload{
		Source: "winget",
	}))
}
