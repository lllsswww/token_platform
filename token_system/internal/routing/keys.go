package routing

import "fmt"

const (
	healthyKeyPrefix = "healthy_channels:"
	breakerKeyPrefix = "breaker:"
	probeKeyPrefix   = "channel_probe:"
	statsKeyPrefix   = "breaker:stats:"
	wrrKeyPrefix     = "wrr:"
	halfKeyPrefix    = "breaker:half:"
)

func healthyKey(model string) string { return healthyKeyPrefix + model }
func breakerKey(id int64) string     { return fmt.Sprintf("%s%d", breakerKeyPrefix, id) }
func probeKey(id int64) string       { return fmt.Sprintf("%s%d", probeKeyPrefix, id) }
func statsKey(id int64) string       { return fmt.Sprintf("%s%d", statsKeyPrefix, id) }
func wrrKey(model string) string     { return wrrKeyPrefix + model }
func halfKey(id int64) string        { return fmt.Sprintf("%s%d", halfKeyPrefix, id) }
func inflightKey(id int64) string    { return fmt.Sprintf("route:inflight:%d", id) }
func ewmaKey(id int64) string        { return fmt.Sprintf("route:ewma_ms:%d", id) }
func hitKey(selector string) string  { return "route:hits:" + selector }
