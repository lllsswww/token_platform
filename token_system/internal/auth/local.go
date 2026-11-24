package auth

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
)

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
	if err != nil && errors.Is(err, sql.ErrNoRows) && strings.Contains(name, "@") {
		if lookup, ok := p.Dir.(interface {
			GetAdminUserByEmail(email string) (UserRow, error)
		}); ok {
			u, err = lookup.GetAdminUserByEmail(strings.ToLower(name))
		}
	}
	if err != nil && errors.Is(err, sql.ErrNoRows) {
		if phone, perr := NormalizePhone(name); perr == nil {
			if lookup, ok := p.Dir.(interface {
				GetAdminUserByPhone(phone string) (UserRow, error)
			}); ok {
				u, err = lookup.GetAdminUserByPhone(phone)
			}
		}
	}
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
	portalIdentity := false
	platformIdentity := false
	for _, code := range roleCodes {
		if IsPortalRole(code) {
			portalIdentity = true
		} else if strings.TrimSpace(code) != "" {
			platformIdentity = true
		}
	}
	for _, b := range bindings {
		if IsPortalRole(b.RoleCode) {
			portalIdentity = true
		}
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
	if len(activeBinds) > 1 {
		return Identity{}, ErrIdentityConflict
	}
	if len(activeBinds) == 0 && portalIdentity && !platformIdentity {
		disabled := false
		for _, b := range bindings {
			if b.Status == "pending" {
				return Identity{}, ErrMemberPending
			}
			if b.Status == "disabled" {
				disabled = true
			}
		}
		if disabled {
			return Identity{}, ErrAccountDisabled
		}
		return Identity{}, ErrMemberPending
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
		kind := strings.TrimSpace(chosen.TenantKind)
		if kind == "" {
			kind = "enterprise"
		}
		scope = DataScope{Type: "tenant", TenantID: &tid, TenantKind: kind, TenantName: strings.TrimSpace(chosen.TenantName)}
	}

	return Identity{
		User:               UserInfo{ID: u.ID, Name: u.Name, DisplayName: strings.TrimSpace(u.DisplayName), Email: u.Email, EmailStatus: u.EmailStatus, Phone: u.Phone},
		Roles:              roleCodes,
		Capabilities:       caps,
		DataScope:          scope,
		MustChangePassword: u.MustChangePassword,
	}, nil
}
