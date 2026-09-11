//go:build live

package store

import (
	"context"
	"os"
	"testing"
	"time"

	"token_system/internal/usage"
)

func TestCollectEventDedupLive(t *testing.T) {
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		t.Skip("MYSQL_DSN not set")
	}
	st, err := Open(dsn)
	if err != nil {
		t.Skip(err.Error())
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	rid := "live-" + time.Now().UTC().Format("20060102150405.000000000")
	ev := usage.Event{
		RequestID:   rid,
		TenantID:    1,
		TokenID:     1,
		Model:       "live-model",
		ChannelID:   1,
		TotalTokens: 7,
		StatusCode:  200,
		CreatedAt:   time.Now().UTC(),
	}
	inserted, err := st.CollectEvent(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	if !inserted {
		t.Fatal("first insert should succeed")
	}
	again, err := st.CollectEvent(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	if again {
		t.Fatal("duplicate must not insert")
	}
	row, err := st.GetUsageEvent(rid)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != "collected" || row.TotalTokens != 7 {
		t.Fatalf("%+v", row)
	}
	if row.RequestID != rid {
		t.Fatalf("request_id=%s", row.RequestID)
	}
}
