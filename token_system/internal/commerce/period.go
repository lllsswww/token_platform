package commerce

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"token_system/internal/billing"
)

func NormalizeBillingCycle(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case CycleMinutely, "minute", "min", "minutes":
		return CycleMinutely
	case CycleHourly, "hour", "hours":
		return CycleHourly
	case CycleDaily, "day":
		return CycleDaily
	case CycleWeekly, "week":
		return CycleWeekly
	case CycleQuarterly, "quarter", "q":
		return CycleQuarterly
	case CycleYearly, "annual", "annually", "year":
		return CycleYearly
	default:
		return CycleMonthly
	}
}

func NormalizeInvoiceCycle(s string) string {
	c := NormalizeBillingCycle(s)
	if c == CycleMinutely || c == CycleHourly {
		return CycleDaily
	}
	return c
}

func startOfDay(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

func mondayOf(t time.Time, loc *time.Location) time.Time {
	t = startOfDay(t, loc)
	wd := int(t.Weekday())
	if wd == 0 {
		wd = 7
	}
	return t.AddDate(0, 0, -(wd - 1))
}

func quarterStart(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	m := time.Month(((int(t.Month())-1)/3)*3 + 1)
	return time.Date(t.Year(), m, 1, 0, 0, 0, 0, loc)
}

func MonthPeriod(t time.Time, loc *time.Location) (start, end time.Time) {
	return PeriodBounds(t, CycleMonthly, loc)
}

func PreviousMonth(now time.Time, loc *time.Location) (start, end time.Time) {
	return PreviousClosedPeriod(now, CycleMonthly, loc)
}

func PeriodBounds(t time.Time, cycle string, loc *time.Location) (start, end time.Time) {
	if loc == nil {
		loc = time.Local
	}
	t = t.In(loc)
	switch NormalizeBillingCycle(cycle) {
	case CycleMinutely:
		start = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
		return start, start.Add(time.Minute)
	case CycleHourly:
		start = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, loc)
		return start, start.Add(time.Hour)
	case CycleDaily:
		start = startOfDay(t, loc)
		return start, start.AddDate(0, 0, 1)
	case CycleWeekly:
		start = mondayOf(t, loc)
		return start, start.AddDate(0, 0, 7)
	case CycleQuarterly:
		start = quarterStart(t, loc)
		return start, start.AddDate(0, 3, 0)
	case CycleYearly:
		start = time.Date(t.Year(), 1, 1, 0, 0, 0, 0, loc)
		return start, start.AddDate(1, 0, 0)
	default:
		start = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
		return start, start.AddDate(0, 1, 0)
	}
}

func PreviousClosedPeriod(now time.Time, cycle string, loc *time.Location) (start, end time.Time) {
	if loc == nil {
		loc = time.Local
	}
	cur, _ := PeriodBounds(now, cycle, loc)
	switch NormalizeBillingCycle(cycle) {
	case CycleMinutely:
		return PeriodBounds(cur.Add(-time.Minute), cycle, loc)
	case CycleHourly:
		return PeriodBounds(cur.Add(-time.Hour), cycle, loc)
	case CycleDaily:
		return PeriodBounds(cur.AddDate(0, 0, -1), cycle, loc)
	case CycleWeekly:
		return PeriodBounds(cur.AddDate(0, 0, -7), cycle, loc)
	case CycleQuarterly:
		return PeriodBounds(cur.AddDate(0, -3, 0), cycle, loc)
	case CycleYearly:
		return PeriodBounds(cur.AddDate(-1, 0, 0), cycle, loc)
	default:
		return PeriodBounds(cur.AddDate(0, -1, 0), cycle, loc)
	}
}

func ParsePeriod(raw string, loc *time.Location) (start, end time.Time, err error) {
	return ParseCyclePeriod(raw, CycleMonthly, loc)
}

func ParseCyclePeriod(raw, cycle string, loc *time.Location) (start, end time.Time, err error) {
	cycle = NormalizeBillingCycle(cycle)
	if loc == nil {
		loc = time.Local
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		start, end = PreviousClosedPeriod(time.Now(), cycle, loc)
		return start, end, nil
	}
	anchor, ok := parsePeriodAnchor(raw, loc)
	if !ok {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: period must match the tenant billing cycle", ErrInvalidPeriod)
	}
	start, end = PeriodBounds(anchor, cycle, loc)
	return start, end, nil
}

func parsePeriodAnchor(raw string, loc *time.Location) (time.Time, bool) {
	upper := strings.ToUpper(strings.ReplaceAll(raw, " ", ""))
	if t, ok := parseISOWeek(upper, loc); ok {
		return t, true
	}
	if t, ok := parseQuarter(upper, loc); ok {
		return t, true
	}
	if t, e := time.ParseInLocation("2006-01-02T15:04:05", raw, loc); e == nil {
		return t, true
	}
	if t, e := time.ParseInLocation("2006-01-02T15:04", raw, loc); e == nil {
		return t, true
	}
	if t, e := time.ParseInLocation("2006-01-02 15:04:05", raw, loc); e == nil {
		return t, true
	}
	if t, e := time.ParseInLocation("2006-01-02 15:04", raw, loc); e == nil {
		return t, true
	}
	if t, e := time.ParseInLocation("2006-01-02T15", raw, loc); e == nil {
		return t, true
	}
	if t, e := time.ParseInLocation("2006-01-02", raw, loc); e == nil {
		return t, true
	}
	if t, e := time.ParseInLocation("2006-01", raw, loc); e == nil {
		return t, true
	}
	if len(raw) == 4 {
		if y, e := strconv.Atoi(raw); e == nil && y >= 1970 && y <= 9999 {
			return time.Date(y, 1, 1, 0, 0, 0, 0, loc), true
		}
	}
	if t, e := time.Parse(time.RFC3339Nano, raw); e == nil {
		return t.In(loc), true
	}
	if t, e := time.Parse(time.RFC3339, raw); e == nil {
		return t.In(loc), true
	}
	return time.Time{}, false
}

func parseISOWeek(raw string, loc *time.Location) (time.Time, bool) {
	raw = strings.ReplaceAll(raw, "-", "")
	var year, week int
	if _, err := fmt.Sscanf(raw, "%dW%d", &year, &week); err != nil || week < 1 || week > 53 {
		return time.Time{}, false
	}
	jan4 := time.Date(year, 1, 4, 0, 0, 0, 0, loc)
	start := mondayOf(jan4, loc).AddDate(0, 0, (week-1)*7)
	y, w := start.ISOWeek()
	if y != year || w != week {
		return time.Time{}, false
	}
	return start, true
}

func parseQuarter(raw string, loc *time.Location) (time.Time, bool) {
	raw = strings.ReplaceAll(raw, "-", "")
	var year, q int
	if _, err := fmt.Sscanf(raw, "%dQ%d", &year, &q); err != nil || q < 1 || q > 4 {
		return time.Time{}, false
	}
	month := time.Month((q-1)*3 + 1)
	return time.Date(year, month, 1, 0, 0, 0, 0, loc), true
}

func PeriodKey(start time.Time, cycle string) string {
	cycle = NormalizeBillingCycle(cycle)
	switch cycle {
	case CycleMinutely:
		return start.Format("200601021504")
	case CycleHourly:
		return start.Format("2006010215")
	case CycleDaily:
		return start.Format("20060102")
	case CycleWeekly:
		y, w := start.ISOWeek()
		return fmt.Sprintf("%dW%02d", y, w)
	case CycleQuarterly:
		q := (int(start.Month())-1)/3 + 1
		return fmt.Sprintf("%dQ%d", start.Year(), q)
	case CycleYearly:
		return start.Format("2006")
	default:
		return start.Format("200601")
	}
}

func PeriodLabel(start time.Time, cycle string) string {
	cycle = NormalizeBillingCycle(cycle)
	switch cycle {
	case CycleMinutely:
		return start.Format("2006-01-02T15:04")
	case CycleHourly:
		return start.Format("2006-01-02T15:00")
	case CycleDaily:
		return start.Format("2006-01-02")
	case CycleWeekly:
		y, w := start.ISOWeek()
		return fmt.Sprintf("%d-W%02d", y, w)
	case CycleQuarterly:
		q := (int(start.Month())-1)/3 + 1
		return fmt.Sprintf("%d-Q%d", start.Year(), q)
	case CycleYearly:
		return start.Format("2006")
	default:
		return start.Format("2006-01")
	}
}

func FormatPeriod(start time.Time, cycle string) string {
	return PeriodLabel(start, cycle)
}

type closedPeriod struct {
	Start time.Time
	End   time.Time
}

func ClosedPeriodsToIssue(asOf time.Time, cycle string, loc *time.Location) []closedPeriod {
	if loc == nil {
		loc = time.Local
	}
	cycle = NormalizeBillingCycle(cycle)
	last, _ := PreviousClosedPeriod(asOf, cycle, loc)
	from := last
	switch cycle {
	case CycleMinutely:
		from, _ = PeriodBounds(asOf.Add(-20*time.Minute), cycle, loc)
	case CycleHourly:
		from, _ = PeriodBounds(asOf.Add(-3*time.Hour), cycle, loc)
	}
	if from.After(last) {
		from = last
	}
	out := make([]closedPeriod, 0, 8)
	start, end := PeriodBounds(from, cycle, loc)
	for !start.After(last) {
		if !end.After(asOf) {
			out = append(out, closedPeriod{Start: start, End: end})
		}
		start = end
		_, end = PeriodBounds(start, cycle, loc)
	}
	return out
}

func billNo(tenantID int64, start time.Time, cycle string) string {
	return fmt.Sprintf("BILL%d-%s", tenantID, PeriodKey(start, cycle))
}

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

func newNo(prefix string, now time.Time) string {
	return fmt.Sprintf("%s%s%06d", prefix, now.UTC().Format("20060102"), now.UTC().Nanosecond()%1000000)
}
