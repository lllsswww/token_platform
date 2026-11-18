package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/go-sql-driver/mysql"
)

// PurchaseAnchor is one additional purchase tied to an existing instance.
// StorageRetainUntil is invalid when storage shares the GPU lifecycle.
type PurchaseAnchor struct {
	OrderNo            string
	AnchorInstanceID   string
	TenantID           int64
	ClusterRef         string
	Status             string
	StorageRetainUntil sql.NullTime
}

// SavePurchaseAnchor inserts the row. Saving the same order with the same
// fields again is a no-op; a different payload for the same order is refused.
func (s *Store) SavePurchaseAnchor(ctx context.Context, row PurchaseAnchor) error {
	if row.Status == "" {
		row.Status = "active"
	}
	var retain any
	if row.StorageRetainUntil.Valid {
		retain = row.StorageRetainUntil.Time.Truncate(time.Millisecond)
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO purchase_anchor
		  (order_no, anchor_instance_id, tenant_id, cluster_ref, status, storage_retain_until)
		VALUES (?, ?, ?, ?, ?, ?)`,
		row.OrderNo, row.AnchorInstanceID, row.TenantID, row.ClusterRef, row.Status, retain)
	if err == nil {
		return nil
	}
	if !isDuplicate(err) {
		return err
	}
	cur, err := s.PurchaseAnchor(ctx, row.OrderNo)
	if err != nil {
		return err
	}
	if cur.AnchorInstanceID != row.AnchorInstanceID || cur.TenantID != row.TenantID ||
		cur.ClusterRef != row.ClusterRef || cur.Status != row.Status || !sameRetain(cur.StorageRetainUntil, row.StorageRetainUntil) {
		return fmt.Errorf("purchase anchor %s already exists with different fields", row.OrderNo)
	}
	return nil
}

// PurchaseAnchor reads one additional-purchase row.
func (s *Store) PurchaseAnchor(ctx context.Context, orderNo string) (PurchaseAnchor, error) {
	var row PurchaseAnchor
	err := s.DB.QueryRowContext(ctx, `
		SELECT order_no, anchor_instance_id, tenant_id, cluster_ref, status, storage_retain_until
		FROM purchase_anchor WHERE order_no = ?`, orderNo).Scan(
		&row.OrderNo, &row.AnchorInstanceID, &row.TenantID, &row.ClusterRef, &row.Status, &row.StorageRetainUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return PurchaseAnchor{}, err
	}
	return row, err
}

func sameRetain(a, b sql.NullTime) bool {
	if a.Valid != b.Valid {
		return false
	}
	if !a.Valid {
		return true
	}
	return a.Time.Truncate(time.Millisecond).Equal(b.Time.Truncate(time.Millisecond))
}

func isDuplicate(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}
