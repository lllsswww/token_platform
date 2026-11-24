package collector

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"token_system/internal/inventory"
)

func storageID() StorageIdentity {
	return StorageIdentity{
		StorageClass: "vast-nfs",
		Protocol:     "nfs",
		Fabric:       "ib",
		NetworkID:    "ib-default",
		Endpoint:     "10.8.0.10",
	}
}

func TestRecordedQuotaAndPortRate(t *testing.T) {
	clusters := mustList(t, "vast_cluster.json")
	quotas := mustList(t, "vast_quotas.json")
	if len(clusters) != 1 || len(quotas) != 1 {
		t.Fatalf("clusters %d quotas %d", len(clusters), len(quotas))
	}
	storage, err := MapStorage(clusters[0], quotas, storageID())
	if err != nil {
		t.Fatal(err)
	}
	if storage.StorageClass != "vast-nfs" || storage.Protocol != "nfs" || storage.Fabric != "ib" || storage.NetworkID != "ib-default" {
		t.Fatalf("identity %+v", storage)
	}
	if storage.Endpoint != "10.8.0.10" || !storage.Reachable || !storage.Encrypted || storage.Replication != 1 {
		t.Fatalf("target %+v", storage)
	}
	// 100 TiB usable, 40 TiB in use. The directory hard_limit (10 TiB) is not the pool.
	if storage.CapacityTotalGB != 100*1024 || storage.CapacityFreeGB != 60*1024 {
		t.Fatalf("capacity total=%d free=%d", storage.CapacityTotalGB, storage.CapacityFreeGB)
	}
	if storage.Accounting != inventory.AccountingQuota || storage.OvercommitRatio != 0 || storage.ThroughputMbps != 0 {
		t.Fatalf("accounting %+v", storage)
	}

	network, err := MapNetwork(mustRead(t, "ufm_telemetry.json"), "ib", "ib-default")
	if err != nil {
		t.Fatal(err)
	}
	// EDR 4x is 100000 Mbps. The live MBInRate (12.5) is not the sellable bandwidth,
	// and the switch end of the same cable is not a second target.
	if network.Fabric != "ib" || network.NetworkID != "ib-default" || network.BandwidthMbps != 100000 || !network.Healthy {
		t.Fatalf("%+v", network)
	}
	if network.Accounting != inventory.AccountingQuota || network.OvercommitRatio != 0 {
		t.Fatalf("accounting %+v", network)
	}

	body, err := MarshalReport("cluster-a", nil, []Storage{storage}, []Network{network})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "[]") || strings.Contains(string(body), "observed_at") || strings.Contains(string(body), `"gpus"`) {
		t.Fatalf("body %s", body)
	}
	var report inventory.Report
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Storage) != 1 || len(report.Network) != 1 || report.GPUs != nil {
		t.Fatalf("storage=%d network=%d gpus=%v", len(report.Storage), len(report.Network), report.GPUs)
	}
	if report.Storage[0].CapacityTotalGB != storage.CapacityTotalGB || report.Network[0].BandwidthMbps != 100000 {
		t.Fatalf("decoded %+v %+v", report.Storage[0], report.Network[0])
	}
}

func TestMissingFieldsOmitTheClass(t *testing.T) {
	clusters := mustList(t, "vast_cluster.json")
	quotas := mustList(t, "vast_quotas.json")
	var broken map[string]any
	if err := json.Unmarshal(quotas[0], &broken); err != nil {
		t.Fatal(err)
	}
	delete(broken, "hard_limit")
	raw, err := json.Marshal(broken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MapStorage(clusters[0], []json.RawMessage{raw}, storageID()); err == nil || !strings.Contains(err.Error(), "hard_limit") {
		t.Fatalf("err %v", err)
	}
	if _, err := MapStorage(clusters[0], quotas, StorageIdentity{StorageClass: "vast-nfs", Protocol: "nfs"}); err == nil {
		t.Fatal("empty fabric must not become a target")
	}

	var doc map[string]any
	if err := json.Unmarshal(mustRead(t, "ufm_telemetry.json"), &doc); err != nil {
		t.Fatal(err)
	}
	data := doc["data"].(map[string]any)
	sample := data["2021-12-01 19:12:36"].(map[string]any)
	ports := sample["Port"].(map[string]any)
	host := ports["ec0d9a03007d7f0a_1"].(map[string]any)
	stats := host["statistics"].(map[string]any)
	delete(stats, "Infiniband_MBInRate")
	stripped, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MapNetwork(stripped, "ib", "ib-default"); err == nil || !strings.Contains(err.Error(), "Infiniband_MBInRate") {
		t.Fatalf("err %v", err)
	}

	src := fake{
		snap: Snapshot{Cards: []Card{{
			UUID: "GPU-1", ModelName: "NVIDIA A100-SXM4-80GB", Hostname: "n1", MemoryMiB: 81920, UtilKnown: true,
		}}},
		nodes:      []Node{{Name: "n1", Ready: true}},
		storageErr: io.ErrUnexpectedEOF,
		networkErr: io.ErrUnexpectedEOF,
	}
	body, round, err := Collect(context.Background(), "cluster-a", nil, src)
	if err != nil || !round.Post() || round.GPUs != 1 || round.Storage != 0 || round.Network != 0 {
		t.Fatalf("post=%v round=%+v err=%v", round.Post(), round, err)
	}
	if strings.Contains(string(body), "[]") || strings.Contains(string(body), `"storage"`) || strings.Contains(string(body), `"network"`) {
		t.Fatalf("failed classes were pushed: %s", body)
	}
}

func TestQueryFailureOmitsThatClassOnly(t *testing.T) {
	src := fake{
		snapErr: io.ErrUnexpectedEOF,
		storage: []Storage{{
			StorageClass: "vast-nfs", Protocol: "nfs", Fabric: "ib", NetworkID: "ib-default",
			Endpoint: "10.8.0.10", CapacityTotalGB: 10, CapacityFreeGB: 4, Reachable: true,
			Replication: 1, Accounting: inventory.AccountingQuota,
		}},
	}
	body, round, err := Collect(context.Background(), "cluster-a", nil, src)
	if err != nil || !round.Post() || round.GPUs != 0 || round.Storage != 1 || round.Network != 0 || round.GPUErr == nil {
		t.Fatalf("post=%v round=%+v err=%v", round.Post(), round, err)
	}
	if strings.Contains(string(body), "[]") || strings.Contains(string(body), `"gpus"`) || strings.Contains(string(body), `"network"`) {
		t.Fatalf("body %s", body)
	}
	if !strings.Contains(string(body), `"storage"`) {
		t.Fatalf("storage missing: %s", body)
	}
}

func TestEmptyQuotaListStillReportsClusterCapacity(t *testing.T) {
	clusters := mustList(t, "vast_cluster.json")
	got, err := MapStorage(clusters[0], []json.RawMessage{}, storageID())
	if err != nil {
		t.Fatal(err)
	}
	if got.CapacityTotalGB != 100*1024 {
		t.Fatalf("%+v", got)
	}
	if _, err := MapStorage(clusters[0], nil, storageID()); err == nil {
		t.Fatal("a missing quota read must not look like an empty list")
	}
}

func TestUsableCapacityFallback(t *testing.T) {
	raw := []byte(`{"state":"ONLINE","usable_capacity_bytes":107374182400,"free_usable_capacity":42949672960}`)
	got, err := MapStorage(raw, []json.RawMessage{}, storageID())
	if err != nil {
		t.Fatal(err)
	}
	if got.CapacityTotalGB != 100 || got.CapacityFreeGB != 40 || !got.Reachable || got.Encrypted {
		t.Fatalf("%+v", got)
	}
	offline := []byte(`{"state":"OFFLINE","usable_capacity_bytes":107374182400,"free_usable_capacity":42949672960}`)
	got, err = MapStorage(offline, []json.RawMessage{}, storageID())
	if err != nil || got.Reachable {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestDownLinkStaysOneUnhealthyTarget(t *testing.T) {
	body := []byte(`{
	  "data": {"2021-12-01 19:12:36": {"Port": {
	    "h1": {"statistics": {"Infiniband_MBInRate": 0}}
	  }}},
	  "members": [{
	    "name": "h1", "description": "Computer IB Port",
	    "physical_state": "Polling", "logical_state": "Down",
	    "enabled_speed": ["EDR"], "enabled_width": ["4x"]
	  }]
	}`)
	got, err := MapNetwork(body, "ib", "ib-default")
	if err != nil {
		t.Fatal(err)
	}
	if got.Healthy || got.BandwidthMbps != 100000 {
		t.Fatalf("%+v", got)
	}
}

func TestCableCountedOnceWhenNoHostLabel(t *testing.T) {
	body := []byte(`{
	  "data": {"2021-12-01 19:12:36": {"Port": {
	    "a_1": {"statistics": {"Infiniband_MBInRate": 1}},
	    "b_2": {"statistics": {"Infiniband_MBInRate": 1}}
	  }}},
	  "members": [
	    {"name": "a_1", "description": "port", "physical_state": "Link Up", "logical_state": "Active", "active_speed": "HDR", "active_width": "4x", "peer": "b_2"},
	    {"name": "b_2", "description": "port", "physical_state": "Link Up", "logical_state": "Active", "active_speed": "HDR", "active_width": "4x", "peer": "a_1"}
	  ]
	}`)
	got, err := MapNetwork(body, "ib", "ib-default")
	if err != nil {
		t.Fatal(err)
	}
	if got.BandwidthMbps != 200000 || !got.Healthy {
		t.Fatalf("cable counted twice: %+v", got)
	}
}

func TestProtocolVIPPrefersProtocolsRole(t *testing.T) {
	pools := []json.RawMessage{
		json.RawMessage(`{"role":"MANAGEMENT","ip_ranges":[["192.0.2.1","192.0.2.1"]]}`),
		json.RawMessage(`{"role":"PROTOCOLS","ip_ranges":[{"start_ip":"10.8.0.10","end_ip":"10.8.0.20"}]}`),
	}
	ip, err := ProtocolVIP(pools)
	if err != nil || ip != "10.8.0.10" {
		t.Fatalf("%s %v", ip, err)
	}
}

func TestVASTAndUFMReadsAreGETOnly(t *testing.T) {
	var vastPaths []string
	vast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method", 405)
			return
		}
		if r.Header.Get("Authorization") != "Basic "+basic("collector", "secret") {
			http.Error(w, "auth", 401)
			return
		}
		vastPaths = append(vastPaths, r.URL.Path)
		switch r.URL.Path {
		case "/api/clusters/":
			http.ServeFile(w, r, filepath.Join("testdata", "vast_cluster.json"))
		case "/api/quotas/":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"count":1,"next":null,"results":` + string(mustRead(t, "vast_quotas.json")) + `}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer vast.Close()
	client := &VAST{
		api:      apiClient{BaseURL: vast.URL, Username: "collector", Password: "secret", Client: vast.Client()},
		identity: storageID(),
	}
	got, err := client.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.CapacityTotalGB != 100*1024 || strings.Join(vastPaths, ",") != "/api/clusters/,/api/quotas/" {
		t.Fatalf("paths %v target %+v", vastPaths, got)
	}

	var ufmMethod, ufmQuery string
	ufm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ufmMethod = r.Method
		ufmQuery = r.URL.RawQuery
		if r.URL.Path != "/ufmRest/telemetry" || strings.Contains(r.URL.Path, "pkey") {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer ufm-token" {
			http.Error(w, "auth", 401)
			return
		}
		http.ServeFile(w, r, filepath.Join("testdata", "ufm_telemetry.json"))
	}))
	defer ufm.Close()
	net, err := (&UFM{
		api:       apiClient{BaseURL: ufm.URL, Token: "ufm-token", Client: ufm.Client()},
		fabric:    "ib",
		networkID: "ib-default",
	}).Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ufmMethod != http.MethodGet || net.BandwidthMbps != 100000 {
		t.Fatalf("method %s query %s net %+v", ufmMethod, ufmQuery, net)
	}
	if !strings.Contains(ufmQuery, "type=history") || !strings.Contains(ufmQuery, "Infiniband_MBInRate") {
		t.Fatalf("query %s", ufmQuery)
	}
}

func TestVASTFailureDoesNotCallAWriter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method %s", r.Method)
		}
		http.Error(w, "down", 503)
	}))
	defer srv.Close()
	_, err := (&VAST{
		api:      apiClient{BaseURL: srv.URL, Token: "t", Client: srv.Client()},
		identity: storageID(),
	}).Read(context.Background())
	if err == nil || !strings.Contains(err.Error(), "status 503") {
		t.Fatalf("err %v", err)
	}
}

func TestListNextMustStayOnTheSameHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":1}],"next":"http://evil.example/api/quotas/?page=2"}`))
	}))
	defer srv.Close()
	_, err := (&VAST{api: apiClient{BaseURL: srv.URL, Token: "t", Client: srv.Client()}}).list(context.Background(), "/api/quotas/")
	if err == nil || !strings.Contains(err.Error(), "leaves") {
		t.Fatalf("err %v", err)
	}
}

func TestVASTConfigIsOptional(t *testing.T) {
	c, err := Load(filepath.Join("..", "..", "configs", "collector.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if c.VAST != nil || c.UFM != nil {
		t.Fatalf("example turned a backend on: %+v %+v", c.VAST, c.UFM)
	}
	good := `
cluster_ref: x
prometheus_url: http://prom
vast:
  url: https://vms.example
  token: t
  storage_class: vast-nfs
  fabric: ib
  network_id: ib-default
  endpoint: 10.8.0.10
ufm:
  url: https://ufm.example
  username: admin
  password: secret
  fabric: ib
  network_id: ib-default
`
	cfg, err := Parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.VAST == nil || cfg.VAST.Protocol != "nfs" || cfg.UFM == nil || cfg.UFM.Password != "secret" {
		t.Fatalf("%+v %+v", cfg.VAST, cfg.UFM)
	}
	if _, err := Parse([]byte("cluster_ref: x\nprometheus_url: http://prom\nvast: {url: https://vms.example}\n")); err == nil {
		t.Fatal("incomplete vast block must fail")
	}
	if _, err := Parse([]byte("cluster_ref: x\nprometheus_url: http://prom\nvast:\n  url: https://vms.example\n  token: t\n  storage_class: s\n  fabric: ib\n  network_id: n\n  nope: 1\n")); err == nil {
		t.Fatal("unknown vast key must fail")
	}
}

func TestRunPushesStorageWhenGPUsFail(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.WriteHeader(200)
	}))
	defer srv.Close()
	cfg := Config{ClusterRef: "c", URL: srv.URL, Interval: time.Hour, PrometheusURL: "http://prom"}
	src := fake{
		snapErr: io.ErrUnexpectedEOF,
		storage: []Storage{{
			StorageClass: "vast-nfs", Protocol: "nfs", Fabric: "ib", NetworkID: "ib-default",
			Endpoint: "10.8.0.10", CapacityTotalGB: 10, CapacityFreeGB: 4, Replication: 1,
			Reachable: true, Accounting: inventory.AccountingQuota,
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	Run(ctx, cfg, src, "t", func(string, ...any) {})
	if !strings.Contains(body, `"storage"`) || strings.Contains(body, "[]") || strings.Contains(body, `"gpus"`) {
		t.Fatalf("body %s", body)
	}
}

func mustList(t *testing.T, name string) []json.RawMessage {
	t.Helper()
	items, next, err := decodeList(mustRead(t, name))
	if err != nil || next != "" {
		t.Fatalf("%s: %v next %q", name, err, next)
	}
	return items
}

func basic(user, password string) string {
	return base64.StdEncoding.EncodeToString([]byte(user + ":" + password))
}
