package catalog

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestForceBlockByJobStatus(t *testing.T) {
	for _, st := range []string{JobFailed, JobRolledBack, JobPartial} {
		if code, _ := forceBlock(st); code != "" {
			t.Fatalf("%s must be releasable, got %s", st, code)
		}
	}
	if code, why := forceBlock(JobActive); code != CodeForceReleaseNotAllowed || why == "" {
		t.Fatalf("ACTIVE: %q %q", code, why)
	}
	for _, st := range []string{JobPending, JobProvisioning} {
		if code, why := forceBlock(st); code != CodeForceReleaseInProgress || why == "" {
			t.Fatalf("%s: %q %q", st, code, why)
		}
	}
	if code, _ := forceBlock("WHATEVER"); code != CodeForceReleaseNotAllowed {
		t.Fatalf("unknown status must be refused, got %q", code)
	}
}

func TestForceReasonTextRoundTrip(t *testing.T) {
	prev := Job{Status: JobPartial, RollbackReason: "undo failed: storage"}
	text := forceReasonText("供应商回调丢失", "T-9", prev)
	if !strings.HasPrefix(text, forceReleasedPrefix) {
		t.Fatalf("text = %q", text)
	}
	job := Job{RollbackReason: text}
	if !isForceReleased(job) {
		t.Fatal("the mark must be recognised")
	}
	if got := forceReasonOf(job); got != "供应商回调丢失" {
		t.Fatalf("reason = %q", got)
	}
	for _, want := range []string{"T-9", "PARTIAL", "undo failed: storage"} {
		if !strings.Contains(text, want) {
			t.Fatalf("%q lacks %q", text, want)
		}
	}
	if isForceReleased(Job{RollbackReason: "compensation done"}) {
		t.Fatal("an ordinary rollback is not a force release")
	}
	// an earlier force-release text is not stacked into the next one
	again := forceReasonText("再次处理", "", Job{Status: JobRolledBack, RollbackReason: text})
	if strings.Count(again, forceReleasedPrefix) != 1 {
		t.Fatalf("again = %q", again)
	}
}

func TestForceReasonTextFitsTheColumn(t *testing.T) {
	long := strings.Repeat("原因", 400)
	text := forceReasonText(long, strings.Repeat("T", 64), Job{Status: JobFailed, RollbackReason: long})
	if n := utf8.RuneCountInString(text); n > forceReasonMaxRunes {
		t.Fatalf("%d runes, column holds %d", n, forceReasonMaxRunes)
	}
	if !utf8.ValidString(text) {
		t.Fatal("cut in the middle of a character")
	}
}

func TestForceReleaseErrorMapping(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{blockedError(CodeForceReleaseNotAllowed, "x"), http.StatusConflict, CodeForceReleaseNotAllowed},
		{blockedError(CodeForceReleaseInProgress, "x"), http.StatusConflict, CodeForceReleaseInProgress},
		{ErrForceReleased, http.StatusConflict, CodeJobForceReleased},
	}
	for _, c := range cases {
		status, code, msg := MapError(c.err)
		if status != c.status || code != c.code || msg == "" {
			t.Fatalf("%v maps to %d %s %q", c.err, status, code, msg)
		}
	}
	// the service wraps the sentinel around its own sentence and logs the provider's words
	status, code, msg := MapError(fmt.Errorf("%w: 无法释放 ri-1（存储）", ErrForceReleaseProvider))
	if status != http.StatusBadGateway || code != CodeForceReleaseProvider || msg != "无法释放 ri-1（存储）" {
		t.Fatalf("provider failure maps to %d %s %q", status, code, msg)
	}
}

func TestHydratedPlanKeepsQuantity(t *testing.T) {
	plan := hydratedPlan([]byte(`[{"sku_code":"a","quantity":"3"},{"sku_code":"b"},{"sku_code":"c","quantity":"x"}]`))
	want := []int{3, 1, 1}
	for i, p := range plan {
		if got := stockNeed(p.Quantity); got != want[i] {
			t.Fatalf("item %d need = %d, want %d", i, got, want[i])
		}
	}
}
