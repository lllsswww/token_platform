package inference

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackageDoesNotImportBilling(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(".", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, bad := range []string{
			"token_system/internal/billing",
			"token_system/internal/commerce",
			"token_system/internal/auth",
		} {
			if strings.Contains(s, bad) {
				t.Fatalf("%s imports %s", e.Name(), bad)
			}
		}
	}
}
