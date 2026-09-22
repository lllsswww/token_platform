package commerce

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestMonthPeriod(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	start, end := MonthPeriod(time.Date(2026, 9, 14, 15, 0, 0, 0, loc), loc)
	if start.Day() != 1 || start.Month() != time.September || start.Hour() != 0 {
		t.Fatalf("start=%v", start)
	}
	if end.Month() != time.October || end.Day() != 1 {
		t.Fatalf("end=%v", end)
	}
}

func TestPreviousMonth(t *testing.T) {
	loc := time.UTC
	start, end := PreviousMonth(time.Date(2026, 9, 14, 0, 0, 0, 0, loc), loc)
	if start.Format("2006-01") != "2026-08" || end.Format("2006-01") != "2026-09" {
		t.Fatalf("%v %v", start, end)
	}
}

func TestParsePeriod(t *testing.T) {
	start, end, err := ParsePeriod("2026-03", time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if start.Format("2006-01-02") != "2026-03-01" || end.Format("2006-01-02") != "2026-04-01" {
		t.Fatalf("%v %v", start, end)
	}
}

func TestParseCyclePeriod(t *testing.T) {
	loc := time.UTC
	dailyStart, dailyEnd, err := ParseCyclePeriod("2026-09-21", CycleDaily, loc)
	if err != nil {
		t.Fatal(err)
	}
	if dailyStart.Format("2006-01-02") != "2026-09-21" || dailyEnd.Format("2006-01-02") != "2026-09-22" {
		t.Fatalf("daily %v %v", dailyStart, dailyEnd)
	}

	weekStart, weekEnd, err := ParseCyclePeriod("2026-W12", CycleWeekly, loc)
	if err != nil {
		t.Fatal(err)
	}
	if weekStart.Weekday() != time.Monday || weekEnd.Sub(weekStart) != 7*24*time.Hour {
		t.Fatalf("weekly %v %v", weekStart, weekEnd)
	}
	if PeriodLabel(weekStart, CycleWeekly) != "2026-W12" {
		t.Fatalf("label %s", PeriodLabel(weekStart, CycleWeekly))
	}

	qStart, qEnd, err := ParseCyclePeriod("2026-Q3", CycleQuarterly, loc)
	if err != nil {
		t.Fatal(err)
	}
	if qStart.Format("2006-01-02") != "2026-07-01" || qEnd.Format("2006-01-02") != "2026-10-01" {
		t.Fatalf("quarter %v %v", qStart, qEnd)
	}

	yStart, yEnd, err := ParseCyclePeriod("2026", CycleYearly, loc)
	if err != nil {
		t.Fatal(err)
	}
	if yStart.Format("2006-01-02") != "2026-01-01" || yEnd.Format("2006-01-02") != "2027-01-01" {
		t.Fatalf("year %v %v", yStart, yEnd)
	}

	hourStart, hourEnd, err := ParseCyclePeriod("2026-09-21T15:00", CycleHourly, loc)
	if err != nil {
		t.Fatal(err)
	}
	if hourStart.Format("2006-01-02T15:04") != "2026-09-21T15:00" || hourEnd.Sub(hourStart) != time.Hour {
		t.Fatalf("hourly %v %v", hourStart, hourEnd)
	}
	minStart, minEnd, err := ParseCyclePeriod("2026-09-21T15:04", CycleMinutely, loc)
	if err != nil {
		t.Fatal(err)
	}
	if minStart.Format("2006-01-02T15:04") != "2026-09-21T15:04" || minEnd.Sub(minStart) != time.Minute {
		t.Fatalf("minutely %v %v", minStart, minEnd)
	}
}

func TestPreviousClosedPeriod(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 9, 21, 15, 0, 0, 0, loc)
	start, end := PreviousClosedPeriod(now, CycleDaily, loc)
	if start.Format("2006-01-02") != "2026-09-20" || end.Format("2006-01-02") != "2026-09-21" {
		t.Fatalf("prev day %v %v", start, end)
	}
	qStart, qEnd := PreviousClosedPeriod(now, CycleQuarterly, loc)
	if qStart.Format("2006-01-02") != "2026-04-01" || qEnd.Format("2006-01-02") != "2026-07-01" {
		t.Fatalf("prev quarter %v %v", qStart, qEnd)
	}
	hStart, hEnd := PreviousClosedPeriod(now, CycleHourly, loc)
	if hStart.Format("2006-01-02T15") != "2026-09-21T14" || hEnd.Format("2006-01-02T15") != "2026-09-21T15" {
		t.Fatalf("prev hour %v %v", hStart, hEnd)
	}
	mStart, mEnd := PreviousClosedPeriod(now, CycleMinutely, loc)
	if mStart.Format("2006-01-02T15:04") != "2026-09-21T14:59" || mEnd.Format("2006-01-02T15:04") != "2026-09-21T15:00" {
		t.Fatalf("prev minute %v %v", mStart, mEnd)
	}
	hours := ClosedPeriodsToIssue(now, CycleHourly, loc)
	if len(hours) < 3 {
		t.Fatalf("hourly catch-up %d", len(hours))
	}
}

func TestNormalizeInvoiceCycleDropsMeteringWindows(t *testing.T) {
	if NormalizeInvoiceCycle(CycleHourly) != CycleDaily {
		t.Fatal(NormalizeInvoiceCycle(CycleHourly))
	}
	if NormalizeInvoiceCycle(CycleMinutely) != CycleDaily {
		t.Fatal(NormalizeInvoiceCycle(CycleMinutely))
	}
	if NormalizeInvoiceCycle(CycleMonthly) != CycleMonthly {
		t.Fatal(NormalizeInvoiceCycle(CycleMonthly))
	}
}

func TestBillNoFollowsCycle(t *testing.T) {
	loc := time.UTC
	day, _, err := ParseCyclePeriod("2026-09-21", CycleDaily, loc)
	if err != nil {
		t.Fatal(err)
	}
	if billNo(3, day, CycleDaily) != "BILL3-20260921" {
		t.Fatal(billNo(3, day, CycleDaily))
	}
	week, _, err := ParseCyclePeriod("2026-W12", CycleWeekly, loc)
	if err != nil {
		t.Fatal(err)
	}
	if billNo(3, week, CycleWeekly) != "BILL3-2026W12" {
		t.Fatal(billNo(3, week, CycleWeekly))
	}
	hour, _, err := ParseCyclePeriod("2026-09-21T15:00", CycleHourly, loc)
	if err != nil {
		t.Fatal(err)
	}
	if billNo(3, hour, CycleHourly) != "BILL3-2026092115" {
		t.Fatal(billNo(3, hour, CycleHourly))
	}
	minute, _, err := ParseCyclePeriod("2026-09-21T15:04", CycleMinutely, loc)
	if err != nil {
		t.Fatal(err)
	}
	if billNo(3, minute, CycleMinutely) != "BILL3-202609211504" {
		t.Fatal(billNo(3, minute, CycleMinutely))
	}
}

func TestCompareMoneyAllowsMinUnit(t *testing.T) {
	a := decimal.RequireFromString("1.00000000")
	b := decimal.RequireFromString("1.00000000")
	if !CompareMoney(a, b, decimal.New(1, -8)) {
		t.Fatal("equal should match")
	}
	c := decimal.RequireFromString("1.00000002")
	if CompareMoney(a, c, decimal.New(1, -8)) {
		t.Fatal("gap above threshold should mismatch")
	}
}

func TestVerifyHMAC(t *testing.T) {
	ok := VerifyHMAC("secret", []byte(`{"ok":true}`), "")
	if ok {
		t.Fatal("empty sig must fail")
	}
	if !VerifyHMAC("secret", []byte("abc"), hmacOf("secret", "abc")) {
		t.Fatal("expected match")
	}
}

func hmacOf(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}
