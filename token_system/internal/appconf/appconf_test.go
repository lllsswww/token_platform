package appconf

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadDotEnvFillsMissing(t *testing.T) {
	dir := t.TempDir()
	wd, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(wd) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	body := "MYSQL_DSN=root:fromfile@tcp(127.0.0.1:3306)/token_gw\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MYSQL_DSN", "")
	_ = os.Unsetenv("MYSQL_DSN")
	loadDotEnv()
	if got := os.Getenv("MYSQL_DSN"); got != "root:fromfile@tcp(127.0.0.1:3306)/token_gw" {
		t.Fatalf("got %q", got)
	}
}

func TestOriginOf(t *testing.T) {
	got := originOf("http://127.0.0.1:8081/internal/v1/config/snapshot")
	if got != "http://127.0.0.1:8081" {
		t.Fatalf("got %q", got)
	}
}

func TestResourceAlertThresholds(t *testing.T) {
	keys := []string{"ALERT_PROVISIONING_STUCK", "CAPACITY_ALERT_PCT", "INVENTORY_STALE_ALERT", "INVENTORY_LOW_SELLABLE_PCT", "KYC_BACKLOG_ALERT"}
	for _, k := range keys {
		t.Setenv(k, "")
	}
	d := Load()
	if d.AlertProvisioningStuck != 15*time.Minute || d.CapacityAlertPct != 90 || d.InventoryStaleAlert != 2*time.Minute ||
		d.InventoryLowSellable != 10 || d.KYCBacklogAlert != 24*time.Hour {
		t.Fatalf("defaults: %+v", d)
	}
	t.Setenv("ALERT_PROVISIONING_STUCK", "45m")
	t.Setenv("CAPACITY_ALERT_PCT", "80")
	t.Setenv("INVENTORY_STALE_ALERT", "5m")
	t.Setenv("INVENTORY_LOW_SELLABLE_PCT", "25")
	t.Setenv("KYC_BACKLOG_ALERT", "48h")
	c := Load()
	if c.AlertProvisioningStuck != 45*time.Minute || c.CapacityAlertPct != 80 || c.InventoryStaleAlert != 5*time.Minute ||
		c.InventoryLowSellable != 25 || c.KYCBacklogAlert != 48*time.Hour {
		t.Fatalf("overrides: %+v", c)
	}
	// unparsable values fall back to the default rather than turning a rule off
	t.Setenv("ALERT_PROVISIONING_STUCK", "soon")
	t.Setenv("CAPACITY_ALERT_PCT", "lots")
	b := Load()
	if b.AlertProvisioningStuck != 15*time.Minute || b.CapacityAlertPct != 90 {
		t.Fatalf("bad values: %+v", b)
	}
}

func TestProvisionExecutorDefaultsToLocal(t *testing.T) {
	t.Setenv("PROVISION_EXECUTOR", "")
	t.Setenv("PROVISION_TASK_WAIT", "")
	if got := Load().ProvisionExecutor; got != "local" {
		t.Fatalf("executor %q", got)
	}
	if Load().ProvisionTaskWait != 0 {
		t.Fatalf("wait %s", Load().ProvisionTaskWait)
	}
	t.Setenv("PROVISION_EXECUTOR", " AGENT ")
	t.Setenv("PROVISION_TASK_WAIT", "45s")
	c := Load()
	if c.ProvisionExecutor != "agent" || c.ProvisionTaskWait != 45*time.Second {
		t.Fatalf("agent: %+v", c.ProvisionExecutor)
	}
	t.Setenv("PROVISION_EXECUTOR", "k8s")
	t.Setenv("PROVISION_TASK_WAIT", "soon")
	c = Load()
	if c.ProvisionExecutor != "local" || c.ProvisionTaskWait != 0 {
		t.Fatalf("fallback: executor %q wait %s", c.ProvisionExecutor, c.ProvisionTaskWait)
	}
}

func TestInventorySourceDefaultsToLegacy(t *testing.T) {
	cases := map[string]string{"": "legacy", "legacy": "legacy", "report": "report", " REPORT ": "report", "reprot": "legacy", "quota": "legacy"}
	for in, want := range cases {
		t.Setenv("INVENTORY_SOURCE", in)
		if got := Load().InventorySource; got != want {
			t.Errorf("INVENTORY_SOURCE=%q -> %q want %q", in, got, want)
		}
	}
}
