package billing

import (
	"context"
	"log"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/segmentio/kafka-go"

	"token_system/internal/ha"
	"token_system/internal/metering"
	"token_system/internal/usage"
)

type Worker struct {
	Svc   *Service
	RDB   *redis.Client
	Every time.Duration
	Batch int
	Lease ha.Lease
}

func (w *Worker) Poll(ctx context.Context) {
	every := w.Every
	if every <= 0 {
		every = 2 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	w.settleBatch(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.settleBatch(ctx)
		}
	}
}

func (w *Worker) settleBatch(ctx context.Context) {
	if w == nil || w.Svc == nil {
		return
	}
	lease := w.Lease
	if lease.RDB == nil {
		lease.RDB = w.RDB
	}
	if lease.Name == "" {
		lease.Name = "billing-poll"
	}
	if !lease.Hold(ctx) {
		return
	}
	holds, err := w.Svc.Store.ListSettleable(ctx, w.batch())
	if err != nil {
		log.Printf("billing worker poll: %v", err)
		return
	}
	for _, h := range holds {
		if err := w.settle(ctx, h.RequestID); err != nil {
			log.Printf("billing charge request_id=%s: %v", h.RequestID, err)
		}
	}
}

func (w *Worker) Consume(ctx context.Context, brokers []string, topic, group string) {
	if len(brokers) == 0 || topic == "" {
		return
	}
	if group == "" {
		group = usage.GroupBilling
	}
	r := kafka.NewReader(kafka.ReaderConfig{
		Brokers:        brokers,
		GroupID:        group,
		Topic:          topic,
		StartOffset:    kafka.FirstOffset,
		MinBytes:       1,
		MaxBytes:       10e6,
		MaxWait:        500 * time.Millisecond,
		CommitInterval: 0,
		QueueCapacity:  128,
	})
	defer r.Close()
	log.Printf("billing worker consuming topic=%s group=%s", topic, group)
	for {
		msg, err := r.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("billing fetch: %v", err)
			time.Sleep(400 * time.Millisecond)
			continue
		}
		ev, decErr := metering.DecodeEvent(msg.Value)
		if decErr == nil && ev.RequestID != "" {
			if err := w.settle(ctx, ev.RequestID); err != nil {
				log.Printf("billing charge request_id=%s: %v", ev.RequestID, err)
			}
		}
		if err := r.CommitMessages(ctx, msg); err != nil {
			log.Printf("billing commit: %v", err)
		}
	}
}

func (w *Worker) settle(ctx context.Context, requestID string) error {
	if w.claimed(ctx, requestID) {
		return nil
	}
	err := w.Svc.ChargeFromUsage(ctx, requestID)
	if err != nil {
		w.releaseClaim(ctx, requestID)
		return err
	}
	return nil
}

func (w *Worker) claimed(ctx context.Context, requestID string) bool {
	if w.RDB == nil || requestID == "" {
		return false
	}
	ok, err := w.RDB.SetNX(ctx, ChargedKey(requestID), 1, 24*time.Hour).Result()
	if err != nil {
		return false
	}
	return !ok
}

func (w *Worker) releaseClaim(ctx context.Context, requestID string) {
	if w.RDB == nil || requestID == "" {
		return
	}
	_ = w.RDB.Del(ctx, ChargedKey(requestID)).Err()
}

func (w *Worker) batch() int {
	if w != nil && w.Batch > 0 {
		return w.Batch
	}
	return 50
}
