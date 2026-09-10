package routepicker

import (
	"context"
	"testing"

	"token_system/internal/snapshot"
)

func TestFirstEnabledTakesListHead(t *testing.T) {
	snap := &snapshot.Snapshot{
		Routes: map[string][]snapshot.RouteTarget{
			"m": {
				{ChannelID: 1, UpstreamModel: "a"},
				{ChannelID: 2, UpstreamModel: "b"},
			},
		},
	}
	got, err := FirstEnabled{}.Pick(context.Background(), snap, "m")
	if err != nil {
		t.Fatal(err)
	}
	if got.ChannelID != 1 {
		t.Fatalf("channel=%d", got.ChannelID)
	}
}

func TestFirstEnabledEmpty(t *testing.T) {
	_, err := FirstEnabled{}.Pick(context.Background(), &snapshot.Snapshot{Routes: map[string][]snapshot.RouteTarget{}}, "missing")
	if err == nil {
		t.Fatal("expected error")
	}
}
