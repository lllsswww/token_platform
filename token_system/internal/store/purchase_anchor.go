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

// anchorSQL is *sql.DB or *sql.Tx. The order insert and the anchor insert share
// one transaction, so a failed anchor write rolls the order back.
type anchorSQL interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// SavePurchaseAnchor inserts the row. Saving the same order with the same
// fields again is a no-op; a different payload for the same order is refused.
func (s *Store) SavePurchaseAnchor(ctx context.Context, row PurchaseAnchor) error {
	return savePurchaseAnchor(ctx, s.DB, row)
}

// SavePurchaseAnchorTx is SavePurchaseAnchor on the caller's transaction.
func (s *Store) SavePurchaseAnchorTx(ctx context.Context, tx *sql.Tx, row PurchaseAnchor) error {
	return savePurchaseAnchor(ctx, tx, row)
}

func savePurchaseAnchor(ctx context.Context, q anchorSQL, row PurchaseAnchor) error {
	if row.Status == "" {
		row.Status = "active"
	}
	var retain any
	if row.StorageRetainUntil.Valid {
		retain = row.StorageRetainUntil.Time.Truncate(time.Millisecond)
	}
	_, err := q.ExecContext(ctx, `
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
	cur, err := readPurchaseAnchor(ctx, q, row.OrderNo)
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
	return readPurchaseAnchor(ctx, s.DB, orderNo)
}

func readPurchaseAnchor(ctx context.Context, q anchorSQL, orderNo string) (PurchaseAnchor, error) {
	var row PurchaseAnchor
	err := q.QueryRowContext(ctx, `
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
