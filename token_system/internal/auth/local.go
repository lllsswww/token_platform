package auth

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
)

type UserRow struct {
	ID           int64
	Name         string
	PasswordHash string
	Status       string
}

type RoleRow struct {
	ID     int64
	Code   string
	Name   string
	Status string
}

type BindRow struct {
	TenantID  int64
	RoleCode  string
	IsDefault bool
	Status    string
}

type Directory interface {
	GetAdminUserByName(name string) (UserRow, error)
	GetAdminUser(id int64) (UserRow, error)
	ListUserRoles(userID int64) ([]RoleRow, error)
	ListUserBindings(userID int64) ([]BindRow, error)
	CapabilityCodes(roleIDs []int64, roleCodes []string) ([]string, error)
}

type Local struct {
	Dir Directory
}

func NewLocal(dir Directory) *Local {
	return &Local{Dir: dir}
}

func (p *Local) Authenticate(ctx context.Context, name, password string) (Principal, error) {
	_ = ctx
	name = strings.TrimSpace(name)
	if name == "" || password == "" {
		dummyVerify(password)
		return Principal{}, ErrInvalidCredentials
	}
	u, err := p.Dir.GetAdminUserByName(name)
	if err != nil {
		dummyVerify(password)
		return Principal{}, ErrInvalidCredentials
	}
	if u.Status != "active" || !VerifyPassword(u.PasswordHash, password) {
		return Principal{}, ErrInvalidCredentials
	}
	return Principal{UserID: u.ID, Name: u.Name}, nil
}

func (p *Local) CurrentUser(ctx context.Context, userID int64) (Identity, error) {
	_ = ctx
	u, err := p.Dir.GetAdminUser(userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Identity{}, ErrInvalidCredentials
		}
		return Identity{}, err
	}
	if u.Status != "active" {
		return Identity{}, ErrInvalidCredentials
	}
	roles, err := p.Dir.ListUserRoles(userID)
	if err != nil {
		return Identity{}, err
	}
	bindings, err := p.Dir.ListUserBindings(userID)
	if err != nil {
		return Identity{}, err
	}

	roleIDs := make([]int64, 0, len(roles))
	roleCodes := make([]string, 0, len(roles)+len(bindings))
	seenRole := map[string]struct{}{}
	for _, r := range roles {
		if r.Status != "active" {
			continue
		}
		roleIDs = append(roleIDs, r.ID)
		if _, ok := seenRole[r.Code]; !ok {
			seenRole[r.Code] = struct{}{}
			roleCodes = append(roleCodes, r.Code)
		}
	}

	activeBinds := make([]BindRow, 0, len(bindings))
	bindRoleCodes := make([]string, 0)
	for _, b := range bindings {
		if b.Status != "active" {
			continue
		}
		activeBinds = append(activeBinds, b)
		bindRoleCodes = append(bindRoleCodes, b.RoleCode)
		if _, ok := seenRole[b.RoleCode]; !ok && b.RoleCode != "" {
			seenRole[b.RoleCode] = struct{}{}
			roleCodes = append(roleCodes, b.RoleCode)
		}
	}

	caps, err := p.Dir.CapabilityCodes(roleIDs, bindRoleCodes)
	if err != nil {
		return Identity{}, err
	}
	sort.Strings(caps)
	sort.Strings(roleCodes)

	scope := DataScope{Type: "platform"}
	if len(activeBinds) > 0 {
		chosen := activeBinds[0]
		for _, b := range activeBinds {
			if b.IsDefault {
				chosen = b
				break
			}
		}
		tid := chosen.TenantID
		scope = DataScope{Type: "tenant", TenantID: &tid}
	}

	return Identity{
		User:         UserInfo{ID: u.ID, Name: u.Name},
		Roles:        roleCodes,
		Capabilities: caps,
		DataScope:    scope,
	}, nil
}
