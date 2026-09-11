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
