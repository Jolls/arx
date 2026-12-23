//go:build integration

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// saveCase is a POST that writes n child rows. setup builds the parent rows and registers its cleanup; it
// returns the request and a check of what the save stored.
type saveCase struct {
	name, pattern string
	handler       func(*Handler) http.HandlerFunc
	setup         func(t *testing.T, h *Handler, n int) (target string, vals url.Values, check func(t *testing.T, rec *httptest.ResponseRecorder))
}

const saveFewRows, saveManyRows = 5, 40

// TestIntegration_SavesIndependentOfRowCount is TestIntegration_RoundTripsIndependentOfRowCount for saves
// (#646): each action runs the same number of statements for 5 rows and for 40, and stores them all.
func TestIntegration_SavesIndependentOfRowCount(t *testing.T) {
	h := liveHandler(t)
	admin, err := h.userByID(context.Background(), seedAdminUserID)
	if err != nil {
		t.Fatalf("load seeded admin: %v", err)
	}
	for _, c := range saveCases() {
		t.Run(c.name, func(t *testing.T) {
			count := func(n int) int {
				target, vals, check := c.setup(t, h, n)
				st := &sqlStats{}
				mux := http.NewServeMux()
				mux.HandleFunc("POST "+c.pattern, c.handler(h))
				req := postForm(target, vals)
				ctx := context.WithValue(req.Context(), ctxUserKey, admin)
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req.WithContext(context.WithValue(ctx, ctxSQLStatsKey, st)))
				check(t, rec)
				return st.queries
			}
			few, many := count(saveFewRows), count(saveManyRows)
			t.Logf("[PROFILE] %s: %d statements", c.name, many)
			if few == 0 {
				t.Fatal("no statements counted")
			}
			if err := checkRoundTripGrowth(c.name, few, many); err != nil {
				t.Error(err)
			}
		})
	}
}

func saveCases() []saveCase {
	return recordSaveCases()
}

func saveText(t *testing.T, h *Handler, q string, args ...any) string {
	t.Helper()
	var s string
	if err := h.queryRowContext(context.Background(), q, args...).Scan(&s); err != nil {
		t.Fatalf("%v\n%s", err, q)
	}
	return s
}

func wantRedirect(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusSeeOther && rec.Code != http.StatusFound {
		t.Fatalf("status %d, want a redirect. body: %s", rec.Code, rec.Body.String())
	}
}

// saveForm creates a form with n steps whose step order is the reverse of their ids, so a write that ignores
// the order shows. order is the step ids as stored in test_order.
func saveForm(t *testing.T, h *Handler, n int) (formID int, order []string) {
	t.Helper()
	ctx := context.Background()
	base := smokeUniq("ITEST-SAVE")
	t.Cleanup(func() {
		const forms = `(SELECT f.id FROM form f JOIN part p ON p.id = f.part_number_id WHERE p.part_number LIKE $1)`
		const recs = `(SELECT id FROM form_record WHERE form_id IN ` + forms + `)`
		for _, q := range []string{
			`DELETE FROM record_event_results WHERE event_id IN (SELECT id FROM record_events WHERE form_record_id IN ` + recs + `)`,
			`DELETE FROM record_events WHERE form_record_id IN ` + recs,
			`DELETE FROM result WHERE form_record_id IN ` + recs,
			`DELETE FROM form_record WHERE form_id IN ` + forms,
			`DELETE FROM form_row_history WHERE form_row_id IN (SELECT id FROM form_row WHERE form_id IN ` + forms + `)`,
			`DELETE FROM form_row WHERE form_id IN ` + forms,
			`DELETE FROM form WHERE id IN ` + forms,
			`DELETE FROM part WHERE part_number LIKE $1`,
		} {
			smokeExec(ctx, h, q, base+"%")
		}
	})
	part := seedPartRow(t, h, ctx, partSeed{base, map[string]any{"category": "FORM"}})
	formID = scaleScan(t, h, `INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1,'',FALSE,TRUE) RETURNING id`, part)
	for k := range n {
		id := scaleScan(t, h, `INSERT INTO form_row (form_id, type, parameter, spec_min, spec_max, archived) VALUES ($1,0,$2,'1','9',FALSE) RETURNING id`,
			formID, fmt.Sprintf("Step %d", k+1))
		order = append([]string{strconv.Itoa(id)}, order...)
	}
	scaleExec(t, h, `UPDATE form SET test_order=$1 WHERE id=$2`, strings.Join(order, ","), formID)
	return formID, order
}

// saveRecord creates a record of the form through the app and returns its id.
func saveRecord(t *testing.T, h *Handler, formID int) int {
	t.Helper()
	rec := httptest.NewRecorder()
	h.CreateRecord(rec, withID(postForm("/x", url.Values{"serial_number": {smokeUniq("SN")}}), formID))
	wantRedirect(t, rec)
	id, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rec.Header().Get("Location"), "/records/"), "/edit"))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func recordSaveCases() []saveCase {
	const resultOrder = `SELECT COALESCE(string_agg(form_row_id::text, ',' ORDER BY id), '') FROM result WHERE form_record_id=$1`
	// Step i gets result i mod 12 (so some fail against 1..9) and comment "c<id>".
	submitted := func(order []string) url.Values {
		vals := url.Values{}
		for i, id := range order {
			vals.Set("result_"+id, strconv.Itoa(i%12))
			vals.Set("comment_"+id, "c"+id)
		}
		return vals
	}
	checkResults := func(h *Handler, recordID, n int) func(*testing.T, *httptest.ResponseRecorder) {
		return func(t *testing.T, rec *httptest.ResponseRecorder) {
			wantRedirect(t, rec)
			if got := scaleScan(t, h, `SELECT COUNT(*)::int FROM result WHERE form_record_id=$1 AND comment = 'c' || form_row_id
				AND pass_fail = (result::int BETWEEN 1 AND 9) AND spec_min = '1'`, recordID); got != n {
				t.Errorf("%d results stored as entered, want %d", got, n)
			}
		}
	}
	return []saveCase{
		{
			name: "create record", pattern: "/forms/{id}/records", handler: func(h *Handler) http.HandlerFunc { return h.CreateRecord },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, func(*testing.T, *httptest.ResponseRecorder)) {
				formID, order := saveForm(t, h, n)
				return fmt.Sprintf("/forms/%d/records", formID), url.Values{"serial_number": {"S1"}}, func(t *testing.T, rec *httptest.ResponseRecorder) {
					wantRedirect(t, rec)
					recordID := scaleScan(t, h, `SELECT id FROM form_record WHERE form_id=$1`, formID)
					if got := saveText(t, h, resultOrder, recordID); got != strings.Join(order, ",") {
						t.Errorf("result rows by id = %s, want the step order %v", got, order)
					}
				}
			},
		},
		{
			name: "save record, every result changed", pattern: "/records/{id}/edit", handler: func(h *Handler) http.HandlerFunc { return h.SaveResults },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, func(*testing.T, *httptest.ResponseRecorder)) {
				formID, order := saveForm(t, h, n)
				recordID := saveRecord(t, h, formID)
				return fmt.Sprintf("/records/%d/edit", recordID), submitted(order), checkResults(h, recordID, n)
			},
		},
		{
			name: "save record without result rows", pattern: "/records/{id}/edit", handler: func(h *Handler) http.HandlerFunc { return h.SaveResults },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, func(*testing.T, *httptest.ResponseRecorder)) {
				formID, order := saveForm(t, h, n)
				recordID := saveRecord(t, h, formID)
				scaleExec(t, h, `DELETE FROM result WHERE form_record_id=$1`, recordID)
				return fmt.Sprintf("/records/%d/edit", recordID), submitted(order), checkResults(h, recordID, n)
			},
		},
		{
			name: "complete record", pattern: "/records/{id}/lock", handler: func(h *Handler) http.HandlerFunc { return h.LockRecord },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, func(*testing.T, *httptest.ResponseRecorder)) {
				formID, order := saveForm(t, h, n)
				recordID := saveRecord(t, h, formID)
				return fmt.Sprintf("/records/%d/lock", recordID), nil, func(t *testing.T, rec *httptest.ResponseRecorder) {
					wantRedirect(t, rec)
					got := saveText(t, h, `SELECT COALESCE(string_agg(s.form_row_id::text, ',' ORDER BY s.id), '') FROM record_event_results s
						JOIN record_events e ON e.id = s.event_id WHERE e.form_record_id=$1`, recordID)
					if got != strings.Join(order, ",") {
						t.Errorf("snapshot by id = %s, want the step order %v", got, order)
					}
				}
			},
		},
		{
			name: "duplicate form", pattern: "/forms/{id}/duplicate", handler: func(h *Handler) http.HandlerFunc { return h.CreateDuplicate },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, func(*testing.T, *httptest.ResponseRecorder)) {
				formID, _ := saveForm(t, h, n)
				target := scaleScan(t, h, `INSERT INTO part (part_number, category) SELECT p.part_number || '-D', 'FORM'
					FROM form f JOIN part p ON p.id = f.part_number_id WHERE f.id=$1 RETURNING id`, formID)
				// An id that isn't one of the form's steps is skipped.
				scaleExec(t, h, `UPDATE form SET test_order = test_order || ',999999999' WHERE id=$1`, formID)
				return fmt.Sprintf("/forms/%d/duplicate", formID), url.Values{"pnid": {strconv.Itoa(target)}}, func(t *testing.T, rec *httptest.ResponseRecorder) {
					wantRedirect(t, rec)
					const params = `SELECT COALESCE(string_agg(s.parameter, ',' ORDER BY o.n), '') FROM form f
						CROSS JOIN LATERAL unnest(string_to_array(f.test_order, ',')) WITH ORDINALITY AS o(id, n)
						JOIN form_row s ON s.id = o.id::int AND s.form_id = f.id WHERE f.part_number_id = `
					got := saveText(t, h, params+`$1`, target)
					want := saveText(t, h, params+`(SELECT part_number_id FROM form WHERE id=$1)`, formID)
					if got != want || strings.Count(got, ",") != n-1 {
						t.Errorf("copied steps in order = %s, want %s", got, want)
					}
				}
			},
		},
		{
			// n steps with a changed definition, n added to the form since, n archived without a value.
			name: "update record to latest", pattern: "/records/{id}/resync", handler: func(h *Handler) http.HandlerFunc { return h.ResyncRecord },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, func(*testing.T, *httptest.ResponseRecorder)) {
				formID, order := saveForm(t, h, 3*n)
				recordID := saveRecord(t, h, formID)
				refresh, added, archived := order[:n], order[n:2*n], order[2*n:]
				scaleExec(t, h, `UPDATE result SET result='10' WHERE form_record_id=$1`, recordID)
				scaleExec(t, h, `UPDATE result SET result=NULL WHERE form_record_id=$1 AND form_row_id IN (`+strings.Join(archived, ",")+`)`, recordID)
				scaleExec(t, h, `DELETE FROM result WHERE form_record_id=$1 AND form_row_id IN (`+strings.Join(added, ",")+`)`, recordID)
				scaleExec(t, h, `UPDATE form_row SET parameter='new ' || id, spec_max='20' WHERE form_id=$1`, formID)
				scaleExec(t, h, `UPDATE form_row SET archived=TRUE WHERE id IN (`+strings.Join(archived, ",")+`)`)
				return fmt.Sprintf("/records/%d/resync", recordID), nil, func(t *testing.T, rec *httptest.ResponseRecorder) {
					wantRedirect(t, rec)
					if got := scaleScan(t, h, `SELECT COUNT(*)::int FROM result WHERE form_record_id=$1 AND parameter = 'new ' || form_row_id
						AND spec_max='20' AND result='10' AND pass_fail AND form_row_id IN (`+strings.Join(refresh, ",")+`)`, recordID); got != n {
						t.Errorf("%d rows refreshed, want %d", got, n)
					}
					got := saveText(t, h, `SELECT COALESCE(string_agg(form_row_id::text, ',' ORDER BY id), '') FROM result
						WHERE form_record_id=$1 AND result IS NULL AND parameter = 'new ' || form_row_id`, recordID)
					if got != strings.Join(added, ",") {
						t.Errorf("rows added by id = %s, want %v and no archived step", got, added)
					}
				}
			},
		},
		{
			name: "save form definition", pattern: "/forms/{id}/def/edit", handler: func(h *Handler) http.HandlerFunc { return h.SaveFormDef },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, func(*testing.T, *httptest.ResponseRecorder)) {
				formID, order := saveForm(t, h, n)
				other, otherSteps := saveForm(t, h, 1)
				vals := url.Values{"serial_prefix": {""}, "original_serial_pad": {"0"}}
				for _, id := range append(order, otherSteps[0]) { // another form's step is left alone
					vals.Set("original_parameter_"+id, "old")
					vals.Set("parameter_"+id, "changed "+id)
				}
				tokens := append([]string{}, order...)
				var added []string
				for i := range n {
					vals.Set(fmt.Sprintf("new_row[%d][parameter]", i), fmt.Sprintf("added %d", i))
					tokens = append(tokens, "new_"+strconv.Itoa(i))
					added = append(added, fmt.Sprintf("added %d", i))
				}
				vals.Set("step_order", strings.Join(tokens, ","))
				return fmt.Sprintf("/forms/%d/def/edit", formID), vals, func(t *testing.T, rec *httptest.ResponseRecorder) {
					wantRedirect(t, rec)
					// Existing steps changed ("" fields NULL, specification ""), one history row each.
					if got := scaleScan(t, h, `SELECT COUNT(*)::int FROM form_row s JOIN form_row_history hist ON hist.form_row_id = s.id
						WHERE s.form_id=$1 AND s.parameter = 'changed ' || s.id AND s.spec_min IS NULL AND s.specification = ''
						AND hist.parameter LIKE 'Step %' AND hist.changed_by <> ''`, formID); got != n {
						t.Errorf("%d steps changed with history, want %d", got, n)
					}
					got := saveText(t, h, `SELECT string_agg(s.parameter, ',' ORDER BY o.n) FROM form f
						CROSS JOIN LATERAL unnest(string_to_array(f.test_order, ',')) WITH ORDINALITY AS o(id, n)
						JOIN form_row s ON s.id = o.id::int WHERE f.id=$1 AND s.specification IS NULL`, formID)
					if got != strings.Join(added, ",") {
						t.Errorf("added steps in order = %s, want %v", got, added)
					}
					if got := saveText(t, h, `SELECT parameter FROM form_row WHERE form_id=$1`, other); got != "Step 1" {
						t.Errorf("another form's step changed to %q", got)
					}
				}
			},
		},
	}
}
