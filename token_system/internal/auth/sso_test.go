package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"

	"token_system/internal/secret"
)

func TestMapGroupsToRolesUsesDefaultNotPlatformAdmin(t *testing.T) {
	maps := []RoleMap{
		{ExternalGroup: "ops", RoleCode: "ops_readonly"},
		{ExternalGroup: "billing", RoleCode: "tenant_admin"},
	}
	got := MapGroupsToRoles([]string{"unknown"}, maps, "ops_readonly")
	if len(got) != 1 || got[0] != "ops_readonly" {
		t.Fatalf("default miss: %v", got)
	}
	got = MapGroupsToRoles([]string{"OPS"}, maps, "platform_admin")
	if len(got) != 1 || got[0] != "ops_readonly" {
		t.Fatalf("group hit should win over default: %v", got)
	}
	got = MapGroupsToRoles(nil, maps, "")
	if len(got) != 0 {
		t.Fatalf("empty default must not invent platform_admin: %v", got)
	}
}

type memIdPDir struct {
	users    map[int64]UserRow
	byName   map[string]UserRow
	bySub    map[string]UserRow
	roles    map[string]RoleRow
	idps     map[int64]IdPConfig
	maps     map[int64][]RoleMap
	bindings map[int64][]BindRow
	userRole map[int64][]RoleRow
	caps     map[string][]string
	next     int64
}

func newMemIdPDir() *memIdPDir {
	return &memIdPDir{
		users:    map[int64]UserRow{},
		byName:   map[string]UserRow{},
		bySub:    map[string]UserRow{},
		roles:    map[string]RoleRow{"ops_readonly": {ID: 2, Code: "ops_readonly", Name: "运维只读", Status: "active"}},
		idps:     map[int64]IdPConfig{},
		maps:     map[int64][]RoleMap{},
		bindings: map[int64][]BindRow{},
		userRole: map[int64][]RoleRow{},
		caps:     map[string][]string{"ops_readonly": {"channel.read", "iam.idp.read"}},
		next:     10,
	}
}

func (m *memIdPDir) GetAdminUserByName(name string) (UserRow, error) {
	u, ok := m.byName[name]
	if !ok {
		return UserRow{}, sql.ErrNoRows
	}
	return u, nil
}
func (m *memIdPDir) GetAdminUser(id int64) (UserRow, error) {
	u, ok := m.users[id]
	if !ok {
		return UserRow{}, sql.ErrNoRows
	}
	return u, nil
}
func (m *memIdPDir) ListUserRoles(userID int64) ([]RoleRow, error) { return m.userRole[userID], nil }
func (m *memIdPDir) ListUserBindings(userID int64) ([]BindRow, error) {
	return m.bindings[userID], nil
}
func (m *memIdPDir) CapabilityCodes(roleIDs []int64, roleCodes []string) ([]string, error) {
	codes := append([]string{}, roleCodes...)
	for _, r := range m.roles {
		for _, id := range roleIDs {
			if r.ID == id {
				codes = append(codes, r.Code)
			}
		}
	}
	seen := map[string]struct{}{}
	var out []string
	for _, c := range codes {
		for _, cap := range m.caps[c] {
			if _, ok := seen[cap]; ok {
				continue
			}
			seen[cap] = struct{}{}
			out = append(out, cap)
		}
	}
	return out, nil
}
func (m *memIdPDir) ListEnabledIdPs() ([]IdPConfig, error) {
	out := make([]IdPConfig, 0, len(m.idps))
	for _, v := range m.idps {
		if v.Status == "enabled" {
			out = append(out, v)
		}
	}
	return out, nil
}
func (m *memIdPDir) GetIdPConfig(id int64) (IdPConfig, error) {
	v, ok := m.idps[id]
	if !ok {
		return IdPConfig{}, sql.ErrNoRows
	}
	return v, nil
}
func (m *memIdPDir) ListIdPRoleMaps(idpID int64) ([]RoleMap, error) { return m.maps[idpID], nil }
func (m *memIdPDir) GetAdminUserByIdP(idpID int64, sub string) (UserRow, error) {
	u, ok := m.bySub[subKey(idpID, sub)]
	if !ok {
		return UserRow{}, sql.ErrNoRows
	}
	return u, nil
}
func (m *memIdPDir) CreateSSOUser(name, email, status string, idpID int64, idpSub string) (int64, error) {
	if _, ok := m.byName[name]; ok {
		return 0, errDup("duplicate")
	}
	if _, ok := m.bySub[subKey(idpID, idpSub)]; ok {
		return 0, errDup("duplicate")
	}
	m.next++
	id := m.next
	idp := idpID
	u := UserRow{ID: id, Name: name, Status: status, Email: email, IdPID: &idp, IdPSub: idpSub}
	m.users[id] = u
	m.byName[name] = u
	m.bySub[subKey(idpID, idpSub)] = u
	return id, nil
}
func (m *memIdPDir) GetAuthRoleByCode(code string) (RoleRow, error) {
	r, ok := m.roles[code]
	if !ok {
		return RoleRow{}, sql.ErrNoRows
	}
	return r, nil
}
func (m *memIdPDir) BindPortalMember(userID, tenantID int64, roleCode, status string) error {
	m.bindings[userID] = append(m.bindings[userID], BindRow{
		TenantID: tenantID, RoleCode: roleCode, IsDefault: true, Status: status, TenantKind: "enterprise",
	})
	return nil
}

func (m *memIdPDir) ReplaceUserRoles(userID int64, roleIDs []int64) error {
	roles := make([]RoleRow, 0, len(roleIDs))
	for _, r := range m.roles {
		for _, id := range roleIDs {
			if r.ID == id {
				roles = append(roles, r)
			}
		}
	}
	m.userRole[userID] = roles
	if u, ok := m.users[userID]; ok {
		m.users[userID] = u
	}
	return nil
}

func subKey(id int64, sub string) string {
	return strconv.FormatInt(id, 10) + ":" + sub
}

func errDup(s string) error { return dupErr(s) }

type dupErr string

func (d dupErr) Error() string { return string(d) }

func TestOIDCCallbackProvisionsDefaultRole(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := newMemIdPDir()
	sealer, err := secret.NewLocalAES("phase19-test-secret-key")
	if err != nil {
		t.Fatal(err)
	}
	plain := "token-ops-test-idp-secret"
	ref, err := sealer.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	idpSrv, err := NewTestIdP("http://placeholder/internal/oidc-test", "token-ops", plain)
	if err != nil {
		t.Fatal(err)
	}
	idpSrv.Mount(r.Group("/internal/oidc-test"))
	ts := httptest.NewServer(r)
	defer ts.Close()
	idpSrv.Issuer = ts.URL + "/internal/oidc-test"

	extra, _ := json.Marshal(map[string]any{
		"default_role_code": "ops_readonly",
		"redirect_uri":      "http://127.0.0.1:5173/api/v1/auth/sso/callback",
		"federated_logout":  true,
		"group_claim":       "groups",
	})
	dir.idps[1] = IdPConfig{
		ID: 1, Name: "测试 IdP", Type: "oidc", Issuer: idpSrv.Issuer,
		ClientID: "token-ops", ClientSecretRef: ref, Status: "enabled", Extra: extra,
	}
	dir.maps[1] = []RoleMap{{IdPID: 1, ExternalGroup: "ops", RoleCode: "ops_readonly"}}

	svc := NewService(dir, true)
	svc.Resolver = sealer
	svc.PublicBase = "http://127.0.0.1:5173"
	svc.HTTP = ts.Client()

	start, err := svc.StartSSO(context.Background(), 1, "/home", "")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(start)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("login_hint", "alice")
	q.Set("groups", "ops")
	u.RawQuery = q.Encode()

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(u.String())
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("authorize status=%d", res.StatusCode)
	}
	loc, err := res.Location()
	if err != nil {
		t.Fatal(err)
	}
	p, returnTo, _, err := svc.HandleCallback(context.Background(), CallbackInput{
		Code:  loc.Query().Get("code"),
		State: loc.Query().Get("state"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if returnTo != "/home" {
		t.Fatalf("returnTo=%s", returnTo)
	}
	ident, err := svc.CurrentUser(context.Background(), p.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if ident.User.Name == "" || ident.IdP != "oidc" {
		t.Fatalf("ident=%+v", ident)
	}
	if !ident.Has("channel.read") {
		t.Fatalf("expected capability from mapped role, ident=%+v", ident)
	}
	if ident.Has("iam.write") {
		t.Fatalf("ops_readonly must not get iam.write")
	}
	if ident.DataScope.Type == "" || ident.Roles == nil || ident.Capabilities == nil {
		t.Fatalf("me shape missing fields: %+v", ident)
	}
	again, _, failTo, err := func() (Principal, string, string, error) {
		start2, err := svc.StartSSO(context.Background(), 1, "/home", "/portal/login?view=employee")
		if err != nil {
			return Principal{}, "", "", err
		}
		u2, _ := url.Parse(start2)
		q2 := u2.Query()
		q2.Set("login_hint", "alice")
		q2.Set("groups", "ops")
		u2.RawQuery = q2.Encode()
		res2, err := client.Get(u2.String())
		if err != nil {
			return Principal{}, "", "", err
		}
		io.Copy(io.Discard, res2.Body)
		res2.Body.Close()
		loc2, err := res2.Location()
		if err != nil {
			return Principal{}, "", "", err
		}
		return svc.HandleCallback(context.Background(), CallbackInput{
			Code:  loc2.Query().Get("code"),
			State: loc2.Query().Get("state"),
		})
	}()
	if err != nil {
		t.Fatal(err)
	}
	if again.UserID != p.UserID {
		t.Fatalf("second login must bind same user %d vs %d", p.UserID, again.UserID)
	}
	if failTo != "/portal/login?view=employee" {
		t.Fatalf("failTo=%s", failTo)
	}
}

func TestSanitizeLoginFail(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "/login"},
		{"/login", "/login"},
		{"/portal/login", "/portal/login"},
		{"/portal/login?view=employee", "/portal/login?view=employee"},
		{"/portal/login?view=join&invite=abc", "/portal/login?view=join"},
		{"/portal/login?view=register", "/portal/login"},
		{"https://evil.example/portal/login", "/login"},
		{"//evil.example/login", "/login"},
		{"/home", "/login"},
	}
	for _, tc := range cases {
		if got := SanitizeLoginFail(tc.in); got != tc.want {
			t.Fatalf("SanitizeLoginFail(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
	if got := WithLoginError("/portal/login?view=employee", "sso"); got != "/portal/login?view=employee&error=sso" {
		t.Fatalf("WithLoginError=%s", got)
	}
}

func TestLDAPTestModeUsesMapping(t *testing.T) {
	dir := newMemIdPDir()
	extra, _ := json.Marshal(map[string]any{
		"default_role_code": "ops_readonly",
		"test":              true,
		"test_password":     "ldap-pass",
		"test_groups":       []string{"ops"},
	})
	dir.idps[3] = IdPConfig{ID: 3, Name: "LDAP", Type: "ldap", Status: "enabled", Extra: extra}
	dir.maps[3] = []RoleMap{{IdPID: 3, ExternalGroup: "ops", RoleCode: "ops_readonly"}}
	svc := NewService(dir, false)
	p, err := svc.Authenticate(context.Background(), "bob", "ldap-pass")
	if err != nil {
		t.Fatal(err)
	}
	ident, err := svc.CurrentUser(context.Background(), p.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if ident.IdP != "ldap" || !ident.Has("channel.read") {
		t.Fatalf("ident=%+v", ident)
	}
	if _, err := svc.Authenticate(context.Background(), "bob", "wrong"); err != ErrInvalidCredentials {
		t.Fatalf("bad ldap password: %v", err)
	}
}

func TestLocalDisabledRejectsPasswordWithoutLDAP(t *testing.T) {
	dir := newMemIdPDir()
	svc := NewService(dir, false)
	if _, err := svc.Authenticate(context.Background(), "admin", "admin123"); err != ErrInvalidCredentials {
		t.Fatalf("got %v", err)
	}
}
