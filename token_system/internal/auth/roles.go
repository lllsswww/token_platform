package auth

import (
	"encoding/json"
	"strings"
)

func IsPortalRole(code string) bool {
	switch strings.TrimSpace(code) {
	case "tenant_admin", "tenant_user", "individual":
		return true
	default:
		return false
	}
}

func ConsoleStaffRole(code string) bool {
	switch strings.TrimSpace(code) {
	case "platform_admin", "operator", "ops", "ops_readonly":
		return true
	default:
		return false
	}
}

type IdPExtra struct {
	DefaultRoleCode    string   `json:"default_role_code"`
	TenantID           int64    `json:"tenant_id,omitempty"`
	RedirectURI        string   `json:"redirect_uri"`
	Scopes             []string `json:"scopes"`
	EndSessionEndpoint string   `json:"end_session_endpoint"`
	FederatedLogout    bool     `json:"federated_logout"`
	GroupClaim         string   `json:"group_claim"`
	Test               bool     `json:"test"`
	TestPassword       string   `json:"test_password,omitempty"`
	TestGroups         []string `json:"test_groups,omitempty"`
	Host               string   `json:"host"`
	BindDNTemplate     string   `json:"bind_dn_template"`
	StartTLS           bool     `json:"start_tls"`
	GroupAttr          string   `json:"group_attr"`
	BaseDN             string   `json:"base_dn"`
}

func ParseExtra(raw json.RawMessage) IdPExtra {
	var extra IdPExtra
	if len(raw) == 0 {
		return extra
	}
	_ = json.Unmarshal(raw, &extra)
	return extra
}

func (e IdPExtra) GroupClaimName() string {
	if strings.TrimSpace(e.GroupClaim) != "" {
		return strings.TrimSpace(e.GroupClaim)
	}
	return "groups"
}

func (e IdPExtra) ScopeList() []string {
	if len(e.Scopes) == 0 {
		return []string{"openid", "profile", "email"}
	}
	out := make([]string, 0, len(e.Scopes))
	for _, s := range e.Scopes {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return []string{"openid", "profile", "email"}
	}
	return out
}

// MapGroupsToRoles turns IdP groups into platform role codes.
// A miss uses default_role_code from data, never a hardcoded platform_admin.
func MapGroupsToRoles(groups []string, maps []RoleMap, defaultRole string) []string {
	wanted := map[string]struct{}{}
	byGroup := map[string]string{}
	for _, m := range maps {
		g := strings.ToLower(strings.TrimSpace(m.ExternalGroup))
		code := strings.TrimSpace(m.RoleCode)
		if g == "" || code == "" {
			continue
		}
		byGroup[g] = code
	}
	for _, g := range groups {
		g = strings.ToLower(strings.TrimSpace(g))
		if g == "" {
			continue
		}
		if code, ok := byGroup[g]; ok {
			wanted[code] = struct{}{}
		}
	}
	if len(wanted) == 0 {
		def := strings.TrimSpace(defaultRole)
		if def != "" {
			wanted[def] = struct{}{}
		}
	}
	out := make([]string, 0, len(wanted))
	for code := range wanted {
		out = append(out, code)
	}
	return out
}
