package usage

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

// Emitter delivers a usage event. Phase 06 writes MySQL; phase 07 swaps to Kafka.
type Emitter interface {
	Emit(ctx context.Context, ev Event) error
}

// DropEmitter discards events. Used when MySQL is unavailable so forwarding still works.
type DropEmitter struct{}

func (DropEmitter) Emit(_ context.Context, ev Event) error {
	log.Printf("usage drop request_id=%s (emitter disabled)", ev.RequestID)
	return nil
}

// MemoryEmitter records events in process for tests.
type MemoryEmitter struct {
	mu     sync.Mutex
	Events []Event
	Err    error
}

func NewMemoryEmitter() *MemoryEmitter {
	return &MemoryEmitter{Events: make([]Event, 0)}
}

func (m *MemoryEmitter) Emit(_ context.Context, ev Event) error {
	if m.Err != nil {
		return m.Err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.Events {
		if existing.RequestID == ev.RequestID {
			return nil
		}
	}
	copied := ev
	if len(ev.ExtraUsage) > 0 {
		copied.ExtraUsage = append(jsonRaw(nil), ev.ExtraUsage...)
	}
	m.Events = append(m.Events, copied)
	return nil
}

func jsonRaw(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func (m *MemoryEmitter) Last() (Event, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.Events) == 0 {
		return Event{}, false
	}
	return m.Events[len(m.Events)-1], true
}

func (m *MemoryEmitter) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.Events)
}

// Async wraps an Emitter with a bounded in-memory queue. Full queue drops and logs.
// This prototypes Kafka async without a Kafka client.
type Async struct {
	inner   Emitter
	ch      chan Event
	retries int
	closed  atomic.Bool
	wg      sync.WaitGroup
}

func NewAsync(inner Emitter, queueSize, workers, retries int) *Async {
	if inner == nil {
		inner = DropEmitter{}
	}
	if queueSize < 1 {
		queueSize = 1024
	}
	if workers < 1 {
		workers = 1
	}
	if retries < 1 {
		retries = 1
	}
	a := &Async{
		inner:   inner,
		ch:      make(chan Event, queueSize),
		retries: retries,
	}
	for i := 0; i < workers; i++ {
		a.wg.Add(1)
		go a.worker()
	}
	return a
}

func (a *Async) Emit(_ context.Context, ev Event) error {
	if a.closed.Load() {
		log.Printf("usage queue closed drop request_id=%s", ev.RequestID)
		return nil
	}
	defer func() {
		_ = recover()
	}()
	select {
	case a.ch <- ev:
	default:
		log.Printf("usage queue full drop request_id=%s", ev.RequestID)
	}
	return nil
}

func (a *Async) worker() {
	defer a.wg.Done()
	for ev := range a.ch {
		var err error
		for i := 0; i < a.retries; i++ {
			err = a.inner.Emit(context.Background(), ev)
			if err == nil {
				break
			}
			time.Sleep(time.Duration(40*(i+1)) * time.Millisecond)
		}
		if err != nil {
			log.Printf("usage emit failed request_id=%s: %v", ev.RequestID, err)
		}
	}
}

func (a *Async) Close(timeout time.Duration) {
	if !a.closed.CompareAndSwap(false, true) {
		return
	}
	close(a.ch)
	done := make(chan struct{})
	go func() {
		a.wg.Wait()
		close(done)
	}()
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	select {
	case <-done:
	case <-time.After(timeout):
		log.Printf("usage queue drain timeout")
	}
}
