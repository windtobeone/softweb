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
