package main

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestAPINamedQuery_BadSpecPrefix(t *testing.T) {
	h := testHandler()

	req := httptest.NewRequest(http.MethodGet, "/api/named-query?spec=badprefix:foo", nil)
	rec := httptest.NewRecorder()
	h.APINamedQuery(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

// fakeRows is a rowScanner over fixed string rows; nil is SQL NULL. scanErrAt fails that
// row's Scan (1-based, 0 = never); err is what Err() reports.
type fakeRows struct {
	rows      [][]*string
	i         int
	scanErrAt int
	err       error
}

func (f *fakeRows) Next() bool { f.i++; return f.i <= len(f.rows) }
func (f *fakeRows) Err() error { return f.err }
func (f *fakeRows) Scan(dest ...any) error {
	if f.i == f.scanErrAt {
		return errors.New("boom")
	}
	for j, v := range f.rows[f.i-1] {
		ns := dest[j].(*sql.NullString)
		*ns = sql.NullString{}
		if v != nil {
			*ns = sql.NullString{String: *v, Valid: true}
		}
	}
	return nil
}

func sp(s string) *string { return &s }

func TestScanQueryRows_Characterization(t *testing.T) {
	for _, c := range []struct {
		name       string
		rows       [][]*string
		ncols      int
		resultType string
		want       []QueryRow
	}{
		{"one column: label is the value", [][]*string{{sp("a")}, {sp("b")}}, 1, "list",
			[]QueryRow{{"a", "a"}, {"b", "b"}}},
		{"two columns: label is column 2", [][]*string{{sp("a"), sp("Alpha")}}, 2, "list",
			[]QueryRow{{"a", "Alpha"}}},
		{"empty or NULL label falls back to the value", [][]*string{{sp("a"), sp("")}, {sp("b"), nil}}, 2, "list",
			[]QueryRow{{"a", "a"}, {"b", "b"}}},
		{"empty or NULL value is skipped", [][]*string{{nil}, {sp("")}, {sp("c")}}, 1, "list",
			[]QueryRow{{"c", "c"}}},
		{"single stops after the first kept row", [][]*string{{nil}, {sp("a")}, {sp("b")}}, 1, "single",
			[]QueryRow{{"a", "a"}}},
	} {
		got, err := scanQueryRows(&fakeRows{rows: c.rows}, c.ncols, c.resultType)
		if err != nil || got.ResultType != c.resultType || !slices.Equal(got.Rows, c.want) {
			t.Errorf("%s: got %+v, %v; want rows %+v", c.name, got, err, c.want)
		}
	}
	if _, err := scanQueryRows(&fakeRows{err: errors.New("pool closed")}, 1, "list"); err == nil {
		t.Error("Err() set: want an error")
	}
}

// #580 B5#12: a Scan error is returned, not a silently dropped row.
func TestScanQueryRows_ScanErrorReturned(t *testing.T) {
	for _, at := range []int{1, 2} {
		got, err := scanQueryRows(&fakeRows{rows: [][]*string{{sp("a")}, {sp("b")}}, scanErrAt: at}, 1, "list")
		if err == nil || !strings.Contains(err.Error(), "boom") || got.Rows != nil {
			t.Errorf("scan error on row %d: got %+v, %v; want an error wrapping boom and no rows", at, got, err)
		}
	}
}
