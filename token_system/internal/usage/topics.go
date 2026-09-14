package usage

const (
	TopicUsageEvent   = "usage-event"
	TopicUsageDLT     = "usage-event-dlt"
	TopicUsageSettled = "usage-settled"
	GroupMetering     = "metering"
	GroupBilling      = "billing"

	ProcessedKeyPrefix = "metering:processed:"
	ChargedKeyPrefix   = "billing:charged:"
	HeartbeatKeyPrefix = "hold:heartbeat:"
	LastConsumeKey     = "metering:last_consume_at"
	RecentConsumeKey   = "metering:recent"
)
