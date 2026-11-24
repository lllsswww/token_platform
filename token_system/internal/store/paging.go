package store

import (
	"strings"
	"time"
	"unicode/utf8"
)

// Paging defaults shared by the console list endpoints (batch 3A). The caps
// match the audit list, which was the first paged endpoint.
const (
	DefaultPageSize = 20
	MaxPageSize     = 100
	maxSearchRunes  = 100
)

// PageQuery is the normalized paging, search and sorting request of a list.
// Sort is only a key: it is looked up in a per-list whitelist (SortSpec), so
// a caller-supplied string never reaches the SQL text.
type PageQuery struct {
	Page     int
	PageSize int
	Q        string
	Sort     string
	Order    string
	// From (inclusive) and To (exclusive) bound created_at on the lists that
	// support a creation-time window (the CSV export uses it); zero = no bound.
	From time.Time
	To   time.Time
	// OmitClosed, on the tenant list only, keeps active and grace_period.
	// Suspended, disabled, retention and archived rows stay out: on the
	// customer page, 停用 is deletion.
	OmitClosed bool
}

// Norm returns the query with every field in its valid range: page >= 1,
// 1 <= page_size <= MaxPageSize (default DefaultPageSize), q trimmed and
// bounded, sort/order lower-cased.
func (p PageQuery) Norm() PageQuery {
	if p.Page < 1 {
		p.Page = 1
	}
	if p.PageSize < 1 {
		p.PageSize = DefaultPageSize
	}
	if p.PageSize > MaxPageSize {
		p.PageSize = MaxPageSize
	}
	p.Q = strings.TrimSpace(p.Q)
	if utf8.RuneCountInString(p.Q) > maxSearchRunes {
		p.Q = string([]rune(p.Q)[:maxSearchRunes])
	}
	p.Sort = strings.ToLower(strings.TrimSpace(p.Sort))
	p.Order = strings.ToLower(strings.TrimSpace(p.Order))
	return p
}

// LimitOffset returns the SQL LIMIT and OFFSET of the normalized query.
func (p PageQuery) LimitOffset() (int, int) {
	p = p.Norm()
	return p.PageSize, (p.Page - 1) * p.PageSize
}

// SortSpec is the sort whitelist of one list. Columns maps a public sort key
// to a SQL expression that is a compile-time constant of the store; Default is
// the complete ORDER BY of the unsorted list (it must equal the order the
// unpaged endpoint always used); Tiebreak keeps a requested sort stable.
type SortSpec struct {
	Columns  map[string]string
	Default  string
	Tiebreak string
}

// OrderBy returns the ORDER BY expression (without the keywords). An unknown
// or empty sort key falls back to Default, whatever order was asked for. For a
// known key, order "desc" sorts descending and anything else ascending.
func (sp SortSpec) OrderBy(p PageQuery) string {
	p = p.Norm()
	col, ok := sp.Columns[p.Sort]
	if !ok {
		return sp.Default
	}
	dir := "ASC"
	if p.Order == "desc" {
		dir = "DESC"
	}
	out := col + " " + dir
	if sp.Tiebreak != "" {
		out += ", " + sp.Tiebreak
	}
	return out
}

// likeEscape escapes LIKE wildcards with '!' (pair with ESCAPE '!').
func likeEscape(s string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s)
}

// searchClause builds "(c1 LIKE ? ESCAPE '!' OR c2 LIKE ? ...)" for a
// substring search over the given columns. idCol, if not empty, also matches
// an all-digit q exactly against that numeric id column. It returns an empty
// clause for an empty q. The columns are constants of the caller; q is only
// ever a bound argument.
func searchClause(q string, idCol string, cols ...string) (string, []any) {
	q = strings.TrimSpace(q)
	if q == "" || len(cols) == 0 {
		return "", nil
	}
	pat := "%" + likeEscape(q) + "%"
	parts := make([]string, 0, len(cols)+1)
	args := make([]any, 0, len(cols)+1)
	for _, c := range cols {
		parts = append(parts, c+" LIKE ? ESCAPE '!'")
		args = append(args, pat)
	}
	if idCol != "" && allDigits(q) {
		parts = append(parts, idCol+" = ?")
		args = append(args, q)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

func allDigits(s string) bool {
	if s == "" || len(s) > 18 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// whereSQL joins non-empty clauses with AND and returns "" when there are none.
func whereSQL(clauses []string) string {
	live := clauses[:0:0]
	for _, c := range clauses {
		if c != "" {
			live = append(live, c)
		}
	}
	if len(live) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(live, " AND ")
}
