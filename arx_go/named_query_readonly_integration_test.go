//go:build integration

package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	arxdb "arx/internal/db"
)

// execQuery must run on the read-only handle: a SELECT calling a write-capable
// function passes isSafeQuery but the database refuses it. A least-privilege app login
// (no USAGE on the sequence) is refused with "permission denied" before the read-only check.
func TestIntegration_ExecQuery_RefusesWritesAtDB(t *testing.T) {
	h := liveHandler(t)

	const q = "SELECT nextval(pg_get_serial_sequence('part', 'id'))"
	if !isSafeQuery(q) {
		t.Fatal("test query should pass isSafeQuery")
	}
	_, err := h.execQuery(context.Background(), q, "single", nil)
	if err == nil || !(strings.Contains(err.Error(), "read-only") || strings.Contains(err.Error(), "permission denied")) {
		t.Fatalf("execQuery err = %v, want read-only transaction or permission refusal", err)
	}
}

// TestIntegration_RunNamedQuery_SingleResult exercises the "single" result-type
// path against a self-created part + primary attachment fixture, rather than
// relying on seeded rows that could drift.
func TestIntegration_RunNamedQuery_SingleResult(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	pn := fmt.Sprintf("ITEST-807-%d", time.Now().UnixNano())
	partID := seedPartRow(t, h, ctx, partSeed{pn, map[string]any{"description": "807 test part", "is_active": true}})
	defer smokeExec(ctx, h, "DELETE FROM part WHERE id=$1", partID)

	var attID int
	insertAtt := `INSERT INTO part_attachment (part_id, file_name, category, sort_order, is_active) VALUES ($1, $2, $3, 1, TRUE) RETURNING id`
	if err := h.queryRowContext(ctx, insertAtt, partID, "drawing.pdf", "Drawing").Scan(&attID); err != nil {
		t.Fatalf("seed attachment: %v", err)
	}
	defer smokeExec(ctx, h, "DELETE FROM part_attachment WHERE id=$1", attID)

	if _, err := h.execContext(ctx,
		`UPDATE part SET primary_attachment_id=$1 WHERE id=$2`, attID, partID); err != nil {
		t.Fatalf("set primary attachment: %v", err)
	}
	// Clear primary_attachment_id before the attachment is deleted below (FK_part_primary_attachment,
	// #735) — deferred after the attachment-delete defer so it runs first (LIFO).
	defer smokeExec(ctx, h, "UPDATE part SET primary_attachment_id=NULL WHERE id=$1", partID)

	qr, err := h.runNamedQuery(ctx, fmt.Sprintf("query:pn_primary_attachment(@pn=%s)", pn))
	if err != nil {
		t.Fatalf("runNamedQuery: %v", err)
	}
	if qr.ResultType != "single" {
		t.Errorf("ResultType = %q, want single", qr.ResultType)
	}
	if len(qr.Rows) != 1 {
		t.Fatalf("Rows = %d, want 1", len(qr.Rows))
	}
	if qr.Rows[0].Value != "drawing.pdf" || qr.Rows[0].Label != "Drawing" {
		t.Errorf("row = %+v, want {Value:drawing.pdf Label:Drawing}", qr.Rows[0])
	}
}

// TestIntegration_RunNamedQuery_ListResult_MultiColumn exercises the "list"
// multi-row/2-column path against the seeded vendor_pns_for_pn named query and
// po_line fixtures (5501/5502/5505, part_number_snapshot RAW-1001).
func TestIntegration_RunNamedQuery_ListResult_MultiColumn(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	qr, err := h.runNamedQuery(ctx, "query:vendor_pns_for_pn(@pn=RAW-1001)")
	if err != nil {
		t.Fatalf("runNamedQuery: %v", err)
	}
	if qr.ResultType != "list" {
		t.Errorf("ResultType = %q, want list", qr.ResultType)
	}
	if len(qr.Rows) < 1 {
		t.Fatal("Rows is empty, want at least 1 (seeded po_line rows for RAW-1001)")
	}
	for _, row := range qr.Rows {
		if row.Value == row.Label {
			t.Errorf("row %+v: Value == Label, want distinct vendor_part_number/description columns", row)
		}
	}
}

// TestIntegration_RunNamedQuery_NoRowsIsNotError confirms zero matches is
// success (empty Rows), not an error.
func TestIntegration_RunNamedQuery_NoRowsIsNotError(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	qr, err := h.runNamedQuery(ctx, "query:parts_matching(@pattern=ZZZ-NO-MATCH-%)")
	if err != nil {
		t.Fatalf("runNamedQuery: %v", err)
	}
	if len(qr.Rows) != 0 {
		t.Errorf("Rows = %d, want 0", len(qr.Rows))
	}
}

// TestIntegration_RunNamedQuery_UnknownName confirms an unregistered name
// surfaces a "not found" error.
func TestIntegration_RunNamedQuery_UnknownName(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	_, err := h.runNamedQuery(ctx, "query:does_not_exist_xyz(@x=1)")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("err = %v, want error containing \"not found\"", err)
	}
}

// TestIntegration_RunNamedQuery_StaleSpecNomParamRename is the regression test
// for the production incident documented in
// migrate_max_subbatch_result_param_rename.sql (archive/release-0.7 tag): a named_queries
// row's stored SQL was renamed to a new param name, but a spec_nom usage string
// elsewhere still referenced the old name. parseQuerySpec builds its param map
// from the spec_nom text, not from named_queries.params, so this produces a
// runtime "Must declare the scalar variable" error rather than being caught at
// parse time. This test reproduces that failure mode directly against a
// throwaway named_queries row (not the real max_subbatch_result row).
func TestIntegration_RunNamedQuery_StaleSpecNomParamRename(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	name := fmt.Sprintf("itest_stale_param_%d", time.Now().UnixNano())
	if _, err := h.execContext(ctx,
		`INSERT INTO named_queries (name, sql, params, result_type, is_active) VALUES ($1, $2, $3, 'single', TRUE)`,
		name, "SELECT 1 AS val WHERE @new_param = @new_param", "new_param",
	); err != nil {
		t.Fatalf("seed named_queries row: %v", err)
	}
	defer smokeExec(ctx, h, "DELETE FROM named_queries WHERE name=$1", name)

	_, err := h.runNamedQuery(ctx, fmt.Sprintf("query:%s(@old_param=1)", name))
	if err == nil {
		t.Fatal("expected an error from the stale param-name mismatch, got nil")
	}
	if !strings.Contains(err.Error(), `column "new_param" does not exist`) {
		t.Errorf("err = %v, want an error containing `column \"new_param\" does not exist`", err)
	}
}

// TestIntegration_APINamedQuery_EndToEnd covers the HTTP handler wrapper's
// happy path against a seeded named query.
func TestIntegration_APINamedQuery_EndToEnd(t *testing.T) {
	h := liveHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/api/named-query?spec="+url.QueryEscape("query:parts_matching(@pattern=RAW-%)"), nil)
	rec := httptest.NewRecorder()
	h.APINamedQuery(rec, req)

	assertStatus(t, "APINamedQuery", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"rows"`) {
		t.Errorf("body missing \"rows\" key: %s", rec.Body.String())
	}
}

// Every seeded named query runs cleanly on Postgres with string-bound args
// (incl. INTEGER/DATE comparisons), and the #28 edge cases hold: an extra
// unreferenced param is not bound, an empty/DMY-ambiguous record_date doesn't
// error in max_subbatch_result.
func TestIntegration_SeededNamedQueries_Postgres(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	cases := []struct {
		spec     string
		nonEmpty bool
	}{
		{"query:fil_category_for_pn(@pn=BUY-1001)", false},
		{"query:parts_matching(@pattern=RAW-%)", true},
		{"query:pos_for_pn(@pn=RAW-1001)", true},
		{"query:bom_pn_by_item(@pn=ASM-1001,@item=1)", true},
		{"query:pn_primary_attachment(@pn=BUY-1001)", true},
		{"query:form_primary_attachment(@pnid=3002)", true},
		{"query:recent_serial_numbers_for_form(@form_id=6001)", true},
		{"query:max_subbatch_result(@form_row_id=6103,@record_date=12/31/2099)", true},
		{"query:vendor_pns_for_pn(@pn=RAW-1001)", true},
		{"query:revision_for_pn(@pn=RAW-1001)", true},
		{"query:revision_for_pn(@pn=RAW-1001,@unused=1)", true},
		{"query:max_subbatch_result(@form_row_id=6103,@record_date=)", false},
	}
	for _, c := range cases {
		res, err := h.runNamedQuery(ctx, c.spec)
		if err != nil {
			t.Errorf("%s: %v", c.spec, err)
			continue
		}
		if c.nonEmpty && (len(res.Rows) == 0 || res.Values() == "") {
			t.Errorf("%s: got no rows/values, want non-empty", c.spec)
		}
	}

	// DateStyle independence: under DMY, CAST('01/13/2026' AS DATE) fails
	// (month 13). SET is per-session, so pin one connection.
	var sqlText string
	if err := h.queryRowContext(ctx, `SELECT sql FROM named_queries WHERE name = 'max_subbatch_result'`).Scan(&sqlText); err != nil {
		t.Fatalf("load max_subbatch_result: %v", err)
	}
	conn, err := h.DB().Conn(ctx)
	if err != nil {
		t.Fatalf("pin conn: %v", err)
	}
	defer conn.Close()
	defer conn.ExecContext(ctx, `RESET DateStyle`)
	if _, err := conn.ExecContext(ctx, `SET DateStyle = 'ISO, DMY'`); err != nil {
		t.Fatalf("set DateStyle: %v", err)
	}
	var maxResult sql.NullInt64
	if err := conn.QueryRowContext(ctx, arxdb.RewriteNamedParams(sqlText, []string{"form_row_id", "record_date"}),
		"6103", "01/13/2026").Scan(&maxResult); err != nil {
		t.Errorf("max_subbatch_result under DateStyle DMY: %v", err)
	}
}

// The named-query JSON endpoints' exact bytes (#580 B5#7 drops their local row types).
func TestIntegration_NamedQueryJSON_Bytes(t *testing.T) {
	h := liveHandler(t)
	for _, c := range []struct{ where, want string }{
		{"id = 3005", `{"result_type":"list","rows":[{"value":"ASM-1001","label":"Skyrunner Standard Drone (Serialized)"}]}` + "\n"},
		{"id = -1", `{"result_type":"list","rows":null}` + "\n"},
	} {
		rec := httptest.NewRecorder()
		h.SettingsNamedQueryTest(rec, postForm("/settings/named-queries/test", url.Values{
			"sql": {"SELECT part_number, description FROM part WHERE " + c.where}}))
		if rec.Body.String() != c.want {
			t.Errorf("SettingsNamedQueryTest(%s) = %q, want %q", c.where, rec.Body.String(), c.want)
		}
	}
	rec := httptest.NewRecorder()
	h.APINamedQuery(rec, httptest.NewRequest(http.MethodGet,
		"/api/named-query?spec="+url.QueryEscape("query:parts_matching(@pattern=ASM-1001)"), nil))
	if want := `{"result_type":"list","rows":[{"value":"ASM-1001","label":"ASM-1001"}]}` + "\n"; rec.Body.String() != want ||
		rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("APINamedQuery = %q (Content-Type %q), want %q", rec.Body.String(), rec.Header().Get("Content-Type"), want)
	}
}

func TestIntegration_PartsNextNumber_Bytes(t *testing.T) {
	h := liveHandler(t)
	rec := httptest.NewRecorder()
	h.PartsNextNumber(rec, httptest.NewRequest(http.MethodGet, "/api/parts/next-number", nil))
	if !regexp.MustCompile(`^\{"suggestion":"\d+"\}\n$`).MatchString(rec.Body.String()) ||
		rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("PartsNextNumber = %q, Content-Type %q", rec.Body.String(), rec.Header().Get("Content-Type"))
	}
}
