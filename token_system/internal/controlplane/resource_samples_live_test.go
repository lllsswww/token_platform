//go:build live

package controlplane

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/catalog"
	"token_system/internal/store"
	"token_system/internal/testdb"
	"token_system/internal/usage"
)

// Needs a MySQL server. The database name in MYSQL_DSN is only a prefix.
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:3307)/token_gw?parseTime=true&charset=utf8mb4&loc=Local&multiStatements=true'
//	go test -tags live ./internal/controlplane -run TestResourceSamplesLive -count=1
func TestResourceSamplesLive(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	var indexes int
	if err := st.DB.QueryRow(`
		SELECT COUNT(*) FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'usage_event' AND INDEX_NAME = 'idx_usage_event_resource'`).Scan(&indexes); err != nil {
		t.Fatal(err)
	}
	if indexes == 0 {
		t.Fatal("idx_usage_event_resource missing after migrate")
	}

	ctx := context.Background()
	insertInst := func(id string, tenant int64) {
		t.Helper()
		if _, err := st.DB.ExecContext(ctx, `
			INSERT INTO resource_instance (instance_id, provisioning_id, tenant_id, sku_code, resource_type, status)
			VALUES (?, ?, ?, 'gpu-a', 'compute', 'RUNNING')`, id, "prov-"+id, tenant); err != nil {
			t.Fatal(err)
		}
	}
	insertInst("ri-sample", 9)
	insertInst("ri-empty", 9)

	base := time.Date(2026, 11, 18, 1, 0, 0, 0, time.UTC)
	put := func(ev usage.Event) {
		t.Helper()
		if _, err := st.InsertCollectedEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	put(usage.Event{
		RequestID:  "compute:ri-sample:old",
		TenantID:   9,
		Model:      "demo-gpu",
		ResourceID: "ri-sample",
		StatusCode: 200,
		ExtraUsage: usage.ExtraWithCompute(usage.ComputeUsage{
			InstanceID: "ri-sample", PoolID: 99, GPUType: "secret-gpu", GPUCount: 2, GPUSeconds: 60,
			SampleFrom: base.Format(time.RFC3339Nano), SampleTo: base.Add(30 * time.Second).Format(time.RFC3339Nano),
		}),
		CreatedAt: base,
	})
	put(usage.Event{
		RequestID: "req-llama", TenantID: 9, Model: "llama", ResourceID: "ri-sample",
		StatusCode: 200, TotalTokens: 42, PromptTokens: 42, CreatedAt: base.Add(2 * time.Minute),
	})
	put(usage.Event{
		RequestID: "compute:ri-sample:zero", TenantID: 0, Model: "demo-gpu", ResourceID: "ri-sample",
		SKUCode: "sku-on-event", StatusCode: 200,
		ExtraUsage: usage.ExtraWithCompute(usage.ComputeUsage{InstanceID: "ri-sample", GPUCount: 1, GPUSeconds: 10}),
		CreatedAt:  base.Add(time.Minute),
	})
	put(usage.Event{
		RequestID: "compute:ri-sample:other-tenant", TenantID: 8, Model: "demo-gpu", ResourceID: "ri-sample",
		StatusCode: 200, CreatedAt: base.Add(3 * time.Minute),
	})
	put(usage.Event{
		RequestID: "compute:ri-other:1", TenantID: 9, Model: "demo-gpu", ResourceID: "ri-other",
		StatusCode: 200, CreatedAt: base.Add(4 * time.Minute),
	})
	put(usage.Event{
		RequestID: "req-unlinked", TenantID: 9, Model: "llama", StatusCode: 200, TotalTokens: 7,
		CreatedAt: base.Add(5 * time.Minute),
	})

	ident := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "root", EmailStatus: "verified"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"provisioning.read"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	s := &Server{
		Auth:     &stubAuth{name: "root", password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Store:    st,
		Catalog:  catalog.NewService(catalog.NewStore(st.DB)),
	}
	r := s.Engine()
	cks := loginEntry(t, r, "root", "secret1", "console")

	empty := doJSON(r, http.MethodGet, "/api/v1/resources/ri-empty/samples", "", cks)
	if empty.Code != http.StatusOK {
		t.Fatalf("empty status %d body %s", empty.Code, empty.Body.String())
	}
	var emptyBody struct {
		Items []resourceSample `json:"items"`
		Total int64            `json:"total"`
	}
	if err := json.Unmarshal(empty.Body.Bytes(), &emptyBody); err != nil {
		t.Fatal(err)
	}
	if emptyBody.Total != 0 || len(emptyBody.Items) != 0 || !strings.Contains(empty.Body.String(), `"items":[]`) {
		t.Fatalf("empty body %s", empty.Body.String())
	}

	missing := doJSON(r, http.MethodGet, "/api/v1/resources/no-such/samples", "", cks)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing status %d body %s", missing.Code, missing.Body.String())
	}
	if strings.Contains(missing.Body.String(), "sql:") || strings.Contains(missing.Body.String(), "Error ") {
		t.Fatalf("missing leaked internals: %s", missing.Body.String())
	}

	page := doJSON(r, http.MethodGet, "/api/v1/resources/ri-sample/samples?page=1&page_size=2", "", cks)
	if page.Code != http.StatusOK {
		t.Fatalf("page status %d body %s", page.Code, page.Body.String())
	}
	var body struct {
		Items    []resourceSample `json:"items"`
		Total    int64            `json:"total"`
		Page     int              `json:"page"`
		PageSize int              `json:"page_size"`
	}
	if err := json.Unmarshal(page.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 3 || body.Page != 1 || body.PageSize != 2 || len(body.Items) != 2 {
		t.Fatalf("page %+v", body)
	}
	if body.Items[0].RequestID != "req-llama" || body.Items[0].Usage != "42" || body.Items[0].UsageUnit != "token" || body.Items[0].CostSource != "model" || body.Items[0].CostSourceRef != "llama" {
		t.Fatalf("newest %+v", body.Items[0])
	}
	if body.Items[1].RequestID != "compute:ri-sample:zero" || body.Items[1].Usage != "10" || body.Items[1].CostSource != "sku" || body.Items[1].CostSourceRef != "sku-on-event" {
		t.Fatalf("second %+v", body.Items[1])
	}
	raw := page.Body.String()
	for _, leak := range []string{"secret-gpu", "ri-other", "req-unlinked", "other-tenant", "cost_amount"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("page leaked %q: %s", leak, raw)
		}
	}

	older := doJSON(r, http.MethodGet, "/api/v1/resources/ri-sample/samples?page=2&page_size=2", "", cks)
	if older.Code != http.StatusOK {
		t.Fatalf("older status %d body %s", older.Code, older.Body.String())
	}
	var olderBody struct {
		Items []resourceSample `json:"items"`
	}
	if err := json.Unmarshal(older.Body.Bytes(), &olderBody); err != nil {
		t.Fatal(err)
	}
	if len(olderBody.Items) != 1 || olderBody.Items[0].RequestID != "compute:ri-sample:old" || olderBody.Items[0].Usage != "60" || olderBody.Items[0].CostSourceRef != "gpu-a" {
		t.Fatalf("older %+v", olderBody.Items)
	}

	tenantID := int64(5)
	tenant := auth.Identity{
		User:         auth.UserInfo{ID: 2, Name: "acme", EmailStatus: "verified"},
		Roles:        []string{"tenant_admin"},
		Capabilities: []string{"provisioning.read"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &tenantID},
	}
	ts := &Server{
		Auth:     &stubAuth{name: "acme", password: "secret1", ident: tenant},
		Sessions: auth.NewMemoryStore(time.Hour),
		Store:    st,
		Catalog:  catalog.NewService(catalog.NewStore(st.DB)),
	}
	tr := ts.Engine()
	tcks := loginEntry(t, tr, "acme", "secret1", "portal")
	denied := doJSON(tr, http.MethodGet, "/api/v1/resources/ri-sample/samples", "", tcks)
	if denied.Code != http.StatusForbidden || !strings.Contains(denied.Body.String(), "outside data scope") {
		t.Fatalf("tenant status %d body %s", denied.Code, denied.Body.String())
	}
}
