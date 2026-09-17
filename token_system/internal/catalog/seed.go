package catalog

import (
	"database/sql"
	"encoding/json"
	"time"
)

func (s *Store) SeedCatalog() error {
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM resource_sku`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if err := s.seedSKUs(); err != nil {
			return err
		}
	}
	return s.seedPrices()
}

func (s *Store) seedSKUs() error {
	tokenSpec, _ := json.Marshal(map[string]any{"models": []string{"demo-gpu"}, "public_model": "demo-gpu"})
	gpuSpec, _ := json.Marshal(map[string]any{"gpu_type": "sim-A100", "gpu_count": 1, "model": "demo-gpu"})
	storageSpec, _ := json.Marshal(map[string]any{"capacity_gb": 100, "stock": 50})
	netSpec, _ := json.Marshal(map[string]any{"bandwidth_mbps": 1000, "stock": 50})

	type row struct {
		code, name, typ, delivery, billing string
		spec                               []byte
	}
	skus := []row{
		{"sku-token-chat", "对话 Token 能力", TypeToken, "entitlement", BillMetered, tokenSpec},
		{"sku-gpu-a100", "GPU A100 实例", TypeCompute, "provisioned", BillMetered, gpuSpec},
		{"sku-storage-100g", "对象存储 100GB", TypeStorage, "provisioned", BillSubscription, storageSpec},
		{"sku-net-1g", "内网 1Gbps", TypeNetwork, "provisioned", BillSubscription, netSpec},
	}
	ids := map[string]int64{}
	for _, sku := range skus {
		res, err := s.DB.Exec(`
			INSERT INTO resource_sku (sku_code, name, resource_type, delivery_mode, spec_json, billing_mode, status)
			VALUES (?, ?, ?, ?, ?, ?, 'on_sale')`,
			sku.code, sku.name, sku.typ, sku.delivery, sku.spec, sku.billing)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		ids[sku.code] = id
	}

	if _, err := s.DB.Exec(`
		INSERT INTO bundle_resource_mapping (source_sku_id, target_sku_id, relation_type, binding_rule, enabled)
		VALUES (?, ?, 'must_bind', 'GPU 实例必须绑定网络，才能连通推理入口', 1),
		       (?, ?, 'must_bind', 'GPU 实例必须绑定存储，用于模型与日志落盘', 1)`,
		ids["sku-gpu-a100"], ids["sku-net-1g"],
		ids["sku-gpu-a100"], ids["sku-storage-100g"]); err != nil {
		return err
	}

	res, err := s.DB.Exec(`
		INSERT INTO bundle (name, bundle_type, duration_months, price_mode, status)
		VALUES ('GPU 工作站', 'standard', 1, 'sum', 'on_sale')`)
	if err != nil {
		return err
	}
	bundleID, _ := res.LastInsertId()
	for _, code := range []string{"sku-gpu-a100", "sku-storage-100g", "sku-net-1g"} {
		if _, err := s.DB.Exec(`INSERT INTO bundle_item (bundle_id, sku_id, quantity) VALUES (?, ?, 1)`, bundleID, ids[code]); err != nil {
			return err
		}
	}

	return s.seedPrices()
}

func (s *Store) seedPrices() error {
	now := time.Now()
	type price struct {
		model, sku, inP, outP, unit string
	}
	rows := []price{
		{"sku-token-chat", "sku-token-chat", "0.00200000", "0.00800000", ""},
		{"sku-gpu-a100", "sku-gpu-a100", "0", "0", "0.00010000"},
		{"sku-storage-100g", "sku-storage-100g", "0", "0", "10.00000000"},
		{"sku-net-1g", "sku-net-1g", "0", "0", "5.00000000"},
	}
	for _, p := range rows {
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM price_plan WHERE sku_code = ? AND status = 'published'`, p.sku).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		var unit any
		if p.unit != "" {
			unit = p.unit
		}
		if _, err := s.DB.Exec(`
			INSERT INTO price_plan (public_model, sku_code, currency, input_price, output_price, unit_price, version, status, effective_from)
			VALUES (?, ?, 'CNY', ?, ?, ?, 1, 'published', ?)`,
			p.model, p.sku, p.inP, p.outP, unit, now); err != nil && !isDup(err) {
			return err
		}
	}
	return nil
}

func (s *Store) SKUCount() (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM resource_sku`).Scan(&n)
	if err != nil && err != sql.ErrNoRows {
		return 0, err
	}
	return n, nil
}
