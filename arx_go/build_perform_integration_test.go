//go:build integration

package main

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// These pin what one build writes and in which order (#579, B2#6), through both callers: the
// Build tab (PartBuildCreate) and the record editor's build panel (SaveResults).

// undoBuilds registers a cleanup that deletes every build the test ran, with its ledger rows,
// genealogy and output lot, and recomputes the cached stock. Call it before seeding a record that
// will link to the build, so the record is deleted first.
func undoBuilds(t *testing.T, h *Handler) {
	t.Helper()
	var before int
	wScan(t, h, `SELECT COALESCE(MAX(id),0) FROM build`, nil, &before)
	t.Cleanup(func() {
		repExec(t, h, `DELETE FROM genealogy WHERE child_lot_id IN (SELECT output_lot_id FROM build WHERE id > $1)`, before)
		repExec(t, h, `DELETE FROM inventory_transaction WHERE build_id > $1`, before)
		repExec(t, h, `WITH b AS (DELETE FROM build WHERE id > $1 RETURNING output_lot_id)
			DELETE FROM lot WHERE id IN (SELECT output_lot_id FROM b)`, before)
		repExec(t, h, `UPDATE part p SET stock_on_hand = COALESCE((SELECT SUM(qty) FROM inventory_transaction WHERE part_id = p.id), 0)
			WHERE id IN (3001, 3002, 3003, 3005, 3007, 3012, 3013)`)
	})
}

// sqlNames reduces captured statements to their sqlc query names, plus COMMIT and ROLLBACK (pgx sends them in lower case).
func sqlNames(stmts []string) []string {
	var out []string
	for _, s := range stmts {
		if _, rest, ok := strings.Cut(s, "-- name: "); ok {
			out = append(out, strings.Fields(rest)[0])
		} else if f := strings.Fields(strings.TrimPrefix(s, "[SQL] ")); len(f) > 0 && (f[0] == "commit" || f[0] == "rollback") {
			out = append(out, strings.ToUpper(f[0]))
		}
	}
	return out
}

// build3012SQL is what building the lot-tracked part 3012 writes: its components 3001, 3002 and
// 3007 (lot-tracked) in ascending id order, then the receipt.
var build3012SQL = []string{
	"CreateBuild", "CreateLot", "SetLotNumber", "SetBuildOutputLot",
	"CreateInventoryTxn", "AddPartStock",
	"CreateInventoryTxn", "AddPartStock",
	"CountActivePartLot", "CreateInventoryTxn", "AddPartStock", "CreateGenealogyEdge",
	"CreateInventoryTxn", "AddPartStock",
}

// seedBuildRecord inserts a WIP record on partID, deleted at the end of the test.
func seedBuildRecord(t *testing.T, h *Handler, partID int) int {
	t.Helper()
	return repInsert(t, h, `INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description,
		record_type, test_order, is_locked, is_active) VALUES (6001, $1, $2, '', '', '', '', FALSE, TRUE) RETURNING id`,
		[]any{partID, smokeUniq("SN-579")}, `DELETE FROM form_record WHERE id=$1`)
}

// ledgerParts returns the parts of the latest build's ledger rows, in write order.
func ledgerParts(t *testing.T, h *Handler) string {
	t.Helper()
	var s string
	wScan(t, h, `SELECT string_agg(part_id::text, ',' ORDER BY id) FROM inventory_transaction
		WHERE build_id = (SELECT MAX(id) FROM build)`, nil, &s)
	return s
}

func TestIntegration_BuildStatementOrder(t *testing.T) {
	h := liveHandler(t)
	undoBuilds(t, h)
	recordID := seedBuildRecord(t, h, 3012)

	got := sqlNames(captureSQL(t, h, func() {
		rec := wPost(h.PartBuildCreate, "/part/3012/build",
			url.Values{"qty": {"2"}, "lot[3007]": {"8301"}, "return_record": {strconv.Itoa(recordID)}}, 3012)
		assert302(t, "PartBuildCreate", rec)
	}))
	i := slices.Index(got, "LockRecord")
	if i < 0 {
		t.Fatalf("no LockRecord in %v", got)
	}
	want := slices.Concat([]string{"LockRecord"}, build3012SQL, []string{"LinkRecordToBuild", "COMMIT"})
	if !slices.Equal(got[i:], want) {
		t.Errorf("statements:\n got %v\nwant %v", got[i:], want)
	}
	if p := ledgerParts(t, h); p != "3001,3002,3007,3012" {
		t.Errorf("ledger write order = %s, want 3001,3002,3007,3012", p)
	}
}

func TestIntegration_SaveResults_BuildStatementOrder(t *testing.T) {
	h := liveHandler(t)
	undoBuilds(t, h)
	recordID := seedBuildRecord(t, h, 3012)

	got := sqlNames(captureSQL(t, h, func() {
		rec := wPost(h.SaveResults, "/records/x/save",
			url.Values{"build_panel": {"1"}, "qty": {"2"}, "lot[3007]": {"8301"}}, recordID)
		assertStatus(t, "SaveResults", rec, http.StatusSeeOther)
	}))
	claim, build, after := slices.Index(got, "ClaimRecord"), slices.Index(got, "CreateBuild"), slices.Index(got, "UpdateRecordAfterSave")
	if claim < 0 || build < claim || after < build+len(build3012SQL) {
		t.Fatalf("want ClaimRecord, the build, then UpdateRecordAfterSave; got %v", got)
	}
	if b := got[build : build+len(build3012SQL)]; !slices.Equal(b, build3012SQL) {
		t.Errorf("build statements:\n got %v\nwant %v", b, build3012SQL)
	}
	if p := ledgerParts(t, h); p != "3001,3002,3007,3012" {
		t.Errorf("ledger write order = %s, want 3001,3002,3007,3012", p)
	}
}

// A lot of another part is refused after the build row and earlier issues are written, and all of
// it rolls back.
func TestIntegration_Build_ForeignLotRollsBack(t *testing.T) {
	h := liveHandler(t)
	undoBuilds(t, h)
	recordID := seedBuildRecord(t, h, 3013)
	state := func() (s string) {
		wScan(t, h, `SELECT (SELECT COUNT(*) FROM build) || '/' || (SELECT COUNT(*) FROM lot) || '/' ||
			(SELECT COUNT(*) FROM inventory_transaction) || '/' ||
			(SELECT string_agg(stock_on_hand::text, ',' ORDER BY id) FROM part WHERE id BETWEEN 3001 AND 3013)`, nil, &s)
		return s
	}
	before := state()

	rec := wPost(h.PartBuildCreate, "/part/3005/build", url.Values{"qty": {"1"}, "lot[3012]": {"8301"}}, 3005)
	wantBody(t, "PartBuildCreate", rec.Body.String(),
		"Error recording build: selected lot is not an active lot of component ASM-1002")
	if after := state(); after != before {
		t.Errorf("PartBuildCreate left writes behind: %s, want %s", after, before)
	}

	rec = wPost(h.SaveResults, "/records/x/save",
		url.Values{"build_panel": {"1"}, "lot[3012]": {"8301"}, "lot[3007]": {"8301"}}, recordID)
	assertStatus(t, "SaveResults", rec, http.StatusInternalServerError)
	if got := rec.Body.String(); got != "could not build\n" {
		t.Errorf("SaveResults body = %q, want %q", got, "could not build\n")
	}
	if after := state(); after != before {
		t.Errorf("SaveResults left writes behind: %s, want %s", after, before)
	}
}

// The note, build date and user reach the build and every ledger row; an output that isn't
// lot-tracked records the consumed lot but no genealogy.
func TestIntegration_Build_NoteDateUser(t *testing.T) {
	h := liveHandler(t)
	undoBuilds(t, h)
	var edges int
	wScan(t, h, `SELECT COUNT(*) FROM genealogy`, nil, &edges)

	rec := wPost(h.PartBuildCreate, "/part/3005/build",
		url.Values{"qty": {"1"}, "lot[3012]": {"8302"}, "note": {"b2 note"}, "build_date": {"2026-03-04"}}, 3005)
	assert302(t, "PartBuildCreate", rec)

	var id int
	var note, date, user string
	wScan(t, h, `SELECT id, note, build_date::date::text, username FROM build ORDER BY id DESC LIMIT 1`, nil, &id, &note, &date, &user)
	if note != "b2 note" || date != "2026-03-04" || user != "admin" {
		t.Errorf("build = %q %s %s, want %q 2026-03-04 admin", note, date, user, "b2 note")
	}
	var rows, matching, lots, lot int
	wScan(t, h, `SELECT COUNT(*),
			COUNT(*) FILTER (WHERE note = $2 AND txn_date::date = '2026-03-04' AND username = 'admin' AND reference IS NULL AND po_line_id IS NULL),
			COUNT(lot_id), COALESCE(MAX(lot_id) FILTER (WHERE part_id = 3012), 0)
		FROM inventory_transaction WHERE build_id = $1`,
		[]any{id, fmt.Sprintf("Build #%d — b2 note", id)}, &rows, &matching, &lots, &lot)
	if rows != 4 || matching != 4 {
		t.Errorf("ledger rows = %d, with the note, date and user = %d; want 4 and 4", rows, matching)
	}
	if lots != 1 || lot != 8302 {
		t.Errorf("rows with a lot = %d, 3012's lot = %d; want 1 and 8302", lots, lot)
	}
	var after int
	wScan(t, h, `SELECT COUNT(*) FROM genealogy`, nil, &after)
	if after != edges {
		t.Errorf("genealogy rows went from %d to %d, want no change", edges, after)
	}
}

// A zero-quantity line posts nothing, but a lot-tracked one still needs a lot pick first.
func TestIntegration_Build_ZeroQtyLineSkipped(t *testing.T) {
	h := liveHandler(t)
	var ids []int
	for range 3 {
		ids = append(ids, repInsert(t, h, `INSERT INTO part (part_number, is_active) VALUES ($1, TRUE) RETURNING id`,
			[]any{smokeUniq("ITEST-579Z")}, `DELETE FROM part WHERE id=$1`))
	}
	parent, zeroLot, one := ids[0], ids[1], ids[2]
	t.Cleanup(func() { repExec(t, h, `DELETE FROM bom WHERE parent_part_id=$1`, parent) })
	undoBuilds(t, h)
	repExec(t, h, `UPDATE part SET tracking_mode='lot' WHERE id=$1`, zeroLot)
	repExec(t, h, `INSERT INTO bom (parent_part_id, component_part_id, line_number, qty) VALUES ($1,$2,1,0), ($1,$3,2,1)`, parent, zeroLot, one)

	target := fmt.Sprintf("/part/%d/build", parent)
	rec := wPost(h.PartBuildCreate, target, url.Values{"qty": {"2"}}, parent)
	wantBody(t, "no pick", rec.Body.String(), "Select a lot to consume for lot-controlled component ")

	// The lot isn't checked for a skipped line, so any id passes.
	rec = wPost(h.PartBuildCreate, target, url.Values{"qty": {"2"}, fmt.Sprintf("lot[%d]", zeroLot): {"1"}}, parent)
	assert302(t, "PartBuildCreate", rec)
	if got, want := ledgerParts(t, h), fmt.Sprintf("%d,%d", one, parent); got != want {
		t.Errorf("ledger parts = %s, want %s", got, want)
	}
}
