package catalog

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

var psNow = time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)

func pv(status string, offset time.Duration) PriceVersion {
	return PriceVersion{Status: status, EffectiveFrom: psNow.Add(offset), HasFrom: true}
}

func pvTo(status string, from, to time.Duration) PriceVersion {
	v := pv(status, from)
	v.HasTo, v.EffectiveTo = true, psNow.Add(to)
	return v
}

func TestClassifyPriceStatus(t *testing.T) {
	cases := []struct {
		name string
		in   []PriceVersion
		want string
	}{
		{"no versions", nil, PriceStatusUnpublished},
		{"published and already in force", []PriceVersion{pv("published", -time.Hour)}, PriceStatusPublished},
		{"in force exactly now", []PriceVersion{pv("published", 0)}, PriceStatusPublished},
		// effective_from boundary: one second in the future is not in force yet
		{"effective_from not reached", []PriceVersion{pv("published", time.Second)}, PriceStatusScheduled},
		{"retired only", []PriceVersion{pv("retired", -time.Hour)}, PriceStatusExpired},
		{"several retired", []PriceVersion{pv("retired", -48 * time.Hour), pv("retired", -24 * time.Hour)}, PriceStatusExpired},
		{"in force wins over retired history", []PriceVersion{pv("retired", -48 * time.Hour), pv("published", -time.Hour)}, PriceStatusPublished},
		{"in force wins over a later scheduled one", []PriceVersion{pv("published", -time.Hour), pv("published", 24 * time.Hour)}, PriceStatusPublished},
		{"scheduled wins over retired", []PriceVersion{pv("retired", -time.Hour), pv("published", time.Hour)}, PriceStatusScheduled},
		// effective_to boundary: exclusive, so the instant it is reached the price is expired
		{"effective_to ahead", []PriceVersion{pvTo("published", -time.Hour, time.Hour)}, PriceStatusPublished},
		{"effective_to is now", []PriceVersion{pvTo("published", -time.Hour, 0)}, PriceStatusExpired},
		{"effective_to passed", []PriceVersion{pvTo("published", -2 * time.Hour, -time.Second)}, PriceStatusExpired},
		{"ended promo, base still in force", []PriceVersion{pv("published", -48 * time.Hour), pvTo("published", -time.Hour, -time.Minute)}, PriceStatusPublished},
		{"ended promo with a later scheduled one", []PriceVersion{pvTo("published", -time.Hour, -time.Minute), pv("published", time.Hour)}, PriceStatusScheduled},
		{"published without effective_from is not in force", []PriceVersion{{Status: "published"}}, PriceStatusUnpublished},
		{"unknown status is ignored", []PriceVersion{{Status: "draft", EffectiveFrom: psNow.Add(-time.Hour), HasFrom: true}}, PriceStatusUnpublished},
	}
	for _, tc := range cases {
		if got := ClassifyPriceStatus(tc.in, psNow); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

// All four values are reachable and have distinct labels (the UI filters on them).
func TestPriceStatusLabelsDistinct(t *testing.T) {
	seen := map[string]string{}
	for _, st := range []string{PriceStatusPublished, PriceStatusScheduled, PriceStatusExpired, PriceStatusUnpublished} {
		l := PriceStatusLabel(st)
		if l == "" {
			t.Fatalf("%s has no label", st)
		}
		if prev, dup := seen[l]; dup {
			t.Fatalf("%s and %s share label %q", prev, st, l)
		}
		seen[l] = st
	}
}

type fakePrices struct {
	byCode map[string][]PriceVersion
	err    error
	asked  []string
}

func (f *fakePrices) SKUPriceVersions(_ context.Context, code string) (map[string][]PriceVersion, error) {
	f.asked = append(f.asked, code)
	if f.err != nil {
		return nil, f.err
	}
	if code == "" {
		return f.byCode, nil
	}
	return map[string][]PriceVersion{code: f.byCode[code]}, nil
}

func gateSvc(f *fakePrices) *Service {
	return &Service{Prices: f, Now: func() time.Time { return psNow }}
}

func subSKU(code, status string) SKU {
	return SKU{SKUCode: code, ResourceType: TypeStorage, BillingMode: BillSubscription, Status: status}
}

func TestRequirePriceForOnSale(t *testing.T) {
	published := map[string][]PriceVersion{"sku-a": {pv("published", -time.Hour)}}
	cases := []struct {
		name      string
		versions  map[string][]PriceVersion
		sku       SKU
		priceCode string
		wasOnSale bool
		wantErr   bool
		wantInMsg string
	}{
		{"subscription without price is rejected", nil, subSKU("sku-a", StatusOnSale), "sku-a", false, true, "未发布"},
		{"price in force passes", published, subSKU("sku-a", StatusOnSale), "sku-a", false, false, ""},
		{"scheduled price is rejected", map[string][]PriceVersion{"sku-a": {pv("published", time.Hour)}}, subSKU("sku-a", StatusOnSale), "sku-a", false, true, "即将生效"},
		{"retired price is rejected", map[string][]PriceVersion{"sku-a": {pv("retired", -time.Hour)}}, subSKU("sku-a", StatusOnSale), "sku-a", false, true, "已过期"},
		{"off_sale never needs a price", nil, subSKU("sku-a", StatusOffSale), "sku-a", false, false, ""},
		{"already on sale is not re-checked", nil, subSKU("sku-a", StatusOnSale), "sku-a", true, false, ""},
		{"metered compute needs no price here", nil, SKU{SKUCode: "g", ResourceType: TypeCompute, BillingMode: BillMetered, Status: StatusOnSale}, "g", false, false, ""},
		{"lookup uses the code the price is stored under", published, subSKU("sku-renamed", StatusOnSale), "sku-a", false, false, ""},
		{"a different SKU's price does not count", published, subSKU("sku-b", StatusOnSale), "sku-b", false, true, "未发布"},
	}
	for _, tc := range cases {
		err := gateSvc(&fakePrices{byCode: tc.versions}).requirePriceForOnSale(context.Background(), tc.sku, tc.priceCode, tc.wasOnSale)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err=%v wantErr=%v", tc.name, err, tc.wantErr)
			continue
		}
		if !tc.wantErr {
			continue
		}
		if !errors.Is(err, ErrPriceMissing) {
			t.Errorf("%s: not ErrPriceMissing: %v", tc.name, err)
		}
		if !strings.Contains(err.Error(), tc.wantInMsg) {
			t.Errorf("%s: message %q lacks %q", tc.name, err.Error(), tc.wantInMsg)
		}
		if status, code, _ := MapError(err); status != http.StatusBadRequest || code != "SKU_PRICE_MISSING" {
			t.Errorf("%s: MapError = %d %s", tc.name, status, code)
		}
	}
}

func TestRequirePriceForOnSalePropagatesLookupFailure(t *testing.T) {
	boom := errors.New("db down")
	err := gateSvc(&fakePrices{err: boom}).requirePriceForOnSale(context.Background(), subSKU("sku-a", StatusOnSale), "sku-a", false)
	if !errors.Is(err, boom) {
		t.Fatalf("lookup failure must surface, got %v", err)
	}
	if errors.Is(err, ErrPriceMissing) {
		t.Fatal("a lookup failure must not look like a missing price")
	}
	// but no lookup happens at all when the gate does not apply
	f := &fakePrices{err: boom}
	if err := gateSvc(f).requirePriceForOnSale(context.Background(), subSKU("sku-a", StatusOffSale), "sku-a", false); err != nil || len(f.asked) != 0 {
		t.Fatalf("off_sale must not query prices: err=%v asked=%v", err, f.asked)
	}
}

func TestPriceStatusOf(t *testing.T) {
	f := &fakePrices{byCode: map[string][]PriceVersion{"sku-a": {pv("published", -time.Hour)}}}
	s := gateSvc(f)
	if got, err := s.priceStatusOf(context.Background(), " sku-a "); err != nil || got != PriceStatusPublished {
		t.Fatalf("got %q %v", got, err)
	}
	if got, _ := s.priceStatusOf(context.Background(), "sku-none"); got != PriceStatusUnpublished {
		t.Fatalf("unknown sku = %q", got)
	}
}

func TestSKUDTOCarriesPriceStatus(t *testing.T) {
	dto := SKU{SKUCode: "x", PriceStatus: PriceStatusScheduled}.ToDTO()
	if dto.PriceStatus != "scheduled" {
		t.Fatalf("dto.PriceStatus = %q", dto.PriceStatus)
	}
}

func TestFindPricelessOnSale(t *testing.T) {
	sku := func(code string, mut func(*SKU)) SKU {
		s := SKU{SKUCode: code, Name: "N-" + code, ResourceType: TypeStorage, BillingMode: BillSubscription, Status: StatusOnSale}
		if mut != nil {
			mut(&s)
		}
		return s
	}
	versions := map[string][]PriceVersion{
		"priced":    {pv("published", -time.Hour)},
		"scheduled": {pv("published", time.Hour)},
		"retired":   {pv("retired", -time.Hour)},
		"ended":     {pvTo("published", -2*time.Hour, -time.Minute)},
		"promo":     {pv("published", -48*time.Hour), pvTo("published", -time.Hour, -time.Minute)},
	}
	skus := []SKU{
		sku("priced", nil),
		sku("scheduled", nil),
		sku("retired", nil),
		sku("ended", nil),
		sku("promo", nil), // the base price is still in force
		sku("never", nil), // no version at all
		sku("off", func(s *SKU) { s.Status = StatusOffSale }),
		sku("metered", func(s *SKU) { s.BillingMode = BillMetered }),
		sku("token", func(s *SKU) { s.ResourceType = TypeToken }),
		sku("future-window", func(s *SKU) { s.HasFrom, s.EffectiveFrom = true, psNow.Add(time.Hour) }),
		sku("closed-window", func(s *SKU) { s.HasTo, s.EffectiveTo = true, psNow }), // to is exclusive
		sku("open-window", func(s *SKU) { s.HasTo, s.EffectiveTo = true, psNow.Add(time.Second) }),
	}
	got := FindPricelessOnSale(skus, versions, psNow)
	var codes []string
	status := map[string]string{}
	for _, g := range got {
		codes = append(codes, g.SKUCode)
		status[g.SKUCode] = g.PriceStatus
		if g.Name != "N-"+g.SKUCode {
			t.Errorf("%s: name %q", g.SKUCode, g.Name)
		}
	}
	want := "scheduled,retired,ended,never,open-window"
	if strings.Join(codes, ",") != want {
		t.Fatalf("got %v, want %s", codes, want)
	}
	for code, st := range map[string]string{"scheduled": PriceStatusScheduled, "retired": PriceStatusExpired, "ended": PriceStatusExpired, "never": PriceStatusUnpublished} {
		if status[code] != st {
			t.Errorf("%s: status %q, want %q", code, status[code], st)
		}
	}
	if got := FindPricelessOnSale(nil, versions, psNow); got == nil || len(got) != 0 {
		t.Fatalf("no SKUs must give an empty non-nil list, got %#v", got)
	}
}

// PricelessOnSale must agree with the listing gate: a SKU it reports is one the
// gate would refuse to put on sale today, and a SKU it skips would pass.
func TestPricelessOnSaleMatchesTheListingGate(t *testing.T) {
	svc := gateSvc(&fakePrices{byCode: map[string][]PriceVersion{
		"ok":  {pv("published", -time.Hour)},
		"old": {pv("retired", -time.Hour)},
	}})
	versions, _ := svc.priceSource().SKUPriceVersions(context.Background(), "")
	for _, code := range []string{"ok", "old", "none"} {
		sku := subSKU(code, StatusOnSale)
		reported := len(FindPricelessOnSale([]SKU{sku}, versions, psNow)) == 1
		gateErr := svc.requirePriceForOnSale(context.Background(), sku, code, false)
		if reported != (gateErr != nil) {
			t.Errorf("%s: alert says priceless=%v, gate error=%v", code, reported, gateErr)
		}
	}
}
