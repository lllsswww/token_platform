package store

import (
	"time"
)

type Tenant struct {
	ID                 int64     `json:"id"`
	Name               string    `json:"name"`
	Status             string    `json:"status"`
	BillingCycle       string    `json:"billing_cycle"`
	SettlementCurrency string    `json:"settlement_currency"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

func (s *Store) ListTenants() ([]Tenant, error) {
	rows, err := s.DB.Query(`
		SELECT id, name, status, billing_cycle, settlement_currency, created_at, updated_at
		FROM tenant ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Tenant, 0)
	for rows.Next() {
		var t Tenant
		if err := rows.Scan(&t.ID, &t.Name, &t.Status, &t.BillingCycle, &t.SettlementCurrency, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) GetTenant(id int64) (Tenant, error) {
	var t Tenant
	err := s.DB.QueryRow(`
		SELECT id, name, status, billing_cycle, settlement_currency, created_at, updated_at
		FROM tenant WHERE id = ?`, id).Scan(&t.ID, &t.Name, &t.Status, &t.BillingCycle, &t.SettlementCurrency, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

func (s *Store) CreateTenant(t Tenant) (int64, error) {
	cycle := t.BillingCycle
	if cycle == "" {
		cycle = "monthly"
	}
	cur := t.SettlementCurrency
	if cur == "" {
		cur = "CNY"
	}
	res, err := s.DB.Exec(`INSERT INTO tenant (name, status, billing_cycle, settlement_currency) VALUES (?, ?, ?, ?)`, t.Name, t.Status, cycle, cur)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateTenant(t Tenant) error {
	cycle := t.BillingCycle
	if cycle == "" {
		cycle = "monthly"
	}
	cur := t.SettlementCurrency
	if cur == "" {
		cur = "CNY"
	}
	_, err := s.DB.Exec(`UPDATE tenant SET name = ?, status = ?, billing_cycle = ?, settlement_currency = ? WHERE id = ?`, t.Name, t.Status, cycle, cur, t.ID)
	if err != nil {
		return err
	}
	_, err = s.GetTenant(t.ID)
	return err
}
