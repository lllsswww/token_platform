package metering

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"token_system/internal/store"
	"token_system/internal/usage"
)

type memSink struct {
	events map[string]usage.Event
	hours  map[string]hourBucket
	dlts   []store.DeadLetter
}

type hourBucket struct {
	TenantID     int64
	Model        string
	ChannelID    int64
	Start        time.Time
	RequestCount int64
	TotalTokens  int64
}

func newMemSink() *memSink {
	return &memSink{
		events: map[string]usage.Event{},
		hours:  map[string]hourBucket{},
	}
}

func (m *memSink) CollectEvent(_ context.Context, ev usage.Event) (bool, error) {
	if _, ok := m.events[ev.RequestID]; ok {
		return false, nil
	}
	copied := ev
	if len(ev.ExtraUsage) > 0 {
		copied.ExtraUsage = append(json.RawMessage(nil), ev.ExtraUsage...)
	}
	m.events[ev.RequestID] = copied
	start, _ := store.HourWindow(ev.CreatedAt)
	key := hourKey(ev.TenantID, ev.Model, ev.ChannelID, start)
	b := m.hours[key]
	b.TenantID = ev.TenantID
	b.Model = ev.Model
	b.ChannelID = ev.ChannelID
	b.Start = start
	b.RequestCount++
	b.TotalTokens += ev.TotalTokens
	m.hours[key] = b
	return true, nil
}

func (m *memSink) InsertDeadLetter(_ context.Context, row store.DeadLetter) (int64, error) {
	row.ID = int64(len(m.dlts) + 1)
	m.dlts = append(m.dlts, row)
	return row.ID, nil
}

func hourKey(tenant int64, model string, channel int64, start time.Time) string {
	return strings.Join([]string{
		strconv.FormatInt(tenant, 10),
		model,
		strconv.FormatInt(channel, 10),
		start.UTC().Format(time.RFC3339),
	}, "|")
}

func TestProcessorWritesEventAndHourly(t *testing.T) {
	sink := newMemSink()
	p := &Processor{Sink: sink}
	ev := usage.Event{
		RequestID:   "req-1",
		TenantID:    9,
		TokenID:     3,
		Model:       "demo-model",
		ChannelID:   4,
		TotalTokens: 14,
		CreatedAt:   time.Date(2026, 9, 10, 8, 15, 0, 0, time.UTC),
	}
	if err := p.Handle(context.Background(), ev, 1); err != nil {
		t.Fatal(err)
	}
	if len(sink.events) != 1 {
		t.Fatalf("events=%d", len(sink.events))
	}
	if sink.events["req-1"].SchemaVersion != usage.SchemaVersion {
		t.Fatalf("schema=%d", sink.events["req-1"].SchemaVersion)
	}
	if len(sink.hours) != 1 {
		t.Fatalf("hours=%d", len(sink.hours))
	}
	for _, b := range sink.hours {
		if b.RequestCount != 1 || b.TotalTokens != 14 {
			t.Fatalf("%+v", b)
		}
		if !b.Start.Equal(time.Date(2026, 9, 10, 8, 0, 0, 0, time.UTC)) {
			t.Fatalf("window=%s", b.Start)
		}
	}
}

func TestProcessorDuplicateDoesNotDoubleCount(t *testing.T) {
	sink := newMemSink()
	p := &Processor{Sink: sink}
	ev := usage.Event{RequestID: "dup", TenantID: 1, Model: "m", TotalTokens: 5, CreatedAt: time.Now().UTC()}
	if err := p.Handle(context.Background(), ev, 1); err != nil {
		t.Fatal(err)
	}
	if err := p.Handle(context.Background(), ev, 1); err != nil {
		t.Fatal(err)
	}
	if len(sink.events) != 1 {
		t.Fatalf("events=%d", len(sink.events))
	}
	for _, b := range sink.hours {
		if b.RequestCount != 1 || b.TotalTokens != 5 {
			t.Fatalf("double counted: %+v", b)
		}
	}
}

func TestProcessorInvalidGoesToDLT(t *testing.T) {
	sink := newMemSink()
	p := &Processor{Sink: sink}
	if err := p.Handle(context.Background(), usage.Event{RequestID: "", TenantID: 1, Model: "m"}, 1); err != nil {
		t.Fatal(err)
	}
	if len(sink.events) != 0 {
		t.Fatalf("events=%d", len(sink.events))
	}
	if len(sink.dlts) != 1 {
		t.Fatalf("dlt=%d", len(sink.dlts))
	}
	if sink.dlts[0].RequestID != "" {
		t.Fatalf("%+v", sink.dlts[0])
	}
}

func TestProcessorMissingModelDeadLetters(t *testing.T) {
	sink := newMemSink()
	p := &Processor{Sink: sink}
	err := p.Handle(context.Background(), usage.Event{RequestID: "x", TenantID: 1}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(sink.dlts) != 1 || !strings.Contains(sink.dlts[0].ErrorMessage, "model") {
		t.Fatalf("%+v", sink.dlts)
	}
}

func TestHourWindowUTC(t *testing.T) {
	start, end := store.HourWindow(time.Date(2026, 9, 10, 8, 59, 59, 0, time.UTC))
	if !start.Equal(time.Date(2026, 9, 10, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("start=%s", start)
	}
	if !end.Equal(time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("end=%s", end)
	}
}

func TestMeterWindowMinutely(t *testing.T) {
	start, end := store.MeterWindow(time.Date(2026, 9, 10, 8, 59, 30, 0, time.UTC), "minutely")
	if !start.Equal(time.Date(2026, 9, 10, 8, 59, 0, 0, time.UTC)) {
		t.Fatalf("start=%s", start)
	}
	if !end.Equal(time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("end=%s", end)
	}
}

func TestDecodeEventKeepsPhase06FieldNames(t *testing.T) {
	raw := []byte(`{"request_id":"r1","tenant_id":2,"token_id":3,"model":"demo","channel_id":4,"prompt_tokens":1,"completion_tokens":2,"total_tokens":3,"status_code":200,"latency_ms":9,"created_at":"2026-09-10T08:00:00Z"}`)
	ev, err := DecodeEvent(raw)
	if err != nil {
		t.Fatal(err)
	}
	if ev.RequestID != "r1" || ev.TenantID != 2 || ev.TotalTokens != 3 || ev.SchemaVersion != 1 {
		t.Fatalf("%+v", ev)
	}
	if strings.Contains(string(raw), "cost") {
		t.Fatal("message must not carry cost")
	}
}

func TestValidateRejectsFutureSchema(t *testing.T) {
	err := Validate(usage.Event{RequestID: "a", TenantID: 1, Model: "m", SchemaVersion: 99})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
}

func TestEventJSONHasNoCostAmount(t *testing.T) {
	b, err := json.Marshal(usage.Event{RequestID: "a", TenantID: 1, Model: "m", SchemaVersion: 1, CreatedAt: time.Unix(0, 0).UTC()})
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"request_id"`) || !strings.Contains(s, `"schema_version"`) {
		t.Fatalf("%s", s)
	}
	if strings.Contains(s, "cost") {
		t.Fatalf("cost leaked: %s", s)
	}
}

func TestValidateComputeReportAllowsZeroTenant(t *testing.T) {
	ev := usage.Event{
		RequestID: "compute:ci-1:1",
		TenantID:  0,
		TokenID:   0,
		Model:     "demo-gpu",
		ExtraUsage: usage.ExtraWithCompute(usage.ComputeUsage{
			InstanceID: "ci-1",
			GPUCount:   1,
			GPUSeconds: 60,
		}),
	}
	if err := Validate(ev); err != nil {
		t.Fatal(err)
	}
	if !IsComputeReport(ev) {
		t.Fatal("expected compute report")
	}
}

func TestValidateStillRequiresTenantForGatewayEvents(t *testing.T) {
	err := Validate(usage.Event{RequestID: "r", TenantID: 0, Model: "m"})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "tenant_id") {
		t.Fatalf("err=%v", err)
	}
}

func TestProcessorSkipsSettledForComputeReport(t *testing.T) {
	sink := newMemSink()
	settled := &captureEmitter{}
	p := &Processor{Sink: sink, Settled: settled}
	ev := usage.Event{
		RequestID: "compute:ci-9:2",
		Model:     "demo-gpu",
		ExtraUsage: usage.ExtraWithCompute(usage.ComputeUsage{
			InstanceID: "ci-9",
			GPUCount:   2,
			GPUSeconds: 120,
		}),
	}
	if err := p.Handle(context.Background(), ev, 1); err != nil {
		t.Fatal(err)
	}
	if len(sink.events) != 1 {
		t.Fatalf("events=%d", len(sink.events))
	}
	if len(settled.items) != 0 {
		t.Fatalf("compute reports must not enter billing settled topic: %d", len(settled.items))
	}
}

type captureEmitter struct {
	items []usage.Event
}

func (c *captureEmitter) Emit(_ context.Context, ev usage.Event) error {
	c.items = append(c.items, ev)
	return nil
}
