package settings

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"arx/internal/dbq"
)

// recordingDB keeps the text of every query and fails it.
type recordingDB struct {
	dbq.DBTX
	queries []string
}

func (d *recordingDB) QueryContext(_ context.Context, query string, _ ...any) (*sql.Rows, error) {
	d.queries = append(d.queries, query)
	return nil, errors.New("recorded")
}

// A driver may hand back a varchar as []byte; %v would render it as "[100 105 ...]" (#104).
func TestCellTextNormalizesBytes(t *testing.T) {
	for want, v := range map[string]any{"company_logo": []byte("company_logo"), "text": "text", "42": 42} {
		if got := cellText(v); got != want {
			t.Errorf("cellText(%v) = %q, want %q", v, got, want)
		}
	}
}

// app_config's credential rows are filtered by the query itself, matching any casing of the
// prefix and treating its underscore literally (#104, #119).
func TestQueryTableFiltersAppConfigSecrets(t *testing.T) {
	db := &recordingDB{}
	_, _ = New(db).QueryTable(context.Background(), BackupAppConfig)
	want := "SELECT * FROM app_config WHERE NOT starts_with(lower(setting_key), 'secret_')"
	if len(db.queries) != 1 || db.queries[0] != want {
		t.Errorf("queries = %q, want %q", db.queries, want)
	}
}

// Every table in the reference DDL must be in the backup (#267), or a restore silently loses it;
// users and app_config are exported separately and schema_migrations is the migration ledger.
func TestBackupCoversEveryTable(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "SQL", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no DDL files found (err %v)", err)
	}
	create := regexp.MustCompile(`(?im)^CREATE TABLE (?:IF NOT EXISTS )?([a-z_]+)`)
	for _, f := range files {
		if strings.HasPrefix(filepath.Base(f), "seed") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range create.FindAllStringSubmatch(string(b), -1) {
			tbl := m[1]
			if tbl == BackupUsers || tbl == BackupAppConfig || tbl == "schema_migrations" || slices.Contains(BackupTables, tbl) {
				continue
			}
			t.Errorf("table %q (%s) is not in the backup: add it to BackupTables", tbl, filepath.Base(f))
		}
	}
}

// QueryTable interpolates the table name into SQL, so anything off the allowlist must be refused
// before the db is touched (the nil db here would panic if it were reached).
func TestQueryTableRejectsUnlistedNames(t *testing.T) {
	s := New(nil)
	for _, name := range []string{"", "pg_shadow", "part; DROP TABLE part", "part --", "PART", "schema_migrations", "users "} {
		if rows, err := s.QueryTable(context.Background(), name); err == nil {
			rows.Close()
			t.Errorf("QueryTable(%q) accepted a name that is not a backup table", name)
		}
	}
}

func TestBackupTablesAreBareIdentifiers(t *testing.T) {
	ident := regexp.MustCompile(`^[a-z][a-z_]*$`)
	seen := map[string]bool{}
	for _, tbl := range append([]string{BackupUsers, BackupAppConfig}, BackupTables...) {
		if !ident.MatchString(tbl) {
			t.Errorf("backup table %q is not a bare lowercase identifier", tbl)
		}
		if seen[tbl] {
			t.Errorf("backup table %q listed twice", tbl)
		}
		seen[tbl] = true
	}
}

// midFailDriver returns one row for every table, except that bom's result breaks after two.
type midFailDriver struct{}
type midFailConn struct{}
type midFailStmt struct{ query string }
type midFailRows struct {
	n     int
	fails bool
}

func (midFailDriver) Open(string) (driver.Conn, error) { return midFailConn{}, nil }
func (midFailConn) Prepare(query string) (driver.Stmt, error) {
	return midFailStmt{query}, nil
}
func (midFailConn) Close() error              { return nil }
func (midFailConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }
func (midFailStmt) Close() error              { return nil }
func (midFailStmt) NumInput() int             { return -1 }
func (midFailStmt) Exec([]driver.Value) (driver.Result, error) {
	return nil, errors.New("no exec")
}
func (s midFailStmt) Query([]driver.Value) (driver.Rows, error) {
	return &midFailRows{fails: strings.HasSuffix(s.query, " FROM bom")}, nil
}
func (*midFailRows) Columns() []string { return []string{"id"} }
func (*midFailRows) Close() error      { return nil }
func (r *midFailRows) Next(dest []driver.Value) error {
	r.n++
	switch {
	case r.fails && r.n > 2:
		return errors.New("connection lost")
	case !r.fails && r.n > 1:
		return io.EOF
	}
	dest[0] = int64(r.n)
	return nil
}

func init() { sql.Register("settings-midfail", midFailDriver{}) }

// A read that breaks partway must be reported, keeping the rows already read and the other tables.
func TestWriteBackupReportsBrokenRead(t *testing.T) {
	db, err := sql.Open("settings-midfail", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err = New(db).WriteBackup(context.Background(), zw)
	if want := "error exporting bom: connection lost"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		got[f.Name] = string(b)
	}
	tables := append([]string{BackupUsers, BackupAppConfig}, BackupTables...)
	if len(got) != len(tables) {
		t.Errorf("zip has %d entries, want %d", len(got), len(tables))
	}
	for _, table := range tables {
		want := "id\n1\n"
		if table == "bom" {
			want = "id\n1\n2\n"
		}
		if got[table+".csv"] != want {
			t.Errorf("%s.csv = %q, want %q", table, got[table+".csv"], want)
		}
	}
}
