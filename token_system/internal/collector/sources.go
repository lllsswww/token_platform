package collector

import (
	"context"
	"errors"
)

// errNotConfigured means this process was not given that backend. The class
// is omitted and the round is not a failure. A configured backend that fails
// returns some other error, and that class is omitted the same way: the key
// stays absent, never [].
var errNotConfigured = errors.New("collector source is not configured")

// Sources is one fresh read. A failed method must return an error. An empty
// slice means the query succeeded and found nothing; the caller still omits
// that class instead of pushing [].
type Sources interface {
	Snapshot(ctx context.Context) (Snapshot, error)
	Nodes(ctx context.Context) ([]Node, error)
	Pods(ctx context.Context) ([]Pod, error)
	Storage(ctx context.Context) ([]Storage, error)
	Network(ctx context.Context) ([]Network, error)
}
