package billing

import (
	"reflect"
	"strings"
	"testing"
)

func TestPriceListQueryFilters(t *testing.T) {
	cases := []struct {
		name     string
		f        PriceFilter
		wantSQL  []string
		wantArgs []any
	}{
		{"no filter", PriceFilter{}, nil, []any{}},
		{"model", PriceFilter{Model: "m"}, []string{"AND public_model = ?"}, []any{"m"}},
		{"sku", PriceFilter{SKUCode: "sku-a"}, []string{"AND sku_code = ?"}, []any{"sku-a"}},
		{"all three keep placeholder order", PriceFilter{Model: "m", SKUCode: "s", Status: "published"},
			[]string{"AND public_model = ?", "AND sku_code = ?", "AND status = ?"}, []any{"m", "s", "published"}},
	}
	for _, tc := range cases {
		q, args := priceListQuery(tc.f)
		if !reflect.DeepEqual(args, tc.wantArgs) {
			t.Errorf("%s: args = %v want %v", tc.name, args, tc.wantArgs)
		}
		if got, want := strings.Count(q, "?"), len(tc.wantArgs); got != want {
			t.Errorf("%s: %d placeholders for %d args", tc.name, got, want)
		}
		for _, frag := range tc.wantSQL {
			if !strings.Contains(q, frag) {
				t.Errorf("%s: query lacks %q: %s", tc.name, frag, q)
			}
		}
		if !strings.HasSuffix(strings.TrimSpace(q), "ORDER BY public_model ASC, version DESC") {
			t.Errorf("%s: ordering changed: %s", tc.name, q)
		}
	}
}
