package store

import (
	"time"
)

type Tenant struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (s *Store) ListTenants() ([]Tenant, error) {
	rows, err := s.DB.Query(`
		SELECT id, name, status, created_at, updated_at
		FROM tenant ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Tenant, 0)
	for rows.Next() {
		var t Tenant
		if err := rows.Scan(&t.ID, &t.Name, &t.Status, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) GetTenant(id int64) (Tenant, error) {
	var t Tenant
	err := s.DB.QueryRow(`
		SELECT id, name, status, created_at, updated_at
		FROM tenant WHERE id = ?`, id).Scan(&t.ID, &t.Name, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

func (s *Store) CreateTenant(t Tenant) (int64, error) {
	res, err := s.DB.Exec(`INSERT INTO tenant (name, status) VALUES (?, ?)`, t.Name, t.Status)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateTenant(t Tenant) error {
	_, err := s.DB.Exec(`UPDATE tenant SET name = ?, status = ? WHERE id = ?`, t.Name, t.Status, t.ID)
	if err != nil {
		return err
	}
	_, err = s.GetTenant(t.ID)
	return err
}
