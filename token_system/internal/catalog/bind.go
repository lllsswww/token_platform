package catalog

import (
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

// ValidateBinding is the single resource-domain check for must_bind.
// contains is compositional (bundle items) and does not fail this function.
func ValidateBinding(plan []PlanItem, mappings []Mapping) error {
	if len(plan) == 0 {
		return nil
	}
	present := map[string]struct{}{}
	for _, it := range plan {
		code := strings.TrimSpace(it.SKUCode)
		if code == "" {
			continue
		}
		present[code] = struct{}{}
	}
	var missing []string
	for _, m := range mappings {
		if !m.Enabled || m.RelationType != RelMustBind {
			continue
		}
		src := strings.TrimSpace(m.SourceCode)
		dst := strings.TrimSpace(m.TargetCode)
		if src == "" || dst == "" {
			continue
		}
		if _, ok := present[src]; !ok {
			continue
		}
		if _, ok := present[dst]; ok {
			continue
		}
		label := dst
		if m.TargetName != "" {
			label = m.TargetName + " (" + dst + ")"
		}
		rule := strings.TrimSpace(m.BindingRule)
		if rule == "" {
			rule = src + " 必须绑定 " + dst
		}
		missing = append(missing, rule+"：缺少 "+label)
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrBindingViolation, strings.Join(missing, "；"))
}

func ExpandMustBind(plan []PlanItem, skus []SKU, mappings []Mapping) []PlanItem {
	byID := map[int64]SKU{}
	byCode := map[string]SKU{}
	for _, s := range skus {
		byID[s.ID] = s
		byCode[s.SKUCode] = s
	}
	present := map[string]struct{}{}
	out := append([]PlanItem{}, plan...)
	for _, it := range out {
		present[strings.TrimSpace(it.SKUCode)] = struct{}{}
	}
	one := decimal.NewFromInt(1)
	changed := true
	for changed {
		changed = false
		for _, m := range mappings {
			if !m.Enabled || m.RelationType != RelMustBind {
				continue
			}
			if _, ok := present[m.SourceCode]; !ok {
				continue
			}
			if _, ok := present[m.TargetCode]; ok {
				continue
			}
			sku, ok := byCode[m.TargetCode]
			if !ok {
				if s, found := byID[m.TargetSKUID]; found {
					sku = s
					ok = true
				}
			}
			if !ok {
				continue
			}
			qty := one
			for _, it := range out {
				if it.SKUCode == m.SourceCode && it.Quantity.GreaterThan(decimal.Zero) {
					qty = it.Quantity
					break
				}
			}
			out = append(out, PlanItem{
				SKUID:        sku.ID,
				SKUCode:      sku.SKUCode,
				Name:         sku.Name,
				ResourceType: sku.ResourceType,
				BillingMode:  sku.BillingMode,
				Quantity:     qty,
				SpecJSON:     sku.SpecJSON,
				AutoBound:    true,
			})
			present[sku.SKUCode] = struct{}{}
			changed = true
		}
	}
	return out
}

// ShapePlan keeps today's must-bind expansion unless the order is a free compose.
// Compose requires one compute, one storage and one network, and does not append mapped SKUs.
func ShapePlan(plan []PlanItem, skus []SKU, mappings []Mapping, compose bool) ([]PlanItem, error) {
	byCode := map[string]SKU{}
	for _, sku := range skus {
		byCode[sku.SKUCode] = sku
	}
	out := append([]PlanItem{}, plan...)
	for i := range out {
		if out[i].ResourceType != "" {
			continue
		}
		if sku, ok := byCode[out[i].SKUCode]; ok {
			out[i].ResourceType = sku.ResourceType
		}
	}
	if !compose {
		out = ExpandMustBind(out, skus, mappings)
		if err := ValidateBinding(out, mappings); err != nil {
			return nil, err
		}
		return out, nil
	}
	if err := validateCompose(out); err != nil {
		return nil, err
	}
	return out, nil
}

func validateCompose(plan []PlanItem) error {
	if len(plan) == 0 {
		return fmt.Errorf("%w: 自由搭配需要 GPU、存储和网络各一件", ErrInvalid)
	}
	one := decimal.NewFromInt(1)
	counts := map[string]int{}
	for i := range plan {
		if plan[i].Quantity.IsZero() {
			plan[i].Quantity = one
		}
		if !plan[i].Quantity.Equal(one) {
			return fmt.Errorf("%w: 自由搭配数量固定为 1", ErrInvalid)
		}
		typ := strings.TrimSpace(plan[i].ResourceType)
		switch typ {
		case TypeCompute, TypeStorage, TypeNetwork:
			counts[typ]++
		default:
			return fmt.Errorf("%w: 自由搭配只接受 GPU、存储和网络", ErrInvalid)
		}
	}
	if counts[TypeCompute] != 1 || counts[TypeStorage] != 1 || counts[TypeNetwork] != 1 || len(plan) != 3 {
		for _, n := range counts {
			if n > 1 {
				return fmt.Errorf("%w: 自由搭配每一类只能选一件", ErrInvalid)
			}
		}
		return fmt.Errorf("%w: 自由搭配需要 GPU、存储和网络各一件", ErrInvalid)
	}
	return nil
}

func BindHintsFor(code string, mappings []Mapping) []BindHint {
	out := make([]BindHint, 0)
	for _, m := range mappings {
		if !m.Enabled || m.SourceCode != code {
			continue
		}
		hint := strings.TrimSpace(m.BindingRule)
		if hint == "" {
			switch m.RelationType {
			case RelMustBind:
				hint = displayName(m.SourceName, m.SourceCode) + " 必须同时开通 " + displayName(m.TargetName, m.TargetCode)
			case RelContains:
				hint = displayName(m.SourceName, m.SourceCode) + " 包含 " + displayName(m.TargetName, m.TargetCode)
			default:
				hint = m.SourceCode + " → " + m.TargetCode
			}
		}
		out = append(out, BindHint{
			Relation:    m.RelationType,
			TargetCode:  m.TargetCode,
			TargetName:  m.TargetName,
			TargetType:  m.TargetType,
			BindingRule: m.BindingRule,
			Hint:        hint,
		})
	}
	return out
}

func displayName(name, code string) string {
	if strings.TrimSpace(name) != "" {
		return name
	}
	return code
}

// CheckoutUnit is the amount captured at order time.
// Metered SKUs bill later from usage; only subscription specs are prepaid on the order.
func CheckoutUnit(billingMode string, published DisplayPrice) decimal.Decimal {
	if billingMode != BillSubscription || !published.HasPublished {
		return decimal.Zero
	}
	return dec(published.UnitPrice)
}
