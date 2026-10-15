package store

import "testing"

func TestMatchExactIPAndCIDR(t *testing.T) {
	cidrs := []string{"203.0.113.10/32", "10.0.0.0/8", "2001:db8::1/128"}
	cases := []struct {
		ip   string
		want bool
	}{
		{"203.0.113.10", true},
		{"203.0.113.11", false},
		{"10.1.2.3", true},
		{"11.0.0.1", false},
		{"2001:db8::1", true},
		{"2001:db8::2", false},
		{"", false},
		{"not-an-ip", false},
	}
	for _, tc := range cases {
		if got := MatchCIDRs(tc.ip, cidrs); got != tc.want {
			t.Fatalf("MatchCIDRs(%q)=%v want %v", tc.ip, got, tc.want)
		}
	}
	// Exact IP without slash still matches via parser used when normalizing on write;
	// Match also accepts bare IPs in the cidr list.
	if !MatchCIDRs("192.0.2.1", []string{"192.0.2.1"}) {
		t.Fatal("exact bare IP should match")
	}
	if MatchCIDRs("192.0.2.2", []string{"192.0.2.1"}) {
		t.Fatal("non-matching bare IP")
	}
}
