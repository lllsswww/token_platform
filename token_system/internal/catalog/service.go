package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"token_system/internal/notify"

	"github.com/shopspring/decimal"
)

type Service struct {
	Store   *Store
	Compute ComputeAlloc
	Storage StorageProvider
	Network NetworkProvider
	Orders  OrderSource
	Billing MeterCharger
	Credits CreditGranter
	Notices *notify.Service
	Now     func() time.Time
}

func NewService(store *Store) *Service {
	return &Service{
		Store:   store,
		Storage: FakeStorage{},
		Network: FakeNetwork{},
		Now:     time.Now,
	}
}

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

type SKUWrite struct {
	SKUCode       string          `json:"sku_code"`
	Name          string          `json:"name"`
	ResourceType  string          `json:"resource_type"`
	DeliveryMode  string          `json:"delivery_mode"`
	Spec          json.RawMessage `json:"spec"`
	BillingMode   string          `json:"billing_mode"`
	BillUnit      string          `json:"bill_unit"`
	Status        string          `json:"status"`
	Audience      string          `json:"audience"`
	DeliveryReady *bool           `json:"delivery_ready"`
	EffectiveFrom string          `json:"effective_from"`
	EffectiveTo   string          `json:"effective_to"`
}

func (s *Service) ListCatalog(ctx context.Context, resourceType, status string) ([]SKU, error) {
	items, err := s.Store.ListSKUs(ctx, resourceType, status)
	if err != nil {
		return nil, err
	}
	maps, err := s.Store.ListMappings(ctx, true)
	if err != nil {
		return nil, err
	}
	prices, _ := s.Store.CurrentSKUPrices(ctx, s.now())
	kept := items[:0]
	for i := range items {
		if items[i].ResourceType == TypeToken {
			continue
		}
		kept = append(kept, items[i])
	}
	items = kept
	for i := range items {
		items[i].BindHints = BindHintsFor(items[i].SKUCode, maps)
		if p, ok := prices[items[i].SKUCode]; ok {
			items[i].Price = &p
		} else {
			items[i].Price = &DisplayPrice{HasPublished: false, BillingMode: items[i].BillingMode, PriceHint: "尚未发布价格，改价请到价格页"}
		}
		items[i].Inventory = s.inventoryOf(ctx, items[i])
		s.attachSKURefs(ctx, &items[i])
	}
	return items, nil
}

func (s *Service) GetSKU(ctx context.Context, id int64) (SKU, error) {
	sku, err := s.Store.GetSKU(ctx, id)
	if err != nil {
		return SKU{}, err
	}
	maps, _ := s.Store.ListMappings(ctx, true)
	sku.BindHints = BindHintsFor(sku.SKUCode, maps)
	prices, _ := s.Store.CurrentSKUPrices(ctx, s.now())
	if p, ok := prices[sku.SKUCode]; ok {
		sku.Price = &p
	}
	sku.Inventory = s.inventoryOf(ctx, sku)
	s.attachSKURefs(ctx, &sku)
	return sku, nil
}

func (s *Service) attachSKURefs(ctx context.Context, sku *SKU) {
	if s == nil || s.Store == nil || sku == nil {
		return
	}
	b, m, inst, o, err := s.Store.SKURefCounts(ctx, sku.ID, sku.SKUCode)
	if err != nil {
		return
	}
	live, err := s.Store.CountLiveInstances(ctx, sku.SKUCode)
	if err != nil {
		return
	}
	sku.Refs = &SKURefs{Bundles: b, Mappings: m, Instances: inst, Live: live, Orders: o}
	sku.Deletable = skuDeleteBlock(b, m, live) == ""
}

func (s *Service) CreateSKU(ctx context.Context, in SKUWrite) (SKU, error) {
	sku, err := parseSKUWrite(in)
	if err != nil {
		return SKU{}, err
	}
	s.applyDeliveryReady(&sku, nil, in.DeliveryReady)
	if err := s.bindSaleSpec(ctx, &sku); err != nil {
		return SKU{}, err
	}
	id, err := s.Store.InsertSKU(ctx, sku)
	if err != nil {
		return SKU{}, err
	}
	return s.GetSKU(ctx, id)
}

func (s *Service) UpdateSKU(ctx context.Context, id int64, in SKUWrite) (SKU, error) {
	cur, err := s.Store.GetSKU(ctx, id)
	if err != nil {
		return SKU{}, err
	}
	sku, err := parseSKUWrite(in)
	if err != nil {
		return SKU{}, err
	}
	if sku.SKUCode == "" {
		sku.SKUCode = cur.SKUCode
	}
	bundles, mappings, instances, orders, err := s.Store.SKURefCounts(ctx, cur.ID, cur.SKUCode)
	if err != nil {
		return SKU{}, err
	}
	if sku.SKUCode != cur.SKUCode && (bundles > 0 || mappings > 0 || instances > 0 || orders > 0) {
		return SKU{}, fmt.Errorf("%w: 已有引用，不能修改 sku_code", ErrInUse)
	}
	if (sku.ResourceType != cur.ResourceType || sku.BillingMode != cur.BillingMode) && (instances > 0 || orders > 0) {
		return SKU{}, fmt.Errorf("%w: 已有订单或实例，不能修改类型或计费方式", ErrInUse)
	}
	s.applyDeliveryReady(&sku, &cur, in.DeliveryReady)
	if err := s.bindSaleSpec(ctx, &sku); err != nil {
		return SKU{}, err
	}
	sku.ID = id
	if sku.SKUCode != cur.SKUCode {
		if _, err := s.Store.DB.ExecContext(ctx, `UPDATE price_plan SET sku_code = ? WHERE sku_code = ?`, sku.SKUCode, cur.SKUCode); err != nil {
			return SKU{}, err
		}
	}
	if err := s.Store.UpdateSKU(ctx, sku); err != nil {
		return SKU{}, err
	}
	return s.GetSKU(ctx, id)
}

// applyDeliveryReady defaults Fake storage/network SKUs to unsellable unless platform sets true.
func (s *Service) applyDeliveryReady(sku *SKU, cur *SKU, explicit *bool) {
	if explicit != nil {
		sku.DeliveryReady = *explicit
		return
	}
	if cur != nil {
		sku.DeliveryReady = cur.DeliveryReady
		return
	}
	fake := false
	switch sku.ResourceType {
	case TypeStorage:
		_, fake = s.Storage.(FakeStorage)
	case TypeNetwork:
		_, fake = s.Network.(FakeNetwork)
	}
	sku.DeliveryReady = !fake
}

func (s *Service) DeleteSKU(ctx context.Context, id int64) error {
	cur, err := s.Store.GetSKU(ctx, id)
	if err != nil {
		return err
	}
	bundles, mappings, _, _, err := s.Store.SKURefCounts(ctx, cur.ID, cur.SKUCode)
	if err != nil {
		return err
	}
	live, err := s.Store.CountLiveInstances(ctx, cur.SKUCode)
	if err != nil {
		return err
	}
	if msg := skuDeleteBlock(bundles, mappings, live); msg != "" {
		return fmt.Errorf("%w: %s", ErrInUse, msg)
	}
	if _, err := s.Store.DB.ExecContext(ctx, `UPDATE order_item SET sku_id = NULL WHERE sku_id = ?`, cur.ID); err != nil {
		return err
	}
	return s.Store.DeleteSKU(ctx, id)
}

type SaleTargets struct {
	Models []string     `json:"models"`
	Pools  []PoolTarget `json:"pools"`
}

func (s *Service) SaleTargets(ctx context.Context) (SaleTargets, error) {
	models, err := s.Store.EnabledPublicModels(ctx)
	if err != nil {
		return SaleTargets{}, err
	}
	pools, err := s.Store.ActiveComputePools(ctx)
	if err != nil {
		return SaleTargets{}, err
	}
	if models == nil {
		models = []string{}
	}
	if pools == nil {
		pools = []PoolTarget{}
	}
	return SaleTargets{Models: models, Pools: pools}, nil
}

func (s *Service) bindSaleSpec(ctx context.Context, sku *SKU) error {
	if sku.Status != StatusOnSale {
		if len(sku.SpecJSON) == 0 {
			sku.SpecJSON = json.RawMessage(`{}`)
		}
		return nil
	}
	models, err := s.Store.EnabledPublicModels(ctx)
	if err != nil {
		return err
	}
	pools, err := s.Store.ActiveComputePools(ctx)
	if err != nil {
		return err
	}
	bound, err := BindOnSaleSpec(sku.ResourceType, sku.SpecJSON, models, pools)
	if err != nil {
		return err
	}
	sku.SpecJSON = bound
	return nil
}

func skuDeleteBlock(bundles, mappings, live int) string {
	if live > 0 {
		return "还有未释放的资源。请到「我的资源」把状态筛成全部，对运行中或失败的实例点「释放」，然后再删除这个 SKU"
	}
	if bundles > 0 || mappings > 0 {
		return "还在套餐或绑定规则里。请先从套餐、绑定规则中去掉，再删除"
	}
	return ""
}

func parseSKUWrite(in SKUWrite) (SKU, error) {
	code := strings.TrimSpace(in.SKUCode)
	name := strings.TrimSpace(in.Name)
	typ := strings.ToLower(strings.TrimSpace(in.ResourceType))
	if code == "" || name == "" {
		return SKU{}, fmt.Errorf("%w: sku_code and name are required", ErrInvalid)
	}
	if typ == TypeToken {
		return SKU{}, fmt.Errorf("%w: token 商品不再上架", ErrInvalid)
	}
	switch typ {
	case TypeCompute, TypeStorage, TypeNetwork:
	default:
		return SKU{}, fmt.Errorf("%w: resource_type must be compute/storage/network", ErrInvalid)
	}
	mode := strings.TrimSpace(in.BillingMode)
	if mode == "" {
		if typ == TypeCompute {
			mode = BillMetered
		} else {
			mode = BillSubscription
		}
	}
	if mode != BillMetered && mode != BillSubscription {
		return SKU{}, fmt.Errorf("%w: billing_mode must be metered or subscription", ErrInvalid)
	}
	if (typ == TypeStorage || typ == TypeNetwork) && mode == BillMetered {
		mode = BillSubscription
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = StatusOnSale
	}
	if status != StatusOnSale && status != StatusOffSale {
		return SKU{}, fmt.Errorf("%w: status must be on_sale or off_sale", ErrInvalid)
	}
	delivery := "provisioned"
	sku := SKU{
		SKUCode:       code,
		Name:          name,
		ResourceType:  typ,
		DeliveryMode:  delivery,
		SpecJSON:      in.Spec,
		BillingMode:   mode,
		BillUnit:      NormalizeBillUnit(in.BillUnit, typ, mode),
		Status:        status,
		Audience:      NormalizeAudience(in.Audience),
		DeliveryReady: true,
	}
	if t, err := parseTime(in.EffectiveFrom); err == nil && !t.IsZero() {
		sku.EffectiveFrom = t
		sku.HasFrom = true
	}
	if t, err := parseTime(in.EffectiveTo); err == nil && !t.IsZero() {
		sku.EffectiveTo = t
		sku.HasTo = true
	}
	return sku, nil
}

type BundleWrite struct {
	Name           string            `json:"name"`
	BundleType     string            `json:"bundle_type"`
	DurationMonths int               `json:"duration_months"`
	PriceMode      string            `json:"price_mode"`
	Status         string            `json:"status"`
	TenantTier     string            `json:"tenant_tier"`
	Items          []BundleItemWrite `json:"items"`
}

type BundleItemWrite struct {
	SKUID       int64  `json:"sku_id"`
	SKUCode     string `json:"sku_code"`
	Quantity    string `json:"quantity"`
	BindingRule string `json:"binding_rule"`
	Price       string `json:"price"`
}

func (s *Service) ListBundles(ctx context.Context) ([]Bundle, error) {
	items, err := s.Store.ListBundles(ctx)
	if err != nil {
		return nil, err
	}
	maps, _ := s.Store.ListMappings(ctx, true)
	prices, _ := s.Store.CurrentSKUPrices(ctx, s.now())
	for i := range items {
		items[i].BindHints = bundleHints(items[i], maps)
		items[i].ToDTO()
		_ = prices
	}
	return items, nil
}

func bundleHints(b Bundle, maps []Mapping) []BindHint {
	seen := map[string]struct{}{}
	out := make([]BindHint, 0)
	for _, it := range b.Items {
		for _, h := range BindHintsFor(it.SKUCode, maps) {
			key := h.Relation + ":" + h.TargetCode
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, h)
		}
	}
	return out
}

func (s *Service) CreateBundle(ctx context.Context, in BundleWrite) (Bundle, error) {
	b, err := s.parseBundleWrite(ctx, in)
	if err != nil {
		return Bundle{}, err
	}
	id, err := s.Store.InsertBundle(ctx, b)
	if err != nil {
		return Bundle{}, err
	}
	return s.Store.GetBundle(ctx, id)
}

func (s *Service) UpdateBundle(ctx context.Context, id int64, in BundleWrite) (Bundle, error) {
	if _, err := s.Store.GetBundle(ctx, id); err != nil {
		return Bundle{}, err
	}
	b, err := s.parseBundleWrite(ctx, in)
	if err != nil {
		return Bundle{}, err
	}
	b.ID = id
	if err := s.Store.UpdateBundle(ctx, b); err != nil {
		return Bundle{}, err
	}
	return s.Store.GetBundle(ctx, id)
}

func (s *Service) parseBundleWrite(ctx context.Context, in BundleWrite) (Bundle, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Bundle{}, fmt.Errorf("%w: name is required", ErrInvalid)
	}
	typ := strings.TrimSpace(in.BundleType)
	if typ == "" {
		typ = BundleStandard
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = StatusOnSale
	}
	mode := strings.TrimSpace(in.PriceMode)
	if mode == "" {
		mode = "sum"
	}
	b := Bundle{
		Name:       name,
		BundleType: typ,
		PriceMode:  mode,
		Status:     status,
		TenantTier: strings.TrimSpace(in.TenantTier),
	}
	if in.DurationMonths > 0 {
		b.DurationMonths = in.DurationMonths
		b.HasDuration = true
	}
	for _, it := range in.Items {
		sku, err := s.resolveSKU(ctx, it.SKUID, it.SKUCode)
		if err != nil {
			return Bundle{}, err
		}
		if sku.ResourceType == TypeToken {
			return Bundle{}, fmt.Errorf("%w: 套餐不能包含 token 商品", ErrInvalid)
		}
		qty := decimal.NewFromInt(1)
		if strings.TrimSpace(it.Quantity) != "" {
			q, err := decimal.NewFromString(it.Quantity)
			if err != nil || q.LessThanOrEqual(decimal.Zero) {
				return Bundle{}, fmt.Errorf("%w: invalid quantity", ErrInvalid)
			}
			qty = q
		}
		row := BundleItem{
			SKUID:       sku.ID,
			SKUCode:     sku.SKUCode,
			Quantity:    qty,
			BindingRule: it.BindingRule,
		}
		if strings.TrimSpace(it.Price) != "" {
			p, err := decimal.NewFromString(it.Price)
			if err != nil {
				return Bundle{}, fmt.Errorf("%w: invalid display price", ErrInvalid)
			}
			row.Price = p
			row.HasPrice = true
		}
		b.Items = append(b.Items, row)
	}
	if len(b.Items) == 0 {
		return Bundle{}, fmt.Errorf("%w: bundle items required", ErrInvalid)
	}
	return b, nil
}

func (s *Service) resolveSKU(ctx context.Context, id int64, code string) (SKU, error) {
	if id > 0 {
		return s.Store.GetSKU(ctx, id)
	}
	if strings.TrimSpace(code) != "" {
		return s.Store.GetSKUByCode(ctx, code)
	}
	return SKU{}, fmt.Errorf("%w: sku_id or sku_code required", ErrInvalid)
}

type MappingWrite struct {
	SourceSKUID  int64  `json:"source_sku_id"`
	SourceCode   string `json:"source_sku_code"`
	TargetSKUID  int64  `json:"target_sku_id"`
	TargetCode   string `json:"target_sku_code"`
	RelationType string `json:"relation_type"`
	BindingRule  string `json:"binding_rule"`
	Enabled      *bool  `json:"enabled"`
}

func (s *Service) ListMappings(ctx context.Context) ([]Mapping, error) {
	return s.Store.ListMappings(ctx, false)
}

func (s *Service) CreateMapping(ctx context.Context, in MappingWrite) (Mapping, error) {
	m, err := s.parseMapping(ctx, in)
	if err != nil {
		return Mapping{}, err
	}
	id, err := s.Store.InsertMapping(ctx, m)
	if err != nil {
		return Mapping{}, err
	}
	m.ID = id
	return m, nil
}

func (s *Service) UpdateMapping(ctx context.Context, id int64, in MappingWrite) (Mapping, error) {
	m, err := s.parseMapping(ctx, in)
	if err != nil {
		return Mapping{}, err
	}
	m.ID = id
	if err := s.Store.UpdateMapping(ctx, m); err != nil {
		return Mapping{}, err
	}
	return m, nil
}

func (s *Service) parseMapping(ctx context.Context, in MappingWrite) (Mapping, error) {
	src, err := s.resolveSKU(ctx, in.SourceSKUID, in.SourceCode)
	if err != nil {
		return Mapping{}, err
	}
	dst, err := s.resolveSKU(ctx, in.TargetSKUID, in.TargetCode)
	if err != nil {
		return Mapping{}, err
	}
	rel := strings.TrimSpace(in.RelationType)
	if rel != RelMustBind && rel != RelContains {
		return Mapping{}, fmt.Errorf("%w: relation_type must be must_bind or contains", ErrInvalid)
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	return Mapping{
		SourceSKUID:  src.ID,
		SourceCode:   src.SKUCode,
		TargetSKUID:  dst.ID,
		TargetCode:   dst.SKUCode,
		RelationType: rel,
		BindingRule:  in.BindingRule,
		Enabled:      enabled,
	}, nil
}

func (s *Service) PreviewPlan(ctx context.Context, codes []string, bundleID int64) ([]PlanItem, error) {
	return s.PreviewPlanWithQty(ctx, codes, nil, bundleID)
}

func (s *Service) PreviewPlanWithQty(ctx context.Context, codes []string, qtyByCode map[string]decimal.Decimal, bundleID int64) ([]PlanItem, error) {
	skus, err := s.Store.ListSKUs(ctx, "", "")
	if err != nil {
		return nil, err
	}
	maps, err := s.Store.ListMappings(ctx, true)
	if err != nil {
		return nil, err
	}
	plan := make([]PlanItem, 0)
	if bundleID > 0 {
		b, err := s.Store.GetBundle(ctx, bundleID)
		if err != nil {
			return nil, err
		}
		if b.Status == StatusOffSale {
			return nil, ErrOffShelf
		}
		for _, it := range b.Items {
			plan = append(plan, PlanItem{
				SKUID: it.SKUID, SKUCode: it.SKUCode, Name: it.SKUName, ResourceType: it.Type,
				Quantity: it.Quantity, SpecJSON: nil,
			})
		}
	}
	for _, code := range codes {
		sku, err := s.Store.GetSKUByCode(ctx, code)
		if err != nil {
			return nil, err
		}
		q := decimal.NewFromInt(1)
		if qtyByCode != nil {
			if v, ok := qtyByCode[sku.SKUCode]; ok && v.GreaterThan(decimal.Zero) {
				q = v
			}
		}
		plan = append(plan, PlanItem{
			SKUID: sku.ID, SKUCode: sku.SKUCode, Name: sku.Name, ResourceType: sku.ResourceType,
			BillingMode: sku.BillingMode, Quantity: q, SpecJSON: sku.SpecJSON,
		})
	}
	plan = ExpandMustBind(plan, skus, maps)
	if err := ValidateBinding(plan, maps); err != nil {
		return nil, err
	}
	prices, _ := s.Store.CurrentSKUPrices(ctx, s.now())
	byCode := map[string]SKU{}
	for _, sku := range skus {
		byCode[sku.SKUCode] = sku
	}
	for i := range plan {
		if sku, ok := byCode[plan[i].SKUCode]; ok {
			plan[i].BillingMode = sku.BillingMode
			plan[i].SpecJSON = sku.SpecJSON
			plan[i].Name = sku.Name
			plan[i].ResourceType = sku.ResourceType
			if sku.ResourceType == TypeToken {
				return nil, fmt.Errorf("%w: token 商品不再出售", ErrInvalid)
			}
			if sku.Status == StatusOffSale || !withinSaleWindow(sku, s.now()) {
				return nil, fmt.Errorf("%w: %s", ErrOffShelf, sku.SKUCode)
			}
			if !sku.DeliveryReady {
				return nil, fmt.Errorf("%w: %s", ErrNotDeliveryReady, sku.SKUCode)
			}
			inv := s.inventoryOf(ctx, sku)
			if inv != nil && !inv.Unlimited && inv.Available < capacityNeed(sku, plan[i].Quantity) {
				return nil, fmt.Errorf("%w: %s", ErrInventory, sku.SKUCode)
			}
		}
		if p, ok := prices[plan[i].SKUCode]; ok {
			plan[i].UnitPrice = CheckoutUnit(plan[i].BillingMode, p)
			if plan[i].Quantity.IsZero() {
				plan[i].Quantity = decimal.NewFromInt(1)
			}
			plan[i].Amount = plan[i].UnitPrice.Mul(plan[i].Quantity)
			plan[i].UnitPriceStr = plan[i].UnitPrice.StringFixed(8)
			plan[i].AmountStr = plan[i].Amount.StringFixed(8)
		} else if plan[i].BillingMode == BillSubscription {
			return nil, fmt.Errorf("%w: %s has no published price", ErrOffShelf, plan[i].SKUCode)
		}
		plan[i].QuantityStr = plan[i].Quantity.String()
	}
	return plan, nil
}

func withinSaleWindow(sku SKU, now time.Time) bool {
	if sku.HasFrom && now.Before(sku.EffectiveFrom) {
		return false
	}
	if sku.HasTo && now.After(sku.EffectiveTo) {
		return false
	}
	return true
}

func capacityNeed(sku SKU, qty decimal.Decimal) int {
	n := 1
	if qty.GreaterThan(decimal.NewFromInt(1)) {
		n = int(qty.IntPart())
	}
	if n < 1 {
		n = 1
	}
	if sku.ResourceType == TypeCompute {
		if gpu := ParseSpec(sku.SpecJSON).GPUCount; gpu > 0 {
			return gpu
		}
	}
	return n
}

func (s *Service) inventoryOf(ctx context.Context, sku SKU) *InventoryView {
	spec := ParseSpec(sku.SpecJSON)
	switch sku.ResourceType {
	case TypeCompute:
		view := &InventoryView{Kind: "gpu"}
		var row *sql.Row
		if spec.PoolID > 0 {
			row = s.Store.DB.QueryRowContext(ctx, `
				SELECT p.capacity,
				       IFNULL((SELECT SUM(i.gpu_count) FROM compute_instance i WHERE i.pool_id = p.id AND i.status IN ('creating','running')), 0)
				FROM compute_pool p
				WHERE p.id = ? AND p.status = 'active'`, spec.PoolID)
		} else {
			row = s.Store.DB.QueryRowContext(ctx, `
				SELECT p.capacity,
				       IFNULL((SELECT SUM(i.gpu_count) FROM compute_instance i WHERE i.pool_id = p.id AND i.status IN ('creating','running')), 0)
				FROM compute_pool p
				WHERE p.status = 'active'
				ORDER BY CASE WHEN ? <> '' AND p.gpu_type = ? THEN 0 ELSE 1 END, p.id ASC
				LIMIT 1`, spec.GPUType, spec.GPUType)
		}
		if err := row.Scan(&view.Capacity, &view.Used); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				view.Unlimited = true
				return view
			}
			view.Available = 0
			return view
		}
		view.Available = view.Capacity - view.Used
		if view.Available < 0 {
			view.Available = 0
		}
		return view
	default:
		if spec.Stock == nil {
			return &InventoryView{Kind: "stock", Unlimited: true}
		}
		var used int
		_ = s.Store.DB.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM resource_instance
			WHERE sku_code = ? AND status IN (?, ?)`, sku.SKUCode, InstCreating, InstRunning).Scan(&used)
		remain := *spec.Stock
		if remain < 0 {
			remain = 0
		}
		return &InventoryView{Kind: "stock", Capacity: remain + used, Used: used, Available: remain}
	}
}

func parseTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
}
