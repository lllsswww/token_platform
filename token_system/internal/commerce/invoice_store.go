package commerce

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type TenantInvoiceMeta struct {
	ID            int64
	Name          string
	Kind          string
	KYCVerified   bool
	SigningEntity string
	CreditCode    string
}

func (s *Store) GetTenantInvoiceMeta(ctx context.Context, tenantID int64) (TenantInvoiceMeta, error) {
	var m TenantInvoiceMeta
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, name, IFNULL(kind, 'enterprise')
		FROM tenant WHERE id = ?`, tenantID).Scan(&m.ID, &m.Name, &m.Kind)
	if err != nil {
		return TenantInvoiceMeta{}, err
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM kyc_record WHERE tenant_id = ? AND status = 'verified'`, tenantID).Scan(&n); err != nil {
		return TenantInvoiceMeta{}, err
	}
	m.KYCVerified = n > 0
	_ = s.DB.QueryRowContext(ctx, `
		SELECT IFNULL(u.signing_entity, '')
		FROM admin_user u
		JOIN user_tenant_binding b ON b.user_id = u.id AND b.status = 'active'
		WHERE b.tenant_id = ?
		ORDER BY b.is_default DESC, u.id ASC
		LIMIT 1`, tenantID).Scan(&m.SigningEntity)
	_ = s.DB.QueryRowContext(ctx, `
		SELECT IFNULL(credit_code, '') FROM kyc_record
		WHERE tenant_id = ? AND subject = 'enterprise' AND status = 'verified'
		ORDER BY id DESC LIMIT 1`, tenantID).Scan(&m.CreditCode)
	return m, nil
}

func (s *Store) GetInvoiceProfile(ctx context.Context, tenantID int64) (InvoiceProfile, error) {
	var p InvoiceProfile
	err := s.DB.QueryRowContext(ctx, `
		SELECT tenant_id, IFNULL(title, ''), IFNULL(tax_no, ''), IFNULL(email, ''),
		       IFNULL(address, ''), IFNULL(phone, ''), IFNULL(bank_name, ''), IFNULL(bank_account, ''), updated_at
		FROM invoice_profile WHERE tenant_id = ?`, tenantID).Scan(
		&p.TenantID, &p.Title, &p.TaxNo, &p.Email, &p.Address, &p.Phone, &p.BankName, &p.BankAccount, &p.UpdatedAt)
	if err != nil {
		return InvoiceProfile{}, err
	}
	return p, nil
}

func (s *Store) UpsertInvoiceProfile(ctx context.Context, p InvoiceProfile) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO invoice_profile (tenant_id, title, tax_no, email, address, phone, bank_name, bank_account)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
		  title = VALUES(title),
		  tax_no = VALUES(tax_no),
		  email = VALUES(email),
		  address = VALUES(address),
		  phone = VALUES(phone),
		  bank_name = VALUES(bank_name),
		  bank_account = VALUES(bank_account)`,
		p.TenantID, p.Title, p.TaxNo, p.Email, p.Address, p.Phone, p.BankName, p.BankAccount)
	return err
}

func (s *Store) InsertInvoiceTx(ctx context.Context, tx *sql.Tx, inv Invoice) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO invoice (invoice_no, tenant_id, amount, tax_no, title, kind, status)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		inv.InvoiceNo, inv.TenantID, inv.Amount.StringFixed(8), inv.TaxNo, inv.Title, inv.Kind, inv.Status)
	return err
}

func (s *Store) InsertInvoiceLineTx(ctx context.Context, tx *sql.Tx, invoiceNo, billNo string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO invoice_line (invoice_no, bill_no) VALUES (?, ?)`, invoiceNo, billNo)
	return err
}

func (s *Store) DeleteInvoiceLinesTx(ctx context.Context, tx *sql.Tx, invoiceNo string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM invoice_line WHERE invoice_no = ?`, invoiceNo)
	return err
}

func (s *Store) UpdateInvoiceStatusTx(ctx context.Context, tx *sql.Tx, invoiceNo, status string) error {
	_, err := tx.ExecContext(ctx, `UPDATE invoice SET status = ? WHERE invoice_no = ?`, status, invoiceNo)
	return err
}

func (s *Store) UpdateInvoiceIssueTx(ctx context.Context, tx *sql.Tx, invoiceNo, status, pdfKey string, issuedAt time.Time, setIssued bool) error {
	if setIssued {
		_, err := tx.ExecContext(ctx, `
			UPDATE invoice SET status = ?, pdf_object_key = ?, issued_at = ? WHERE invoice_no = ?`,
			status, nullIfEmpty(pdfKey), issuedAt, invoiceNo)
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE invoice SET status = ? WHERE invoice_no = ?`, status, invoiceNo)
	return err
}

const invoiceSelect = `
	SELECT i.invoice_no, i.tenant_id, IFNULL(t.name, ''), i.amount, i.tax_no, i.title, IFNULL(i.kind, 'general'), i.status,
	       IFNULL(i.pdf_object_key, ''), i.issued_at, i.created_at, i.updated_at
	FROM invoice i
	LEFT JOIN tenant t ON t.id = i.tenant_id`

func (s *Store) GetInvoice(ctx context.Context, invoiceNo string) (Invoice, error) {
	inv, err := scanInvoice(s.DB.QueryRowContext(ctx, invoiceSelect+` WHERE i.invoice_no = ?`, invoiceNo))
	if err != nil {
		return Invoice{}, err
	}
	inv.BillNos, _ = s.listInvoiceBillNos(ctx, invoiceNo)
	return inv, nil
}

func (s *Store) ListInvoices(ctx context.Context, f ListFilter) ([]Invoice, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.TenantID > 0 {
		where = append(where, "i.tenant_id = ?")
		args = append(args, f.TenantID)
	}
	if f.Status != "" {
		where = append(where, "i.status = ?")
		args = append(args, f.Status)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM invoice i WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := f.LimitOffset()
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := s.DB.QueryContext(ctx, invoiceSelect+` WHERE `+clause+` ORDER BY i.created_at DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Invoice, 0)
	for rows.Next() {
		inv, err := scanInvoice(rows)
		if err != nil {
			return nil, 0, err
		}
		inv.BillNos, _ = s.listInvoiceBillNos(ctx, inv.InvoiceNo)
		out = append(out, inv)
	}
	return out, total, rows.Err()
}

func (s *Store) listInvoiceBillNos(ctx context.Context, invoiceNo string) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT bill_no FROM invoice_line WHERE invoice_no = ? ORDER BY id ASC`, invoiceNo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var no string
		if err := rows.Scan(&no); err != nil {
			return nil, err
		}
		out = append(out, no)
	}
	return out, rows.Err()
}

type invoiceScanner interface {
	Scan(dest ...any) error
}

func scanInvoice(sc invoiceScanner) (Invoice, error) {
	var inv Invoice
	var amt string
	var issued sql.NullTime
	err := sc.Scan(&inv.InvoiceNo, &inv.TenantID, &inv.TenantName, &amt, &inv.TaxNo, &inv.Title, &inv.Kind, &inv.Status,
		&inv.PDFObjectKey, &issued, &inv.CreatedAt, &inv.UpdatedAt)
	if err != nil {
		return Invoice{}, err
	}
	inv.Amount, _ = decimal.NewFromString(amt)
	if issued.Valid {
		inv.IssuedAt = issued.Time
		inv.HasIssued = true
	}
	return inv, nil
}
