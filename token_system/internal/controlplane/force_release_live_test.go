//go:build live

package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/catalog"
	"token_system/internal/notify"
	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Batch 2B over HTTP: platform-only force release of a failed provisioning job.
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13317)/fr?parseTime=true&multiStatements=true&loc=Local'
//	go test -tags live ./internal/controlplane -run LiveForceRelease -v

type brokenStorage struct {
	catalog.FakeStorage
	mu   sync.Mutex
	fail bool
}

func (b *brokenStorage) Release(_ context.Context, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fail {
		return errors.New("dial tcp 10.9.8.7:443: connection refused")
	}
	return nil
}

type frEnv struct {
	t    *testing.T
	st   *store.Store
	stor *brokenStorage
	svc  *catalog.Service
	rows *[]store.AuditRow
	mu   *sync.Mutex
}

func newFREnv(t *testing.T) *frEnv {
	t.Helper()
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	stor := &brokenStorage{}
	svc := catalog.NewService(catalog.NewStore(st.DB))
	svc.Storage = stor
	svc.Notices = notify.New(st.DB, nil, "")
	rows := []store.AuditRow{}
	return &frEnv{t: t, st: st, stor: stor, svc: svc, rows: &rows, mu: &sync.Mutex{}}
}

func (e *frEnv) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.st.DB.Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *frEnv) job(tenant int64, id, status string, insts ...[3]string) {
	e.t.Helper()
	e.exec(`INSERT IGNORE INTO tenant (id, name) VALUES (?, ?)`, tenant, "fr-tenant")
	e.exec(`INSERT INTO provisioning_job (provisioning_id, order_id, tenant_id, plan_json, status, rollback_reason)
		VALUES (?, ?, ?, '[]', ?, 'upstream failed')`, id, "order-"+id, tenant, status)
	for _, in := range insts { // id, status, spec
		var spec any
		if in[2] != "" {
			spec = in[2]
		}
		e.exec(`INSERT INTO resource_instance (instance_id, provisioning_id, tenant_id, sku_code, resource_type, spec_json, status)
			VALUES (?, ?, ?, 'stor-fr', 'storage', ?, ?)`, in[0], id, tenant, spec, in[1])
		e.exec(`INSERT INTO inventory_hold (holder, kind, target_id, amount) VALUES (?, 'storage', 1, 5)`, in[0])
	}
}

func (e *frEnv) server(ident auth.Identity, enforce bool, clock *time.Time) (http.Handler, []*http.Cookie) {
	e.t.Helper()
	s := &Server{
		Auth:          &stubAuth{name: ident.User.Name, password: "secret1", ident: ident},
		Sessions:      auth.NewMemoryStore(time.Hour),
		Store:         e.st,
		Catalog:       e.svc,
		ReauthEnforce: enforce,
		ReauthTTL:     5 * time.Minute,
	}
	if clock != nil {
		s.clock = func() time.Time { return *clock }
	}
	s.auditHook = func(row store.AuditRow) { e.mu.Lock(); *e.rows = append(*e.rows, row); e.mu.Unlock() }
	r := s.Engine()
	entry := "console"
	if _, scoped := ident.TenantScoped(); scoped {
		entry = "portal"
	}
	return r, loginEntry(e.t, r, ident.User.Name, "secret1", entry)
}

func (e *frEnv) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.st.DB.QueryRow(q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *frEnv) jobStatus(id string) string {
	e.t.Helper()
	var s string
	if err := e.st.DB.QueryRow(`SELECT status FROM provisioning_job WHERE provisioning_id = ?`, id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *frEnv) lastAudit() store.AuditRow {
	e.t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(*e.rows) == 0 {
		e.t.Fatal("no audit row")
	}
	return (*e.rows)[len(*e.rows)-1]
}

func frDo(r http.Handler, cks []*http.Cookie, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	for _, ck := range cks {
		req.AddCookie(ck)
	}
	r.ServeHTTP(w, req)
	return w
}

func frCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("not JSON: %s", w.Body.String())
	}
	c, _ := body["code"].(string)
	return c
}

const frWhy = "供应商回调丢失，资源长期占用"

func TestLiveForceReleaseHTTP(t *testing.T) {
	e := newFREnv(t)
	e.job(61, "prov-h1", "FAILED", [3]string{"ri-h1-a", "FAILED", `{"cluster_ref":"cl-h"}`}, [3]string{"ri-h1-b", "COMPENSATE", ""})
	e.job(61, "prov-h2", "ACTIVE", [3]string{"ri-h2-a", "RUNNING", ""})
	e.job(62, "prov-h3", "FAILED", [3]string{"ri-h3-a", "FAILED", ""})

	platform := auth.Identity{
		User:         auth.UserInfo{ID: 3, Name: "ops"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"provisioning.read", "resource.force_release"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	r, cks := e.server(platform, true, &now)
	body := func(confirm string, reason string) string {
		b, _ := json.Marshal(map[string]string{"confirm": confirm, "reason": reason, "ticket_no": "T-2002"})
		return string(b)
	}

	// who may not
	tid := int64(61)
	tenant := auth.Identity{
		User:         auth.UserInfo{ID: 4, Name: "tenant@example.com", EmailStatus: "verified"},
		Roles:        []string{"tenant_admin"},
		Capabilities: []string{"provisioning.read", "resource.force_release"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &tid},
	}
	tr, tcks := e.server(tenant, false, nil)
	for _, call := range [][2]string{{http.MethodGet, "/api/v1/provisioning/prov-h1/force-release"}, {http.MethodPost, "/api/v1/resources/ri-h1-a/force-release"}} {
		w := frDo(tr, tcks, call[0], call[1], body("prov-h1", frWhy), nil)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "platform session required") {
			t.Fatalf("tenant %s %s: %d %s", call[0], call[1], w.Code, w.Body.String())
		}
	}
	noCap := platform
	noCap.Capabilities = []string{"provisioning.read"}
	nr, ncks := e.server(noCap, false, nil)
	if w := frDo(nr, ncks, http.MethodGet, "/api/v1/provisioning/prov-h1/force-release", "", nil); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "resource.force_release") {
		t.Fatalf("platform without the capability: %d %s", w.Code, w.Body.String())
	}

	// impact summary
	w := frDo(r, cks, http.MethodGet, "/api/v1/provisioning/prov-h1/force-release", "", nil)
	var plan catalog.ForceReleasePlan
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &plan) != nil || !plan.Eligible || plan.Totals.ToRelease != 2 || plan.Totals.Holds != 2 || plan.Refund != "none" {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	w = frDo(r, cks, http.MethodGet, "/api/v1/resources/ri-h2-a/force-release", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"eligible":false`) || !strings.Contains(w.Body.String(), "FORCE_RELEASE_NOT_ALLOWED") {
		t.Fatalf("preview of an ACTIVE job: %d %s", w.Code, w.Body.String())
	}
	if w := frDo(r, cks, http.MethodGet, "/api/v1/provisioning/nope/force-release", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown job: %d %s", w.Code, w.Body.String())
	}

	// reauth is enforced: refused before anything runs, and not audited
	w = frDo(r, cks, http.MethodPost, "/api/v1/provisioning/prov-h1/force-release", body("prov-h1", frWhy), nil)
	if w.Code != http.StatusForbidden || frCode(t, w) != "REAUTH_REQUIRED" || e.jobStatus("prov-h1") != "FAILED" {
		t.Fatalf("without reauth: %d %s", w.Code, w.Body.String())
	}
	if w := frDo(r, cks, http.MethodPost, "/api/v1/auth/reauth", `{"password":"secret1"}`, nil); w.Code != 200 {
		t.Fatalf("reauth: %d %s", w.Code, w.Body.String())
	}

	// reason, confirm
	w = frDo(r, cks, http.MethodPost, "/api/v1/provisioning/prov-h1/force-release", body("prov-h1", "太短"), nil)
	if w.Code != 400 || frCode(t, w) != "REASON_REQUIRED" {
		t.Fatalf("short reason: %d %s", w.Code, w.Body.String())
	}
	w = frDo(r, cks, http.MethodPost, "/api/v1/provisioning/prov-h1/force-release", body("prov-other", frWhy), nil)
	if w.Code != 400 || frCode(t, w) != "CONFIRM_MISMATCH" || e.jobStatus("prov-h1") != "FAILED" {
		t.Fatalf("wrong confirm: %d %s", w.Code, w.Body.String())
	}

	// an ACTIVE job is refused, with the attempt in the audit table
	w = frDo(r, cks, http.MethodPost, "/api/v1/resources/ri-h2-a/force-release", body("ri-h2-a", frWhy), nil)
	if w.Code != http.StatusConflict || frCode(t, w) != "FORCE_RELEASE_NOT_ALLOWED" || e.jobStatus("prov-h2") != "ACTIVE" {
		t.Fatalf("ACTIVE job: %d %s", w.Code, w.Body.String())
	}
	a := e.lastAudit()
	if a.Action != "resource.force_release" || a.TargetType != "resource_instance" || a.TargetID != "ri-h2-a" || a.Result != "error" || a.TenantID != 61 {
		t.Fatalf("refusal audit row = %+v", a)
	}

	// provider failure: 502, a sentence without the provider's words, nothing changed
	e.stor.fail = true
	w = frDo(r, cks, http.MethodPost, "/api/v1/provisioning/prov-h1/force-release", body("prov-h1", frWhy), nil)
	if w.Code != http.StatusBadGateway || frCode(t, w) != "FORCE_RELEASE_PROVIDER_FAILED" || strings.Contains(w.Body.String(), "10.9.8.7") ||
		!strings.Contains(w.Body.String(), "ri-h1-") || e.jobStatus("prov-h1") != "FAILED" || e.count(`SELECT COUNT(*) FROM inventory_hold WHERE holder LIKE 'ri-h1-%'`) != 2 {
		t.Fatalf("provider failure: %d %s", w.Code, w.Body.String())
	}
	e.stor.fail = false

	// success, by instance id this time
	w = frDo(r, cks, http.MethodPost, "/api/v1/resources/ri-h1-b/force-release", body("ri-h1-b", frWhy), map[string]string{"X-Request-Id": "trace-fr-12345"})
	if w.Code != 200 {
		t.Fatalf("force release: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		OK       bool     `json:"ok"`
		NoOp     bool     `json:"no_op"`
		Released []string `json:"released"`
		Notified bool     `json:"notified"`
		Refund   string   `json:"refund"`
		Job      struct {
			Status string `json:"status"`
		} `json:"job"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !out.OK || out.NoOp || len(out.Released) != 2 || !out.Notified || out.Refund != "none" || out.Job.Status != "ROLLED_BACK" {
		t.Fatalf("response: %s", w.Body.String())
	}
	if e.jobStatus("prov-h1") != "ROLLED_BACK" ||
		e.count(`SELECT COUNT(*) FROM resource_instance WHERE provisioning_id = 'prov-h1' AND status = 'RELEASED'`) != 2 ||
		e.count(`SELECT COUNT(*) FROM inventory_hold WHERE holder LIKE 'ri-h1-%'`) != 0 {
		t.Fatal("job must be ROLLED_BACK, instances RELEASED, holds empty")
	}
	if e.count(`SELECT COUNT(*) FROM notify_event WHERE tenant_id = 61 AND type = ?`, notify.TypeForceReleased) != 1 {
		t.Fatal("the tenant must get one notice")
	}
	a = e.lastAudit()
	if a.Action != "resource.force_release" || a.Result != "ok" || a.TargetType != "resource_instance" || a.TargetID != "ri-h1-b" ||
		a.TenantID != 61 || a.RequestID != "trace-fr-12345" || a.Reason != frWhy {
		t.Fatalf("audit row = %+v", a)
	}
	if !strings.Contains(a.BeforeJSON, `"job_status":"FAILED"`) || !strings.Contains(a.BeforeJSON, "ri-h1-a") ||
		!strings.Contains(a.AfterJSON, `"job_status":"ROLLED_BACK"`) || !strings.Contains(a.AfterJSON, "T-2002") {
		t.Fatalf("audit before/after = %s / %s", a.BeforeJSON, a.AfterJSON)
	}

	// repeat: 200, nothing more
	w = frDo(r, cks, http.MethodPost, "/api/v1/provisioning/prov-h1/force-release", body("prov-h1", frWhy), nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"no_op":true`) || e.count(`SELECT COUNT(*) FROM notify_event WHERE tenant_id = 61 AND type = ?`, notify.TypeForceReleased) != 1 {
		t.Fatalf("repeat: %d %s", w.Code, w.Body.String())
	}
	// retry of a force-released job is refused with its own code
	if w := frDo(r, cks, http.MethodPost, "/api/v1/provisioning/prov-h1/retry", `{}`, nil); w.Code == 200 {
		t.Fatalf("retry of a force-released job: %d %s", w.Code, w.Body.String())
	}
	// other jobs are untouched
	if e.jobStatus("prov-h3") != "FAILED" || e.jobStatus("prov-h2") != "ACTIVE" {
		t.Fatal("other jobs must not change")
	}
}

func TestLiveResourceListFiltersHTTP(t *testing.T) {
	e := newFREnv(t)
	e.job(71, "prov-q1", "FAILED", [3]string{"ri-q1-a", "FAILED", `{"cluster_ref":"cl-east"}`}, [3]string{"ri-q1-b", "RUNNING", `{"cluster_ref":"cl-west"}`})
	platform := auth.Identity{
		User:         auth.UserInfo{ID: 3, Name: "ops"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"provisioning.read"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	r, cks := e.server(platform, false, nil)
	list := func(query string) []string {
		t.Helper()
		w := frDo(r, cks, http.MethodGet, "/api/v1/resources?"+query, "", nil)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body.String())
		}
		var res struct {
			Items []struct {
				InstanceID string `json:"instance_id"`
				ClusterRef string `json:"cluster_ref"`
			} `json:"items"`
			Total int `json:"total"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatalf("%s: %v %s", query, err, w.Body.String())
		}
		ids := []string{}
		for _, it := range res.Items {
			ids = append(ids, it.InstanceID)
		}
		if res.Total != len(ids) {
			t.Fatalf("%s: total %d for %v", query, res.Total, ids)
		}
		return ids
	}
	if got := list("tenant_id=71&cluster=cl-east"); len(got) != 1 || got[0] != "ri-q1-a" {
		t.Fatalf("cluster filter: %v", got)
	}
	if got := list("tenant_id=71&sku_code=stor-fr&status=FAILED,COMPENSATE"); len(got) != 1 || got[0] != "ri-q1-a" {
		t.Fatalf("sku + status filter: %v", got)
	}
	if got := list("tenant_id=71&q=q1-b"); len(got) != 1 || got[0] != "ri-q1-b" {
		t.Fatalf("q filter: %v", got)
	}
	if got := list("tenant_id=71&sku_code=none"); len(got) != 0 {
		t.Fatalf("no match: %v", got)
	}
}
