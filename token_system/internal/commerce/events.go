package commerce

import (
	"context"
	"log"
	"sync"
	"time"
)

const EventOrderPaid = "OrderPaid"

type Event struct {
	Type     string    `json:"type"`
	OrderNo  string    `json:"order_no,omitempty"`
	TenantID int64     `json:"tenant_id"`
	Amount   string    `json:"amount"`
	Currency string    `json:"currency"`
	At       time.Time `json:"at"`
}

type Bus interface {
	Publish(ctx context.Context, ev Event) error
}

type LogBus struct{}

func (LogBus) Publish(_ context.Context, ev Event) error {
	log.Printf("commerce event type=%s order=%s tenant=%d amount=%s %s", ev.Type, ev.OrderNo, ev.TenantID, ev.Amount, ev.Currency)
	return nil
}

type MemoryBus struct {
	mu     sync.Mutex
	Events []Event
}

func (b *MemoryBus) Publish(_ context.Context, ev Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Events = append(b.Events, ev)
	return nil
}
