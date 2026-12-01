package catalog

import (
	"database/sql"
)

func (s *Store) SeedCatalog() error {
	if err := s.removeSampleCatalog(); err != nil {
		return err
	}
	if err := s.seedBundleScenarios(); err != nil {
		return err
	}
	return s.alignSeedTokenPrice()
}

// removeSampleCatalog deletes the SKUs, bundle and prices that SeedCatalog used
// to insert into an empty database. Scenario rows stay; they are the bundle
// taxonomy, not sample products. A bundle the operator has put other goods
// into is kept. Prices are removed only when they still match the sample.
func (s *Store) removeSampleCatalog() error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	const sampleSKUs = `'sku-gpu-a100','sku-storage-100g','sku-net-1g'`
	if _, err := tx.Exec(`
		DELETE FROM bundle_resource_mapping
		WHERE source_sku_id IN (SELECT id FROM resource_sku WHERE sku_code IN (` + sampleSKUs + `))
		   OR target_sku_id IN (SELECT id FROM resource_sku WHERE sku_code IN (` + sampleSKUs + `))`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		DELETE bi FROM bundle_item bi
		JOIN resource_sku s ON s.id = bi.sku_id
		WHERE s.sku_code IN (` + sampleSKUs + `)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		DELETE b FROM bundle b
		LEFT JOIN bundle_item bi ON bi.bundle_id = b.id
		WHERE b.name = 'GPU 工作站' AND b.bundle_type = 'standard' AND b.price_mode = 'sum' AND b.duration_months = 1
		  AND bi.id IS NULL`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		DELETE FROM price_plan WHERE sku_code IN (` + sampleSKUs + `)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		DELETE FROM price_plan
		WHERE public_model = 'demo-gpu' AND sku_code IS NULL AND tenant_id IS NULL
		  AND input_price = 0.00200000 AND output_price = 0.00800000 AND unit_price IS NULL
		  AND version = 1 AND status = 'published'`); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		DELETE FROM resource_sku WHERE sku_code IN (` + sampleSKUs + `)`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) seedBundleScenarios() error {
	if _, err := s.DB.Exec(`
		INSERT IGNORE INTO bundle_scenario (code, name, summary, required_types, sort, status) VALUES
		  ('inference', '模型推理', '一套可开通的推理资源。GPU 上的模型就是开通实例时用的模型。', '["compute","storage","network"]', 1, 'active'),
		  ('training', '模型训练', '仍是 GPU、存储和网络。区别只在套餐里的卡数和容量。', '["compute","storage","network"]', 2, 'active'),
		  ('hpc', '高性能计算', '仍是 GPU、存储和网络。套餐里的 GPU 仍带一个已启用模型。', '["compute","storage","network"]', 3, 'active'),
		  ('general', '通用', '未分类的套餐，至少一件商品。', '[]', 4, 'active')`); err != nil {
		return err
	}
	_, err := s.DB.Exec(`
		UPDATE bundle SET scenario_code = 'inference'
		WHERE name = 'GPU 工作站' AND scenario_code = 'general'`)
	return err
}

func (s *Store) alignSeedTokenPrice() error {
	var model string
	err := s.DB.QueryRow(`
		SELECT public_model FROM price_plan
		WHERE sku_code = 'sku-token-chat' AND status = 'published'
		ORDER BY version DESC LIMIT 1`).Scan(&model)
	if err != nil {
		return nil
	}
	if model != "sku-token-chat" {
		return nil
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM price_plan WHERE public_model = 'demo-gpu'`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err = s.DB.Exec(`
		UPDATE price_plan SET public_model = 'demo-gpu'
		WHERE sku_code = 'sku-token-chat' AND public_model = 'sku-token-chat'`)
	return err
}

func (s *Store) SKUCount() (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM resource_sku`).Scan(&n)
	if err != nil && err != sql.ErrNoRows {
		return 0, err
	}
	return n, nil
}
