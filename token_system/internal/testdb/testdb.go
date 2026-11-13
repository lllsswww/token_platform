// Package testdb gives each test that needs MySQL a database of its own.
//
// The live tests used to open the database named in MYSQL_DSN directly. That
// has two faults: a test that inserts rows cannot run twice against the same
// database (the second run sees the first run's rows), and `go test ./...`
// runs packages in parallel, so tests of different packages that write the same
// tables disturb each other. MySQL fixes both: MYSQL_DSN now only says which
// server to use and with which parameters; the database in it is a name prefix,
// and every test gets a fresh, empty database that is dropped when it ends.
package testdb

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"testing"
	"unicode"

	"github.com/go-sql-driver/mysql"
)

// maxNameLen is MySQL's limit for a database name.
const maxNameLen = 64

// MySQL returns a DSN for an empty database that exists only for the calling
// test and is dropped by t.Cleanup (so close every connection with defer in the
// test body; cleanups run after the deferred calls).
//
// The test is skipped when MYSQL_DSN is not set. When it is set, a server that
// cannot be reached or a database that cannot be created fails the test: a
// broken live setup must not look like a skipped test.
func MySQL(t testing.TB) string {
	t.Helper()
	base := os.Getenv("MYSQL_DSN")
	if base == "" {
		t.Skip("MYSQL_DSN not set")
	}
	cfg, err := mysql.ParseDSN(base)
	if err != nil {
		t.Fatalf("testdb: parse MYSQL_DSN: %v", err)
	}
	name := databaseName(cfg.DBName, os.Getpid(), randomSuffix(t))

	admin := *cfg
	admin.DBName = ""
	db, err := sql.Open("mysql", admin.FormatDSN())
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		t.Fatalf("testdb: cannot reach MySQL from MYSQL_DSN: %v", err)
	}
	create := fmt.Sprintf("CREATE DATABASE `%s` DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci", name)
	if _, err := db.Exec(create); err != nil {
		_ = db.Close()
		t.Fatalf("testdb: create database %s: %v", name, err)
	}
	t.Cleanup(func() {
		defer db.Close()
		if _, err := db.Exec(fmt.Sprintf("DROP DATABASE IF EXISTS `%s`", name)); err != nil {
			t.Errorf("testdb: drop database %s: %v", name, err)
		}
	})

	cfg.DBName = name
	return cfg.FormatDSN()
}

// databaseName builds "<prefix>_<pid>_<suffix>", at most 64 characters and
// made of letters, digits and underscores only (what store.Open accepts). The
// prefix is the database name from MYSQL_DSN, cut and cleaned; without one it
// is "tdb".
func databaseName(prefix string, pid int, suffix string) string {
	clean := make([]rune, 0, len(prefix))
	for _, r := range prefix {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			clean = append(clean, r)
		}
	}
	if len(clean) > 24 {
		clean = clean[:24]
	}
	if len(clean) == 0 {
		clean = []rune("tdb")
	}
	// the pid and suffix are what make the name unique, so it is the prefix that
	// gives way when the whole would be too long (bytes, which is stricter than
	// MySQL's character count)
	tail := fmt.Sprintf("_%d_%s", pid, suffix)
	for len(clean) > 0 && len(string(clean))+len(tail) > maxNameLen {
		clean = clean[:len(clean)-1]
	}
	return string(clean) + tail
}

func randomSuffix(t testing.TB) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("testdb: %v", err)
	}
	return hex.EncodeToString(b)
}
