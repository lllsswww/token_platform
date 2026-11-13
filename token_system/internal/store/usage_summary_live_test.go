//go:build live

package store

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"token_system/internal/testdb"
)

type sumFixture struct {
	at                 time.Time
	tenant, token      int64
	model              string
	status             int
	incomplete         bool
	prompt, completion int64
}

func (f sumFixture) billable() bool {
	return f.status >= 200 && f.status < 400 && !f.incomplete
}

// seedSummaryFixture inserts 360 usage events (far more than the 100 rows the
// old dashboard fetched) over 30 days, three tenants, four models, with some
// failed and incomplete rows that must not be counted.
func seedSummaryFixture(t *testing.T, st *Store, base time.Time) []sumFixture {
	t.Helper()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := st.DB.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for id, name := range map[int64]string{1: "Acme", 2: "Beta", 3: "Gamma"} {
		exec(`INSERT INTO tenant (id, name) VALUES (?, ?)`, id, name)
	}
	// Tokens 1 and 2 belong to tenant 1 but to different members; 3 and 4 to tenants 2 and 3.
	exec(`INSERT INTO token (id, tenant_id, user_id, name, token_hash, token_prefix) VALUES
		(1, 1, 5, 'k1', REPEAT('a', 64), 'p1'),
		(2, 1, 6, 'k2', REPEAT('b', 64), 'p2'),
		(3, 2, NULL, 'k3', REPEAT('c', 64), 'p3'),
		(4, 3, NULL, 'k4', REPEAT('d', 64), 'p4')`)

	models := []string{"m-alpha", "m-beta", "m-gamma", "m-delta"}
	var out []sumFixture
	for i := 0; i < 360; i++ {
		f := sumFixture{
			at:         base.Add(-time.Duration(i) * 2 * time.Hour),
			tenant:     int64(1 + i%3),
			model:      models[i%4],
			status:     200,
			prompt:     int64(i%7 + 1),
			completion: int64(i%5 + 1),
		}
		switch f.tenant {
		case 1:
			f.token = int64(1 + (i/3)%2) // alternate between the two members
		case 2:
			f.token = 3
		default:
			f.token = 4
		}
		switch {
		case i%10 == 0:
			f.status = 500
		case i%17 == 0:
			f.incomplete = true
		case i%23 == 0:
			f.status = 302 // a redirect is still billable
		}
		out = append(out, f)
		inc := 0
		if f.incomplete {
			inc = 1
		}
		exec(`INSERT INTO usage_event (request_id, tenant_id, token_id, model, prompt_tokens, completion_tokens, total_tokens,
			status_code, usage_incomplete, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			fmt.Sprintf("sum-%04d", i), f.tenant, f.token, f.model, f.prompt, f.completion, f.prompt+f.completion,
			f.status, inc, f.at)
	}
	return out
}

type sumTotals struct{ n, prompt, completion, total int64 }

func tally(rows []sumFixture, keep func(sumFixture) bool) sumTotals {
	var t sumTotals
	for _, r := range rows {
		if keep(r) {
			t.n++
			t.prompt += r.prompt
			t.completion += r.completion
			t.total += r.prompt + r.completion
		}
	}
	return t
}

func TestUsageSummaryLive(t *testing.T) {
	st, err := Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC().Truncate(time.Hour)
	all := seedSummaryFixture(t, st, base)
	from, to := base.Add(-30*24*time.Hour), base.Add(time.Minute)
	inWindow := func(f sumFixture) bool { return !f.at.Before(from) && !f.at.After(to) }
	billable := func(f sumFixture) bool { return f.billable() && inWindow(f) }

	want := tally(all, billable)
	if want.n <= 100 {
		t.Fatalf("fixture too small to prove the point: %d billable rows", want.n)
	}

	t.Run("totals equal the full detail sum, beyond the old 100-row cap", func(t *testing.T) {
		_, got, err := st.UsageSummary(UsageSummaryQuery{Group: UsageGroupModel, From: from, To: to})
		if err != nil {
			t.Fatal(err)
		}
		if got.Requests != want.n || got.PromptTokens != want.prompt || got.CompletionTokens != want.completion || got.TotalTokens != want.total {
			t.Fatalf("summary %+v, fixture %+v", got, want)
		}
		// The same window through the detail endpoint, page by page.
		var n, tokens int64
		for page := 1; ; page++ {
			rows, total, err := st.ListUsageEvents(UsageQuery{From: from, To: to, SuccessOnly: true, Page: page, PageSize: 100})
			if err != nil {
				t.Fatal(err)
			}
			if page == 1 && total != want.n {
				t.Fatalf("detail total %d, fixture %d", total, want.n)
			}
			for _, r := range rows {
				n++
				tokens += r.TotalTokens
			}
			if len(rows) < 100 {
				break
			}
		}
		if n != got.Requests || tokens != got.TotalTokens {
			t.Fatalf("detail rows %d / %d tokens, summary %d / %d", n, tokens, got.Requests, got.TotalTokens)
		}
	})

	t.Run("day buckets add up to the totals and match the fixture", func(t *testing.T) {
		const offset = 480
		rows, totals, err := st.UsageSummary(UsageSummaryQuery{Group: UsageGroupDay, From: from, To: to, TZOffsetMin: offset})
		if err != nil {
			t.Fatal(err)
		}
		exp := map[string]int64{}
		for _, f := range all {
			if billable(f) {
				exp[f.at.Add(offset*time.Minute).Format("2006-01-02")]++
			}
		}
		var sum int64
		for _, r := range rows {
			sum += r.Requests
			if exp[r.Key] != r.Requests {
				t.Errorf("day %s: %d, fixture %d", r.Key, r.Requests, exp[r.Key])
			}
		}
		if sum != totals.Requests || len(rows) != len(exp) {
			t.Fatalf("sum %d / %d buckets, totals %d / fixture %d buckets", sum, len(rows), totals.Requests, len(exp))
		}
		if !sort.SliceIsSorted(rows, func(i, j int) bool { return rows[i].Key < rows[j].Key }) {
			t.Fatal("buckets are not ordered")
		}
	})

	t.Run("hour buckets", func(t *testing.T) {
		rows, totals, err := st.UsageSummary(UsageSummaryQuery{Group: UsageGroupHour, From: from, To: to})
		if err != nil {
			t.Fatal(err)
		}
		var sum int64
		for _, r := range rows {
			sum += r.Requests
			if len(r.Key) != len("2026-01-02T15") {
				t.Fatalf("hour key %q", r.Key)
			}
		}
		if sum != totals.Requests {
			t.Fatalf("hours add up to %d, totals %d", sum, totals.Requests)
		}
	})

	t.Run("model ranking is by tokens and bounded by limit", func(t *testing.T) {
		rows, totals, err := st.UsageSummary(UsageSummaryQuery{Group: UsageGroupModel, From: from, To: to, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 {
			t.Fatalf("limit 2 returned %d rows", len(rows))
		}
		byModel := map[string]int64{}
		for _, f := range all {
			if billable(f) {
				byModel[f.model] += f.prompt + f.completion
			}
		}
		type kv struct {
			k string
			v int64
		}
		var order []kv
		for k, v := range byModel {
			order = append(order, kv{k, v})
		}
		sort.Slice(order, func(i, j int) bool {
			if order[i].v != order[j].v {
				return order[i].v > order[j].v
			}
			return order[i].k < order[j].k
		})
		for i := range rows {
			if rows[i].Key != order[i].k || rows[i].TotalTokens != order[i].v {
				t.Fatalf("rank %d: %+v, fixture %+v", i, rows[i], order[i])
			}
		}
		if rows[0].TotalTokens+rows[1].TotalTokens >= totals.TotalTokens {
			t.Fatal("top 2 must leave a remainder with 4 models")
		}
	})

	t.Run("tenant ranking carries the tenant name", func(t *testing.T) {
		rows, _, err := st.UsageSummary(UsageSummaryQuery{Group: UsageGroupTenant, From: from, To: to})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 3 {
			t.Fatalf("%d tenants", len(rows))
		}
		names := map[int64]string{1: "Acme", 2: "Beta", 3: "Gamma"}
		for _, r := range rows {
			if r.TenantName != names[r.TenantID] || r.Key != fmt.Sprint(r.TenantID) {
				t.Fatalf("row %+v", r)
			}
			exp := tally(all, func(f sumFixture) bool { return billable(f) && f.tenant == r.TenantID })
			if r.Requests != exp.n || r.TotalTokens != exp.total {
				t.Fatalf("tenant %d: %+v, fixture %+v", r.TenantID, r, exp)
			}
		}
		if !sort.SliceIsSorted(rows, func(i, j int) bool { return rows[i].TotalTokens >= rows[j].TotalTokens }) {
			t.Fatal("tenants are not ordered by tokens")
		}
	})

	t.Run("a tenant filter and a member filter see only their rows", func(t *testing.T) {
		_, got, err := st.UsageSummary(UsageSummaryQuery{Group: UsageGroupDay, TenantID: 2, From: from, To: to})
		if err != nil {
			t.Fatal(err)
		}
		exp := tally(all, func(f sumFixture) bool { return billable(f) && f.tenant == 2 })
		if got.Requests != exp.n || got.TotalTokens != exp.total {
			t.Fatalf("tenant 2: %+v, fixture %+v", got, exp)
		}
		_, got, err = st.UsageSummary(UsageSummaryQuery{Group: UsageGroupModel, TenantID: 1, OwnerUserID: 5, From: from, To: to})
		if err != nil {
			t.Fatal(err)
		}
		exp = tally(all, func(f sumFixture) bool { return billable(f) && f.token == 1 })
		if got.Requests != exp.n || got.TotalTokens != exp.total || exp.n == 0 {
			t.Fatalf("member 5: %+v, fixture %+v", got, exp)
		}
		rows, _, err := st.UsageSummary(UsageSummaryQuery{Group: UsageGroupTenant, OwnerUserID: 5, From: from, To: to})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].TenantID != 1 {
			t.Fatalf("member 5 sees %+v", rows)
		}
	})

	t.Run("a window with no rows is zeros, not an error", func(t *testing.T) {
		rows, got, err := st.UsageSummary(UsageSummaryQuery{Group: UsageGroupDay, From: base.Add(48 * time.Hour), To: base.Add(72 * time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 0 || got.Requests != 0 || got.TotalTokens != 0 {
			t.Fatalf("rows %v totals %+v", rows, got)
		}
	})

	t.Run("an unknown group is refused before touching the database", func(t *testing.T) {
		if _, _, err := st.UsageSummary(UsageSummaryQuery{Group: "week"}); err == nil {
			t.Fatal("unknown group accepted")
		}
	})

	t.Run("EXPLAIN uses an index on created_at", func(t *testing.T) {
		// Use a 7-day window like the dashboard's default.
		q := UsageSummaryQuery{Group: UsageGroupDay, From: base.Add(-7 * 24 * time.Hour), To: base.Add(time.Minute), TZOffsetMin: 480}
		totalsSQL, totalsArgs, groupSQL, groupArgs, err := usageSummarySQL(q, st.clockShiftMin(q.To))
		if err != nil {
			t.Fatal(err)
		}
		for name, c := range map[string]struct {
			sql  string
			args []any
		}{"totals": {totalsSQL, totalsArgs}, "day": {groupSQL, groupArgs}} {
			plan := explain(t, st, c.sql, c.args)
			t.Logf("EXPLAIN %s:\n%s", name, plan)
			if !strings.Contains(plan, "idx_usage_event_") {
				t.Fatalf("%s query does not use a usage_event index:\n%s", name, plan)
			}
		}
	})
}

func explain(t *testing.T, st *Store, query string, args []any) string {
	t.Helper()
	rows, err := st.DB.Query("EXPLAIN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var b strings.Builder
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for i, c := range cols {
			switch v := vals[i].(type) {
			case nil:
				fmt.Fprintf(&b, "%s=NULL ", c)
			case []byte:
				fmt.Fprintf(&b, "%s=%s ", c, v)
			default:
				fmt.Fprintf(&b, "%s=%v ", c, v)
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}
