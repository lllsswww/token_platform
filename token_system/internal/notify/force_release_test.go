package notify

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestForceReleaseEvent(t *testing.T) {
	ev, ok := ForceReleaseEvent(7, "prov-1", "ORD-1", "  供应商回调丢失  ")
	if !ok || ev.Type != TypeForceReleased || ev.TenantID != 7 || ev.DedupKey != "provisioning.force_released:prov-1" {
		t.Fatalf("event = %+v ok=%v", ev, ok)
	}
	if !knownType(ev.Type) || !ValidType(ev.Type) {
		t.Fatal("the type must be known")
	}
	if _, ok := ForceReleaseEvent(0, "prov-1", "", "x"); ok {
		t.Fatal("no tenant, no notice")
	}
	if _, ok := ForceReleaseEvent(7, " ", "", "x"); ok {
		t.Fatal("no job, no notice")
	}
	if !validEvent(ev) {
		t.Fatal("the event must pass the emit check")
	}
	if CategoryOf(TypeForceReleased) != CategoryOf(TypeProvisionFailed) {
		t.Fatal("force release belongs with the provisioning notices")
	}
	title, summary := Present(ev.Type, ev.Payload)
	if title == "" || !strings.Contains(summary, "供应商回调丢失") {
		t.Fatalf("title=%q summary=%q", title, summary)
	}
	if !strings.Contains(TypeLabel(ev.Type), "释放") {
		t.Fatalf("label = %q", TypeLabel(ev.Type))
	}
}

func TestForceReleaseEventLongReasonStaysValidUTF8(t *testing.T) {
	ev, ok := ForceReleaseEvent(7, "prov-2", "ORD-2", strings.Repeat("因", 500))
	if !ok {
		t.Fatal("event")
	}
	_, summary := Present(ev.Type, ev.Payload)
	if !utf8.ValidString(summary) {
		t.Fatalf("summary cut inside a character: %q", summary)
	}
	if len(summary) > 240 {
		t.Fatalf("summary is %d bytes, the column holds 240", len(summary))
	}
}
