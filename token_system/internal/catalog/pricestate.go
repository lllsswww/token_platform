package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// SKU price status, shown in the shelf list and used to gate listing a
// subscription SKU. It is derived from the platform-level (tenant_id IS NULL)
// versions in price_plan; nothing is stored.
//
//	published   a published version whose effective_from has passed
//	scheduled   no version is in force yet, but one is published for later
//	expired     had versions, but every one has been retired (taken offline)
//	unpublished no published or retired version at all (none, or drafts only)
//
// "expired" covers both ways a price stops: it was retired, or its
// price_plan.effective_to has passed. The SKU's own sale window
// (resource_sku.effective_*) is a separate thing and is not part of the price
// status.
const (
	PriceStatusPublished   = "published"
	PriceStatusScheduled   = "scheduled"
	PriceStatusExpired     = "expired"
	PriceStatusUnpublished = "unpublished"
)

// PriceVersion is one platform-level price_plan row for a SKU.
type PriceVersion struct {
	Status        string
	EffectiveFrom time.Time
	HasFrom       bool
	EffectiveTo   time.Time
	HasTo         bool
}

// PriceVersionSource reads price versions grouped by SKU code. An empty
// skuCode returns every SKU. *Store implements it; tests can inject a fake.
type PriceVersionSource interface {
	SKUPriceVersions(ctx context.Context, skuCode string) (map[string][]PriceVersion, error)
}

// ClassifyPriceStatus applies the rules above. The "published" test is the same
// one CurrentSKUPrices uses (published, effective_from set and not in the
// future, effective_to unset or still ahead), so the status always agrees with
// the price a customer is charged.
func ClassifyPriceStatus(versions []PriceVersion, now time.Time) string {
	scheduled, retired := false, false
	for _, v := range versions {
		switch v.Status {
		case "published":
			if !v.HasFrom {
				continue
			}
			if v.HasTo && !v.EffectiveTo.After(now) {
				retired = true // its window has closed
				continue
			}
			if v.EffectiveFrom.After(now) {
				scheduled = true
				continue
			}
			return PriceStatusPublished
		case "retired":
			retired = true
		}
	}
	switch {
	case scheduled:
		return PriceStatusScheduled
	case retired:
		return PriceStatusExpired
	default:
		return PriceStatusUnpublished
	}
}

// PriceStatusLabel is the Chinese label used in error messages.
func PriceStatusLabel(status string) string {
	switch status {
	case PriceStatusPublished:
		return "已发布"
	case PriceStatusScheduled:
		return "即将生效"
	case PriceStatusExpired:
		return "已过期"
	default:
		return "未发布"
	}
}

// SKUPriceVersions implements PriceVersionSource.
func (s *Store) SKUPriceVersions(ctx context.Context, skuCode string) (map[string][]PriceVersion, error) {
	q := `
		SELECT sku_code, status, effective_from, effective_to
		FROM price_plan
		WHERE sku_code IS NOT NULL AND sku_code <> '' AND tenant_id IS NULL
		  AND status IN ('published', 'retired')`
	args := []any{}
	if code := strings.TrimSpace(skuCode); code != "" {
		q += ` AND sku_code = ?`
		args = append(args, code)
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]PriceVersion{}
	for rows.Next() {
		var code, status string
		var from, to sql.NullTime
		if err := rows.Scan(&code, &status, &from, &to); err != nil {
			return nil, err
		}
		out[code] = append(out[code], PriceVersion{
			Status: status, EffectiveFrom: from.Time, HasFrom: from.Valid,
			EffectiveTo: to.Time, HasTo: to.Valid,
		})
	}
	return out, rows.Err()
}

func (s *Service) priceSource() PriceVersionSource {
	if s.Prices != nil {
		return s.Prices
	}
	return s.Store
}

// priceStatusOf returns the status of one SKU code.
func (s *Service) priceStatusOf(ctx context.Context, skuCode string) (string, error) {
	skuCode = strings.TrimSpace(skuCode)
	m, err := s.priceSource().SKUPriceVersions(ctx, skuCode)
	if err != nil {
		return "", err
	}
	return ClassifyPriceStatus(m[skuCode], s.now()), nil
}

// requirePriceForOnSale rejects putting a subscription SKU on sale while it has
// no price in force. It only checks the moment a SKU goes on sale (created as
// on_sale, or off_sale -> on_sale); saving an already-listed SKU is never
// blocked, so an old listing whose price was retired can still be edited.
// priceCode is the code the price rows are stored under right now.
func (s *Service) requirePriceForOnSale(ctx context.Context, sku SKU, priceCode string, wasOnSale bool) error {
	if sku.Status != StatusOnSale || wasOnSale || sku.BillingMode != BillSubscription {
		return nil
	}
	status, err := s.priceStatusOf(ctx, priceCode)
	if err != nil {
		return err
	}
	if status == PriceStatusPublished {
		return nil
	}
	return fmt.Errorf("%w: 包月商品「%s」需要先发布价格才能上架（当前价格状态：%s）。%s",
		ErrPriceMissing, sku.SKUCode, PriceStatusLabel(status), priceMissingHint(status))
}

func priceMissingHint(status string) string {
	switch status {
	case PriceStatusScheduled:
		return "价格还没到生效时间，到点后再上架，或先下线再发布一个立即生效的版本。"
	case PriceStatusExpired:
		return "价格版本都已下线或已过有效期，请恢复一个版本或发布新版本。"
	default:
		return "请先保存为下架，在「定价」里建价格草稿并发布，再上架。"
	}
}

// PricelessSKU is a subscription SKU that is on sale without a price in force,
// so a customer cannot be charged for it.
type PricelessSKU struct {
	SKUCode     string `json:"sku_code"`
	Name        string `json:"name"`
	PriceStatus string `json:"price_status"`
}

// FindPricelessOnSale picks, from skus, the on-sale subscription SKUs whose
// price status is not "published". Token SKUs are priced by model and skipped,
// as are SKUs whose own sale window (effective_from/to) excludes now: they are
// not sold at the moment, so a missing price hurts nobody yet. This is the
// same set the listing gate (requirePriceForOnSale) would refuse today.
func FindPricelessOnSale(skus []SKU, versions map[string][]PriceVersion, now time.Time) []PricelessSKU {
	out := []PricelessSKU{}
	for _, sku := range skus {
		if sku.Status != StatusOnSale || sku.BillingMode != BillSubscription || sku.ResourceType == TypeToken {
			continue
		}
		if sku.HasFrom && now.Before(sku.EffectiveFrom) {
			continue
		}
		if sku.HasTo && !now.Before(sku.EffectiveTo) {
			continue
		}
		status := ClassifyPriceStatus(versions[sku.SKUCode], now)
		if status == PriceStatusPublished {
			continue
		}
		out = append(out, PricelessSKU{SKUCode: sku.SKUCode, Name: sku.Name, PriceStatus: status})
	}
	return out
}

// PricelessOnSale lists on-sale subscription SKUs that have no price in force.
// It reads only resource_sku and price_plan (no inventory, no references), so
// it is cheap enough for the alert evaluator.
func (s *Service) PricelessOnSale(ctx context.Context) ([]PricelessSKU, error) {
	skus, err := s.Store.ListSKUs(ctx, "", StatusOnSale)
	if err != nil {
		return nil, err
	}
	versions, err := s.priceSource().SKUPriceVersions(ctx, "")
	if err != nil {
		return nil, err
	}
	return FindPricelessOnSale(skus, versions, s.now()), nil
}
