//go:build live

package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"token_system/internal/testdb"
)

func TestPurchaseAnchorSaveIsIdempotent(t *testing.T) {
	st, err := Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	until := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	row := PurchaseAnchor{
		OrderNo: "ord-9", AnchorInstanceID: "gpu-1", TenantID: 4,
		ClusterRef: "cluster-a", Status: "active",
		StorageRetainUntil: sql.NullTime{Time: until, Valid: true},
	}
	if err := st.SavePurchaseAnchor(ctx, row); err != nil {
		t.Fatal(err)
	}
	if err := st.SavePurchaseAnchor(ctx, row); err != nil {
		t.Fatal(err)
	}
	row.ClusterRef = "cluster-b"
	err = st.SavePurchaseAnchor(ctx, row)
	if err == nil || !strings.Contains(err.Error(), "different fields") {
		t.Fatalf("conflict: %v", err)
	}
	got, err := st.PurchaseAnchor(ctx, "ord-9")
	if err != nil || got.ClusterRef != "cluster-a" || !got.StorageRetainUntil.Valid {
		t.Fatalf("%+v %v", got, err)
	}
}
