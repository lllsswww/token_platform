package commerce

import (
	"context"
	"log"
	"time"

	"github.com/redis/go-redis/v9"
	"token_system/internal/ha"
)

type Job struct {
	Svc      *Service
	RDB      *redis.Client
	Interval time.Duration
	Lease    ha.Lease
}

func (j *Job) Run(ctx context.Context) {
	if j == nil || j.Svc == nil {
		return
	}
	interval := j.Interval
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	j.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			j.tick(ctx)
		}
	}
}

func (j *Job) tick(ctx context.Context) {
	lease := j.Lease
	if lease.RDB == nil {
		lease.RDB = j.RDB
	}
	if lease.Name == "" {
		lease.Name = "billing-job"
	}
	if lease.TTL <= 0 {
		lease.TTL = 2 * time.Minute
	}
	if !lease.Hold(ctx) {
		return
	}
	n, err := j.Svc.GenerateClosedMonths(ctx, time.Now())
	if err != nil {
		log.Printf("billing job: %v", err)
		return
	}
	if n > 0 {
		log.Printf("billing job issued %d period bill(s)", n)
	}
	if costs, err := j.Svc.GenerateCostBills(ctx, time.Now()); err != nil {
		log.Printf("billing cost bills: %v", err)
	} else if costs > 0 {
		log.Printf("billing job issued %d upstream cost bill(s)", costs)
	}
	if overdue, err := j.Svc.EvaluateOverdue(ctx, time.Now()); err != nil {
		log.Printf("billing overdue: %v", err)
	} else if overdue > 0 {
		log.Printf("billing overdue updated %d tenant/bill group(s)", overdue)
	}
	if recovered, err := j.Svc.RecoverLostPayments(ctx); err != nil {
		log.Printf("payment recover: %v", err)
	} else if recovered > 0 {
		log.Printf("payment recover queried %d open payment(s)", recovered)
	}
}
