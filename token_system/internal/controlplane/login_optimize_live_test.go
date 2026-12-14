//go:build live

package controlplane

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"token_system/internal/auth"
	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Drives the real router, the real auth service and the real store for the login and
// registration work: login record, forced change on an operator-set password,
// operator reset, forced logout, forgot password and the agreement checkbox.
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:3307)/lo?parseTime=true&charset=utf8mb4&loc=Local&multiStatements=true'
//	go test -tags live ./internal/controlplane -run LoginOptimize -v

type loEnv struct {
	t      *testing.T
	st     *store.Store
	r      *gin.Engine
	s      *Server
	mailer *FakeMailer
}

func newLoEnv(t *testing.T, agreement string) *loEnv {
	t.Helper()
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("Boot12345")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SeedIAM(hash); err != nil {
		t.Fatal(err)
	}
	mailer := &FakeMailer{}
	s := &Server{
		Auth:              auth.NewService(st, true),
		Sessions:          auth.NewMemoryStore(time.Hour),
		Store:             st,
		Mailer:            mailer,
		ExposeVerifyToken: true,
		AgreementVersion:  agreement,
	}
	return &loEnv{t: t, st: st, r: s.Engine(), s: s, mailer: mailer}
}

func (e *loEnv) call(method, path, body string, cks []*http.Cookie) (int, map[string]any, []*http.Cookie) {
	e.t.Helper()
	w := doJSON(e.r, method, path, body, cks)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out, w.Result().Cookies()
}

func (e *loEnv) login(name, password, entry string) (int, map[string]any, []*http.Cookie) {
	e.t.Helper()
	return e.call(http.MethodPost, "/api/v1/auth/login",
		fmt.Sprintf(`{"name":%q,"password":%q,"entry":%q}`, name, password, entry), nil)
}

func (e *loEnv) mustLogin(name, password, entry string) []*http.Cookie {
	e.t.Helper()
	code, body, cks := e.login(name, password, entry)
	if code != http.StatusOK || len(cks) == 0 {
		e.t.Fatalf("login %s: %d %v", name, code, body)
	}
	return cks
}

func (e *loEnv) expect(want int, method, path, body string, cks []*http.Cookie) map[string]any {
	e.t.Helper()
	code, out, _ := e.call(method, path, body, cks)
	if code != want {
		e.t.Fatalf("%s %s: status %d, want %d: %v", method, path, code, want, out)
	}
	return out
}

func (e *loEnv) mustFlag(name string) int {
	e.t.Helper()
	var n int
	if err := e.st.DB.QueryRow(`SELECT must_change_password FROM admin_user WHERE name = ?`, name).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *loEnv) userID(name string) int64 {
	e.t.Helper()
	var id int64
	if err := e.st.DB.QueryRow(`SELECT id FROM admin_user WHERE name = ?`, name).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *loEnv) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.st.DB.QueryRow(query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestLoginOptimizeOperatorPasswordAndSessions(t *testing.T) {
	e := newLoEnv(t, "")
	admin := e.mustLogin("admin", "Boot12345", "console")
	role, err := e.st.GetRoleByCode("ops")
	if err != nil {
		t.Fatal(err)
	}

	// C4 on create: a platform account made by an operator has to change the password.
	e.expect(http.StatusCreated, http.MethodPost, "/api/v1/iam/users",
		fmt.Sprintf(`{"name":"ops1","password":"Temp1234","status":"active","role_ids":[%d]}`, role.ID), admin)
	if e.mustFlag("ops1") != 1 {
		t.Fatal("platform account created by an operator must carry must_change_password")
	}
	code, body, ops := e.login("ops1", "Temp1234", "console")
	if code != http.StatusOK || body["must_change_password"] != true {
		t.Fatalf("first login: %d %v", code, body)
	}
	if c, _, _ := e.call(http.MethodGet, "/api/v1/iam/users", "", ops); c != http.StatusForbidden {
		t.Fatalf("a must-change account reached a business route: %d", c)
	}
	e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/password",
		`{"current_password":"Temp1234","new_password":"Mine5678"}`, ops)
	if e.mustFlag("ops1") != 0 {
		t.Fatal("changing the password must clear the flag")
	}
	_, body, ops = e.login("ops1", "Mine5678", "console")
	if body["must_change_password"] == true {
		t.Fatalf("flag still on after the change: %v", body)
	}

	// C4 on create for a customer account: no flag (the gateway would refuse its keys).
	tid, err := e.st.CreateTenant(store.Tenant{Name: "lo-tenant", Status: store.TenantActive, BillingCycle: "monthly", MeteringWindow: "hourly", SettlementCurrency: "CNY", BillingMode: store.TenantPrepaid})
	if err != nil {
		t.Fatal(err)
	}
	e.expect(http.StatusCreated, http.MethodPost, "/api/v1/iam/users",
		fmt.Sprintf(`{"name":"cust2","password":"Temp1234","status":"active","bindings":[{"tenant_id":%d,"role_code":"tenant_admin","is_default":true,"status":"active"}]}`, tid), admin)
	if e.mustFlag("cust2") != 0 {
		t.Fatal("a customer account must not get the forced-change flag")
	}

	// C4 on edit: another user's password turns the flag on and ends their sessions.
	opsID := e.userID("ops1")
	e.expect(http.StatusOK, http.MethodPut, fmt.Sprintf("/api/v1/iam/users/%d", opsID),
		`{"name":"ops1","status":"active","password":"Admin9999"}`, admin)
	if e.mustFlag("ops1") != 1 {
		t.Fatal("operator-set password must switch the flag on")
	}
	if c, _, _ := e.call(http.MethodGet, "/api/v1/auth/me", "", ops); c != http.StatusUnauthorized {
		t.Fatalf("the old session survived an operator password change: %d", c)
	}
	if n := e.count(`SELECT COUNT(*) FROM admin_audit WHERE action = 'auth.password.reset' AND target_id = ?`, fmt.Sprint(opsID)); n != 1 {
		t.Fatalf("operator password change audit rows = %d", n)
	}
	// editing without a password leaves the flag and the sessions alone
	ops = e.mustLogin("ops1", "Admin9999", "console")
	e.expect(http.StatusOK, http.MethodPut, fmt.Sprintf("/api/v1/iam/users/%d", opsID),
		`{"name":"ops1","status":"active"}`, admin)
	if c, _, _ := e.call(http.MethodGet, "/api/v1/auth/me", "", ops); c != http.StatusOK {
		t.Fatalf("an edit without a password ended the session: %d", c)
	}
	// own password through the user form: no flag, session stays
	adminID := e.userID("admin")
	e.expect(http.StatusOK, http.MethodPut, fmt.Sprintf("/api/v1/iam/users/%d", adminID),
		`{"name":"admin","status":"active","password":"Boot54321"}`, admin)
	if e.mustFlag("admin") != 0 {
		t.Fatal("changing your own password through the user form must not force a change")
	}
	if c, _, _ := e.call(http.MethodGet, "/api/v1/auth/me", "", admin); c != http.StatusOK {
		t.Fatalf("own session ended: %d", c)
	}
	admin = e.mustLogin("admin", "Boot54321", "console")

	// C5: reset to a generated temporary password.
	e.expect(http.StatusBadRequest, http.MethodPost, fmt.Sprintf("/api/v1/iam/users/%d/reset-password", adminID), `{}`, admin)
	e.expect(http.StatusNotFound, http.MethodPost, "/api/v1/iam/users/999999/reset-password", `{}`, admin)
	res := e.expect(http.StatusOK, http.MethodPost, fmt.Sprintf("/api/v1/iam/users/%d/reset-password", opsID), ``, admin)
	temp, _ := res["temp_password"].(string)
	if temp == "" || res["forced_change"] != true || res["sessions_revoked"] != true {
		t.Fatalf("reset response: %v", res)
	}
	if c, _, _ := e.call(http.MethodGet, "/api/v1/auth/me", "", ops); c != http.StatusUnauthorized {
		t.Fatalf("session survived a reset: %d", c)
	}
	if c, _, _ := e.login("ops1", "Admin9999", "console"); c != http.StatusUnauthorized {
		t.Fatalf("old password still works after a reset: %d", c)
	}
	_, body, _ = e.login("ops1", temp, "console")
	if body["must_change_password"] != true {
		t.Fatalf("temporary password login: %v", body)
	}
	if n := e.count(`SELECT COUNT(*) FROM admin_audit WHERE action = 'auth.password.reset' AND target_id = ?`, fmt.Sprint(opsID)); n != 2 {
		t.Fatalf("reset audit rows = %d, want 2 (edit + reset)", n)
	}
	if strings.Contains(fmt.Sprint(e.auditAfter()), temp) {
		t.Fatal("the temporary password reached the audit table")
	}
	// reset of a customer account: password changes, flag stays off, sessions end
	custID := e.userID("cust2")
	cust := e.mustLogin("cust2", "Temp1234", "portal")
	res = e.expect(http.StatusOK, http.MethodPost, fmt.Sprintf("/api/v1/iam/users/%d/reset-password", custID), `{"password":"Given1234"}`, admin)
	if res["forced_change"] != false || res["temp_password"] != nil {
		t.Fatalf("customer reset response: %v", res)
	}
	if e.mustFlag("cust2") != 0 {
		t.Fatal("customer reset must not set the flag")
	}
	if c, _, _ := e.call(http.MethodGet, "/api/v1/auth/me", "", cust); c != http.StatusUnauthorized {
		t.Fatalf("customer session survived a reset: %d", c)
	}
	e.mustLogin("cust2", "Given1234", "portal")

	// C6: forced logout.
	ops = e.mustLogin("ops1", temp, "console")
	opsNew := e.mustLogin("ops1", temp, "console")
	e.expect(http.StatusOK, http.MethodPost, fmt.Sprintf("/api/v1/iam/users/%d/force-logout", opsID), `{}`, admin)
	for _, ck := range [][]*http.Cookie{ops, opsNew} {
		if c, _, _ := e.call(http.MethodGet, "/api/v1/auth/me", "", ck); c != http.StatusUnauthorized {
			t.Fatalf("forced logout left a session alive: %d", c)
		}
	}
	e.expect(http.StatusBadRequest, http.MethodPost, fmt.Sprintf("/api/v1/iam/users/%d/force-logout", adminID), `{}`, admin)
	e.expect(http.StatusNotFound, http.MethodPost, "/api/v1/iam/users/999999/force-logout", `{}`, admin)
	if n := e.count(`SELECT COUNT(*) FROM admin_audit WHERE action = 'auth.session.revoke' AND target_id = ?`, fmt.Sprint(opsID)); n != 1 {
		t.Fatalf("force logout audit rows = %d", n)
	}

	// A3: the record. Wrong password names the account; unknown names stay unnamed.
	e.login("ops1", "wrong-one", "console")
	e.login("ghost-user", "whatever", "console")
	list := e.expect(http.StatusOK, http.MethodGet, fmt.Sprintf("/api/v1/iam/login-log?user_id=%d", opsID), "", admin)
	items, _ := list["items"].([]any)
	var sawFail, sawOK bool
	for _, it := range items {
		m := it.(map[string]any)
		if m["result"] == "fail" && m["reason"] == "bad_credentials" && m["login_name"] == "ops1" {
			sawFail = true
		}
		if m["result"] == "ok" && m["entry"] == "console" && m["method"] == "password" {
			sawOK = true
		}
	}
	if !sawFail || !sawOK {
		t.Fatalf("staff view of ops1: %v", list)
	}
	ghost := e.expect(http.StatusOK, http.MethodGet, "/api/v1/iam/login-log?result=fail&entry=console", "", admin)
	foundGhost := false
	for _, it := range ghost["items"].([]any) {
		m := it.(map[string]any)
		if m["login_name"] == "ghost-user" && m["user_id"].(float64) == 0 {
			foundGhost = true
		}
	}
	if !foundGhost {
		t.Fatalf("unknown login name missing from the record: %v", ghost)
	}
	ops = e.mustLogin("ops1", temp, "console")
	e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/password",
		fmt.Sprintf(`{"current_password":%q,"new_password":"Final12345"}`, temp), ops)
	ops = e.mustLogin("ops1", "Final12345", "console")
	mine := e.expect(http.StatusOK, http.MethodGet, "/api/v1/auth/login-log?page=1&page_size=50", "", ops)
	mineItems, _ := mine["items"].([]any)
	if len(mineItems) < 3 {
		t.Fatalf("own view: %v", mine)
	}
	for _, it := range mineItems {
		if it.(map[string]any)["user_id"].(float64) != float64(opsID) {
			t.Fatalf("own view shows another account's record: %v", it)
		}
	}
	// the login record is not the business audit
	if n := e.count(`SELECT COUNT(*) FROM admin_audit WHERE action LIKE 'auth.login%'`); n != 0 {
		t.Fatalf("login attempts leaked into admin_audit: %d", n)
	}
}

func (e *loEnv) auditAfter() []string {
	rows, err := e.st.DB.Query(`SELECT IFNULL(CAST(before_json AS CHAR), ''), IFNULL(CAST(after_json AS CHAR), ''), reason FROM admin_audit`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a, b, c string
		if err := rows.Scan(&a, &b, &c); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, a, b, c)
	}
	return out
}

func TestLoginOptimizeForgotPassword(t *testing.T) {
	e := newLoEnv(t, "")
	reg := func(email string) (map[string]any, []*http.Cookie) {
		code, body, cks := e.call(http.MethodPost, "/api/v1/auth/register",
			fmt.Sprintf(`{"display_name":"u","email":%q,"password":"Pass1234"}`, email), nil)
		if code != http.StatusCreated {
			t.Fatalf("register %s: %d %v", email, code, body)
		}
		return body, cks
	}

	// email path
	body, session := reg("cust@example.com")
	e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/verify-email", fmt.Sprintf(`{"token":%q}`, body["verify_token"]), nil)
	first := e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/password/forgot", `{"email":"cust@example.com"}`, nil)
	token, _ := first["reset_token"].(string)
	if first["sent"] != true || token == "" {
		t.Fatalf("forgot answer: %v", first)
	}
	if !strings.Contains(e.mailer.Bodies["notice:cust@example.com"], token) {
		t.Fatalf("the reset mail does not carry the code: %v", e.mailer.Bodies)
	}
	again := e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/password/forgot", `{"email":"cust@example.com"}`, nil)
	if again["sent"] != true || again["reset_token"] != nil {
		t.Fatalf("a second request within a minute must not mint a second link: %v", again)
	}
	unknown := e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/password/forgot", `{"email":"nobody@example.com"}`, nil)
	if unknown["sent"] != true || unknown["reset_token"] != nil {
		t.Fatalf("unknown address: %v", unknown)
	}
	reg("unv@example.com")
	unv := e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/password/forgot", `{"email":"unv@example.com"}`, nil)
	if unv["reset_token"] != nil {
		t.Fatalf("an unverified address received a link: %v", unv)
	}
	e.expect(http.StatusBadRequest, http.MethodPost, "/api/v1/auth/password/reset", `{"token":"deadbeef","new_password":"NewPass99"}`, nil)
	e.expect(http.StatusBadRequest, http.MethodPost, "/api/v1/auth/password/reset", fmt.Sprintf(`{"token":%q,"new_password":"abc"}`, token), nil)
	e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/password/reset", fmt.Sprintf(`{"token":%q,"new_password":"NewPass99"}`, token), nil)
	e.expect(http.StatusBadRequest, http.MethodPost, "/api/v1/auth/password/reset", fmt.Sprintf(`{"token":%q,"new_password":"Other1234"}`, token), nil)
	if c, _, _ := e.call(http.MethodGet, "/api/v1/auth/me", "", session); c != http.StatusUnauthorized {
		t.Fatalf("the old session survived the reset: %d", c)
	}
	if c, _, _ := e.login("cust@example.com", "Pass1234", "portal"); c != http.StatusUnauthorized {
		t.Fatalf("old password works after the reset: %d", c)
	}
	e.mustLogin("cust@example.com", "NewPass99", "portal")
	if n := e.count(`SELECT COUNT(*) FROM admin_audit WHERE action = 'auth.password.recover'`); n != 1 {
		t.Fatalf("recover audit rows = %d", n)
	}

	// expired link and the one-per-minute rule at the store
	uid := e.userID("cust@example.com")
	if _, err := e.st.DB.Exec(`UPDATE password_reset_token SET created_at = created_at - INTERVAL 5 MINUTE`); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SavePasswordReset(uid, "aa11", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SavePasswordReset(uid, "bb22", time.Now().Add(time.Hour)); err != store.ErrResetLimited {
		t.Fatalf("second link in a minute: %v", err)
	}
	if _, err := e.st.ConsumePasswordReset("aa11"); err != store.ErrResetToken {
		t.Fatalf("expired link: %v", err)
	}

	// phone path
	phone := "13800138001"
	// codes are limited to one a minute per phone: age the stored ones instead of waiting
	ageCodes := func() {
		if _, err := e.st.DB.Exec(`UPDATE phone_login_code SET created_at = created_at - INTERVAL 5 MINUTE`); err != nil {
			t.Fatal(err)
		}
	}
	sent := e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/sms/send", fmt.Sprintf(`{"phone":%q,"purpose":"register"}`, phone), nil)
	regCode, _ := sent["dev_code"].(string)
	if regCode == "" {
		t.Fatalf("no dev code: %v", sent)
	}
	e.expect(http.StatusCreated, http.MethodPost, "/api/v1/auth/register",
		fmt.Sprintf(`{"phone":%q,"code":%q,"password":"Pass1234","password_confirm":"Pass1234"}`, phone, regCode), nil)
	ageCodes()
	reset := e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/sms/send", fmt.Sprintf(`{"phone":%q,"purpose":"reset"}`, phone), nil)
	smsCode, _ := reset["dev_code"].(string)
	e.expect(http.StatusUnauthorized, http.MethodPost, "/api/v1/auth/password/reset",
		fmt.Sprintf(`{"phone":%q,"code":"000000","new_password":"PhonePass9"}`, phone), nil)
	e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/password/reset",
		fmt.Sprintf(`{"phone":%q,"code":%q,"new_password":"PhonePass9"}`, phone, smsCode), nil)
	e.mustLogin(phone, "PhonePass9", "portal")

	// a platform account cannot use the self-service path
	norm, err := auth.NormalizePhone("13900139000")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DB.Exec(`UPDATE admin_user SET phone = ?, email = 'admin@example.com', email_status = 'verified' WHERE name = 'admin'`, norm); err != nil {
		t.Fatal(err)
	}
	ageCodes()
	e.expect(http.StatusForbidden, http.MethodPost, "/api/v1/auth/sms/send", `{"phone":"13900139000","purpose":"reset"}`, nil)
	staff := e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/password/forgot", `{"email":"admin@example.com"}`, nil)
	if staff["reset_token"] != nil {
		t.Fatalf("platform staff received a self-service reset link: %v", staff)
	}
}

func TestLoginOptimizeAgreement(t *testing.T) {
	e := newLoEnv(t, "2026-12")
	reg := `{"display_name":"u","email":"agree@example.com","password":"Pass1234"`
	e.expect(http.StatusBadRequest, http.MethodPost, "/api/v1/auth/register", reg+`}`, nil)
	e.expect(http.StatusConflict, http.MethodPost, "/api/v1/auth/register", reg+`,"agree":true,"agreement_version":"2025-01"}`, nil)
	if n := e.count(`SELECT COUNT(*) FROM admin_user WHERE email = 'agree@example.com'`); n != 0 {
		t.Fatal("a refused registration created an account")
	}
	body := e.expect(http.StatusCreated, http.MethodPost, "/api/v1/auth/register", reg+`,"agree":true,"agreement_version":"2026-12"}`, nil)
	uid := e.userID("agree@example.com")
	var tenantID int64
	var version string
	if err := e.st.DB.QueryRow(`SELECT tenant_id, doc_version FROM user_agreement WHERE user_id = ?`, uid).Scan(&tenantID, &version); err != nil {
		t.Fatalf("agreement row: %v (%v)", err, body)
	}
	if version != "2026-12" || tenantID <= 0 {
		t.Fatalf("agreement row: tenant=%d version=%s", tenantID, version)
	}
	// replay of the same registration keeps one row
	e.expect(http.StatusOK, http.MethodPost, "/api/v1/auth/register", reg+`,"agree":true}`, nil)
	if n := e.count(`SELECT COUNT(*) FROM user_agreement WHERE user_id = ?`, uid); n != 1 {
		t.Fatalf("agreement rows after replay = %d", n)
	}
	// registration shows up in the login record, and the agreement stays outside admin_audit
	if n := e.count(`SELECT COUNT(*) FROM auth_login_log WHERE user_id = ? AND method = 'register' AND entry = 'portal'`, uid); n < 1 {
		t.Fatalf("registration missing from the login record: %d", n)
	}
	m := e.expect(http.StatusOK, http.MethodGet, "/api/v1/auth/methods", "", nil)
	if m["agreement"] == nil {
		t.Fatalf("methods: %v", m)
	}
}

func TestLoginOptimizeAgreementOffKeepsRegistration(t *testing.T) {
	e := newLoEnv(t, "")
	e.expect(http.StatusCreated, http.MethodPost, "/api/v1/auth/register", `{"display_name":"u","email":"plain@example.com","password":"Pass1234"}`, nil)
	if n := e.count(`SELECT COUNT(*) FROM user_agreement`); n != 0 {
		t.Fatalf("agreement rows with the switch off: %d", n)
	}
}
