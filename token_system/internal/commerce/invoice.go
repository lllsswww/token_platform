package commerce

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

const (
	InvoiceGeneral = "general"
	InvoiceSpecial = "special"
)

type RequestInvoiceIn struct {
	TenantID int64    `json:"tenant_id"`
	BillNos  []string `json:"bill_nos"`
	Amount   string   `json:"amount,omitempty"`
	Kind     string   `json:"kind,omitempty"`
}

type UpdateInvoiceProfileIn struct {
	TenantID    int64  `json:"tenant_id"`
	Title       string `json:"title"`
	TaxNo       string `json:"tax_no"`
	Email       string `json:"email"`
	Address     string `json:"address"`
	Phone       string `json:"phone"`
	BankName    string `json:"bank_name"`
	BankAccount string `json:"bank_account"`
}

type InvoiceProfile struct {
	TenantID    int64
	Title       string
	TaxNo       string
	Email       string
	Address     string
	Phone       string
	BankName    string
	BankAccount string
	UpdatedAt   time.Time
}

type InvoiceProfileDTO struct {
	TenantID    int64  `json:"tenant_id"`
	Title       string `json:"title"`
	TaxNo       string `json:"tax_no"`
	Email       string `json:"email"`
	Address     string `json:"address"`
	Phone       string `json:"phone"`
	BankName    string `json:"bank_name"`
	BankAccount string `json:"bank_account"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

func (p InvoiceProfile) ToDTO() InvoiceProfileDTO {
	dto := InvoiceProfileDTO{
		TenantID:    p.TenantID,
		Title:       p.Title,
		TaxNo:       p.TaxNo,
		Email:       p.Email,
		Address:     p.Address,
		Phone:       p.Phone,
		BankName:    p.BankName,
		BankAccount: p.BankAccount,
	}
	if !p.UpdatedAt.IsZero() {
		dto.UpdatedAt = p.UpdatedAt.Format(time.RFC3339Nano)
	}
	return dto
}

type Invoice struct {
	InvoiceNo    string
	TenantID     int64
	TenantName   string
	Amount       decimal.Decimal
	TaxNo        string
	Title        string
	Kind         string
	Status       string
	PDFObjectKey string
	IssuedAt     time.Time
	HasIssued    bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
	BillNos      []string
}

type InvoiceDTO struct {
	InvoiceNo    string   `json:"invoice_no"`
	TenantID     int64    `json:"tenant_id"`
	TenantName   string   `json:"tenant_name,omitempty"`
	Amount       string   `json:"amount"`
	TaxNo        string   `json:"tax_no"`
	Title        string   `json:"title"`
	Kind         string   `json:"kind"`
	Status       string   `json:"status"`
	PDFObjectKey string   `json:"pdf_object_key,omitempty"`
	IssuedAt     string   `json:"issued_at,omitempty"`
	CreatedAt    string   `json:"created_at"`
	UpdatedAt    string   `json:"updated_at"`
	BillNos      []string `json:"bill_nos,omitempty"`
}

func (inv Invoice) ToDTO() InvoiceDTO {
	dto := InvoiceDTO{
		InvoiceNo:    inv.InvoiceNo,
		TenantID:     inv.TenantID,
		TenantName:   inv.TenantName,
		Amount:       moneyString(inv.Amount),
		TaxNo:        inv.TaxNo,
		Title:        inv.Title,
		Kind:         inv.Kind,
		Status:       inv.Status,
		PDFObjectKey: inv.PDFObjectKey,
		CreatedAt:    inv.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:    inv.UpdatedAt.Format(time.RFC3339Nano),
		BillNos:      inv.BillNos,
	}
	if inv.HasIssued {
		dto.IssuedAt = inv.IssuedAt.Format(time.RFC3339Nano)
	}
	return dto
}

// RejectClientInvoiceAmount returns ErrInvoiceAmountMismatch when the client tries to supply a total.
func RejectClientInvoiceAmount(amount string) error {
	if strings.TrimSpace(amount) != "" {
		return ErrInvoiceAmountMismatch
	}
	return nil
}

// NormalizeInvoiceKind accepts an empty kind as a general invoice, which is what requests did before kinds existed.
func NormalizeInvoiceKind(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", InvoiceGeneral:
		return InvoiceGeneral, nil
	case InvoiceSpecial:
		return InvoiceSpecial, nil
	default:
		return "", ErrInvoiceKind
	}
}

// usableTaxNo returns a tax number that can be printed on an invoice.
// A masked credit code (containing *) is not a tax number and is dropped.
func usableTaxNo(existing, creditCode string) string {
	existing = strings.TrimSpace(existing)
	if strings.Contains(existing, "*") {
		existing = ""
	}
	if existing != "" {
		return existing
	}
	return strings.TrimSpace(creditCode)
}

func specialProfileComplete(p InvoiceProfile) bool {
	return strings.TrimSpace(p.Address) != "" &&
		strings.TrimSpace(p.Phone) != "" &&
		strings.TrimSpace(p.BankName) != "" &&
		strings.TrimSpace(p.BankAccount) != ""
}

// CheckInvoiceTenantKind rejects personal tenants; enterprise must be KYC-verified.
func CheckInvoiceTenantKind(kind string, kycVerified bool) error {
	switch strings.TrimSpace(kind) {
	case TenantKindPersonal:
		return ErrInvoicePersonalDenied
	case TenantKindEnterprise, "":
		if !kycVerified {
			return ErrInvoiceKYCRequired
		}
		return nil
	default:
		return ErrInvoicePersonalDenied
	}
}

func billInvoiceEligible(status, invoiceStatus string) bool {
	switch status {
	case BillBilled, BillPaid, BillOverdue, BillIssued:
	default:
		return false
	}
	switch invoiceStatus {
	case InvoiceNone, InvoiceCredited, "":
		return true
	default:
		return false
	}
}

func (s *Service) RequestInvoice(ctx context.Context, in RequestInvoiceIn) (Invoice, error) {
	if err := RejectClientInvoiceAmount(in.Amount); err != nil {
		return Invoice{}, err
	}
	if in.TenantID <= 0 {
		return Invoice{}, ErrTenantRequired
	}
	billNos := uniqueNonEmpty(in.BillNos)
	if len(billNos) == 0 {
		return Invoice{}, ErrBillNotBilled
	}
	meta, err := s.Store.GetTenantInvoiceMeta(ctx, in.TenantID)
	if err != nil {
		return Invoice{}, wrapNotFound(err)
	}
	if err := CheckInvoiceTenantKind(meta.Kind, meta.KYCVerified); err != nil {
		return Invoice{}, err
	}
	kind, err := NormalizeInvoiceKind(in.Kind)
	if err != nil {
		return Invoice{}, err
	}
	profile, err := s.ensureInvoiceProfile(ctx, meta)
	if err != nil {
		return Invoice{}, err
	}
	title := strings.TrimSpace(profile.Title)
	if title == "" {
		title = strings.TrimSpace(meta.Name)
	}
	taxNo := strings.TrimSpace(profile.TaxNo)
	if taxNo == "" {
		return Invoice{}, ErrInvoiceTaxRequired
	}
	if kind == InvoiceSpecial && !specialProfileComplete(profile) {
		return Invoice{}, ErrInvoiceSpecialProfile
	}

	bills := make([]Bill, 0, len(billNos))
	total := decimal.Zero
	for _, no := range billNos {
		b, err := s.Store.GetBill(ctx, no)
		if err != nil {
			return Invoice{}, wrapNotFound(err)
		}
		if b.TenantID != in.TenantID {
			return Invoice{}, ErrNotFound
		}
		if !billInvoiceEligible(b.Status, b.InvoiceStatus) {
			if b.InvoiceStatus == InvoiceIssued || b.InvoiceStatus == InvoiceRequested {
				return Invoice{}, ErrBillAlreadyInvoiced
			}
			return Invoice{}, ErrBillNotBilled
		}
		bills = append(bills, b)
		total = total.Add(b.TotalAmount)
	}

	inv := Invoice{
		InvoiceNo: "INV-" + strings.ReplaceAll(uuid.NewString(), "-", ""),
		TenantID:  in.TenantID,
		Amount:    total,
		TaxNo:     taxNo,
		Title:     title,
		Kind:      kind,
		Status:    InvRequested,
		BillNos:   billNos,
	}

	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Invoice{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.Store.InsertInvoiceTx(ctx, tx, inv); err != nil {
		return Invoice{}, err
	}
	for _, b := range bills {
		if err := s.Store.InsertInvoiceLineTx(ctx, tx, inv.InvoiceNo, b.BillNo); err != nil {
			if isDup(err) {
				return Invoice{}, ErrBillAlreadyInvoiced
			}
			return Invoice{}, err
		}
		if err := s.Store.UpdateBillInvoiceTx(ctx, tx, b.BillNo, InvoiceRequested); err != nil {
			return Invoice{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Invoice{}, err
	}
	return s.Store.GetInvoice(ctx, inv.InvoiceNo)
}

func (s *Service) FakeIssue(ctx context.Context, invoiceNo string) (Invoice, error) {
	inv, err := s.Store.GetInvoice(ctx, invoiceNo)
	if err != nil {
		return Invoice{}, wrapNotFound(err)
	}
	switch inv.Status {
	case InvRequested, InvIssuing:
	default:
		return Invoice{}, ErrInvoiceStatusInvalid
	}
	now := s.now()
	key := fmt.Sprintf("invoices/%d/%s.pdf", inv.TenantID, inv.InvoiceNo)
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Invoice{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.Store.UpdateInvoiceIssueTx(ctx, tx, inv.InvoiceNo, InvIssuing, "", time.Time{}, false); err != nil {
		return Invoice{}, err
	}
	if err := s.Store.UpdateInvoiceIssueTx(ctx, tx, inv.InvoiceNo, InvIssued, key, now, true); err != nil {
		return Invoice{}, err
	}
	for _, no := range inv.BillNos {
		if err := s.Store.UpdateBillInvoiceTx(ctx, tx, no, InvoiceIssued); err != nil {
			return Invoice{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Invoice{}, err
	}
	return s.Store.GetInvoice(ctx, invoiceNo)
}

// CreditInvoice issues a credit note (红冲). Does not UPDATE billing_record.total_amount.
func (s *Service) CreditInvoice(ctx context.Context, invoiceNo string) (Invoice, error) {
	inv, err := s.Store.GetInvoice(ctx, invoiceNo)
	if err != nil {
		return Invoice{}, wrapNotFound(err)
	}
	if inv.Status != InvIssued {
		return Invoice{}, ErrInvoiceStatusInvalid
	}
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Invoice{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.Store.UpdateInvoiceStatusTx(ctx, tx, inv.InvoiceNo, InvCredited); err != nil {
		return Invoice{}, err
	}
	for _, no := range inv.BillNos {
		if err := s.Store.UpdateBillInvoiceTx(ctx, tx, no, InvoiceCredited); err != nil {
			return Invoice{}, err
		}
	}
	// Drop lines so UNIQUE(bill_no) allows a fresh request after credited.
	if err := s.Store.DeleteInvoiceLinesTx(ctx, tx, inv.InvoiceNo); err != nil {
		return Invoice{}, err
	}
	if err := tx.Commit(); err != nil {
		return Invoice{}, err
	}
	out, err := s.Store.GetInvoice(ctx, invoiceNo)
	if err != nil {
		return Invoice{}, err
	}
	out.BillNos = inv.BillNos
	return out, nil
}

func (s *Service) GetInvoice(ctx context.Context, invoiceNo string) (Invoice, error) {
	return s.Store.GetInvoice(ctx, invoiceNo)
}

func (s *Service) ListInvoices(ctx context.Context, f ListFilter) ([]Invoice, int, error) {
	return s.Store.ListInvoices(ctx, f)
}

func (s *Service) GetInvoiceProfile(ctx context.Context, tenantID int64) (InvoiceProfile, error) {
	if tenantID <= 0 {
		return InvoiceProfile{}, ErrTenantRequired
	}
	p, err := s.Store.GetInvoiceProfile(ctx, tenantID)
	if err == nil {
		return p, nil
	}
	if isNoRows(err) {
		return InvoiceProfile{TenantID: tenantID}, nil
	}
	return InvoiceProfile{}, err
}

func (s *Service) UpdateInvoiceProfile(ctx context.Context, in UpdateInvoiceProfileIn) (InvoiceProfile, error) {
	if in.TenantID <= 0 {
		return InvoiceProfile{}, ErrTenantRequired
	}
	meta, err := s.Store.GetTenantInvoiceMeta(ctx, in.TenantID)
	if err != nil {
		return InvoiceProfile{}, wrapNotFound(err)
	}
	if err := CheckInvoiceTenantKind(meta.Kind, meta.KYCVerified); err != nil {
		return InvoiceProfile{}, err
	}
	p := InvoiceProfile{
		TenantID:    in.TenantID,
		Title:       strings.TrimSpace(in.Title),
		TaxNo:       strings.TrimSpace(in.TaxNo),
		Email:       strings.TrimSpace(in.Email),
		Address:     strings.TrimSpace(in.Address),
		Phone:       strings.TrimSpace(in.Phone),
		BankName:    strings.TrimSpace(in.BankName),
		BankAccount: strings.TrimSpace(in.BankAccount),
	}
	if p.Title == "" {
		p.Title = strings.TrimSpace(meta.Name)
	}
	if err := s.Store.UpsertInvoiceProfile(ctx, p); err != nil {
		return InvoiceProfile{}, err
	}
	return s.Store.GetInvoiceProfile(ctx, in.TenantID)
}

// SyncProfile fills title/tax from KYC-backed tenant identity into invoice_profile.
func (s *Service) SyncProfile(ctx context.Context, tenantID int64) (InvoiceProfile, error) {
	if tenantID <= 0 {
		return InvoiceProfile{}, ErrTenantRequired
	}
	meta, err := s.Store.GetTenantInvoiceMeta(ctx, tenantID)
	if err != nil {
		return InvoiceProfile{}, wrapNotFound(err)
	}
	if err := CheckInvoiceTenantKind(meta.Kind, meta.KYCVerified); err != nil {
		return InvoiceProfile{}, err
	}
	existing, _ := s.Store.GetInvoiceProfile(ctx, tenantID)
	title := strings.TrimSpace(existing.Title)
	if title == "" {
		title = strings.TrimSpace(meta.SigningEntity)
	}
	if title == "" {
		title = strings.TrimSpace(meta.Name)
	}
	p := InvoiceProfile{
		TenantID:    tenantID,
		Title:       title,
		TaxNo:       usableTaxNo(existing.TaxNo, meta.CreditCode),
		Email:       strings.TrimSpace(existing.Email),
		Address:     strings.TrimSpace(existing.Address),
		Phone:       strings.TrimSpace(existing.Phone),
		BankName:    strings.TrimSpace(existing.BankName),
		BankAccount: strings.TrimSpace(existing.BankAccount),
	}
	if err := s.Store.UpsertInvoiceProfile(ctx, p); err != nil {
		return InvoiceProfile{}, err
	}
	return s.Store.GetInvoiceProfile(ctx, tenantID)
}

func (s *Service) ensureInvoiceProfile(ctx context.Context, meta TenantInvoiceMeta) (InvoiceProfile, error) {
	p, err := s.Store.GetInvoiceProfile(ctx, meta.ID)
	if err == nil {
		if strings.TrimSpace(p.Title) == "" {
			p.Title = strings.TrimSpace(meta.Name)
		}
		return p, nil
	}
	if !isNoRows(err) {
		return InvoiceProfile{}, err
	}
	synced, err := s.SyncProfile(ctx, meta.ID)
	if err != nil {
		return InvoiceProfile{}, err
	}
	if strings.TrimSpace(synced.Title) == "" {
		synced.Title = strings.TrimSpace(meta.Name)
	}
	return synced, nil
}

func uniqueNonEmpty(in []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
