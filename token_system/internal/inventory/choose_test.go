package inventory

import (
	"context"
	"testing"
	"time"
)

func TestSellableKeepsWatermark(t *testing.T) {
	if got := Sellable(100, 0, WatermarkOf(100, 10)); got != 90 {
		t.Fatalf("sellable=%d", got)
	}
	now := time.Date(2026, 10, 18, 0, 0, 0, 0, time.UTC)
	targets := []StorageTarget{{
		ID: 1, ClusterRef: "c1", StorageClass: "fast", Protocol: "nvmeof", Fabric: "roce",
		NetworkID: "vlan-20", Endpoint: "10.0.0.8:4420", CapacityFreeGB: 100, Reachable: true, ObservedAt: now,
	}}
	q := Query{ClusterRef: "c1", StorageClass: "fast", Fabric: "roce", Need: 95, Now: now, MaxAge: time.Minute, WatermarkPct: 10}
	nets := []NetworkTarget{{ClusterRef: "c1", Fabric: "roce", NetworkID: "vlan-20", Healthy: true, ObservedAt: now}}
	if _, err := ChooseStorage(targets, nil, nil, q); err == nil {
		t.Fatal("storage on roce/vlan-20 needs a fresh healthy network")
	}
	if _, err := ChooseStorage(targets, nets, nil, q); err == nil {
		t.Fatal("95GB must not fit into 90GB sellable")
	}
	q.Need = 90
	got, err := ChooseStorage(targets, nets, nil, q)
	if err != nil || got.Endpoint != "10.0.0.8:4420" {
		t.Fatalf("pick %+v %v", got, err)
	}
	nets[0].ObservedAt = now.Add(-2 * time.Minute)
	if _, err := ChooseStorage(targets, nets, nil, q); err == nil {
		t.Fatal("stale storage network must not be sold")
	}
}

func TestGPUCountMarksStalePool(t *testing.T) {
	now := time.Date(2026, 10, 18, 1, 0, 0, 0, time.UTC)
	devices := []GPUDevice{
		{ClusterRef: "c1", Model: "A100", Status: "healthy", ObservedAt: now.Add(-2 * time.Minute)},
		{ClusterRef: "c1", Model: "A100", Status: "idle", ObservedAt: now.Add(-2 * time.Minute)},
		{ClusterRef: "c1", Model: "H100", Status: "unhealthy", ObservedAt: now},
	}
	healthy, seen, fresh := GPUCounts(devices, "c1", "A100", now, time.Minute)
	if !seen || fresh || healthy != 2 {
		t.Fatalf("healthy=%d seen=%v fresh=%v", healthy, seen, fresh)
	}
	healthy, seen, fresh = GPUCounts(devices, "c1", "H100", now, time.Minute)
	if !seen || !fresh || healthy != 0 {
		t.Fatalf("h100 healthy=%d seen=%v fresh=%v", healthy, seen, fresh)
	}
}

func TestMemoryReserveAndRelease(t *testing.T) {
	now := time.Now()
	m := &Memory{WatermarkPct: -1, MaxAge: time.Hour, Now: func() time.Time { return now }}
	m.WatermarkPct = 0
	if err := m.Apply(Report{
		ClusterRef: "local",
		ObservedAt: now,
		Network:    []NetworkTarget{{Fabric: "ethernet", NetworkID: "vlan-1", BandwidthMbps: 2000, Healthy: true}},
		Storage:    []StorageTarget{{StorageClass: "ceph", Protocol: "rbd", Fabric: "ethernet", NetworkID: "vlan-1", Endpoint: "mon:6789", CapacityFreeGB: 500, Reachable: true}},
		GPUs:       []GPUDevice{{UUID: "GPU-1", Model: "sim-A100", Status: "idle", MemoryGB: 80}},
	}); err != nil {
		t.Fatal(err)
	}
	net, err := m.ReserveNetwork(context.Background(), Query{Holder: "net-1", ClusterRef: "local", Fabric: "ethernet", Need: 1000})
	if err != nil || net.BandwidthMbps != 2000 {
		t.Fatalf("net %+v %v", net, err)
	}
	st, err := m.ReserveStorage(context.Background(), Query{Holder: "st-1", ClusterRef: "local", Need: 100})
	if err != nil || st.Endpoint != "mon:6789" {
		t.Fatalf("storage %+v %v", st, err)
	}
	if _, err := m.ReserveNetwork(context.Background(), Query{Holder: "net-2", ClusterRef: "local", Need: 1500}); err == nil {
		t.Fatal("second 1500Mbps must exceed the remaining 1000Mbps")
	}
	if err := m.Release(context.Background(), "net-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReserveNetwork(context.Background(), Query{Holder: "net-3", ClusterRef: "local", Need: 1500}); err != nil {
		t.Fatal(err)
	}
	healthy, seen, fresh := GPUCounts(m.GPUs, "local", "sim-A100", now, time.Hour)
	if !seen || !fresh || healthy != 1 {
		t.Fatalf("gpu healthy=%d seen=%v fresh=%v", healthy, seen, fresh)
	}
}

func TestPartialReportKeepsOtherKinds(t *testing.T) {
	now := time.Now()
	m := &Memory{Now: func() time.Time { return now }}
	if err := m.Apply(Report{
		ClusterRef: " c1 ",
		ObservedAt: now,
		Storage:    []StorageTarget{{StorageClass: "ceph", Protocol: "rbd", Endpoint: "a", CapacityFreeGB: 10, Reachable: true}},
		Network:    []NetworkTarget{{Fabric: "ethernet", NetworkID: "v1", BandwidthMbps: 100, Healthy: true}},
		GPUs:       []GPUDevice{{UUID: "g1", Model: "A100", Status: "idle"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(Report{
		ClusterRef: "c1",
		ObservedAt: now,
		Storage:    []StorageTarget{{StorageClass: "ceph", Protocol: "rbd", Endpoint: "b", CapacityFreeGB: 20, Reachable: true}},
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := m.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Storage) != 1 || snap.Storage[0].Endpoint != "b" || len(snap.Network) != 1 || len(snap.GPUs) != 1 {
		t.Fatalf("partial apply %+v", snap)
	}
	if err := m.Apply(Report{ClusterRef: "c1", ObservedAt: now, Network: []NetworkTarget{}}); err != nil {
		t.Fatal(err)
	}
	snap, err = m.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Network) != 0 || len(snap.GPUs) != 1 || len(snap.Storage) != 1 {
		t.Fatalf("explicit clear %+v", snap)
	}
	if _, err := m.ReserveStorage(context.Background(), Query{Holder: " ", Need: 1}); err == nil {
		t.Fatal("empty holder")
	}
}
