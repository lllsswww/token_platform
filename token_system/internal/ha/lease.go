package ha

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// Lease is a Redis SET NX PX lock so leader-only jobs (sweeper / bill / recon) do not double-run.
// If Redis is down the caller decides: skip (preferred for jobs) rather than run twice.
type Lease struct {
	RDB  *redis.Client
	Key  string
	TTL  time.Duration
	Name string
}

func (l Lease) ttl() time.Duration {
	if l.TTL > 0 {
		return l.TTL
	}
	return 30 * time.Second
}

func (l Lease) key() string {
	if l.Key != "" {
		return l.Key
	}
	if l.Name != "" {
		return "lease:" + l.Name
	}
	return "lease:default"
}

// Hold returns true when this process should run the job this tick.
func (l Lease) Hold(ctx context.Context) bool {
	if l.RDB == nil {
		return true
	}
	ok, err := l.RDB.SetNX(ctx, l.key(), l.Name, l.ttl()).Result()
	if err != nil {
		return false
	}
	return ok
}
