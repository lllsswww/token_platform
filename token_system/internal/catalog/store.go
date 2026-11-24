package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type Store struct {
	DB *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{DB: db}
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Store) ListSKUs(ctx context.Context, resourceType, status string) ([]SKU, error) {
	q := skuSelect + ` WHERE 1=1`
	args := []any{}
	if resourceType != "" {
		q += ` AND s.resource_type = ?`
		args = append(args, resourceType)
	}
	if status != "" {
		q += ` AND s.status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY s.resource_type ASC, s.id ASC`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SKU, 0)
	for rows.Next() {
		sku, err := scanSKU(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sku)
	}
	return out, rows.Err()
}

func (s *Store) GetSKU(ctx context.Context, id int64) (SKU, error) {
	return scanSKU(s.DB.QueryRowContext(ctx, skuSelect+` WHERE s.id = ?`, id))
}

func (s *Store) GetSKUByCode(ctx context.Context, code string) (SKU, error) {
	return scanSKU(s.DB.QueryRowContext(ctx, skuSelect+` WHERE s.sku_code = ?`, strings.TrimSpace(code)))
}

func (s *Store) InsertSKU(ctx context.Context, in SKU) (int64, error) {
	ready := 0
	if in.DeliveryReady {
		ready = 1
	}
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO resource_sku (sku_code, name, resource_type, delivery_mode, spec_json, billing_mode, bill_unit, status, audience, delivery_ready, effective_from, effective_to)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.SKUCode, in.Name, in.ResourceType, in.DeliveryMode, nullJSON(in.SpecJSON), in.BillingMode, in.BillUnit, in.Status, NormalizeAudience(in.Audience), ready,
		nullTime(in.HasFrom, in.EffectiveFrom), nullTime(in.HasTo, in.EffectiveTo))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateSKU(ctx context.Context, in SKU) error {
	ready := 0
	if in.DeliveryReady {
		ready = 1
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE resource_sku
		SET name = ?, resource_type = ?, delivery_mode = ?, spec_json = ?, billing_mode = ?, bill_unit = ?, status = ?,
		    audience = ?, delivery_ready = ?, effective_from = ?, effective_to = ?
		WHERE id = ?`,
		in.Name, in.ResourceType, in.DeliveryMode, nullJSON(in.SpecJSON), in.BillingMode, in.BillUnit, in.Status, NormalizeAudience(in.Audience), ready,
		nullTime(in.HasFrom, in.EffectiveFrom), nullTime(in.HasTo, in.EffectiveTo), in.ID)
	return err
}

func (s *Store) UpdateSKUSpec(ctx context.Context, tx *sql.Tx, id int64, spec json.RawMessage) error {
	_, err := tx.ExecContext(ctx, `UPDATE resource_sku SET spec_json = ? WHERE id = ?`, nullJSON(spec), id)
	return err
}

func (s *Store) SKURefCounts(ctx context.Context, id int64, code string) (bundles, mappings, instances, orders int, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM bundle_item WHERE sku_id = ?`, id).Scan(&bundles)
	if err != nil {
		return
	}
	err = s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM bundle_resource_mapping WHERE source_sku_id = ? OR target_sku_id = ?`, id, id).Scan(&mappings)
	if err != nil {
		return
	}
	err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resource_instance WHERE sku_code = ?`, code).Scan(&instances)
	if err != nil {
		return
	}
	err = s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM order_item WHERE sku_id = ? OR sku_code = ?`, id, code).Scan(&orders)
	return
}

func (s *Store) CountLiveInstances(ctx context.Context, code string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM resource_instance
		WHERE sku_code = ? AND status <> ?`, code, InstReleased).Scan(&n)
	return n, err
}

func (s *Store) DeleteSKU(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM resource_sku WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListMappings(ctx context.Context, enabledOnly bool) ([]Mapping, error) {
	q := mappingSelect + ` WHERE 1=1`
	args := []any{}
	if enabledOnly {
		q += ` AND m.enabled = 1`
	}
	q += ` ORDER BY m.id ASC`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Mapping, 0)
	for rows.Next() {
		m, err := scanMapping(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) InsertMapping(ctx context.Context, in Mapping) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO bundle_resource_mapping (source_sku_id, target_sku_id, relation_type, binding_rule, enabled)
		VALUES (?, ?, ?, ?, ?)`,
		in.SourceSKUID, in.TargetSKUID, in.RelationType, nullIfEmpty(in.BindingRule), boolToInt(in.Enabled))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateMapping(ctx context.Context, in Mapping) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE bundle_resource_mapping
		SET source_sku_id = ?, target_sku_id = ?, relation_type = ?, binding_rule = ?, enabled = ?
		WHERE id = ?`,
		in.SourceSKUID, in.TargetSKUID, in.RelationType, nullIfEmpty(in.BindingRule), boolToInt(in.Enabled), in.ID)
	return err
}

func (s *Store) ListBundles(ctx context.Context) ([]Bundle, error) {
	rows, err := s.DB.QueryContext(ctx, bundleSelect+` ORDER BY b.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Bundle, 0)
	for rows.Next() {
		b, err := scanBundle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	for i := range out {
		items, err := s.listBundleItems(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Items = items
	}
	return out, rows.Err()
}

func (s *Store) GetBundle(ctx context.Context, id int64) (Bundle, error) {
	b, err := scanBundle(s.DB.QueryRowContext(ctx, bundleSelect+` WHERE b.id = ?`, id))
	if err != nil {
		return Bundle{}, err
	}
	items, err := s.listBundleItems(ctx, id)
	if err != nil {
		return Bundle{}, err
	}
	b.Items = items
	return b, nil
}

func (s *Store) InsertBundle(ctx context.Context, in Bundle) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	scenario := strings.TrimSpace(in.ScenarioCode)
	if scenario == "" {
		scenario = ScenarioGeneral
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO bundle (name, bundle_type, duration_months, price_mode, status, tenant_tier, scenario_code)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		in.Name, in.BundleType, nullInt(in.HasDuration, in.DurationMonths), in.PriceMode, in.Status, nullIfEmpty(in.TenantTier), scenario)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := replaceBundleItems(ctx, tx, id, in.Items); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

func (s *Store) UpdateBundle(ctx context.Context, in Bundle) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	scenario := strings.TrimSpace(in.ScenarioCode)
	if scenario == "" {
		scenario = ScenarioGeneral
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE bundle SET name = ?, bundle_type = ?, duration_months = ?, price_mode = ?, status = ?, tenant_tier = ?, scenario_code = ?
		WHERE id = ?`,
		in.Name, in.BundleType, nullInt(in.HasDuration, in.DurationMonths), in.PriceMode, in.Status, nullIfEmpty(in.TenantTier), scenario, in.ID); err != nil {
		return err
	}
	if err := replaceBundleItems(ctx, tx, in.ID, in.Items); err != nil {
		return err
	}
	return tx.Commit()
}

func replaceBundleItems(ctx context.Context, tx *sql.Tx, bundleID int64, items []BundleItem) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM bundle_item WHERE bundle_id = ?`, bundleID); err != nil {
		return err
	}
	for _, it := range items {
		var price any
		if it.HasPrice {
			price = it.Price.StringFixed(8)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO bundle_item (bundle_id, sku_id, quantity, binding_rule, price)
			VALUES (?, ?, ?, ?, ?)`,
			bundleID, it.SKUID, it.Quantity.String(), nullIfEmpty(it.BindingRule), price); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) listBundleItems(ctx context.Context, bundleID int64) ([]BundleItem, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT i.id, i.bundle_id, i.sku_id, s.sku_code, s.name, s.resource_type, i.quantity, IFNULL(i.binding_rule, ''), i.price
		FROM bundle_item i
		JOIN resource_sku s ON s.id = i.sku_id
		WHERE i.bundle_id = ?
		ORDER BY i.id ASC`, bundleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]BundleItem, 0)
	for rows.Next() {
		var it BundleItem
		var qty string
		var price sql.NullString
		if err := rows.Scan(&it.ID, &it.BundleID, &it.SKUID, &it.SKUCode, &it.SKUName, &it.Type, &qty, &it.BindingRule, &price); err != nil {
			return nil, err
		}
		it.Quantity = dec(qty)
		if price.Valid && price.String != "" {
			it.Price = dec(price.String)
			it.HasPrice = true
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) InsertInstance(ctx context.Context, tx queryer, in Instance) error {
	bound, _ := json.Marshal(in.BoundInstanceIDs)
	if len(in.BoundInstanceIDs) == 0 {
		bound = nil
	}
	var orderItem any
	if in.OrderItemID > 0 {
		orderItem = in.OrderItemID
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO resource_instance (instance_id, provisioning_id, order_item_id, tenant_id, sku_code, resource_type, spec_json, status, bound_instance_ids)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.InstanceID, in.ProvisioningID, orderItem, in.TenantID, in.SKUCode, in.ResourceType, nullJSON(in.SpecJSON), in.Status, nullJSON(bound))
	return err
}

func (s *Store) SetInstanceStatus(ctx context.Context, tx queryer, instanceID, status string, bound []string, released *time.Time) error {
	var boundRaw any
	if len(bound) > 0 {
		b, _ := json.Marshal(bound)
		boundRaw = b
	}
	var rel any
	if released != nil {
		rel = *released
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE resource_instance SET status = ?, bound_instance_ids = ?, released_at = ? WHERE instance_id = ?`,
		status, boundRaw, rel, instanceID)
	return err
}

// OrderAnchorCluster is the cluster an additional purchase was pinned to.
// found is false when the order has no purchase_anchor row.
func (s *Store) OrderAnchorCluster(ctx context.Context, orderNo string) (string, bool, error) {
	if s == nil || s.DB == nil || strings.TrimSpace(orderNo) == "" {
		return "", false, nil
	}
	var cluster string
	err := s.DB.QueryRowContext(ctx, `SELECT cluster_ref FROM purchase_anchor WHERE order_no = ?`, orderNo).Scan(&cluster)
	if isNoRows(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(cluster), true, nil
}

func (s *Store) GetInstance(ctx context.Context, id string) (Instance, error) {
	inst, err := scanInstance(s.DB.QueryRowContext(ctx, instanceSelect+` WHERE i.instance_id = ?`, id))
	if err != nil {
		return Instance{}, err
	}
	binds, err := s.ListBindings(ctx, id)
	if err != nil {
		return Instance{}, err
	}
	inst.Bindings = binds
	one := []Instance{inst}
	if err := s.attachClusters(ctx, one); err != nil {
		return Instance{}, err
	}
	return one[0], nil
}

func (s *Store) ResourceTenant(ctx context.Context, instanceID string) (int64, string, bool) {
	var tenantID int64
	var sku string
	err := s.DB.QueryRowContext(ctx, `
		SELECT tenant_id, sku_code FROM resource_instance WHERE instance_id = ?`, instanceID).Scan(&tenantID, &sku)
	if err != nil {
		return 0, "", false
	}
	return tenantID, sku, true
}

func (s *Store) ListInstances(ctx context.Context, f ListFilter) ([]Instance, int, error) {
	clause, args := instanceWhere(f)
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM resource_instance i WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := f.LimitOffset()
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := s.DB.QueryContext(ctx, instanceSelect+` WHERE `+clause+` ORDER BY i.created_at DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Instance, 0)
	for rows.Next() {
		inst, err := scanInstance(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, inst)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	for i := range out {
		binds, err := s.ListBindings(ctx, out[i].InstanceID)
		if err != nil {
			return nil, 0, err
		}
		out[i].Bindings = binds
	}
	if err := s.attachClusters(ctx, out); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// attachClusters fills Instance.ClusterRef: the cluster named in the instance's
// own spec, or for a GPU instance the cluster of its compute pool.
func (s *Store) attachClusters(ctx context.Context, list []Instance) error {
	byPool := map[int64][]int{}
	for i := range list {
		spec := ParseSpec(list[i].SpecJSON)
		if ref := strings.TrimSpace(spec.ClusterRef); ref != "" {
			list[i].ClusterRef = ref
			continue
		}
		if list[i].ResourceType == TypeCompute && spec.PoolID > 0 {
			byPool[spec.PoolID] = append(byPool[spec.PoolID], i)
		}
	}
	if len(byPool) == 0 {
		return nil
	}
	ids := make([]any, 0, len(byPool))
	for id := range byPool {
		ids = append(ids, id)
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, IFNULL(cluster_ref, '') FROM compute_pool WHERE id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var ref string
		if err := rows.Scan(&id, &ref); err != nil {
			return err
		}
		for _, i := range byPool[id] {
			list[i].ClusterRef = strings.TrimSpace(ref)
		}
	}
	return rows.Err()
}

func (s *Store) ListInstancesByProvisioning(ctx context.Context, provisioningID string) ([]Instance, error) {
	rows, err := s.DB.QueryContext(ctx, instanceSelect+` WHERE i.provisioning_id = ? ORDER BY i.created_at ASC`, provisioningID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Instance, 0)
	for rows.Next() {
		inst, err := scanInstance(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inst)
	}
	return out, rows.Err()
}

func (s *Store) ListRunningTokenScopes(ctx context.Context) ([]TenantScope, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT tenant_id, spec_json FROM resource_instance
		WHERE resource_type = ? AND status = ?`, TypeToken, InstRunning)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byTenant := map[int64]map[string]struct{}{}
	for rows.Next() {
		var tenantID int64
		var spec sql.NullString
		if err := rows.Scan(&tenantID, &spec); err != nil {
			return nil, err
		}
		models := ParseSpec(json.RawMessage(spec.String)).EnforcedModels()
		if len(models) == 0 {
			continue
		}
		if byTenant[tenantID] == nil {
			byTenant[tenantID] = map[string]struct{}{}
		}
		for _, m := range models {
			byTenant[tenantID][m] = struct{}{}
		}
	}
	out := make([]TenantScope, 0, len(byTenant))
	for id, set := range byTenant {
		scope := TenantScope{TenantID: id, Models: make([]string, 0, len(set))}
		for m := range set {
			scope.Models = append(scope.Models, m)
		}
		out = append(out, scope)
	}
	return out, rows.Err()
}

func (s *Store) InsertBinding(ctx context.Context, tx queryer, in Binding) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO resource_binding (instance_id, bind_type, bind_instance_id, bind_rule, product_form, status)
		VALUES (?, ?, ?, ?, ?, ?)`,
		in.InstanceID, in.BindType, in.BindInstanceID, nullIfEmpty(in.BindRule), nullIfEmpty(in.ProductForm), in.Status)
	return err
}

func (s *Store) ListBindings(ctx context.Context, instanceID string) ([]Binding, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, instance_id, bind_type, bind_instance_id, IFNULL(bind_rule, ''), IFNULL(product_form, ''), status
		FROM resource_binding WHERE instance_id = ? OR bind_instance_id = ?
		ORDER BY id ASC`, instanceID, instanceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Binding, 0)
	for rows.Next() {
		var b Binding
		if err := rows.Scan(&b.ID, &b.InstanceID, &b.BindType, &b.BindInstanceID, &b.BindRule, &b.ProductForm, &b.Status); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) DeleteBindings(ctx context.Context, tx queryer, instanceID string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM resource_binding WHERE instance_id = ? OR bind_instance_id = ?`, instanceID, instanceID)
	return err
}

func (s *Store) DeactivateBindings(ctx context.Context, tx queryer, instanceID string) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE resource_binding SET status = 'released'
		WHERE (instance_id = ? OR bind_instance_id = ?) AND status <> 'released'`, instanceID, instanceID)
	return err
}

func (s *Store) GetJob(ctx context.Context, id string) (Job, error) {
	j, err := scanJob(s.DB.QueryRowContext(ctx, jobSelect+` WHERE provisioning_id = ?`, id))
	if err != nil {
		return Job{}, err
	}
	inst, err := s.ListInstancesByProvisioning(ctx, id)
	if err != nil {
		return Job{}, err
	}
	j.Instances = inst
	return j, nil
}

func (s *Store) GetJobByOrder(ctx context.Context, orderID string) (Job, error) {
	j, err := scanJob(s.DB.QueryRowContext(ctx, jobSelect+` WHERE order_id = ?`, orderID))
	if err != nil {
		return Job{}, err
	}
	inst, err := s.ListInstancesByProvisioning(ctx, j.ProvisioningID)
	if err != nil {
		return Job{}, err
	}
	j.Instances = inst
	return j, nil
}

// maxStatusFilter bounds how many statuses one request may OR together.
const maxStatusFilter = 10

// likeEscape makes s safe to embed in a LIKE pattern that uses '!' as the
// escape character.
func likeEscape(s string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s)
}

// statusClause turns a comma separated status filter ("FAILED,PARTIAL") into
// `col = ?` or `col IN (?,?)`, with at most maxStatusFilter values. It returns
// an empty clause when the filter holds no status. Every value is a bound
// parameter.
func statusClause(col, raw string) (string, []any) {
	var statuses []string
	for _, st := range strings.Split(raw, ",") {
		if st = strings.TrimSpace(st); st != "" && len(statuses) < maxStatusFilter {
			statuses = append(statuses, st)
		}
	}
	switch len(statuses) {
	case 0:
		return "", nil
	case 1:
		return col + " = ?", []any{statuses[0]}
	}
	args := make([]any, 0, len(statuses))
	for _, st := range statuses {
		args = append(args, st)
	}
	return col + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(statuses)), ",") + ")", args
}

// instanceWhere builds the WHERE clause (without the keyword) and its arguments
// for the resource instance list. Every value is a bound parameter.
//
// The cluster filter matches the cluster the instance reports in its own spec
// (storage and network slices) or, for GPU instances, the cluster of the
// compute pool the instance sits in, since a GPU instance spec carries only the
// pool id. Comparison ignores case, like the rest of the cluster matching.
func instanceWhere(f ListFilter) (string, []any) {
	where := []string{"1=1"}
	args := []any{}
	if f.TenantID > 0 {
		where = append(where, "i.tenant_id = ?")
		args = append(args, f.TenantID)
	}
	if clause, a := statusClause("i.status", f.Status); clause != "" {
		where = append(where, clause)
		args = append(args, a...)
	}
	if f.ResourceType != "" {
		where = append(where, "i.resource_type = ?")
		args = append(args, f.ResourceType)
	}
	if code := strings.TrimSpace(f.SKUCode); code != "" {
		where = append(where, "i.sku_code = ?")
		args = append(args, code)
	}
	if ref := strings.TrimSpace(f.Cluster); ref != "" {
		where = append(where, `(LOWER(JSON_UNQUOTE(JSON_EXTRACT(i.spec_json, '$.cluster_ref'))) = LOWER(?)
			OR (i.resource_type = 'compute'
			    AND CAST(JSON_UNQUOTE(JSON_EXTRACT(i.spec_json, '$.pool_id')) AS UNSIGNED)
			        IN (SELECT p.id FROM compute_pool p WHERE LOWER(p.cluster_ref) = LOWER(?))))`)
		args = append(args, ref, ref)
	}
	if !f.From.IsZero() {
		where = append(where, "i.created_at >= ?")
		args = append(args, f.From)
	}
	if !f.To.IsZero() {
		where = append(where, "i.created_at < ?")
		args = append(args, f.To)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + likeEscape(q) + "%"
		where = append(where, "(i.instance_id LIKE ? ESCAPE '!' OR i.provisioning_id LIKE ? ESCAPE '!')")
		args = append(args, like, like)
	}
	return strings.Join(where, " AND "), args
}

// jobWhere builds the WHERE clause (without the keyword) and its arguments for
// the job list. Every value is a bound parameter.
func jobWhere(f ListFilter) (string, []any) {
	where := []string{"1=1"}
	args := []any{}
	if f.TenantID > 0 {
		where = append(where, "tenant_id = ?")
		args = append(args, f.TenantID)
	}
	if clause, a := statusClause("status", f.Status); clause != "" {
		where = append(where, clause)
		args = append(args, a...)
	}
	if !f.From.IsZero() {
		where = append(where, "created_at >= ?")
		args = append(args, f.From)
	}
	if !f.To.IsZero() {
		where = append(where, "created_at < ?")
		args = append(args, f.To)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + likeEscape(q) + "%"
		where = append(where, "(order_id LIKE ? ESCAPE '!' OR provisioning_id LIKE ? ESCAPE '!')")
		args = append(args, like, like)
	}
	return strings.Join(where, " AND "), args
}

// JobStats counts jobs per status. tenantID > 0 limits it to that tenant; the
// result does not depend on any list filter or page.
func (s *Store) JobStats(ctx context.Context, tenantID int64) (JobStats, error) {
	out := JobStats{ByStatus: map[string]int{
		JobPending: 0, JobProvisioning: 0, JobActive: 0, JobFailed: 0, JobRolledBack: 0, JobPartial: 0,
	}}
	q := `SELECT status, COUNT(*) FROM provisioning_job`
	args := []any{}
	if tenantID > 0 {
		q += ` WHERE tenant_id = ?`
		args = append(args, tenantID)
	}
	rows, err := s.DB.QueryContext(ctx, q+` GROUP BY status`, args...)
	if err != nil {
		return JobStats{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return JobStats{}, err
		}
		out.ByStatus[status] += n
		out.Total += n
	}
	return out, rows.Err()
}

// JobChange is one provisioning job whose row moved forward. The console
// stream sends only these fields; the page refetches the row for the rest.
type JobChange struct {
	ProvisioningID string    `json:"provisioning_id"`
	TenantID       int64     `json:"tenant_id"`
	Status         string    `json:"status"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// LatestJobCursor is the newest (updated_at, provisioning_id) the caller may
// see. An empty table returns the current time and an empty id, so a stream
// does not replay history. tenantID > 0 limits the cursor to that tenant.
func (s *Store) LatestJobCursor(ctx context.Context, tenantID int64) (time.Time, string, error) {
	q := `SELECT updated_at, provisioning_id FROM provisioning_job`
	args := []any{}
	if tenantID > 0 {
		q += ` WHERE tenant_id = ?`
		args = append(args, tenantID)
	}
	q += ` ORDER BY updated_at DESC, provisioning_id DESC LIMIT 1`
	var at time.Time
	var id string
	err := s.DB.QueryRowContext(ctx, q, args...).Scan(&at, &id)
	if err == sql.ErrNoRows {
		return time.Now(), "", nil
	}
	if err != nil {
		return time.Time{}, "", err
	}
	return at, id, nil
}

// JobsChangedSince returns jobs strictly after the (updated_at, provisioning_id)
// cursor, oldest first. tenantID > 0 keeps other tenants out of the result.
// The composite cursor keeps two rows that share a millisecond distinct.
func (s *Store) JobsChangedSince(ctx context.Context, after time.Time, afterID string, tenantID int64, limit int) ([]JobChange, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	q := `SELECT provisioning_id, tenant_id, status, updated_at FROM provisioning_job
		WHERE (updated_at > ? OR (updated_at = ? AND provisioning_id > ?))`
	args := []any{after, after, afterID}
	if tenantID > 0 {
		q += ` AND tenant_id = ?`
		args = append(args, tenantID)
	}
	q += ` ORDER BY updated_at ASC, provisioning_id ASC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]JobChange, 0)
	for rows.Next() {
		var ch JobChange
		if err := rows.Scan(&ch.ProvisioningID, &ch.TenantID, &ch.Status, &ch.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

// StuckJobs summarizes jobs that sit in one of statuses and have not been
// touched since before (strictly older). It is the "needs a human" signal behind
// the provisioning alert: a FAILED or PARTIAL job does not fix itself.
type StuckJobs struct {
	Count    int            `json:"count"`
	Oldest   time.Time      `json:"oldest"` // updated_at of the longest-waiting job
	ByStatus map[string]int `json:"by_status"`
}

// StuckJobs counts jobs in statuses whose updated_at is before the cut-off. An
// empty statuses list returns the zero value without touching the database.
func (s *Store) StuckJobs(ctx context.Context, statuses []string, before time.Time) (StuckJobs, error) {
	out := StuckJobs{ByStatus: map[string]int{}}
	if len(statuses) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(statuses)+1)
	for _, st := range statuses {
		args = append(args, st)
	}
	args = append(args, before)
	rows, err := s.DB.QueryContext(ctx, `
		SELECT status, COUNT(*), MIN(updated_at) FROM provisioning_job
		WHERE status IN (`+strings.TrimSuffix(strings.Repeat("?,", len(statuses)), ",")+`) AND updated_at < ?
		GROUP BY status`, args...)
	if err != nil {
		return StuckJobs{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int
		var oldest sql.NullTime
		if err := rows.Scan(&status, &n, &oldest); err != nil {
			return StuckJobs{}, err
		}
		out.ByStatus[status] += n
		out.Count += n
		if oldest.Valid && (out.Oldest.IsZero() || oldest.Time.Before(out.Oldest)) {
			out.Oldest = oldest.Time
		}
	}
	return out, rows.Err()
}

// ListDrivingJobIDs returns jobs the agent driver should keep moving.
// Oldest updates come first so one busy job does not hide the rest.
func (s *Store) ListDrivingJobIDs(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT provisioning_id FROM provisioning_job
		WHERE status IN (?, ?)
		ORDER BY updated_at ASC, provisioning_id ASC
		LIMIT ?`, JobPending, JobProvisioning, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) ListJobs(ctx context.Context, f ListFilter) ([]Job, int, error) {
	clause, args := jobWhere(f)
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM provisioning_job WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := f.LimitOffset()
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := s.DB.QueryContext(ctx, jobSelect+` WHERE `+clause+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Job, 0)
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, j)
	}
	for i := range out {
		inst, err := s.ListInstancesByProvisioning(ctx, out[i].ProvisioningID)
		if err != nil {
			return nil, 0, err
		}
		out[i].Instances = inst
	}
	return out, total, rows.Err()
}

func (s *Store) InsertJob(ctx context.Context, in Job) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO provisioning_job (provisioning_id, order_id, tenant_id, plan_json, status, retry_count)
		VALUES (?, ?, ?, ?, ?, ?)`,
		in.ProvisioningID, in.OrderID, in.TenantID, in.PlanJSON, in.Status, in.RetryCount)
	return err
}

func (s *Store) UpdateJob(ctx context.Context, in Job) error {
	return updateJob(ctx, s.DB, in)
}

func updateJob(ctx context.Context, tx queryer, in Job) error {
	var started, finished any
	if in.HasStarted {
		started = in.StartedAt
	}
	if in.HasFinished {
		finished = in.FinishedAt
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE provisioning_job
		SET status = ?, retry_count = ?, rollback_reason = ?, started_at = ?, finished_at = ?, plan_json = ?, cluster_ref = ?
		WHERE provisioning_id = ?`,
		in.Status, in.RetryCount, nullIfEmpty(in.RollbackReason), started, finished, in.PlanJSON, strings.TrimSpace(in.ClusterRef), in.ProvisioningID)
	return err
}

func (s *Store) BindOrderItemInstance(ctx context.Context, itemID int64, instanceID string) error {
	if itemID <= 0 || instanceID == "" {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE order_item SET resource_instance_id = ? WHERE id = ?`, instanceID, itemID)
	return err
}

func (s *Store) CurrentSKUPrices(ctx context.Context, at time.Time) (map[string]DisplayPrice, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT sku_code, public_model, currency, input_price, output_price, unit_price, version, status
		FROM price_plan
		WHERE status = 'published' AND sku_code IS NOT NULL AND sku_code <> ''
		  AND tenant_id IS NULL
		  AND effective_from IS NOT NULL AND effective_from <= ?
		  AND (effective_to IS NULL OR effective_to > ?)
		ORDER BY sku_code ASC, effective_from DESC, version DESC`, at, at)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]DisplayPrice{}
	seen := map[string]struct{}{}
	for rows.Next() {
		var sku, model, currency, inP, outP, status string
		var unit sql.NullString
		var version int
		if err := rows.Scan(&sku, &model, &currency, &inP, &outP, &unit, &version, &status); err != nil {
			return nil, err
		}
		if _, ok := seen[sku]; ok {
			continue
		}
		seen[sku] = struct{}{}
		if status != "published" {
			continue
		}
		p := DisplayPrice{
			Currency:     currency,
			InputPrice:   inP,
			OutputPrice:  outP,
			Version:      version,
			HasPublished: true,
		}
		if unit.Valid && strings.TrimSpace(unit.String) != "" && unit.String != "0.00000000" {
			p.UnitPrice = unit.String
			p.PriceHint = "按规格单价（来自已发布价格版本）"
		} else {
			p.PriceHint = "按 Token 计价（来自已发布价格版本）"
		}
		out[sku] = p
	}
	return out, rows.Err()
}

func (s *Store) EffectivePriceBySKU(ctx context.Context, skuCode string, at time.Time) (DisplayPrice, error) {
	all, err := s.CurrentSKUPrices(ctx, at)
	if err != nil {
		return DisplayPrice{}, err
	}
	p, ok := all[strings.TrimSpace(skuCode)]
	if !ok {
		return DisplayPrice{}, sql.ErrNoRows
	}
	return p, nil
}

const skuSelect = `
	SELECT s.id, s.sku_code, s.name, s.resource_type, s.delivery_mode, s.spec_json, s.billing_mode,
	       IFNULL(s.bill_unit, ''), s.status, IFNULL(s.audience, 'all'), IFNULL(s.delivery_ready, 1),
	       s.effective_from, s.effective_to, s.created_at, s.updated_at
	FROM resource_sku s`

const mappingSelect = `
	SELECT m.id, m.source_sku_id, src.sku_code, src.name, m.target_sku_id, dst.sku_code, dst.name, dst.resource_type,
	       m.relation_type, IFNULL(m.binding_rule, ''), m.enabled
	FROM bundle_resource_mapping m
	JOIN resource_sku src ON src.id = m.source_sku_id
	JOIN resource_sku dst ON dst.id = m.target_sku_id`

const bundleSelect = `
	SELECT b.id, b.name, b.bundle_type, b.duration_months, b.price_mode, b.status, IFNULL(b.tenant_tier, ''),
	       IFNULL(b.scenario_code, 'general'), IFNULL(sc.name, ''), IFNULL(sc.summary, ''),
	       b.created_at, b.updated_at
	FROM bundle b
	LEFT JOIN bundle_scenario sc ON sc.code = b.scenario_code`

const instanceSelect = `
	SELECT i.instance_id, i.provisioning_id, i.order_item_id, i.tenant_id, i.sku_code, IFNULL(s.name, ''),
	       i.resource_type, i.spec_json, i.status, i.bound_instance_ids, i.released_at, i.created_at, i.updated_at
	FROM resource_instance i
	LEFT JOIN resource_sku s ON s.sku_code = i.sku_code`

const jobSelect = `
	SELECT provisioning_id, order_id, tenant_id, plan_json, status, retry_count, IFNULL(rollback_reason, ''),
	       started_at, finished_at, created_at, updated_at, cluster_ref
	FROM provisioning_job`

func scanSKU(row interface{ Scan(dest ...any) error }) (SKU, error) {
	var s SKU
	var spec sql.NullString
	var from, to sql.NullTime
	var ready int
	if err := row.Scan(&s.ID, &s.SKUCode, &s.Name, &s.ResourceType, &s.DeliveryMode, &spec, &s.BillingMode, &s.BillUnit, &s.Status, &s.Audience, &ready,
		&from, &to, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return SKU{}, err
	}
	s.DeliveryReady = ready == 1
	s.BillUnit = NormalizeBillUnit(s.BillUnit, s.ResourceType, s.BillingMode)
	if spec.Valid {
		s.SpecJSON = json.RawMessage(spec.String)
	}
	if from.Valid {
		s.EffectiveFrom = from.Time
		s.HasFrom = true
	}
	if to.Valid {
		s.EffectiveTo = to.Time
		s.HasTo = true
	}
	return s, nil
}

func scanMapping(row interface{ Scan(dest ...any) error }) (Mapping, error) {
	var m Mapping
	var enabled int
	if err := row.Scan(&m.ID, &m.SourceSKUID, &m.SourceCode, &m.SourceName, &m.TargetSKUID, &m.TargetCode, &m.TargetName, &m.TargetType,
		&m.RelationType, &m.BindingRule, &enabled); err != nil {
		return Mapping{}, err
	}
	m.Enabled = enabled == 1
	return m, nil
}

func scanBundle(row interface{ Scan(dest ...any) error }) (Bundle, error) {
	var b Bundle
	var months sql.NullInt64
	if err := row.Scan(&b.ID, &b.Name, &b.BundleType, &months, &b.PriceMode, &b.Status, &b.TenantTier, &b.ScenarioCode, &b.ScenarioName, &b.ScenarioSummary, &b.CreatedAt, &b.UpdatedAt); err != nil {
		return Bundle{}, err
	}
	if strings.TrimSpace(b.ScenarioCode) == "" {
		b.ScenarioCode = ScenarioGeneral
	}
	if months.Valid {
		b.DurationMonths = int(months.Int64)
		b.HasDuration = true
	}
	return b, nil
}

func scanInstance(row interface{ Scan(dest ...any) error }) (Instance, error) {
	var in Instance
	var orderItem sql.NullInt64
	var spec, bound sql.NullString
	var released sql.NullTime
	if err := row.Scan(&in.InstanceID, &in.ProvisioningID, &orderItem, &in.TenantID, &in.SKUCode, &in.SKUName,
		&in.ResourceType, &spec, &in.Status, &bound, &released, &in.CreatedAt, &in.UpdatedAt); err != nil {
		return Instance{}, err
	}
	if orderItem.Valid {
		in.OrderItemID = orderItem.Int64
	}
	if spec.Valid {
		in.SpecJSON = json.RawMessage(spec.String)
	}
	if bound.Valid && bound.String != "" && bound.String != "null" {
		_ = json.Unmarshal([]byte(bound.String), &in.BoundInstanceIDs)
	}
	if released.Valid {
		in.ReleasedAt = released.Time
		in.HasReleased = true
	}
	return in, nil
}

func scanJob(row interface{ Scan(dest ...any) error }) (Job, error) {
	var j Job
	var plan sql.NullString
	var started, finished sql.NullTime
	if err := row.Scan(&j.ProvisioningID, &j.OrderID, &j.TenantID, &plan, &j.Status, &j.RetryCount, &j.RollbackReason,
		&started, &finished, &j.CreatedAt, &j.UpdatedAt, &j.ClusterRef); err != nil {
		return Job{}, err
	}
	if plan.Valid {
		j.PlanJSON = json.RawMessage(plan.String)
	}
	if started.Valid {
		j.StartedAt = started.Time
		j.HasStarted = true
	}
	if finished.Valid {
		j.FinishedAt = finished.Time
		j.HasFinished = true
	}
	return j, nil
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func nullJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return []byte(raw)
}

func nullTime(ok bool, t time.Time) any {
	if !ok || t.IsZero() {
		return nil
	}
	return t
}

func nullInt(ok bool, n int) any {
	if !ok {
		return nil
	}
	return n
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (s *Store) ListScenarios(ctx context.Context, all bool) ([]Scenario, error) {
	q := scenarioSelect
	if !all {
		q += ` WHERE status <> 'disabled'`
	}
	q += ` ORDER BY sort ASC, code ASC`
	rows, err := s.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Scenario, 0)
	for rows.Next() {
		row, err := scanScenario(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) GetScenario(ctx context.Context, code string) (Scenario, error) {
	return scanScenario(s.DB.QueryRowContext(ctx, scenarioSelect+` WHERE code = ?`, strings.TrimSpace(code)))
}

func (s *Store) InsertScenario(ctx context.Context, in Scenario) error {
	raw, err := json.Marshal(in.RequiredTypes)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO bundle_scenario (code, name, summary, required_types, sort, status)
		VALUES (?, ?, ?, ?, ?, ?)`,
		in.Code, in.Name, in.Summary, raw, in.Sort, in.Status)
	return err
}

func (s *Store) UpdateScenario(ctx context.Context, in Scenario) error {
	raw, err := json.Marshal(in.RequiredTypes)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `
		UPDATE bundle_scenario
		SET name = ?, summary = ?, required_types = ?, sort = ?, status = ?
		WHERE code = ?`,
		in.Name, in.Summary, raw, in.Sort, in.Status, in.Code)
	return err
}

const scenarioSelect = `
	SELECT code, name, summary, required_types, sort, status, created_at, updated_at
	FROM bundle_scenario`

func scanScenario(row interface{ Scan(dest ...any) error }) (Scenario, error) {
	var sc Scenario
	var raw []byte
	if err := row.Scan(&sc.Code, &sc.Name, &sc.Summary, &raw, &sc.Sort, &sc.Status, &sc.CreatedAt, &sc.UpdatedAt); err != nil {
		return Scenario{}, err
	}
	sc.RequiredTypes = decodeStringList(raw)
	return sc, nil
}

func decodeStringList(raw []byte) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func dec(s string) decimal.Decimal {
	d, err := decimal.NewFromString(strings.TrimSpace(s))
	if err != nil {
		return decimal.Zero
	}
	return d
}
