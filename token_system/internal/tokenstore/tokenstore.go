package tokenstore

import (
	"context"
	"errors"
	"time"
)

var ErrNotFound = errors.New("token not found")

// Record is the cached / looked-up identity. Never includes plaintext.
type Record struct {
	TokenID         int64      `json:"token_id"`
	TenantID        int64      `json:"tenant_id"`
	UserID          int64      `json:"user_id,omitempty"`
	Status          string     `json:"status"`
	ExpireAt        *time.Time `json:"expire_at,omitempty"`
	TenantStatus    string     `json:"tenant_status"`
	TenantReason    string     `json:"tenant_reason,omitempty"`
	CIDRs           []string   `json:"cidrs,omitempty"`
	RotatePeerHash  string     `json:"rotate_peer_hash,omitempty"`
	RotateExpireAt  *time.Time `json:"rotate_expire_at,omitempty"`
	Blacklisted     bool       `json:"blacklisted,omitempty"`
	TokenPrefix     string     `json:"token_prefix,omitempty"`
	PasswordPending bool       `json:"password_pending,omitempty"`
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

type Activator interface {
	ActivatePending(ctx context.Context, tokenID int64) error
}

type BlacklistChecker interface {
	IsBlacklisted(ctx context.Context, hashHex, prefix string) (bool, error)
}

// Cache is Redis (or a test double). Memory is only a development stand-in.
type Cache interface {
	Get(ctx context.Context, hashHex string) (Record, bool, error)
	Set(ctx context.Context, hashHex string, rec Record) error
	Delete(ctx context.Context, hashHex string) error
	MarkRevoked(ctx context.Context, hashHex string) error
	IsRevoked(ctx context.Context, hashHex string) (bool, error)
	MarkBlacklisted(ctx context.Context, hashHex, prefix string, ttl time.Duration) error
	UnmarkBlacklisted(ctx context.Context, hashHex, prefix string) error
	IsBlacklisted(ctx context.Context, hashHex, prefix string) (bool, error)
}

const (
	StatusPending     = "pending"
	StatusActive      = "active"
	StatusFrozen      = "frozen"
	StatusExpired     = "expired"
	StatusRevoked     = "revoked"
	StatusRotating    = "rotating"
	TenantActive      = "active"
	TenantGracePeriod = "grace_period"
	TenantSuspended   = "suspended"
	TenantDisabled    = "disabled" // read alias of suspended
	CacheKeyPrefix    = "token:"
	RevokedKeyPrefix  = "token:revoked:"
	BlacklistPrefix   = "token:blacklist:"
	BlacklistPfxKey   = "token:blacklist:prefix:"
)

func StatusCallable(status string) bool {
	switch status {
	case StatusActive, StatusPending, StatusRotating:
		return true
	default:
		return false
	}
}

func NormalizeTenantStatus(status string) string {
	switch status {
	case TenantGracePeriod:
		return TenantGracePeriod
	case TenantSuspended, TenantDisabled:
		return TenantSuspended
	case "data_retention":
		return "data_retention"
	case "archived":
		return "archived"
	default:
		return TenantActive
	}
}

func TenantAdmitted(status string) bool {
	switch status {
	case TenantActive, TenantGracePeriod, "":
		return true
	case TenantDisabled:
		return false
	default:
		return NormalizeTenantStatus(status) == TenantActive || NormalizeTenantStatus(status) == TenantGracePeriod
	}
}
