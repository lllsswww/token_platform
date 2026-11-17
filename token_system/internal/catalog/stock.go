package catalog

import (
	"encoding/json"
	"fmt"

	"github.com/shopspring/decimal"
)

func stockNeed(qty decimal.Decimal) int {
	n := 1
	if qty.GreaterThan(decimal.NewFromInt(1)) {
		n = int(qty.IntPart())
	}
	if n < 1 {
		return 1
	}
	return n
}

// adjustStockJSON changes the stock key and keeps every other spec field.
// A missing stock key means the SKU is not stock-limited.
func adjustStockJSON(raw json.RawMessage, delta int) (json.RawMessage, error) {
	trimmed := bytesTrim(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return raw, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, err
	}
	stockRaw, ok := obj["stock"]
	if !ok || len(stockRaw) == 0 || string(stockRaw) == "null" {
		return trimmed, nil
	}
	var stock int
	if err := json.Unmarshal(stockRaw, &stock); err != nil {
		return nil, fmt.Errorf("%w: stock", ErrInvalid)
	}
	if delta < 0 && stock < -delta {
		return nil, fmt.Errorf("%w: stock=%d need=%d", ErrInventory, stock, -delta)
	}
	stock += delta
	if stock < 0 {
		stock = 0
	}
	encoded, err := json.Marshal(stock)
	if err != nil {
		return nil, err
	}
	obj["stock"] = encoded
	return json.Marshal(obj)
}

func bytesTrim(raw json.RawMessage) json.RawMessage {
	i, j := 0, len(raw)
	for i < j && (raw[i] == ' ' || raw[i] == '\n' || raw[i] == '\t' || raw[i] == '\r') {
		i++
	}
	for j > i && (raw[j-1] == ' ' || raw[j-1] == '\n' || raw[j-1] == '\t' || raw[j-1] == '\r') {
		j--
	}
	return raw[i:j]
}

func reservedQty(plan []PlanItem, inst Instance) decimal.Decimal {
	for _, it := range plan {
		if inst.OrderItemID > 0 && it.OrderItemID == inst.OrderItemID && it.Quantity.GreaterThan(decimal.Zero) {
			return it.Quantity
		}
	}
	for _, it := range plan {
		if it.SKUCode == inst.SKUCode && it.Quantity.GreaterThan(decimal.Zero) {
			return it.Quantity
		}
	}
	return decimal.NewFromInt(1)
}

// carryStock copies the legacy "stock" counter from the stored spec into an
// incoming one that does not carry its own, for storage and network SKUs.
// Anything unparsable is left as the caller sent it.
func carryStock(next, cur json.RawMessage, resourceType string) json.RawMessage {
	if resourceType != TypeStorage && resourceType != TypeNetwork {
		return next
	}
	var curObj map[string]json.RawMessage
	if err := json.Unmarshal(bytesTrim(cur), &curObj); err != nil {
		return next
	}
	stock, ok := curObj["stock"]
	if !ok || len(stock) == 0 || string(stock) == "null" {
		return next
	}
	obj := map[string]json.RawMessage{}
	if t := bytesTrim(next); len(t) > 0 && string(t) != "null" {
		if err := json.Unmarshal(t, &obj); err != nil || obj == nil {
			return next
		}
	}
	if v, has := obj["stock"]; has && len(v) > 0 && string(v) != "null" {
		return next
	}
	obj["stock"] = stock
	out, err := json.Marshal(obj)
	if err != nil {
		return next
	}
	return out
}
