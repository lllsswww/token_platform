package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoKubectlInResourceDomain(t *testing.T) {
	root := "."
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		body := strings.ToLower(string(b))
		if strings.Contains(body, "k8s.io") || strings.Contains(body, "kubectl") {
			t.Errorf("%s must not talk to kube-apiserver", path)
		}
		if strings.Contains(body, "if tenant") && strings.Contains(body, "skip bind") {
			t.Errorf("%s looks like a customer-id bypass", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNoPricingConfigTableName(t *testing.T) {
	b, err := os.ReadFile("types.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "pricing_config") || strings.Contains(string(b), "product_package") {
		t.Fatal("catalog must not revive pricing_config / product_package")
	}
}
