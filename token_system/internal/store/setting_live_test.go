//go:build live

package store

import (
	"os"
	"testing"
)

// Needs a MySQL server (see audit_live_test.go): go test -tags live ./internal/store -run TestSettingLive
func TestSettingLiveRoundTrip(t *testing.T) {
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		t.Skip("MYSQL_DSN not set")
	}
	st, err := Open(dsn)
	if err != nil {
		t.Skip(err.Error())
	}
	defer st.Close()
	for i := 0; i < 2; i++ {
		if err := st.Migrate(); err != nil {
			t.Fatalf("migrate #%d: %v", i+1, err)
		}
	}
	_, _ = st.DB.Exec(`DELETE FROM system_setting WHERE setting_key = ?`, SettingReauthEnforce)

	if _, found, err := st.GetSetting(SettingReauthEnforce); err != nil || found {
		t.Fatalf("unset: found=%v err=%v", found, err)
	}
	if err := st.SetSetting(SettingReauthEnforce, "true", 3); err != nil {
		t.Fatal(err)
	}
	if v, found, err := st.GetSetting(SettingReauthEnforce); err != nil || !found || v != "true" {
		t.Fatalf("after set: %q %v %v", v, found, err)
	}
	if err := st.SetSetting(SettingReauthEnforce, "false", 4); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := st.GetSetting(SettingReauthEnforce); v != "false" {
		t.Fatalf("after overwrite: %q", v)
	}
	// Migrating again must keep the stored choice.
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	if v, found, _ := st.GetSetting(SettingReauthEnforce); !found || v != "false" {
		t.Fatalf("setting lost by migrate: %q %v", v, found)
	}
}
