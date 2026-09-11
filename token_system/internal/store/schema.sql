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
