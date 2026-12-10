package store

import (
	"strings"
	"testing"
)

func TestChannelProviderCodeSchema(t *testing.T) {
	body := tableDDL(schemaSQL, "channel")
	if !strings.Contains(body, "provider_code VARCHAR(32) NULL") {
		t.Fatal("channel.provider_code must be nullable")
	}
	if !strings.Contains(body, "UNIQUE KEY uk_channel_provider (provider_code)") {
		t.Fatal("missing uk_channel_provider")
	}
	if strings.Contains(strings.ToLower(body), "where provider_code") {
		t.Fatal("partial index is not valid on this MySQL 8.0 schema")
	}
	for _, ddl := range []string{channelProviderColumnDDL, channelProviderIndexDDL} {
		upper := strings.ToUpper(ddl)
		if strings.Contains(upper, "UPDATE") || strings.Contains(upper, "DELETE") {
			t.Fatalf("migration must not rewrite channel rows: %s", ddl)
		}
	}
	if strings.Contains(strings.ToLower(channelProviderIndexDDL), "where") {
		t.Fatal("unique index must allow multiple NULL provider codes")
	}
	if !strings.Contains(channelProviderColumnDDL, "NULL") {
		t.Fatal("existing rows must keep a NULL provider code")
	}
}

func TestUsageRecordSchemaHasNoRequestIDOrCost(t *testing.T) {
	body := tableDDL(schemaSQL, "usage_record")
	if body == "" {
		t.Fatal("usage_record table missing")
	}
	lower := strings.ToLower(body)
	if strings.Contains(lower, "request_id") {
		t.Fatal("usage_record must not have request_id")
	}
	if strings.Contains(lower, "cost") {
		t.Fatal("usage_record must not have cost columns")
	}
}

func TestUsageEventSchemaHasNoCostAmount(t *testing.T) {
	body := tableDDL(schemaSQL, "usage_event")
	if strings.Contains(strings.ToLower(body), "cost_amount") {
		t.Fatal("usage_event must not have cost_amount")
	}
	if !strings.Contains(body, "status") {
		t.Fatal("usage_event should have status for metering")
	}
}

func TestPhase09CommerceTables(t *testing.T) {
	if tableDDL(schemaSQL, "product_package") != "" {
		t.Fatal("product_package must not be created")
	}
	tenant := tableDDL(schemaSQL, "tenant")
	if strings.Contains(strings.ToLower(tenant), "balance") {
		t.Fatal("tenant must not have balance")
	}
	if !strings.Contains(tenant, "billing_cycle") || !strings.Contains(tenant, "settlement_currency") {
		t.Fatal("tenant must gain billing_cycle and settlement_currency in phase 09")
	}
	if !strings.Contains(tenant, "metering_window") {
		t.Fatal("tenant must split metering_window from invoice billing_cycle")
	}
	for _, name := range []string{"recharge", "payment_record", "order_item", "billing_record", "idempotency_record"} {
		if tableDDL(schemaSQL, name) == "" {
			t.Fatalf("%s missing", name)
		}
	}
	if !strings.Contains(schemaSQL, "CREATE TABLE IF NOT EXISTS `order`") {
		t.Fatal("order table missing")
	}
	bill := tableDDL(schemaSQL, "billing_record")
	for _, col := range []string{"token_cost", "compute_cost", "storage_cost", "network_cost", "reconciliation_status", "invoice_status"} {
		if !strings.Contains(bill, col) {
			t.Fatalf("billing_record missing %s", col)
		}
	}
	if strings.Contains(strings.ToLower(bill), "request_id") {
		t.Fatal("billing_record is a period report, not request-level")
	}
	idem := tableDDL(schemaSQL, "idempotency_record")
	if !strings.Contains(idem, "idem_type") {
		t.Fatal("idempotency_record missing idem_type")
	}
}

func TestPhase18ArrearsColumns(t *testing.T) {
	tenant := tableDDL(schemaSQL, "tenant")
	for _, col := range []string{"billing_mode", "grace_days", "grace_until", "status_reason"} {
		if !strings.Contains(tenant, col) {
			t.Fatalf("tenant missing %s", col)
		}
	}
	if strings.Contains(strings.ToLower(tenant), "balance") {
		t.Fatal("tenant must not have balance")
	}
	bill := tableDDL(schemaSQL, "billing_record")
	for _, col := range []string{"due_at", "overdue_at"} {
		if !strings.Contains(bill, col) {
			t.Fatalf("billing_record missing %s", col)
		}
	}
}

func TestPhase08FundsTables(t *testing.T) {
	if tableDDL(schemaSQL, "pricing_config") != "" {
		t.Fatal("pricing_config must not be created")
	}
	tenant := tableDDL(schemaSQL, "tenant")
	if strings.Contains(strings.ToLower(tenant), "balance") {
		t.Fatal("tenant must not have balance")
	}
	holds := tableDDL(schemaSQL, "holds")
	if holds == "" {
		t.Fatal("holds missing")
	}
	if strings.Contains(holds, "model_id") {
		t.Fatal("holds model column must be named model, not model_id")
	}
	if !strings.Contains(holds, " model ") && !strings.Contains(holds, "\n  model ") {
		t.Fatal("holds must have model column")
	}
	if !strings.Contains(holds, "token_id") {
		t.Fatal("holds must have token_id")
	}
	if tableDDL(schemaSQL, "accounts") == "" || tableDDL(schemaSQL, "ledger") == "" || tableDDL(schemaSQL, "price_plan") == "" {
		t.Fatal("accounts / ledger / price_plan required")
	}
	if !strings.Contains(tenant, "timezone") {
		t.Fatal("tenant must store an IANA timezone for price windows")
	}
	plan := tableDDL(schemaSQL, "price_plan")
	for _, col := range []string{"rules", "tenant_id", "tenant_key"} {
		if !strings.Contains(plan, col) {
			t.Fatalf("price_plan missing %s", col)
		}
	}
	if strings.Contains(plan, "uk_price_plan_model_version ") {
		t.Fatal("price_plan unique key must include tenant_key")
	}
	if !strings.Contains(holds, "price_plan_id") || !strings.Contains(holds, "exchange_rate_id") {
		t.Fatal("holds must record price_plan_id and exchange_rate_id")
	}
	ledger := tableDDL(schemaSQL, "ledger")
	if !strings.Contains(ledger, "price_plan_id") || !strings.Contains(ledger, "rating_detail") {
		t.Fatal("ledger must record price_plan_id and rating_detail")
	}
	if tableDDL(schemaSQL, "exchange_rate") == "" || tableDDL(schemaSQL, "rating_accumulator") == "" {
		t.Fatal("exchange_rate and rating_accumulator required")
	}
	if tableDDL(schemaSQL, "pricing_config") != "" || tableDDL(schemaSQL, "tenant_tier") != "" {
		t.Fatal("pricing_config and tenant_tier must not be created")
	}
	wallet := tableDDL(schemaSQL, "credit_wallet")
	if wallet == "" {
		t.Fatal("credit_wallet required for gift/bundle deduct")
	}
	if strings.Contains(strings.ToLower(wallet), "tenant.balance") {
		t.Fatal("must not copy remaining onto tenant.balance")
	}
	if !strings.Contains(wallet, "order_no") || !strings.Contains(wallet, "bundle_id") || !strings.Contains(wallet, "uk_credit_wallet_order") {
		t.Fatal("credit_wallet must link the bundle and the order that funded it")
	}
	if !strings.Contains(tableDDL(schemaSQL, "`order`"), "bundle_id") {
		t.Fatal("order must record which bundle was purchased")
	}
	sku := tableDDL(schemaSQL, "resource_sku")
	if !strings.Contains(sku, "bill_unit") {
		t.Fatal("resource_sku must have bill_unit")
	}
}

func TestPhase10ComputeTables(t *testing.T) {
	pool := tableDDL(schemaSQL, "compute_pool")
	if pool == "" {
		t.Fatal("compute_pool missing")
	}
	lower := strings.ToLower(pool)
	if strings.Contains(lower, "price") {
		t.Fatal("compute_pool must not have price")
	}
	for _, col := range []string{"name", "cluster_ref", "gpu_type", "capacity", "idle_ttl_sec", "status"} {
		if !strings.Contains(pool, col) {
			t.Fatalf("compute_pool missing %s", col)
		}
	}
	inst := tableDDL(schemaSQL, "compute_instance")
	if inst == "" {
		t.Fatal("compute_instance missing")
	}
	for _, col := range []string{"instance_id", "pool_id", "model", "status", "gpu_count", "started_at", "released_at", "last_active_at"} {
		if !strings.Contains(inst, col) {
			t.Fatalf("compute_instance missing %s", col)
		}
	}
}

func TestPhase12CatalogTables(t *testing.T) {
	if tableDDL(schemaSQL, "pricing_config") != "" {
		t.Fatal("pricing_config must not be created")
	}
	if tableDDL(schemaSQL, "product_package") != "" {
		t.Fatal("product_package must not be created")
	}
	if tableDDL(schemaSQL, "tenant_tier") != "" {
		t.Fatal("tenant_tier must not be created")
	}
	sku := tableDDL(schemaSQL, "resource_sku")
	if sku == "" {
		t.Fatal("resource_sku missing")
	}
	for _, col := range []string{"sku_code", "name", "resource_type", "delivery_mode", "spec_json", "billing_mode", "status", "delivery_ready", "effective_from", "effective_to"} {
		if !strings.Contains(sku, col) {
			t.Fatalf("resource_sku missing %s", col)
		}
	}
	if strings.Contains(strings.ToLower(sku), "unit_price") && strings.Contains(sku, "unit_price") {
		t.Fatal("resource_sku must not store a permanent unit price; use price_plan")
	}
	inst := tableDDL(schemaSQL, "resource_instance")
	if inst == "" {
		t.Fatal("resource_instance missing")
	}
	for _, col := range []string{"instance_id", "provisioning_id", "order_item_id", "tenant_id", "sku_code", "resource_type", "spec_json", "status", "bound_instance_ids", "released_at"} {
		if !strings.Contains(inst, col) {
			t.Fatalf("resource_instance missing %s", col)
		}
	}
	if strings.Contains(inst, "PARTIAL") {
		t.Fatal("provisioning status must not include PARTIAL this phase")
	}
	job := tableDDL(schemaSQL, "provisioning_job")
	if job == "" {
		t.Fatal("provisioning_job missing")
	}
	for _, col := range []string{"provisioning_id", "order_id", "tenant_id", "plan_json", "status", "retry_count", "rollback_reason"} {
		if !strings.Contains(job, col) {
			t.Fatalf("provisioning_job missing %s", col)
		}
	}
	if strings.Contains(job, "PARTIAL") {
		t.Fatal("provisioning_job must not have PARTIAL this phase")
	}
	if tableDDL(schemaSQL, "resource_binding") == "" {
		t.Fatal("resource_binding missing")
	}
	budget := tableDDL(schemaSQL, "spend_budget")
	if budget == "" {
		t.Fatal("spend_budget missing")
	}
	for _, col := range []string{"tenant_id", "scope", "scope_id", "period", "limit_amount", "action", "status"} {
		if !strings.Contains(budget, col) {
			t.Fatalf("spend_budget missing %s", col)
		}
	}
	usage := tableDDL(schemaSQL, "spend_budget_usage")
	if usage == "" || !strings.Contains(usage, "period_key") || !strings.Contains(usage, "spent") {
		t.Fatal("spend_budget_usage missing")
	}
	if tableDDL(schemaSQL, "bundle") == "" || tableDDL(schemaSQL, "bundle_item") == "" {
		t.Fatal("bundle / bundle_item missing")
	}
	mapping := tableDDL(schemaSQL, "bundle_resource_mapping")
	if mapping == "" {
		t.Fatal("bundle_resource_mapping missing")
	}
	for _, col := range []string{"source_sku_id", "target_sku_id", "relation_type", "binding_rule", "enabled"} {
		if !strings.Contains(mapping, col) {
			t.Fatalf("bundle_resource_mapping missing %s", col)
		}
	}
	item := tableDDL(schemaSQL, "order_item")
	for _, col := range []string{"sku_id", "quantity", "unit_price", "amount", "resource_instance_id"} {
		if !strings.Contains(item, col) {
			t.Fatalf("order_item missing %s", col)
		}
	}
}

func TestPhase11AITables(t *testing.T) {
	kb := tableDDL(schemaSQL, "knowledge_base")
	if kb == "" {
		t.Fatal("knowledge_base missing")
	}
	for _, col := range []string{"tenant_id", "name", "embedding_model", "system_prompt", "status", "index_status", "collection_ref", "public_model"} {
		if !strings.Contains(kb, col) {
			t.Fatalf("knowledge_base missing %s", col)
		}
	}
	doc := tableDDL(schemaSQL, "kb_document")
	if doc == "" {
		t.Fatal("kb_document missing")
	}
	for _, col := range []string{"kb_id", "filename", "object_key", "index_status", "chunk_count"} {
		if !strings.Contains(doc, col) {
			t.Fatalf("kb_document missing %s", col)
		}
	}
	if strings.Contains(strings.ToLower(doc), "file_blob") || strings.Contains(strings.ToLower(doc), "content longblob") {
		t.Fatal("kb_document must store object_key, not file binary")
	}
	if tableDDL(schemaSQL, "tool") == "" {
		t.Fatal("tool missing")
	}
	if tableDDL(schemaSQL, "tenant_tool") == "" {
		t.Fatal("tenant_tool binding table missing")
	}
	agent := tableDDL(schemaSQL, "agent_def")
	if agent == "" {
		t.Fatal("agent_def missing (demand table agent_config is renamed)")
	}
	if tableDDL(schemaSQL, "prompt_version") == "" || tableDDL(schemaSQL, "prompt_label") == "" {
		t.Fatal("prompt version tables missing")
	}
	if !strings.Contains(tableDDL(schemaSQL, "prompt_label"), "PRIMARY KEY (object_type, object_id, label)") {
		t.Fatal("prompt_label must keep one label per object")
	}
	score := tableDDL(schemaSQL, "quality_score")
	if score == "" || !strings.Contains(score, "request_id") || !strings.Contains(score, "note") {
		t.Fatal("quality_score missing")
	}
	if tableDDL(schemaSQL, "agent_config") != "" {
		t.Fatal("agent_config must not be created; use agent_def")
	}
	for _, col := range []string{"tenant_id", "name", "public_model", "max_steps", "tool_names", "workflow_json", "status"} {
		if !strings.Contains(agent, col) {
			t.Fatalf("agent_def missing %s", col)
		}
	}
	if strings.Contains(strings.ToLower(kb), "price") || strings.Contains(strings.ToLower(agent), "account") {
		t.Fatal("AI tables must not hold price or account columns")
	}
}

func TestPhase14ValidatePolicyTable(t *testing.T) {
	body := tableDDL(schemaSQL, "request_validate_policy")
	if body == "" {
		t.Fatal("request_validate_policy missing")
	}
	for _, col := range []string{"scope", "scope_id", "max_tokens_limit", "temperature_min", "temperature_max", "allow_sse", "allow_tools", "allow_multimodal", "status"} {
		if !strings.Contains(body, col) {
			t.Fatalf("request_validate_policy missing %s", col)
		}
	}
	tok := tableDDL(schemaSQL, "token")
	if !strings.Contains(tok, "allowed_models") {
		t.Fatal("token.allowed_models missing")
	}
	for _, col := range []string{"ip_allowlist", "rotated_from_id", "rotate_expire_at"} {
		if !strings.Contains(tok, col) {
			t.Fatalf("token missing %s", col)
		}
	}
	lower := strings.ToLower(tok)
	if strings.Contains(lower, "rpm_limit") || strings.Contains(lower, "tpm_limit") {
		t.Fatal("token must not execute rpm/tpm columns this phase")
	}
}

func TestPhase16TokenLifecycle(t *testing.T) {
	bl := tableDDL(schemaSQL, "token_blacklist")
	if bl == "" {
		t.Fatal("token_blacklist missing")
	}
	for _, col := range []string{"kind", "token_hash", "token_prefix", "reason", "expire_at"} {
		if !strings.Contains(bl, col) {
			t.Fatalf("token_blacklist missing %s", col)
		}
	}
	ip := tableDDL(schemaSQL, "ip_blacklist")
	if ip == "" {
		t.Fatal("ip_blacklist missing")
	}
	for _, col := range []string{"cidr", "reason", "expire_at", "created_at"} {
		if !strings.Contains(ip, col) {
			t.Fatalf("ip_blacklist missing %s", col)
		}
	}
	if !strings.Contains(ip, "idx_ip_bl_expire") {
		t.Fatal("ip_blacklist missing expire index")
	}
}

func TestPhase15SafetyTables(t *testing.T) {
	list := tableDDL(schemaSQL, "safety_wordlist")
	if list == "" {
		t.Fatal("safety_wordlist missing")
	}
	for _, col := range []string{"id", "name", "status", "updated_at"} {
		if !strings.Contains(list, col) {
			t.Fatalf("safety_wordlist missing %s", col)
		}
	}
	word := tableDDL(schemaSQL, "safety_word")
	if word == "" {
		t.Fatal("safety_word missing")
	}
	for _, col := range []string{"word", "list_id", "status"} {
		if !strings.Contains(word, col) {
			t.Fatalf("safety_word missing %s", col)
		}
	}
	rule := tableDDL(schemaSQL, "safety_rule")
	if rule == "" {
		t.Fatal("safety_rule missing")
	}
	for _, col := range []string{"scope", "scope_id", "public_model", "kind", "action", "check_output", "extra", "status"} {
		if !strings.Contains(rule, col) {
			t.Fatalf("safety_rule missing %s", col)
		}
	}
	if strings.Contains(strings.ToLower(rule), "ledger") || strings.Contains(strings.ToLower(list), "amount") {
		t.Fatal("safety tables must not hold ledger amounts")
	}
}

func TestPhase17PaymentRecordColumns(t *testing.T) {
	pay := tableDDL(schemaSQL, "payment_record")
	if pay == "" {
		t.Fatal("payment_record missing")
	}
	for _, col := range []string{"psp_txn_id", "callback_payload_hash", "callback_at", "refund_no", "refund_status", "bill_no"} {
		if !strings.Contains(pay, col) {
			t.Fatalf("payment_record missing %s", col)
		}
	}
	lower := strings.ToLower(pay)
	if strings.Contains(lower, "card_no") || strings.Contains(lower, "bank_card") {
		t.Fatal("payment_record must not store card numbers")
	}
}

func TestPhase19SSOTables(t *testing.T) {
	idp := tableDDL(schemaSQL, "auth_idp")
	if idp == "" {
		t.Fatal("auth_idp missing")
	}
	for _, col := range []string{"name", "type", "issuer", "client_id", "client_secret_ref", "status", "extra"} {
		if !strings.Contains(idp, col) {
			t.Fatalf("auth_idp missing %s", col)
		}
	}
	mp := tableDDL(schemaSQL, "auth_idp_role_map")
	if mp == "" {
		t.Fatal("auth_idp_role_map missing")
	}
	for _, col := range []string{"idp_id", "external_group", "role_code"} {
		if !strings.Contains(mp, col) {
			t.Fatalf("auth_idp_role_map missing %s", col)
		}
	}
	user := tableDDL(schemaSQL, "admin_user")
	for _, col := range []string{"idp_id", "idp_sub", "email"} {
		if !strings.Contains(user, col) {
			t.Fatalf("admin_user missing %s", col)
		}
	}
	if !strings.Contains(user, "password_hash VARCHAR(255) NULL") {
		t.Fatal("admin_user.password_hash must be nullable for SSO users")
	}
}

func TestPhase20PortalSchema(t *testing.T) {
	user := tableDDL(schemaSQL, "admin_user")
	for _, col := range []string{"email", "email_status", "signing_entity", "must_change_password"} {
		if !strings.Contains(user, col) {
			t.Fatalf("admin_user missing %s", col)
		}
	}
	if !strings.Contains(user, "uk_admin_user_email") {
		t.Fatal("admin_user email must be unique")
	}
	tok := tableDDL(schemaSQL, "email_verify_token")
	if tok == "" {
		t.Fatal("email_verify_token missing")
	}
	for _, col := range []string{"user_id", "token_hash", "expire_at", "consumed_at"} {
		if !strings.Contains(tok, col) {
			t.Fatalf("email_verify_token missing %s", col)
		}
	}
	idem := tableDDL(schemaSQL, "idempotency_record")
	if !strings.Contains(idem, "idem_type") {
		t.Fatal("register idempotency needs idem_type")
	}
	invite := tableDDL(schemaSQL, "member_invite")
	for _, col := range []string{"phone", "user_id", "revoked_at", "declined_at"} {
		if !strings.Contains(invite, col) {
			t.Fatalf("member_invite missing %s", col)
		}
	}
	if !strings.Contains(invite, "email VARCHAR(255) NULL") {
		t.Fatal("member_invite.email must be nullable")
	}
	if !strings.Contains(user, "pending_email") {
		t.Fatal("admin_user.pending_email missing")
	}
}

func TestPhase21NotifyTables(t *testing.T) {
	for _, name := range []string{"notify_event", "notify_inbox", "notify_subscription", "notify_delivery", "notify_destination"} {
		if tableDDL(schemaSQL, name) == "" {
			t.Fatalf("%s missing", name)
		}
	}
	ev := tableDDL(schemaSQL, "notify_event")
	if !strings.Contains(ev, "dedup_key") || !strings.Contains(ev, "uk_notify_dedup") {
		t.Fatal("notify_event must dedup on dedup_key")
	}
	if !strings.Contains(ev, "title") || !strings.Contains(ev, "summary") {
		t.Fatal("notify_event stores title and summary")
	}
	dest := tableDDL(schemaSQL, "notify_destination")
	if !strings.Contains(dest, "target") || strings.Contains(dest, "webhook") {
		t.Fatal("feishu destination stores target, not a webhook column")
	}
	inbox := tableDDL(schemaSQL, "notify_inbox")
	for _, col := range []string{"user_id", "event_id", "read_at"} {
		if !strings.Contains(inbox, col) {
			t.Fatalf("notify_inbox missing %s", col)
		}
	}
	sub := tableDDL(schemaSQL, "notify_subscription")
	if !strings.Contains(sub, "channel") || strings.Contains(sub, "webhook") {
		t.Fatal("subscription stores channel status, not a webhook")
	}
	if strings.Contains(tableDDL(schemaSQL, "admin_audit"), "notify_inbox") {
		t.Fatal("inbox must not be embedded in the audit table")
	}
}

func TestPhase24RateLimitPolicy(t *testing.T) {
	body := tableDDL(schemaSQL, "rate_limit_policy")
	if body == "" {
		t.Fatal("rate_limit_policy missing")
	}
	for _, col := range []string{"public_model", "algo", "action", "degrade_to", "window_sec", "max_wait_ms", "priority"} {
		if !strings.Contains(body, col) {
			t.Fatalf("rate_limit_policy missing %s", col)
		}
	}
	if !strings.Contains(body, "uk_rate_limit_scope_metric_model") {
		t.Fatal("unique key must include public_model")
	}
	if strings.Contains(body, "uk_rate_limit_scope_metric (") {
		t.Fatal("old unique key should be replaced")
	}
	tok := tableDDL(schemaSQL, "token")
	if strings.Contains(tok, "rpm") || strings.Contains(tok, "tpm") {
		t.Fatal("token rpm/tpm columns stay unused")
	}
}

func TestPhase13AdminAuditTable(t *testing.T) {
	body := tableDDL(schemaSQL, "admin_audit")
	if body == "" {
		t.Fatal("admin_audit missing")
	}
	for _, col := range []string{
		"actor_user_id", "action", "target_type", "target_id", "result", "created_at",
		"ip", "request_id", "tenant_id", "reason", "before_json", "after_json", "idx_audit_request",
	} {
		if !strings.Contains(body, col) {
			t.Fatalf("admin_audit missing %s", col)
		}
	}
}

func TestMixedBillingSettlementColumns(t *testing.T) {
	tenant := tableDDL(schemaSQL, "tenant")
	if !strings.Contains(tenant, "fail_charge_policy") {
		t.Fatal("tenant missing fail_charge_policy")
	}
	route := tableDDL(schemaSQL, "model_route")
	for _, col := range []string{"cost_input_price", "cost_output_price", "cost_unit_price", "modality"} {
		if !strings.Contains(route, col) {
			t.Fatalf("model_route missing %s", col)
		}
	}
	channel := tableDDL(schemaSQL, "channel")
	if !strings.Contains(channel, "adapter") {
		t.Fatal("channel missing adapter")
	}
	price := tableDDL(schemaSQL, "price_plan")
	if !strings.Contains(price, "bill_unit") {
		t.Fatal("price_plan missing bill_unit")
	}
	if !strings.Contains(price, "effective_to") {
		t.Fatal("price_plan missing effective_to")
	}
	task := tableDDL(schemaSQL, "media_task")
	if task == "" {
		t.Fatal("media_task missing")
	}
	for _, col := range []string{"upstream_task_id", "bill_quantity", "bill_unit", "result_json"} {
		if !strings.Contains(task, col) {
			t.Fatalf("media_task missing %s", col)
		}
	}
	conv := tableDDL(schemaSQL, "studio_conversation")
	if conv == "" {
		t.Fatal("studio_conversation missing")
	}
	for _, col := range []string{"tenant_id", "user_id", "title", "turns_json", "settings_json", "updated_at"} {
		if !strings.Contains(conv, col) {
			t.Fatalf("studio_conversation missing %s", col)
		}
	}
	for _, name := range []string{"billing_adjustment", "upstream_cost", "cost_bill", "invoice_profile", "invoice", "invoice_line", "recon_ticket"} {
		if tableDDL(schemaSQL, name) == "" {
			t.Fatalf("%s missing", name)
		}
	}
	event := tableDDL(schemaSQL, "usage_event")
	if strings.Contains(strings.ToLower(event), "cost_amount") {
		t.Fatal("usage_event must stay free of cost_amount")
	}
	if !strings.Contains(event, "idx_usage_event_resource (resource_id, created_at)") {
		t.Fatal("usage_event missing idx_usage_event_resource")
	}
}

func TestPhase25ModelRouteTenantPackage(t *testing.T) {
	body := tableDDL(schemaSQL, "model_route")
	if body == "" {
		t.Fatal("model_route missing")
	}
	for _, col := range []string{"tenant_id", "cost_coef", "tenant_key", "uk_model_route_model_channel_tenant"} {
		if !strings.Contains(body, col) {
			t.Fatalf("model_route missing %s", col)
		}
	}
	if !strings.Contains(body, "IFNULL(tenant_id, 0)") {
		t.Fatal("public mappings must share one tenant_key so NULL does not duplicate")
	}
}

func TestPhoneLoginSchema(t *testing.T) {
	user := tableDDL(schemaSQL, "admin_user")
	if !strings.Contains(user, "phone") || !strings.Contains(user, "uk_admin_user_phone") {
		t.Fatal("admin_user must store a unique phone")
	}
	if tableDDL(schemaSQL, "phone_login_code") == "" {
		t.Fatal("phone_login_code missing")
	}
}

func TestBundleScenarioAndComposeSchema(t *testing.T) {
	scenario := tableDDL(schemaSQL, "bundle_scenario")
	if scenario == "" {
		t.Fatal("bundle_scenario missing")
	}
	for _, col := range []string{"code", "name", "summary", "required_types", "sort", "status"} {
		if !strings.Contains(scenario, col) {
			t.Fatalf("bundle_scenario missing %s", col)
		}
	}
	if !strings.Contains(scenario, "PRIMARY KEY (code)") {
		t.Fatal("bundle_scenario.code must be unique")
	}
	bundle := tableDDL(schemaSQL, "bundle")
	if !strings.Contains(bundle, "scenario_code") || !strings.Contains(bundle, "idx_bundle_scenario") {
		t.Fatal("bundle.scenario_code missing")
	}
	if !strings.Contains(bundle, "bundle_type") {
		t.Fatal("bundle_type must stay")
	}
	order := tableDDL(schemaSQL, "`order`")
	if !strings.Contains(order, "compose") || !strings.Contains(order, "TINYINT(1) NOT NULL DEFAULT 0") {
		t.Fatal("order.compose must default to 0")
	}
	for _, code := range []string{"inference", "training", "hpc", "general"} {
		if !strings.Contains(schemaSQL, "'"+code+"'") {
			t.Fatalf("seed scenario %s missing", code)
		}
	}
	if strings.Contains(schemaSQL, "INSERT OR IGNORE") {
		t.Fatal("scenario seeds must use INSERT IGNORE")
	}
}

func TestInventoryTables(t *testing.T) {
	for _, name := range []string{"cluster_storage", "cluster_network", "cluster_gpu"} {
		ddl := tableDDL(schemaSQL, name)
		if ddl == "" || !strings.Contains(ddl, "cluster_ref") {
			t.Fatalf("%s missing cluster_ref", name)
		}
	}
	for _, name := range []string{"cluster_storage", "cluster_network"} {
		ddl := tableDDL(schemaSQL, name)
		for _, col := range []string{"accounting VARCHAR(16) NOT NULL DEFAULT 'observed'", "overcommit_ratio DECIMAL(6,3) NOT NULL DEFAULT 1.000"} {
			if !strings.Contains(ddl, col) {
				t.Fatalf("%s missing %s", name, col)
			}
		}
	}
	if ddl := tableDDL(schemaSQL, "compute_instance"); !strings.Contains(ddl, "node_name VARCHAR(256) NOT NULL DEFAULT ''") {
		t.Fatal("compute_instance missing node_name")
	}
	if ddl := tableDDL(schemaSQL, "provisioning_job"); !strings.Contains(ddl, "cluster_ref VARCHAR(256) NOT NULL DEFAULT ''") {
		t.Fatal("provisioning_job missing cluster_ref")
	}
	if ddl := tableDDL(schemaSQL, "provisioning_job"); !strings.Contains(ddl, "idx_provisioning_updated (updated_at, provisioning_id)") {
		t.Fatal("provisioning_job missing idx_provisioning_updated")
	}
	agent := tableDDL(schemaSQL, "cluster_agent")
	for _, col := range []string{"token_hash CHAR(64) NOT NULL", "uk_cluster_agent_token"} {
		if !strings.Contains(agent, col) {
			t.Fatalf("cluster_agent missing %s", col)
		}
	}
	task := tableDDL(schemaSQL, "cluster_task")
	for _, col := range []string{"lease_sec INT NOT NULL DEFAULT 30", "deadline_at", "idx_cluster_task_claim"} {
		if !strings.Contains(task, col) {
			t.Fatalf("cluster_task missing %s", col)
		}
	}
	anchor := tableDDL(schemaSQL, "purchase_anchor")
	for _, col := range []string{"anchor_instance_id", "storage_retain_until DATETIME(3) NULL"} {
		if !strings.Contains(anchor, col) {
			t.Fatalf("purchase_anchor missing %s", col)
		}
	}
	hold := tableDDL(schemaSQL, "inventory_hold")
	for _, col := range []string{"holder", "kind", "target_id", "amount"} {
		if !strings.Contains(hold, col) {
			t.Fatalf("inventory_hold missing %s", col)
		}
	}
}

func TestAlertStateSchema(t *testing.T) {
	body := tableDDL(schemaSQL, "alert_state")
	if body == "" {
		t.Fatal("alert_state missing")
	}
	for _, col := range []string{
		"alert_id VARCHAR(512) PRIMARY KEY",
		"first_seen DATETIME(3) NULL",
		"last_seen DATETIME(3) NULL",
		"count INT NOT NULL DEFAULT 0",
		"silence_until DATETIME(3) NULL",
		"firing TINYINT(1) NOT NULL DEFAULT 0",
		"notified TINYINT(1) NOT NULL DEFAULT 0",
		"last_notified_at DATETIME(3) NULL",
	} {
		if !strings.Contains(body, col) {
			t.Fatalf("alert_state missing %s", col)
		}
	}
}

func TestExportTaskSchema(t *testing.T) {
	body := tableDDL(schemaSQL, "export_task")
	if body == "" {
		t.Fatal("schema.sql has no export_task table")
	}
	for _, col := range []string{
		"actor_user_id BIGINT NOT NULL",
		"scope_tenant_id BIGINT NOT NULL DEFAULT 0",
		"kind VARCHAR(32) NOT NULL",
		"fingerprint CHAR(64) NOT NULL",
		"lock_key VARCHAR(96) NOT NULL",
		"filters_json JSON NOT NULL",
		"status VARCHAR(16) NOT NULL DEFAULT 'pending'",
		"error_code VARCHAR(64) NOT NULL DEFAULT ''",
		"error_message VARCHAR(512) NOT NULL DEFAULT ''",
		"object_key VARCHAR(255) NOT NULL DEFAULT ''",
		"row_count INT NOT NULL DEFAULT 0",
		"created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)",
		"started_at DATETIME(3) NULL",
		"finished_at DATETIME(3) NULL",
		"UNIQUE KEY uk_export_lock (lock_key)",
		"INDEX idx_export_pending (status, id)",
	} {
		if !strings.Contains(body, col) {
			t.Fatalf("export_task missing %s", col)
		}
	}
}

func TestProvisioningStepSchema(t *testing.T) {
	body := tableDDL(schemaSQL, "provisioning_step")
	if body == "" {
		t.Fatal("schema.sql has no provisioning_step table")
	}
	for _, col := range []string{
		"provisioning_id VARCHAR(64) NOT NULL",
		"seq INT NOT NULL",
		"attempt INT NOT NULL DEFAULT 0",
		"kind VARCHAR(16) NOT NULL",
		"resource_type VARCHAR(16) NOT NULL DEFAULT ''",
		"sku_code VARCHAR(64) NOT NULL DEFAULT ''",
		"name VARCHAR(128) NOT NULL DEFAULT ''",
		"status VARCHAR(16) NOT NULL",
		"error_message VARCHAR(512) NOT NULL DEFAULT ''",
		"compensate_status VARCHAR(16) NOT NULL DEFAULT ''",
		"compensate_error VARCHAR(512) NOT NULL DEFAULT ''",
		"started_at DATETIME(3) NOT NULL",
		"finished_at DATETIME(3) NULL",
		"INDEX idx_prov_step_job (provisioning_id, seq)",
		"UNIQUE KEY uk_prov_step (provisioning_id, seq)",
	} {
		if !strings.Contains(body, col) {
			t.Fatalf("provisioning_step missing %s", col)
		}
	}
}

func tableDDL(sql, name string) string {
	needle := "CREATE TABLE IF NOT EXISTS " + name + " ("
	i := strings.Index(sql, needle)
	if i < 0 {
		return ""
	}
	rest := sql[i:]
	j := strings.Index(rest, ") ENGINE=")
	if j < 0 {
		return rest
	}
	return rest[:j]
}

// The paged console lists rely on these indexes (see migrate_paging.go); the
// same list drives the migration, so schema.sql and ensurePagingIndexes agree.
func TestPagingIndexesInSchema(t *testing.T) {
	for _, ix := range pagingIndexes {
		body := tableDDL(schemaSQL, ix.table)
		if body == "" {
			t.Fatalf("%s missing from schema.sql", ix.table)
		}
		if !strings.Contains(body, ix.name) {
			t.Fatalf("%s missing %s", ix.table, ix.name)
		}
		if !strings.Contains(ix.ddl, ix.name) || !strings.Contains(ix.ddl, "ALTER TABLE "+ix.table+" ADD INDEX") {
			t.Fatalf("migration DDL for %s.%s is inconsistent: %s", ix.table, ix.name, ix.ddl)
		}
	}
}
