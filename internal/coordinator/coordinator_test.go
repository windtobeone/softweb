package coordinator

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"softweb/internal/bus"
)

func TestCoordinator_SyncDoneLifeCycle(t *testing.T) {
	eb := bus.NewEventBus(5)
	defer eb.Close()

	_ = NewCoordinator(eb)

	var doneEmitted int32
	var finalPayload *bus.SyncDonePayload

	eb.Subscribe(bus.EventSyncDone, func(ctx context.Context, event bus.Event) error {
		atomic.AddInt32(&doneEmitted, 1)
		if p, ok := event.Payload.(*bus.SyncDonePayload); ok {
			finalPayload = p
		}
		return nil
	})

	// 1. Start sync
	eb.Publish(context.Background(), bus.NewEvent(bus.EventSyncStart, &bus.SyncStartPayload{
		BatchID: "batch-c-1",
	}))

	// 2. Ready 2 tasks
	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadTaskReady, &bus.DownloadTaskPayload{
		BatchID: "batch-c-1",
		TaskID:  "task-1",
	}))
	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadTaskReady, &bus.DownloadTaskPayload{
		BatchID: "batch-c-1",
		TaskID:  "task-2",
	}))

	// 3. Complete task 1
	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadSucceed, &bus.DownloadSuccessPayload{
		BatchID: "batch-c-1",
		TaskID:  "task-1",
	}))

	// Not done yet
	if atomic.LoadInt32(&doneEmitted) != 0 {
		t.Fatalf("EventSyncDone should not be emitted before all tasks finish")
	}

	// 4. Fail task 2
	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadFailed, &bus.DownloadFailedPayload{
		BatchID: "batch-c-1",
		TaskID:  "task-2",
	}))


	// Should be done now
	time.Sleep(50 * time.Millisecond)
	if atomic.LoadInt32(&doneEmitted) != 1 {
		t.Fatalf("expected EventSyncDone emitted once, got %d", doneEmitted)
	}
	if finalPayload == nil || finalPayload.TotalTasks != 2 || finalPayload.SucceedTasks != 1 || finalPayload.FailedTasks != 1 {
		t.Fatalf("unexpected final payload: %+v", finalPayload)
	}
}

func TestCoordinator_AwaitDispatchDoneAndOutOfOrderStart(t *testing.T) {
	eb := bus.NewEventBus(5)
	defer eb.Close()

	_ = NewCoordinator(eb)

	var doneEmitted int32
	var lastDone *bus.SyncDonePayload
	eb.Subscribe(bus.EventSyncDone, func(ctx context.Context, event bus.Event) error {
		if p, ok := event.Payload.(*bus.SyncDonePayload); ok {
			lastDone = p
		}
		atomic.AddInt32(&doneEmitted, 1)
		return nil
	})

	// 1. AwaitDispatchDone=true: task succeeds before dispatch completes -> should NOT emit EventSyncDone yet
	eb.Publish(context.Background(), bus.NewEvent(bus.EventSyncStart, &bus.SyncStartPayload{
		BatchID:           "batch-dispatch-1",
		AwaitDispatchDone: true,
	}))
	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadTaskReady, &bus.DownloadTaskPayload{
		BatchID: "batch-dispatch-1",
		TaskID:  "task-a",
	}))
	eb.Publish(context.Background(), bus.NewEvent(bus.EventDownloadSucceed, &bus.DownloadSuccessPayload{
		BatchID: "batch-dispatch-1",
		TaskID:  "task-a",
	}))
	if atomic.LoadInt32(&doneEmitted) != 0 {
		t.Fatalf("expected EventSyncDone to wait for EventSyncDispatchDone")
	}

	eb.Publish(context.Background(), bus.NewEvent(bus.EventSyncDispatchDone, &bus.SyncDispatchDonePayload{
		BatchID: "batch-dispatch-1",
	}))
	if atomic.LoadInt32(&doneEmitted) != 1 || lastDone == nil || lastDone.TotalTasks != 1 || lastDone.SucceedTasks != 1 {
		t.Fatalf("expected EventSyncDone after dispatch complete, count=%d payload=%+v", doneEmitted, lastDone)
	}

	// 2. Zero-task batch emits immediately on EventSyncDispatchDone
	eb.Publish(context.Background(), bus.NewEvent(bus.EventSyncStart, &bus.SyncStartPayload{
		BatchID:           "batch-dispatch-empty",
		AwaitDispatchDone: true,
	}))
	if atomic.LoadInt32(&doneEmitted) != 1 {
		t.Fatalf("expected 0-task batch to wait for EventSyncDispatchDone")
	}
	eb.Publish(context.Background(), bus.NewEvent(bus.EventSyncDispatchDone, &bus.SyncDispatchDonePayload{
		BatchID: "batch-dispatch-empty",
	}))
	if atomic.LoadInt32(&doneEmitted) != 2 || lastDone == nil || lastDone.BatchID != "batch-dispatch-empty" || lastDone.TotalTasks != 0 {
		t.Fatalf("expected immediate 0-task EventSyncDone, count=%d payload=%+v", doneEmitted, lastDone)
	}
}
