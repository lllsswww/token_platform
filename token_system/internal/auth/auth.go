package auth

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

var ErrInvalidCredentials = errors.New("invalid credentials")
var ErrSSONotConfigured = errors.New("sso not configured")
var ErrMemberPending = errors.New("member pending")
var ErrAccountDisabled = errors.New("account disabled")
var ErrIdentityConflict = errors.New("identity conflict")

type UserInfo struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Email       string `json:"email,omitempty"`
	EmailStatus string `json:"email_status,omitempty"`
	Phone       string `json:"phone,omitempty"`
}

type DataScope struct {
	Type       string `json:"type"`
	TenantID   *int64 `json:"tenant_id,omitempty"`
	TenantKind string `json:"tenant_kind,omitempty"`
	TenantName string `json:"tenant_name,omitempty"`
}

type Identity struct {
	User                 UserInfo  `json:"user"`
	Roles                []string  `json:"roles"`
	Capabilities         []string  `json:"capabilities"`
	DataScope            DataScope `json:"data_scope"`
	IdP                  string    `json:"idp,omitempty"`
	RequireVerifiedEmail bool      `json:"require_verified_email,omitempty"`
	MustChangePassword   bool      `json:"must_change_password,omitempty"`
}

func (id Identity) Has(code string) bool {
	for _, c := range id.Capabilities {
		if c == code {
			return true
		}
	}
	return false
}

// AllowsEntry reports whether this identity may use the console or the customer portal.
// Platform operators use the console. Tenant accounts use the portal.
func AllowsEntry(entry string, ident Identity) bool {
	switch strings.ToLower(strings.TrimSpace(entry)) {
	case "console":
		return ident.DataScope.Type == "platform"
	case "portal":
		return ident.DataScope.Type == "tenant"
	default:
		return false
	}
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

// Provider is the login source. Local accounts plus optional SSO.
type Provider interface {
	Authenticate(ctx context.Context, name, password string) (Principal, error)
	CurrentUser(ctx context.Context, userID int64) (Identity, error)
}

type Methods struct {
	LocalEnabled bool        `json:"local_enabled"`
	Items        []IdPPublic `json:"items"`
	// Agreement is set only when the sign-up agreement checkbox is on.
	Agreement *Agreement `json:"agreement,omitempty"`
}

// Agreement is the sign-up agreement the portal asks a new user to accept.
type Agreement struct {
	Version string `json:"version"`
	URL     string `json:"url,omitempty"`
}

type IdPPublic struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	DefaultRole string `json:"default_role,omitempty"`
	TenantID    int64  `json:"tenant_id,omitempty"`
}

type CallbackInput struct {
	Code  string
	State string
	Raw   map[string][]string
}

// SSO extends Provider with IdP redirect, callback, and federated logout.
type SSO interface {
	Provider
	Methods(ctx context.Context) (Methods, error)
	StartSSO(ctx context.Context, idpID int64, returnTo, failTo string) (redirectURL string, err error)
	HandleCallback(ctx context.Context, in CallbackInput) (principal Principal, returnTo, failTo string, err error)
	LogoutURL(ctx context.Context, userID int64, postLogoutRedirect string) (string, error)
}

type UserRow struct {
	ID                 int64
	Name               string
	PasswordHash       string
	Status             string
	Email              string
	EmailStatus        string
	Phone              string
	DisplayName        string
	SigningEntity      string
	IdPID              *int64
	IdPSub             string
	MustChangePassword bool
}

type RoleRow struct {
	ID     int64
	Code   string
	Name   string
	Status string
}

type BindRow struct {
	TenantID   int64
	RoleCode   string
	IsDefault  bool
	Status     string
	TenantKind string
	TenantName string
}

type IdPConfig struct {
	ID              int64
	Name            string
	Type            string
	Issuer          string
	ClientID        string
	ClientSecretRef string
	Status          string
	Extra           json.RawMessage
}

type RoleMap struct {
	IdPID         int64
	ExternalGroup string
	RoleCode      string
}

type Directory interface {
	GetAdminUserByName(name string) (UserRow, error)
	GetAdminUser(id int64) (UserRow, error)
	ListUserRoles(userID int64) ([]RoleRow, error)
	ListUserBindings(userID int64) ([]BindRow, error)
	CapabilityCodes(roleIDs []int64, roleCodes []string) ([]string, error)
}

type IdPDirectory interface {
	Directory
	ListEnabledIdPs() ([]IdPConfig, error)
	GetIdPConfig(id int64) (IdPConfig, error)
	ListIdPRoleMaps(idpID int64) ([]RoleMap, error)
	GetAdminUserByIdP(idpID int64, sub string) (UserRow, error)
	CreateSSOUser(name, email, status string, idpID int64, idpSub string) (int64, error)
	GetAuthRoleByCode(code string) (RoleRow, error)
	ReplaceUserRoles(userID int64, roleIDs []int64) error
	BindPortalMember(userID, tenantID int64, roleCode, status string) error
}
