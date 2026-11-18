//go:build live

package store

import (
	"context"
	"testing"
	"time"

	"token_system/internal/testdb"
)

// Two connections to the same database: the second one is a restarted process.
// MYSQL_DSN must point at a server; the database name is only a prefix.
func TestAlertStateLiveSurvivesReconnect(t *testing.T) {
	dsn := testdb.MySQL(t)
	st, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	start := time.Now().UTC().Truncate(time.Millisecond)
	row := AlertState{
		AlertID: "mysql:down", Source: "controlplane",
		FirstSeen: start, LastSeen: start, Count: 2, Firing: true, Notified: true, LastNotified: start,
		SilenceUntil: start.Add(time.Hour),
	}
	if err := st.SaveAlertStates(ctx, []AlertState{row}); err != nil {
		t.Fatal(err)
	}
	row.Count = 3
	row.LastSeen = start.Add(time.Second)
	if err := st.SaveAlertStates(ctx, []AlertState{row}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	st2, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	got, err := st2.LoadAlertStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("rows = %d", len(got))
	}
	saved := got["mysql:down"]
	if saved.Count != 3 || !saved.FirstSeen.Equal(start) || !saved.Firing || !saved.SilenceUntil.Equal(start.Add(time.Hour)) {
		t.Fatalf("restarted row = %+v", saved)
	}
}
