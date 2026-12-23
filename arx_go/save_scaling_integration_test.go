//go:build integration

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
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
	return slices.Concat(recordSaveCases(), lineSaveCases(), stockSaveCases())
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

// saveParts creates n parts with revision "C"; pns are their numbers in id order.
func saveParts(t *testing.T, h *Handler, n int) (ids []int, pns []string) {
	t.Helper()
	base := smokeUniq("ITEST-SAVE")
	t.Cleanup(func() {
		const parts = `(SELECT id FROM part WHERE part_number LIKE $1)`
		for _, q := range []string{
			`DELETE FROM genealogy WHERE child_lot_id IN (SELECT id FROM lot WHERE part_id IN ` + parts + `)`,
			`DELETE FROM inventory_transaction WHERE part_id IN ` + parts + ` OR build_id IN (SELECT id FROM build WHERE part_id IN ` + parts + `)`,
			`DELETE FROM build WHERE part_id IN ` + parts,
			`DELETE FROM lot WHERE part_id IN ` + parts,
			`DELETE FROM part WHERE part_number LIKE $1`,
		} {
			smokeExec(context.Background(), h, q, base+"%")
		}
	})
	for k := range n {
		pns = append(pns, fmt.Sprintf("%s-%d", base, k))
		ids = append(ids, seedPartRow(t, h, context.Background(), partSeed{pns[k], map[string]any{"category": "BUY", "revision": "C"}}))
	}
	return ids, pns
}

// saveBOM creates an assembly with n lines of qty 1..n.
func saveBOM(t *testing.T, h *Handler, n int) (parent int, lineIDs, components []int, pns []string) {
	t.Helper()
	components, pns = saveParts(t, h, n)
	parents, _ := saveParts(t, h, 1)
	parent = parents[0]
	scaleExec(t, h, `UPDATE part SET category='ASM' WHERE id=$1`, parent)
	t.Cleanup(func() { smokeExec(context.Background(), h, `DELETE FROM bom WHERE parent_part_id=$1`, parent) })
	for i, c := range components {
		lineIDs = append(lineIDs, scaleScan(t, h, `INSERT INTO bom (parent_part_id, component_part_id, line_number, qty) VALUES ($1,$2,$3::int,$3::int) RETURNING id`,
			parent, c, i+1))
	}
	return parent, lineIDs, components, pns
}

// saveSupplier is a seeded supplier's id.
func saveSupplier(t *testing.T, h *Handler) string {
	t.Helper()
	return saveText(t, h, `SELECT MIN(id)::text FROM company WHERE is_supplier`)
}

// setPOLine sets the fields of one PO form row, with a blank revision.
func setPOLine(vals url.Values, name string, line, partID int, pn, qty string) {
	for f, v := range map[string]string{"POLItem": strconv.Itoa(line), "POLPNPartNumber": pn, "POLRev": "", "POLDesc": "d " + pn,
		"POLQty": qty, "POLCost": "1.5", "VendorPN": "V-" + pn, "POLPNID": strconv.Itoa(partID)} {
		vals.Set(name+"["+f+"]", v)
	}
}

func lineSaveCases() []saveCase {
	type checkFunc = func(*testing.T, *httptest.ResponseRecorder)
	return []saveCase{
		{
			// n lines changed, n deleted, n added.
			name: "save BOM", pattern: "/part/{id}/bom", handler: func(h *Handler) http.HandlerFunc { return h.PartBOMSave },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, checkFunc) {
				parent, lineIDs, comps, pns := saveBOM(t, h, 2*n)
				vals := url.Values{}
				var want []string
				for i, id := range lineIDs[:n] {
					name := fmt.Sprintf("pl[%d]", id)
					vals.Set(name+"[PLItem]", strconv.Itoa(100+i))
					vals.Set(name+"[PLQty]", "2.5")
					vals.Set(name+"[PLPNID]", strconv.Itoa(comps[i]))
					want = append(want, fmt.Sprintf("%d:%d:2.50000", 100+i, comps[i]))
				}
				for _, id := range lineIDs[n:] {
					vals.Add("delete_pl[]", strconv.Itoa(id))
				}
				for i := range n { // the part number is typed, not picked
					name := fmt.Sprintf("new_pl[%d]", i)
					vals.Set(name+"[PLItem]", "7")
					vals.Set(name+"[PLQty]", strconv.Itoa(i+1))
					vals.Set(name+"[PLPartNumber]", pns[n+i])
					want = append(want, fmt.Sprintf("7:%d:%d.00000", comps[n+i], i+1))
				}
				_, otherLines, _, _ := saveBOM(t, h, 1) // another part's line is left alone
				vals.Add("delete_pl[]", strconv.Itoa(otherLines[0]))
				return fmt.Sprintf("/part/%d/bom", parent), vals, func(t *testing.T, rec *httptest.ResponseRecorder) {
					wantRedirect(t, rec)
					got := saveText(t, h, `SELECT string_agg(line_number || ':' || component_part_id || ':' || qty, ',' ORDER BY id) FROM bom WHERE parent_part_id=$1`, parent)
					if got != strings.Join(want, ",") {
						t.Errorf("BOM by id = %s\nwant %v", got, want)
					}
					if scaleScan(t, h, `SELECT COUNT(*)::int FROM bom WHERE id=$1`, otherLines[0]) != 1 {
						t.Error("another part's BOM line was deleted")
					}
				}
			},
		},
		{
			name: "BOM paste preview", pattern: "/part/{id}/bom/preview", handler: func(h *Handler) http.HandlerFunc { return h.PartBOMPastePreview },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, checkFunc) {
				parent, _, _, pns := saveBOM(t, h, n)
				paste := strings.Join(pns, "\t99\n") + "\t99\nNO-SUCH-PART\t1"
				return fmt.Sprintf("/part/%d/bom/preview", parent), url.Values{"paste_text": {paste}}, func(t *testing.T, rec *httptest.ResponseRecorder) {
					if got := strings.Count(rec.Body.String(), `data-status="update"`); rec.Code != http.StatusOK || got != n {
						t.Errorf("status %d with %d update rows, want 200 with %d", rec.Code, got, n)
					}
				}
			},
		},
		{
			name: "create PO", pattern: "/pos", handler: func(h *Handler) http.HandlerFunc { return h.POCreate },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, checkFunc) {
				ids, pns := saveParts(t, h, n)
				vals := url.Values{"supplier_id": {saveSupplier(t, h)}, "tax1": {"0.25"}}
				var want []string
				for i := range n { // line numbers run against the row order
					setPOLine(vals, fmt.Sprintf("new_pol[%d]", i), n-i, ids[i], pns[i], "2")
					want = append(want, fmt.Sprintf("%d:%s:C:d %s:2.00:1.50000000:V-%s:%d", n-i, pns[i], pns[i], pns[i], ids[i]))
				}
				return "/pos", vals, func(t *testing.T, rec *httptest.ResponseRecorder) {
					wantRedirect(t, rec)
					_, id := createdPONumberFromLocation(t, h, rec)
					t.Cleanup(func() { cleanupPO(context.Background(), h, id) })
					if got := saveText(t, h, savedPOLines, id); got != strings.Join(want, ",") {
						t.Errorf("lines by id = %s\nwant %v", got, want)
					}
					if got := saveText(t, h, `SELECT (total_cost = 0.25 + 3 * $2::int)::text FROM purchase_order WHERE id=$1`, id, n); got != "true" {
						t.Error("PO total isn't the lines plus tax")
					}
				}
			},
		},
		{
			// n lines changed, n deleted, n added.
			name: "save PO", pattern: "/po/{id}", handler: func(h *Handler) http.HandlerFunc { return h.POUpdate },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, checkFunc) {
				ids, pns := saveParts(t, h, 1)
				number, poID := createPO(t, h, "", url.Values{"supplier_id": {saveSupplier(t, h)}})
				vals := url.Values{"supplier_id": {saveSupplier(t, h)}}
				var want []string
				for i := range 2 * n {
					id := scaleScan(t, h, `INSERT INTO po_line (po_id, line_number, qty) VALUES ($1,$2,1) RETURNING id`, poID, i+1)
					if i >= n {
						vals.Add("delete_pol[]", strconv.Itoa(id))
						continue
					}
					setPOLine(vals, fmt.Sprintf("pol[%d]", id), 100+i, ids[0], pns[0], "3")
					want = append(want, fmt.Sprintf("%d:%s:C:d %s:3.00:1.50000000:V-%s:%d", 100+i, pns[0], pns[0], pns[0], ids[0]))
				}
				for i := range n {
					setPOLine(vals, fmt.Sprintf("new_pol[%d]", i), 200+i, ids[0], pns[0], "4")
					want = append(want, fmt.Sprintf("%d:%s:C:d %s:4.00:1.50000000:V-%s:%d", 200+i, pns[0], pns[0], pns[0], ids[0]))
				}
				return "/po/" + number, vals, func(t *testing.T, rec *httptest.ResponseRecorder) {
					wantRedirect(t, rec)
					if got := saveText(t, h, savedPOLines, poID); got != strings.Join(want, ",") {
						t.Errorf("lines by id = %s\nwant %v", got, want)
					}
				}
			},
		},
	}
}

const savedPOLines = `SELECT string_agg(line_number || ':' || part_number_snapshot || ':' || revision_snapshot || ':' || description
	|| ':' || qty || ':' || unit_cost || ':' || vendor_part_number || ':' || part_id, ',' ORDER BY id) FROM po_line WHERE po_id=$1`

// stockMatchesLedger fails when a part's cached on-hand isn't the sum of its ledger rows.
func stockMatchesLedger(t *testing.T, h *Handler, partIDs ...int) {
	t.Helper()
	for _, id := range partIDs {
		if got := saveText(t, h, `SELECT stock_on_hand || ' ' || COALESCE((SELECT SUM(qty) FROM inventory_transaction WHERE part_id = p.id), 0)
			FROM part p WHERE id=$1`, id); strings.Fields(got)[0] != strings.Fields(got)[1] {
			t.Errorf("part %d: stock and ledger sum = %s, want the same", id, got)
		}
	}
}

func stockSaveCases() []saveCase {
	type checkFunc = func(*testing.T, *httptest.ResponseRecorder)
	return []saveCase{
		{
			// A lot-tracked output; every component is lot-tracked, and the first is on two BOM lines.
			name: "build", pattern: "/part/{id}/build", handler: func(h *Handler) http.HandlerFunc { return h.PartBuildCreate },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, checkFunc) {
				parent, _, comps, _ := saveBOM(t, h, n)
				scaleExec(t, h, `INSERT INTO bom (parent_part_id, component_part_id, line_number, qty) VALUES ($1,$2,900,0.5)`, parent, comps[0])
				vals := url.Values{"qty": {"2"}}
				want := []string{fmt.Sprintf("%d:-2.00000000:issue", comps[0]), fmt.Sprintf("%d:-1.00000000:issue", comps[0])}
				for i, c := range comps {
					lot := scaleScan(t, h, `INSERT INTO lot (part_id, lot_number) VALUES ($1,'L') RETURNING id`, c)
					vals.Set(fmt.Sprintf("lot[%d]", c), strconv.Itoa(lot))
					if i > 0 {
						want = append(want, fmt.Sprintf("%d:%d.00000000:issue", c, -2*(i+1)))
					}
				}
				want = append(want, fmt.Sprintf("%d:2.00000000:receipt", parent))
				scaleExec(t, h, `UPDATE part SET tracking_mode='lot' WHERE id=$1 OR id IN (SELECT component_part_id FROM bom WHERE parent_part_id=$1)`, parent)
				return fmt.Sprintf("/part/%d/build", parent), vals, func(t *testing.T, rec *httptest.ResponseRecorder) {
					wantRedirect(t, rec)
					got := saveText(t, h, `SELECT string_agg(part_id || ':' || qty || ':' || txn_type, ',' ORDER BY id) FROM inventory_transaction
						WHERE build_id = (SELECT id FROM build WHERE part_id=$1)`, parent)
					if got != strings.Join(want, ",") {
						t.Errorf("ledger by id = %s\nwant %v", got, want)
					}
					stockMatchesLedger(t, h, append(comps, parent)...)
					// One edge per issue, from the picked lot, with the quantity consumed.
					if got := scaleScan(t, h, `SELECT COUNT(*)::int FROM genealogy g JOIN build b ON b.output_lot_id = g.child_lot_id
						JOIN inventory_transaction it ON it.build_id = b.id AND it.lot_id = g.parent_lot_id AND it.qty = -g.qty_consumed
						WHERE b.part_id=$1`, parent); got != n+1 {
						t.Errorf("%d genealogy edges match an issue, want %d", got, n+1)
					}
				}
			},
		},
		{
			// n lines of one lot-tracked part, n of an untracked one, one without a part.
			name: "receive PO", pattern: "/po/{id}/receive", handler: func(h *Handler) http.HandlerFunc { return h.POReceive },
			setup: func(t *testing.T, h *Handler, n int) (string, url.Values, checkFunc) {
				ids, _ := saveParts(t, h, 2)
				scaleExec(t, h, `UPDATE part SET tracking_mode='lot' WHERE id=$1`, ids[0])
				number, poID := createPO(t, h, "", url.Values{"supplier_id": {saveSupplier(t, h)}})
				t.Cleanup(func() { // before createPO's cleanup deletes the lines
					for _, tbl := range []string{"inventory_transaction", "lot"} {
						smokeExec(context.Background(), h, `DELETE FROM `+tbl+` WHERE po_line_id IN (SELECT id FROM po_line WHERE po_id=$1)`, poID)
					}
				})
				vals := url.Values{"txn_date": {"2026-03-04"}}
				line := func(num int, part *int, qty int) {
					id := scaleScan(t, h, `INSERT INTO po_line (po_id, line_number, part_id, qty) VALUES ($1,$2,$3,1000) RETURNING id`, poID, num, part)
					vals.Set(fmt.Sprintf("recv[%d]", id), strconv.Itoa(qty))
					vals.Set(fmt.Sprintf("vlot[%d]", id), fmt.Sprintf("V%d", num))
				}
				for i := range n {
					line(2*i+1, &ids[0], i+1)
					line(2*i+2, &ids[1], i+1)
				}
				line(2*n+1, nil, 7)
				scaleExec(t, h, `UPDATE purchase_order SET status='sent', approval_status='approved' WHERE id=$1`, poID)
				return "/po/" + number + "/receive", vals, func(t *testing.T, rec *httptest.ResponseRecorder) {
					wantRedirect(t, rec)
					if got := scaleScan(t, h, `SELECT COUNT(*)::int FROM po_line WHERE po_id=$1 AND date_received='2026-03-04'
						AND received_qty = CASE WHEN part_id IS NULL THEN 7 ELSE (line_number+1)/2 END`, poID); got != 2*n+1 {
						t.Errorf("%d lines received, want %d", got, 2*n+1)
					}
					// Every catalog line has one ledger row, in line order; a lot-tracked line's points at that line's own lot.
					got := saveText(t, h, `SELECT string_agg(l.line_number::text, ',' ORDER BY it.id) FROM inventory_transaction it
						JOIN po_line l ON l.id = it.po_line_id LEFT JOIN lot ON lot.id = it.lot_id
						WHERE l.po_id=$1 AND it.qty = l.received_qty AND it.txn_type='receipt' AND it.reference = '`+number+`' AND it.part_id = l.part_id
						AND CASE WHEN l.line_number % 2 = 0 THEN it.lot_id IS NULL
						    ELSE lot.po_line_id = l.id AND lot.part_id = l.part_id AND lot.lot_number = lot.id::text
						      AND lot.vendor_lot_number = 'V' || l.line_number AND lot.lot_description = 'PO `+number+`' END`, poID)
					var want []string
					for i := range 2 * n {
						want = append(want, strconv.Itoa(i+1))
					}
					if got != strings.Join(want, ",") {
						t.Errorf("ledger rows as expected for lines %s, want %v", got, want)
					}
					if got := saveText(t, h, `SELECT string_agg(l.line_number::text, ',' ORDER BY lot.id) FROM lot JOIN po_line l ON l.id = lot.po_line_id WHERE l.po_id=$1`, poID); strings.Count(got, ",") != n-1 || !strings.HasPrefix(got, "1,3,5,") {
						t.Errorf("lots by id are for lines %s, want one per odd line in order", got)
					}
					stockMatchesLedger(t, h, ids...)
					if got := scaleScan(t, h, `SELECT stock_on_hand::int FROM part WHERE id=$1`, ids[1]); got != n*(n+1)/2 {
						t.Errorf("stock of a part on %d lines = %d, want %d", n, got, n*(n+1)/2)
					}
				}
			},
		},
	}
}
