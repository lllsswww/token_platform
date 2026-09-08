package routepicker

import (
	"fmt"

	"token_system/internal/snapshot"
)

// Picker chooses one target from the enabled mapping list.
// Phase 01 takes the first item. Phase 05 will filter unhealthy and load-balance.
type Picker interface {
	Pick(snap *snapshot.Snapshot, publicModel string) (snapshot.RouteTarget, error)
}

type FirstEnabled struct{}

func (FirstEnabled) Pick(snap *snapshot.Snapshot, publicModel string) (snapshot.RouteTarget, error) {
	list := snap.Enabled(publicModel)
	if len(list) == 0 {
		return snapshot.RouteTarget{}, fmt.Errorf("no enabled mapping")
	}
	return list[0], nil
}
