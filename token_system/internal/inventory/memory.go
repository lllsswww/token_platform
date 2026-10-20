package inventory

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Memory is an in-process book for tests and for a collector that has not
// opened MySQL. Production provisioning uses DB.
type Memory struct {
	mu           sync.Mutex
	NextID       int64
	Storage      []StorageTarget
	Network      []NetworkTarget
	GPUs         []GPUDevice
	Holds        []Hold
	WatermarkPct int
	MaxAge       time.Duration
	Now          func() time.Time
	FailRelease  bool
}

func (m *Memory) now() time.Time {
	if m != nil && m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Memory) query(q Query) Query {
	if q.Now.IsZero() {
		q.Now = m.now()
	}
	if q.MaxAge == 0 {
		q.MaxAge = m.MaxAge
	}
	if q.WatermarkPct == 0 {
		q.WatermarkPct = m.WatermarkPct
	}
	q.Holder = strings.TrimSpace(q.Holder)
	q.ClusterRef = strings.TrimSpace(q.ClusterRef)
	return q
}

func (m *Memory) ReserveStorage(_ context.Context, q Query) (StorageTarget, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q = m.query(q)
	if err := holdAvailable(m.Holds, q.Holder, KindStorage); err != nil {
		return StorageTarget{}, err
	}
	target, err := ChooseStorage(m.Storage, m.Network, m.Holds, q)
	if err != nil {
		return StorageTarget{}, err
	}
	m.Holds = append(m.Holds, Hold{Holder: q.Holder, Kind: KindStorage, TargetID: target.ID, Amount: q.Need})
	return target, nil
}

func (m *Memory) ReserveNetwork(_ context.Context, q Query) (NetworkTarget, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q = m.query(q)
	if err := holdAvailable(m.Holds, q.Holder, KindNetwork); err != nil {
		return NetworkTarget{}, err
	}
	target, err := ChooseNetwork(m.Network, m.Holds, q)
	if err != nil {
		return NetworkTarget{}, err
	}
	m.Holds = append(m.Holds, Hold{Holder: q.Holder, Kind: KindNetwork, TargetID: target.ID, Amount: q.Need})
	return target, nil
}

func (m *Memory) Release(_ context.Context, holder string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FailRelease {
		return ErrNoCapacity
	}
	kept := m.Holds[:0]
	for _, h := range m.Holds {
		if h.Holder == holder {
			continue
		}
		kept = append(kept, h)
	}
	m.Holds = kept
	return nil
}

func (m *Memory) Snapshot(_ context.Context) (Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Snapshot{Storage: append([]StorageTarget(nil), m.Storage...), Network: append([]NetworkTarget(nil), m.Network...), GPUs: append([]GPUDevice(nil), m.GPUs...)}, nil
}

func (m *Memory) Apply(report Report) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	report.ClusterRef = strings.TrimSpace(report.ClusterRef)
	if report.ClusterRef == "" {
		return ErrEmptyCluster
	}
	at := report.ObservedAt
	if at.IsZero() {
		at = m.now()
	}
	if report.Storage != nil {
		m.Storage = replaceStorage(m.Storage, report.ClusterRef, report.Storage, at, &m.NextID)
	}
	if report.Network != nil {
		m.Network = replaceNetwork(m.Network, report.ClusterRef, report.Network, at, &m.NextID)
	}
	if report.GPUs != nil {
		m.GPUs = replaceGPU(m.GPUs, report.ClusterRef, report.GPUs, at, &m.NextID)
	}
	return nil
}

func holdAvailable(holds []Hold, holder, kind string) error {
	holder = strings.TrimSpace(holder)
	if holder == "" {
		return fmt.Errorf("%w: holder", ErrEmptyCluster)
	}
	for _, h := range holds {
		if h.Holder == holder && h.Kind == kind {
			return fmt.Errorf("inventory hold already exists for %s", holder)
		}
	}
	return nil
}

func replaceStorage(cur []StorageTarget, cluster string, in []StorageTarget, at time.Time, next *int64) []StorageTarget {
	out := make([]StorageTarget, 0, len(cur))
	for _, row := range cur {
		if row.ClusterRef != cluster {
			out = append(out, row)
		}
	}
	for _, row := range in {
		row.ClusterRef = cluster
		if row.ObservedAt.IsZero() {
			row.ObservedAt = at
		}
		if row.ID == 0 {
			*next++
			row.ID = *next
		}
		out = append(out, row)
	}
	return out
}

func replaceNetwork(cur []NetworkTarget, cluster string, in []NetworkTarget, at time.Time, next *int64) []NetworkTarget {
	out := make([]NetworkTarget, 0, len(cur))
	for _, row := range cur {
		if row.ClusterRef != cluster {
			out = append(out, row)
		}
	}
	for _, row := range in {
		row.ClusterRef = cluster
		if row.ObservedAt.IsZero() {
			row.ObservedAt = at
		}
		if row.ID == 0 {
			*next++
			row.ID = *next
		}
		out = append(out, row)
	}
	return out
}

func replaceGPU(cur []GPUDevice, cluster string, in []GPUDevice, at time.Time, next *int64) []GPUDevice {
	out := make([]GPUDevice, 0, len(cur))
	for _, row := range cur {
		if row.ClusterRef != cluster {
			out = append(out, row)
		}
	}
	for _, row := range in {
		row.ClusterRef = cluster
		row.Status = NormalizeGPUStatus(row.Status)
		if row.ObservedAt.IsZero() {
			row.ObservedAt = at
		}
		if row.ID == 0 {
			*next++
			row.ID = *next
		}
		out = append(out, row)
	}
	return out
}
