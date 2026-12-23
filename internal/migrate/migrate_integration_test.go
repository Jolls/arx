//go:build integration

package migrate

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

const baselineRow = "INSERT INTO schema_migrations (version_id, is_applied) VALUES (0, TRUE)"

// scratch is an empty database that exists for one test.
type scratch struct {
	db  *sql.DB
	dsn string
}

// newScratch creates a database in the ARX_TEST_DSN container, runs setup in it, and drops it when the
// test ends.
func newScratch(t *testing.T, setup ...string) scratch {
	t.Helper()
	dsn := os.Getenv("ARX_TEST_DSN")
	if dsn == "" {
		t.Skip("set ARX_TEST_DSN to run integration tests")
	}
	if err := checkScratchServer(dsn); err != nil {
		t.Fatal(err)
	}
	server := openDB(t, dsn)
	// The address can be a tunnel to a real server. Only the container runs with fsync off.
	var fsync string
	if err := server.QueryRow("SHOW fsync").Scan(&fsync); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if fsync != "off" {
		t.Fatal("ARX_TEST_DSN is not the throwaway container from SQL/compose.yml (fsync is on)")
	}

	name := fmt.Sprintf("arx_migrate_test_%d", time.Now().UnixNano())
	mustExec(t, server, "CREATE DATABASE "+name)
	t.Cleanup(func() { mustExec(t, server, "DROP DATABASE "+name+" WITH (FORCE)") })

	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("ARX_TEST_DSN is not a URL")
	}
	u.Path = "/" + name
	s := scratch{db: openDB(t, u.String()), dsn: u.String()}
	for _, q := range setup {
		mustExec(t, s.db, q)
	}
	return s
}

func openDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func mustExec(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.Exec(query); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// ledgerDDL is the reference DDL of schema_migrations.
func ledgerDDL(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../SQL/schema_migrations.sql")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// run runs the command against s with files as the migrations.
func (s scratch) run(files fs.FS, args ...string) (string, error) {
	var out bytes.Buffer
	err := run(context.Background(), args, envOnly(s.dsn), strings.NewReader(""), &out, files)
	return out.String(), err
}

// tables lists the tables in s, sorted.
func (s scratch) tables(t *testing.T) []string {
	t.Helper()
	return queryAll[string](t, s.db, "SELECT table_name::text FROM information_schema.tables WHERE table_schema = 'public' ORDER BY table_name")
}

// applied lists the versions recorded in s's ledger, in the order they were applied.
func (s scratch) applied(t *testing.T) []int64 {
	t.Helper()
	return queryAll[int64](t, s.db, "SELECT version_id FROM schema_migrations WHERE is_applied ORDER BY id")
}

func queryAll[T any](t *testing.T, db *sql.DB, query string) []T {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		var v T
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// migration is a file in the format of SQL/migrations.
func migration(body string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("-- +goose Up\n-- +goose StatementBegin\n" + body + "\n-- +goose StatementEnd\n")}
}

func assertEqual[T comparable](t *testing.T, what string, got, want []T) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestIntegration_UpAppliesPending(t *testing.T) {
	s := newScratch(t, ledgerDDL(t), baselineRow)
	files := fstest.MapFS{
		"20260101000000_1_one.sql": migration("CREATE TABLE one (id int);\nDO $$ BEGIN RAISE NOTICE 'filled % rows', 3; END $$;"),
		"20260102000000_2_two.sql": migration("ALTER TABLE one RENAME TO two;"), // needs the first
	}

	out, err := s.run(files, "status")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if n := strings.Count(out, "pending "); n != 2 {
		t.Errorf("status lists %d pending, want 2: %q", n, out)
	}
	assertEqual(t, "tables after status", s.tables(t), []string{"schema_migrations"})

	out, err = s.run(files, "up", "--yes")
	if err != nil {
		t.Fatalf("up: %v", err)
	}
	for _, want := range []string{"20260101000000_1_one.sql", "20260102000000_2_two.sql", "NOTICE: filled 3 rows\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("up output %q, want it to contain %q", out, want)
		}
	}
	assertEqual(t, "tables", s.tables(t), []string{"schema_migrations", "two"})
	assertEqual(t, "ledger", s.applied(t), []int64{0, 20260101000000, 20260102000000})

	out, err = s.run(files, "up", "--yes")
	if err != nil || !strings.Contains(out, "No pending migrations.") {
		t.Errorf("second up = %q, %v, want no pending migrations", out, err)
	}
	assertEqual(t, "ledger after the second up", s.applied(t), []int64{0, 20260101000000, 20260102000000})
}

func TestIntegration_UpStopsAtFailedMigration(t *testing.T) {
	s := newScratch(t, ledgerDDL(t), baselineRow)
	out, err := s.run(fstest.MapFS{
		"20260101000000_1_one.sql":   migration("CREATE TABLE one (id int);"),
		"20260102000000_2_two.sql":   migration("CREATE TABLE two (id int);\nDO $$ BEGIN RAISE EXCEPTION 'orphaned rows'; END $$;"),
		"20260103000000_3_three.sql": migration("CREATE TABLE three (id int);"),
	}, "up", "--yes")

	if err == nil || !strings.Contains(err.Error(), "orphaned rows") || !strings.Contains(err.Error(), "20260102000000") {
		t.Errorf("err = %v, want the failed migration's version and message", err)
	}
	if !strings.Contains(out, "20260101000000_1_one.sql") {
		t.Errorf("output %q does not report the migration applied before the failure", out)
	}
	if strings.Contains(out, "two.sql") || strings.Contains(out, "three.sql") || strings.Contains(out, "No pending") {
		t.Errorf("output %q reports more than the first migration", out)
	}
	assertEqual(t, "tables", s.tables(t), []string{"one", "schema_migrations"})
	assertEqual(t, "ledger", s.applied(t), []int64{0, 20260101000000})
}

func TestIntegration_RefusesUnpreparedLedger(t *testing.T) {
	files := fstest.MapFS{"20260101000000_1_one.sql": migration("CREATE TABLE one (id int);")}
	for _, c := range []struct {
		name   string
		setup  []string
		want   string
		tables []string
	}{
		{"no schema_migrations table", nil, "load SQL/schema_migrations.sql first", nil},
		{"no baseline row", []string{ledgerDDL(t)}, "no baseline row", []string{"schema_migrations"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newScratch(t, c.setup...)
			for _, args := range [][]string{{"status"}, {"up", "--yes"}} {
				if _, err := s.run(files, args...); err == nil || !strings.Contains(err.Error(), c.want) {
					t.Errorf("%s: err = %v, want it to contain %q", args[0], err, c.want)
				}
			}
			assertEqual(t, "tables", s.tables(t), c.tables)
		})
	}
}
