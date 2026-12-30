package store

import (
	"fmt"
	"strings"
)

// Adding a nullable column leaves existing channel rows untouched.
// MySQL unique indexes allow many NULLs, so custom channels stay unconstrained.
const (
	channelProviderColumnDDL = "ALTER TABLE channel ADD COLUMN provider_code VARCHAR(32) NULL"
	channelProviderIndexDDL  = "ALTER TABLE channel ADD UNIQUE KEY uk_channel_provider (provider_code)"
)

func (s *Store) migrateColumns() error {
	adds := []struct {
		table  string
		column string
		ddl    string
	}{
		{"channel", "health_path", "ALTER TABLE channel ADD COLUMN health_path VARCHAR(256) NULL"},
		{"channel", "timeout_ms", "ALTER TABLE channel ADD COLUMN timeout_ms INT NULL"},
		{"channel", "breaker_policy", "ALTER TABLE channel ADD COLUMN breaker_policy JSON NULL"},
		{"model_route", "weight", "ALTER TABLE model_route ADD COLUMN weight INT NOT NULL DEFAULT 1"},
		{"model_route", "priority", "ALTER TABLE model_route ADD COLUMN priority INT NULL"},
		{"model_route", "tenant_id", "ALTER TABLE model_route ADD COLUMN tenant_id BIGINT NULL"},
		{"model_route", "cost_coef", "ALTER TABLE model_route ADD COLUMN cost_coef DECIMAL(20,8) NULL"},
		{"model_route", "tenant_key", "ALTER TABLE model_route ADD COLUMN tenant_key BIGINT AS (IFNULL(tenant_id, 0)) STORED"},
		{"usage_event", "status", "ALTER TABLE usage_event ADD COLUMN status VARCHAR(16) NOT NULL DEFAULT 'collected'"},
		{"usage_event", "sku_code", "ALTER TABLE usage_event ADD COLUMN sku_code VARCHAR(64) NULL"},
		{"usage_event", "resource_id", "ALTER TABLE usage_event ADD COLUMN resource_id VARCHAR(64) NULL"},
		{"tenant", "billing_cycle", "ALTER TABLE tenant ADD COLUMN billing_cycle VARCHAR(16) NOT NULL DEFAULT 'monthly'"},
		{"tenant", "metering_window", "ALTER TABLE tenant ADD COLUMN metering_window VARCHAR(16) NOT NULL DEFAULT 'hourly'"},
		{"tenant", "settlement_currency", "ALTER TABLE tenant ADD COLUMN settlement_currency VARCHAR(8) NOT NULL DEFAULT 'CNY'"},
		{"knowledge_base", "system_prompt", "ALTER TABLE knowledge_base ADD COLUMN system_prompt TEXT NULL"},
		{"order_item", "sku_id", "ALTER TABLE order_item ADD COLUMN sku_id BIGINT NULL"},
		{"order_item", "resource_instance_id", "ALTER TABLE order_item ADD COLUMN resource_instance_id VARCHAR(64) NULL"},
		{"price_plan", "sku_code", "ALTER TABLE price_plan ADD COLUMN sku_code VARCHAR(64) NULL"},
		{"price_plan", "unit_price", "ALTER TABLE price_plan ADD COLUMN unit_price DECIMAL(20,8) NULL"},
		{"price_plan", "rules", "ALTER TABLE price_plan ADD COLUMN rules JSON NULL"},
		{"price_plan", "tenant_id", "ALTER TABLE price_plan ADD COLUMN tenant_id BIGINT NULL"},
		{"holds", "price_plan_id", "ALTER TABLE holds ADD COLUMN price_plan_id BIGINT NULL"},
		{"holds", "exchange_rate_id", "ALTER TABLE holds ADD COLUMN exchange_rate_id BIGINT NULL"},
		{"ledger", "price_plan_id", "ALTER TABLE ledger ADD COLUMN price_plan_id BIGINT NULL"},
		{"ledger", "rating_detail", "ALTER TABLE ledger ADD COLUMN rating_detail JSON NULL"},
		{"tenant", "timezone", "ALTER TABLE tenant ADD COLUMN timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai'"},
		{"token", "allowed_models", "ALTER TABLE token ADD COLUMN allowed_models JSON NULL"},
		{"token", "ip_allowlist", "ALTER TABLE token ADD COLUMN ip_allowlist JSON NULL"},
		{"token", "rotated_from_id", "ALTER TABLE token ADD COLUMN rotated_from_id BIGINT NULL"},
		{"token", "rotate_expire_at", "ALTER TABLE token ADD COLUMN rotate_expire_at DATETIME(3) NULL"},
		{"payment_record", "psp_txn_id", "ALTER TABLE payment_record ADD COLUMN psp_txn_id VARCHAR(64) NULL"},
		{"payment_record", "callback_payload_hash", "ALTER TABLE payment_record ADD COLUMN callback_payload_hash VARCHAR(64) NULL"},
		{"payment_record", "callback_at", "ALTER TABLE payment_record ADD COLUMN callback_at DATETIME(3) NULL"},
		{"payment_record", "refund_no", "ALTER TABLE payment_record ADD COLUMN refund_no VARCHAR(64) NULL"},
		{"payment_record", "refund_status", "ALTER TABLE payment_record ADD COLUMN refund_status VARCHAR(16) NULL"},
		{"payment_record", "bill_no", "ALTER TABLE payment_record ADD COLUMN bill_no VARCHAR(64) NULL"},
		{"tenant", "billing_mode", "ALTER TABLE tenant ADD COLUMN billing_mode VARCHAR(16) NOT NULL DEFAULT 'prepaid'"},
		{"tenant", "grace_days", "ALTER TABLE tenant ADD COLUMN grace_days INT NULL"},
		{"tenant", "grace_until", "ALTER TABLE tenant ADD COLUMN grace_until DATETIME(3) NULL"},
		{"tenant", "status_reason", "ALTER TABLE tenant ADD COLUMN status_reason VARCHAR(16) NULL"},
		{"resource_sku", "bill_unit", "ALTER TABLE resource_sku ADD COLUMN bill_unit VARCHAR(32) NOT NULL DEFAULT 'million_tokens'"},
		{"billing_record", "due_at", "ALTER TABLE billing_record ADD COLUMN due_at DATETIME(3) NULL"},
		{"billing_record", "overdue_at", "ALTER TABLE billing_record ADD COLUMN overdue_at DATETIME(3) NULL"},
		{"admin_user", "idp_id", "ALTER TABLE admin_user ADD COLUMN idp_id BIGINT NULL"},
		{"admin_user", "idp_sub", "ALTER TABLE admin_user ADD COLUMN idp_sub VARCHAR(255) NULL"},
		{"admin_user", "email", "ALTER TABLE admin_user ADD COLUMN email VARCHAR(255) NULL"},
		{"admin_user", "email_status", "ALTER TABLE admin_user ADD COLUMN email_status VARCHAR(16) NOT NULL DEFAULT 'verified'"},
		{"admin_user", "signing_entity", "ALTER TABLE admin_user ADD COLUMN signing_entity VARCHAR(255) NULL"},
		{"admin_user", "display_name", "ALTER TABLE admin_user ADD COLUMN display_name VARCHAR(128) NULL"},
		{"admin_user", "phone", "ALTER TABLE admin_user ADD COLUMN phone VARCHAR(20) NULL"},
		{"admin_user", "must_change_password", "ALTER TABLE admin_user ADD COLUMN must_change_password TINYINT(1) NOT NULL DEFAULT 0"},
		{"member_invite", "phone", "ALTER TABLE member_invite ADD COLUMN phone VARCHAR(32) NULL"},
		{"member_invite", "user_id", "ALTER TABLE member_invite ADD COLUMN user_id BIGINT NULL"},
		{"member_invite", "revoked_at", "ALTER TABLE member_invite ADD COLUMN revoked_at DATETIME(3) NULL"},
		{"member_invite", "declined_at", "ALTER TABLE member_invite ADD COLUMN declined_at DATETIME(3) NULL"},
		{"admin_user", "pending_email", "ALTER TABLE admin_user ADD COLUMN pending_email VARCHAR(255) NULL"},
		{"tenant", "kind", "ALTER TABLE tenant ADD COLUMN kind VARCHAR(16) NOT NULL DEFAULT 'enterprise'"},
		{"tenant", "kyc_status", "ALTER TABLE tenant ADD COLUMN kyc_status VARCHAR(16) NOT NULL DEFAULT 'none'"},
		{"tenant", "fail_charge_policy", "ALTER TABLE tenant ADD COLUMN fail_charge_policy VARCHAR(16) NOT NULL DEFAULT 'waive'"},
		{"model_route", "cost_input_price", "ALTER TABLE model_route ADD COLUMN cost_input_price DECIMAL(20,8) NULL"},
		{"model_route", "cost_output_price", "ALTER TABLE model_route ADD COLUMN cost_output_price DECIMAL(20,8) NULL"},
		{"resource_sku", "audience", "ALTER TABLE resource_sku ADD COLUMN audience VARCHAR(16) NOT NULL DEFAULT 'all'"},
		{"notify_event", "title", "ALTER TABLE notify_event ADD COLUMN title VARCHAR(191) NULL"},
		{"notify_event", "summary", "ALTER TABLE notify_event ADD COLUMN summary VARCHAR(240) NULL"},
		{"credit_wallet", "order_no", "ALTER TABLE credit_wallet ADD COLUMN order_no VARCHAR(64) NULL"},
		{"order", "bundle_id", "ALTER TABLE `order` ADD COLUMN bundle_id BIGINT NULL"},
		{"order", "compose", "ALTER TABLE `order` ADD COLUMN compose TINYINT(1) NOT NULL DEFAULT 0"},
		{"bundle", "scenario_code", "ALTER TABLE bundle ADD COLUMN scenario_code VARCHAR(32) NOT NULL DEFAULT 'general'"},
		{"rate_limit_policy", "public_model", "ALTER TABLE rate_limit_policy ADD COLUMN public_model VARCHAR(128) NOT NULL DEFAULT ''"},
		{"rate_limit_policy", "algo", "ALTER TABLE rate_limit_policy ADD COLUMN algo VARCHAR(16) NOT NULL DEFAULT 'fixed'"},
		{"rate_limit_policy", "action", "ALTER TABLE rate_limit_policy ADD COLUMN action VARCHAR(16) NOT NULL DEFAULT 'deny'"},
		{"rate_limit_policy", "degrade_to", "ALTER TABLE rate_limit_policy ADD COLUMN degrade_to VARCHAR(128) NULL"},
		{"rate_limit_policy", "window_sec", "ALTER TABLE rate_limit_policy ADD COLUMN window_sec INT NOT NULL DEFAULT 60"},
		{"rate_limit_policy", "max_wait_ms", "ALTER TABLE rate_limit_policy ADD COLUMN max_wait_ms INT NOT NULL DEFAULT 0"},
		{"rate_limit_policy", "priority", "ALTER TABLE rate_limit_policy ADD COLUMN priority INT NOT NULL DEFAULT 0"},
		{"resource_sku", "delivery_ready", "ALTER TABLE resource_sku ADD COLUMN delivery_ready TINYINT(1) NOT NULL DEFAULT 1"},
		{"holds", "token_id", "ALTER TABLE holds ADD COLUMN token_id BIGINT NULL"},
		{"holds", "gift_reserved", "ALTER TABLE holds ADD COLUMN gift_reserved DECIMAL(20,8) NOT NULL DEFAULT 0"},
		{"credit_wallet", "reserved", "ALTER TABLE credit_wallet ADD COLUMN reserved DECIMAL(20,8) NOT NULL DEFAULT 0"},
		{"compute_pool", "idle_ttl_sec", "ALTER TABLE compute_pool ADD COLUMN idle_ttl_sec INT NOT NULL DEFAULT 0"},
		{"compute_instance", "last_active_at", "ALTER TABLE compute_instance ADD COLUMN last_active_at DATETIME(3) NULL"},
		{"channel", "provider_code", channelProviderColumnDDL},
		{"channel", "adapter", "ALTER TABLE channel ADD COLUMN adapter VARCHAR(32) NULL"},
		{"model_route", "cost_unit_price", "ALTER TABLE model_route ADD COLUMN cost_unit_price DECIMAL(20,8) NULL"},
		{"model_route", "modality", "ALTER TABLE model_route ADD COLUMN modality VARCHAR(16) NOT NULL DEFAULT 'chat'"},
		{"price_plan", "bill_unit", "ALTER TABLE price_plan ADD COLUMN bill_unit VARCHAR(32) NULL"},
		{"price_plan", "effective_to", "ALTER TABLE price_plan ADD COLUMN effective_to DATETIME(3) NULL"},
		{"admin_audit", "ip", "ALTER TABLE admin_audit ADD COLUMN ip VARCHAR(64) NOT NULL DEFAULT ''"},
		{"admin_audit", "request_id", "ALTER TABLE admin_audit ADD COLUMN request_id VARCHAR(64) NOT NULL DEFAULT ''"},
		{"admin_audit", "tenant_id", "ALTER TABLE admin_audit ADD COLUMN tenant_id BIGINT NOT NULL DEFAULT 0"},
		{"admin_audit", "reason", "ALTER TABLE admin_audit ADD COLUMN reason VARCHAR(255) NOT NULL DEFAULT ''"},
		{"admin_audit", "before_json", "ALTER TABLE admin_audit ADD COLUMN before_json JSON NULL"},
		{"admin_audit", "after_json", "ALTER TABLE admin_audit ADD COLUMN after_json JSON NULL"},
		{"cluster_storage", "accounting", "ALTER TABLE cluster_storage ADD COLUMN accounting VARCHAR(16) NOT NULL DEFAULT 'observed'"},
		{"cluster_storage", "overcommit_ratio", "ALTER TABLE cluster_storage ADD COLUMN overcommit_ratio DECIMAL(6,3) NOT NULL DEFAULT 1.000"},
		{"cluster_network", "accounting", "ALTER TABLE cluster_network ADD COLUMN accounting VARCHAR(16) NOT NULL DEFAULT 'observed'"},
		{"cluster_network", "overcommit_ratio", "ALTER TABLE cluster_network ADD COLUMN overcommit_ratio DECIMAL(6,3) NOT NULL DEFAULT 1.000"},
		// Batch 1G: the node a GPU instance was placed on (empty for instances
		// placed at pool level) and the cluster a provisioning job was placed in.
		{"compute_instance", "node_name", "ALTER TABLE compute_instance ADD COLUMN node_name VARCHAR(256) NOT NULL DEFAULT ''"},
		{"provisioning_job", "cluster_ref", "ALTER TABLE provisioning_job ADD COLUMN cluster_ref VARCHAR(256) NOT NULL DEFAULT ''"},
	}
	for _, a := range adds {
		ok, err := s.hasColumn(a.table, a.column)
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		if _, err := s.DB.Exec(a.ddl); err != nil {
			return fmt.Errorf("migrate %s.%s: %w", a.table, a.column, err)
		}
		if a.table == "resource_sku" && a.column == "delivery_ready" {
			if _, err := s.DB.Exec(`UPDATE resource_sku SET delivery_ready = 0 WHERE resource_type IN ('storage', 'network')`); err != nil {
				return fmt.Errorf("backfill resource_sku.delivery_ready: %w", err)
			}
		}
	}
	if err := s.backfillJimengAdapter(); err != nil {
		return err
	}
	if err := s.ensureChannelProviderKey(); err != nil {
		return err
	}
	if err := s.ensureTokenBlacklistTable(); err != nil {
		return err
	}
	if err := s.ensureIPBlacklistTable(); err != nil {
		return err
	}
	if err := s.ensureCreditWalletTable(); err != nil {
		return err
	}
	if err := s.ensureCreditWalletOrderKey(); err != nil {
		return err
	}
	if err := s.ensureCreditReservationTable(); err != nil {
		return err
	}
	if err := s.retireTokenSale(); err != nil {
		return err
	}
	if err := s.migrateDisabledTenants(); err != nil {
		return err
	}
	if err := s.backfillBillDueAt(); err != nil {
		return err
	}
	if err := s.splitMeteringFromInvoice(); err != nil {
		return err
	}
	if err := s.backfillSKUBillUnit(); err != nil {
		return err
	}
	if err := s.migrateAdminUserSSO(); err != nil {
		return err
	}
	if err := s.ensureAuthIdPTables(); err != nil {
		return err
	}
	if err := s.migratePortal(); err != nil {
		return err
	}
	if err := s.ensureIdentityTables(); err != nil {
		return err
	}
	if err := s.ensureNotifyDestination(); err != nil {
		return err
	}
	if err := s.ensurePricingTables(); err != nil {
		return err
	}
	if err := s.ensureRateLimitShape(); err != nil {
		return err
	}
	if err := s.ensureModelRouteTenantKey(); err != nil {
		return err
	}
	if err := s.ensureInvoiceTables(); err != nil {
		return err
	}
	if err := s.ensureReconTicketTable(); err != nil {
		return err
	}
	if err := s.ensureSpendBudgetTables(); err != nil {
		return err
	}
	if err := s.relaxInviteEmail(); err != nil {
		return err
	}
	if err := s.ensureBundleScenarios(); err != nil {
		return err
	}
	if err := s.dropChannelType(); err != nil {
		return err
	}
	if err := s.ensureStudioConversationTable(); err != nil {
		return err
	}
	if err := s.ensureAuditRequestIndex(); err != nil {
		return err
	}
	if err := s.ensurePagingIndexes(); err != nil {
		return err
	}
	if err := s.ensureClusterAgentTables(); err != nil {
		return err
	}
	if err := s.ensureAlertStateTable(); err != nil {
		return err
	}
	if err := s.ensureExportTaskTable(); err != nil {
		return err
	}
	if err := s.ensureProvisioningUpdatedIndex(); err != nil {
		return err
	}
	if err := s.ensureUsageResourceIndex(); err != nil {
		return err
	}
	if err := s.ensureProvisioningStepTable(); err != nil {
		return err
	}
	if err := s.ensureLoginTables(); err != nil {
		return err
	}
	return s.relaxKBPublicModel()
}

// ensureProvisioningStepTable creates the batch 6A Saga steps on a database
// that was installed before them. CREATE TABLE IF NOT EXISTS is idempotent.
func (s *Store) ensureProvisioningStepTable() error {
	_, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS provisioning_step (
	  id BIGINT PRIMARY KEY AUTO_INCREMENT,
	  provisioning_id VARCHAR(64) NOT NULL,
	  seq INT NOT NULL,
	  attempt INT NOT NULL DEFAULT 0,
	  kind VARCHAR(16) NOT NULL,
	  resource_type VARCHAR(16) NOT NULL DEFAULT '',
	  sku_code VARCHAR(64) NOT NULL DEFAULT '',
	  name VARCHAR(128) NOT NULL DEFAULT '',
	  status VARCHAR(16) NOT NULL,
	  error_message VARCHAR(512) NOT NULL DEFAULT '',
	  compensate_status VARCHAR(16) NOT NULL DEFAULT '',
	  compensate_error VARCHAR(512) NOT NULL DEFAULT '',
	  started_at DATETIME(3) NOT NULL,
	  finished_at DATETIME(3) NULL,
	  INDEX idx_prov_step_job (provisioning_id, seq),
	  UNIQUE KEY uk_prov_step (provisioning_id, seq)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err != nil {
		return fmt.Errorf("migrate provisioning_step: %w", err)
	}
	return nil
}

// ensureUsageResourceIndex lets a resource detail list that instance's
// usage_event rows without scanning the whole metering table. Idempotent.
func (s *Store) ensureUsageResourceIndex() error {
	has, err := s.hasIndex("usage_event", "idx_usage_event_resource")
	if err != nil || has {
		return err
	}
	if _, err := s.DB.Exec(`ALTER TABLE usage_event ADD INDEX idx_usage_event_resource (resource_id, created_at)`); err != nil {
		return fmt.Errorf("migrate usage_event.idx_usage_event_resource: %w", err)
	}
	return nil
}

// ensureProvisioningUpdatedIndex lets the console event stream look up jobs
// touched since a cursor without scanning the whole table. Idempotent.
func (s *Store) ensureProvisioningUpdatedIndex() error {
	has, err := s.hasIndex("provisioning_job", "idx_provisioning_updated")
	if err != nil || has {
		return err
	}
	if _, err := s.DB.Exec(`ALTER TABLE provisioning_job ADD INDEX idx_provisioning_updated (updated_at, provisioning_id)`); err != nil {
		return fmt.Errorf("migrate provisioning_job.idx_provisioning_updated: %w", err)
	}
	return nil
}

// ensureExportTaskTable creates the batch 6C export jobs on a database that
// was installed before them. CREATE TABLE IF NOT EXISTS is idempotent.
func (s *Store) ensureExportTaskTable() error {
	_, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS export_task (
	  id BIGINT PRIMARY KEY AUTO_INCREMENT,
	  actor_user_id BIGINT NOT NULL,
	  scope_tenant_id BIGINT NOT NULL DEFAULT 0,
	  kind VARCHAR(32) NOT NULL,
	  fingerprint CHAR(64) NOT NULL,
	  lock_key VARCHAR(96) NOT NULL,
	  filters_json JSON NOT NULL,
	  status VARCHAR(16) NOT NULL DEFAULT 'pending',
	  error_code VARCHAR(64) NOT NULL DEFAULT '',
	  error_message VARCHAR(512) NOT NULL DEFAULT '',
	  object_key VARCHAR(255) NOT NULL DEFAULT '',
	  row_count INT NOT NULL DEFAULT 0,
	  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
	  started_at DATETIME(3) NULL,
	  finished_at DATETIME(3) NULL,
	  UNIQUE KEY uk_export_lock (lock_key),
	  INDEX idx_export_pending (status, id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err != nil {
		return fmt.Errorf("migrate export_task: %w", err)
	}
	return nil
}

// ensureAlertStateTable creates the batch 6B alert memory on a database that
// was installed before it. CREATE TABLE IF NOT EXISTS is idempotent.
func (s *Store) ensureAlertStateTable() error {
	_, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS alert_state (
	  alert_id VARCHAR(512) PRIMARY KEY,
	  source VARCHAR(32) NOT NULL DEFAULT '',
	  first_seen DATETIME(3) NULL,
	  last_seen DATETIME(3) NULL,
	  count INT NOT NULL DEFAULT 0,
	  silence_until DATETIME(3) NULL,
	  firing TINYINT(1) NOT NULL DEFAULT 0,
	  notified TINYINT(1) NOT NULL DEFAULT 0,
	  last_notified_at DATETIME(3) NULL,
	  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err != nil {
		return fmt.Errorf("migrate alert_state: %w", err)
	}
	return nil
}

// ensureClusterAgentTables creates the batch 5A tables on a database that was
// installed before them. CREATE TABLE IF NOT EXISTS is idempotent.
func (s *Store) ensureClusterAgentTables() error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS cluster_agent (
		  cluster_ref VARCHAR(256) PRIMARY KEY,
		  token_hash CHAR(64) NOT NULL,
		  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
		  last_seen_at DATETIME(3) NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_cluster_agent_token (token_hash)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS cluster_task (
		  task_id VARCHAR(64) PRIMARY KEY,
		  cluster_ref VARCHAR(256) NOT NULL,
		  kind VARCHAR(32) NOT NULL,
		  params_json JSON NOT NULL,
		  status VARCHAR(16) NOT NULL DEFAULT 'pending',
		  attempt INT NOT NULL DEFAULT 0,
		  lease_sec INT NOT NULL DEFAULT 30,
		  lease_owner VARCHAR(64) NOT NULL DEFAULT '',
		  lease_until DATETIME(3) NULL,
		  deadline_at DATETIME(3) NOT NULL,
		  result_json JSON NULL,
		  error_text VARCHAR(512) NOT NULL DEFAULT '',
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
		  finished_at DATETIME(3) NULL,
		  INDEX idx_cluster_task_claim (cluster_ref, status, created_at, task_id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS purchase_anchor (
		  order_no VARCHAR(64) PRIMARY KEY,
		  anchor_instance_id VARCHAR(64) NOT NULL,
		  tenant_id BIGINT NOT NULL,
		  cluster_ref VARCHAR(256) NOT NULL,
		  status VARCHAR(16) NOT NULL DEFAULT 'active',
		  storage_retain_until DATETIME(3) NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  INDEX idx_purchase_anchor_instance (anchor_instance_id),
		  INDEX idx_purchase_anchor_tenant (tenant_id, status)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	} {
		if _, err := s.DB.Exec(ddl); err != nil {
			return fmt.Errorf("migrate cluster agent tables: %w", err)
		}
	}
	return nil
}

func (s *Store) ensureAuditRequestIndex() error {
	has, err := s.hasIndex("admin_audit", "idx_audit_request")
	if err != nil || has {
		return err
	}
	if _, err := s.DB.Exec(`ALTER TABLE admin_audit ADD INDEX idx_audit_request (request_id)`); err != nil {
		return fmt.Errorf("migrate admin_audit.idx_audit_request: %w", err)
	}
	return nil
}

func (s *Store) ensureStudioConversationTable() error {
	ok, err := s.hasTable("studio_conversation")
	if err != nil || ok {
		return err
	}
	_, err = s.DB.Exec(`
		CREATE TABLE IF NOT EXISTS studio_conversation (
		  id VARCHAR(64) PRIMARY KEY,
		  tenant_id BIGINT NOT NULL,
		  user_id BIGINT NOT NULL,
		  title VARCHAR(191) NOT NULL DEFAULT '',
		  status VARCHAR(16) NOT NULL DEFAULT 'active',
		  turns_json JSON NULL,
		  settings_json JSON NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
		  INDEX idx_studio_conv_tenant_user (tenant_id, user_id, updated_at),
		  INDEX idx_studio_conv_status (status, updated_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err != nil {
		return fmt.Errorf("migrate studio_conversation: %w", err)
	}
	return nil
}

func (s *Store) dropChannelType() error {
	ok, err := s.hasColumn("channel", "channel_type")
	if err != nil || !ok {
		return err
	}
	if _, err := s.DB.Exec(`ALTER TABLE channel DROP COLUMN channel_type`); err != nil {
		return fmt.Errorf("migrate channel.channel_type: %w", err)
	}
	return nil
}

func (s *Store) relaxInviteEmail() error {
	var nullable string
	err := s.DB.QueryRow(`
		SELECT IS_NULLABLE FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'member_invite' AND COLUMN_NAME = 'email'`).Scan(&nullable)
	if err != nil {
		return fmt.Errorf("migrate member_invite.email: %w", err)
	}
	if nullable == "YES" {
		return nil
	}
	if _, err := s.DB.Exec(`ALTER TABLE member_invite MODIFY email VARCHAR(255) NULL`); err != nil {
		return fmt.Errorf("migrate member_invite.email: %w", err)
	}
	return nil
}

func (s *Store) ensureSpendBudgetTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS spend_budget (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  tenant_id BIGINT NOT NULL,
		  scope VARCHAR(16) NOT NULL,
		  scope_id BIGINT NOT NULL,
		  period VARCHAR(16) NOT NULL DEFAULT 'monthly',
		  limit_amount DECIMAL(20,8) NOT NULL,
		  action VARCHAR(16) NOT NULL DEFAULT 'deny',
		  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_spend_budget_scope (tenant_id, scope, scope_id, period),
		  INDEX idx_spend_budget_tenant (tenant_id, status),
		  CONSTRAINT fk_spend_budget_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS spend_budget_usage (
		  budget_id BIGINT NOT NULL,
		  period_key VARCHAR(7) NOT NULL,
		  spent DECIMAL(20,8) NOT NULL DEFAULT 0,
		  PRIMARY KEY (budget_id, period_key),
		  CONSTRAINT fk_spend_budget_usage_budget FOREIGN KEY (budget_id) REFERENCES spend_budget (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
	for _, stmt := range stmts {
		if _, err := s.DB.Exec(stmt); err != nil {
			return fmt.Errorf("migrate spend_budget: %w", err)
		}
	}
	return nil
}

func (s *Store) ensureInvoiceTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS invoice_profile (
		  tenant_id BIGINT PRIMARY KEY,
		  title VARCHAR(255) NOT NULL DEFAULT '',
		  tax_no VARCHAR(64) NOT NULL DEFAULT '',
		  email VARCHAR(255) NOT NULL DEFAULT '',
		  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
		  CONSTRAINT fk_invoice_profile_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS invoice (
		  invoice_no VARCHAR(64) PRIMARY KEY,
		  tenant_id BIGINT NOT NULL,
		  amount DECIMAL(20,8) NOT NULL DEFAULT 0,
		  tax_no VARCHAR(64) NOT NULL DEFAULT '',
		  title VARCHAR(255) NOT NULL DEFAULT '',
		  status VARCHAR(16) NOT NULL DEFAULT 'requested',
		  pdf_object_key VARCHAR(512) NULL,
		  issued_at DATETIME(3) NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
		  INDEX idx_invoice_tenant (tenant_id, created_at),
		  INDEX idx_invoice_status (status),
		  CONSTRAINT fk_invoice_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS invoice_line (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  invoice_no VARCHAR(64) NOT NULL,
		  bill_no VARCHAR(64) NOT NULL,
		  UNIQUE KEY uk_invoice_line_bill (bill_no),
		  INDEX idx_invoice_line_invoice (invoice_no),
		  CONSTRAINT fk_invoice_line_invoice FOREIGN KEY (invoice_no) REFERENCES invoice (invoice_no),
		  CONSTRAINT fk_invoice_line_bill FOREIGN KEY (bill_no) REFERENCES billing_record (bill_no)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
	for _, stmt := range stmts {
		if _, err := s.DB.Exec(stmt); err != nil {
			return fmt.Errorf("migrate invoice table: %w", err)
		}
	}
	return s.migrateInvoiceColumns()
}

func (s *Store) migrateInvoiceColumns() error {
	adds := []struct {
		table  string
		column string
		ddl    string
	}{
		{"invoice", "kind", "ALTER TABLE invoice ADD COLUMN kind VARCHAR(16) NOT NULL DEFAULT 'general'"},
		{"invoice_profile", "address", "ALTER TABLE invoice_profile ADD COLUMN address VARCHAR(255) NOT NULL DEFAULT ''"},
		{"invoice_profile", "phone", "ALTER TABLE invoice_profile ADD COLUMN phone VARCHAR(32) NOT NULL DEFAULT ''"},
		{"invoice_profile", "bank_name", "ALTER TABLE invoice_profile ADD COLUMN bank_name VARCHAR(128) NOT NULL DEFAULT ''"},
		{"invoice_profile", "bank_account", "ALTER TABLE invoice_profile ADD COLUMN bank_account VARCHAR(64) NOT NULL DEFAULT ''"},
	}
	for _, a := range adds {
		ok, err := s.hasColumn(a.table, a.column)
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		if _, err := s.DB.Exec(a.ddl); err != nil {
			if !dupColumn(err) {
				return fmt.Errorf("migrate %s.%s: %w", a.table, a.column, err)
			}
		}
	}
	return nil
}

func (s *Store) ensureReconTicketTable() error {
	_, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS recon_ticket (
		  ticket_no VARCHAR(64) PRIMARY KEY,
		  bill_no VARCHAR(64) NOT NULL,
		  tenant_id BIGINT NOT NULL,
		  status VARCHAR(16) NOT NULL DEFAULT 'open',
		  amount_gap DECIMAL(20,8) NOT NULL DEFAULT 0,
		  token_gap BIGINT NOT NULL DEFAULT 0,
		  funds_gap DECIMAL(20,8) NOT NULL DEFAULT 0,
		  detail JSON NULL,
		  assignee VARCHAR(128) NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  closed_at DATETIME(3) NULL,
		  close_reason VARCHAR(255) NULL,
		  INDEX idx_recon_ticket_bill (bill_no, status),
		  INDEX idx_recon_ticket_tenant (tenant_id, status),
		  CONSTRAINT fk_recon_ticket_bill FOREIGN KEY (bill_no) REFERENCES billing_record (bill_no),
		  CONSTRAINT fk_recon_ticket_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err != nil {
		return fmt.Errorf("migrate recon_ticket: %w", err)
	}
	return nil
}

func (s *Store) ensureModelRouteTenantKey() error {
	ok, err := s.hasColumn("model_route", "tenant_key")
	if err != nil || !ok {
		return err
	}
	has, err := s.hasIndex("model_route", "uk_model_route_model_channel_tenant")
	if err != nil || has {
		return err
	}
	_, err = s.DB.Exec(`ALTER TABLE model_route ADD UNIQUE KEY uk_model_route_model_channel_tenant (public_model, channel_id, tenant_key)`)
	if err != nil {
		return fmt.Errorf("migrate model_route tenant unique: %w", err)
	}
	return nil
}

func (s *Store) ensureRateLimitShape() error {
	ok, err := s.hasColumn("rate_limit_policy", "public_model")
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	var narrow int
	if err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'rate_limit_policy'
		  AND COLUMN_NAME = 'scope' AND CHARACTER_MAXIMUM_LENGTH < 32`).Scan(&narrow); err != nil {
		return err
	}
	if narrow > 0 {
		if _, err := s.DB.Exec(`ALTER TABLE rate_limit_policy MODIFY COLUMN scope VARCHAR(32) NOT NULL`); err != nil {
			return fmt.Errorf("migrate rate_limit_policy.scope: %w", err)
		}
	}
	hasNew, err := s.hasIndex("rate_limit_policy", "uk_rate_limit_scope_metric_model")
	if err != nil {
		return err
	}
	if !hasNew {
		if _, err := s.DB.Exec(`ALTER TABLE rate_limit_policy ADD UNIQUE KEY uk_rate_limit_scope_metric_model (scope, scope_id, metric, public_model)`); err != nil {
			return fmt.Errorf("migrate rate_limit unique: %w", err)
		}
	}
	hasOld, err := s.hasIndex("rate_limit_policy", "uk_rate_limit_scope_metric")
	if err != nil {
		return err
	}
	if hasOld {
		if _, err := s.DB.Exec(`ALTER TABLE rate_limit_policy DROP INDEX uk_rate_limit_scope_metric`); err != nil {
			return fmt.Errorf("migrate rate_limit drop old unique: %w", err)
		}
	}
	return nil
}

func (s *Store) ensurePricingTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS exchange_rate (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  from_ccy VARCHAR(8) NOT NULL,
		  to_ccy VARCHAR(8) NOT NULL,
		  rate DECIMAL(20,8) NOT NULL,
		  effective_from DATETIME(3) NOT NULL,
		  source VARCHAR(64) NOT NULL DEFAULT '',
		  status VARCHAR(16) NOT NULL DEFAULT 'published',
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_fx_pair_from (from_ccy, to_ccy, effective_from)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS rating_accumulator (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  tenant_id BIGINT NOT NULL,
		  public_model VARCHAR(128) NOT NULL,
		  period_start DATETIME(3) NOT NULL,
		  period_end DATETIME(3) NOT NULL,
		  settled_tokens BIGINT NOT NULL DEFAULT 0,
		  version BIGINT NOT NULL DEFAULT 0,
		  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_rating_acc (tenant_id, public_model, period_start)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
	for _, stmt := range stmts {
		if _, err := s.DB.Exec(stmt); err != nil {
			return fmt.Errorf("migrate pricing table: %w", err)
		}
	}
	hasKey, err := s.hasColumn("price_plan", "tenant_key")
	if err != nil {
		return err
	}
	if !hasKey {
		if _, err := s.DB.Exec(`ALTER TABLE price_plan ADD COLUMN tenant_key BIGINT AS (IFNULL(tenant_id, 0)) STORED`); err != nil {
			return fmt.Errorf("migrate price_plan.tenant_key: %w", err)
		}
	}
	hasNew, err := s.hasIndex("price_plan", "uk_price_plan_model_tenant_version")
	if err != nil {
		return err
	}
	if !hasNew {
		if _, err := s.DB.Exec(`ALTER TABLE price_plan ADD UNIQUE KEY uk_price_plan_model_tenant_version (public_model, tenant_key, version)`); err != nil {
			return fmt.Errorf("migrate price_plan unique: %w", err)
		}
	}
	hasOld, err := s.hasIndex("price_plan", "uk_price_plan_model_version")
	if err != nil {
		return err
	}
	if hasOld {
		if _, err := s.DB.Exec(`ALTER TABLE price_plan DROP INDEX uk_price_plan_model_version`); err != nil {
			return fmt.Errorf("migrate price_plan drop old unique: %w", err)
		}
	}
	return nil
}

func (s *Store) ensureNotifyDestination() error {
	_, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS notify_destination (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  tenant_id BIGINT NOT NULL,
		  channel VARCHAR(16) NOT NULL,
		  target VARCHAR(512) NOT NULL,
		  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_notify_dest (tenant_id, channel),
		  CONSTRAINT fk_notify_dest_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err != nil {
		return fmt.Errorf("migrate notify_destination: %w", err)
	}
	return nil
}

func (s *Store) ensureIdentityTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS kyc_record (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  tenant_id BIGINT NOT NULL,
		  user_id BIGINT NOT NULL,
		  subject VARCHAR(16) NOT NULL DEFAULT 'personal',
		  id_type VARCHAR(32) NOT NULL,
		  id_number_hash CHAR(64) NOT NULL,
		  id_number_mask VARCHAR(32) NOT NULL,
		  doc_object_key VARCHAR(512) NULL,
		  company_name VARCHAR(128) NULL,
		  legal_person VARCHAR(64) NULL,
		  applicant_role VARCHAR(16) NULL,
		  license_object_key VARCHAR(512) NULL,
		  auth_object_key VARCHAR(512) NULL,
		  verify_method VARCHAR(32) NULL,
		  status VARCHAR(16) NOT NULL,
		  reject_reason VARCHAR(255) NULL,
		  verified_at DATETIME(3) NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  INDEX idx_kyc_tenant (tenant_id, created_at),
		  CONSTRAINT fk_kyc_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id),
		  CONSTRAINT fk_kyc_user FOREIGN KEY (user_id) REFERENCES admin_user (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS tenant_email_domain (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  tenant_id BIGINT NOT NULL,
		  domain VARCHAR(255) NOT NULL,
		  status VARCHAR(16) NOT NULL DEFAULT 'pending',
		  token_hash CHAR(64) NULL,
		  verified_at DATETIME(3) NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_email_domain (domain),
		  INDEX idx_email_domain_tenant (tenant_id),
		  CONSTRAINT fk_email_domain_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS member_invite (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  tenant_id BIGINT NOT NULL,
		  email VARCHAR(255) NULL,
		  phone VARCHAR(32) NULL,
		  user_id BIGINT NULL,
		  code_hash CHAR(64) NOT NULL,
		  expire_at DATETIME(3) NOT NULL,
		  consumed_at DATETIME(3) NULL,
		  declined_at DATETIME(3) NULL,
		  revoked_at DATETIME(3) NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_member_invite_hash (code_hash),
		  INDEX idx_member_invite_email (email),
		  INDEX idx_member_invite_user (user_id),
		  CONSTRAINT fk_member_invite_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS corporate_transfer (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  tenant_id BIGINT NOT NULL,
		  user_id BIGINT NOT NULL,
		  amount DECIMAL(20,4) NOT NULL,
		  status VARCHAR(16) NOT NULL DEFAULT 'submitted',
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  INDEX idx_corp_tenant (tenant_id, created_at),
		  CONSTRAINT fk_corp_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS kyc_payment_challenge (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  kyc_id BIGINT NOT NULL,
		  tenant_id BIGINT NOT NULL,
		  expected_amount DECIMAL(20,4) NOT NULL,
		  attempts INT NOT NULL DEFAULT 0,
		  status VARCHAR(16) NOT NULL DEFAULT 'pending',
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  matched_at DATETIME(3) NULL,
		  UNIQUE KEY uk_kyc_pay (kyc_id),
		  INDEX idx_kyc_pay_tenant (tenant_id),
		  CONSTRAINT fk_kyc_pay_record FOREIGN KEY (kyc_id) REFERENCES kyc_record (id),
		  CONSTRAINT fk_kyc_pay_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
	for _, stmt := range stmts {
		if _, err := s.DB.Exec(stmt); err != nil {
			return fmt.Errorf("migrate identity table: %w", err)
		}
	}
	if err := s.ensureGatewayRouteTables(); err != nil {
		return err
	}
	if err := s.migrateKYCColumns(); err != nil {
		return err
	}
	return s.migrateKYCPaymentColumns()
}

func (s *Store) ensureGatewayRouteTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS gateway_route_policy (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  scope VARCHAR(32) NOT NULL,
		  tenant_id BIGINT NULL,
		  public_model VARCHAR(128) NULL,
		  failover_attempts INT NULL,
		  sticky VARCHAR(16) NULL,
		  cache VARCHAR(16) NULL,
		  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
		  tenant_key BIGINT AS (IFNULL(tenant_id, 0)) STORED,
		  model_key VARCHAR(128) AS (IFNULL(public_model, '')) STORED,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_gateway_route_policy (scope, tenant_key, model_key)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS channel_credential (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  channel_id BIGINT NOT NULL,
		  slot INT NOT NULL,
		  credential_ref VARCHAR(2048) NOT NULL,
		  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_channel_credential_slot (channel_id, slot),
		  CONSTRAINT fk_channel_credential_channel FOREIGN KEY (channel_id) REFERENCES channel (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
	for _, stmt := range stmts {
		if _, err := s.DB.Exec(stmt); err != nil {
			return fmt.Errorf("migrate gateway route table: %w", err)
		}
	}
	return nil
}

func (s *Store) migrateKYCColumns() error {
	adds := []struct {
		column string
		ddl    string
	}{
		{"subject", "ALTER TABLE kyc_record ADD COLUMN subject VARCHAR(16) NOT NULL DEFAULT 'personal'"},
		{"company_name", "ALTER TABLE kyc_record ADD COLUMN company_name VARCHAR(128) NULL"},
		{"legal_person", "ALTER TABLE kyc_record ADD COLUMN legal_person VARCHAR(64) NULL"},
		{"applicant_role", "ALTER TABLE kyc_record ADD COLUMN applicant_role VARCHAR(16) NULL"},
		{"license_object_key", "ALTER TABLE kyc_record ADD COLUMN license_object_key VARCHAR(512) NULL"},
		{"auth_object_key", "ALTER TABLE kyc_record ADD COLUMN auth_object_key VARCHAR(512) NULL"},
		{"verify_method", "ALTER TABLE kyc_record ADD COLUMN verify_method VARCHAR(32) NULL"},
		{"credit_code", "ALTER TABLE kyc_record ADD COLUMN credit_code VARCHAR(32) NULL"},
		{"legal_id_hash", "ALTER TABLE kyc_record ADD COLUMN legal_id_hash CHAR(64) NULL"},
		{"legal_id_mask", "ALTER TABLE kyc_record ADD COLUMN legal_id_mask VARCHAR(32) NULL"},
		{"face_certify_id", "ALTER TABLE kyc_record ADD COLUMN face_certify_id VARCHAR(128) NULL"},
	}
	addedSubject := false
	for _, a := range adds {
		ok, err := s.hasColumn("kyc_record", a.column)
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		if _, err := s.DB.Exec(a.ddl); err != nil {
			if !dupColumn(err) {
				return fmt.Errorf("migrate kyc_record.%s: %w", a.column, err)
			}
		}
		if a.column == "subject" {
			addedSubject = true
		}
	}
	if !addedSubject {
		return nil
	}
	// Rows created before subject existed belong to the tenant they were filed on.
	if _, err := s.DB.Exec(`
		UPDATE kyc_record r
		JOIN tenant t ON t.id = r.tenant_id
		SET r.subject = 'enterprise'
		WHERE t.kind = 'enterprise' AND r.subject = 'personal'`); err != nil {
		return fmt.Errorf("migrate kyc_record subject: %w", err)
	}
	return nil
}

func (s *Store) migrateKYCPaymentColumns() error {
	adds := []struct {
		column string
		ddl    string
	}{
		{"payee_name", "ALTER TABLE kyc_payment_challenge ADD COLUMN payee_name VARCHAR(128) NOT NULL DEFAULT ''"},
		{"payee_bank", "ALTER TABLE kyc_payment_challenge ADD COLUMN payee_bank VARCHAR(128) NOT NULL DEFAULT ''"},
		{"payee_account", "ALTER TABLE kyc_payment_challenge ADD COLUMN payee_account VARCHAR(64) NOT NULL DEFAULT ''"},
		{"dispatched_at", "ALTER TABLE kyc_payment_challenge ADD COLUMN dispatched_at DATETIME(3) NULL"},
	}
	for _, a := range adds {
		ok, err := s.hasColumn("kyc_payment_challenge", a.column)
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		if _, err := s.DB.Exec(a.ddl); err != nil {
			if !dupColumn(err) {
				return fmt.Errorf("migrate kyc_payment_challenge.%s: %w", a.column, err)
			}
		}
	}
	return nil
}

func (s *Store) migratePortal() error {
	if _, err := s.DB.Exec(`UPDATE admin_user SET email = NULL WHERE email = ''`); err != nil {
		return fmt.Errorf("migrate admin_user.email empty: %w", err)
	}
	if _, err := s.DB.Exec(`UPDATE admin_user SET phone = NULL WHERE phone = ''`); err != nil {
		return fmt.Errorf("migrate admin_user.phone empty: %w", err)
	}
	if _, err := s.DB.Exec(`
		UPDATE admin_user u
		JOIN user_tenant_binding b ON b.user_id = u.id AND b.role_code = 'individual' AND b.status = 'active'
		JOIN tenant t ON t.id = b.tenant_id AND t.kind = 'personal'
		SET u.display_name = t.name
		WHERE IFNULL(u.display_name, '') <> t.name`); err != nil {
		return fmt.Errorf("migrate personal account name: %w", err)
	}
	hasPhone, err := s.hasIndex("admin_user", "uk_admin_user_phone")
	if err != nil {
		return err
	}
	if !hasPhone {
		if _, err := s.DB.Exec(`ALTER TABLE admin_user ADD UNIQUE KEY uk_admin_user_phone (phone)`); err != nil {
			return fmt.Errorf("migrate admin_user.uk_admin_user_phone: %w", err)
		}
	}
	hasCodes, err := s.hasTable("phone_login_code")
	if err != nil {
		return err
	}
	if !hasCodes {
		if _, err := s.DB.Exec(`
			CREATE TABLE IF NOT EXISTS phone_login_code (
			  id BIGINT PRIMARY KEY AUTO_INCREMENT,
			  phone VARCHAR(20) NOT NULL,
			  code_hash CHAR(64) NOT NULL,
			  expire_at DATETIME(3) NOT NULL,
			  consumed_at DATETIME(3) NULL,
			  attempts INT NOT NULL DEFAULT 0,
			  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
			  INDEX idx_phone_login_code_phone (phone, created_at)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
			return fmt.Errorf("migrate phone_login_code: %w", err)
		}
	}
	hasIdx, err := s.hasIndex("admin_user", "uk_admin_user_email")
	if err != nil {
		return err
	}
	if !hasIdx {
		if _, err := s.DB.Exec(`ALTER TABLE admin_user ADD UNIQUE KEY uk_admin_user_email (email)`); err != nil {
			return fmt.Errorf("migrate admin_user.uk_admin_user_email: %w", err)
		}
	}
	ok, err := s.hasTable("email_verify_token")
	if err != nil || ok {
		return err
	}
	_, err = s.DB.Exec(`
		CREATE TABLE IF NOT EXISTS email_verify_token (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  user_id BIGINT NOT NULL,
		  token_hash CHAR(64) NOT NULL,
		  expire_at DATETIME(3) NOT NULL,
		  consumed_at DATETIME(3) NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_email_verify_hash (token_hash),
		  INDEX idx_email_verify_user (user_id),
		  CONSTRAINT fk_email_verify_user FOREIGN KEY (user_id) REFERENCES admin_user (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err != nil {
		return fmt.Errorf("migrate email_verify_token: %w", err)
	}
	return nil
}

func (s *Store) migrateAdminUserSSO() error {
	ok, err := s.hasColumn("admin_user", "password_hash")
	if err != nil || !ok {
		return err
	}
	if _, err := s.DB.Exec(`ALTER TABLE admin_user MODIFY COLUMN password_hash VARCHAR(255) NULL`); err != nil {
		return fmt.Errorf("migrate admin_user.password_hash null: %w", err)
	}
	hasIdx, err := s.hasIndex("admin_user", "uk_admin_user_idp")
	if err != nil {
		return err
	}
	if !hasIdx {
		if _, err := s.DB.Exec(`ALTER TABLE admin_user ADD UNIQUE KEY uk_admin_user_idp (idp_id, idp_sub)`); err != nil {
			return fmt.Errorf("migrate admin_user.uk_admin_user_idp: %w", err)
		}
	}
	return nil
}

func (s *Store) ensureAuthIdPTables() error {
	ok, err := s.hasTable("auth_idp")
	if err != nil {
		return err
	}
	if !ok {
		if _, err := s.DB.Exec(`
			CREATE TABLE IF NOT EXISTS auth_idp (
			  id BIGINT PRIMARY KEY AUTO_INCREMENT,
			  name VARCHAR(128) NOT NULL,
			  type VARCHAR(16) NOT NULL,
			  issuer VARCHAR(512) NULL,
			  client_id VARCHAR(255) NULL,
			  client_secret_ref VARCHAR(512) NULL,
			  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
			  extra JSON NULL,
			  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
			  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
			  UNIQUE KEY uk_auth_idp_name (name)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
			return fmt.Errorf("migrate auth_idp: %w", err)
		}
	}
	ok, err = s.hasTable("auth_idp_role_map")
	if err != nil || ok {
		return err
	}
	_, err = s.DB.Exec(`
		CREATE TABLE IF NOT EXISTS auth_idp_role_map (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  idp_id BIGINT NOT NULL,
		  external_group VARCHAR(255) NOT NULL,
		  role_code VARCHAR(64) NOT NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_idp_group (idp_id, external_group),
		  CONSTRAINT fk_idp_map_idp FOREIGN KEY (idp_id) REFERENCES auth_idp (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err != nil {
		return fmt.Errorf("migrate auth_idp_role_map: %w", err)
	}
	return nil
}

func (s *Store) migrateDisabledTenants() error {
	_, err := s.DB.Exec(`
		UPDATE tenant
		SET status = 'suspended', status_reason = IFNULL(NULLIF(status_reason, ''), 'manual')
		WHERE status = 'disabled'`)
	if err != nil {
		return fmt.Errorf("migrate tenant.disabled: %w", err)
	}
	return nil
}

func (s *Store) backfillBillDueAt() error {
	ok, err := s.hasColumn("billing_record", "due_at")
	if err != nil || !ok {
		return err
	}
	_, err = s.DB.Exec(`
		UPDATE billing_record b
		JOIN tenant t ON t.id = b.tenant_id
		LEFT JOIN (
			SELECT bill_no, COALESCE(SUM(amount), 0) AS credited
			FROM billing_adjustment
			GROUP BY bill_no
		) a ON a.bill_no = b.bill_no
		SET b.due_at = DATE_ADD(b.created_at, INTERVAL 7 DAY)
		WHERE b.due_at IS NULL
		  AND b.status IN ('billed', 'issued')
		  AND b.paid_at IS NULL
		  AND IFNULL(t.billing_mode, 'prepaid') = 'postpay'
		  AND b.total_amount - IFNULL(a.credited, 0) > 0`)
	if err != nil {
		return fmt.Errorf("migrate billing_record.due_at backfill: %w", err)
	}
	return nil
}

func (s *Store) splitMeteringFromInvoice() error {
	ok, err := s.hasColumn("tenant", "metering_window")
	if err != nil || !ok {
		return err
	}
	_, err = s.DB.Exec(`
		UPDATE tenant
		SET metering_window = billing_cycle,
		    billing_cycle = 'daily'
		WHERE billing_cycle IN ('minutely', 'hourly')`)
	if err != nil {
		return fmt.Errorf("migrate tenant metering_window split: %w", err)
	}
	return nil
}

func (s *Store) backfillJimengAdapter() error {
	if _, err := s.DB.Exec(`
		UPDATE channel
		SET adapter = 'volc_visual',
		    timeout_ms = CASE WHEN IFNULL(timeout_ms, 0) = 0 THEN 300000 ELSE timeout_ms END
		WHERE (adapter IS NULL OR adapter = '')
		  AND (base_url LIKE '%://visual.volcengineapi.com'
		    OR base_url LIKE '%://visual.volcengineapi.com/%'
		    OR base_url LIKE '%://visual.volcengineapi.com?%')`); err != nil {
		return fmt.Errorf("backfill jimeng adapter: %w", err)
	}
	if _, err := s.DB.Exec(`
		UPDATE model_route r
		JOIN channel c ON c.id = r.channel_id
		SET r.modality = 'image'
		WHERE c.adapter = 'volc_visual'
		  AND IFNULL(r.modality, 'chat') = 'chat'`); err != nil {
		return fmt.Errorf("backfill jimeng modality: %w", err)
	}
	return nil
}

func (s *Store) backfillSKUBillUnit() error {
	ok, err := s.hasColumn("resource_sku", "bill_unit")
	if err != nil || !ok {
		return err
	}
	stmts := []string{
		`UPDATE resource_sku SET bill_unit = 'million_tokens' WHERE resource_type = 'token' AND (bill_unit = '' OR bill_unit = 'million_tokens')`,
		`UPDATE resource_sku SET bill_unit = 'gpu_second' WHERE resource_type = 'compute' AND billing_mode = 'metered' AND (bill_unit = '' OR bill_unit = 'million_tokens')`,
		`UPDATE resource_sku SET bill_unit = 'month' WHERE resource_type = 'compute' AND billing_mode = 'subscription' AND (bill_unit = '' OR bill_unit = 'million_tokens')`,
		`UPDATE resource_sku SET bill_unit = 'gb' WHERE resource_type = 'storage' AND billing_mode = 'metered' AND (bill_unit = '' OR bill_unit = 'million_tokens')`,
		`UPDATE resource_sku SET bill_unit = 'gb_month' WHERE resource_type = 'storage' AND billing_mode = 'subscription' AND (bill_unit = '' OR bill_unit = 'million_tokens')`,
		`UPDATE resource_sku SET bill_unit = 'mbps' WHERE resource_type = 'network' AND billing_mode = 'metered' AND (bill_unit = '' OR bill_unit = 'million_tokens')`,
		`UPDATE resource_sku SET bill_unit = 'month' WHERE resource_type = 'network' AND billing_mode = 'subscription' AND (bill_unit = '' OR bill_unit = 'million_tokens')`,
	}
	for _, q := range stmts {
		if _, err := s.DB.Exec(q); err != nil {
			return fmt.Errorf("migrate resource_sku.bill_unit: %w", err)
		}
	}
	return nil
}

func (s *Store) ensureCreditWalletTable() error {
	ok, err := s.hasTable("credit_wallet")
	if err != nil || ok {
		return err
	}
	_, err = s.DB.Exec(`
		CREATE TABLE IF NOT EXISTS credit_wallet (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  tenant_id BIGINT NOT NULL,
		  kind VARCHAR(16) NOT NULL,
		  bundle_id BIGINT NULL,
		  order_no VARCHAR(64) NULL,
		  remaining DECIMAL(20,8) NOT NULL DEFAULT 0,
		  reserved DECIMAL(20,8) NOT NULL DEFAULT 0,
		  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
		  expire_at DATETIME(3) NOT NULL,
		  status VARCHAR(16) NOT NULL DEFAULT 'active',
		  version BIGINT NOT NULL DEFAULT 0,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
		  INDEX idx_credit_wallet_tenant (tenant_id, status, expire_at),
		  UNIQUE KEY uk_credit_wallet_order (order_no)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err != nil {
		return fmt.Errorf("migrate credit_wallet: %w", err)
	}
	return nil
}

func (s *Store) ensureCreditReservationTable() error {
	ok, err := s.hasTable("credit_reservation")
	if err != nil || ok {
		return err
	}
	_, err = s.DB.Exec(`
		CREATE TABLE IF NOT EXISTS credit_reservation (
		  hold_id VARCHAR(64) NOT NULL,
		  wallet_id BIGINT NOT NULL,
		  amount DECIMAL(20,8) NOT NULL,
		  PRIMARY KEY (hold_id, wallet_id),
		  CONSTRAINT fk_credit_res_wallet FOREIGN KEY (wallet_id) REFERENCES credit_wallet (id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err != nil {
		return fmt.Errorf("migrate credit_reservation: %w", err)
	}
	return nil
}

func (s *Store) retireTokenSale() error {
	stmts := []string{
		`UPDATE resource_sku SET status = 'off_sale' WHERE resource_type = 'token' AND status <> 'off_sale'`,
		`DELETE bi FROM bundle_item bi INNER JOIN resource_sku s ON s.id = bi.sku_id WHERE s.resource_type = 'token'`,
		`DELETE r FROM credit_reservation r INNER JOIN credit_wallet w ON w.id = r.wallet_id WHERE w.kind = 'bundle'`,
		`DELETE FROM credit_wallet WHERE kind = 'bundle'`,
		`DELETE FROM ledger WHERE type = 'BUNDLE_CHARGE'`,
		`DELETE rb FROM resource_binding rb INNER JOIN resource_instance ri ON ri.instance_id = rb.instance_id WHERE ri.resource_type = 'token'`,
		`DELETE rb FROM resource_binding rb INNER JOIN resource_instance ri ON ri.instance_id = rb.bind_instance_id WHERE ri.resource_type = 'token'`,
		`DELETE oi FROM order_item oi INNER JOIN resource_sku s ON s.id = oi.sku_id WHERE s.resource_type = 'token'`,
		`DELETE oi FROM order_item oi INNER JOIN resource_sku s ON s.sku_code = oi.sku_code WHERE s.resource_type = 'token'`,
		`DELETE FROM resource_instance WHERE resource_type = 'token'`,
	}
	for _, q := range stmts {
		if _, err := s.DB.Exec(q); err != nil {
			return fmt.Errorf("retire token sale: %w", err)
		}
	}
	return nil
}

func (s *Store) ensureCreditWalletOrderKey() error {
	ok, err := s.hasColumn("credit_wallet", "order_no")
	if err != nil || !ok {
		return err
	}
	has, err := s.hasIndex("credit_wallet", "uk_credit_wallet_order")
	if err != nil || has {
		return err
	}
	_, err = s.DB.Exec(`ALTER TABLE credit_wallet ADD UNIQUE KEY uk_credit_wallet_order (order_no)`)
	if err != nil {
		return fmt.Errorf("migrate credit_wallet.order_no: %w", err)
	}
	return nil
}

func (s *Store) ensureTokenBlacklistTable() error {
	ok, err := s.hasTable("token_blacklist")
	if err != nil || ok {
		return err
	}
	_, err = s.DB.Exec(`
		CREATE TABLE IF NOT EXISTS token_blacklist (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  kind VARCHAR(16) NOT NULL,
		  token_hash CHAR(64) NULL,
		  token_prefix VARCHAR(32) NULL,
		  reason VARCHAR(255) NULL,
		  expire_at DATETIME(3) NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  INDEX idx_token_bl_hash (token_hash),
		  INDEX idx_token_bl_prefix (token_prefix)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err != nil {
		return fmt.Errorf("migrate token_blacklist: %w", err)
	}
	return nil
}

func (s *Store) ensureIPBlacklistTable() error {
	ok, err := s.hasTable("ip_blacklist")
	if err != nil || ok {
		return err
	}
	_, err = s.DB.Exec(`
		CREATE TABLE IF NOT EXISTS ip_blacklist (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  cidr VARCHAR(64) NOT NULL,
		  reason VARCHAR(255) NULL,
		  expire_at DATETIME(3) NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  INDEX idx_ip_bl_expire (expire_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	if err != nil {
		return fmt.Errorf("migrate ip_blacklist: %w", err)
	}
	return nil
}

func (s *Store) relaxKBPublicModel() error {
	ok, err := s.hasTable("knowledge_base")
	if err != nil || !ok {
		return err
	}
	if _, err := s.DB.Exec(`ALTER TABLE knowledge_base MODIFY COLUMN public_model VARCHAR(128) NULL`); err != nil {
		return fmt.Errorf("migrate knowledge_base.public_model null: %w", err)
	}
	if _, err := s.DB.Exec(`UPDATE knowledge_base SET public_model = NULL WHERE public_model = ''`); err != nil {
		return fmt.Errorf("migrate knowledge_base.public_model empty: %w", err)
	}
	return nil
}

func (s *Store) ensureBundleScenarios() error {
	if _, err := s.DB.Exec(`
		CREATE TABLE IF NOT EXISTS bundle_scenario (
		  code VARCHAR(32) NOT NULL,
		  name VARCHAR(64) NOT NULL,
		  summary VARCHAR(240) NOT NULL DEFAULT '',
		  required_types JSON NOT NULL,
		  sort INT NOT NULL DEFAULT 0,
		  status VARCHAR(16) NOT NULL DEFAULT 'active',
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
		  PRIMARY KEY (code)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
		return fmt.Errorf("migrate bundle_scenario: %w", err)
	}
	if _, err := s.DB.Exec(`
		INSERT IGNORE INTO bundle_scenario (code, name, summary, required_types, sort, status) VALUES
		  ('inference', '模型推理', '一套可开通的推理资源。GPU 上的模型就是开通实例时用的模型。', '["compute","storage","network"]', 1, 'active'),
		  ('training', '模型训练', '仍是 GPU、存储和网络。区别只在套餐里的卡数和容量。', '["compute","storage","network"]', 2, 'active'),
		  ('hpc', '高性能计算', '仍是 GPU、存储和网络。套餐里的 GPU 仍带一个已启用模型。', '["compute","storage","network"]', 3, 'active'),
		  ('general', '通用', '未分类的套餐，至少一件商品。', '[]', 4, 'active')`); err != nil {
		return fmt.Errorf("migrate bundle_scenario seed: %w", err)
	}
	hasIdx, err := s.hasIndex("bundle", "idx_bundle_scenario")
	if err != nil {
		return err
	}
	if !hasIdx {
		if _, err := s.DB.Exec(`ALTER TABLE bundle ADD INDEX idx_bundle_scenario (scenario_code)`); err != nil {
			return fmt.Errorf("migrate bundle.scenario_code index: %w", err)
		}
	}
	hasFK, err := s.hasConstraint("bundle", "fk_bundle_scenario")
	if err != nil {
		return err
	}
	if !hasFK {
		if _, err := s.DB.Exec(`ALTER TABLE bundle ADD CONSTRAINT fk_bundle_scenario FOREIGN KEY (scenario_code) REFERENCES bundle_scenario (code)`); err != nil {
			return fmt.Errorf("migrate bundle.scenario_code fk: %w", err)
		}
	}
	if _, err := s.DB.Exec(`
		UPDATE bundle SET scenario_code = 'inference'
		WHERE name = 'GPU 工作站' AND scenario_code = 'general'`); err != nil {
		return fmt.Errorf("migrate bundle gpu workstation scenario: %w", err)
	}
	return nil
}

func (s *Store) hasConstraint(table, name string) (bool, error) {
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM information_schema.TABLE_CONSTRAINTS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND CONSTRAINT_NAME = ?`,
		table, name).Scan(&n)
	return n > 0, err
}

func (s *Store) hasTable(table string) (bool, error) {
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?`, table).Scan(&n)
	return n > 0, err
}

func (s *Store) ensureChannelProviderKey() error {
	has, err := s.hasIndex("channel", "uk_channel_provider")
	if err != nil || has {
		return err
	}
	if _, err := s.DB.Exec(channelProviderIndexDDL); err != nil {
		return fmt.Errorf("migrate channel.uk_channel_provider: %w", err)
	}
	return nil
}

func (s *Store) hasIndex(table, index string) (bool, error) {
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ?`,
		table, index).Scan(&n)
	return n > 0, err
}

func dupColumn(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Duplicate column")
}

func (s *Store) hasColumn(table, column string) (bool, error) {
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?`,
		table, column).Scan(&n)
	return n > 0, err
}
