package observe

import "testing"

func TestKeepAlertSince(t *testing.T) {
	first := `{"id":"quota:tenant:1:80","since":"2026-12-04T01:02:03Z","title":"old"}`
	if got := keepAlertSince(first, "2026-12-04T09:00:00Z"); got != "2026-12-04T01:02:03Z" {
		t.Fatalf("since = %s", got)
	}
	if got := keepAlertSince("", "2026-12-04T09:00:00Z"); got != "2026-12-04T09:00:00Z" {
		t.Fatalf("empty existing uses the new since: %s", got)
	}
	if got := keepAlertSince("{", "2026-12-04T09:00:00Z"); got != "2026-12-04T09:00:00Z" {
		t.Fatalf("bad json uses the new since: %s", got)
	}
}
