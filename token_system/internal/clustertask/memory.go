package clustertask

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"
)

// Memory is the in-process task queue. It follows the same rules as SQLBook
// and is what the gateway tests drive.
type Memory struct {
	mu      sync.Mutex
	tasks   map[string]*Task
	agents  map[string]string // token hash -> cluster_ref
	byClus  map[string]string // cluster_ref -> token hash
	seen    map[string]time.Time
}

// NewMemory returns an empty queue with no enrolled agents.
func NewMemory() *Memory {
	return &Memory{
		tasks:  map[string]*Task{},
		agents: map[string]string{},
		byClus: map[string]string{},
		seen:   map[string]time.Time{},
	}
}

// Enroll registers one bearer token for a cluster, replacing any previous
// token for that cluster. The plaintext token is not stored.
func (m *Memory) Enroll(_ context.Context, cluster, token string) error {
	cluster, err := normCluster(cluster)
	if err != nil {
		return err
	}
	token, err = normToken(token)
	if err != nil {
		return err
	}
	hash := HashToken(token)
	m.mu.Lock()
	defer m.mu.Unlock()
	if other, ok := m.agents[hash]; ok && other != cluster {
		return ErrConflict
	}
	if prev, ok := m.byClus[cluster]; ok && prev != hash {
		delete(m.agents, prev)
	}
	m.agents[hash] = cluster
	m.byClus[cluster] = hash
	return nil
}

func (m *Memory) Authenticate(_ context.Context, token string) (string, error) {
	token, err := normToken(token)
	if err != nil {
		return "", ErrUnauthorized
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cluster, ok := m.agents[HashToken(token)]
	if !ok {
		return "", ErrUnauthorized
	}
	return cluster, nil
}

func (m *Memory) Heartbeat(_ context.Context, cluster string, now time.Time) error {
	cluster, err := normCluster(cluster)
	if err != nil {
		return ErrUnauthorized
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byClus[cluster]; !ok {
		return ErrUnauthorized
	}
	m.seen[cluster] = normNow(now)
	return nil
}

// LastSeen is the last heartbeat time for tests.
func (m *Memory) LastSeen(cluster string) time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seen[cluster]
}

func (m *Memory) Enqueue(_ context.Context, in EnqueueRequest) (Task, error) {
	prepared, err := prepareEnqueue(in)
	if err != nil {
		return Task{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.tasks[prepared.TaskID]; ok {
		if cur.ClusterRef != prepared.ClusterRef || cur.Kind != prepared.Kind || string(cur.Params) != string(prepared.Params) {
			return Task{}, ErrConflict
		}
		return cur.clone(), nil
	}
	stored := prepared.clone()
	m.tasks[prepared.TaskID] = &stored
	return stored.clone(), nil
}

func (m *Memory) Claim(_ context.Context, in ClaimRequest) (Task, bool, error) {
	cluster, err := normCluster(in.Cluster)
	if err != nil {
		return Task{}, false, err
	}
	owner, err := normOwner(in.Owner)
	if err != nil {
		return Task{}, false, err
	}
	now := normNow(in.Now)
	var id string
	if in.TaskID != "" {
		id, err = normTaskID(in.TaskID)
		if err != nil {
			return Task{}, false, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(now)
	if id != "" {
		cur := m.tasks[id]
		if cur == nil || cur.ClusterRef != cluster {
			return Task{}, false, ErrNotFound
		}
		if terminal(cur.Status) {
			return cur.clone(), true, nil
		}
		if cur.Status == StatusClaimed && cur.LeaseUntil.After(now) {
			if cur.LeaseOwner != owner {
				return Task{}, false, ErrLeaseHeld
			}
			return cur.clone(), false, nil
		}
		m.claimLocked(cur, owner, now)
		return cur.clone(), false, nil
	}
	if cur := m.ownLeaseLocked(cluster, owner, now); cur != nil {
		return cur.clone(), false, nil
	}
	cur := m.oldestPendingLocked(cluster, now)
	if cur == nil {
		return Task{}, false, ErrEmpty
	}
	m.claimLocked(cur, owner, now)
	return cur.clone(), false, nil
}

func (m *Memory) Finish(_ context.Context, in FinishRequest) (Task, bool, error) {
	cluster, err := normCluster(in.Cluster)
	if err != nil {
		return Task{}, false, err
	}
	owner, err := normOwner(in.Owner)
	if err != nil {
		return Task{}, false, err
	}
	id, err := normTaskID(in.TaskID)
	if err != nil {
		return Task{}, false, err
	}
	if in.Status != StatusSucceeded && in.Status != StatusFailed {
		return Task{}, false, ErrBadTask
	}
	errText := ""
	outputs := "{}"
	if in.Status == StatusFailed {
		errText = clip(strings.TrimSpace(in.Error), maxErrorBytes)
		if errText == "" {
			return Task{}, false, ErrBadTask
		}
	} else {
		if strings.TrimSpace(in.Error) != "" {
			return Task{}, false, ErrBadTask
		}
		outputs, err = canonObject(in.Outputs)
		if err != nil {
			return Task{}, false, err
		}
	}
	now := normNow(in.Now)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(now)
	cur := m.tasks[id]
	if cur == nil || cur.ClusterRef != cluster {
		return Task{}, false, ErrNotFound
	}
	if terminal(cur.Status) {
		if sameResult(*cur, in.Status, outputs, errText) {
			return cur.clone(), true, nil
		}
		return Task{}, false, ErrClosed
	}
	if cur.Status != StatusClaimed || cur.LeaseOwner != owner {
		return Task{}, false, ErrNotClaimed
	}
	cur.Status = in.Status
	cur.Error = errText
	cur.FinishedAt = now
	cur.LeaseOwner = ""
	cur.LeaseUntil = time.Time{}
	if in.Status == StatusSucceeded {
		cur.Result = json.RawMessage(outputs)
	}
	return cur.clone(), false, nil
}

func (m *Memory) expireLocked(now time.Time) {
	for _, t := range m.tasks {
		if terminal(t.Status) {
			continue
		}
		if !t.DeadlineAt.After(now) {
			t.Status = StatusTimedOut
			t.Error = "deadline exceeded"
			t.FinishedAt = now
			t.LeaseOwner = ""
			t.LeaseUntil = time.Time{}
			continue
		}
		if t.Status == StatusClaimed && !t.LeaseUntil.After(now) {
			t.Status = StatusPending
			t.LeaseOwner = ""
			t.LeaseUntil = time.Time{}
		}
	}
}

func (m *Memory) claimLocked(t *Task, owner string, now time.Time) {
	t.Status = StatusClaimed
	t.LeaseOwner = owner
	t.LeaseUntil = now.Add(time.Duration(t.LeaseSec) * time.Second)
	t.Attempt++
}

func (m *Memory) ownLeaseLocked(cluster, owner string, now time.Time) *Task {
	var found *Task
	for _, t := range m.tasks {
		if t.ClusterRef != cluster || t.Status != StatusClaimed || t.LeaseOwner != owner || !t.LeaseUntil.After(now) {
			continue
		}
		if found == nil || t.CreatedAt.Before(found.CreatedAt) || (t.CreatedAt.Equal(found.CreatedAt) && t.TaskID < found.TaskID) {
			found = t
		}
	}
	return found
}

func (m *Memory) oldestPendingLocked(cluster string, now time.Time) *Task {
	var ids []string
	for id, t := range m.tasks {
		if t.ClusterRef == cluster && t.Status == StatusPending && t.DeadlineAt.After(now) {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := m.tasks[ids[i]], m.tasks[ids[j]]
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.TaskID < b.TaskID
	})
	if len(ids) == 0 {
		return nil
	}
	return m.tasks[ids[0]]
}
