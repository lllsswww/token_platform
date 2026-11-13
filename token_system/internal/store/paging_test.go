package store

import (
	"strings"
	"testing"
)

func TestPageQueryNorm(t *testing.T) {
	cases := []struct {
		name         string
		in           PageQuery
		page, size   int
		limit, offst int
	}{
		{"zero value", PageQuery{}, 1, 20, 20, 0},
		{"page 2 of 2", PageQuery{Page: 2, PageSize: 2}, 2, 2, 2, 2},
		{"page_size 500 is clamped to 100", PageQuery{Page: 1, PageSize: 500}, 1, 100, 100, 0},
		{"negative values", PageQuery{Page: -3, PageSize: -1}, 1, 20, 20, 0},
		{"page 3 default size", PageQuery{Page: 3}, 3, 20, 20, 40},
		{"page_size exactly the cap", PageQuery{Page: 2, PageSize: 100}, 2, 100, 100, 100},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := tc.in.Norm()
			if n.Page != tc.page || n.PageSize != tc.size {
				t.Fatalf("Norm() page/size = %d/%d, want %d/%d", n.Page, n.PageSize, tc.page, tc.size)
			}
			l, o := tc.in.LimitOffset()
			if l != tc.limit || o != tc.offst {
				t.Fatalf("LimitOffset() = %d/%d, want %d/%d", l, o, tc.limit, tc.offst)
			}
		})
	}
}

func TestPageQueryNormTrimsAndBoundsSearch(t *testing.T) {
	n := PageQuery{Q: "  acme  ", Sort: " Name ", Order: " DESC "}.Norm()
	if n.Q != "acme" || n.Sort != "name" || n.Order != "desc" {
		t.Fatalf("Norm() = %+v", n)
	}
	long := strings.Repeat("中", 500)
	if got := (PageQuery{Q: long}).Norm().Q; len([]rune(got)) != maxSearchRunes {
		t.Fatalf("q length = %d runes, want %d", len([]rune(got)), maxSearchRunes)
	}
}

func TestSortSpecOrderBy(t *testing.T) {
	sp := SortSpec{
		Columns:  map[string]string{"id": "t.id", "name": "t.name"},
		Default:  "t.id DESC",
		Tiebreak: "t.id ASC",
	}
	cases := []struct {
		name string
		in   PageQuery
		want string
	}{
		{"no sort uses the full default order", PageQuery{}, "t.id DESC"},
		{"order alone does not change the default", PageQuery{Order: "asc"}, "t.id DESC"},
		{"known key ascending by default", PageQuery{Sort: "name"}, "t.name ASC, t.id ASC"},
		{"known key descending", PageQuery{Sort: "name", Order: "desc"}, "t.name DESC, t.id ASC"},
		{"key is case-insensitive", PageQuery{Sort: "NAME", Order: "DESC"}, "t.name DESC, t.id ASC"},
		{"unknown order means ascending", PageQuery{Sort: "name", Order: "sideways"}, "t.name ASC, t.id ASC"},
		{"unknown key falls back to the default", PageQuery{Sort: "password_hash", Order: "desc"}, "t.id DESC"},
		{"SQL in sort never reaches the text", PageQuery{Sort: "id; DROP TABLE tenant;--"}, "t.id DESC"},
		{"SQL in order never reaches the text", PageQuery{Sort: "id", Order: "desc; DROP TABLE tenant"}, "t.id ASC, t.id ASC"},
		{"quoted column is not a key", PageQuery{Sort: "`name`"}, "t.id DESC"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sp.OrderBy(tc.in); got != tc.want {
				t.Fatalf("OrderBy = %q, want %q", got, tc.want)
			}
		})
	}
}

// Every list's unsorted order must stay what the unpaged endpoint always used.
func TestUnsortedOrderMatchesLegacyLists(t *testing.T) {
	cases := []struct {
		name string
		spec SortSpec
		want string
	}{
		{"tenants", tenantSort, "id ASC"},
		{"users", adminUserSort, "id ASC"},
		{"channels", channelSort, "id ASC"},
		{"routes", routeSort, "r.public_model ASC, r.id ASC"},
		{"pools", poolSort, "p.id ASC"},
		{"instances", instanceSort, "i.created_at DESC, i.instance_id DESC"},
		{"tokens", tokenSort, "t.id DESC"},
	}
	for _, tc := range cases {
		if got := tc.spec.OrderBy(PageQuery{}); got != tc.want {
			t.Errorf("%s: default order %q, want %q", tc.name, got, tc.want)
		}
		if got := tc.spec.OrderBy(PageQuery{Sort: "no_such_column", Order: "desc"}); got != tc.want {
			t.Errorf("%s: unknown sort gave %q, want the default %q", tc.name, got, tc.want)
		}
	}
}

func TestSearchClause(t *testing.T) {
	if c, a := searchClause("   ", "id", "name"); c != "" || a != nil {
		t.Fatalf("blank q gave %q %v", c, a)
	}
	c, a := searchClause("ac_me%", "", "name", "email")
	if c != "(name LIKE ? ESCAPE '!' OR email LIKE ? ESCAPE '!')" {
		t.Fatalf("clause = %q", c)
	}
	if len(a) != 2 || a[0] != "%ac!_me!%%" || a[1] != "%ac!_me!%%" {
		t.Fatalf("args = %v (wildcards in q must be escaped)", a)
	}

	// a quote or the escape character in q is data, never SQL text
	c, a = searchClause("x' OR '1'='1", "", "name")
	if strings.Contains(c, "OR '1'") || a[0] != "%x' OR '1'='1%" {
		t.Fatalf("clause=%q args=%v", c, a)
	}
	_, a = searchClause("a!b", "", "name")
	if a[0] != "%a!!b%" {
		t.Fatalf("escape char not doubled: %v", a)
	}

	// digits also match the numeric id exactly; text never does
	c, a = searchClause("42", "t.id", "t.name")
	if c != "(t.name LIKE ? ESCAPE '!' OR t.id = ?)" || len(a) != 2 || a[1] != "42" {
		t.Fatalf("digits: clause=%q args=%v", c, a)
	}
	if c, _ = searchClause("42a", "t.id", "t.name"); strings.Contains(c, "t.id = ?") {
		t.Fatalf("non-numeric q must not match the id: %q", c)
	}
	if c, _ = searchClause("99999999999999999999", "t.id", "t.name"); strings.Contains(c, "t.id = ?") {
		t.Fatalf("a number too large for an id must not match it: %q", c)
	}
}

func TestWhereSQL(t *testing.T) {
	if got := whereSQL(nil); got != "" {
		t.Fatalf("empty: %q", got)
	}
	if got := whereSQL([]string{"", ""}); got != "" {
		t.Fatalf("blank clauses: %q", got)
	}
	if got := whereSQL([]string{"a = ?", "", "(b OR c)"}); got != " WHERE a = ? AND (b OR c)" {
		t.Fatalf("got %q", got)
	}
}
