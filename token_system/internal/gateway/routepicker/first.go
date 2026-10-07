package routepicker

import (
	"context"
	"fmt"

	"token_system/internal/snapshot"
)

// Picker chooses one target from the enabled mapping list.
// It must not branch on model names. Callers pass the public model to map,
// including a degrade target chosen before Pick.
type Picker interface {
	Pick(ctx context.Context, snap *snapshot.Snapshot, publicModel string) (snapshot.RouteTarget, error)
}

// Observer records the outcome of a forwarded request for circuit breaking.
// Implemented by the phase-05 picker; FirstEnabled does not need it.
type Observer interface {
	Observe(ctx context.Context, target snapshot.RouteTarget, status int)
}

type FirstEnabled struct{}

func (FirstEnabled) Pick(_ context.Context, snap *snapshot.Snapshot, publicModel string) (snapshot.RouteTarget, error) {
	list := snap.Enabled(publicModel)
	if len(list) == 0 {
		return snapshot.RouteTarget{}, fmt.Errorf("no enabled mapping")
	}
	return list[0], nil
}
