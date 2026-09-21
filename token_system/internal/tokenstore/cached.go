package tokenstore

import "context"

type Cached struct {
	Source Store
	Cache  Cache
	Touch  Toucher
}

func NewCached(source Store, cache Cache, touch Toucher) *Cached {
	return &Cached{Source: source, Cache: cache, Touch: touch}
}

func (s *Cached) GetByHash(ctx context.Context, hashHex string) (Record, error) {
	if s.Cache != nil {
		if hit, err := s.Cache.IsBlacklisted(ctx, hashHex, ""); err == nil && hit {
			return Record{Blacklisted: true}, nil
		}
		revoked, err := s.Cache.IsRevoked(ctx, hashHex)
		if err == nil && revoked {
			_ = s.Cache.Delete(ctx, hashHex)
			return Record{Status: StatusRevoked}, nil
		}
		if rec, ok, err := s.Cache.Get(ctx, hashHex); err == nil && ok {
			return rec, nil
		}
	}
	rec, err := s.Source.GetByHash(ctx, hashHex)
	if err != nil {
		return Record{}, err
	}
	if s.Cache != nil {
		if rec.Status == StatusRevoked {
			_ = s.Cache.MarkRevoked(ctx, hashHex)
			_ = s.Cache.Delete(ctx, hashHex)
		} else {
			revoked, rerr := s.Cache.IsRevoked(ctx, hashHex)
			if rerr == nil && revoked {
				_ = s.Cache.Delete(ctx, hashHex)
				return Record{Status: StatusRevoked}, nil
			}
			_ = s.Cache.Set(ctx, hashHex, rec)
		}
	}
	return rec, nil
}

func (s *Cached) Invalidate(ctx context.Context, hashHex string) error {
	if s.Cache == nil {
		return nil
	}
	_ = s.Cache.MarkRevoked(ctx, hashHex)
	return s.Cache.Delete(ctx, hashHex)
}

func (s *Cached) Drop(ctx context.Context, hashHex string) error {
	if s.Cache == nil {
		return nil
	}
	return s.Cache.Delete(ctx, hashHex)
}

func (s *Cached) TouchLastUsed(ctx context.Context, tokenID int64) error {
	if s.Touch == nil {
		return nil
	}
	return s.Touch.TouchLastUsed(ctx, tokenID)
}

func (s *Cached) ActivatePending(ctx context.Context, tokenID int64) error {
	if a, ok := s.Source.(Activator); ok {
		return a.ActivatePending(ctx, tokenID)
	}
	if a, ok := s.Touch.(Activator); ok {
		return a.ActivatePending(ctx, tokenID)
	}
	return nil
}

func (s *Cached) IsBlacklisted(ctx context.Context, hashHex, prefix string) (bool, error) {
	if s.Cache == nil {
		return false, nil
	}
	return s.Cache.IsBlacklisted(ctx, hashHex, prefix)
}
