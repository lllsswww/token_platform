package catalog

import (
	"database/sql"
	"encoding/json"
	"strings"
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
	if err := s.seedPrices(); err != nil {
		return err
	}
	if err := s.seedBundleScenarios(); err != nil {
		return err
	}
	return s.alignSeedGPUPool()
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

func (s *Store) seedSKUs() error {
	gpuSpec, _ := json.Marshal(map[string]any{"gpu_type": "sim-A100", "gpu_count": 1, "model": "demo-gpu"})
	storageSpec, _ := json.Marshal(map[string]any{"capacity_gb": 100, "stock": 50})
	netSpec, _ := json.Marshal(map[string]any{"bandwidth_mbps": 1000, "stock": 50})

	type row struct {
		code, name, typ, delivery, billing, unit string
		spec                                     []byte
	}
	skus := []row{
		{"sku-gpu-a100", "GPU A100 实例", TypeCompute, "provisioned", BillMetered, UnitGPUSecond, gpuSpec},
		{"sku-storage-100g", "对象存储 100GB", TypeStorage, "provisioned", BillSubscription, UnitGBMonth, storageSpec},
		{"sku-net-1g", "内网 1Gbps", TypeNetwork, "provisioned", BillSubscription, UnitMonth, netSpec},
	}
	ids := map[string]int64{}
	for _, sku := range skus {
		ready := 1
		if sku.typ == TypeStorage || sku.typ == TypeNetwork {
			ready = 0
		}
		res, err := s.DB.Exec(`
			INSERT INTO resource_sku (sku_code, name, resource_type, delivery_mode, spec_json, billing_mode, bill_unit, status, delivery_ready)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'on_sale', ?)`,
			sku.code, sku.name, sku.typ, sku.delivery, sku.spec, sku.billing, sku.unit, ready)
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
		INSERT INTO bundle (name, bundle_type, duration_months, price_mode, status, scenario_code)
		VALUES ('GPU 工作站', 'standard', 1, 'sum', 'on_sale', 'inference')`)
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
		{"demo-gpu", "", "0.00200000", "0.00800000", ""},
		{"sku-gpu-a100", "sku-gpu-a100", "0", "0", "0.00010000"},
		{"sku-storage-100g", "sku-storage-100g", "0", "0", "10.00000000"},
		{"sku-net-1g", "sku-net-1g", "0", "0", "5.00000000"},
	}
	for _, p := range rows {
		var n int
		var err error
		if p.sku == "" {
			err = s.DB.QueryRow(`SELECT COUNT(*) FROM price_plan WHERE public_model = ? AND status = 'published'`, p.model).Scan(&n)
		} else {
			err = s.DB.QueryRow(`SELECT COUNT(*) FROM price_plan WHERE sku_code = ? AND status = 'published'`, p.sku).Scan(&n)
		}
		if err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		var unit any
		if p.unit != "" {
			unit = p.unit
		}
		var sku any
		if p.sku != "" {
			sku = p.sku
		}
		if _, err := s.DB.Exec(`
			INSERT INTO price_plan (public_model, sku_code, currency, input_price, output_price, unit_price, version, status, effective_from)
			VALUES (?, ?, 'CNY', ?, ?, ?, 1, 'published', ?)`,
			p.model, sku, p.inP, p.outP, unit, now); err != nil && !isDup(err) {
			return err
		}
	}
	if err := s.alignSeedTokenPrice(); err != nil {
		return err
	}
	return nil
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

func (s *Store) alignSeedGPUPool() error {
	var raw []byte
	err := s.DB.QueryRow(`SELECT spec_json FROM resource_sku WHERE sku_code = 'sku-gpu-a100'`).Scan(&raw)
	if err != nil {
		return nil
	}
	spec := ParseSpec(raw)
	if spec.PoolID > 0 {
		return nil
	}
	var id int64
	var gpu string
	err = s.DB.QueryRow(`
		SELECT id, gpu_type FROM compute_pool
		WHERE status = 'active'
		ORDER BY (gpu_type = ?) DESC, id ASC
		LIMIT 1`, spec.GPUType).Scan(&id, &gpu)
	if err != nil {
		return nil
	}
	obj := specObject(raw)
	obj["pool_id"] = id
	obj["gpu_type"] = gpu
	if spec.GPUCount <= 0 {
		obj["gpu_count"] = 1
	}
	if strings.TrimSpace(spec.Model) == "" && strings.TrimSpace(spec.PublicModel) == "" {
		obj["model"] = "demo-gpu"
		obj["public_model"] = "demo-gpu"
	}
	body, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`UPDATE resource_sku SET spec_json = ? WHERE sku_code = 'sku-gpu-a100' AND spec_json = ?`, body, raw)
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
