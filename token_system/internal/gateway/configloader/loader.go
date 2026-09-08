package configloader

import "token_system/internal/snapshot"

// Loader loads a config snapshot. Swap the implementation for a config center later;
// gateway forward code must not change.
type Loader interface {
	LoadSnapshot() (snapshot.Snapshot, error)
}
