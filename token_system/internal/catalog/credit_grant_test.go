package catalog

import (
	"errors"
	"testing"
)

func TestParseSKUWriteRejectsToken(t *testing.T) {
	_, err := parseSKUWrite(SKUWrite{SKUCode: "sku-token-chat", Name: "对话 Token", ResourceType: TypeToken, Status: StatusOnSale})
	if !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
