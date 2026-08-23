package logger

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"time"

	"softweb/internal/bus"
)

// LogEntry 结构化日志实体
type LogEntry struct {
	Timestamp string        `json:"timestamp"`
	Level     string        `json:"level"`
	EventType bus.EventType `json:"event_type,omitempty"`
	Message   string        `json:"message"`
	Payload   interface{}   `json:"payload,omitempty"`
}

// EventLogger 事件日志记录器
type EventLogger struct {
	bus bus.EventBus
}

// NewEventLogger 创建并注册事件日志记录器到 EventBus
func NewEventLogger(eb bus.EventBus) *EventLogger {
	el := &EventLogger{bus: eb}
	if eb != nil {
		eb.SubscribeAll(el.handleEvent)
	}
	return el
}

func (el *EventLogger) handleEvent(ctx context.Context, event bus.Event) error {
	level := "INFO"
	msg := fmt.Sprintf("Event triggered: %s", event.Type)

	switch event.Type {
	case bus.EventDownloadFailed, bus.EventMetaRefreshFailed:
		level = "WARN"
		if payload, ok := event.Payload.(*bus.DownloadFailedPayload); ok {
			msg = fmt.Sprintf("[%s] Download failed at stage [%s]: %s", payload.SoftwareName, payload.Stage, payload.ErrorMsg)
		} else if payload, ok := event.Payload.(*bus.MetaRefreshFailedPayload); ok {
			msg = fmt.Sprintf("[%s] Metadata refresh failed: %s (using cache: %v)", payload.Source, payload.ErrorMsg, payload.UsingCache)
		}
	case bus.EventDownloadSucceed:
		if payload, ok := event.Payload.(*bus.DownloadSuccessPayload); ok {
			msg = fmt.Sprintf("[%s %s %s] Download and hash verified successfully -> %s", payload.SoftwareName, payload.Version, payload.Arch, payload.LocalFilePath)
		}
	case bus.EventSyncStart:
		if payload, ok := event.Payload.(*bus.SyncStartPayload); ok {
			msg = fmt.Sprintf("Sync cycle started [Batch=%s, Trigger=%s]", payload.BatchID, payload.TriggerType)
		}
	case bus.EventSyncDone:
		if payload, ok := event.Payload.(*bus.SyncDonePayload); ok {
			msg = fmt.Sprintf("Sync cycle finished [Batch=%s, Duration=%v, Total=%d, Success=%d, Failed=%d, Skipped=%d]",
				payload.BatchID, payload.Duration, payload.TotalTasks, payload.SucceedTasks, payload.FailedTasks, payload.SkippedTasks)
		}
	}

	// 打印标准格式日志
	if level == "WARN" || level == "ERROR" {
		log.Printf("[%s] [%s] %s", level, event.Type, msg)
	} else {
		log.Printf("[%s] [%s] %s", level, event.Type, msg)
	}

	return nil
}


// LogJSON 输出 JSON 格式结构化日志
func LogJSON(level, msg string, extra interface{}) {
	entry := LogEntry{
		Timestamp: time.Now().Format(time.RFC3339),
		Level:     level,
		Message:   msg,
		Payload:   extra,
	}
	data, _ := json.Marshal(entry)
	fmt.Fprintln(os.Stdout, string(data))
}
