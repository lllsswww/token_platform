package compute

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"token_system/internal/inventory"
	"token_system/internal/store"
)

type HTTPAPI struct {
	Alloc     Allocator
	Book      Book
	Reporter  *Reporter
	Cluster   string
	Inventory *inventory.DB

	// InventoryToken is the shared secret collectors present as
	// "Authorization: Bearer <token>" on /v1/inventory. When it is empty the
	// endpoint refuses every request, unless InventoryAllowUnauth is set, which
	// is a development switch and must stay off anywhere else.
	InventoryToken       string
	InventoryAllowUnauth bool
}

// inventoryAuthorized reports whether the request may use /v1/inventory.
func (a *HTTPAPI) inventoryAuthorized(r *http.Request) bool {
	want := strings.TrimSpace(a.InventoryToken)
	if want == "" {
		return a.InventoryAllowUnauth
	}
	got, ok := bearerToken(r.Header.Get("Authorization"))
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func bearerToken(header string) (string, bool) {
	header = strings.TrimSpace(header)
	const prefix = "bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	tok := strings.TrimSpace(header[len(prefix):])
	return tok, tok != ""
}

func (a *HTTPAPI) Mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", a.health)
	mux.HandleFunc("/v1/allocate", a.allocate)
	mux.HandleFunc("/v1/release", a.release)
	mux.HandleFunc("/v1/instances", a.instances)
	mux.HandleFunc("/v1/cluster", a.cluster)
	mux.HandleFunc("/v1/sample", a.sample)
	mux.HandleFunc("/v1/inventory", a.inventory)
	return mux
}

func (a *HTTPAPI) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ready": true})
}

func (a *HTTPAPI) cluster(w http.ResponseWriter, _ *http.Request) {
	name := a.Cluster
	if name == "" {
		name = "local"
	}
	pools := []store.ComputePool{}
	if a.Book != nil {
		if items, err := a.Book.ListComputePools(); err == nil {
			pools = items
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ready": true,
		"nodes": []map[string]any{{
			"name":  name,
			"ready": true,
			"ref":   name,
		}},
		"pools": pools,
	})
}

type allocateBody struct {
	Model    string `json:"model"`
	PoolID   int64  `json:"pool_id"`
	GPUCount int    `json:"gpu_count"`
	GPUType  string `json:"gpu_type"`
	// Exclusive: see Hints.Exclusive. Omitted by old callers = false.
	Exclusive bool `json:"exclusive,omitempty"`
	// ClusterRef: see Hints.ClusterRef. Omitted by old callers = any cluster.
	ClusterRef string `json:"cluster_ref,omitempty"`
}

func (a *HTTPAPI) allocate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if a.Alloc == nil {
		http.Error(w, "allocator not configured", http.StatusServiceUnavailable)
		return
	}
	var in allocateBody
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	out, err := a.Alloc.Allocate(r.Context(), in.Model, Hints{
		PoolID:     in.PoolID,
		GPUCount:   in.GPUCount,
		GPUType:    in.GPUType,
		Exclusive:  in.Exclusive,
		ClusterRef: in.ClusterRef,
	})
	if err != nil {
		writeAllocErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *HTTPAPI) release(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if a.Alloc == nil {
		http.Error(w, "allocator not configured", http.StatusServiceUnavailable)
		return
	}
	var in struct {
		InstanceID string `json:"instance_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	out, err := a.Alloc.Release(r.Context(), in.InstanceID)
	if err != nil {
		writeAllocErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *HTTPAPI) instances(w http.ResponseWriter, r *http.Request) {
	if a.Book == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
		return
	}
	q := store.ComputeInstanceQuery{
		Model:  strings.TrimSpace(r.URL.Query().Get("model")),
		Status: strings.TrimSpace(r.URL.Query().Get("status")),
	}
	items, err := a.Book.ListComputeInstances(q)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *HTTPAPI) sample(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if a.Reporter == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "reporter not configured"})
		return
	}
	n := a.Reporter.Sample(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"reported": n, "at": time.Now().UTC().Format(time.RFC3339Nano)})
}

func (a *HTTPAPI) inventory(w http.ResponseWriter, r *http.Request) {
	if !a.inventoryAuthorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="inventory"`)
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized", "code": "INVENTORY_UNAUTHORIZED"})
		return
	}
	if a.Inventory == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "inventory is not configured"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		snap, err := a.Inventory.Snapshot(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, snap)
	case http.MethodPost:
		var report inventory.Report
		if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if strings.TrimSpace(report.ClusterRef) == "" {
			report.ClusterRef = a.Cluster
		}
		if report.ObservedAt.IsZero() {
			report.ObservedAt = time.Now()
		}
		if err := a.Inventory.Apply(r.Context(), report); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cluster_ref": report.ClusterRef})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func writeAllocErr(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, ErrPoolNotFound), errors.Is(err, ErrInstanceNotFound):
		status = http.StatusNotFound
	case errors.Is(err, ErrCapacity), errors.Is(err, ErrPoolMaintenance):
		status = http.StatusConflict
	case errors.Is(err, ErrAlreadyReleased):
		status = http.StatusConflict
	}
	writeJSON(w, status, map[string]any{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
