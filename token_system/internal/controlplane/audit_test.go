package controlplane

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/billing"
	"token_system/internal/store"
)

func isWriteMethod(m string) bool {
	return m == http.MethodPost || m == http.MethodPut || m == http.MethodPatch || m == http.MethodDelete
}

func TestEveryWriteRouteHasAuditMapping(t *testing.T) {
	routes := (&Server{}).Engine().Routes()
	have := map[string]bool{}
	var missing []string
	for _, rt := range routes {
		if !isWriteMethod(rt.Method) {
			continue
		}
		key := rt.Method + " " + rt.Path
		have[key] = true
		_, mapped := auditTable[key]
		_, exempt := auditExempt[key]
		if !mapped && !exempt {
			missing = append(missing, key)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("write routes with neither an auditTable entry nor an auditExempt reason:\n%s", strings.Join(missing, "\n"))
	}
	// Entries that point at routes that do not exist are typos.
	for key := range auditTable {
		if !have[key] {
			t.Errorf("auditTable entry %q matches no route", key)
		}
	}
	for key := range auditExempt {
		if !have[key] {
			t.Errorf("auditExempt entry %q matches no route", key)
		}
	}
	for _, key := range []string{"POST /api/v1/me/invites/decline", "POST /api/v1/members/sub-accounts"} {
		if _, ok := auditExempt[key]; !ok {
			t.Errorf("%s was deliberately skipped before and must stay exempt", key)
		}
	}
	for key, e := range auditTable {
		if len(e.Action) > 64 || len(e.TargetType) > 64 {
			t.Errorf("%s: action or target type too long", key)
		}
	}
}

func TestRedactAuditJSON(t *testing.T) {
	got := redactAuditJSON(map[string]any{
		"name":          "pool-a",
		"password":      "p@ss",
		"client_secret": "s",
		"nested":        map[string]any{"api_key": "k", "keep": 1, "list": []any{map[string]any{"token": "t", "x": 2}}},
		"input_tokens":  12345,
		"token_gap":     3,
	})
	for _, bad := range []string{"p@ss", `"s"`, `"k"`, `"t"`} {
		if strings.Contains(got, bad) {
			t.Fatalf("secret %s survived redaction: %s", bad, got)
		}
	}
	for _, keep := range []string{`"pool-a"`, `12345`, `"token_gap":3`, `"keep":1`} {
		if !strings.Contains(got, keep) {
			t.Fatalf("%s must be kept: %s", keep, got)
		}
	}
	if big := redactAuditJSON(map[string]any{"blob": strings.Repeat("x", auditJSONMax+10)}); !strings.Contains(big, `"truncated":true`) {
		t.Fatalf("oversized document not truncated: %.80s", big)
	}
	if redactAuditJSON(make(chan int)) != "" {
		t.Fatal("unencodable value must give an empty string")
	}
}

// fakeBilling answers the few billing calls the high-risk handlers make and
// records the bodies of POSTs.
type fakeBilling struct {
	mu    sync.Mutex
	posts map[string]string
	srv   *httptest.Server
}

func newFakeBilling(t *testing.T) *fakeBilling {
	f := &fakeBilling{posts: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/internal/v1/recharges/R1":
			_, _ = io.WriteString(w, `{"recharge_no":"R1","tenant_id":7,"status":"pending","api_key":"sk-live-1"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/internal/v1/recharges/R1/confirm":
			_, _ = io.WriteString(w, `{"recharge_no":"R1","tenant_id":7,"status":"confirmed"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/internal/v1/bills/B1":
			_, _ = io.WriteString(w, `{"bill_no":"B1","tenant_id":9,"total_amount":"100.00"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/internal/v1/bills/B1/adjust":
			b, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			f.posts[r.URL.Path] = string(b)
			f.mu.Unlock()
			_, _ = io.WriteString(w, `{"bill_no":"B1","tenant_id":9,"total_amount":"90.00"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/internal/v1/price-plans/5":
			_, _ = io.WriteString(w, `{"id":5,"status":"draft","public_model":"m1"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/internal/v1/price-plans/5/publish":
			_, _ = io.WriteString(w, `{"id":5,"status":"published","public_model":"m1"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

type auditEnv struct {
	r     http.Handler
	s     *Server
	cks   []*http.Cookie
	rows  *[]store.AuditRow
	clock *time.Time
	fb    *fakeBilling
}

func newAuditEnv(t *testing.T, enforce bool) *auditEnv {
	t.Helper()
	fb := newFakeBilling(t)
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 3, Name: "ops"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"payment.settle", "bill.write", "price.publish", "iam.write", "credit.grant", "tenant.billing.write", "invoice.issue"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	rows := []store.AuditRow{}
	var mu sync.Mutex
	s := &Server{
		Auth:          &stubAuth{name: "ops", password: "secret1", ident: ident},
		Sessions:      auth.NewMemoryStore(time.Hour),
		Billing:       billing.NewClient(fb.srv.URL),
		ReauthEnforce: enforce,
		ReauthTTL:     5 * time.Minute,
	}
	s.clock = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	s.auditHook = func(row store.AuditRow) { mu.Lock(); rows = append(rows, row); mu.Unlock() }
	r := s.Engine()
	env := &auditEnv{r: r, s: s, cks: loginCookie(t, r, "ops", "secret1"), rows: &rows, clock: &now, fb: fb}
	return env
}

func (e *auditEnv) do(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	for _, ck := range e.cks {
		req.AddCookie(ck)
	}
	e.r.ServeHTTP(w, req)
	return w
}

func errCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("not JSON: %s", w.Body.String())
	}
	code, _ := body["code"].(string)
	return code
}

// 对账完毕, percent-encoded as an HTTP header must be.
const reasonHeader = "%E5%AF%B9%E8%B4%A6%E5%AE%8C%E6%AF%95"

func TestAuditRowCarriesRequestContextAndBeforeAfter(t *testing.T) {
	e := newAuditEnv(t, false)
	w := e.do(http.MethodPost, "/api/v1/recharges/R1/confirm", "", map[string]string{"X-Audit-Reason": reasonHeader, "X-Request-Id": "trace-abc-12345"})
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if len(*e.rows) != 1 {
		t.Fatalf("rows=%d", len(*e.rows))
	}
	row := (*e.rows)[0]
	if row.Action != "payment.settle" || row.TargetType != "recharge" || row.TargetID != "R1" || row.Result != "ok" {
		t.Fatalf("row=%+v", row)
	}
	if row.RequestID != "trace-abc-12345" || row.IP == "" || row.TenantID != 7 || row.Reason != "对账完毕" {
		t.Fatalf("context not recorded: %+v", row)
	}
	if !strings.Contains(row.BeforeJSON, `"status":"pending"`) || !strings.Contains(row.AfterJSON, `"status":"confirmed"`) {
		t.Fatalf("before/after: %s / %s", row.BeforeJSON, row.AfterJSON)
	}
	if strings.Contains(row.BeforeJSON, "sk-live-1") {
		t.Fatalf("secret leaked into audit: %s", row.BeforeJSON)
	}

	// Price publish: before is the draft, after the published plan.
	*e.rows = nil
	w = e.do(http.MethodPost, "/api/v1/price-plans/5/publish", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("publish status=%d body=%s", w.Code, w.Body.String())
	}
	row = (*e.rows)[0]
	if row.Action != "price.publish" || !strings.Contains(row.BeforeJSON, "draft") || !strings.Contains(row.AfterJSON, "published") {
		t.Fatalf("publish row=%+v", row)
	}
	if row.Reason != "" {
		t.Fatalf("no reason was given: %q", row.Reason)
	}
}

func TestEnforceOffKeepsOldBehaviour(t *testing.T) {
	e := newAuditEnv(t, false)
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/recharges/R1/confirm"},
		{http.MethodPost, "/api/v1/price-plans/5/publish"},
		{http.MethodPost, "/api/v1/bills/B1/adjust"},
	} {
		w := e.do(c.method, c.path, `{"amount":"-10"}`, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s with enforcement off: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
	}
}

func TestReauthAndReasonEnforced(t *testing.T) {
	e := newAuditEnv(t, true)
	confirm := func(hdr map[string]string) *httptest.ResponseRecorder {
		return e.do(http.MethodPost, "/api/v1/recharges/R1/confirm", "", hdr)
	}

	// 1. no reauth yet: 403 REAUTH_REQUIRED (not 401), nothing audited.
	w := confirm(map[string]string{"X-Audit-Reason": reasonHeader})
	if w.Code != http.StatusForbidden || errCode(t, w) != "REAUTH_REQUIRED" {
		t.Fatalf("want 403 REAUTH_REQUIRED, got %d %s", w.Code, w.Body.String())
	}
	if len(*e.rows) != 0 {
		t.Fatalf("a rejected reauth must not be audited as an attempt: %+v", *e.rows)
	}

	// 2. wrong password: 403, not 401.
	w = e.do(http.MethodPost, "/api/v1/auth/reauth", `{"password":"nope"}`, nil)
	if w.Code != http.StatusForbidden || errCode(t, w) != "REAUTH_INVALID_PASSWORD" {
		t.Fatalf("wrong password: %d %s", w.Code, w.Body.String())
	}
	if w = confirm(map[string]string{"X-Audit-Reason": reasonHeader}); w.Code != http.StatusForbidden {
		t.Fatalf("still unverified: %d", w.Code)
	}

	// 3. correct password: verified for the TTL.
	w = e.do(http.MethodPost, "/api/v1/auth/reauth", `{"password":"secret1"}`, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ttl_sec":300`) {
		t.Fatalf("reauth: %d %s", w.Code, w.Body.String())
	}

	// 4. verified but no reason: 400 REASON_REQUIRED.
	w = confirm(nil)
	if w.Code != http.StatusBadRequest || errCode(t, w) != "REASON_REQUIRED" {
		t.Fatalf("want 400 REASON_REQUIRED, got %d %s", w.Code, w.Body.String())
	}
	if w = confirm(map[string]string{"X-Audit-Reason": "%E5%A5%BD"}); w.Code != http.StatusBadRequest {
		t.Fatalf("one-character reason must be rejected: %d", w.Code)
	}

	// 5. verified and reason given: passes, audit row has the reason.
	*e.rows = nil
	w = confirm(map[string]string{"X-Audit-Reason": reasonHeader})
	if w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d %s", w.Code, w.Body.String())
	}
	var okRow *store.AuditRow
	for i := range *e.rows {
		if (*e.rows)[i].Action == "payment.settle" && (*e.rows)[i].Result == "ok" {
			okRow = &(*e.rows)[i]
		}
	}
	if okRow == nil || okRow.Reason != "对账完毕" {
		t.Fatalf("audit rows=%+v", *e.rows)
	}

	// 6. inside the TTL it still passes; past the TTL it is refused again.
	*e.clock = e.clock.Add(4 * time.Minute)
	if w = confirm(map[string]string{"X-Audit-Reason": reasonHeader}); w.Code != http.StatusOK {
		t.Fatalf("inside TTL: %d", w.Code)
	}
	*e.clock = e.clock.Add(2 * time.Minute)
	if w = confirm(map[string]string{"X-Audit-Reason": reasonHeader}); w.Code != http.StatusForbidden || errCode(t, w) != "REAUTH_REQUIRED" {
		t.Fatalf("past TTL: %d %s", w.Code, w.Body.String())
	}
}

func TestReasonFromBodyKeepsBodyIntact(t *testing.T) {
	e := newAuditEnv(t, true)
	if w := e.do(http.MethodPost, "/api/v1/auth/reauth", `{"password":"secret1"}`, nil); w.Code != http.StatusOK {
		t.Fatalf("reauth: %d", w.Code)
	}
	*e.rows = nil
	w := e.do(http.MethodPost, "/api/v1/bills/B1/adjust", `{"amount":"-10.00","reason":"客户投诉冲正"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("adjust: %d %s", w.Code, w.Body.String())
	}
	if len(*e.rows) != 1 || (*e.rows)[0].Reason != "客户投诉冲正" || (*e.rows)[0].TenantID != 9 {
		t.Fatalf("rows=%+v", *e.rows)
	}
	e.fb.mu.Lock()
	defer e.fb.mu.Unlock()
	if got := e.fb.posts["/internal/v1/bills/B1/adjust"]; !strings.Contains(got, "-10.00") {
		t.Fatalf("adjust body not forwarded to billing: %q", got)
	}
}

func TestReauthLockoutAfterRepeatedFailures(t *testing.T) {
	e := newAuditEnv(t, true)
	var last *httptest.ResponseRecorder
	for i := 0; i < loginFailLimit; i++ {
		last = e.do(http.MethodPost, "/api/v1/auth/reauth", `{"password":"bad"}`, nil)
	}
	if last.Code != http.StatusTooManyRequests {
		t.Fatalf("want 429 after %d failures, got %d", loginFailLimit, last.Code)
	}
	if w := e.do(http.MethodPost, "/api/v1/auth/reauth", `{"password":"secret1"}`, nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("locked account must stay locked: %d", w.Code)
	}
}

func TestSecuritySettingSwitch(t *testing.T) {
	e := newAuditEnv(t, false)
	confirm := func() *httptest.ResponseRecorder {
		return e.do(http.MethodPost, "/api/v1/recharges/R1/confirm", "", map[string]string{"X-Audit-Reason": reasonHeader})
	}
	get := func() map[string]any {
		w := e.do(http.MethodGet, "/api/v1/settings/security", "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("get: %d %s", w.Code, w.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}

	// Default is off, and high-risk routes need nothing extra.
	if got := get(); got["reauth_enforce"] != false || got["reauth_source"] != "default" {
		t.Fatalf("default: %v", got)
	}
	if w := confirm(); w.Code != http.StatusOK {
		t.Fatalf("enforcement off: %d", w.Code)
	}

	// Changing the switch needs a fresh password check and a reason, even while it is off.
	on := `{"reauth_enforce":true}`
	if w := e.do(http.MethodPut, "/api/v1/settings/security", on, map[string]string{"X-Audit-Reason": reasonHeader}); w.Code != http.StatusForbidden || errCode(t, w) != "REAUTH_REQUIRED" {
		t.Fatalf("no reauth: %d %s", w.Code, w.Body.String())
	}
	if w := e.do(http.MethodPost, "/api/v1/auth/reauth", `{"password":"secret1"}`, nil); w.Code != http.StatusOK {
		t.Fatalf("reauth: %d", w.Code)
	}
	if w := e.do(http.MethodPut, "/api/v1/settings/security", on, nil); w.Code != http.StatusBadRequest || errCode(t, w) != "REASON_REQUIRED" {
		t.Fatalf("no reason: %d %s", w.Code, w.Body.String())
	}
	if w := e.do(http.MethodPut, "/api/v1/settings/security", `{}`, map[string]string{"X-Audit-Reason": reasonHeader}); w.Code != http.StatusBadRequest {
		t.Fatalf("missing field: %d", w.Code)
	}

	*e.rows = nil
	if w := e.do(http.MethodPut, "/api/v1/settings/security", on, map[string]string{"X-Audit-Reason": reasonHeader}); w.Code != http.StatusOK {
		t.Fatalf("turn on: %d %s", w.Code, w.Body.String())
	}
	if len(*e.rows) != 1 || (*e.rows)[0].Action != "settings.security.update" ||
		!strings.Contains((*e.rows)[0].BeforeJSON, `"reauth_enforce":false`) || !strings.Contains((*e.rows)[0].AfterJSON, `"reauth_enforce":true`) {
		t.Fatalf("audit: %+v", *e.rows)
	}
	if got := get(); got["reauth_enforce"] != true {
		t.Fatalf("after turn on: %v", got)
	}

	// Now the guarded routes are enforced, with no restart.
	*e.clock = e.clock.Add(10 * time.Minute)
	if w := confirm(); w.Code != http.StatusForbidden || errCode(t, w) != "REAUTH_REQUIRED" {
		t.Fatalf("enforced: %d %s", w.Code, w.Body.String())
	}

	// And it can be turned off again.
	_ = e.do(http.MethodPost, "/api/v1/auth/reauth", `{"password":"secret1"}`, nil)
	if w := e.do(http.MethodPut, "/api/v1/settings/security", `{"reauth_enforce":false}`, map[string]string{"X-Audit-Reason": reasonHeader}); w.Code != http.StatusOK {
		t.Fatalf("turn off: %d", w.Code)
	}
	*e.clock = e.clock.Add(10 * time.Minute)
	if w := confirm(); w.Code != http.StatusOK {
		t.Fatalf("off again: %d", w.Code)
	}
}
