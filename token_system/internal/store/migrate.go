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
		{"knowledge_base", "system_prompt", "ALTER TABLE knowledge_base ADD COLUMN system_prompt TEXT NULL"},
		{"order_item", "sku_id", "ALTER TABLE order_item ADD COLUMN sku_id BIGINT NULL"},
		{"order_item", "resource_instance_id", "ALTER TABLE order_item ADD COLUMN resource_instance_id VARCHAR(64) NULL"},
		{"price_plan", "sku_code", "ALTER TABLE price_plan ADD COLUMN sku_code VARCHAR(64) NULL"},
		{"price_plan", "unit_price", "ALTER TABLE price_plan ADD COLUMN unit_price DECIMAL(20,8) NULL"},
		{"token", "allowed_models", "ALTER TABLE token ADD COLUMN allowed_models JSON NULL"},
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
	return s.relaxKBPublicModel()
}

func (s *Store) relaxKBPublicModel() error {
	ok, err := s.hasTable("knowledge_base")
	if err != nil || !ok {
		return err
	}
	if _, err := s.DB.Exec(`ALTER TABLE knowledge_base MODIFY COLUMN public_model VARCHAR(128) NULL`); err != nil {
		return fmt.Errorf("migrate knowledge_base.public_model null: %w", err)
	}
	if _, err := s.DB.Exec(`UPDATE knowledge_base SET public_model = NULL WHERE public_model = ''`); err != nil {
		return fmt.Errorf("migrate knowledge_base.public_model empty: %w", err)
	}
	return nil
}

func (s *Store) hasTable(table string) (bool, error) {
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?`, table).Scan(&n)
	return n > 0, err
}

func (s *Store) hasColumn(table, column string) (bool, error) {
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?`,
		table, column).Scan(&n)
	return n > 0, err
}
