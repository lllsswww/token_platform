//go:build live

package catalog

import (
	"context"
	"errors"
	"testing"
	"time"

	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Needs a MySQL server. The database name in the DSN is only a prefix:
// internal/testdb creates a fresh database for the test and drops it afterwards.
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13307)/catalog_live?parseTime=true&multiStatements=true'
//	go test -tags live ./internal/catalog -run Live -v
//
// Walks one subscription SKU through the pricing life cycle with the real
// Store and SQL: price status in the list, and the on-sale gate.
func TestLiveSubscriptionSKUPriceLifecycle(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	const code = "sku-live-price"
	clean := func() {
		_, _ = st.DB.Exec(`DELETE FROM price_plan WHERE sku_code = ?`, code)
		_, _ = st.DB.Exec(`DELETE FROM resource_sku WHERE sku_code = ?`, code)
	}
	clean()
	defer clean()

	svc := NewService(NewStore(st.DB))
	ctx := context.Background()
	write := func(status string) SKUWrite {
		return SKUWrite{
			SKUCode: code, Name: "live price", ResourceType: TypeStorage, BillingMode: BillSubscription,
			Status: status, Spec: []byte(`{"capacity_gb":100,"stock":5}`),
		}
	}
	statusOf := func(id int64) string {
		t.Helper()
		got, err := svc.GetSKU(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		listed, err := svc.ListCatalog(ctx, "", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range listed {
			if it.SKUCode == code && it.PriceStatus != got.PriceStatus {
				t.Fatalf("list says %q, get says %q", it.PriceStatus, got.PriceStatus)
			}
		}
		return got.PriceStatus
	}
	insertPrice := func(status string, from time.Time, version int) int64 {
		t.Helper()
		res, err := st.DB.Exec(`
			INSERT INTO price_plan (public_model, sku_code, currency, input_price, output_price, unit_price, version, status, effective_from)
			VALUES (?, ?, 'CNY', 0, 0, 10, ?, ?, ?)`, code, code, version, status, from)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}

	// 1. no price: listing straight away is refused, saving as off_sale is fine
	if _, err := svc.CreateSKU(ctx, write(StatusOnSale)); !errors.Is(err, ErrPriceMissing) {
		t.Fatalf("on_sale without a price must fail with ErrPriceMissing, got %v", err)
	}
	sku, err := svc.CreateSKU(ctx, write(StatusOffSale))
	if err != nil {
		t.Fatal(err)
	}
	if got := statusOf(sku.ID); got != PriceStatusUnpublished {
		t.Fatalf("no price: %q", got)
	}

	// 2. a version that is published but not yet in force: scheduled, still refused
	planID := insertPrice("published", time.Now().Add(time.Hour), 1)
	if got := statusOf(sku.ID); got != PriceStatusScheduled {
		t.Fatalf("future version: %q", got)
	}
	if _, err := svc.UpdateSKU(ctx, sku.ID, write(StatusOnSale)); !errors.Is(err, ErrPriceMissing) {
		t.Fatalf("scheduled price must not allow listing, got %v", err)
	}

	// 3. in force: listing works and the shelf shows the price
	if _, err := st.DB.Exec(`UPDATE price_plan SET effective_from = ? WHERE id = ?`, time.Now().Add(-time.Hour), planID); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(sku.ID); got != PriceStatusPublished {
		t.Fatalf("in force: %q", got)
	}
	listed, err := svc.UpdateSKU(ctx, sku.ID, write(StatusOnSale))
	if err != nil {
		t.Fatalf("listing with a price in force: %v", err)
	}
	if listed.Price == nil || !listed.Price.HasPublished || listed.Price.UnitPrice == "" {
		t.Fatalf("shelf price missing: %+v", listed.Price)
	}

	// 4. retired: expired; the SKU that is already on sale can still be saved
	if _, err := st.DB.Exec(`UPDATE price_plan SET status = 'retired' WHERE id = ?`, planID); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(sku.ID); got != PriceStatusExpired {
		t.Fatalf("retired: %q", got)
	}
	if _, err := svc.UpdateSKU(ctx, sku.ID, write(StatusOnSale)); err != nil {
		t.Fatalf("saving an already-listed SKU must not be blocked: %v", err)
	}
	// but taking it off and putting it back is blocked until a price is back
	if _, err := svc.UpdateSKU(ctx, sku.ID, write(StatusOffSale)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateSKU(ctx, sku.ID, write(StatusOnSale)); !errors.Is(err, ErrPriceMissing) {
		t.Fatalf("re-listing with only retired prices must fail, got %v", err)
	}

	// 5. effective_to: restore the version with a window that closes in an hour
	// (in force), then move the end into the past (expired, and no shelf price).
	if _, err := st.DB.Exec(`UPDATE price_plan SET status = 'published', effective_to = ? WHERE id = ?`, time.Now().Add(time.Hour), planID); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(sku.ID); got != PriceStatusPublished {
		t.Fatalf("window still open: %q", got)
	}
	if _, err := svc.UpdateSKU(ctx, sku.ID, write(StatusOnSale)); err != nil {
		t.Fatalf("listing inside the window: %v", err)
	}
	if _, err := st.DB.Exec(`UPDATE price_plan SET effective_to = ? WHERE id = ?`, time.Now().Add(-time.Second), planID); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(sku.ID); got != PriceStatusExpired {
		t.Fatalf("window closed: %q", got)
	}
	prices, err := svc.Store.CurrentSKUPrices(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := prices[code]; ok {
		t.Fatalf("an ended price must not show on the shelf: %+v", prices[code])
	}
	if _, err := svc.UpdateSKU(ctx, sku.ID, write(StatusOffSale)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateSKU(ctx, sku.ID, write(StatusOnSale)); !errors.Is(err, ErrPriceMissing) {
		t.Fatalf("re-listing after the window closed must fail, got %v", err)
	}
}
