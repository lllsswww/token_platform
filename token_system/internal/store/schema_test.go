package store

import (
	"strings"
	"testing"
)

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
	if tableDDL(schemaSQL, "accounts") == "" || tableDDL(schemaSQL, "ledger") == "" || tableDDL(schemaSQL, "price_plan") == "" {
		t.Fatal("accounts / ledger / price_plan required")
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
	for _, col := range []string{"name", "cluster_ref", "gpu_type", "capacity", "status"} {
		if !strings.Contains(pool, col) {
			t.Fatalf("compute_pool missing %s", col)
		}
	}
	inst := tableDDL(schemaSQL, "compute_instance")
	if inst == "" {
		t.Fatal("compute_instance missing")
	}
	for _, col := range []string{"instance_id", "pool_id", "model", "status", "gpu_count", "started_at", "released_at"} {
		if !strings.Contains(inst, col) {
			t.Fatalf("compute_instance missing %s", col)
		}
	}
	if tableDDL(schemaSQL, "resource_instance") != "" {
		t.Fatal("resource_instance belongs to phase 12")
	}
}

func tableDDL(sql, name string) string {
	needle := "CREATE TABLE IF NOT EXISTS " + name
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
