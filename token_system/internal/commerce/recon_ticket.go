package commerce

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type ReconTicket struct {
	TicketNo    string
	BillNo      string
	TenantID    int64
	TenantName  string
	Status      string
	AmountGap   decimal.Decimal
	TokenGap    int64
	FundsGap    decimal.Decimal
	Detail      json.RawMessage
	Assignee    string
	CreatedAt   time.Time
	ClosedAt    time.Time
	HasClosed   bool
	CloseReason string
}

type ReconTicketDTO struct {
	TicketNo    string          `json:"ticket_no"`
	BillNo      string          `json:"bill_no"`
	TenantID    int64           `json:"tenant_id"`
	TenantName  string          `json:"tenant_name,omitempty"`
	Status      string          `json:"status"`
	AmountGap   string          `json:"amount_gap"`
	TokenGap    int64           `json:"token_gap"`
	FundsGap    string          `json:"funds_gap"`
	Detail      json.RawMessage `json:"detail,omitempty"`
	Assignee    string          `json:"assignee,omitempty"`
	CreatedAt   string          `json:"created_at"`
	ClosedAt    string          `json:"closed_at,omitempty"`
	CloseReason string          `json:"close_reason,omitempty"`
}

func (t ReconTicket) ToDTO() ReconTicketDTO {
	dto := ReconTicketDTO{
		TicketNo:    t.TicketNo,
		BillNo:      t.BillNo,
		TenantID:    t.TenantID,
		TenantName:  t.TenantName,
		Status:      t.Status,
		AmountGap:   moneyString(t.AmountGap),
		TokenGap:    t.TokenGap,
		FundsGap:    moneyString(t.FundsGap),
		Detail:      t.Detail,
		Assignee:    t.Assignee,
		CreatedAt:   t.CreatedAt.Format(time.RFC3339Nano),
		CloseReason: t.CloseReason,
	}
	if t.HasClosed {
		dto.ClosedAt = t.ClosedAt.Format(time.RFC3339Nano)
	}
	return dto
}

type ReconTicketFilter struct {
	TenantID int64
	BillNo   string
	Status   string
	Page     int
	PageSize int
	// Query is a substring over ticket no, bill no and tenant name; Sort and
	// Order pick a whitelisted column (see reconTicketSort).
	Query string
	Sort  string
	Order string
	// From (inclusive) and To (exclusive) bound created_at; zero = no bound.
	From time.Time
	To   time.Time
}

func (f ReconTicketFilter) LimitOffset() (int, int) {
	return ListFilter{Page: f.Page, PageSize: f.PageSize}.LimitOffset()
}

func (s *Service) upsertOpenReconTicket(ctx context.Context, b Bill, snap ReconSnapshot) {
	detail, _ := json.Marshal(snap)
	amtGap, _ := decimal.NewFromString(snap.AmountGap)
	fundsGap, _ := decimal.NewFromString(snap.FundsGap)
	t := ReconTicket{
		BillNo:    b.BillNo,
		TenantID:  b.TenantID,
		Status:    ReconTicketOpen,
		AmountGap: amtGap,
		TokenGap:  snap.TokenGap,
		FundsGap:  fundsGap,
		Detail:    detail,
	}
	_ = s.Store.UpsertOpenReconTicket(ctx, t)
}

// CloseReconTicket re-runs reconcile and closes only when the bill is matched.
func (s *Service) CloseReconTicket(ctx context.Context, ticketNo, reason string) (ReconTicket, error) {
	t, err := s.Store.GetReconTicket(ctx, ticketNo)
	if err != nil {
		return ReconTicket{}, wrapNotFound(err)
	}
	if t.Status == ReconTicketClosed {
		return t, nil
	}
	snap := s.ReconcileBill(ctx, t.BillNo)
	if !snap.Matched {
		return ReconTicket{}, ErrReconTicketNotMatched
	}
	if err := s.Store.CloseReconTicket(ctx, ticketNo, strings.TrimSpace(reason)); err != nil {
		return ReconTicket{}, err
	}
	return s.Store.GetReconTicket(ctx, ticketNo)
}

func (s *Service) ListReconTickets(ctx context.Context, f ReconTicketFilter) ([]ReconTicket, int, error) {
	return s.Store.ListReconTickets(ctx, f)
}

func (s *Service) GetReconTicket(ctx context.Context, ticketNo string) (ReconTicket, error) {
	return s.Store.GetReconTicket(ctx, ticketNo)
}

func (s *Store) UpsertOpenReconTicket(ctx context.Context, t ReconTicket) error {
	var existing string
	err := s.DB.QueryRowContext(ctx, `
		SELECT ticket_no FROM recon_ticket
		WHERE bill_no = ? AND status = 'open'
		ORDER BY created_at DESC LIMIT 1`, t.BillNo).Scan(&existing)
	if err == nil && existing != "" {
		_, err = s.DB.ExecContext(ctx, `
			UPDATE recon_ticket
			SET amount_gap = ?, token_gap = ?, funds_gap = ?, detail = ?
			WHERE ticket_no = ?`,
			t.AmountGap.StringFixed(8), t.TokenGap, t.FundsGap.StringFixed(8), nullJSON(t.Detail), existing)
		return err
	}
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if t.TicketNo == "" {
		t.TicketNo = "RT-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO recon_ticket (ticket_no, bill_no, tenant_id, status, amount_gap, token_gap, funds_gap, detail, assignee)
		VALUES (?, ?, ?, 'open', ?, ?, ?, ?, ?)`,
		t.TicketNo, t.BillNo, t.TenantID, t.AmountGap.StringFixed(8), t.TokenGap, t.FundsGap.StringFixed(8),
		nullJSON(t.Detail), nullIfEmpty(t.Assignee))
	return err
}

func (s *Store) CloseReconTicket(ctx context.Context, ticketNo, reason string) error {
	res, err := s.DB.ExecContext(ctx, `
		UPDATE recon_ticket
		SET status = 'closed', closed_at = CURRENT_TIMESTAMP(3), close_reason = ?
		WHERE ticket_no = ? AND status = 'open'`, nullIfEmpty(reason), ticketNo)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

const reconTicketSelect = `
	SELECT t.ticket_no, t.bill_no, t.tenant_id, IFNULL(tn.name, ''), t.status,
	       t.amount_gap, t.token_gap, t.funds_gap, t.detail, IFNULL(t.assignee, ''),
	       t.created_at, t.closed_at, IFNULL(t.close_reason, '')
	FROM recon_ticket t
	LEFT JOIN tenant tn ON tn.id = t.tenant_id`

func (s *Store) GetReconTicket(ctx context.Context, ticketNo string) (ReconTicket, error) {
	return scanReconTicket(s.DB.QueryRowContext(ctx, reconTicketSelect+` WHERE t.ticket_no = ?`, ticketNo))
}

func (s *Store) ListReconTickets(ctx context.Context, f ReconTicketFilter) ([]ReconTicket, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.TenantID > 0 {
		where = append(where, "t.tenant_id = ?")
		args = append(args, f.TenantID)
	}
	if f.BillNo != "" {
		where = append(where, "t.bill_no = ?")
		args = append(args, f.BillNo)
	}
	if f.Status != "" {
		where = append(where, "t.status = ?")
		args = append(args, f.Status)
	}
	if c, a := reconSearchClause(f.Query); c != "" {
		where = append(where, c)
		args = append(args, a...)
	}
	if !f.From.IsZero() {
		where = append(where, "t.created_at >= ?")
		args = append(args, f.From)
	}
	if !f.To.IsZero() {
		where = append(where, "t.created_at < ?")
		args = append(args, f.To)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM recon_ticket t LEFT JOIN tenant tn ON tn.id = t.tenant_id WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := f.LimitOffset()
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := s.DB.QueryContext(ctx, reconTicketSelect+` WHERE `+clause+` ORDER BY `+reconTicketOrder(f)+` LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]ReconTicket, 0)
	for rows.Next() {
		t, err := scanReconTicket(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, t)
	}
	return out, total, rows.Err()
}

func scanReconTicket(sc invoiceScanner) (ReconTicket, error) {
	var t ReconTicket
	var amt, funds string
	var detail []byte
	var closed sql.NullTime
	err := sc.Scan(&t.TicketNo, &t.BillNo, &t.TenantID, &t.TenantName, &t.Status,
		&amt, &t.TokenGap, &funds, &detail, &t.Assignee, &t.CreatedAt, &closed, &t.CloseReason)
	if err != nil {
		return ReconTicket{}, err
	}
	t.AmountGap, _ = decimal.NewFromString(amt)
	t.FundsGap, _ = decimal.NewFromString(funds)
	if len(detail) > 0 {
		t.Detail = json.RawMessage(detail)
	}
	if closed.Valid {
		t.ClosedAt = closed.Time
		t.HasClosed = true
	}
	return t, nil
}

func nullJSON(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}
