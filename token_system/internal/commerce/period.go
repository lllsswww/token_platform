package commerce

import (
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"token_system/internal/billing"
)

func moneyString(d decimal.Decimal) string {
	return billing.MoneyString(d)
}

func parseMoney(s string) (decimal.Decimal, error) {
	d, err := billing.ParseMoney(s)
	if err != nil {
		return decimal.Zero, err
	}
	if d.LessThanOrEqual(decimal.Zero) {
		return decimal.Zero, ErrInvalidAmount
	}
	return d, nil
}

func normalizeCurrency(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" {
		return DefaultCurrency
	}
	return s
}

func MonthPeriod(t time.Time, loc *time.Location) (start, end time.Time) {
	if loc == nil {
		loc = time.Local
	}
	t = t.In(loc)
	start = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
	end = start.AddDate(0, 1, 0)
	return start, end
}

func PreviousMonth(now time.Time, loc *time.Location) (start, end time.Time) {
	start, _ = MonthPeriod(now, loc)
	return start.AddDate(0, -1, 0), start
}

func ParsePeriod(raw string, loc *time.Location) (start, end time.Time, err error) {
	raw = strings.TrimSpace(raw)
	if loc == nil {
		loc = time.Local
	}
	if raw == "" {
		start, end = PreviousMonth(time.Now(), loc)
		return start, end, nil
	}
	if t, e := time.ParseInLocation("2006-01", raw, loc); e == nil {
		start, end = MonthPeriod(t, loc)
		return start, end, nil
	}
	if t, e := time.Parse(time.RFC3339Nano, raw); e == nil {
		start, end = MonthPeriod(t, loc)
		return start, end, nil
	}
	if t, e := time.Parse(time.RFC3339, raw); e == nil {
		start, end = MonthPeriod(t, loc)
		return start, end, nil
	}
	return time.Time{}, time.Time{}, fmt.Errorf("period must be YYYY-MM")
}

func billNo(tenantID int64, start time.Time) string {
	return fmt.Sprintf("BILL%d-%s", tenantID, start.Format("200601"))
}

func newNo(prefix string, now time.Time) string {
	return fmt.Sprintf("%s%s%06d", prefix, now.UTC().Format("20060102"), now.UTC().Nanosecond()%1000000)
}
