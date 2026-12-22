//go:build integration

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// backupCSVs runs SettingsBackup and returns every entry's raw text and parsed records.
func backupCSVs(t *testing.T, h *Handler) (map[string]string, map[string][][]string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.SettingsBackup(rec, httptest.NewRequest(http.MethodGet, "/settings/backup", nil))
	assertStatus(t, "SettingsBackup", rec, http.StatusOK)
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	raw, records := map[string]string{}, map[string][][]string{}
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
		name := strings.TrimSuffix(f.Name, ".csv")
		raw[name] = string(b)
		if records[name], err = csv.NewReader(bytes.NewReader(b)).ReadAll(); err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
	}
	return raw, records
}

// queryStrings returns a one-column query's values.
func queryStrings(t *testing.T, h *Handler, query string, args ...any) []string {
	t.Helper()
	rows, err := h.queryContext(context.Background(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// csvRow returns the record whose first column is key, as column name -> cell.
func csvRow(t *testing.T, records [][]string, key string) map[string]string {
	t.Helper()
	for _, r := range records[1:] {
		if r[0] == key {
			row := map[string]string{}
			for i, col := range records[0] {
				row[col] = r[i]
			}
			return row
		}
	}
	t.Fatalf("no row %q", key)
	return nil
}

func TestIntegration_SettingsBackup_ColumnsAndRowCounts(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	_, records := backupCSVs(t, h)

	for _, table := range backupNames {
		cols := queryStrings(t, h, `SELECT column_name::text FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`, table)
		if table == "users" {
			cols = slices.DeleteFunc(cols, func(c string) bool { return c == "password_hash" })
		}
		want := countRows(t, h, ctx, table)
		if table == "app_config" {
			want = 0
			for _, k := range queryStrings(t, h, `SELECT setting_key FROM app_config`) {
				if !strings.HasPrefix(strings.ToLower(k), "secret_") {
					want++
				}
			}
		}
		got := records[table]
		if len(got) == 0 {
			t.Errorf("%s: no header", table)
			continue
		}
		if !slices.Equal(got[0], cols) {
			t.Errorf("%s header = %v, want %v", table, got[0], cols)
		}
		if len(got)-1 != want {
			t.Errorf("%s: %d rows, want %d", table, len(got)-1, want)
		}
	}
}

// TestIntegration_SettingsBackup_CellText pins how each column type is written.
func TestIntegration_SettingsBackup_CellText(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	key := smokeUniq("backup_cell_test")
	const value = "a,\"b\"\nc"
	t.Cleanup(func() { smokeExec(ctx, h, `DELETE FROM app_config WHERE setting_key=$1`, key) })
	if err := h.appConfigSet(ctx, key, value); err != nil {
		t.Fatal(err)
	}
	var updated time.Time
	if err := h.queryRowContext(ctx, `SELECT updated_at FROM app_config WHERE setting_key=$1`, key).Scan(&updated); err != nil {
		t.Fatal(err)
	}

	_, records := backupCSVs(t, h)
	row := csvRow(t, records["app_config"], key)
	if row["setting_value"] != value {
		t.Errorf("setting_value = %q, want %q", row["setting_value"], value)
	}
	if want := fmt.Sprintf("%v", updated); row["updated_at"] != want {
		t.Errorf("updated_at = %q, want %q", row["updated_at"], want)
	}
	part := csvRow(t, records["part"], "3001")
	for col, want := range map[string]string{
		"part_number": "RAW-1001", "current_cost": "2.50000000", "is_active": "true",
		"default_supplier_id": "1001", "reorder_min": "",
	} {
		if part[col] != want {
			t.Errorf("part 3001 %s = %q, want %q", col, part[col], want)
		}
	}
}

// TestIntegration_SettingsBackup_NoSecrets: no secret_ app_config row (any casing) and no
// password hash reaches any file, while look-alike keys stay.
func TestIntegration_SettingsBackup_NoSecrets(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	secrets := []string{smokeUniq("secret_bk"), strings.ToUpper(smokeUniq("secret_bk")), smokeUniq("Secret_Bk")}
	kept := []string{smokeUniq("mysecret_bk"), smokeUniq("secretx_bk"), smokeUniq(" secret_bk")}
	all := append(slices.Clone(secrets), kept...)
	t.Cleanup(func() {
		for _, k := range all {
			smokeExec(ctx, h, `DELETE FROM app_config WHERE setting_key=$1`, k)
		}
	})
	for _, k := range all {
		if err := h.appConfigSet(ctx, k, "VALUE-OF-"+k); err != nil {
			t.Fatal(err)
		}
	}
	hashes := queryStrings(t, h, `SELECT password_hash FROM users`)
	if len(hashes) == 0 {
		t.Fatal("no seeded users")
	}

	raw, records := backupCSVs(t, h)
	for name, text := range raw {
		for _, s := range append(slices.Clone(secrets), hashes...) {
			if strings.Contains(text, s) {
				t.Errorf("%s.csv carries %q", name, s)
			}
		}
	}
	for _, k := range kept {
		if got := csvRow(t, records["app_config"], k)["setting_value"]; got != "VALUE-OF-"+k {
			t.Errorf("app_config %q = %q, want it kept", k, got)
		}
	}
}
