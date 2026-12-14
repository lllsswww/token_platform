package store

import (
	"database/sql"
	"fmt"
	"strings"
)

// TenantGone is what DeleteTenant removed besides the tenant row itself.
// TokenHashes are the keys to drop from the gateway cache. UserIDs are the
// portal logins that belonged only to this tenant and were deleted with it.
type TenantGone struct {
	TokenHashes []string
	UserIDs     []int64
}

// TenantInstanceRef is one still-held resource of a tenant, used to release
// it before the row is deleted.
type TenantInstanceRef struct {
	InstanceID     string
	ProvisioningID string
}

// tenantDeleteSQL removes every row that exists only because of this tenant.
// Order follows foreign keys: children first, then the tenant row is deleted
// by DeleteTenant itself. admin_audit is kept.
var tenantDeleteSQL = []string{
	`DELETE FROM notify_delivery WHERE tenant_id = ?`,
	`DELETE i FROM notify_inbox i JOIN notify_event e ON e.id = i.event_id WHERE e.tenant_id = ?`,
	`DELETE FROM notify_event WHERE tenant_id = ?`,
	`DELETE FROM notify_subscription WHERE tenant_id = ?`,
	`DELETE FROM notify_destination WHERE tenant_id = ?`,
	`DELETE FROM kyc_payment_challenge WHERE tenant_id = ?`,
	`DELETE FROM kyc_record WHERE tenant_id = ?`,
	`DELETE l FROM invoice_line l JOIN invoice i ON i.invoice_no = l.invoice_no WHERE i.tenant_id = ?`,
	`DELETE l FROM invoice_line l JOIN billing_record b ON b.bill_no = l.bill_no WHERE b.tenant_id = ?`,
	`DELETE FROM recon_ticket WHERE tenant_id = ?`,
	`DELETE FROM billing_adjustment WHERE tenant_id = ?`,
	`DELETE l FROM billing_record_line l JOIN billing_record b ON b.bill_no = l.bill_no WHERE b.tenant_id = ?`,
	`DELETE FROM billing_record WHERE tenant_id = ?`,
	`DELETE FROM invoice WHERE tenant_id = ?`,
	`DELETE FROM invoice_profile WHERE tenant_id = ?`,
	`DELETE r FROM credit_reservation r JOIN credit_wallet w ON w.id = r.wallet_id WHERE w.tenant_id = ?`,
	`DELETE FROM credit_wallet WHERE tenant_id = ?`,
	`DELETE FROM holds WHERE tenant_id = ?`,
	`DELETE FROM ledger WHERE tenant_id = ?`,
	`DELETE FROM billing_test_topup WHERE tenant_id = ?`,
	`DELETE FROM accounts WHERE tenant_id = ?`,
	"DELETE i FROM order_item i JOIN `order` o ON o.order_no = i.order_no WHERE o.tenant_id = ?",
	`DELETE FROM payment_record WHERE tenant_id = ?`,
	`DELETE FROM recharge WHERE tenant_id = ?`,
	"DELETE FROM `order` WHERE tenant_id = ?",
	`DELETE FROM spend_budget WHERE tenant_id = ?`,
	`DELETE l FROM prompt_label l JOIN knowledge_base k ON l.object_type = 'knowledge_base' AND l.object_id = k.id WHERE k.tenant_id = ?`,
	`DELETE l FROM prompt_label l JOIN agent_def a ON l.object_type = 'agent' AND l.object_id = a.id WHERE a.tenant_id = ?`,
	`DELETE FROM prompt_version WHERE tenant_id = ?`,
	`DELETE FROM quality_score WHERE tenant_id = ?`,
	`DELETE FROM kb_chunk WHERE tenant_id = ?`,
	`DELETE FROM kb_document WHERE tenant_id = ?`,
	`DELETE FROM knowledge_base WHERE tenant_id = ?`,
	`DELETE FROM tenant_tool WHERE tenant_id = ?`,
	`DELETE FROM agent_def WHERE tenant_id = ?`,
	`DELETE FROM member_invite WHERE tenant_id = ?`,
	`DELETE FROM tenant_email_domain WHERE tenant_id = ?`,
	`DELETE FROM corporate_transfer WHERE tenant_id = ?`,
	`DELETE FROM media_task WHERE tenant_id = ?`,
	`DELETE FROM studio_conversation WHERE tenant_id = ?`,
	`DELETE FROM usage_event WHERE tenant_id = ?`,
	`DELETE FROM usage_record WHERE tenant_id = ?`,
	`DELETE FROM usage_event_dlt WHERE tenant_id = ?`,
	`DELETE FROM rating_accumulator WHERE tenant_id = ?`,
	`DELETE FROM billing_anomaly WHERE tenant_id = ?`,
	`DELETE FROM upstream_cost WHERE tenant_id = ?`,
	`DELETE FROM model_route WHERE tenant_id = ?`,
	`DELETE FROM price_plan WHERE tenant_id = ?`,
	`DELETE FROM rate_limit_policy WHERE scope = 'tenant' AND scope_id = ?`,
	`DELETE FROM quota_policy WHERE scope = 'tenant' AND scope_id = ?`,
	`DELETE FROM request_validate_policy WHERE scope = 'tenant' AND scope_id = ?`,
	`DELETE FROM safety_rule WHERE scope = 'tenant' AND scope_id = ?`,
	`DELETE b FROM resource_binding b JOIN resource_instance i ON i.instance_id = b.instance_id WHERE i.tenant_id = ?`,
	`DELETE FROM resource_instance WHERE tenant_id = ?`,
	`DELETE s FROM provisioning_step s JOIN provisioning_job j ON j.provisioning_id = s.provisioning_id WHERE j.tenant_id = ?`,
	`DELETE FROM provisioning_job WHERE tenant_id = ?`,
	`DELETE FROM purchase_anchor WHERE tenant_id = ?`,
	`DELETE FROM export_task WHERE scope_tenant_id = ?`,
	`DELETE FROM token WHERE tenant_id = ?`,
	`DELETE FROM user_tenant_binding WHERE tenant_id = ?`,
}

// ListTenantOpenInstances returns resources that are not yet RELEASED.
// One row per provisioning job is enough: releasing it releases its peers.
func (s *Store) ListTenantOpenInstances(tenantID int64) ([]TenantInstanceRef, error) {
	rows, err := s.DB.Query(`
		SELECT MIN(instance_id), provisioning_id
		FROM resource_instance
		WHERE tenant_id = ? AND status <> 'RELEASED'
		GROUP BY provisioning_id`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TenantInstanceRef, 0)
	for rows.Next() {
		var ref TenantInstanceRef
		if err := rows.Scan(&ref.InstanceID, &ref.ProvisioningID); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// DeleteTenant removes the tenant and the rows that belong only to it.
// Portal logins that have no other tenant and no platform role go with it.
// A missing tenant returns sql.ErrNoRows.
func (s *Store) DeleteTenant(id int64) (TenantGone, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return TenantGone{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	err = tx.QueryRow(`SELECT 1 FROM tenant WHERE id = ? FOR UPDATE`, id).Scan(&exists)
	if err != nil {
		return TenantGone{}, err
	}

	gone := TenantGone{}
	hashRows, err := tx.Query(`SELECT token_hash FROM token WHERE tenant_id = ?`, id)
	if err != nil {
		return TenantGone{}, err
	}
	for hashRows.Next() {
		var h string
		if err := hashRows.Scan(&h); err != nil {
			hashRows.Close()
			return TenantGone{}, err
		}
		gone.TokenHashes = append(gone.TokenHashes, h)
	}
	if err := hashRows.Err(); err != nil {
		hashRows.Close()
		return TenantGone{}, err
	}
	hashRows.Close()

	userRows, err := tx.Query(`
		SELECT b.user_id
		FROM user_tenant_binding b
		WHERE b.tenant_id = ?
		  AND NOT EXISTS (
		    SELECT 1 FROM user_tenant_binding o
		    WHERE o.user_id = b.user_id AND o.tenant_id <> ?
		  )
		  AND NOT EXISTS (
		    SELECT 1 FROM admin_user_role ur
		    JOIN admin_role r ON r.id = ur.role_id
		    WHERE ur.user_id = b.user_id
		      AND r.code IN ('platform_admin', 'operator', 'ops', 'ops_readonly')
		  )`, id, id)
	if err != nil {
		return TenantGone{}, err
	}
	for userRows.Next() {
		var uid int64
		if err := userRows.Scan(&uid); err != nil {
			userRows.Close()
			return TenantGone{}, err
		}
		gone.UserIDs = append(gone.UserIDs, uid)
	}
	if err := userRows.Err(); err != nil {
		userRows.Close()
		return TenantGone{}, err
	}
	userRows.Close()

	for _, q := range tenantDeleteSQL {
		if _, err := tx.Exec(q, id); err != nil {
			return TenantGone{}, fmt.Errorf("delete tenant %d: %w", id, err)
		}
	}
	if err := deletePortalUsers(tx, gone.UserIDs); err != nil {
		return TenantGone{}, err
	}
	res, err := tx.Exec(`DELETE FROM tenant WHERE id = ?`, id)
	if err != nil {
		return TenantGone{}, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return TenantGone{}, sql.ErrNoRows
	}
	if err := tx.Commit(); err != nil {
		return TenantGone{}, err
	}
	return gone, nil
}

func deletePortalUsers(tx *sql.Tx, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	in := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	stmts := []string{
		`DELETE FROM email_verify_token WHERE user_id IN (` + in + `)`,
		`DELETE FROM password_reset_token WHERE user_id IN (` + in + `)`,
		`DELETE FROM admin_user_role WHERE user_id IN (` + in + `)`,
		`DELETE FROM notify_inbox WHERE user_id IN (` + in + `)`,
		`DELETE FROM notify_delivery WHERE user_id IN (` + in + `)`,
		`DELETE c FROM phone_login_code c JOIN admin_user u ON u.phone <> '' AND u.phone = c.phone WHERE u.id IN (` + in + `)`,
		`DELETE FROM admin_user WHERE id IN (` + in + `)`,
	}
	for _, q := range stmts {
		if _, err := tx.Exec(q, args...); err != nil {
			return err
		}
	}
	return nil
}
