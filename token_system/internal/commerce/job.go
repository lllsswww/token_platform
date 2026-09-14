package commerce

import (
	"context"
	"log"
	"time"

	"github.com/redis/go-redis/v9"
)

const leaseKey = "billing:job:lease"

type Job struct {
	Svc      *Service
	RDB      *redis.Client
	Interval time.Duration
	Lease    time.Duration
}

func (j *Job) Run(ctx context.Context) {
	if j == nil || j.Svc == nil {
		return
	}
	interval := j.Interval
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	lease := j.Lease
	if lease <= 0 {
		lease = 2 * time.Minute
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	j.tick(ctx, lease)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			j.tick(ctx, lease)
		}
	}
}

func (j *Job) tick(ctx context.Context, lease time.Duration) {
	if j.RDB != nil {
		ok, err := j.RDB.SetNX(ctx, leaseKey, "1", lease).Result()
		if err != nil {
			log.Printf("billing job lease: %v", err)
			return
		}
		if !ok {
			return
		}
	}
	n, err := j.Svc.GenerateClosedMonths(ctx, time.Now())
	if err != nil {
		log.Printf("billing job: %v", err)
		return
	}
	if n > 0 {
		log.Printf("billing job issued %d period bill(s)", n)
	}
}
