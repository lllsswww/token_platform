package tokenstore

import (
	"context"
	"errors"
	"time"
)

var ErrNotFound = errors.New("token not found")

// Record is the cached / looked-up identity. Never includes plaintext.
type Record struct {
	TokenID      int64      `json:"token_id"`
	TenantID     int64      `json:"tenant_id"`
	Status       string     `json:"status"`
	ExpireAt     *time.Time `json:"expire_at,omitempty"`
	TenantStatus string     `json:"tenant_status"`
}

// Store is the gateway Auth dependency.
// GetByHash is the hot path; Invalidate is used by Control Plane on revoke.
type Store interface {
	GetByHash(ctx context.Context, hashHex string) (Record, error)
	Invalidate(ctx context.Context, hashHex string) error
}

type Toucher interface {
	TouchLastUsed(ctx context.Context, tokenID int64) error
}

// Cache is Redis (or a test double). Memory is only a development stand-in.
type Cache interface {
	Get(ctx context.Context, hashHex string) (Record, bool, error)
	Set(ctx context.Context, hashHex string, rec Record) error
	Delete(ctx context.Context, hashHex string) error
	MarkRevoked(ctx context.Context, hashHex string) error
	IsRevoked(ctx context.Context, hashHex string) (bool, error)
}

const (
	StatusActive     = "active"
	StatusRevoked    = "revoked"
	StatusFrozen     = "frozen"
	TenantActive     = "active"
	TenantDisabled   = "disabled"
	CacheKeyPrefix   = "token:"
	RevokedKeyPrefix = "token:revoked:"
)
