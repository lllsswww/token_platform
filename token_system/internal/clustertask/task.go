// Package clustertask is the platform side of the cluster agent task queue.
//
// An agent running inside a cluster pulls tasks for its own cluster_ref and
// writes one result back. The same task_id is idempotent: a repeated claim of
// a finished task returns the stored result, and a repeated identical result
// is accepted. This package does not talk to Kubernetes, VAST or UFM.
// The provisioning saga enqueues here only when PROVISION_EXECUTOR=agent.
// The default path does not. See docs/cluster-agent.md.
package clustertask

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	StatusPending   = "pending"
	StatusClaimed   = "claimed"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusTimedOut  = "timed_out"
	// StatusCancelled is a release that was still queued when a late success
	// for the same instance was accepted. The agent must not run it.
	StatusCancelled = "cancelled"

	KindGPUDeploy      = "gpu.deploy"
	KindGPURelease     = "gpu.release"
	KindStorageCreate  = "storage.create"
	KindStorageRelease = "storage.release"
	KindNetworkAttach  = "network.attach"
	KindNetworkRelease = "network.release"

	// DefaultLease is how long a claim stays with one agent before the task
	// goes back to pending. Long steps (image pull) set their own lease at
	// enqueue time; the agent cannot extend it.
	DefaultLease = 30 * time.Second
	MaxLease     = 30 * time.Minute
	// DefaultDeadline is the overall budget. Past it the task is timed_out.
	// A provision task that carries instance_id can still accept one success
	// after that. A release that already succeeded keeps the success closed.
	// A release that is only claimed parks the success until that claim ends.
	DefaultDeadline = 15 * time.Minute
	MaxDeadline     = 24 * time.Hour

	// LateSuccessParked is the error_text on a timed-out provision whose
	// success is stored but not adopted yet, because the paired release is
	// still claimed. The status stays timed_out until AdoptParked.
	LateSuccessParked = "late_success"
	// DeletedAfterCancel is the error_text when an agent reports that it
	// deleted the instance after the platform had cancelled that release.
	DeletedAfterCancel = "删除发生在取消之后"

	DefaultOwner = "agent"

	maxPayload    = 32 << 10
	maxErrorBytes = 512
	minTokenLen   = 16
	maxTokenLen   = 256
)

// Kinds is the closed set of task types the agent gateway accepts.
var Kinds = map[string]struct{}{
	KindGPUDeploy:      {},
	KindGPURelease:     {},
	KindStorageCreate:  {},
	KindStorageRelease: {},
	KindNetworkAttach:  {},
	KindNetworkRelease: {},
}

var (
	ErrUnauthorized = errors.New("unauthorized")
	ErrNotFound     = errors.New("task not found")
	ErrConflict     = errors.New("task already exists with different parameters")
	ErrLeaseHeld    = errors.New("task is leased to another agent")
	ErrEmpty        = errors.New("no task")
	ErrClosed       = errors.New("task is already closed")
	ErrNotClaimed   = errors.New("task is not claimed by this agent")
	ErrBadTask      = errors.New("invalid task")
	// ErrAdopted means the provision task is already succeeded, so the caller
	// must not enqueue a release for it.
	ErrAdopted = errors.New("provision result was adopted")
	// ErrNotReady means the provision task is still pending or claimed.
	ErrNotReady = errors.New("provision task is still open")
	// ErrHeld means a late provision success is parked because the paired
	// release is still claimed. The instance must not be marked running yet.
	ErrHeld = errors.New("release is still claimed")
)

// Task is one unit of work for a single cluster.
type Task struct {
	TaskID     string          `json:"task_id"`
	ClusterRef string          `json:"cluster_ref"`
	Kind       string          `json:"kind"`
	Params     json.RawMessage `json:"params"`
	Status     string          `json:"status"`
	Attempt    int             `json:"attempt"`
	LeaseSec   int             `json:"lease_sec,omitempty"`
	LeaseOwner string          `json:"lease_owner,omitempty"`
	LeaseUntil time.Time       `json:"lease_until,omitempty"`
	DeadlineAt time.Time       `json:"deadline_at"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      string          `json:"error,omitempty"`
	CreatedAt  time.Time       `json:"created_at,omitempty"`
	FinishedAt time.Time       `json:"finished_at,omitempty"`
}

// EnqueueRequest creates a task. TaskID is the idempotency key: the same id
// with the same cluster, kind and params returns the stored task and does not
// reopen a finished one. A different payload for the same id is ErrConflict.
type EnqueueRequest struct {
	TaskID     string
	ClusterRef string
	Kind       string
	Params     json.RawMessage
	Lease      time.Duration // 0 = DefaultLease; whole seconds, 1s..MaxLease
	DeadlineAt time.Time     // zero = Now+DefaultDeadline; must be after Now and within MaxDeadline
	Now        time.Time     // zero = time.Now
}

// ClaimRequest asks for a task. An empty TaskID returns this owner's current
// lease if it still has one, otherwise the oldest pending task. A set TaskID
// returns that task: the stored result when it is already finished.
// Kinds, when non-empty, limits the anonymous claim to those task types.
// A set TaskID is not filtered. An unknown kind is ErrBadTask.
type ClaimRequest struct {
	Cluster string
	Owner   string
	TaskID  string
	Kinds   []string
	Now     time.Time
}

// FinishRequest records the single result of a claimed task.
type FinishRequest struct {
	Cluster string
	Owner   string
	TaskID  string
	Status  string // succeeded or failed
	Outputs json.RawMessage
	Error   string
	Now     time.Time
}

// Book is the task queue. Memory is the in-process implementation; SQLBook
// persists it. Both obey the same rules.
type Book interface {
	Authenticate(ctx context.Context, token string) (cluster string, err error)
	Enqueue(ctx context.Context, in EnqueueRequest) (Task, error)
	Claim(ctx context.Context, in ClaimRequest) (task Task, replay bool, err error)
	Finish(ctx context.Context, in FinishRequest) (task Task, replay bool, err error)
	// Get returns one task and applies the same expiry as Claim: a deadline
	// that has passed becomes timed_out. The provisioning saga polls this
	// while it waits. Get does not claim the task.
	Get(ctx context.Context, taskID string) (Task, error)
	// ReleaseIfAbandoned enqueues rel only when the provision task is failed
	// or timed out. A success that landed first returns ErrAdopted and writes
	// no release. An already stored release is returned as it is.
	ReleaseIfAbandoned(ctx context.Context, provisionID string, rel EnqueueRequest) (Task, error)
	// AdoptParked turns a parked late success into succeeded and cancels a
	// release that is still queued. ErrHeld means the release is still claimed.
	// ErrClosed means the release already succeeded, so the success is dropped.
	AdoptParked(ctx context.Context, taskID string, now time.Time) (Task, error)
	// RenewRelease reopens a timed_out, failed or cancelled release so an
	// explicit retry can dispatch it again. A pending, claimed or succeeded
	// release is returned as it is. It does not reopen provision tasks.
	RenewRelease(ctx context.Context, taskID string, deadline, now time.Time) (Task, error)
	// ListSucceededReleases returns the newest succeeded release tasks.
	ListSucceededReleases(ctx context.Context, limit int) ([]Task, error)
	Heartbeat(ctx context.Context, cluster string, now time.Time) error
}

// HashToken is the hex SHA-256 of the agent bearer token. Only the hash is stored.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func terminal(status string) bool {
	switch status {
	case StatusSucceeded, StatusFailed, StatusTimedOut, StatusCancelled:
		return true
	default:
		return false
	}
}

// InstanceIDOf reads params.instance_id. Tasks without it cannot accept a
// late success: there is no release to cancel.
func InstanceIDOf(params json.RawMessage) string {
	var obj map[string]any
	if err := json.Unmarshal(params, &obj); err != nil || obj == nil {
		return ""
	}
	id, _ := obj["instance_id"].(string)
	return strings.TrimSpace(id)
}

// ReleaseTaskID is the queue id of the release paired with an instance.
// It matches the id the provisioning saga enqueues.
func ReleaseTaskID(instanceID string) string {
	instanceID = strings.TrimSpace(instanceID)
	id := "r." + instanceID
	if _, err := normTaskID(id); err == nil {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "r." + hex.EncodeToString(sum[:16])
}

// lateOutcome says what a timed-out provision success may do.
// "adopt" records it now and the caller cancels a still-queued release.
// "park" stores the outputs while the release is claimed, without marking
// the provision succeeded. "" means the success stays closed.
func lateOutcome(provision Task, release *Task) string {
	if provision.Status != StatusTimedOut || InstanceIDOf(provision.Params) == "" || !isProvisionKind(provision.Kind) {
		return ""
	}
	if release == nil {
		return "adopt"
	}
	switch release.Status {
	case StatusSucceeded:
		return ""
	case StatusClaimed:
		return "park"
	default:
		return "adopt"
	}
}

// kindClause is the SQL fragment for an anonymous claim limited to kinds.
// An empty list means every kind. Placeholders are appended to the query's args.
func kindClause(kinds []string) (string, []any, error) {
	if len(kinds) == 0 {
		return "", nil, nil
	}
	seen := map[string]struct{}{}
	marks := make([]string, 0, len(kinds))
	args := make([]any, 0, len(kinds))
	for _, k := range kinds {
		k = strings.TrimSpace(k)
		if _, ok := Kinds[k]; !ok {
			return "", nil, fmt.Errorf("%w: kind", ErrBadTask)
		}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		marks = append(marks, "?")
		args = append(args, k)
	}
	if len(marks) == 0 {
		return "", nil, nil
	}
	return " AND kind IN (" + strings.Join(marks, ",") + ")", args, nil
}

func kindAllowed(kinds []string, kind string) bool {
	if len(kinds) == 0 {
		return true
	}
	for _, k := range kinds {
		if strings.TrimSpace(k) == kind {
			return true
		}
	}
	return false
}

func isProvisionKind(kind string) bool {
	switch kind {
	case KindGPUDeploy, KindStorageCreate, KindNetworkAttach:
		return true
	default:
		return false
	}
}

func isReleaseKind(kind string) bool {
	switch kind {
	case KindGPURelease, KindStorageRelease, KindNetworkRelease:
		return true
	default:
		return false
	}
}

// releaseDeletionAccepted is true when an agent may still report that a
// release deleted the instance after the task left the claimed state.
func releaseDeletionAccepted(task Task) bool {
	return isReleaseKind(task.Kind) && (task.Status == StatusCancelled || task.Status == StatusTimedOut)
}

func parkLateSuccess(cur *Task, outputs string, now time.Time) bool {
	if cur.Error == LateSuccessParked && string(cur.Result) == outputs {
		return true
	}
	cur.Result = json.RawMessage(outputs)
	cur.Error = LateSuccessParked
	cur.FinishedAt = now
	cur.LeaseOwner = ""
	cur.LeaseUntil = time.Time{}
	return false
}

func noteReleaseDeletion(cur *Task, outputs string, now time.Time) {
	wasCancelled := cur.Status == StatusCancelled
	cur.Status = StatusSucceeded
	cur.Result = json.RawMessage(outputs)
	cur.Error = ""
	if wasCancelled {
		cur.Error = DeletedAfterCancel
	}
	cur.FinishedAt = now
	cur.LeaseOwner = ""
	cur.LeaseUntil = time.Time{}
}

func cancelPendingRelease(rel *Task, now time.Time) bool {
	if rel == nil || rel.Status != StatusPending {
		return false
	}
	rel.Status = StatusCancelled
	rel.Error = "开通结果改为成功，释放已取消"
	rel.FinishedAt = now
	rel.LeaseOwner = ""
	rel.LeaseUntil = time.Time{}
	return true
}

func (t Task) clone() Task {
	t.Params = append(json.RawMessage(nil), t.Params...)
	if t.Result != nil {
		t.Result = append(json.RawMessage(nil), t.Result...)
	}
	return t
}

func normNow(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now()
	}
	return now
}

func normOwner(owner string) (string, error) {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return DefaultOwner, nil
	}
	if len(owner) > 64 || strings.ContainsAny(owner, " \t\r\n") {
		return "", fmt.Errorf("%w: owner", ErrBadTask)
	}
	for _, r := range owner {
		if r < 0x20 || r > 0x7e {
			return "", fmt.Errorf("%w: owner", ErrBadTask)
		}
	}
	return owner, nil
}

func normCluster(cluster string) (string, error) {
	cluster = strings.TrimSpace(cluster)
	if cluster == "" || utf8.RuneCountInString(cluster) > 256 || strings.ContainsAny(cluster, " \t\r\n") {
		return "", fmt.Errorf("%w: cluster_ref", ErrBadTask)
	}
	for _, r := range cluster {
		if r < 0x20 {
			return "", fmt.Errorf("%w: cluster_ref", ErrBadTask)
		}
	}
	return cluster, nil
}

func normTaskID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 64 {
		return "", fmt.Errorf("%w: task_id", ErrBadTask)
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == ':' || r == '-':
		default:
			return "", fmt.Errorf("%w: task_id", ErrBadTask)
		}
	}
	return id, nil
}

func normToken(token string) (string, error) {
	token = strings.TrimSpace(token)
	if len(token) < minTokenLen || len(token) > maxTokenLen || strings.ContainsAny(token, " \t\r\n") {
		return "", ErrUnauthorized
	}
	return token, nil
}

// canonObject accepts a JSON object and returns it with keys sorted, so two
// payloads that differ only by key order compare equal. Empty, missing and
// null all become {}.
func canonObject(raw json.RawMessage) (string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "{}", nil
	}
	if len(raw) > maxPayload {
		return "", fmt.Errorf("%w: payload too large", ErrBadTask)
	}
	if raw[0] != '{' {
		return "", fmt.Errorf("%w: payload must be a JSON object", ErrBadTask)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", fmt.Errorf("%w: payload", ErrBadTask)
	}
	if _, ok := v.(map[string]any); !ok {
		return "", fmt.Errorf("%w: payload must be a JSON object", ErrBadTask)
	}
	if dec.More() {
		return "", fmt.Errorf("%w: payload", ErrBadTask)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("%w: payload", ErrBadTask)
	}
	return string(b), nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	b := []byte(s[:n])
	for len(b) > 0 && !utf8.Valid(b) {
		b = b[:len(b)-1]
	}
	return string(b)
}

func prepareEnqueue(in EnqueueRequest) (Task, error) {
	now := normNow(in.Now)
	id, err := normTaskID(in.TaskID)
	if err != nil {
		return Task{}, err
	}
	cluster, err := normCluster(in.ClusterRef)
	if err != nil {
		return Task{}, err
	}
	if _, ok := Kinds[in.Kind]; !ok {
		return Task{}, fmt.Errorf("%w: kind", ErrBadTask)
	}
	params, err := canonObject(in.Params)
	if err != nil {
		return Task{}, err
	}
	lease := in.Lease
	if lease == 0 {
		lease = DefaultLease
	}
	if lease < time.Second || lease > MaxLease || lease%time.Second != 0 {
		return Task{}, fmt.Errorf("%w: lease", ErrBadTask)
	}
	deadline := in.DeadlineAt
	if deadline.IsZero() {
		deadline = now.Add(DefaultDeadline)
	}
	if !deadline.After(now) || deadline.Sub(now) > MaxDeadline {
		return Task{}, fmt.Errorf("%w: deadline", ErrBadTask)
	}
	return Task{
		TaskID:     id,
		ClusterRef: cluster,
		Kind:       in.Kind,
		Params:     json.RawMessage(params),
		Status:     StatusPending,
		LeaseSec:   int(lease / time.Second),
		DeadlineAt: deadline,
		CreatedAt:  now,
	}, nil
}

func sameResult(stored Task, status, outputs, errText string) bool {
	if stored.Status != status {
		return false
	}
	if status == StatusFailed {
		return stored.Error == errText
	}
	return string(bytes.TrimSpace(stored.Result)) == outputs
}
