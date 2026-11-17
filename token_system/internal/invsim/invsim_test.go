package invsim

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/inventory"
)

const sampleYAML = `
cluster_ref: sim-a
interval: 15s
gpus:
  - node: n1
    model: sim-A100
    memory_gb: 80
    count: 4
    allocated: 1
    unhealthy: 1
    draining: 1
  - node: n2
    model: sim-A100
    memory_gb: 80
    count: 2
storage:
  - storage_class: nvme
    protocol: nfs
    fabric: ib-a
    network_id: p1
    endpoint: 10.0.0.1:/x
    capacity_total_gb: 1000
    capacity_free_gb: 800
    throughput_mbps: 5000
network:
  - fabric: ib-a
    network_id: p1
    bandwidth_mbps: 100000
`

func mustParse(t *testing.T, y string) Config {
	t.Helper()
	c, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return c
}

func TestParseAppliesDefaults(t *testing.T) {
	c := mustParse(t, "cluster_ref: x\nnetwork:\n  - {fabric: f, network_id: n, bandwidth_mbps: 10}\n")
	if c.Interval != DefaultInterval || c.URL != DefaultURL {
		t.Fatalf("defaults not applied: %+v", c)
	}
}

func TestParseExampleConfigFile(t *testing.T) {
	c, err := Load("../../configs/invsim.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p := Build(c, nil)
	if len(p.GPUs) != 16 || len(p.Storage) != 1 || len(p.Network) != 1 {
		t.Fatalf("example config produced gpus=%d storage=%d network=%d", len(p.GPUs), len(p.Storage), len(p.Network))
	}
}

func TestParseRejectsBadConfigs(t *testing.T) {
	cases := map[string]string{
		"missing cluster":      "gpus:\n  - {node: n, model: m, count: 1}\n",
		"unknown key":          "cluster_ref: x\ngpuz: []\n",
		"nothing to report":    "cluster_ref: x\n",
		"interval too long":    "cluster_ref: x\ninterval: 60s\ngpus:\n  - {node: n, model: m, count: 1}\n",
		"interval too short":   "cluster_ref: x\ninterval: 100ms\ngpus:\n  - {node: n, model: m, count: 1}\n",
		"gpu states exceed":    "cluster_ref: x\ngpus:\n  - {node: n, model: m, count: 2, allocated: 2, unhealthy: 1}\n",
		"gpu without count":    "cluster_ref: x\ngpus:\n  - {node: n, model: m}\n",
		"duplicate node":       "cluster_ref: x\ngpus:\n  - {node: n, model: m, count: 1}\n  - {node: n, model: m, count: 1}\n",
		"free above total":     "cluster_ref: x\nstorage:\n  - {storage_class: s, protocol: nfs, capacity_total_gb: 10, capacity_free_gb: 11}\n",
		"duplicate storage":    "cluster_ref: x\nstorage:\n  - {storage_class: s, protocol: nfs, capacity_total_gb: 10, capacity_free_gb: 1}\n  - {storage_class: S, protocol: nfs, capacity_total_gb: 10, capacity_free_gb: 1}\n",
		"network no bandwidth": "cluster_ref: x\nnetwork:\n  - {fabric: f, network_id: n}\n",
	}
	for name, y := range cases {
		if _, err := Parse([]byte(y)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestBuildGPUsHaveStableUniqueUUIDsAndStates(t *testing.T) {
	c := mustParse(t, sampleYAML)
	a, b := Build(c, nil), Build(c, nil)
	if len(a.GPUs) != 6 {
		t.Fatalf("want 6 cards, got %d", len(a.GPUs))
	}
	seen := map[string]bool{}
	counts := map[string]int{}
	for i, g := range a.GPUs {
		if !strings.HasPrefix(g.UUID, "GPU-") || seen[g.UUID] {
			t.Fatalf("bad or duplicate uuid %q", g.UUID)
		}
		seen[g.UUID] = true
		if g.UUID != b.GPUs[i].UUID {
			t.Fatalf("uuid not stable between builds: %s vs %s", g.UUID, b.GPUs[i].UUID)
		}
		counts[g.Status]++
	}
	if counts[inventory.GPUAllocated] != 1 || counts[inventory.GPUUnhealthy] != 1 || counts[inventory.GPUDraining] != 1 || counts[inventory.GPUIdle] != 3 {
		t.Fatalf("unexpected states: %v", counts)
	}
	other := mustParse(t, strings.Replace(sampleYAML, "cluster_ref: sim-a", "cluster_ref: sim-b", 1))
	if Build(other, nil).GPUs[0].UUID == a.GPUs[0].UUID {
		t.Fatal("different clusters must not share device uuids")
	}
}

func TestBuildIsFreshEveryRound(t *testing.T) {
	c := mustParse(t, sampleYAML)
	a := Build(c, nil)
	a.GPUs[0].Status = "tampered"
	a.Storage[0].CapacityFreeGB = -1
	b := Build(c, nil)
	if b.GPUs[0].Status == "tampered" || b.Storage[0].CapacityFreeGB != 800 {
		t.Fatal("a later build reused data from an earlier one")
	}
}

func TestOmitSendsNullNeverEmptyArray(t *testing.T) {
	c := mustParse(t, sampleYAML)
	for _, class := range []string{OmitStorage, OmitNetwork, OmitGPUs} {
		omit, err := ParseOmit(class)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(Build(c, omit))
		if err != nil {
			t.Fatal(err)
		}
		var generic map[string]json.RawMessage
		if err := json.Unmarshal(raw, &generic); err != nil {
			t.Fatal(err)
		}
		key := map[string]string{OmitStorage: "storage", OmitNetwork: "network", OmitGPUs: "gpus"}[class]
		if string(generic[key]) != "null" {
			t.Errorf("--omit %s: %s = %s, want null", class, key, generic[key])
		}
		for other, v := range generic {
			if other != key && other != "cluster_ref" && string(v) == "null" {
				t.Errorf("--omit %s also nulled %s", class, other)
			}
		}
	}
	// A section the YAML does not have is also null, not [].
	only := mustParse(t, "cluster_ref: x\nnetwork:\n  - {fabric: f, network_id: n, bandwidth_mbps: 10}\n")
	raw, _ := json.Marshal(Build(only, nil))
	if strings.Contains(string(raw), "[]") || !strings.Contains(string(raw), `"gpus":null`) || !strings.Contains(string(raw), `"storage":null`) {
		t.Errorf("absent sections must be null: %s", raw)
	}
}

func TestParseOmit(t *testing.T) {
	o, err := ParseOmit(" Storage, gpu ,")
	if err != nil || !o[OmitStorage] || !o[OmitGPUs] || o[OmitNetwork] {
		t.Fatalf("got %v %v", o, err)
	}
	if _, err := ParseOmit("disk"); err == nil {
		t.Fatal("unknown class must be rejected")
	}
	if o, err := ParseOmit(""); err != nil || len(o) != 0 {
		t.Fatalf("empty flag: %v %v", o, err)
	}
}

func TestPayloadHasNoObservedAtAndDecodesAsReport(t *testing.T) {
	c := mustParse(t, sampleYAML)
	raw, _ := json.Marshal(Build(c, nil))
	if strings.Contains(string(raw), "observed_at") {
		t.Fatalf("payload must not carry observed_at: %s", raw)
	}
	var r inventory.Report
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if !r.ObservedAt.IsZero() || r.ClusterRef != "sim-a" || len(r.GPUs) != 6 || len(r.Storage) != 1 || len(r.Network) != 1 {
		t.Fatalf("decoded report wrong: %+v", r)
	}
	if !r.Storage[0].Reachable || !r.Network[0].Healthy || r.GPUs[0].UUID == "" {
		t.Fatalf("decoded rows wrong: %+v", r)
	}
}

// fakeCompute decodes pushes like compute.HTTPAPI.inventory does (stamping the
// server clock) and applies them to an in-memory book.
type fakeCompute struct {
	mu     sync.Mutex
	book   *inventory.Memory
	auth   []string
	status int
}

func (f *fakeCompute) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	if f.status != 0 {
		http.Error(w, "nope", f.status)
		return
	}
	body, _ := io.ReadAll(r.Body)
	var rep inventory.Report
	if err := json.Unmarshal(body, &rep); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	if err := f.book.Apply(rep); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func TestPushAppliesAllThreeClassesWithToken(t *testing.T) {
	f := &fakeCompute{book: &inventory.Memory{}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := mustParse(t, sampleYAML)
	p := &Pusher{URL: srv.URL, Token: " secret "}
	if err := p.Push(context.Background(), c, nil); err != nil {
		t.Fatal(err)
	}
	snap, _ := f.book.Snapshot(context.Background())
	if len(snap.GPUs) != 6 || len(snap.Storage) != 1 || len(snap.Network) != 1 {
		t.Fatalf("snapshot gpus=%d storage=%d network=%d", len(snap.GPUs), len(snap.Storage), len(snap.Network))
	}
	if f.auth[0] != "Bearer secret" {
		t.Fatalf("authorization header = %q", f.auth[0])
	}
	if err := (&Pusher{URL: srv.URL}).Push(context.Background(), c, nil); err != nil {
		t.Fatal(err)
	}
	if f.auth[1] != "" {
		t.Fatalf("no token must send no Authorization header, got %q", f.auth[1])
	}
}

func TestPushReportsHTTPFailure(t *testing.T) {
	f := &fakeCompute{book: &inventory.Memory{}, status: http.StatusUnauthorized}
	srv := httptest.NewServer(f)
	defer srv.Close()
	err := (&Pusher{URL: srv.URL}).Push(context.Background(), mustParse(t, sampleYAML), nil)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("want a 401 error, got %v", err)
	}
}

func TestOmitStorageKeepsExistingTargetsButEmptyArrayDoesNot(t *testing.T) {
	f := &fakeCompute{book: &inventory.Memory{}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := mustParse(t, sampleYAML)
	p := &Pusher{URL: srv.URL}
	if err := p.Push(context.Background(), c, nil); err != nil {
		t.Fatal(err)
	}

	omit, _ := ParseOmit("storage")
	if err := p.Push(context.Background(), c, omit); err != nil {
		t.Fatal(err)
	}
	snap, _ := f.book.Snapshot(context.Background())
	if len(snap.Storage) != 1 || len(snap.GPUs) != 6 {
		t.Fatalf("--omit storage must leave storage alone: storage=%d gpus=%d", len(snap.Storage), len(snap.GPUs))
	}

	// What the simulator must never do: say "storage is now empty".
	empty := inventory.Report{ClusterRef: "sim-a", Storage: []inventory.StorageTarget{}}
	if err := f.book.Apply(empty); err != nil {
		t.Fatal(err)
	}
	snap, _ = f.book.Snapshot(context.Background())
	if len(snap.Storage) != 0 {
		t.Fatal("control case: an empty array should have wiped storage")
	}
}

func TestStaleAfterMaxAgeWhenSimulatorStops(t *testing.T) {
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	book := &inventory.Memory{Now: func() time.Time { return now }}
	f := &fakeCompute{book: book}
	srv := httptest.NewServer(f)
	defer srv.Close()
	if err := (&Pusher{URL: srv.URL}).Push(context.Background(), mustParse(t, sampleYAML), nil); err != nil {
		t.Fatal(err)
	}
	snap, _ := book.Snapshot(context.Background())
	// The server stamped its own clock on every row.
	for _, g := range snap.GPUs {
		if !g.ObservedAt.Equal(now) {
			t.Fatalf("observed_at = %s, want the receiver clock %s", g.ObservedAt, now)
		}
	}
	_, _, fresh := inventory.GPUCounts(snap.GPUs, "sim-a", "sim-A100", now.Add(30*time.Second), inventory.DefaultMaxAge)
	if !fresh {
		t.Fatal("30s after the last push the data must still be fresh")
	}
	_, _, fresh = inventory.GPUCounts(snap.GPUs, "sim-a", "sim-A100", now.Add(inventory.DefaultMaxAge+time.Second), inventory.DefaultMaxAge)
	if fresh {
		t.Fatal("after MaxAge without a push the data must be stale")
	}
}

func TestRunPushesEveryTickAndKeepsGoingAfterFailure(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		n := hits
		mu.Unlock()
		if n == 1 {
			http.Error(w, "boom", 500) // first push fails, the loop must carry on
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := mustParse(t, sampleYAML)
	c.Interval = 20 * time.Millisecond // bypasses Validate on purpose
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	var logs []string
	var lmu sync.Mutex
	Run(ctx, c, &Pusher{URL: srv.URL}, nil, func(f string, a ...any) {
		lmu.Lock()
		logs = append(logs, f)
		lmu.Unlock()
	})
	mu.Lock()
	defer mu.Unlock()
	if hits < 4 {
		t.Fatalf("expected several pushes, got %d", hits)
	}
	lmu.Lock()
	defer lmu.Unlock()
	if len(logs) == 0 || logs[0] != "push failed: %v" {
		t.Fatalf("the failed first push must be logged, logs=%v", logs)
	}
}

func TestOnlyOneSimulatorPerCluster(t *testing.T) {
	release, err := AcquireLock("lock-test-cluster")
	if err != nil {
		t.Skipf("cannot bind loopback port on this machine: %v", err)
	}
	if _, err := AcquireLock("lock-test-cluster"); err == nil {
		t.Fatal("a second simulator for the same cluster must be refused")
	}
	release()
	again, err := AcquireLock("lock-test-cluster")
	if err != nil {
		t.Fatalf("lock must be free after release: %v", err)
	}
	again()
}

func TestAccountingFieldsRoundTripAndStayOutWhenEmpty(t *testing.T) {
	c := mustParse(t, "cluster_ref: x\nstorage:\n  - {storage_class: s, protocol: nfs, capacity_total_gb: 1000, capacity_free_gb: 500, accounting: quota, overcommit_ratio: 1.5}\nnetwork:\n  - {fabric: f, network_id: n, bandwidth_mbps: 10}\n")
	raw, _ := json.Marshal(Build(c, nil))
	var r inventory.Report
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if r.Storage[0].Accounting != inventory.AccountingQuota || r.Storage[0].OvercommitRatio != 1.5 {
		t.Fatalf("storage accounting lost: %+v", r.Storage[0])
	}
	// An unset accounting is not sent at all, so a report never resets what the platform stored.
	if strings.Contains(string(raw), `"network":[{"fabric":"f","network_id":"n","bandwidth_mbps":10,"healthy":true,"accounting"`) {
		t.Fatalf("empty accounting must be omitted: %s", raw)
	}
	if r.Network[0].Accounting != "" || r.Network[0].OvercommitRatio != 0 {
		t.Fatalf("network accounting should be empty: %+v", r.Network[0])
	}
}

func TestParseRejectsBadAccounting(t *testing.T) {
	for name, y := range map[string]string{
		"unknown mode":    "cluster_ref: x\nstorage:\n  - {storage_class: s, protocol: nfs, capacity_total_gb: 10, capacity_free_gb: 1, accounting: weird}\n",
		"ratio above max": "cluster_ref: x\nnetwork:\n  - {fabric: f, network_id: n, bandwidth_mbps: 10, accounting: quota, overcommit_ratio: 99}\n",
		"negative ratio":  "cluster_ref: x\nstorage:\n  - {storage_class: s, protocol: nfs, capacity_total_gb: 10, capacity_free_gb: 1, overcommit_ratio: -1}\n",
	} {
		if _, err := Parse([]byte(y)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}
