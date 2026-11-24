package auth

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestPasswordRoundTrip(t *testing.T) {
	hash, err := HashPassword("s3cret!")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(hash, "s3cret!") {
		t.Fatal("expected match")
	}
	if VerifyPassword(hash, "wrong") {
		t.Fatal("did not expect match")
	}
}

func TestMemorySession(t *testing.T) {
	s := NewMemoryStore(time.Hour)
	sid, err := s.Create(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Get(context.Background(), sid)
	if err != nil || id != 7 {
		t.Fatalf("got id=%d err=%v", id, err)
	}
	other, err := s.Create(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteByUser(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(context.Background(), sid); err != ErrNoSession {
		t.Fatalf("expected user sessions revoked, got %v", err)
	}
	if _, err := s.Get(context.Background(), other); err != ErrNoSession {
		t.Fatalf("expected every session revoked, got %v", err)
	}
}

type fakeDir struct {
	users    map[string]UserRow
	phones   map[string]UserRow
	byID     map[int64]UserRow
	roles    map[int64][]RoleRow
	bindings map[int64][]BindRow
	caps     []string
}

func (f *fakeDir) GetAdminUserByName(name string) (UserRow, error) {
	u, ok := f.users[name]
	if !ok {
		return UserRow{}, sql.ErrNoRows
	}
	return u, nil
}

func (f *fakeDir) GetAdminUserByPhone(phone string) (UserRow, error) {
	u, ok := f.phones[phone]
	if !ok {
		return UserRow{}, sql.ErrNoRows
	}
	return u, nil
}

func (f *fakeDir) GetAdminUser(id int64) (UserRow, error) {
	u, ok := f.byID[id]
	if !ok {
		return UserRow{}, sql.ErrNoRows
	}
	return u, nil
}

func (f *fakeDir) ListUserRoles(userID int64) ([]RoleRow, error) {
	return f.roles[userID], nil
}

func (f *fakeDir) ListUserBindings(userID int64) ([]BindRow, error) {
	return f.bindings[userID], nil
}

func (f *fakeDir) CapabilityCodes(roleIDs []int64, roleCodes []string) ([]string, error) {
	return append([]string{}, f.caps...), nil
}

func TestLocalAuthenticateHidesMissingUser(t *testing.T) {
	hash, err := HashPassword("okpass1")
	if err != nil {
		t.Fatal(err)
	}
	p := NewLocal(&fakeDir{
		users: map[string]UserRow{
			"alice": {ID: 1, Name: "alice", PasswordHash: hash, Status: "active"},
		},
		byID: map[int64]UserRow{
			1: {ID: 1, Name: "alice", PasswordHash: hash, Status: "active"},
		},
		roles: map[int64][]RoleRow{
			1: {{ID: 9, Code: "ops_readonly", Status: "active"}},
		},
		caps: []string{"channel.read"},
	})
	if _, err := p.Authenticate(context.Background(), "missing", "okpass1"); err != ErrInvalidCredentials {
		t.Fatalf("missing user: %v", err)
	}
	if _, err := p.Authenticate(context.Background(), "alice", "nope"); err != ErrInvalidCredentials {
		t.Fatalf("bad password: %v", err)
	}
	pr, err := p.Authenticate(context.Background(), "alice", "okpass1")
	if err != nil || pr.UserID != 1 {
		t.Fatalf("got %+v err=%v", pr, err)
	}
	ident, err := p.CurrentUser(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if ident.DataScope.Type != "platform" || !ident.Has("channel.read") {
		t.Fatalf("ident=%+v", ident)
	}
}

func TestLocalTenantScope(t *testing.T) {
	p := NewLocal(&fakeDir{
		byID: map[int64]UserRow{
			2: {ID: 2, Name: "bob", Status: "active"},
		},
		bindings: map[int64][]BindRow{
			2: {{TenantID: 5, RoleCode: "tenant_user", IsDefault: true, Status: "active"}},
		},
		caps: []string{"token.read", "playground.execute"},
	})
	ident, err := p.CurrentUser(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if ident.DataScope.Type != "tenant" || ident.DataScope.TenantID == nil || *ident.DataScope.TenantID != 5 {
		t.Fatalf("scope=%+v", ident.DataScope)
	}
	if ident.DataScope.TenantKind != "enterprise" {
		t.Fatalf("kind=%s", ident.DataScope.TenantKind)
	}
}

func TestLocalMemberPending(t *testing.T) {
	p := NewLocal(&fakeDir{
		byID: map[int64]UserRow{
			3: {ID: 3, Name: "staff@example.com", Status: "active"},
		},
		roles: map[int64][]RoleRow{
			3: {{ID: 4, Code: "tenant_user", Status: "active"}},
		},
		bindings: map[int64][]BindRow{
			3: {{TenantID: 9, RoleCode: "tenant_user", Status: "pending"}},
		},
	})
	_, err := p.CurrentUser(context.Background(), 3)
	if !errors.Is(err, ErrMemberPending) {
		t.Fatalf("pending member err=%v", err)
	}
}

func TestNormalizePhone(t *testing.T) {
	got, err := NormalizePhone(" +86 138-0013-8000 ")
	if err != nil || got != "13800138000" {
		t.Fatalf("got %q err %v", got, err)
	}
	if _, err := NormalizePhone("12800138000"); err == nil {
		t.Fatal("expected invalid phone")
	}
}

func TestLocalPhonePasswordKeepsTenantBinding(t *testing.T) {
	hash, err := HashPassword("secret1")
	if err != nil {
		t.Fatal(err)
	}
	row := UserRow{ID: 8, Name: "13800138000", PasswordHash: hash, Status: "active", Phone: "13800138000", DisplayName: "张三"}
	p := NewLocal(&fakeDir{
		phones: map[string]UserRow{"13800138000": row},
		byID:   map[int64]UserRow{8: row},
		roles: map[int64][]RoleRow{
			8: {{ID: 3, Code: "individual", Status: "active"}},
		},
		bindings: map[int64][]BindRow{
			8: {{TenantID: 15, RoleCode: "individual", IsDefault: true, Status: "active", TenantKind: "personal", TenantName: "张三"}},
		},
		caps: []string{"token.issue", "order.write"},
	})
	pr, err := p.Authenticate(context.Background(), "13800138000", "secret1")
	if err != nil || pr.UserID != 8 {
		t.Fatalf("principal %+v err=%v", pr, err)
	}
	ident, err := p.CurrentUser(context.Background(), pr.UserID)
	if err != nil {
		t.Fatal(err)
	}
	tid, ok := ident.TenantScoped()
	if !ok || tid != 15 || ident.DataScope.TenantKind != "personal" || ident.DataScope.TenantName != "张三" || ident.User.Phone != "13800138000" || ident.User.DisplayName != "张三" {
		t.Fatalf("ident=%+v", ident)
	}
	if !ident.Has("token.issue") || !AllowsEntry("portal", ident) || AllowsEntry("console", ident) {
		t.Fatal("phone account must stay on the portal with its client capabilities")
	}
}

func TestLocalMemberDisabled(t *testing.T) {
	p := NewLocal(&fakeDir{
		byID: map[int64]UserRow{
			3: {ID: 3, Name: "staff@example.com", Status: "active"},
		},
		roles: map[int64][]RoleRow{
			3: {{ID: 4, Code: "tenant_user", Status: "active"}},
		},
		bindings: map[int64][]BindRow{
			3: {{TenantID: 9, RoleCode: "tenant_user", Status: "disabled"}},
		},
	})
	_, err := p.CurrentUser(context.Background(), 3)
	if !errors.Is(err, ErrAccountDisabled) {
		t.Fatalf("disabled member err=%v", err)
	}
}
