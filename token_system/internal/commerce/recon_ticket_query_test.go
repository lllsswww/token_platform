package commerce

import (
	"strings"
	"testing"
)

func TestReconTicketOrder(t *testing.T) {
	cases := []struct {
		name string
		in   ReconTicketFilter
		want string
	}{
		{"no sort is the legacy order", ReconTicketFilter{}, "t.created_at DESC"},
		{"order alone changes nothing", ReconTicketFilter{Order: "asc"}, "t.created_at DESC"},
		{"known key ascending", ReconTicketFilter{Sort: "bill_no"}, "t.bill_no ASC, t.ticket_no ASC"},
		{"known key descending", ReconTicketFilter{Sort: "TENANT", Order: "DESC"}, "tn.name DESC, t.ticket_no ASC"},
		{"unknown order is ascending", ReconTicketFilter{Sort: "status", Order: "x"}, "t.status ASC, t.ticket_no ASC"},
		{"unknown key falls back", ReconTicketFilter{Sort: "detail", Order: "desc"}, "t.created_at DESC"},
		{"injection falls back", ReconTicketFilter{Sort: "status;DROP TABLE recon_ticket"}, "t.created_at DESC"},
		{"injection in order is ascending", ReconTicketFilter{Sort: "status", Order: "desc;DROP"}, "t.status ASC, t.ticket_no ASC"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := reconTicketOrder(tc.in); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReconSearchClause(t *testing.T) {
	if c, a := reconSearchClause("  "); c != "" || a != nil {
		t.Fatalf("blank q: %q %v", c, a)
	}
	c, a := reconSearchClause(" RT_1% ")
	if strings.Count(c, "?") != 3 || len(a) != 3 {
		t.Fatalf("clause %q args %v", c, a)
	}
	for _, v := range a {
		if v != "%RT!_1!%%" {
			t.Fatalf("wildcards must be escaped, got %v", a)
		}
	}
	if _, a = reconSearchClause(strings.Repeat("a", 300)); len(a[0].(string)) != 102 {
		t.Fatalf("q must be cut to 100 characters, got %d", len(a[0].(string))-2)
	}
}
