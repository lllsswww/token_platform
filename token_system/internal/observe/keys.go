package observe

import "time"

const (
	KeySnapshotVersion  = "config:snapshot_version"
	ChanSnapshot        = "config:snapshot"
	KeyAlerts           = "alerts:firing"
	KeyRedisFail        = "observe:redis_fail"
	KeyMetricsPrefix    = "metrics:gw:"
	KeyTracePrefix      = "trace:"
	KeyTraceStepsPrefix = "trace:steps:"
	KeyQuotaWarnPrefix  = "alert:quota:"
)

const (
	TraceTTL   = 24 * time.Hour
	MetricsTTL = 45 * time.Second
	AlertTTL   = time.Hour
)
