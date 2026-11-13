package controlplane

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"token_system/internal/catalog"

	"github.com/gin-gonic/gin"
)

// The shelf endpoints answer a refused listing with a 400 that keeps the
// Chinese reason in `error` and the machine code in `code`, which the console
// maps to a hint (error-codes.js: SKU_PRICE_MISSING).
func TestFailCatalogPriceMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/catalog/skus", nil)

	failCatalog(c, fmt.Errorf("%w: 包月商品「sto-1」需要先发布价格才能上架（当前价格状态：未发布）。", catalog.ErrPriceMissing))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "SKU_PRICE_MISSING" {
		t.Fatalf("code = %v", body["code"])
	}
	msg, _ := body["error"].(string)
	if strings.Contains(msg, "no price in force") {
		t.Fatalf("English sentinel leaked into the user-facing text: %q", msg)
	}
	if !strings.Contains(msg, "sto-1") || !strings.Contains(msg, "未发布") {
		t.Fatalf("the reason must reach the console unredacted: %q", msg)
	}
}
