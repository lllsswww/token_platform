package routing

import "errors"

var (
	ErrNoMapping = errors.New("no enabled mapping")
	ErrNoHealthy = errors.New("no healthy channel")
)
