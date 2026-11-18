package clustertask

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

// SQLBook stores the task queue in MySQL. Expire, claim and finish of one
// task run in a single transaction, so two agents cannot both take it.
type SQLBook struct {
	DB *sql.DB
}

// NewSQL binds the queue to a database that already has the cluster_agent
// and cluster_task tables (store.Migrate creates them).
func NewSQL(db *sql.DB) *SQLBook {
	return &SQLBook{DB: db}
}

func (b *SQLBook) Enroll(ctx context.Context, cluster, token string) error {
	cluster, err := normCluster(cluster)
	if err != nil {
		return err
	}
	token, err = normToken(token)
	if err != nil {
		return err
	}
	hash := HashToken(token)
	_, err = b.DB.ExecContext(ctx, `
		INSERT INTO cluster_agent (cluster_ref, token_hash, status) VALUES (?, ?, 'enabled')`,
		cluster, hash)
	if err == nil {
		return nil
	}
	if !isDup(err) {
		return err
	}
	var owner string
	err = b.DB.QueryRowContext(ctx, `SELECT cluster_ref FROM cluster_agent WHERE token_hash = ?`, hash).Scan(&owner)
	if err == nil && owner != cluster {
		return ErrConflict
	}
	if err == nil {
		_, err = b.DB.ExecContext(ctx, `UPDATE cluster_agent SET status = 'enabled' WHERE cluster_ref = ?`, cluster)
		return err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// This cluster already has a different token. Replace it unless that hash
	// is already held by another cluster (the unique index rejects that).
	_, err = b.DB.ExecContext(ctx, `
		UPDATE cluster_agent SET token_hash = ?, status = 'enabled' WHERE cluster_ref = ?`, hash, cluster)
	if isDup(err) {
		return ErrConflict
	}
	return err
}

func (b *SQLBook) Authenticate(ctx context.Context, token string) (string, error) {
	token, err := normToken(token)
	if err != nil {
		return "", ErrUnauthorized
	}
	var cluster string
	err = b.DB.QueryRowContext(ctx, `
		SELECT cluster_ref FROM cluster_agent WHERE token_hash = ? AND status = 'enabled'`,
		HashToken(token)).Scan(&cluster)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrUnauthorized
	}
	if err != nil {
		return "", err
	}
	return cluster, nil
}

func (b *SQLBook) Heartbeat(ctx context.Context, cluster string, now time.Time) error {
	cluster, err := normCluster(cluster)
	if err != nil {
		return ErrUnauthorized
	}
	res, err := b.DB.ExecContext(ctx, `
		UPDATE cluster_agent SET last_seen_at = ? WHERE cluster_ref = ? AND status = 'enabled'`,
		normNow(now), cluster)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	var one int
	err = b.DB.QueryRowContext(ctx, `
		SELECT 1 FROM cluster_agent WHERE cluster_ref = ? AND status = 'enabled'`, cluster).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUnauthorized
	}
	return err
}

func (b *SQLBook) Enqueue(ctx context.Context, in EnqueueRequest) (Task, error) {
	prepared, err := prepareEnqueue(in)
	if err != nil {
		return Task{}, err
	}
	_, err = b.DB.ExecContext(ctx, `
		INSERT INTO cluster_task
		  (task_id, cluster_ref, kind, params_json, status, attempt, lease_sec, deadline_at, created_at)
		VALUES (?, ?, ?, ?, 'pending', 0, ?, ?, ?)`,
		prepared.TaskID, prepared.ClusterRef, prepared.Kind, string(prepared.Params),
		prepared.LeaseSec, prepared.DeadlineAt, prepared.CreatedAt)
	if err == nil {
		return prepared.clone(), nil
	}
	if !isDup(err) {
		return Task{}, err
	}
	cur, err := b.load(ctx, b.DB, prepared.TaskID)
	if err != nil {
		return Task{}, err
	}
	if cur.ClusterRef != prepared.ClusterRef || cur.Kind != prepared.Kind || string(cur.Params) != string(prepared.Params) {
		return Task{}, ErrConflict
	}
	return cur, nil
}

func (b *SQLBook) Claim(ctx context.Context, in ClaimRequest) (Task, bool, error) {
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
	tx, err := b.DB.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, false, err
	}
	defer tx.Rollback()
	if err := expireTx(ctx, tx, now); err != nil {
		return Task{}, false, err
	}
	var cur Task
	switch {
	case id != "":
		cur, err = b.loadTx(ctx, tx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return Task{}, false, ErrNotFound
		}
		if err != nil {
			return Task{}, false, err
		}
		if cur.ClusterRef != cluster {
			return Task{}, false, ErrNotFound
		}
	default:
		cur, err = b.lockOne(ctx, tx, `
			SELECT task_id FROM cluster_task
			WHERE cluster_ref = ? AND status = 'claimed' AND lease_owner = ?
			ORDER BY created_at, task_id LIMIT 1 FOR UPDATE`, cluster, owner)
		if errors.Is(err, sql.ErrNoRows) {
			cur, err = b.lockOne(ctx, tx, `
				SELECT task_id FROM cluster_task
				WHERE cluster_ref = ? AND status = 'pending'
				ORDER BY created_at, task_id LIMIT 1 FOR UPDATE`, cluster)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return Task{}, false, ErrEmpty
		}
		if err != nil {
			return Task{}, false, err
		}
	}
	if terminal(cur.Status) {
		if err := tx.Commit(); err != nil {
			return Task{}, false, err
		}
		return cur, true, nil
	}
	if cur.Status == StatusClaimed {
		if cur.LeaseOwner != owner {
			return Task{}, false, ErrLeaseHeld
		}
		if err := tx.Commit(); err != nil {
			return Task{}, false, err
		}
		return cur, false, nil
	}
	leaseUntil := now.Add(time.Duration(cur.LeaseSec) * time.Second)
	res, err := tx.ExecContext(ctx, `
		UPDATE cluster_task
		SET status = 'claimed', lease_owner = ?, lease_until = ?, attempt = attempt + 1
		WHERE task_id = ? AND status = 'pending'`,
		owner, leaseUntil, cur.TaskID)
	if err != nil {
		return Task{}, false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Task{}, false, err
	}
	if n != 1 {
		return Task{}, false, ErrLeaseHeld
	}
	if err := tx.Commit(); err != nil {
		return Task{}, false, err
	}
	got, err := b.load(ctx, b.DB, cur.TaskID)
	return got, false, err
}

func (b *SQLBook) Finish(ctx context.Context, in FinishRequest) (Task, bool, error) {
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
	tx, err := b.DB.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, false, err
	}
	defer tx.Rollback()
	if err := expireTx(ctx, tx, now); err != nil {
		return Task{}, false, err
	}
	cur, err := b.loadTx(ctx, tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, false, ErrNotFound
	}
	if err != nil {
		return Task{}, false, err
	}
	if cur.ClusterRef != cluster {
		return Task{}, false, ErrNotFound
	}
	if terminal(cur.Status) {
		if !sameResult(cur, in.Status, outputs, errText) {
			return Task{}, false, ErrClosed
		}
		if err := tx.Commit(); err != nil {
			return Task{}, false, err
		}
		return cur, true, nil
	}
	if cur.Status != StatusClaimed || cur.LeaseOwner != owner {
		return Task{}, false, ErrNotClaimed
	}
	var result any
	if in.Status == StatusSucceeded {
		result = outputs
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE cluster_task
		SET status = ?, result_json = ?, error_text = ?, finished_at = ?,
		    lease_owner = '', lease_until = NULL
		WHERE task_id = ? AND status = 'claimed' AND lease_owner = ?`,
		in.Status, result, errText, now, id, owner)
	if err != nil {
		return Task{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, false, err
	}
	got, err := b.load(ctx, b.DB, id)
	return got, false, err
}

func expireTx(ctx context.Context, tx *sql.Tx, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE cluster_task
		SET status = 'timed_out', error_text = 'deadline exceeded', finished_at = ?,
		    lease_owner = '', lease_until = NULL
		WHERE status IN ('pending', 'claimed') AND deadline_at <= ?`, now, now); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE cluster_task
		SET status = 'pending', lease_owner = '', lease_until = NULL
		WHERE status = 'claimed' AND lease_until IS NOT NULL AND lease_until <= ? AND deadline_at > ?`,
		now, now)
	return err
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (b *SQLBook) load(ctx context.Context, q queryer, id string) (Task, error) {
	return scanTask(q.QueryRowContext(ctx, taskSelect+` WHERE task_id = ?`, id))
}

func (b *SQLBook) loadTx(ctx context.Context, tx *sql.Tx, id string) (Task, error) {
	return scanTask(tx.QueryRowContext(ctx, taskSelect+` WHERE task_id = ? FOR UPDATE`, id))
}

func (b *SQLBook) lockOne(ctx context.Context, tx *sql.Tx, query string, args ...any) (Task, error) {
	var id string
	if err := tx.QueryRowContext(ctx, query, args...).Scan(&id); err != nil {
		return Task{}, err
	}
	return b.loadTx(ctx, tx, id)
}

const taskSelect = `
	SELECT task_id, cluster_ref, kind, params_json, status, attempt, lease_sec,
	       lease_owner, lease_until, deadline_at, result_json, error_text, created_at, finished_at
	FROM cluster_task`

func scanTask(row *sql.Row) (Task, error) {
	var t Task
	var params string
	var leaseOwner, result sql.NullString
	var leaseUntil, finished sql.NullTime
	var errText string
	err := row.Scan(&t.TaskID, &t.ClusterRef, &t.Kind, &params, &t.Status, &t.Attempt, &t.LeaseSec,
		&leaseOwner, &leaseUntil, &t.DeadlineAt, &result, &errText, &t.CreatedAt, &finished)
	if err != nil {
		return Task{}, err
	}
	canon, err := canonObject(json.RawMessage(params))
	if err != nil {
		return Task{}, fmt.Errorf("stored params: %w", err)
	}
	t.Params = json.RawMessage(canon)
	if leaseOwner.Valid {
		t.LeaseOwner = leaseOwner.String
	}
	if leaseUntil.Valid {
		t.LeaseUntil = leaseUntil.Time
	}
	if finished.Valid {
		t.FinishedAt = finished.Time
	}
	t.Error = errText
	if result.Valid && strings.TrimSpace(result.String) != "" && result.String != "null" {
		out, err := canonObject(json.RawMessage(result.String))
		if err != nil {
			return Task{}, fmt.Errorf("stored result: %w", err)
		}
		t.Result = json.RawMessage(out)
	}
	return t, nil
}

func isDup(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}
