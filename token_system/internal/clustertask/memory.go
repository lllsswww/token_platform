package clustertask

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Memory is the in-process task queue. It follows the same rules as SQLBook
// and is what the gateway tests drive.
type Memory struct {
	mu     sync.Mutex
	tasks  map[string]*Task
	agents map[string]string // token hash -> cluster_ref
	byClus map[string]string // cluster_ref -> token hash
	seen   map[string]time.Time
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
	if _, _, err := kindClause(in.Kinds); err != nil {
		return Task{}, false, err
	}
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
	if cur := m.ownLeaseLocked(cluster, owner, now, in.Kinds); cur != nil {
		return cur.clone(), false, nil
	}
	cur := m.oldestPendingLocked(cluster, now, in.Kinds)
	if cur == nil {
		return Task{}, false, ErrEmpty
	}
	m.claimLocked(cur, owner, now)
	return cur.clone(), false, nil
}

func (m *Memory) Get(_ context.Context, taskID string) (Task, error) {
	id, err := normTaskID(taskID)
	if err != nil {
		return Task{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(time.Now())
	cur := m.tasks[id]
	if cur == nil {
		return Task{}, ErrNotFound
	}
	return cur.clone(), nil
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
		if in.Status == StatusSucceeded && releaseDeletionAccepted(*cur) {
			noteReleaseDeletion(cur, outputs, now)
			return cur.clone(), false, nil
		}
		switch lateOutcome(*cur, m.releaseOf(cur)) {
		case "adopt":
			rel := m.releaseOf(cur)
			cancelPendingRelease(rel, now)
			cur.Status = StatusSucceeded
			cur.Result = json.RawMessage(outputs)
			cur.Error = ""
			cur.FinishedAt = now
			cur.LeaseOwner = ""
			cur.LeaseUntil = time.Time{}
			return cur.clone(), false, nil
		case "park":
			replay := parkLateSuccess(cur, outputs, now)
			return cur.clone(), replay, nil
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

func (m *Memory) releaseOf(provision *Task) *Task {
	id := InstanceIDOf(provision.Params)
	if id == "" {
		return nil
	}
	return m.tasks[ReleaseTaskID(id)]
}

func (m *Memory) ReleaseIfAbandoned(_ context.Context, provisionID string, rel EnqueueRequest) (Task, error) {
	prepared, err := prepareEnqueue(rel)
	if err != nil {
		return Task{}, err
	}
	id, err := normTaskID(provisionID)
	if err != nil {
		return Task{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(prepared.CreatedAt)
	prov := m.tasks[id]
	if prov == nil {
		return Task{}, ErrNotFound
	}
	if prov.Status == StatusSucceeded {
		return Task{}, ErrAdopted
	}
	if prov.Status == StatusPending || prov.Status == StatusClaimed {
		return Task{}, ErrNotReady
	}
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

func (m *Memory) AdoptParked(_ context.Context, taskID string, now time.Time) (Task, error) {
	id, err := normTaskID(taskID)
	if err != nil {
		return Task{}, err
	}
	now = normNow(now)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(now)
	cur := m.tasks[id]
	if cur == nil {
		return Task{}, ErrNotFound
	}
	if cur.Status == StatusSucceeded {
		return cur.clone(), nil
	}
	if cur.Status != StatusTimedOut || cur.Error != LateSuccessParked || len(cur.Result) == 0 {
		return Task{}, ErrNotReady
	}
	rel := m.releaseOf(cur)
	if rel != nil && rel.Status == StatusClaimed {
		return Task{}, ErrHeld
	}
	if rel != nil && rel.Status == StatusSucceeded {
		cur.Error = "deadline exceeded"
		cur.Result = nil
		return Task{}, ErrClosed
	}
	cancelPendingRelease(rel, now)
	cur.Status = StatusSucceeded
	cur.Error = ""
	cur.FinishedAt = now
	cur.LeaseOwner = ""
	cur.LeaseUntil = time.Time{}
	return cur.clone(), nil
}

func (m *Memory) RenewRelease(_ context.Context, taskID string, deadline, now time.Time) (Task, error) {
	id, err := normTaskID(taskID)
	if err != nil {
		return Task{}, err
	}
	now = normNow(now)
	if deadline.IsZero() {
		deadline = now.Add(DefaultDeadline)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(now)
	cur := m.tasks[id]
	if cur == nil {
		return Task{}, ErrNotFound
	}
	if !isReleaseKind(cur.Kind) {
		return Task{}, fmt.Errorf("%w: kind", ErrBadTask)
	}
	switch cur.Status {
	case StatusPending, StatusClaimed, StatusSucceeded:
		return cur.clone(), nil
	case StatusTimedOut, StatusFailed, StatusCancelled:
		if !deadline.After(now) || deadline.Sub(now) > MaxDeadline {
			return Task{}, fmt.Errorf("%w: deadline", ErrBadTask)
		}
		cur.Status = StatusPending
		cur.Error = ""
		cur.Result = nil
		cur.FinishedAt = time.Time{}
		cur.LeaseOwner = ""
		cur.LeaseUntil = time.Time{}
		cur.DeadlineAt = deadline
		return cur.clone(), nil
	default:
		return Task{}, ErrBadTask
	}
}

func (m *Memory) ListSucceededReleases(_ context.Context, limit int) ([]Task, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Task, 0)
	for _, t := range m.tasks {
		if t.Status == StatusSucceeded && isReleaseKind(t.Kind) {
			out = append(out, t.clone())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].FinishedAt.Equal(out[j].FinishedAt) {
			return out[i].FinishedAt.After(out[j].FinishedAt)
		}
		return out[i].TaskID > out[j].TaskID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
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

func (m *Memory) ownLeaseLocked(cluster, owner string, now time.Time, kinds []string) *Task {
	var found *Task
	for _, t := range m.tasks {
		if t.ClusterRef != cluster || t.Status != StatusClaimed || t.LeaseOwner != owner || !t.LeaseUntil.After(now) || !kindAllowed(kinds, t.Kind) {
			continue
		}
		if found == nil || t.CreatedAt.Before(found.CreatedAt) || (t.CreatedAt.Equal(found.CreatedAt) && t.TaskID < found.TaskID) {
			found = t
		}
	}
	return found
}

func (m *Memory) oldestPendingLocked(cluster string, now time.Time, kinds []string) *Task {
	var ids []string
	for id, t := range m.tasks {
		if t.ClusterRef == cluster && t.Status == StatusPending && t.DeadlineAt.After(now) && kindAllowed(kinds, t.Kind) {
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
