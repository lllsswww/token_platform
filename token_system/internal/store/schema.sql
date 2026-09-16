CREATE TABLE IF NOT EXISTS channel (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  name VARCHAR(128) NOT NULL,
  base_url VARCHAR(512) NOT NULL,
  credential_ref VARCHAR(2048) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  extra_headers JSON NULL,
  channel_type VARCHAR(32) NOT NULL DEFAULT 'openai_compat',
  health_path VARCHAR(256) NULL,
  timeout_ms INT NULL,
  breaker_policy JSON NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS model_route (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  public_model VARCHAR(128) NOT NULL,
  channel_id BIGINT NOT NULL,
  upstream_model VARCHAR(128) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  weight INT NOT NULL DEFAULT 1,
  priority INT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_model_route_public (public_model),
  CONSTRAINT fk_model_route_channel FOREIGN KEY (channel_id) REFERENCES channel (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS tenant (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  name VARCHAR(128) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  billing_cycle VARCHAR(16) NOT NULL DEFAULT 'monthly',
  settlement_currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)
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
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  revoked_at DATETIME(3) NULL,
  UNIQUE KEY uk_token_hash (token_hash),
  INDEX idx_token_prefix (token_prefix),
  INDEX idx_token_tenant (tenant_id),
  CONSTRAINT fk_token_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS admin_user (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  name VARCHAR(128) NOT NULL,
  password_hash VARCHAR(255) NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'active',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_admin_user_name (name)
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

-- Phase 04: thresholds only. scope_id=0 means global. Quota limit_value is monthly request count, not money.
CREATE TABLE IF NOT EXISTS rate_limit_policy (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  scope VARCHAR(16) NOT NULL,
  scope_id BIGINT NOT NULL DEFAULT 0,
  metric VARCHAR(16) NOT NULL,
  threshold INT NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'enabled',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_rate_limit_scope_metric (scope, scope_id, metric)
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
  INDEX idx_usage_event_model_created (model, created_at)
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
  request_id VARCHAR(64) NOT NULL,
  model VARCHAR(128) NULL,
  cost_est DECIMAL(20,8) NOT NULL,
  cost_real DECIMAL(20,8) NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'ACTIVE',
  expire_at DATETIME(3) NOT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_holds_request (request_id),
  INDEX idx_holds_active_expire (status, expire_at),
  INDEX idx_holds_tenant (tenant_id, created_at),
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
  status VARCHAR(16) NOT NULL DEFAULT 'confirmed',
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_ledger_request_type (request_id, type),
  INDEX idx_ledger_account_created (account_id, created_at),
  INDEX idx_ledger_tenant_created (tenant_id, created_at),
  CONSTRAINT fk_ledger_account FOREIGN KEY (account_id) REFERENCES accounts (account_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS price_plan (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  public_model VARCHAR(128) NOT NULL,
  sku_code VARCHAR(64) NULL,
  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  input_price DECIMAL(20,8) NOT NULL DEFAULT 0,
  output_price DECIMAL(20,8) NOT NULL DEFAULT 0,
  unit_price DECIMAL(20,8) NULL,
  version INT NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'draft',
  effective_from DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uk_price_plan_model_version (public_model, version),
  INDEX idx_price_plan_lookup (public_model, status, effective_from)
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
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_order_tenant (tenant_id, created_at),
  CONSTRAINT fk_order_tenant FOREIGN KEY (tenant_id) REFERENCES tenant (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS order_item (
  id BIGINT PRIMARY KEY AUTO_INCREMENT,
  order_no VARCHAR(64) NOT NULL,
  sku_code VARCHAR(64) NOT NULL DEFAULT 'BALANCE',
  quantity DECIMAL(20,8) NOT NULL DEFAULT 1,
  unit_price DECIMAL(20,8) NOT NULL,
  amount DECIMAL(20,8) NOT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  INDEX idx_order_item_order (order_no),
  CONSTRAINT fk_order_item_order FOREIGN KEY (order_no) REFERENCES `order` (order_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS payment_record (
  payment_no VARCHAR(64) PRIMARY KEY,
  recharge_no VARCHAR(64) NULL,
  order_no VARCHAR(64) NULL,
  tenant_id BIGINT NOT NULL,
  psp VARCHAR(32) NOT NULL DEFAULT 'manual',
  amount DECIMAL(20,8) NOT NULL,
  currency VARCHAR(8) NOT NULL DEFAULT 'CNY',
  status VARCHAR(16) NOT NULL DEFAULT 'CREATED',
  callback_received TINYINT(1) NOT NULL DEFAULT 0,
  settled TINYINT(1) NOT NULL DEFAULT 0,
  paid_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_payment_tenant (tenant_id, created_at),
  INDEX idx_payment_recharge (recharge_no),
  INDEX idx_payment_order (order_no)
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
  started_at DATETIME(3) NULL,
  released_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  INDEX idx_compute_instance_pool (pool_id, status),
  INDEX idx_compute_instance_model (model, status),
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
