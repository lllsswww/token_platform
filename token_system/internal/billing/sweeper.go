package billing

import (
	"context"
	"log"
	"time"

	"github.com/redis/go-redis/v9"

	"token_system/internal/ha"
	"token_system/internal/usage"
)

type Sweeper struct {
	Svc     *Service
	RDB     *redis.Client
	Every   time.Duration
	HoldTTL time.Duration
	Batch   int
	Lease   ha.Lease
}

func (s *Sweeper) Run(ctx context.Context) {
	every := s.Every
	if every <= 0 {
		every = 15 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	s.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.tick(ctx)
		}
	}
}

func (s *Sweeper) tick(ctx context.Context) {
	if s == nil || s.Svc == nil {
		return
	}
	lease := s.Lease
	if lease.RDB == nil {
		lease.RDB = s.RDB
	}
	if lease.Name == "" {
		lease.Name = "billing-sweeper"
	}
	if !lease.Hold(ctx) {
		return
	}
	now := s.Svc.now()
	holds, err := s.Svc.Store.ListExpiredActive(ctx, now, s.batch())
	if err != nil {
		log.Printf("billing sweeper list: %v", err)
		return
	}
	for _, h := range holds {
		if s.alive(ctx, h.HoldID) {
			ext := now.Add(s.ttl())
			if err := s.Svc.Store.ExtendHold(ctx, h.HoldID, ext); err != nil {
				log.Printf("billing sweeper extend hold=%s: %v", h.HoldID, err)
			}
			continue
		}
		if _, err := s.Svc.Release(ctx, ReleaseReq{RequestID: h.RequestID, Reason: "expired"}); err != nil {
			log.Printf("billing sweeper release request_id=%s: %v", h.RequestID, err)
		}
	}
	if _, err := s.Svc.ExpireWallets(ctx, now); err != nil {
		log.Printf("billing sweeper expire wallets: %v", err)
	}
}

func (s *Sweeper) alive(ctx context.Context, holdID string) bool {
	if s.RDB == nil || holdID == "" {
		return false
	}
	n, err := s.RDB.Exists(ctx, usage.HeartbeatKeyPrefix+holdID).Result()
	return err == nil && n > 0
}

func (s *Sweeper) ttl() time.Duration {
	if s != nil && s.HoldTTL > 0 {
		return s.HoldTTL
	}
	if s != nil && s.Svc != nil {
		return s.Svc.ttl()
	}
	return 2 * time.Minute
}

func (s *Sweeper) batch() int {
	if s != nil && s.Batch > 0 {
		return s.Batch
	}
	return 100
}

func HeartbeatKey(holdID string) string {
	return usage.HeartbeatKeyPrefix + holdID
}

func ChargedKey(requestID string) string {
	return usage.ChargedKeyPrefix + requestID
}
