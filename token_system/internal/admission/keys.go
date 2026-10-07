package admission

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

func WindowMinute(now time.Time) string {
	return now.Format("200601021504")
}

func WindowSecond(now time.Time) string {
	return now.Format("20060102150405")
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

func SanitizeDim(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if r < 32 || r == ':' || r == ' ' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	out := b.String()
	if len(out) > 160 {
		out = out[:160]
		for !utf8.ValidString(out) && len(out) > 0 {
			out = out[:len(out)-1]
		}
	}
	return out
}

func FixedWindow(now time.Time, metric string, windowSec int) string {
	if windowSec <= 0 {
		windowSec = NormalizeWindow(metric, 0)
	}
	if windowSec <= 1 {
		return WindowSecond(now)
	}
	if windowSec == 60 {
		return WindowMinute(now)
	}
	return strconv.FormatInt(now.Unix()/int64(windowSec), 10)
}

func (chk Check) StorageKey(now time.Time, fixedWindow string) string {
	if chk.Metric == MetricConcurrency {
		if chk.Dim == "" {
			return ConcurrencyKey(chk.Scope, chk.ScopeID)
		}
		return fmt.Sprintf("rate:%s:%d:%s:concurrency", chk.Scope, chk.ScopeID, SanitizeDim(chk.Dim))
	}
	prefix := fmt.Sprintf("rate:%s:%d:%s", chk.Scope, chk.ScopeID, chk.Metric)
	if chk.Dim != "" {
		prefix = fmt.Sprintf("rate:%s:%d:%s:%s", chk.Scope, chk.ScopeID, SanitizeDim(chk.Dim), chk.Metric)
	}
	algo := NormalizeAlgo(chk.Algo)
	switch algo {
	case AlgoSliding:
		return fmt.Sprintf("%s:slide:%d", prefix, NormalizeWindow(chk.Metric, chk.WindowSec))
	case AlgoTokenBucket:
		return fmt.Sprintf("%s:bucket:%d", prefix, NormalizeWindow(chk.Metric, chk.WindowSec))
	default:
		label := fixedWindow
		custom := chk.Metric == MetricQPS || (chk.WindowSec > 0 && chk.WindowSec != 60)
		if custom || label == "" {
			label = FixedWindow(now, chk.Metric, chk.WindowSec)
		}
		return prefix + ":" + label
	}
}

func RetryAfterWindow(now time.Time, metric string, windowSec int) int {
	if metric == MetricConcurrency {
		return 1
	}
	if windowSec <= 0 {
		windowSec = NormalizeWindow(metric, 0)
	}
	if metric == MetricQPS || windowSec <= 1 {
		return 1
	}
	if windowSec == 60 {
		return RetryAfterSeconds(now)
	}
	mod := int(now.Unix() % int64(windowSec))
	left := windowSec - mod
	if left <= 0 {
		return 1
	}
	return left
}

var memberSeq atomic.Uint64

func nextMember(now time.Time) string {
	return strconv.FormatInt(now.UnixNano(), 10) + "-" + strconv.FormatUint(memberSeq.Add(1), 10)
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
