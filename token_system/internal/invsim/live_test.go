//go:build live

package invsim

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"token_system/internal/compute"
	"token_system/internal/inventory"
	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Needs a MySQL server. The database name in the DSN is only a prefix:
// internal/testdb creates a fresh database for the test and drops it afterwards.
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13307)/invsim_live?parseTime=true&multiStatements=true'
//	go test -tags live ./internal/invsim -run Live -v
//
// It runs the real compute HTTP handler and inventory.DB behind httptest and
// drives them with the simulator.
func TestLiveSimulatorAgainstComputeHandler(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{"cluster_storage", "cluster_network", "cluster_gpu"} {
		if _, err := st.DB.Exec("DELETE FROM " + tbl + " WHERE cluster_ref = 'sim-a'"); err != nil {
			t.Fatal(err)
		}
	}

	const token = "live-inventory-token"
	api := &compute.HTTPAPI{Cluster: "local", Inventory: &inventory.DB{SQL: st.DB}, InventoryToken: token}
	srv := httptest.NewServer(api.Mux())
	defer srv.Close()

	cfg := mustParse(t, sampleYAML)
	cfg.URL = srv.URL + "/v1/inventory"
	pusher := &Pusher{URL: cfg.URL, Token: token}
	ctx := context.Background()

	authed := func(method, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, cfg.URL, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 0. The endpoint refuses a simulator without the token.
	if err := (&Pusher{URL: cfg.URL}).Push(ctx, cfg, nil); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("push without token must be rejected with 401, got %v", err)
	}

	snapshot := func() inventory.Snapshot {
		t.Helper()
		resp := authed(http.MethodGet, "")
		defer resp.Body.Close()
		var s inventory.Snapshot
		if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	storageOf := func(s inventory.Snapshot) (inventory.StorageTarget, bool) {
		for _, r := range s.Storage {
			if r.ClusterRef == "sim-a" {
				return r, true
			}
		}
		return inventory.StorageTarget{}, false
	}
	gpusOf := func(s inventory.Snapshot) (n int, newest time.Time) {
		for _, g := range s.GPUs {
			if g.ClusterRef == "sim-a" {
				n++
				if g.ObservedAt.After(newest) {
					newest = g.ObservedAt
				}
			}
		}
		return
	}

	// 1. One push lands all three classes; a second push refreshes observed_at.
	if err := pusher.Push(ctx, cfg, nil); err != nil {
		t.Fatal(err)
	}
	s1 := snapshot()
	n1, at1 := gpusOf(s1)
	stor, ok := storageOf(s1)
	if n1 != 6 || !ok || !stor.Reachable {
		t.Fatalf("after first push: gpus=%d storage ok=%v reachable=%v", n1, ok, stor.Reachable)
	}
	time.Sleep(1100 * time.Millisecond)
	if err := pusher.Push(ctx, cfg, nil); err != nil {
		t.Fatal(err)
	}
	_, at2 := gpusOf(snapshot())
	if !at2.After(at1) {
		t.Fatalf("observed_at did not advance: %s -> %s", at1, at2)
	}

	// 2. Without further pushes the existing Fresh check turns stale after MaxAge.
	if !inventory.Fresh(at2, at2.Add(30*time.Second), inventory.DefaultMaxAge) {
		t.Fatal("must be fresh 30s after the last push")
	}
	if inventory.Fresh(at2, at2.Add(inventory.DefaultMaxAge+time.Second), inventory.DefaultMaxAge) {
		t.Fatal("must be stale after MaxAge")
	}

	// 3. --omit storage leaves the storage target reachable ...
	omit, _ := ParseOmit("storage")
	if err := pusher.Push(ctx, cfg, omit); err != nil {
		t.Fatal(err)
	}
	if got, ok := storageOf(snapshot()); !ok || !got.Reachable {
		t.Fatalf("--omit storage must not make storage unreachable: ok=%v %+v", ok, got)
	}

	// ... while the mistake the design avoids (an empty array) does.
	authed(http.MethodPost, `{"cluster_ref":"sim-a","storage":[]}`).Body.Close()
	if got, ok := storageOf(snapshot()); !ok || got.Reachable {
		t.Fatalf("control case: an empty storage array should mark targets unreachable: ok=%v %+v", ok, got)
	}
}
