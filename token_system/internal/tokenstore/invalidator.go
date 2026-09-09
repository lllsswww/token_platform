package tokenstore

import "context"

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
