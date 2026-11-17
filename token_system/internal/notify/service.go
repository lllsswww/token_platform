package notify

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// ErrEventDropped means the database refused the event row (for instance the
// tenant does not exist), so nobody was or will be notified. It is permanent:
// retrying the same event cannot succeed.
var ErrEventDropped = errors.New("notify event was not recorded")

// checkDedupHit runs when INSERT IGNORE wrote no row. That is success only if
// the event already exists under its dedup key (a repeat). It also happens when
// the database refused the row, e.g. the tenant does not exist; that must not
// look like a delivered notice.
func checkDedupHit(ctx context.Context, q querier, ev Event) error {
	var have int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM notify_event WHERE dedup_key = ?`, ev.DedupKey).Scan(&have); err != nil {
		return err
	}
	if have == 0 {
		log.Printf("notify event dropped: tenant=%d type=%s key=%s (row refused, tenant missing?)", ev.TenantID, ev.Type, ev.DedupKey)
		return ErrEventDropped
	}
	return nil
}

type NoticeMailer interface {
	SendNotice(to, subject, body string) error
}

type LogMailer struct{}

func (LogMailer) SendNotice(to, subject, _ string) error {
	log.Printf("notify mail: to=%s subject=%s", to, subject)
	return nil
}

type Service struct {
	DB        *sql.DB
	Mail      NoticeMailer
	FeishuURL string
	HTTP      *http.Client
	Now       func() time.Time
}

func New(db *sql.DB, mail NoticeMailer, feishuURL string) *Service {
	return &Service{DB: db, Mail: mail, FeishuURL: feishuURL, Now: time.Now}
}

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) client() *http.Client {
	if s != nil && s.HTTP != nil {
		return s.HTTP
	}
	return &http.Client{
		Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (s *Service) Run(ctx context.Context, rdb *redis.Client) {
	if s == nil {
		return
	}
	s.DrainIngress(ctx, rdb, 64)
	s.DeliverPending(ctx, 20)
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.DrainIngress(ctx, rdb, 64)
			s.DeliverPending(ctx, 20)
		}
	}
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Emit writes one event and its inbox rows. A repeated dedup key does not add another inbox row.
func (s *Service) Emit(ctx context.Context, ev Event) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = errors.New("notify emit failed")
			log.Printf("notify emit panic: %v", rec)
		}
	}()
	if s == nil || s.DB == nil || !validEvent(ev) {
		return nil
	}
	if len(ev.Payload) == 0 {
		ev.Payload = []byte("{}")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	title, summary := Present(ev.Type, ev.Payload)
	res, err := tx.ExecContext(ctx, `
		INSERT IGNORE INTO notify_event (tenant_id, type, dedup_key, payload, title, summary)
		VALUES (?, ?, ?, ?, ?, ?)`, ev.TenantID, ev.Type, ev.DedupKey, []byte(ev.Payload), title, summary)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		if err := checkDedupHit(ctx, tx, ev); err != nil {
			return err
		}
		return tx.Commit()
	}
	eventID, err := res.LastInsertId()
	if err != nil || eventID <= 0 {
		return errors.New("notify event id missing")
	}
	people, err := loadRecipients(ctx, tx, ev.TenantID)
	if err != nil {
		return err
	}
	emailOn, err := channelOn(ctx, tx, ev.TenantID, ev.Type, ChannelEmail)
	if err != nil {
		return err
	}
	feishuOn, err := channelOn(ctx, tx, ev.TenantID, ev.Type, ChannelFeishu)
	if err != nil {
		return err
	}
	plan := buildPlan(people, emailOn, feishuOn)
	for _, userID := range plan.Inboxes {
		if _, err := tx.ExecContext(ctx, `
			INSERT IGNORE INTO notify_inbox (user_id, event_id) VALUES (?, ?)`, userID, eventID); err != nil {
			return err
		}
	}
	for _, d := range plan.Deliveries {
		var user any
		if d.UserID > 0 {
			user = d.UserID
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO notify_delivery (event_id, tenant_id, user_id, channel, status, attempt, last_error)
			VALUES (?, ?, ?, ?, 'pending', 0, '')`, eventID, ev.TenantID, user, d.Channel); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// EmitTo writes the event for the given people. emailOn is the inviting tenant's mail switch.
// A recipient with no user id still gets an email delivery when an address is present.
func (s *Service) EmitTo(ctx context.Context, ev Event, people []Recipient, emailOn bool) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = errors.New("notify emit failed")
			log.Printf("notify emit panic: %v", rec)
		}
	}()
	if s == nil || s.DB == nil || !validEvent(ev) {
		return nil
	}
	if len(ev.Payload) == 0 {
		ev.Payload = []byte("{}")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	title, summary := Present(ev.Type, ev.Payload)
	res, err := tx.ExecContext(ctx, `
		INSERT IGNORE INTO notify_event (tenant_id, type, dedup_key, payload, title, summary)
		VALUES (?, ?, ?, ?, ?, ?)`, ev.TenantID, ev.Type, ev.DedupKey, []byte(ev.Payload), title, summary)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		if err := checkDedupHit(ctx, tx, ev); err != nil {
			return err
		}
		return tx.Commit()
	}
	eventID, err := res.LastInsertId()
	if err != nil || eventID <= 0 {
		return errors.New("notify event id missing")
	}
	for _, p := range people {
		if p.UserID > 0 {
			if _, err := tx.ExecContext(ctx, `
				INSERT IGNORE INTO notify_inbox (user_id, event_id) VALUES (?, ?)`, p.UserID, eventID); err != nil {
				return err
			}
		}
		if emailOn && strings.TrimSpace(p.Email) != "" {
			var user any
			if p.UserID > 0 {
				user = p.UserID
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO notify_delivery (event_id, tenant_id, user_id, channel, status, attempt, last_error)
				VALUES (?, ?, ?, ?, 'pending', 0, '')`, eventID, ev.TenantID, user, ChannelEmail); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (s *Service) EmailEnabled(ctx context.Context, tenantID int64, typ string) (bool, error) {
	if s == nil || s.DB == nil || tenantID <= 0 {
		return false, nil
	}
	return channelOn(ctx, s.DB, tenantID, typ, ChannelEmail)
}

func loadRecipients(ctx context.Context, q querier, tenantID int64) ([]Recipient, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT DISTINCT u.id, IFNULL(u.email, '')
		FROM user_tenant_binding b
		JOIN admin_user u ON u.id = b.user_id AND u.status = 'active'
		WHERE b.tenant_id = ? AND b.status = 'active'
		AND (
			EXISTS (
				SELECT 1 FROM admin_role r
				JOIN role_capability rc ON rc.role_id = r.id
				WHERE r.code = b.role_code AND r.status = 'active' AND rc.capability_code = 'notify.read'
			)
			OR EXISTS (
				SELECT 1 FROM admin_user_role ur
				JOIN admin_role r ON r.id = ur.role_id AND r.status = 'active'
				JOIN role_capability rc ON rc.role_id = r.id AND rc.capability_code = 'notify.read'
				WHERE ur.user_id = u.id
			)
		)`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Recipient, 0)
	for rows.Next() {
		var p Recipient
		if err := rows.Scan(&p.UserID, &p.Email); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func channelOn(ctx context.Context, q querier, tenantID int64, typ, channel string) (bool, error) {
	var status string
	err := q.QueryRowContext(ctx, `
		SELECT status FROM notify_subscription
		WHERE tenant_id = ? AND type = ? AND channel = ?`, tenantID, typ, channel).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return status == "on", nil
}

func PushIngress(ctx context.Context, rdb *redis.Client, ev Event) error {
	if rdb == nil || !validEvent(ev) {
		return nil
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	c, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	return rdb.LPush(c, IngressKey, raw).Err()
}

func (s *Service) DrainIngress(ctx context.Context, rdb *redis.Client, n int) {
	if s == nil || rdb == nil || n <= 0 {
		return
	}
	for i := 0; i < n; i++ {
		c, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		raw, err := rdb.RPop(c, IngressKey).Bytes()
		cancel()
		if errors.Is(err, redis.Nil) {
			return
		}
		if err != nil {
			log.Printf("notify ingress: %v", err)
			return
		}
		var ev Event
		if json.Unmarshal(raw, &ev) != nil || !validEvent(ev) {
			log.Printf("notify ingress drop invalid")
			continue
		}
		if err := s.Emit(ctx, ev); err != nil {
			if errors.Is(err, ErrEventDropped) {
				continue
			}
			log.Printf("notify emit: %v", err)
			_ = PushIngress(ctx, rdb, ev)
			return
		}
	}
}

func (s *Service) DeliverPending(ctx context.Context, limit int) {
	if s == nil || s.DB == nil || limit <= 0 {
		return
	}
	now := s.now()
	stale := now.Add(-2 * time.Minute)
	_, _ = s.DB.ExecContext(ctx, `
		UPDATE notify_delivery
		SET status = IF(attempt >= ?, 'dead', 'failed'),
		    next_retry_at = IF(attempt >= ?, NULL, ?)
		WHERE status = 'sending' AND updated_at < ?`,
		MaxDeliveryAttempts, MaxDeliveryAttempts, now, stale)
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id FROM notify_delivery
		WHERE status IN ('pending', 'failed') AND attempt < ?
		  AND (next_retry_at IS NULL OR next_retry_at <= ?)
		ORDER BY id ASC
		LIMIT ?`, MaxDeliveryAttempts, now, limit)
	if err != nil {
		log.Printf("notify delivery list: %v", err)
		return
	}
	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		s.deliverOne(ctx, id, now)
	}
}

func (s *Service) deliverOne(ctx context.Context, id int64, now time.Time) {
	res, err := s.DB.ExecContext(ctx, `
		UPDATE notify_delivery
		SET status = 'sending', attempt = attempt + 1, updated_at = ?
		WHERE id = ? AND status IN ('pending', 'failed') AND attempt < ?
		  AND (next_retry_at IS NULL OR next_retry_at <= ?)`, now, id, MaxDeliveryAttempts, now)
	if err != nil {
		log.Printf("notify claim %d: %v", id, err)
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return
	}
	var channel, typ, email string
	var tenantID int64
	var attempt int
	var payload []byte
	err = s.DB.QueryRowContext(ctx, `
		SELECT d.channel, d.attempt, d.tenant_id, e.type, e.payload, IFNULL(u.email, '')
		FROM notify_delivery d
		JOIN notify_event e ON e.id = d.event_id
		LEFT JOIN admin_user u ON u.id = d.user_id
		WHERE d.id = ?`, id).Scan(&channel, &attempt, &tenantID, &typ, &payload, &email)
	if err != nil {
		log.Printf("notify load %d: %v", id, err)
		return
	}
	subject, body := NoticeText(typ, payload)
	sendErr := s.dispatch(ctx, channel, email, subject, body, tenantID)
	status := classifyDelivery(attempt, MaxDeliveryAttempts, sendErr)
	next := sql.NullTime{}
	if status == "failed" {
		next = sql.NullTime{Time: now.Add(time.Duration(attempt) * 30 * time.Second), Valid: true}
	}
	_, _ = s.DB.ExecContext(ctx, `
		UPDATE notify_delivery
		SET status = ?, last_error = ?, next_retry_at = ?, updated_at = ?
		WHERE id = ?`, status, clipErr(sendErr), next, s.now(), id)
}

func (s *Service) dispatch(ctx context.Context, channel, to, subject, body string, tenantID int64) error {
	switch channel {
	case ChannelEmail:
		if s.Mail == nil {
			return errors.New("mailer not configured")
		}
		if to == "" {
			return errors.New("recipient email empty")
		}
		return s.Mail.SendNotice(to, subject, body)
	case ChannelFeishu:
		target, err := s.feishuTarget(ctx, tenantID)
		if err != nil {
			return err
		}
		return s.postFeishu(ctx, target, subject+"\n"+body)
	default:
		return errors.New("unknown channel")
	}
}

func (s *Service) feishuTarget(ctx context.Context, tenantID int64) (string, error) {
	if s == nil || s.DB == nil || tenantID <= 0 {
		return "", errors.New("feishu webhook not configured")
	}
	var target string
	err := s.DB.QueryRowContext(ctx, `
		SELECT target FROM notify_destination WHERE tenant_id = ? AND channel = ?`, tenantID, ChannelFeishu).Scan(&target)
	if err != nil || strings.TrimSpace(target) == "" {
		return "", errors.New("feishu webhook not configured")
	}
	return target, nil
}

func (s *Service) FeishuConfigured(ctx context.Context, tenantID int64) (bool, error) {
	if s == nil || s.DB == nil || tenantID <= 0 {
		return false, nil
	}
	var n int
	err := s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM notify_destination WHERE tenant_id = ? AND channel = ? AND target <> ''`,
		tenantID, ChannelFeishu).Scan(&n)
	return n > 0, err
}

func (s *Service) SetFeishuDestination(ctx context.Context, tenantID int64, target string) error {
	if s == nil || s.DB == nil {
		return sql.ErrConnDone
	}
	if tenantID <= 0 {
		return sql.ErrNoRows
	}
	target = strings.TrimSpace(target)
	if target == "" {
		_, err := s.DB.ExecContext(ctx, `
			DELETE FROM notify_destination WHERE tenant_id = ? AND channel = ?`, tenantID, ChannelFeishu)
		return err
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO notify_destination (tenant_id, channel, target)
		VALUES (?, ?, ?)
		ON DUPLICATE KEY UPDATE target = VALUES(target), updated_at = CURRENT_TIMESTAMP(3)`,
		tenantID, ChannelFeishu, target)
	return err
}

func (s *Service) postFeishu(ctx context.Context, hook, text string) error {
	if strings.TrimSpace(hook) == "" {
		return errors.New("feishu webhook not configured")
	}
	raw, _ := json.Marshal(map[string]any{
		"msg_type": "text",
		"content":  map[string]string{"text": text},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(raw))
	if err != nil {
		return errors.New("feishu request failed")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client().Do(req)
	if err != nil {
		return errors.New("feishu delivery failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return errors.New("feishu delivery rejected")
	}
	return nil
}
