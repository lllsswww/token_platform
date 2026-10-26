package controlplane

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"
)

type memPhones struct {
	user   auth.UserRow
	hash   string
	taken  bool
	issued string
}

func (m *memPhones) LookupPhone(phone string) (auth.UserRow, error) {
	if m.user.Phone == "" || phone != m.user.Phone {
		return auth.UserRow{}, sql.ErrNoRows
	}
	return m.user, nil
}

func (m *memPhones) IssuePhoneCode(phone, codeHash string, _ time.Time) error {
	m.issued = phone
	m.hash = codeHash
	m.taken = false
	return nil
}

func (m *memPhones) TakePhoneCode(phone, codeHash string) error {
	if m.taken || phone != m.issued || codeHash != m.hash {
		return store.ErrPhoneCode
	}
	m.taken = true
	return nil
}

func TestRegisterPhoneValidation(t *testing.T) {
	r := testCP(auth.Identity{User: auth.UserInfo{ID: 1, Name: "admin"}}, "secret1")
	bad := doJSON(r, http.MethodPost, "/api/v1/auth/register", `{"path":"personal","phone":"12","password":"secret1","password_confirm":"secret1"}`, nil)
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "invalid phone") {
		t.Fatalf("phone status=%d body=%s", bad.Code, bad.Body.String())
	}
	mismatch := doJSON(r, http.MethodPost, "/api/v1/auth/register", `{"path":"enterprise","phone":"13800138000","password":"secret1","password_confirm":"secret2"}`, nil)
	if mismatch.Code != http.StatusBadRequest || !strings.Contains(mismatch.Body.String(), "password mismatch") {
		t.Fatalf("mismatch status=%d body=%s", mismatch.Code, mismatch.Body.String())
	}
	ready := doJSON(r, http.MethodPost, "/api/v1/auth/register", `{"path":"organization","phone":"13800138000","password":"secret1","password_confirm":"secret1"}`, nil)
	if ready.Code != http.StatusBadRequest || !strings.Contains(ready.Body.String(), "invalid code") {
		t.Fatalf("organization register status=%d body=%s", ready.Code, ready.Body.String())
	}
}

func TestRegisterCodeIsOnlyForNewPhones(t *testing.T) {
	phones := &memPhones{user: auth.UserRow{ID: 8, Phone: "13800138000", Status: "active"}}
	srv := &Server{
		Auth:              &stubAuth{name: "admin", password: "secret1", ident: auth.Identity{User: auth.UserInfo{ID: 1, Name: "admin"}}},
		Sessions:          auth.NewMemoryStore(time.Hour),
		Phones:            phones,
		ExposeVerifyToken: true,
	}
	r := srv.Engine()
	taken := doJSON(r, http.MethodPost, "/api/v1/auth/sms/send", `{"phone":"13800138000","purpose":"register"}`, nil)
	if taken.Code != http.StatusConflict || !strings.Contains(taken.Body.String(), "PHONE_TAKEN") {
		t.Fatalf("taken status=%d body=%s", taken.Code, taken.Body.String())
	}
	sent := doJSON(r, http.MethodPost, "/api/v1/auth/sms/send", `{"phone":"13900139000","purpose":"register"}`, nil)
	if sent.Code != http.StatusOK || !strings.Contains(sent.Body.String(), "dev_code") {
		t.Fatalf("send status=%d body=%s", sent.Code, sent.Body.String())
	}
	unknown := doJSON(r, http.MethodPost, "/api/v1/auth/sms/send", `{"phone":"13700137000"}`, nil)
	if unknown.Code != http.StatusNotFound || !strings.Contains(unknown.Body.String(), "PHONE_UNKNOWN") {
		t.Fatalf("login code status=%d body=%s", unknown.Code, unknown.Body.String())
	}
}

func TestFaceCallbackStaysUnconfigured(t *testing.T) {
	r := testCP(auth.Identity{User: auth.UserInfo{ID: 1, Name: "admin"}}, "secret1")
	w := doJSON(r, http.MethodPost, "/api/v1/kyc/face/callback", `{"kyc_id":1,"result":"passed"}`, nil)
	if w.Code != http.StatusNotImplemented {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestPhonePasswordLoginReportsScope(t *testing.T) {
	tid := int64(15)
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 8, Name: "13800138000", Phone: "13800138000"},
		Roles:        []string{"tenant_admin"},
		Capabilities: []string{"member.write", "order.write"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &tid, TenantKind: "enterprise"},
	}
	r := testCP(ident, "secret1")
	w := doJSON(r, http.MethodPost, "/api/v1/auth/login", `{"phone":"13800138000","password":"secret1","method":"password","entry":"portal"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var got auth.Identity
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.DataScope.Type != "tenant" || got.DataScope.TenantKind != "enterprise" || got.DataScope.TenantID == nil || *got.DataScope.TenantID != 15 {
		t.Fatalf("scope=%+v", got.DataScope)
	}
	if !got.Has("member.write") {
		t.Fatalf("capabilities=%v", got.Capabilities)
	}
}

func TestSMSLoginReportsSameBinding(t *testing.T) {
	tid := int64(15)
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 8, Name: "13800138000", Phone: "13800138000"},
		Roles:        []string{"individual"},
		Capabilities: []string{"token.issue"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &tid, TenantKind: "personal"},
	}
	phones := &memPhones{user: auth.UserRow{ID: 8, Name: "13800138000", Phone: "13800138000", Status: "active"}}
	srv := &Server{
		Auth:              &stubAuth{name: ident.User.Name, password: "secret1", ident: ident},
		Sessions:          auth.NewMemoryStore(time.Hour),
		Phones:            phones,
		ExposeVerifyToken: true,
	}
	r := srv.Engine()
	sent := doJSON(r, http.MethodPost, "/api/v1/auth/sms/send", `{"phone":"13800138000"}`, nil)
	if sent.Code != http.StatusOK {
		t.Fatalf("send status=%d body=%s", sent.Code, sent.Body.String())
	}
	var payload struct {
		DevCode string `json:"dev_code"`
	}
	if err := json.Unmarshal(sent.Body.Bytes(), &payload); err != nil || len(payload.DevCode) != 6 {
		t.Fatalf("dev code %+v err=%v", payload, err)
	}
	wrong := doJSON(r, http.MethodPost, "/api/v1/auth/login", `{"phone":"13800138000","code":"`+payload.DevCode+`","method":"sms","entry":"console"}`, nil)
	if wrong.Code != http.StatusForbidden || !strings.Contains(wrong.Body.String(), "WRONG_ENTRY") {
		t.Fatalf("console status=%d body=%s", wrong.Code, wrong.Body.String())
	}
	again := doJSON(r, http.MethodPost, "/api/v1/auth/sms/send", `{"phone":"13800138000"}`, nil)
	if err := json.Unmarshal(again.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	ok := doJSON(r, http.MethodPost, "/api/v1/auth/login", `{"phone":"13800138000","code":"`+payload.DevCode+`","method":"sms","entry":"portal"}`, nil)
	if ok.Code != http.StatusOK {
		t.Fatalf("portal status=%d body=%s", ok.Code, ok.Body.String())
	}
	var got auth.Identity
	if err := json.Unmarshal(ok.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.DataScope.TenantKind != "personal" || !got.Has("token.issue") || got.User.Phone != "13800138000" {
		t.Fatalf("ident=%+v", got)
	}
	if len(ok.Result().Cookies()) == 0 {
		t.Fatal("sms login did not set a session")
	}
}

func TestPhoneStatus(t *testing.T) {
	phones := &memPhones{user: auth.UserRow{ID: 8, Phone: "13800138000", Status: "active"}}
	srv := &Server{
		Auth:     &stubAuth{name: "admin", password: "secret1", ident: auth.Identity{User: auth.UserInfo{ID: 1, Name: "admin"}}},
		Sessions: auth.NewMemoryStore(time.Hour),
		Phones:   phones,
	}
	r := srv.Engine()
	known := doJSON(r, http.MethodPost, "/api/v1/auth/phone/status", `{"phone":"13800138000"}`, nil)
	if known.Code != http.StatusOK || !strings.Contains(known.Body.String(), `"registered":true`) {
		t.Fatalf("known status=%d body=%s", known.Code, known.Body.String())
	}
	unknown := doJSON(r, http.MethodPost, "/api/v1/auth/phone/status", `{"phone":"13900139000"}`, nil)
	if unknown.Code != http.StatusOK || !strings.Contains(unknown.Body.String(), `"registered":false`) {
		t.Fatalf("unknown status=%d body=%s", unknown.Code, unknown.Body.String())
	}
}
