CREATE TABLE IF NOT EXISTS channel (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  name VARCHAR(128) NOT NULL,
  base_url VARCHAR(512) NOT NULL,
  credential_ref VARCHAR(2048) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  extra_headers JSON NULL,
  health_path VARCHAR(256) NULL,
  timeout_ms INT NULL,
  breaker_policy JSON NULL,
  provider_code VARCHAR(32) NULL,
  adapter VARCHAR(32) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_channel_provider (provider_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS model_route (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  public_model VARCHAR(128) NOT NULL,
  channel_id BIGINT NOT NULL,
  upstream_model VARCHAR(128) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  weight INT NOT NULL DEFAULT 1,
  priority INT NULL,
  tenant_id BIGINT NULL,
  cost_coef DECIMAL(20,8) NULL,
  cost_input_price DECIMAL(20,8) NULL,
  cost_output_price DECIMAL(20,8) NULL,
  cost_unit_price DECIMAL(20,8) NULL,
  modality VARCHAR(16) NOT NULL DEFAULT 'chat',
  tenant_key BIGINT AS (IFNULL(tenant_id, 0)) STORED,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_model_route_public (public_model),
  UNIQUE KEY uk_model_route_model_channel_tenant (public_model, channel_id, tenant_key),
  CONSTRAINT fk_model_route_channel FOREIGN KEY (channel_id) REFERENCES channel (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS gateway_route_policy (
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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS channel_credential (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  channel_id BIGINT NOT NULL,
  slot INT NOT NULL,
  credential_ref VARCHAR(2048) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_channel_credential_slot (channel_id, slot),
  CONSTRAINT fk_channel_credential_channel FOREIGN KEY (channel_id) REFERENCES channel (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS media_task (
  id VARCHAR(64) PRIMARY KEY,
  request_id VARCHAR(64) NOT NULL,
  tenant_id BIGINT NOT NULL,
  token_id BIGINT NOT NULL DEFAULT 0,
  public_model VARCHAR(128) NOT NULL,
  channel_id BIGINT NOT NULL DEFAULT 0,
  upstream_task_id VARCHAR(128) NULL,
  kind VARCHAR(16) NOT NULL,
  status VARCHAR(16) NOT NULL,
  prompt VARCHAR(1024) NOT NULL DEFAULT '',
  result_json JSON NULL,
  error_code VARCHAR(32) NULL,
  error_message VARCHAR(512) NULL,
  bill_quantity DECIMAL(20,8) NOT NULL DEFAULT 0,
  bill_unit VARCHAR(32) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  finished_at DATETIME(3) NULL,
  expires_at DATETIME(3) NULL,
  INDEX idx_media_task_tenant (tenant_id, created_at),
  INDEX idx_media_task_status (status, updated_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS tenant (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  name VARCHAR(128) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  billing_cycle VARCHAR(16) NOT NULL DEFAULT 'monthly',
  metering_window VARCHAR(16) NOT NULL DEFAULT 'hourly',
  settlement_currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai',
  billing_mode VARCHAR(16) NOT NULL DEFAULT 'prepaid',
  grace_days INT NULL,
  grace_until DATETIME(3) NULL,
  status_reason VARCHAR(16) NULL,
  kind VARCHAR(16) NOT NULL DEFAULT 'enterprise',
  kyc_status VARCHAR(16) NOT NULL DEFAULT 'none',
  fail_charge_policy VARCHAR(16) NOT NULL DEFAULT 'waive',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_tenant_name (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS token (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  tenant_id BIGINT NOT NULL,
  user_id BIGINT NULL,
  name VARCHAR(128) NOT NULL,
  token_hash CHAR(64) NOT NULL,
  token_prefix VARCHAR(32) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  expire_at DATETIME(3) NULL,
  last_used_at DATETIME(3) NULL,
  allowed_models JSON NULL,
  ip_allowlist JSON NULL,
  rotated_from_id BIGINT NULL,
  rotate_expire_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  revoked_at DATETIME(3) NULL,
  UNIQUE KEY uk_token_hash (token_hash),
  INDEX idx_token_prefix (token_prefix),
  INDEX idx_token_tenant (tenant_id),
  INDEX idx_token_rotated_from (rotated_from_id),
  CONSTRAINT fk_token_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS ip_blacklist (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  cidr VARCHAR(64) NOT NULL,
  reason VARCHAR(255) NULL,
  expire_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_ip_bl_expire (expire_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS admin_user (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  name VARCHAR(128) NOT NULL,
  password_hash VARCHAR(255) NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  idp_id BIGINT NULL,
  idp_sub VARCHAR(255) NULL,
  email VARCHAR(255) NULL,
  email_status VARCHAR(16) NOT NULL DEFAULT 'verified',
  signing_entity VARCHAR(255) NULL,
  display_name VARCHAR(128) NULL,
  phone VARCHAR(20) NULL,
  pending_email VARCHAR(255) NULL,
  must_change_password TINYINT(1) NOT NULL DEFAULT 0,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_admin_user_name (name),
  UNIQUE KEY uk_admin_user_idp (idp_id, idp_sub),
  UNIQUE KEY uk_admin_user_email (email),
  UNIQUE KEY uk_admin_user_phone (phone)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 20: email verification token. Plaintext is only handed to the mailer.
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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Portal phone login. Plaintext code is only returned when verify tokens are exposed for local dev.
CREATE TABLE IF NOT EXISTS phone_login_code (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  phone VARCHAR(20) NOT NULL,
  code_hash CHAR(64) NOT NULL,
  expire_at DATETIME(3) NOT NULL,
  consumed_at DATETIME(3) NULL,
  attempts INT NOT NULL DEFAULT 0,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_phone_login_code_phone (phone, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS admin_role (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  code VARCHAR(64) NOT NULL,
  name VARCHAR(128) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  UNIQUE KEY uk_admin_role_code (code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS capability (
  code VARCHAR(64) PRIMARY KEY,
  name VARCHAR(128) NOT NULL,
  module VARCHAR(64) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS role_capability (
  role_id BIGINT NOT NULL,
  capability_code VARCHAR(64) NOT NULL,
  PRIMARY KEY (role_id, capability_code),
  CONSTRAINT fk_rc_role FOREIGN KEY (role_id) REFERENCES admin_role (id),
  CONSTRAINT fk_rc_cap FOREIGN KEY (capability_code) REFERENCES capability (code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS admin_user_role (
  user_id BIGINT NOT NULL,
  role_id BIGINT NOT NULL,
  PRIMARY KEY (user_id, role_id),
  CONSTRAINT fk_ur_user FOREIGN KEY (user_id) REFERENCES admin_user (id),
  CONSTRAINT fk_ur_role FOREIGN KEY (role_id) REFERENCES admin_role (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS user_tenant_binding (
  user_id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  role_code VARCHAR(64) NOT NULL,
  is_default TINYINT(1) NOT NULL DEFAULT 0,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (user_id, tenant_id),
  CONSTRAINT fk_utb_user FOREIGN KEY (user_id) REFERENCES admin_user (id),
  CONSTRAINT fk_utb_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 04 thresholds plus phase 24 scopes, algorithms, and degrade targets.
-- scope_id=0 means global or api. public_model is the model or API path.
-- Token.rpm / token.tpm are not columns and are not enforced.
CREATE TABLE IF NOT EXISTS rate_limit_policy (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  scope VARCHAR(32) NOT NULL,
  scope_id BIGINT NOT NULL DEFAULT 0,
  metric VARCHAR(16) NOT NULL,
  threshold INT NOT NULL,
  public_model VARCHAR(128) NOT NULL DEFAULT '',
  algo VARCHAR(16) NOT NULL DEFAULT 'fixed',
  action VARCHAR(16) NOT NULL DEFAULT 'deny',
  degrade_to VARCHAR(128) NULL,
  window_sec INT NOT NULL DEFAULT 60,
  max_wait_ms INT NOT NULL DEFAULT 0,
  priority INT NOT NULL DEFAULT 0,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_rate_limit_scope_metric_model (scope, scope_id, metric, public_model)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS quota_policy (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  scope VARCHAR(16) NOT NULL,
  scope_id BIGINT NOT NULL,
  period VARCHAR(16) NOT NULL DEFAULT 'monthly',
  limit_value BIGINT NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_quota_scope_period (scope, scope_id, period)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Spend budget: monthly money caps on the shared tenant wallet (no second accounts row).
CREATE TABLE IF NOT EXISTS spend_budget (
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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS spend_budget_usage (
  budget_id BIGINT NOT NULL,
  period_key VARCHAR(7) NOT NULL,
  spent DECIMAL(20,8) NOT NULL DEFAULT 0,
  PRIMARY KEY (budget_id, period_key),
  CONSTRAINT fk_spend_budget_usage_budget FOREIGN KEY (budget_id) REFERENCES spend_budget (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 14: request pre-validation. Hot path reads the snapshot, not this table.
CREATE TABLE IF NOT EXISTS request_validate_policy (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  scope VARCHAR(16) NOT NULL,
  scope_id BIGINT NOT NULL DEFAULT 0,
  max_tokens_limit INT NULL,
  temperature_min DECIMAL(8,4) NULL,
  temperature_max DECIMAL(8,4) NULL,
  top_p_min DECIMAL(8,4) NULL,
  top_p_max DECIMAL(8,4) NULL,
  allow_sse TINYINT(1) NOT NULL DEFAULT 1,
  allow_tools TINYINT(1) NOT NULL DEFAULT 1,
  allow_multimodal TINYINT(1) NOT NULL DEFAULT 1,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_validate_policy_scope (scope, scope_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 15: content safety. Gateway reads rules/words from the snapshot, not this table on the hot path.
CREATE TABLE IF NOT EXISTS safety_wordlist (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  name VARCHAR(128) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS safety_word (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  list_id BIGINT NOT NULL,
  word VARCHAR(128) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_safety_word (list_id, word),
  INDEX idx_safety_word_list (list_id, status),
  CONSTRAINT fk_safety_word_list FOREIGN KEY (list_id) REFERENCES safety_wordlist (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS safety_rule (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  scope VARCHAR(16) NOT NULL,
  scope_id BIGINT NOT NULL DEFAULT 0,
  public_model VARCHAR(128) NULL,
  kind VARCHAR(16) NOT NULL,
  action VARCHAR(16) NOT NULL,
  check_output TINYINT(1) NOT NULL DEFAULT 0,
  extra JSON NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_safety_rule_scope (scope, scope_id, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 06/07: request-level usage facts. No cost_amount. Extra metrics go in extra_usage JSON.
-- status is filled by the metering consumer (collected). Unique key stays on request_id.
CREATE TABLE IF NOT EXISTS usage_event (
  request_id VARCHAR(64) NOT NULL,
  tenant_id BIGINT NOT NULL,
  token_id BIGINT NOT NULL,
  model VARCHAR(128) NOT NULL,
  channel_id BIGINT NULL,
  prompt_tokens INT NOT NULL DEFAULT 0,
  completion_tokens INT NOT NULL DEFAULT 0,
  total_tokens INT NOT NULL DEFAULT 0,
  extra_usage JSON NULL,
  status_code INT NOT NULL,
  latency_ms INT NOT NULL DEFAULT 0,
  is_retry TINYINT(1) NOT NULL DEFAULT 0,
  source_ip VARCHAR(64) NULL,
  usage_incomplete TINYINT(1) NOT NULL DEFAULT 0,
  status VARCHAR(16) NOT NULL DEFAULT 'collected',
  sku_code VARCHAR(64) NULL,
  resource_id VARCHAR(64) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (request_id),
  INDEX idx_usage_event_created (created_at),
  INDEX idx_usage_event_tenant_created (tenant_id, created_at),
  INDEX idx_usage_event_model_created (model, created_at),
  INDEX idx_usage_event_resource (resource_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 07: hourly aggregation for reports. No request_id, no cost_amount.
CREATE TABLE IF NOT EXISTS usage_record (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  tenant_id BIGINT NOT NULL,
  model VARCHAR(128) NOT NULL,
  channel_id BIGINT NOT NULL DEFAULT 0,
  period_start DATETIME(3) NOT NULL,
  period_end DATETIME(3) NOT NULL,
  request_count BIGINT NOT NULL DEFAULT 0,
  total_tokens BIGINT NOT NULL DEFAULT 0,
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_usage_record_bucket (tenant_id, model, channel_id, period_start),
  INDEX idx_usage_record_period (period_start)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 08: funds live only here. No tenant.balance. No pricing_config.
CREATE TABLE IF NOT EXISTS accounts (
  account_id BIGINT PRIMARY KEY AUTO_INCREMENT,
  tenant_id BIGINT NOT NULL,
  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  available_credit DECIMAL(20,8) NOT NULL DEFAULT 0,
  frozen_credit DECIMAL(20,8) NOT NULL DEFAULT 0,
  credit_limit DECIMAL(20,8) NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  version BIGINT NOT NULL DEFAULT 0,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_accounts_tenant (tenant_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS holds (
  hold_id VARCHAR(64) PRIMARY KEY,
  account_id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  token_id BIGINT NULL,
  request_id VARCHAR(64) NOT NULL,
  model VARCHAR(128) NULL,
  cost_est DECIMAL(20,8) NOT NULL,
  gift_reserved DECIMAL(20,8) NOT NULL DEFAULT 0,
  cost_real DECIMAL(20,8) NULL,
  price_plan_id BIGINT NULL,
  exchange_rate_id BIGINT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'ACTIVE',
  expire_at DATETIME(3) NOT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_holds_request (request_id),
  INDEX idx_holds_active_expire (status, expire_at),
  INDEX idx_holds_tenant (tenant_id, created_at),
  INDEX idx_holds_token (token_id),
  CONSTRAINT fk_holds_account FOREIGN KEY (account_id) REFERENCES accounts (account_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS ledger (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  account_id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  request_id VARCHAR(64) NULL,
  hold_id VARCHAR(64) NULL,
  type VARCHAR(16) NOT NULL,
  amount DECIMAL(20,8) NOT NULL,
  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  input_tokens BIGINT NOT NULL DEFAULT 0,
  output_tokens BIGINT NOT NULL DEFAULT 0,
  price_version INT NULL,
  price_plan_id BIGINT NULL,
  rating_detail JSON NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'confirmed',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_ledger_request_type (request_id, type),
  INDEX idx_ledger_account_created (account_id, created_at),
  INDEX idx_ledger_tenant_created (tenant_id, created_at),
  CONSTRAINT fk_ledger_account FOREIGN KEY (account_id) REFERENCES accounts (account_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Gift / bundle remaining is money, same currency as ledger. Unused does not roll over.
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
  UNIQUE KEY uk_credit_wallet_order (order_no),
  CONSTRAINT fk_credit_wallet_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS credit_reservation (
  hold_id VARCHAR(64) NOT NULL,
  wallet_id BIGINT NOT NULL,
  amount DECIMAL(20,8) NOT NULL,
  PRIMARY KEY (hold_id, wallet_id),
  CONSTRAINT fk_credit_res_wallet FOREIGN KEY (wallet_id) REFERENCES credit_wallet (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS price_plan (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  public_model VARCHAR(128) NOT NULL,
  sku_code VARCHAR(64) NULL,
  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  input_price DECIMAL(20,8) NOT NULL DEFAULT 0,
  output_price DECIMAL(20,8) NOT NULL DEFAULT 0,
  unit_price DECIMAL(20,8) NULL,
  bill_unit VARCHAR(32) NULL,
  rules JSON NULL,
  tenant_id BIGINT NULL,
  tenant_key BIGINT AS (IFNULL(tenant_id, 0)) STORED,
  version INT NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'draft', -- draft / published / retired
  effective_from DATETIME(3) NULL,
  effective_to DATETIME(3) NULL, -- optional end of validity (exclusive); NULL = until retired
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_price_plan_model_tenant_version (public_model, tenant_key, version),
  INDEX idx_price_plan_lookup (public_model, status, effective_from)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS exchange_rate (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  from_ccy VARCHAR(8) NOT NULL,
  to_ccy VARCHAR(8) NOT NULL,
  rate DECIMAL(20,8) NOT NULL,
  effective_from DATETIME(3) NOT NULL,
  source VARCHAR(64) NOT NULL DEFAULT '',
  status VARCHAR(16) NOT NULL DEFAULT 'published',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_fx_pair_from (from_ccy, to_ccy, effective_from)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS rating_accumulator (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  tenant_id BIGINT NOT NULL,
  public_model VARCHAR(128) NOT NULL,
  period_start DATETIME(3) NOT NULL,
  period_end DATETIME(3) NOT NULL,
  settled_tokens BIGINT NOT NULL DEFAULT 0,
  version BIGINT NOT NULL DEFAULT 0,
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_rating_acc (tenant_id, public_model, period_start)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS billing_anomaly (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  request_id VARCHAR(64) NOT NULL,
  hold_id VARCHAR(64) NOT NULL,
  tenant_id BIGINT NOT NULL,
  cost_est DECIMAL(20,8) NOT NULL,
  cost_real DECIMAL(20,8) NOT NULL,
  gap DECIMAL(20,8) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'pending',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_anomaly_request (request_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS billing_test_topup (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  account_id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  amount DECIMAL(20,8) NOT NULL,
  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  memo VARCHAR(64) NOT NULL DEFAULT 'test_topup',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_topup_account (account_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 09: commerce. Money still only changes via billing domain (TOPUP). No tenant.balance.
CREATE TABLE IF NOT EXISTS recharge (
  recharge_no VARCHAR(64) PRIMARY KEY,
  tenant_id BIGINT NOT NULL,
  amount DECIMAL(20,8) NOT NULL,
  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  status VARCHAR(16) NOT NULL DEFAULT 'created',
  payment_no VARCHAR(64) NULL,
  confirmed_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_recharge_tenant (tenant_id, created_at),
  CONSTRAINT fk_recharge_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS `order` (
  order_no VARCHAR(64) PRIMARY KEY,
  tenant_id BIGINT NOT NULL,
  order_type VARCHAR(16) NOT NULL DEFAULT 'new',
  total_amount DECIMAL(20,8) NOT NULL,
  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  status VARCHAR(16) NOT NULL DEFAULT 'created',
  paid_at DATETIME(3) NULL,
  completed_at DATETIME(3) NULL,
  closed_at DATETIME(3) NULL,
  close_reason VARCHAR(128) NULL,
  bundle_id BIGINT NULL,
  compose TINYINT(1) NOT NULL DEFAULT 0,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_order_tenant (tenant_id, created_at),
  CONSTRAINT fk_order_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS order_item (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  order_no VARCHAR(64) NOT NULL,
  sku_code VARCHAR(64) NOT NULL DEFAULT 'BALANCE',
  sku_id BIGINT NULL,
  quantity DECIMAL(20,8) NOT NULL DEFAULT 1,
  unit_price DECIMAL(20,8) NOT NULL,
  amount DECIMAL(20,8) NOT NULL,
  resource_instance_id VARCHAR(64) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_order_item_order (order_no),
  INDEX idx_order_item_sku (sku_id),
  CONSTRAINT fk_order_item_order FOREIGN KEY (order_no) REFERENCES `order` (order_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS payment_record (
  payment_no VARCHAR(64) PRIMARY KEY,
  recharge_no VARCHAR(64) NULL,
  order_no VARCHAR(64) NULL,
  bill_no VARCHAR(64) NULL,
  tenant_id BIGINT NOT NULL,
  psp VARCHAR(32) NOT NULL DEFAULT 'manual',
  amount DECIMAL(20,8) NOT NULL,
  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  status VARCHAR(16) NOT NULL DEFAULT 'CREATED',
  callback_received TINYINT(1) NOT NULL DEFAULT 0,
  settled TINYINT(1) NOT NULL DEFAULT 0,
  paid_at DATETIME(3) NULL,
  psp_txn_id VARCHAR(64) NULL,
  callback_payload_hash VARCHAR(64) NULL,
  callback_at DATETIME(3) NULL,
  refund_no VARCHAR(64) NULL,
  refund_status VARCHAR(16) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_payment_tenant (tenant_id, created_at),
  INDEX idx_payment_recharge (recharge_no),
  INDEX idx_payment_order (order_no),
  INDEX idx_payment_bill (bill_no),
  INDEX idx_payment_open (status, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS billing_record (
  bill_no VARCHAR(64) PRIMARY KEY,
  tenant_id BIGINT NOT NULL,
  billing_cycle VARCHAR(16) NOT NULL DEFAULT 'monthly',
  period_start DATETIME(3) NOT NULL,
  period_end DATETIME(3) NOT NULL,
  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  token_cost DECIMAL(20,8) NOT NULL DEFAULT 0,
  compute_cost DECIMAL(20,8) NOT NULL DEFAULT 0,
  storage_cost DECIMAL(20,8) NOT NULL DEFAULT 0,
  network_cost DECIMAL(20,8) NOT NULL DEFAULT 0,
  total_amount DECIMAL(20,8) NOT NULL DEFAULT 0,
  status VARCHAR(16) NOT NULL DEFAULT 'unbilled',
  due_at DATETIME(3) NULL,
  overdue_at DATETIME(3) NULL,
  paid_at DATETIME(3) NULL,
  reconciliation_status VARCHAR(16) NOT NULL DEFAULT 'pending',
  invoice_status VARCHAR(16) NOT NULL DEFAULT 'none',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_billing_tenant_period (tenant_id, period_start, period_end),
  INDEX idx_billing_period (period_start),
  CONSTRAINT fk_billing_record_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS billing_record_line (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  bill_no VARCHAR(64) NOT NULL,
  model VARCHAR(128) NOT NULL,
  request_count BIGINT NOT NULL DEFAULT 0,
  total_tokens BIGINT NOT NULL DEFAULT 0,
  token_cost DECIMAL(20,8) NOT NULL DEFAULT 0,
  INDEX idx_bill_line (bill_no),
  CONSTRAINT fk_bill_line_bill FOREIGN KEY (bill_no) REFERENCES billing_record (bill_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Red-letter credits against an issued bill. The original billing_record amount stays put.
CREATE TABLE IF NOT EXISTS billing_adjustment (
  adjustment_no VARCHAR(64) PRIMARY KEY,
  bill_no VARCHAR(64) NOT NULL,
  tenant_id BIGINT NOT NULL,
  amount DECIMAL(20,8) NOT NULL,
  reason VARCHAR(255) NOT NULL,
  invoice_status VARCHAR(16) NOT NULL DEFAULT 'red',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_bill_adj (bill_no),
  CONSTRAINT fk_bill_adj_bill FOREIGN KEY (bill_no) REFERENCES billing_record (bill_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 27: e-invoice. Amount comes from billed bills only; no client-filled total.
CREATE TABLE IF NOT EXISTS invoice_profile (
  tenant_id BIGINT PRIMARY KEY,
  title VARCHAR(255) NOT NULL DEFAULT '',
  tax_no VARCHAR(64) NOT NULL DEFAULT '',
  email VARCHAR(255) NOT NULL DEFAULT '',
  address VARCHAR(255) NOT NULL DEFAULT '',
  phone VARCHAR(32) NOT NULL DEFAULT '',
  bank_name VARCHAR(128) NOT NULL DEFAULT '',
  bank_account VARCHAR(64) NOT NULL DEFAULT '',
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  CONSTRAINT fk_invoice_profile_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS invoice (
  invoice_no VARCHAR(64) PRIMARY KEY,
  tenant_id BIGINT NOT NULL,
  amount DECIMAL(20,8) NOT NULL DEFAULT 0,
  tax_no VARCHAR(64) NOT NULL DEFAULT '',
  title VARCHAR(255) NOT NULL DEFAULT '',
  kind VARCHAR(16) NOT NULL DEFAULT 'general',
  status VARCHAR(16) NOT NULL DEFAULT 'requested',
  pdf_object_key VARCHAR(512) NULL,
  issued_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_invoice_tenant (tenant_id, created_at),
  INDEX idx_invoice_status (status),
  CONSTRAINT fk_invoice_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS invoice_line (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  invoice_no VARCHAR(64) NOT NULL,
  bill_no VARCHAR(64) NOT NULL,
  UNIQUE KEY uk_invoice_line_bill (bill_no),
  INDEX idx_invoice_line_invoice (invoice_no),
  CONSTRAINT fk_invoice_line_invoice FOREIGN KEY (invoice_no) REFERENCES invoice (invoice_no),
  CONSTRAINT fk_invoice_line_bill FOREIGN KEY (bill_no) REFERENCES billing_record (bill_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Recon tickets: open on mismatch; close only after re-recon matches. Never rewrite bill amounts.
CREATE TABLE IF NOT EXISTS recon_ticket (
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
  INDEX idx_recon_ticket_created (created_at),
  CONSTRAINT fk_recon_ticket_bill FOREIGN KEY (bill_no) REFERENCES billing_record (bill_no),
  CONSTRAINT fk_recon_ticket_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Vendor cost of one settled call. Not a customer charge. Prices come from model_route.
CREATE TABLE IF NOT EXISTS upstream_cost (
  request_id VARCHAR(64) PRIMARY KEY,
  tenant_id BIGINT NOT NULL,
  channel_id BIGINT NOT NULL DEFAULT 0,
  model VARCHAR(128) NOT NULL,
  input_tokens BIGINT NOT NULL DEFAULT 0,
  output_tokens BIGINT NOT NULL DEFAULT 0,
  amount DECIMAL(20,8) NOT NULL DEFAULT 0,
  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_upstream_cost_channel_created (channel_id, created_at),
  INDEX idx_upstream_cost_tenant_created (tenant_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS cost_bill (
  cost_bill_no VARCHAR(64) PRIMARY KEY,
  channel_id BIGINT NOT NULL DEFAULT 0,
  period_start DATETIME(3) NOT NULL,
  period_end DATETIME(3) NOT NULL,
  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  amount DECIMAL(20,8) NOT NULL DEFAULT 0,
  vendor_amount DECIMAL(20,8) NULL,
  reconciliation_status VARCHAR(16) NOT NULL DEFAULT 'pending',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_cost_bill_channel_period (channel_id, period_start, period_end)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS idempotency_record (
  idem_key VARCHAR(128) NOT NULL,
  idem_type VARCHAR(32) NOT NULL,
  biz_status VARCHAR(32) NOT NULL,
  request_body_hash VARCHAR(64) NULL,
  resource_no VARCHAR(64) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (idem_key, idem_type)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 10: GPU resource domain. No price column. Unit price stays on price_plan.
CREATE TABLE IF NOT EXISTS compute_pool (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  name VARCHAR(128) NOT NULL,
  cluster_ref VARCHAR(256) NOT NULL,
  gpu_type VARCHAR(64) NOT NULL,
  capacity INT NOT NULL DEFAULT 0,
  idle_ttl_sec INT NOT NULL DEFAULT 0,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS compute_instance (
  instance_id VARCHAR(64) PRIMARY KEY,
  pool_id BIGINT NOT NULL,
  model VARCHAR(128) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'creating',
  gpu_count INT NOT NULL DEFAULT 1,
  node_name VARCHAR(256) NOT NULL DEFAULT '',
  started_at DATETIME(3) NULL,
  released_at DATETIME(3) NULL,
  last_active_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_compute_instance_pool (pool_id, status),
  INDEX idx_compute_instance_model (model, status),
  INDEX idx_compute_instance_last_active (status, last_active_at),
  INDEX idx_compute_instance_created (created_at, instance_id),
  CONSTRAINT fk_compute_instance_pool FOREIGN KEY (pool_id) REFERENCES compute_pool (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 11: AI platform metadata. Vectors live behind VectorStore (SQL adapter here).
-- agent_def corresponds to demand table agent_config. No accounts / prices / orders.
CREATE TABLE IF NOT EXISTS knowledge_base (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  tenant_id BIGINT NOT NULL,
  name VARCHAR(128) NOT NULL,
  public_model VARCHAR(128) NULL,
  embedding_model VARCHAR(128) NOT NULL DEFAULT 'local-hash',
  system_prompt TEXT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  index_status VARCHAR(16) NOT NULL DEFAULT 'building',
  collection_ref VARCHAR(128) NOT NULL,
  doc_count INT NOT NULL DEFAULT 0,
  chunk_count INT NOT NULL DEFAULT 0,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_kb_public_model (public_model),
  INDEX idx_kb_tenant (tenant_id, status),
  CONSTRAINT fk_kb_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS kb_document (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  kb_id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  filename VARCHAR(256) NOT NULL,
  object_key VARCHAR(512) NOT NULL,
  content_type VARCHAR(128) NULL,
  byte_size BIGINT NOT NULL DEFAULT 0,
  index_status VARCHAR(16) NOT NULL DEFAULT 'pending',
  chunk_count INT NOT NULL DEFAULT 0,
  error_message VARCHAR(512) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_kb_doc_kb (kb_id, created_at),
  INDEX idx_kb_doc_tenant (tenant_id),
  UNIQUE KEY uk_kb_doc_object (object_key),
  CONSTRAINT fk_kb_doc_kb FOREIGN KEY (kb_id) REFERENCES knowledge_base (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS kb_chunk (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  tenant_id BIGINT NOT NULL,
  kb_id BIGINT NOT NULL,
  document_id BIGINT NOT NULL,
  collection_ref VARCHAR(128) NOT NULL,
  chunk_index INT NOT NULL,
  content TEXT NOT NULL,
  embedding BLOB NOT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_kb_chunk_collection (collection_ref),
  INDEX idx_kb_chunk_doc (document_id),
  CONSTRAINT fk_kb_chunk_doc FOREIGN KEY (document_id) REFERENCES kb_document (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS tool (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  name VARCHAR(128) NOT NULL,
  schema_json JSON NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_tool_name (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS tenant_tool (
  tenant_id BIGINT NOT NULL,
  tool_id BIGINT NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (tenant_id, tool_id),
  CONSTRAINT fk_tenant_tool_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id),
  CONSTRAINT fk_tenant_tool_tool FOREIGN KEY (tool_id) REFERENCES tool (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS agent_def (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  tenant_id BIGINT NOT NULL,
  name VARCHAR(128) NOT NULL,
  public_model VARCHAR(128) NOT NULL,
  max_steps INT NOT NULL DEFAULT 20,
  tool_names JSON NOT NULL,
  workflow_json JSON NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_agent_public_model (public_model),
  INDEX idx_agent_tenant (tenant_id, status),
  CONSTRAINT fk_agent_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 12: catalog / provisioning. Prices stay on price_plan (sku_code). No pricing_config / product_package.
CREATE TABLE IF NOT EXISTS resource_sku (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  sku_code VARCHAR(64) NOT NULL,
  name VARCHAR(128) NOT NULL,
  resource_type VARCHAR(16) NOT NULL,
  delivery_mode VARCHAR(32) NOT NULL DEFAULT 'provisioned',
  spec_json JSON NULL,
  billing_mode VARCHAR(16) NOT NULL DEFAULT 'metered',
  bill_unit VARCHAR(32) NOT NULL DEFAULT 'million_tokens',
  status VARCHAR(16) NOT NULL DEFAULT 'on_sale',
  audience VARCHAR(16) NOT NULL DEFAULT 'all',
  delivery_ready TINYINT(1) NOT NULL DEFAULT 1,
  effective_from DATETIME(3) NULL,
  effective_to DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_resource_sku_code (sku_code),
  INDEX idx_resource_sku_type (resource_type, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS resource_instance (
  instance_id VARCHAR(64) PRIMARY KEY,
  provisioning_id VARCHAR(64) NOT NULL,
  order_item_id BIGINT NULL,
  tenant_id BIGINT NOT NULL,
  sku_code VARCHAR(64) NOT NULL,
  resource_type VARCHAR(16) NOT NULL,
  spec_json JSON NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'CREATING',
  bound_instance_ids JSON NULL,
  released_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_ri_tenant (tenant_id, status),
  INDEX idx_ri_provisioning (provisioning_id),
  INDEX idx_ri_sku (sku_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS resource_binding (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  instance_id VARCHAR(64) NOT NULL,
  bind_type VARCHAR(32) NOT NULL,
  bind_instance_id VARCHAR(64) NOT NULL,
  bind_rule VARCHAR(128) NULL,
  product_form VARCHAR(64) NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_rb_instance (instance_id),
  INDEX idx_rb_bind (bind_instance_id),
  UNIQUE KEY uk_rb_pair (instance_id, bind_instance_id, bind_type)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT IGNORE INTO bundle_scenario (code, name, summary, required_types, sort, status) VALUES
  ('inference', '模型推理', '一套可开通的推理资源。GPU 上的模型就是开通实例时用的模型。', '["compute","storage","network"]', 1, 'active'),
  ('training', '模型训练', '仍是 GPU、存储和网络。区别只在套餐里的卡数和容量。', '["compute","storage","network"]', 2, 'active'),
  ('hpc', '高性能计算', '仍是 GPU、存储和网络。套餐里的 GPU 仍带一个已启用模型。', '["compute","storage","network"]', 3, 'active'),
  ('general', '通用', '未分类的套餐，至少一件商品。', '[]', 4, 'active');

CREATE TABLE IF NOT EXISTS bundle (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  name VARCHAR(128) NOT NULL,
  bundle_type VARCHAR(16) NOT NULL DEFAULT 'standard',
  duration_months INT NULL,
  price_mode VARCHAR(16) NOT NULL DEFAULT 'sum',
  status VARCHAR(16) NOT NULL DEFAULT 'on_sale',
  tenant_tier VARCHAR(32) NULL,
  scenario_code VARCHAR(32) NOT NULL DEFAULT 'general',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_bundle_scenario (scenario_code),
  CONSTRAINT fk_bundle_scenario FOREIGN KEY (scenario_code) REFERENCES bundle_scenario (code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS bundle_item (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  bundle_id BIGINT NOT NULL,
  sku_id BIGINT NOT NULL,
  quantity DECIMAL(20,8) NOT NULL DEFAULT 1,
  binding_rule VARCHAR(128) NULL,
  price DECIMAL(20,8) NULL,
  INDEX idx_bundle_item_bundle (bundle_id),
  CONSTRAINT fk_bundle_item_bundle FOREIGN KEY (bundle_id) REFERENCES bundle (id),
  CONSTRAINT fk_bundle_item_sku FOREIGN KEY (sku_id) REFERENCES resource_sku (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS bundle_resource_mapping (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  source_sku_id BIGINT NOT NULL,
  target_sku_id BIGINT NOT NULL,
  relation_type VARCHAR(16) NOT NULL,
  binding_rule VARCHAR(256) NULL,
  enabled TINYINT(1) NOT NULL DEFAULT 1,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_brm_source (source_sku_id, enabled),
  UNIQUE KEY uk_brm_pair (source_sku_id, target_sku_id, relation_type),
  CONSTRAINT fk_brm_source FOREIGN KEY (source_sku_id) REFERENCES resource_sku (id),
  CONSTRAINT fk_brm_target FOREIGN KEY (target_sku_id) REFERENCES resource_sku (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS provisioning_job (
  provisioning_id VARCHAR(64) PRIMARY KEY,
  order_id VARCHAR(64) NOT NULL,
  tenant_id BIGINT NOT NULL,
  plan_json JSON NOT NULL,
  cluster_ref VARCHAR(256) NOT NULL DEFAULT '',
  status VARCHAR(16) NOT NULL DEFAULT 'PENDING',
  retry_count INT NOT NULL DEFAULT 0,
  rollback_reason VARCHAR(512) NULL,
  started_at DATETIME(3) NULL,
  finished_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_provisioning_order (order_id),
  INDEX idx_provisioning_tenant (tenant_id, status),
  INDEX idx_provisioning_updated (updated_at, provisioning_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 19: enterprise IdP. Secrets stay in client_secret_ref (credential_ref), never plaintext.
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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS auth_idp_role_map (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  idp_id BIGINT NOT NULL,
  external_group VARCHAR(255) NOT NULL,
  role_code VARCHAR(64) NOT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_idp_group (idp_id, external_group),
  CONSTRAINT fk_idp_map_idp FOREIGN KEY (idp_id) REFERENCES auth_idp (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 13: append-only admin audit. No updates. Users/roles stay on phase 03 tables.
CREATE TABLE IF NOT EXISTS admin_audit (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  actor_user_id BIGINT NOT NULL,
  action VARCHAR(64) NOT NULL,
  target_type VARCHAR(64) NOT NULL,
  target_id VARCHAR(128) NOT NULL DEFAULT '',
  result VARCHAR(16) NOT NULL,
  ip VARCHAR(64) NOT NULL DEFAULT '',
  request_id VARCHAR(64) NOT NULL DEFAULT '',
  tenant_id BIGINT NOT NULL DEFAULT 0,
  reason VARCHAR(255) NOT NULL DEFAULT '',
  before_json JSON NULL,
  after_json JSON NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_audit_created (created_at),
  INDEX idx_audit_actor (actor_user_id, created_at),
  INDEX idx_audit_action (action, created_at),
  INDEX idx_audit_request (request_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Platform-wide switches that operators change at run time (see store/setting.go).
CREATE TABLE IF NOT EXISTS system_setting (
  setting_key VARCHAR(64) PRIMARY KEY,
  setting_value VARCHAR(255) NOT NULL,
  updated_by BIGINT NOT NULL DEFAULT 0,
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 07: consumer dead letters. Payload is the original usage-event JSON.
CREATE TABLE IF NOT EXISTS usage_event_dlt (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  request_id VARCHAR(64) NOT NULL,
  tenant_id BIGINT NOT NULL DEFAULT 0,
  payload JSON NOT NULL,
  error_message VARCHAR(1024) NOT NULL,
  retry_count INT NOT NULL DEFAULT 0,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  replayed_at DATETIME(3) NULL,
  INDEX idx_dlt_request (request_id),
  INDEX idx_dlt_created (created_at),
  INDEX idx_dlt_open (replayed_at, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Six roles: KYC truth, enterprise email domains, member invites, corporate transfer requests.
CREATE TABLE IF NOT EXISTS kyc_record (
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
  credit_code VARCHAR(32) NULL,
  legal_id_hash CHAR(64) NULL,
  legal_id_mask VARCHAR(32) NULL,
  face_certify_id VARCHAR(128) NULL,
  status VARCHAR(16) NOT NULL,
  reject_reason VARCHAR(255) NULL,
  verified_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_kyc_tenant (tenant_id, created_at),
  CONSTRAINT fk_kyc_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id),
  CONSTRAINT fk_kyc_user FOREIGN KEY (user_id) REFERENCES admin_user (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS tenant_email_domain (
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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS member_invite (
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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS corporate_transfer (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  tenant_id BIGINT NOT NULL,
  user_id BIGINT NOT NULL,
  amount DECIMAL(20,4) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'submitted',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_corp_tenant (tenant_id, created_at),
  CONSTRAINT fk_corp_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Enterprise-admin verification. This is not a recharge; corporate_transfer stays a payment request.
CREATE TABLE IF NOT EXISTS kyc_payment_challenge (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  kyc_id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  expected_amount DECIMAL(20,4) NOT NULL,
  attempts INT NOT NULL DEFAULT 0,
  payee_name VARCHAR(128) NOT NULL DEFAULT '',
  payee_bank VARCHAR(128) NOT NULL DEFAULT '',
  payee_account VARCHAR(64) NOT NULL DEFAULT '',
  status VARCHAR(16) NOT NULL DEFAULT 'pending',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  matched_at DATETIME(3) NULL,
  dispatched_at DATETIME(3) NULL,
  UNIQUE KEY uk_kyc_pay (kyc_id),
  INDEX idx_kyc_pay_tenant (tenant_id),
  CONSTRAINT fk_kyc_pay_record FOREIGN KEY (kyc_id) REFERENCES kyc_record (id),
  CONSTRAINT fk_kyc_pay_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Phase 21: customer notices. Ops alerts stay in Redis (alerts:firing), not these tables.
CREATE TABLE IF NOT EXISTS notify_event (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  tenant_id BIGINT NOT NULL,
  type VARCHAR(64) NOT NULL,
  dedup_key VARCHAR(191) NOT NULL,
  payload JSON NOT NULL,
  title VARCHAR(191) NULL,
  summary VARCHAR(240) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_notify_dedup (dedup_key),
  INDEX idx_notify_event_tenant (tenant_id, id),
  CONSTRAINT fk_notify_event_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS notify_inbox (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  user_id BIGINT NOT NULL,
  event_id BIGINT NOT NULL,
  read_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_notify_inbox (user_id, event_id),
  INDEX idx_notify_inbox_user (user_id, read_at),
  CONSTRAINT fk_notify_inbox_user FOREIGN KEY (user_id) REFERENCES admin_user (id),
  CONSTRAINT fk_notify_inbox_event FOREIGN KEY (event_id) REFERENCES notify_event (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS notify_subscription (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  tenant_id BIGINT NOT NULL,
  type VARCHAR(64) NOT NULL,
  channel VARCHAR(16) NOT NULL,
  status VARCHAR(8) NOT NULL,
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_notify_sub (tenant_id, type, channel),
  CONSTRAINT fk_notify_sub_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS notify_delivery (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  event_id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  user_id BIGINT NULL,
  channel VARCHAR(16) NOT NULL,
  status VARCHAR(16) NOT NULL,
  attempt INT NOT NULL DEFAULT 0,
  last_error VARCHAR(512) NOT NULL DEFAULT '',
  next_retry_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_notify_delivery_due (status, next_retry_at),
  INDEX idx_notify_delivery_tenant (tenant_id, id),
  CONSTRAINT fk_notify_delivery_event FOREIGN KEY (event_id) REFERENCES notify_event (id),
  CONSTRAINT fk_notify_delivery_user FOREIGN KEY (user_id) REFERENCES admin_user (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS notify_destination (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  tenant_id BIGINT NOT NULL,
  channel VARCHAR(16) NOT NULL,
  target VARCHAR(512) NOT NULL,
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_notify_dest (tenant_id, channel),
  CONSTRAINT fk_notify_dest_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Observed cluster inventory. Capacity is reported by a collector; SKU spec is only the slice size.
CREATE TABLE IF NOT EXISTS cluster_storage (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  cluster_ref VARCHAR(256) NOT NULL,
  storage_class VARCHAR(128) NOT NULL DEFAULT '',
  protocol VARCHAR(32) NOT NULL,
  fabric VARCHAR(16) NOT NULL,
  network_id VARCHAR(64) NOT NULL DEFAULT '',
  endpoint VARCHAR(512) NOT NULL DEFAULT '',
  capacity_total_gb INT NOT NULL DEFAULT 0,
  capacity_free_gb INT NOT NULL DEFAULT 0,
  throughput_mbps INT NOT NULL DEFAULT 0,
  replication INT NOT NULL DEFAULT 1,
  encrypted TINYINT(1) NOT NULL DEFAULT 0,
  reachable TINYINT(1) NOT NULL DEFAULT 1,
  observed_at DATETIME(3) NOT NULL,
  accounting VARCHAR(16) NOT NULL DEFAULT 'observed',
  overcommit_ratio DECIMAL(6,3) NOT NULL DEFAULT 1.000,
  UNIQUE KEY uk_cluster_storage (cluster_ref, storage_class, protocol),
  INDEX idx_cluster_storage_obs (cluster_ref, reachable, observed_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS cluster_network (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  cluster_ref VARCHAR(256) NOT NULL,
  fabric VARCHAR(16) NOT NULL,
  network_id VARCHAR(64) NOT NULL DEFAULT '',
  bandwidth_mbps INT NOT NULL DEFAULT 0,
  healthy TINYINT(1) NOT NULL DEFAULT 1,
  observed_at DATETIME(3) NOT NULL,
  accounting VARCHAR(16) NOT NULL DEFAULT 'observed',
  overcommit_ratio DECIMAL(6,3) NOT NULL DEFAULT 1.000,
  UNIQUE KEY uk_cluster_network (cluster_ref, fabric, network_id),
  INDEX idx_cluster_network_obs (cluster_ref, healthy, observed_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS cluster_gpu (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  cluster_ref VARCHAR(256) NOT NULL,
  node_name VARCHAR(128) NOT NULL DEFAULT '',
  device_uuid VARCHAR(128) NOT NULL,
  model VARCHAR(64) NOT NULL,
  memory_gb INT NOT NULL DEFAULT 0,
  status VARCHAR(16) NOT NULL,
  mig_profile VARCHAR(64) NOT NULL DEFAULT '',
  observed_at DATETIME(3) NOT NULL,
  UNIQUE KEY uk_cluster_gpu (cluster_ref, device_uuid),
  INDEX idx_cluster_gpu_model (cluster_ref, model, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS inventory_hold (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  holder VARCHAR(64) NOT NULL,
  kind VARCHAR(16) NOT NULL,
  target_id BIGINT NOT NULL,
  amount INT NOT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_inventory_hold (holder, kind),
  INDEX idx_inventory_hold_target (kind, target_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Batch 5A: one agent identity per cluster. Only the SHA-256 of the bearer
-- token is stored. The gateway is not used by the provisioning saga yet.
CREATE TABLE IF NOT EXISTS cluster_agent (
  cluster_ref VARCHAR(256) PRIMARY KEY,
  token_hash CHAR(64) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  last_seen_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_cluster_agent_token (token_hash)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS cluster_task (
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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Batch 6B: one row per alert id. A repeat of the same id updates this row
-- (count, last_seen) and keeps first_seen for the current episode. silence_until
-- suppresses the notification until that time; it does not hide the alert.
CREATE TABLE IF NOT EXISTS alert_state (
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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Batch 6C: one full-list CSV job. lock_key is the fingerprint while the task
-- is pending, and fingerprint#id after it finishes, so a second submit joins
-- the task already running and does not write a second file.
CREATE TABLE IF NOT EXISTS export_task (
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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Additional purchase (bind_to). The new order is anchored to an existing
-- instance and must stay on that instance's cluster. Storage may outlive the
-- GPU; storage_retain_until is when that grace ends (NULL = same lifecycle).
CREATE TABLE IF NOT EXISTS purchase_anchor (
  order_no VARCHAR(64) PRIMARY KEY,
  anchor_instance_id VARCHAR(64) NOT NULL,
  tenant_id BIGINT NOT NULL,
  cluster_ref VARCHAR(256) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  storage_retain_until DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_purchase_anchor_instance (anchor_instance_id),
  INDEX idx_purchase_anchor_tenant (tenant_id, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Prompt versions are operator text, not customer transcripts. One production
-- label per object. The legacy column stays the fallback when no version row exists.
CREATE TABLE IF NOT EXISTS prompt_version (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  object_type VARCHAR(32) NOT NULL,
  object_id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  body MEDIUMTEXT NOT NULL,
  created_by BIGINT NOT NULL DEFAULT 0,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_prompt_version_object (object_type, object_id, id),
  INDEX idx_prompt_version_tenant (tenant_id),
  CONSTRAINT fk_prompt_version_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS prompt_label (
  object_type VARCHAR(32) NOT NULL,
  object_id BIGINT NOT NULL,
  label VARCHAR(32) NOT NULL,
  version_id BIGINT NOT NULL,
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (object_type, object_id, label)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Quality scores hang off a request id after the call. They are not usage and not money.
CREATE TABLE IF NOT EXISTS quality_score (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  request_id VARCHAR(128) NOT NULL,
  tenant_id BIGINT NOT NULL DEFAULT 0,
  name VARCHAR(64) NOT NULL,
  value DECIMAL(20,8) NOT NULL,
  source VARCHAR(16) NOT NULL,
  writer VARCHAR(128) NOT NULL,
  note VARCHAR(240) NOT NULL DEFAULT '',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_quality_score_req (request_id, name, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Batch 6A: one row per Saga step. seq grows across retries, so an earlier
-- attempt stays on the job. compensate_* is filled when that step is rolled back.
CREATE TABLE IF NOT EXISTS provisioning_step (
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
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Login records. Not part of admin_audit: login, SMS and registration have no admin
-- actor. No foreign key on purpose: a failed attempt may name no account at all, and
-- deleting a tenant's users must not erase the trail.
CREATE TABLE IF NOT EXISTS auth_login_log (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  user_id BIGINT NOT NULL DEFAULT 0,
  login_name VARCHAR(128) NOT NULL DEFAULT '',
  entry VARCHAR(16) NOT NULL DEFAULT '',
  method VARCHAR(16) NOT NULL DEFAULT '',
  result VARCHAR(16) NOT NULL,
  reason VARCHAR(32) NOT NULL DEFAULT '',
  ip VARCHAR(64) NOT NULL DEFAULT '',
  request_id VARCHAR(64) NOT NULL DEFAULT '',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_login_log_user (user_id, id),
  INDEX idx_login_log_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Which agreement version a user accepted at sign-up. One row per user and version.
CREATE TABLE IF NOT EXISTS user_agreement (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  user_id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL DEFAULT 0,
  doc_version VARCHAR(32) NOT NULL,
  ip VARCHAR(64) NOT NULL DEFAULT '',
  accepted_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_user_agreement (user_id, doc_version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- One-time link for a portal user who forgot the password and has a verified email.
-- Plaintext is only handed to the mailer. Deleted together with the user.
CREATE TABLE IF NOT EXISTS password_reset_token (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  user_id BIGINT NOT NULL,
  token_hash CHAR(64) NOT NULL,
  expire_at DATETIME(3) NOT NULL,
  consumed_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_password_reset_hash (token_hash),
  INDEX idx_password_reset_user (user_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
