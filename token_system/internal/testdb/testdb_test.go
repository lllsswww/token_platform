package testdb

import (
	"database/sql"
	"os"
	"strings"
	"testing"
	"unicode"

	"github.com/go-sql-driver/mysql"
)

func TestDatabaseNameIsSafeAndBounded(t *testing.T) {
	cases := []struct {
		name, prefix string
		pid          int
		wantPrefix   string
	}{
		{"plain", "catalog_live", 4242, "catalog_live_4242_"},
		{"no database in the dsn", "", 7, "tdb_7_"},
		{"unsafe characters are dropped", "a-b`; DROP DATABASE x;--", 7, "abDROPDATABASEx_7_"},
		{"long prefix is cut", strings.Repeat("p", 80), 7, strings.Repeat("p", 24) + "_7_"},
		{"non-ascii letters are kept", "库存_live", 7, "库存_live_7_"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := databaseName(c.prefix, c.pid, "deadbeef")
			if !strings.HasPrefix(got, c.wantPrefix) || !strings.HasSuffix(got, "_deadbeef") {
				t.Fatalf("databaseName = %q, want %q...deadbeef", got, c.wantPrefix)
			}
			if len(got) > maxNameLen {
				t.Fatalf("%q is %d bytes, MySQL allows %d", got, len(got), maxNameLen)
			}
			for _, r := range got {
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
					t.Fatalf("%q contains %q, which store.Open would refuse", got, r)
				}
			}
		})
	}
}

func TestDatabaseNameStaysWithinTheLimitForHugeInputs(t *testing.T) {
	got := databaseName(strings.Repeat("x", 500), 1<<40, strings.Repeat("f", 40))
	if len(got) > maxNameLen {
		t.Fatalf("%d bytes: %q", len(got), got)
	}
}

// Needs MYSQL_DSN; skipped without it. Checks the promise the live tests rely
// on: every call is a different, empty database, and it is gone afterwards.
func TestMySQLGivesEachTestItsOwnDatabaseAndDropsIt(t *testing.T) {
	if os.Getenv("MYSQL_DSN") == "" {
		t.Skip("MYSQL_DSN not set")
	}
	var first, second string
	t.Run("first", func(t *testing.T) {
		first = MySQL(t)
		second = MySQL(t)
		if first == second {
			t.Fatalf("two calls returned the same dsn %s", first)
		}
		for _, dsn := range []string{first, second} {
			db, err := sql.Open("mysql", dsn)
			if err != nil {
				t.Fatal(err)
			}
			var n int
			err = db.QueryRow(`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE()`).Scan(&n)
			_ = db.Close()
			if err != nil || n != 0 {
				t.Fatalf("a new database must be empty: tables=%d err=%v", n, err)
			}
		}
	})
	// the subtest has ended, so its cleanups have run
	for _, dsn := range []string{first, second} {
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		name := cfg.DBName
		cfg.DBName = ""
		admin, err := sql.Open("mysql", cfg.FormatDSN())
		if err != nil {
			t.Fatal(err)
		}
		var n int
		err = admin.QueryRow(`SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = ?`, name).Scan(&n)
		_ = admin.Close()
		if err != nil || n != 0 {
			t.Fatalf("database %s must be dropped when the test ends: exists=%d err=%v", name, n, err)
		}
	}
}
