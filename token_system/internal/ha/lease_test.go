package ha

import "testing"

func TestLeaseHoldWithoutRedisRuns(t *testing.T) {
	l := Lease{Name: "sweeper", TTL: 0}
	if !l.Hold(nil) {
		t.Fatal("nil redis must not block a single-process job")
	}
}
