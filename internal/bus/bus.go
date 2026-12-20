package bus

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"time"
)

// EventHandler 事件处理函数定义
type EventHandler func(ctx context.Context, event Event) error

// EventBus 事件总线接口
type EventBus interface {
	Subscribe(eventType EventType, handler EventHandler)
	SubscribeAll(handler EventHandler)
	Publish(ctx context.Context, event Event)
	PublishAsync(ctx context.Context, event Event)
	Close()
}

// busImpl 事件总线实现
type busImpl struct {
	mu           sync.RWMutex
	subscribers  map[EventType][]EventHandler
	allSubscribers []EventHandler
	workerPool   chan struct{} // 并发控制通道
	wg           sync.WaitGroup
	closed       bool
}

// NewEventBus 创建具有指定并发协程上限的事件总线
func NewEventBus(maxConcurrentWorkers int) EventBus {
	if maxConcurrentWorkers <= 0 {
		maxConcurrentWorkers = 50
	}
	return &busImpl{
		subscribers:    make(map[EventType][]EventHandler),
		allSubscribers: make([]EventHandler, 0),
		workerPool:     make(chan struct{}, maxConcurrentWorkers),
	}
}

// Subscribe 订阅指定类型的事件
func (b *busImpl) Subscribe(eventType EventType, handler EventHandler) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subscribers[eventType] = append(b.subscribers[eventType], handler)
}

// SubscribeAll 订阅所有类型的全局事件 (常用于日志、全局监控)
func (b *busImpl) SubscribeAll(handler EventHandler) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.allSubscribers = append(b.allSubscribers, handler)
}

// Publish 同步派发事件 (带 Recover 保护)
func (b *busImpl) Publish(ctx context.Context, event Event) {
	b.mu.RLock()
	if b.closed {
		b.mu.RUnlock()
		return
	}
	handlers := b.getHandlers(event.Type)
	b.mu.RUnlock()

	for _, handler := range handlers {
		b.safeExecute(ctx, handler, event)
	}
}

// PublishAsync 异步并发派发事件 (带 Worker Pool 与 Recover 保护)
func (b *busImpl) PublishAsync(ctx context.Context, event Event) {
	b.mu.RLock()
	if b.closed {
		b.mu.RUnlock()
		return
	}
	handlers := b.getHandlers(event.Type)
	if len(handlers) > 0 {
		b.wg.Add(len(handlers))
	}
	b.mu.RUnlock()

	for _, h := range handlers {
		handler := h
		go func() {
			defer b.wg.Done()
			b.workerPool <- struct{}{}
			defer func() { <-b.workerPool }()

			b.safeExecute(ctx, handler, event)
		}()
	}
}

// Close 关闭事件总线，等待在途异步任务完成
func (b *busImpl) Close() {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()

	b.wg.Wait()
}

// getHandlers 获取该事件匹配的所有订阅者 (含全局订阅者)
func (b *busImpl) getHandlers(eventType EventType) []EventHandler {
	var handlers []EventHandler
	if list, ok := b.subscribers[eventType]; ok {
		handlers = append(handlers, list...)
	}
	if len(b.allSubscribers) > 0 {
		handlers = append(handlers, b.allSubscribers...)
	}
	return handlers
}

// safeExecute 带有 panic 捕获的安全执行包装器
func (b *busImpl) safeExecute(ctx context.Context, handler EventHandler, event Event) {
	defer func() {
		if r := recover(); r != nil {
			stack := string(debug.Stack())
			log.Printf("[EventBus Panic] Event [%s] handler panicked: %v\nStack:\n%s", event.Type, r, stack)
		}
	}()

	if err := handler(ctx, event); err != nil {
		log.Printf("[EventBus Error] Event [%s] handler returned error: %v", event.Type, err)
	}
}

// Helper 函数：创建指定类型的标准 Event 对象
func NewEvent(eventType EventType, payload interface{}) Event {
	return Event{
		Type:      eventType,
		Timestamp: time.Now(),
		Payload:   payload,
	}
}

// Helper: 格式化事件概要字符串
func (e Event) String() string {
	return fmt.Sprintf("Event[Type=%s, Time=%s]", e.Type, e.Timestamp.Format("2006-01-02 15:04:05.000"))
}
