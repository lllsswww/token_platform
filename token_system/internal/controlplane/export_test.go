package controlplane

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"
)

func TestExportFingerprintIgnoresOrderAndPaging(t *testing.T) {
	a, err := normalizeExportFilters(exportTenant, map[string]any{"q": " acme ", "page": "2", "page_size": "20"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := normalizeExportFilters(exportTenant, map[string]any{"page_size": float64(50), "q": "acme"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if exportFingerprint(1, 0, exportTenant, a) != exportFingerprint(1, 0, exportTenant, b) {
		t.Fatalf("same filters fingerprinted differently: %#v %#v", a, b)
	}
	if _, ok := a["page"]; ok || a["q"] != "acme" {
		t.Fatalf("canonical filters = %#v", a)
	}
}

func TestNormalizeExportFilters(t *testing.T) {
	if _, err := normalizeExportFilters(exportTenant, map[string]any{"nope": "1"}, 0); err == nil {
		t.Fatal("unknown filter was accepted")
	}
	got, err := normalizeExportFilters(exportTenant, map[string]any{"sort": "nope", "order": "desc", "q": "a"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got["q"] != "a" || got["sort"] != "" {
		t.Fatalf("unknown sort should be dropped: %#v", got)
	}
	from, to, err := normExportWindow("2026-10-10", "2026-10-10", exportWindowCreated)
	if err != nil {
		t.Fatal(err)
	}
	start, err := time.Parse(time.RFC3339Nano, from)
	if err != nil {
		t.Fatal(err)
	}
	end, err := time.Parse(time.RFC3339Nano, to)
	if err != nil {
		t.Fatal(err)
	}
	if !end.Equal(start.AddDate(0, 0, 1)) {
		t.Fatalf("a date as to should cover that local day: %s .. %s", from, to)
	}
	instFrom, instTo, err := normExportWindow("2026-10-10", "2026-10-11T00:00:00Z", exportWindowInstant)
	if err != nil {
		t.Fatal(err)
	}
	if instFrom != "2026-10-10T00:00:00Z" || instTo != "2026-10-11T00:00:00Z" {
		t.Fatalf("metering keeps the instant and does not expand a date: %s .. %s", instFrom, instTo)
	}
	scoped, err := normalizeExportFilters(exportResource, map[string]any{
		"cluster": "gpu-a", "tenant_id": "2", "status": "RUNNING",
	}, 9)
	if err != nil {
		t.Fatal(err)
	}
	if scoped["tenant_id"] != "9" {
		t.Fatalf("tenant scope = %#v", scoped)
	}
	if _, ok := scoped["cluster"]; ok {
		t.Fatalf("a tenant export must not keep cluster: %#v", scoped)
	}
}

func TestCSVNeutralisesFormulas(t *testing.T) {
	body := csvFile([]string{"名称", "备注"}, [][]string{{"=cmd", "-2"}, {"a,b", "ok"}})
	if !strings.HasPrefix(string(body), "\uFEFF") {
		t.Fatal("missing UTF-8 BOM")
	}
	text := string(body)
	if !strings.Contains(text, "\r\n") {
		t.Fatal("lines should be CRLF")
	}
	if !strings.Contains(text, "'=cmd") {
		t.Fatalf("formula was not neutralised: %s", text)
	}
	if strings.Contains(text, "'-2") {
		t.Fatalf("a real number should stay a number: %s", text)
	}
	if !strings.Contains(text, `"a,b"`) {
		t.Fatalf("comma cell was not quoted: %s", text)
	}
}

func TestCollectExportReadsEveryPage(t *testing.T) {
	prev := exportPageSize
	exportPageSize = 2
	t.Cleanup(func() { exportPageSize = prev })

	calls := 0
	rows, err := collectExport(func(page, size int) ([]int, int, error) {
		calls++
		if size != 2 {
			t.Fatalf("page size %d", size)
		}
		start := (page - 1) * size
		total := 5
		if start >= total {
			return nil, total, nil
		}
		end := start + size
		if end > total {
			end = total
		}
		out := make([]int, 0, end-start)
		for n := start; n < end; n++ {
			out = append(out, n)
		}
		return out, total, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 || calls < 3 {
		t.Fatalf("got %v in %d calls", rows, calls)
	}

	calls = 0
	_, err = collectExport(func(page, size int) ([]int, int, error) {
		calls++
		if page == 1 {
			return []int{1}, 4, nil
		}
		return nil, 4, nil
	})
	if err != errExportShort {
		t.Fatalf("short page: %v", err)
	}

	calls = 0
	_, err = collectExport(func(page, size int) ([]int, int, error) {
		calls++
		return []int{1}, exportMaxRows + 1, nil
	})
	if err != errExportTooLarge || calls != 1 {
		t.Fatalf("too large: %v calls=%d", err, calls)
	}
}

func TestExportReadyWithoutObjectStore(t *testing.T) {
	code, msg := exportUserError((&Server{}).exportReady(exportTenant))
	if code != "OBJECT_STORE_NOT_CONFIGURED" || !strings.Contains(msg, "对象存储") {
		t.Fatalf("%s %s", code, msg)
	}
}

func TestCreateExportRejectsBeforeItWrites(t *testing.T) {
	platform := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "ops"},
		Capabilities: []string{"tenant.read"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	r := testCP(platform, "secret1")
	cks := loginEntry(t, r, "ops", "secret1", "console")

	w := doJSON(r, http.MethodPost, "/api/v1/exports", `{"kind":"orders","filters":{}}`, cks)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "EXPORT_KIND_UNKNOWN") {
		t.Fatalf("unknown kind: %d %s", w.Code, w.Body.String())
	}
	w = doJSON(r, http.MethodPost, "/api/v1/exports", `{"kind":"tenant","filters":{"nope":"1"}}`, cks)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "INVALID_FILTER") {
		t.Fatalf("bad filter: %d %s", w.Code, w.Body.String())
	}
	w = doJSON(r, http.MethodPost, "/api/v1/exports", `{"kind":"audit","filters":{}}`, cks)
	if w.Code != http.StatusForbidden {
		t.Fatalf("missing cap: %d %s", w.Code, w.Body.String())
	}
	w = doJSON(r, http.MethodPost, "/api/v1/exports", `{"kind":"tenant","filters":{"q":"acme"}}`, cks)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "SERVICE_UNAVAILABLE") {
		t.Fatalf("no database: %d %s", w.Code, w.Body.String())
	}

	tid := int64(9)
	tenant := auth.Identity{
		User:         auth.UserInfo{ID: 3, Name: "member"},
		Capabilities: []string{"bill.read"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &tid},
	}
	tr := testCP(tenant, "secret1")
	tcks := loginEntry(t, tr, "member", "secret1", "portal")
	w = doJSON(tr, http.MethodPost, "/api/v1/exports", `{"kind":"recon_ticket","filters":{}}`, tcks)
	if w.Code != http.StatusForbidden {
		t.Fatalf("tenant recon: %d %s", w.Code, w.Body.String())
	}
}

func TestExportDTOOmitsTheObjectKey(t *testing.T) {
	body := exportDTO(store.ExportTask{
		ID: 4, Kind: exportTenant, Status: "succeeded", FiltersJSON: `{"q":"a"}`,
		ObjectKey: "exports/4.csv", RowCount: 2, CreatedAt: time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC),
	}, false)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "object_key") || strings.Contains(string(raw), "exports/4.csv") {
		t.Fatalf("object key leaked: %s", raw)
	}
	if !strings.Contains(string(raw), `"/api/v1/exports/4/file"`) {
		t.Fatalf("download path: %s", raw)
	}
}
