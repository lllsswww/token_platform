package store

import "fmt"

func (s *Store) migrateColumns() error {
	adds := []struct {
		table  string
		column string
		ddl    string
	}{
		{"channel", "health_path", "ALTER TABLE channel ADD COLUMN health_path VARCHAR(256) NULL"},
		{"channel", "timeout_ms", "ALTER TABLE channel ADD COLUMN timeout_ms INT NULL"},
		{"channel", "breaker_policy", "ALTER TABLE channel ADD COLUMN breaker_policy JSON NULL"},
		{"model_route", "weight", "ALTER TABLE model_route ADD COLUMN weight INT NOT NULL DEFAULT 1"},
		{"model_route", "priority", "ALTER TABLE model_route ADD COLUMN priority INT NULL"},
		{"usage_event", "status", "ALTER TABLE usage_event ADD COLUMN status VARCHAR(16) NOT NULL DEFAULT 'collected'"},
		{"usage_event", "sku_code", "ALTER TABLE usage_event ADD COLUMN sku_code VARCHAR(64) NULL"},
		{"usage_event", "resource_id", "ALTER TABLE usage_event ADD COLUMN resource_id VARCHAR(64) NULL"},
		{"tenant", "billing_cycle", "ALTER TABLE tenant ADD COLUMN billing_cycle VARCHAR(16) NOT NULL DEFAULT 'monthly'"},
		{"tenant", "settlement_currency", "ALTER TABLE tenant ADD COLUMN settlement_currency VARCHAR(8) NOT NULL DEFAULT 'CNY'"},
	}
	for _, a := range adds {
		ok, err := s.hasColumn(a.table, a.column)
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		if _, err := s.DB.Exec(a.ddl); err != nil {
			return fmt.Errorf("migrate %s.%s: %w", a.table, a.column, err)
		}
	}
	return nil
}

func (s *Store) hasColumn(table, column string) (bool, error) {
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?`,
		table, column).Scan(&n)
	return n > 0, err
}
