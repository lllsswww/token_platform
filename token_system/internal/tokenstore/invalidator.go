package tokenstore

import (
	"context"
	"time"
)

// Invalidator is used by Control Plane after DB writes.
// Gateway Auth never writes SQL; it only reads Store.
type Invalidator struct {
	Cache Cache
}

func NewInvalidator(cache Cache) *Invalidator {
	return &Invalidator{Cache: cache}
}

func (inv *Invalidator) Invalidate(ctx context.Context, hashHex string) error {
	if inv == nil || inv.Cache == nil {
		return nil
	}
	_ = inv.Cache.MarkRevoked(ctx, hashHex)
	return inv.Cache.Delete(ctx, hashHex)
}

func (inv *Invalidator) Drop(ctx context.Context, hashHex string) error {
	if inv == nil || inv.Cache == nil {
		return nil
	}
	return inv.Cache.Delete(ctx, hashHex)
}

func (inv *Invalidator) DropMany(ctx context.Context, hashes []string) {
	for _, h := range hashes {
		_ = inv.Drop(ctx, h)
	}
}

func (inv *Invalidator) DropRecord(ctx context.Context, hashHex, peerHash string) {
	_ = inv.Drop(ctx, hashHex)
	if peerHash != "" && peerHash != hashHex {
		_ = inv.Drop(ctx, peerHash)
	}
}

func (inv *Invalidator) MarkBlacklisted(ctx context.Context, hashHex, prefix string, ttl time.Duration) error {
	if inv == nil || inv.Cache == nil {
		return nil
	}
	return inv.Cache.MarkBlacklisted(ctx, hashHex, prefix, ttl)
}

func (inv *Invalidator) UnmarkBlacklisted(ctx context.Context, hashHex, prefix string) error {
	if inv == nil || inv.Cache == nil {
		return nil
	}
	return inv.Cache.UnmarkBlacklisted(ctx, hashHex, prefix)
}
