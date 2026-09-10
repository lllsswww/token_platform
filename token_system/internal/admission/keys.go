package admission

import (
	"fmt"
	"time"
)

func WindowMinute(now time.Time) string {
	return now.Format("200601021504")
}

func PeriodMonth(now time.Time) string {
	return now.Format("200601")
}

func RateKey(scope string, id int64, metric, window string) string {
	return fmt.Sprintf("rate:%s:%d:%s:%s", scope, id, metric, window)
}

func ConcurrencyKey(scope string, id int64) string {
	return fmt.Sprintf("rate:%s:%d:concurrency", scope, id)
}

func QuotaKey(scope string, id int64, period string) string {
	return fmt.Sprintf("quota:%s:%d:%s", scope, id, period)
}

func RetryAfterSeconds(now time.Time) int {
	sec := 60 - now.Second()
	if sec <= 0 {
		return 1
	}
	return sec
}
