package appconf

import (
	"os"
	"path/filepath"
	"testing"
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
