package observe

import (
	"context"
	"encoding/json"
	"time"

	"github.com/redis/go-redis/v9"
)

type Bus struct {
	RDB *redis.Client
}

func (b Bus) Publish(ctx context.Context, version string) {
	if b.RDB == nil || version == "" {
		return
	}
	c, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	_ = b.RDB.Set(c, KeySnapshotVersion, version, 0).Err()
	_ = b.RDB.Publish(c, ChanSnapshot, version).Err()
}

func (b Bus) Current(ctx context.Context) string {
	if b.RDB == nil {
		return ""
	}
	c, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	v, err := b.RDB.Get(c, KeySnapshotVersion).Result()
	if err != nil {
		return ""
	}
	return v
}

func (b Bus) PutMetrics(ctx context.Context, snap Snapshot) {
	if b.RDB == nil || snap.Instance == "" {
		return
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return
	}
	c, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	_ = b.RDB.Set(c, KeyMetricsPrefix+snap.Instance, raw, MetricsTTL).Err()
}

func (b Bus) ListMetrics(ctx context.Context) []Snapshot {
	if b.RDB == nil {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	keys, err := b.RDB.Keys(c, KeyMetricsPrefix+"*").Result()
	if err != nil || len(keys) == 0 {
		return nil
	}
	out := make([]Snapshot, 0, len(keys))
	for _, k := range keys {
		raw, err := b.RDB.Get(c, k).Bytes()
		if err != nil {
			continue
		}
		var s Snapshot
		if json.Unmarshal(raw, &s) != nil {
			continue
		}
		out = append(out, s)
	}
	return out
}
