package auth

import (
	"context"
	"errors"
)

var ErrInvalidCredentials = errors.New("invalid credentials")

type UserInfo struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type DataScope struct {
	Type     string `json:"type"`
	TenantID *int64 `json:"tenant_id,omitempty"`
}

type Identity struct {
	User         UserInfo  `json:"user"`
	Roles        []string  `json:"roles"`
	Capabilities []string  `json:"capabilities"`
	DataScope    DataScope `json:"data_scope"`
}

func (id Identity) Has(code string) bool {
	for _, c := range id.Capabilities {
		if c == code {
			return true
		}
	}
	return false
}

func (id Identity) TenantScoped() (tenantID int64, ok bool) {
	if id.DataScope.Type != "tenant" || id.DataScope.TenantID == nil || *id.DataScope.TenantID <= 0 {
		return 0, false
	}
	return *id.DataScope.TenantID, true
}

type Principal struct {
	UserID int64
	Name   string
}

// Provider is the login source. Local accounts this phase; SSO later.
type Provider interface {
	Authenticate(ctx context.Context, name, password string) (Principal, error)
	CurrentUser(ctx context.Context, userID int64) (Identity, error)
}
