package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

type InboxItem struct {
	ID        int64           `json:"id"`
	EventID   int64           `json:"event_id"`
	TenantID  int64           `json:"tenant_id"`
	Type      string          `json:"type"`
	TypeLabel string          `json:"type_label"`
	Category  string          `json:"category"`
	Level     string          `json:"level"`
	Title     string          `json:"title"`
	Summary   string          `json:"summary"`
	Detail    []string        `json:"detail,omitempty"`
	Action    *Action         `json:"action,omitempty"`
	InviteID  int64           `json:"invite_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	ReadAt    string          `json:"read_at,omitempty"`
	CreatedAt string          `json:"created_at"`
}

type ListFilter struct {
	Type     string
	Category string
	Unread   string
	Q        string
	From     time.Time
	To       time.Time
	HasFrom  bool
	HasTo    bool
}

type InboxPage struct {
	Mode   string      `json:"mode"`
	Items  []InboxItem `json:"items"`
	Unread int         `json:"unread"`
}

type SubItem struct {
	Type         string `json:"type"`
	TypeLabel    string `json:"type_label"`
	Channel      string `json:"channel"`
	ChannelLabel string `json:"channel_label"`
	Status       string `json:"status"`
	Locked       bool   `json:"locked,omitempty"`
}

type DeliveryItem struct {
	ID           int64  `json:"id"`
	EventID      int64  `json:"event_id"`
	TenantID     int64  `json:"tenant_id"`
	UserID       int64  `json:"user_id,omitempty"`
	Type         string `json:"type"`
	TypeLabel    string `json:"type_label"`
	Channel      string `json:"channel"`
	ChannelLabel string `json:"channel_label"`
	Status       string `json:"status"`
	StatusLabel  string `json:"status_label"`
	Attempt      int    `json:"attempt"`
	LastError    string `json:"last_error,omitempty"`
	CreatedAt    string `json:"created_at"`
}

func (s *Service) ListInbox(ctx context.Context, userID, tenantID int64, f ListFilter) (InboxPage, error) {
	page := InboxPage{Mode: "tenant", Items: []InboxItem{}}
	if s == nil || s.DB == nil || userID <= 0 || tenantID <= 0 {
		return page, nil
	}
	where, args := inboxWhere("i.user_id = ? AND e.tenant_id = ?", []any{userID, tenantID}, f, true)
	rows, err := s.DB.QueryContext(ctx, `
		SELECT i.id, e.id, e.tenant_id, e.type, IFNULL(e.title, ''), IFNULL(e.summary, ''), e.payload, e.created_at, i.read_at
		FROM notify_inbox i
		JOIN notify_event e ON e.id = i.event_id
		WHERE `+where+`
		ORDER BY i.id DESC
		LIMIT 100`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		item, payload, err := scanInbox(rows)
		if err != nil {
			return page, err
		}
		s.backfillTitle(ctx, &item, payload)
		item.Detail = DetailLines(item.Type, payload)
		item.InviteID = InviteID(payload)
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	err = s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM notify_inbox i
		JOIN notify_event e ON e.id = i.event_id
		WHERE i.user_id = ? AND e.tenant_id = ? AND i.read_at IS NULL`, userID, tenantID).Scan(&page.Unread)
	return page, err
}

func (s *Service) ListAdmin(ctx context.Context, tenantID int64, f ListFilter) (InboxPage, error) {
	page := InboxPage{Mode: "platform", Items: []InboxItem{}}
	if s == nil || s.DB == nil {
		return page, nil
	}
	where, args := inboxWhere("(? = 0 OR tenant_id = ?)", []any{tenantID, tenantID}, f, false)
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, id, tenant_id, type, IFNULL(title, ''), IFNULL(summary, ''), payload, created_at, CAST(NULL AS DATETIME(3))
		FROM notify_event e
		WHERE `+where+`
		ORDER BY id DESC
		LIMIT 200`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		item, payload, err := scanInbox(rows)
		if err != nil {
			return page, err
		}
		s.backfillTitle(ctx, &item, payload)
		item.InviteID = InviteID(payload)
		if len(payload) > 0 {
			item.Payload = json.RawMessage(payload)
		}
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}

func inboxWhere(base string, args []any, f ListFilter, portal bool) (string, []any) {
	parts := []string{base}
	if f.Type != "" {
		parts = append(parts, "e.type = ?")
		args = append(args, f.Type)
	} else if types := TypesInCategory(f.Category); f.Category != "" && len(types) > 0 {
		hold := make([]string, len(types))
		for i, typ := range types {
			hold[i] = "?"
			args = append(args, typ)
		}
		parts = append(parts, "e.type IN ("+strings.Join(hold, ",")+")")
	}
	if portal && f.Unread == "1" {
		parts = append(parts, "i.read_at IS NULL")
	} else if portal && f.Unread == "0" {
		parts = append(parts, "i.read_at IS NOT NULL")
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		like := "%" + escapeLike(q) + "%"
		parts = append(parts, "(e.title LIKE ? OR e.summary LIKE ?)")
		args = append(args, like, like)
	}
	if f.HasFrom {
		parts = append(parts, "e.created_at >= ?")
		args = append(args, f.From)
	}
	if f.HasTo {
		parts = append(parts, "e.created_at <= ?")
		args = append(args, f.To)
	}
	return strings.Join(parts, " AND "), args
}

func escapeLike(q string) string {
	q = strings.ReplaceAll(q, `\`, `\\`)
	q = strings.ReplaceAll(q, `%`, `\%`)
	q = strings.ReplaceAll(q, `_`, `\_`)
	return q
}

type inboxScanner interface {
	Scan(dest ...any) error
}

func scanInbox(sc inboxScanner) (InboxItem, []byte, error) {
	var item InboxItem
	var title, summary string
	var payload []byte
	var created time.Time
	var readAt sql.NullTime
	if err := sc.Scan(&item.ID, &item.EventID, &item.TenantID, &item.Type, &title, &summary, &payload, &created, &readAt); err != nil {
		return InboxItem{}, nil, err
	}
	item.Title = title
	item.Summary = summary
	item.TypeLabel = TypeLabel(item.Type)
	item.Category = CategoryOf(item.Type)
	item.Level = LevelOf(item.Type, payload)
	item.CreatedAt = created.Format(time.RFC3339)
	if readAt.Valid {
		item.ReadAt = readAt.Time.Format(time.RFC3339)
	}
	return item, payload, nil
}

func (s *Service) backfillTitle(ctx context.Context, item *InboxItem, payload []byte) {
	if item == nil || strings.TrimSpace(item.Title) != "" {
		return
	}
	item.Title, item.Summary = Present(item.Type, payload)
	if s == nil || s.DB == nil || item.EventID <= 0 {
		return
	}
	_, _ = s.DB.ExecContext(ctx, `
		UPDATE notify_event SET title = ?, summary = ?
		WHERE id = ? AND (title IS NULL OR title = '')`, item.Title, item.Summary, item.EventID)
}

func (s *Service) MarkInviteRead(ctx context.Context, userID, inviteID int64) error {
	if s == nil || s.DB == nil || userID <= 0 || inviteID <= 0 {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE notify_inbox i
		JOIN notify_event e ON e.id = i.event_id
		SET i.read_at = ?
		WHERE i.user_id = ? AND e.dedup_key = ? AND e.type = ? AND i.read_at IS NULL`,
		s.now(), userID, "invite:"+strconv.FormatInt(inviteID, 10), TypeInvite)
	return err
}

func (s *Service) MarkRead(ctx context.Context, userID, tenantID, inboxID int64) error {
	if s == nil || s.DB == nil || userID <= 0 || tenantID <= 0 || inboxID <= 0 {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE notify_inbox i
		JOIN notify_event e ON e.id = i.event_id
		SET i.read_at = ?
		WHERE i.id = ? AND i.user_id = ? AND e.tenant_id = ? AND i.read_at IS NULL`,
		s.now(), inboxID, userID, tenantID)
	return err
}

func (s *Service) MarkAllRead(ctx context.Context, userID, tenantID int64) error {
	if s == nil || s.DB == nil || userID <= 0 || tenantID <= 0 {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE notify_inbox i
		JOIN notify_event e ON e.id = i.event_id
		SET i.read_at = ?
		WHERE i.user_id = ? AND e.tenant_id = ? AND i.read_at IS NULL`,
		s.now(), userID, tenantID)
	return err
}

func (s *Service) ListSubscriptions(ctx context.Context, tenantID int64) ([]SubItem, error) {
	items := defaultSubs()
	if s == nil || s.DB == nil || tenantID <= 0 {
		return items, nil
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT type, channel, status FROM notify_subscription WHERE tenant_id = ?`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	on := map[string]string{}
	for rows.Next() {
		var typ, channel, status string
		if err := rows.Scan(&typ, &channel, &status); err != nil {
			return nil, err
		}
		on[typ+"|"+channel] = status
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].Locked {
			continue
		}
		if status, ok := on[items[i].Type+"|"+items[i].Channel]; ok && (status == "on" || status == "off") {
			items[i].Status = status
		}
	}
	return items, nil
}

func defaultSubs() []SubItem {
	out := make([]SubItem, 0, len(KnownTypes())*3)
	for _, typ := range KnownTypes() {
		out = append(out, SubItem{
			Type: typ, TypeLabel: TypeLabel(typ),
			Channel: ChannelInbox, ChannelLabel: ChannelLabel(ChannelInbox),
			Status: "on", Locked: true,
		})
		for _, channel := range ToggleChannels() {
			out = append(out, SubItem{
				Type: typ, TypeLabel: TypeLabel(typ),
				Channel: channel, ChannelLabel: ChannelLabel(channel),
				Status: "off",
			})
		}
	}
	return out
}

func (s *Service) SetSubscription(ctx context.Context, tenantID int64, typ, channel, status string) error {
	if s == nil || s.DB == nil {
		return sql.ErrConnDone
	}
	var err error
	typ, channel, status, err = NormalizeSub(typ, channel, status)
	if err != nil {
		return err
	}
	if tenantID <= 0 {
		return sql.ErrNoRows
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO notify_subscription (tenant_id, type, channel, status)
		VALUES (?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE status = VALUES(status), updated_at = CURRENT_TIMESTAMP(3)`,
		tenantID, typ, channel, status)
	return err
}

type DeliveryFilter struct {
	TenantID int64
	Status   string
	Channel  string
	Type     string
	From     time.Time
	To       time.Time
	HasFrom  bool
	HasTo    bool
	Limit    int
	// BeforeID, when set, returns rows with a smaller id (the next older page).
	BeforeID int64
}

func (s *Service) ListDeliveries(ctx context.Context, f DeliveryFilter) ([]DeliveryItem, bool, error) {
	pageSize := f.Limit
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 200
	}
	out := []DeliveryItem{}
	if s == nil || s.DB == nil {
		return out, false, nil
	}
	parts := []string{"(? = 0 OR d.tenant_id = ?)", "(? = '' OR d.status = ?)"}
	args := []any{f.TenantID, f.TenantID, f.Status, f.Status}
	if f.Channel != "" {
		parts = append(parts, "d.channel = ?")
		args = append(args, f.Channel)
	}
	if f.Type != "" {
		parts = append(parts, "e.type = ?")
		args = append(args, f.Type)
	}
	if f.HasFrom {
		parts = append(parts, "d.created_at >= ?")
		args = append(args, f.From)
	}
	if f.HasTo {
		parts = append(parts, "d.created_at <= ?")
		args = append(args, f.To)
	}
	if f.BeforeID > 0 {
		parts = append(parts, "d.id < ?")
		args = append(args, f.BeforeID)
	}
	args = append(args, pageSize+1)
	q := `
		SELECT d.id, d.event_id, d.tenant_id, IFNULL(d.user_id, 0), e.type, d.channel, d.status, d.attempt,
		       d.last_error, d.created_at
		FROM notify_delivery d
		JOIN notify_event e ON e.id = d.event_id
		WHERE ` + strings.Join(parts, " AND ") + `
		ORDER BY d.id DESC
		LIMIT ?`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var item DeliveryItem
		var created time.Time
		if err := rows.Scan(&item.ID, &item.EventID, &item.TenantID, &item.UserID, &item.Type, &item.Channel, &item.Status, &item.Attempt, &item.LastError, &created); err != nil {
			return nil, false, err
		}
		item.CreatedAt = created.Format(time.RFC3339)
		item.TypeLabel = TypeLabel(item.Type)
		item.ChannelLabel = ChannelLabel(item.Channel)
		item.StatusLabel = StatusLabel(item.Status)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	out, more := trimDeliveryPage(out, pageSize)
	return out, more, nil
}

func trimDeliveryPage(items []DeliveryItem, pageSize int) ([]DeliveryItem, bool) {
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 200
	}
	if len(items) > pageSize {
		return items[:pageSize], true
	}
	return items, false
}
