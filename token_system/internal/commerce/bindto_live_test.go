//go:build live

package commerce

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"token_system/internal/catalog"
	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Same tenant and the same running instance: the order writes purchase_anchor
// on that instance's cluster. Another tenant, or a request that names a
// different cluster, is refused, and the error text does not contain either
// cluster name. An order without bind_to writes no anchor.
func TestLiveAdditionalPurchaseWritesTheAnchor(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, row := range []struct {
		id   int64
		name string
	}{{4, "buyer"}, {9, "other"}} {
		if _, err := st.DB.Exec(`INSERT INTO tenant (id, name) VALUES (?, ?)`, row.id, row.name); err != nil {
			t.Fatal(err)
		}
	}
	cat := catalog.NewStore(st.DB)
	spec, _ := json.Marshal(map[string]any{"capacity_gb": 100})
	if _, err := cat.InsertSKU(ctx, catalog.SKU{
		SKUCode: "sto-add", Name: "追加盘", ResourceType: catalog.TypeStorage,
		DeliveryMode: "provisioned", SpecJSON: spec, BillingMode: catalog.BillMetered,
		BillUnit: "gb_month", Status: catalog.StatusOnSale, Audience: catalog.AudienceAll,
		DeliveryReady: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`
		INSERT INTO resource_instance (instance_id, provisioning_id, tenant_id, sku_code, resource_type, spec_json, status)
		VALUES ('gpu-1', 'prv-1', 4, 'gpu-old', 'compute', ?, 'RUNNING')`,
		`{"cluster_ref":"cluster-east"}`); err != nil {
		t.Fatal(err)
	}

	svc := NewService(NewStore(st.DB), nil)
	svc.Catalog = catalog.NewService(cat)

	order, err := svc.CreateOrder(ctx, CreateOrderIn{TenantID: 4, SKUCode: "sto-add", BindTo: "gpu-1"})
	if err != nil {
		t.Fatal(err)
	}
	var got store.PurchaseAnchor
	err = st.DB.QueryRow(`
		SELECT order_no, anchor_instance_id, tenant_id, cluster_ref, status, storage_retain_until
		FROM purchase_anchor WHERE order_no = ?`, order.OrderNo).Scan(
		&got.OrderNo, &got.AnchorInstanceID, &got.TenantID, &got.ClusterRef, &got.Status, &got.StorageRetainUntil)
	if err != nil {
		t.Fatal(err)
	}
	if got.AnchorInstanceID != "gpu-1" || got.TenantID != 4 || got.ClusterRef != "cluster-east" || got.Status != "active" || !got.StorageRetainUntil.Valid {
		t.Fatalf("%+v", got)
	}

	plain, err := svc.CreateOrder(ctx, CreateOrderIn{TenantID: 4, SKUCode: "sto-add"})
	if err != nil {
		t.Fatal(err)
	}
	err = st.DB.QueryRow(`SELECT order_no FROM purchase_anchor WHERE order_no = ?`, plain.OrderNo).Scan(new(string))
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("ordinary order wrote an anchor: %v", err)
	}

	_, err = svc.CreateOrder(ctx, CreateOrderIn{TenantID: 9, SKUCode: "sto-add", BindTo: "gpu-1"})
	if err == nil || !strings.Contains(err.Error(), "其他租户") {
		t.Fatalf("other tenant: %v", err)
	}
	if strings.Contains(err.Error(), "cluster-east") || strings.Contains(err.Error(), "cluster-west") {
		t.Fatalf("other tenant names a cluster: %v", err)
	}

	_, err = svc.CreateOrder(ctx, CreateOrderIn{TenantID: 4, SKUCode: "sto-add", BindTo: "gpu-1", ClusterRef: "cluster-west"})
	if err == nil || !strings.Contains(err.Error(), "只能落在原实例所在的集群") {
		t.Fatalf("other cluster: %v", err)
	}
	if strings.Contains(err.Error(), "cluster-east") || strings.Contains(err.Error(), "cluster-west") {
		t.Fatalf("other cluster names a cluster: %v", err)
	}
}
