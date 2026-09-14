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
