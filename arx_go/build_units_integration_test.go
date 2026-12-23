//go:build integration

package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

// TestIntegration_BuildConsumesOnlyStockedComponents drives PartBuildCreate for
// the seeded ASM part 3005 and verifies the #675 consume/produce rules against a
// live DB: the build posts an inventory 'issue' for each inventory-tracked BOM
// component (screws 3002, o-ring 3003, sub-assembly 3012), SKIPS the non-stocked
// OPS labor line (3006), and posts a single 'receipt' for the output part — with
// part.stock_on_hand reflecting both sides. Cleans up every row it writes and
// recomputes the affected parts' cached balances from the ledger.
func TestIntegration_BuildConsumesOnlyStockedComponents(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const outputPart = 3005
	const buildQty = 3.0

	stockOf := func(id int) float64 {
		var s float64
		if err := h.queryRowContext(ctx,
			`SELECT stock_on_hand FROM part WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatalf("read stock_on_hand for %d: %v", id, err)
		}
		return s
	}
	before3005 := stockOf(outputPart)
	before3002 := stockOf(3002)
	before3006 := stockOf(3006)

	// Registered before the write so a mid-test failure still cleans up. buildID is
	// filled in after the POST; 0 means no build was created (nothing to undo).
	var buildID int
	defer func() {
		if buildID == 0 {
			return
		}
		note := fmt.Sprintf("Build #%d", buildID)
		_, _ = h.execContext(ctx, `DELETE FROM inventory_transaction WHERE note = $1`, note)
		_, _ = h.execContext(ctx, `DELETE FROM build WHERE id = $1`, buildID)
		for _, id := range []int{3002, 3003, 3006, 3012, outputPart} {
			_, _ = h.execContext(ctx,
				`UPDATE part SET stock_on_hand = (SELECT COALESCE(SUM(qty),0) FROM inventory_transaction WHERE part_id = $1) WHERE id = $1`,
				id)
		}
	}()

	// Component 3012 is lot-tracked (seed), so building it requires a lot pick even
	// though the output 3005 is not lot-tracked — the pick is recorded on the issue
	// row. 8302 is 3012's seed lot.
	req := withID(postForm("/part/3005/build", url.Values{"qty": {"3"}, "lot[3012]": {"8302"}}), outputPart)
	rec := httptest.NewRecorder()
	h.PartBuildCreate(rec, req)
	assert302(t, "PartBuildCreate", rec)

	// The new build is the highest-id row for this part (seed row 8201 is lower).
	if err := h.queryRowContext(ctx,
		`SELECT MAX(id) FROM build WHERE part_id = $1`, outputPart).Scan(&buildID); err != nil {
		t.Fatalf("find build id: %v", err)
	}
	note := fmt.Sprintf("Build #%d", buildID)

	// Collect the ledger rows this build posted, keyed by part.
	rows, err := h.queryContext(ctx,
		`SELECT part_id, txn_type, qty FROM inventory_transaction WHERE note = $1`, note)
	if err != nil {
		t.Fatalf("query build ledger rows: %v", err)
	}
	type txn struct {
		typ string
		qty float64
	}
	got := map[int]txn{}
	for rows.Next() {
		var pid int
		var tt string
		var q float64
		if err := rows.Scan(&pid, &tt, &q); err != nil {
			rows.Close()
			t.Fatalf("scan ledger row: %v", err)
		}
		if _, dup := got[pid]; dup {
			t.Errorf("part %d has more than one ledger row for this build", pid)
		}
		got[pid] = txn{tt, q}
	}
	rows.Close()

	// Stocked components: issued at (qty per assembly × build qty), negative.
	for pid, wantQty := range map[int]float64{3002: -2 * buildQty, 3003: -4 * buildQty, 3012: -1 * buildQty} {
		g, ok := got[pid]
		if !ok {
			t.Errorf("no ledger row for stocked component %d (ArxDev may need reseeding)", pid)
			continue
		}
		if g.typ != "issue" || g.qty != wantQty {
			t.Errorf("component %d: got {%s %v}, want {issue %v}", pid, g.typ, g.qty, wantQty)
		}
	}

	// The OPS labor line (category Inventory off) must be skipped entirely.
	if g, ok := got[3006]; ok {
		t.Errorf("OPS labor part 3006 should be skipped, but got a %s row of %v", g.typ, g.qty)
	}

	// Output part gets exactly one receipt.
	if g, ok := got[outputPart]; !ok {
		t.Errorf("no receipt row for output part %d", outputPart)
	} else if g.typ != "receipt" || g.qty != buildQty {
		t.Errorf("output %d: got {%s %v}, want {receipt %v}", outputPart, g.typ, g.qty, buildQty)
	}

	// stock_on_hand reflects both sides; the skipped OPS part is unchanged.
	if d := stockOf(outputPart) - before3005; d != buildQty {
		t.Errorf("output stock delta = %v, want %v", d, buildQty)
	}
	if d := stockOf(3002) - before3002; d != -2*buildQty {
		t.Errorf("component 3002 stock delta = %v, want %v", d, -2*buildQty)
	}
	if d := stockOf(3006) - before3006; d != 0 {
		t.Errorf("OPS 3006 stock delta = %v, want 0 (skipped)", d)
	}
}

// TestIntegration_BuildLotGenealogy exercises the #676 lot-control build path against
// a live DB. Building the lot-tracked sub-assembly 3012 (seed) must create an output
// lot linked from build.output_lot_id and write exactly one genealogy edge from
// the picked component lot (3007's seed lot 8301) to that output lot, with
// qty_consumed = bom qty × build qty. Cleans up every row it writes (genealogy edge,
// output lot, build, ledger rows) and recomputes the affected parts' cached balances.
func TestIntegration_BuildLotGenealogy(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const outputPart = 3012  // ASM-1002 sub-assembly, lot-tracked in seed
	const trackedComp = 3007 // RAW-1002 component, lot-tracked; seed lot 8301
	const compLot = 8301     // 3007's active seed lot
	const buildQty = 2.0

	var buildID, outputLotID int
	defer func() {
		if buildID == 0 {
			return
		}
		// Recover the output lot id if a mid-test failure skipped its capture, so the
		// row is still cleaned up. Delete order respects the FKs: genealogy and the
		// ledger rows (whose lot_id references the output lot) and the build (whose
		// output_lot_id references it) all go before the output lot itself.
		if outputLotID == 0 {
			_ = h.queryRowContext(ctx,
				`SELECT COALESCE(output_lot_id, 0) FROM build WHERE id = $1`, buildID).Scan(&outputLotID)
		}
		if outputLotID != 0 {
			_, _ = h.execContext(ctx, `DELETE FROM genealogy WHERE child_lot_id = $1`, outputLotID)
		}
		_, _ = h.execContext(ctx, `DELETE FROM inventory_transaction WHERE note = $1`, fmt.Sprintf("Build #%d", buildID))
		_, _ = h.execContext(ctx, `DELETE FROM build WHERE id = $1`, buildID)
		if outputLotID != 0 {
			_, _ = h.execContext(ctx, `DELETE FROM lot WHERE id = $1`, outputLotID)
		}
		for _, id := range []int{3001, trackedComp, 3002, outputPart} {
			_, _ = h.execContext(ctx,
				`UPDATE part SET stock_on_hand = (SELECT COALESCE(SUM(qty),0) FROM inventory_transaction WHERE part_id = $1) WHERE id = $1`,
				id)
		}
	}()

	req := withID(postForm("/part/3012/build", url.Values{
		"qty":                               {"2"},
		fmt.Sprintf("lot[%d]", trackedComp): {strconv.Itoa(compLot)},
	}), outputPart)
	rec := httptest.NewRecorder()
	h.PartBuildCreate(rec, req)
	assert302(t, "PartBuildCreate(3012)", rec)

	// New build is the highest-id build row for 3012 (seed has none for it).
	if err := h.queryRowContext(ctx,
		`SELECT MAX(id) FROM build WHERE part_id = $1`, outputPart).Scan(&buildID); err != nil {
		t.Fatalf("find build id: %v", err)
	}

	// build.output_lot_id must point at a lot of the output part.
	var lotPart int
	if err := h.queryRowContext(ctx,
		`SELECT b.output_lot_id, l.part_id FROM build b JOIN lot l ON b.output_lot_id = l.id WHERE b.id = $1`,
		buildID).Scan(&outputLotID, &lotPart); err != nil {
		t.Fatalf("build output lot not set (ArxDev may need the lot schema + reseed): %v", err)
	}
	if lotPart != outputPart {
		t.Errorf("output lot part_id = %d, want %d", lotPart, outputPart)
	}

	// Exactly one genealogy edge into the output lot, from the picked component lot.
	var n int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM genealogy WHERE child_lot_id = $1`, outputLotID).Scan(&n); err != nil {
		t.Fatalf("count genealogy: %v", err)
	}
	if n != 1 {
		t.Fatalf("genealogy edges into output lot = %d, want 1 (ArxDev may need reseeding)", n)
	}
	var parent int
	var qtyConsumed float64
	if err := h.queryRowContext(ctx,
		`SELECT parent_lot_id, qty_consumed FROM genealogy WHERE child_lot_id = $1`, outputLotID).Scan(&parent, &qtyConsumed); err != nil {
		t.Fatalf("read genealogy: %v", err)
	}
	if parent != compLot {
		t.Errorf("genealogy parent_lot_id = %d, want %d (3007's seed lot 8301)", parent, compLot)
	}
	if qtyConsumed != 1*buildQty { // bom line 3906: 1x 3007 per 3012
		t.Errorf("genealogy qty_consumed = %v, want %v", qtyConsumed, 1*buildQty)
	}

	// The output part still receives its produced stock, and the receipt row carries
	// the output lot (#676 lot-aware ledger).
	note := fmt.Sprintf("Build #%d", buildID)
	var recv float64
	var recvLot int
	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(SUM(qty),0), COALESCE(MAX(lot_id),0) FROM inventory_transaction WHERE note = $1 AND part_id = $2 AND txn_type = 'receipt'`,
		note, outputPart).Scan(&recv, &recvLot); err != nil {
		t.Fatalf("read receipt: %v", err)
	}
	if recv != buildQty {
		t.Errorf("output receipt qty = %v, want %v", recv, buildQty)
	}
	if recvLot != outputLotID {
		t.Errorf("output receipt lot_id = %d, want %d (the output lot)", recvLot, outputLotID)
	}

	// The lot-tracked component's issue row records the consumed lot (#676).
	var issueLot int
	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(MAX(lot_id),0) FROM inventory_transaction WHERE note = $1 AND part_id = $2 AND txn_type = 'issue'`,
		note, trackedComp).Scan(&issueLot); err != nil {
		t.Fatalf("read component issue: %v", err)
	}
	if issueLot != compLot {
		t.Errorf("component %d issue lot_id = %d, want %d (the consumed lot)", trackedComp, issueLot, compLot)
	}

	// The generalized genealogy walk (lot.go genealogyTrace) resolves the output lot
	// back to its raw vendor lot — the #676 "trace an output lot back to raw vendor
	// lots" acceptance criterion. Seed lot 8301 has a po_line_id, so it flags as vendor.
	ancestors, err := h.genealogyTrace(ctx, outputLotID, "lot", true)
	if err != nil {
		t.Fatalf("genealogyTrace ancestors: %v", err)
	}
	foundVendorLot := false
	for _, a := range ancestors {
		if a.NodeType == "lot" && a.ID == compLot {
			foundVendorLot = true
			if !a.IsVendorLot {
				t.Errorf("traced ancestor lot %d not flagged as a raw vendor lot", compLot)
			}
		}
	}
	if !foundVendorLot {
		t.Errorf("genealogyTrace(%d) ancestors did not resolve back to raw vendor lot %d", outputLotID, compLot)
	}
}

// TestIntegration_BuildReturnsToRecord exercises the "Build this unit" round-trip
// (#677): POSTing a build with a return_record links that WIP test record to the new
// build and its output lot, redirects back to the record's editor with ?built=1, and
// stamps the build's ledger rows with build_id.
func TestIntegration_BuildReturnsToRecord(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const outputPart = 3012  // ASM-1002, lot-tracked + has a BOM in seed
	const trackedComp = 3007 // lot-tracked component; seed lot 8301
	const compLot = 8301

	// Throwaway WIP record whose tested part is the buildable output part.
	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, is_locked, is_active) VALUES (6001, $1, $2, FALSE, TRUE) RETURNING id`,
		outputPart, smokeUniq("BRR")).Scan(&recordID); err != nil {
		t.Fatalf("seed record: %v", err)
	}

	var buildID, outputLotID int
	defer func() {
		// The record's FKs (lot_id/build_id) reference the build+lot, so it goes first.
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id = $1`, recordID)
		if buildID != 0 {
			note := fmt.Sprintf("Build #%d", buildID)
			if outputLotID == 0 {
				_ = h.queryRowContext(ctx,
					`SELECT COALESCE(output_lot_id,0) FROM build WHERE id = $1`, buildID).Scan(&outputLotID)
			}
			if outputLotID != 0 {
				smokeExec(ctx, h, `DELETE FROM genealogy WHERE child_lot_id = $1`, outputLotID)
			}
			smokeExec(ctx, h, `DELETE FROM inventory_transaction WHERE note = $1`, note)
			smokeExec(ctx, h, `DELETE FROM build WHERE id = $1`, buildID)
			if outputLotID != 0 {
				smokeExec(ctx, h, `DELETE FROM lot WHERE id = $1`, outputLotID)
			}
			for _, id := range []int{3001, trackedComp, 3002, outputPart} {
				smokeExec(ctx, h,
					`UPDATE part SET stock_on_hand = (SELECT COALESCE(SUM(qty),0) FROM inventory_transaction WHERE part_id = $1) WHERE id = $1`,
					id)
			}
		}
	}()

	req := withID(postForm(fmt.Sprintf("/part/%d/build", outputPart), url.Values{
		"qty":                               {"1"},
		"return_record":                     {strconv.Itoa(recordID)},
		fmt.Sprintf("lot[%d]", trackedComp): {strconv.Itoa(compLot)},
	}), outputPart)
	rec := httptest.NewRecorder()
	h.PartBuildCreate(rec, req)
	assert302(t, "PartBuildCreate(return_record)", rec)

	// Redirect lands back on the record's editor with the auto-restore marker.
	if loc := rec.Header().Get("Location"); loc != fmt.Sprintf("/records/%d/edit?built=1", recordID) {
		t.Errorf("redirect Location = %q, want /records/%d/edit?built=1", loc, recordID)
	}

	if err := h.queryRowContext(ctx,
		`SELECT MAX(id) FROM build WHERE part_id = $1`, outputPart).Scan(&buildID); err != nil {
		t.Fatalf("find build id: %v", err)
	}
	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(output_lot_id,0) FROM build WHERE id = $1`, buildID).Scan(&outputLotID); err != nil {
		t.Fatalf("read output lot: %v", err)
	}
	if outputLotID == 0 {
		t.Fatal("build produced no output lot (ArxDev may need lot schema + reseed)")
	}

	// The record is now linked to the build and its output lot.
	var gotLot, gotBuild int
	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(lot_id,0), COALESCE(build_id,0) FROM form_record WHERE id = $1`, recordID).
		Scan(&gotLot, &gotBuild); err != nil {
		t.Fatalf("read record linkage (ArxDev may need the #677 migration): %v", err)
	}
	if gotBuild != buildID {
		t.Errorf("record build_id = %d, want %d", gotBuild, buildID)
	}
	if gotLot != outputLotID {
		t.Errorf("record lot_id = %d, want %d (the output lot)", gotLot, outputLotID)
	}

	// The build's ledger rows carry build_id (#677) — the FK that replaces note-matching.
	var stamped, total int
	if err := h.queryRowContext(ctx,
		`SELECT SUM(CASE WHEN build_id = $1 THEN 1 ELSE 0 END), COUNT(*) FROM inventory_transaction WHERE note = $2`,
		buildID, fmt.Sprintf("Build #%d", buildID)).Scan(&stamped, &total); err != nil {
		t.Fatalf("read ledger build_id: %v", err)
	}
	if total == 0 || stamped != total {
		t.Errorf("ledger rows with build_id = %d/%d, want all %d stamped", stamped, total, total)
	}
}

// TestIntegration_RecordLinkageSave exercises saving lot/build linkage through the main
// record editor Save (#677): a valid lot/build for the record's part persists, and a
// selection belonging to a different part is rejected without altering the record.
func TestIntegration_RecordLinkageSave(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const testedPart = 3012 // ASM-1002; seed lot 8302 + build 8202 belong to it
	const goodLot = 8302
	const goodBuild = 8202
	const foreignLot = 8301 // belongs to part 3007, not 3012

	// The string columns are set non-NULL because SaveResults scans them as plain
	// strings (real records always carry these snapshots).
	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active) VALUES (6001, $1, $2, 'ASM-1002', 'Sub-Assembly', '', '', FALSE, TRUE) RETURNING id`,
		testedPart, smokeUniq("RLS")).Scan(&recordID); err != nil {
		t.Fatalf("seed record: %v", err)
	}
	defer smokeExec(ctx, h, `DELETE FROM form_record WHERE id = $1`, recordID)

	// Valid linkage for the record's own part → persisted by SaveResults.
	req := withID(postForm(fmt.Sprintf("/records/%d/edit", recordID), url.Values{
		"lot_id":   {strconv.Itoa(goodLot)},
		"build_id": {strconv.Itoa(goodBuild)},
	}), recordID)
	rec := httptest.NewRecorder()
	h.SaveResults(rec, req)
	assertStatus(t, "SaveResults(valid linkage)", rec, http.StatusSeeOther)

	var gotLot, gotBuild int
	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(lot_id,0), COALESCE(build_id,0) FROM form_record WHERE id = $1`, recordID).
		Scan(&gotLot, &gotBuild); err != nil {
		t.Fatalf("read linkage (ArxDev may need the #677 migration): %v", err)
	}
	if gotLot != goodLot || gotBuild != goodBuild {
		t.Fatalf("after save: lot_id=%d build_id=%d, want %d/%d", gotLot, gotBuild, goodLot, goodBuild)
	}

	// A lot belonging to a different part is rejected (400) and leaves the record intact.
	bad := withID(postForm(fmt.Sprintf("/records/%d/edit", recordID), url.Values{
		"lot_id": {strconv.Itoa(foreignLot)},
	}), recordID)
	badRec := httptest.NewRecorder()
	h.SaveResults(badRec, bad)
	assertStatus(t, "SaveResults(foreign lot)", badRec, http.StatusBadRequest)

	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(lot_id,0) FROM form_record WHERE id = $1`, recordID).Scan(&gotLot); err != nil {
		t.Fatalf("re-read lot: %v", err)
	}
	if gotLot != goodLot {
		t.Errorf("rejected save changed lot_id to %d, want unchanged %d", gotLot, goodLot)
	}
}

// TestIntegration_SerialUnitCreationAndRetest verifies slice 8 (#745): saving a
// serial/lot_serial part's record mints a unit lazily with provenance from the
// picked lot/build, points the record at it via unit_id (leaving lot_id/build_id
// NULL per the Q8 FK-consistency invariant), and a retest — a second record with
// the same serial — re-links the SAME unit rather than creating a duplicate.
func TestIntegration_SerialUnitCreationAndRetest(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const testedPart = 3013 // ASM-1003, tracking_mode lot_serial in seed
	const provLot = 8306    // a lot of 3013
	const provBuild = 8203  // a build of 3013
	serial := smokeUniq("SN-IT")

	// Two records sharing one serial: the original test and a retest.
	mkRecord := func() int {
		var id int
		if err := h.queryRowContext(ctx,
			`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active) VALUES (6001, $1, $2, 'ASM-1003', 'Widget Deluxe Assembly', '', '', FALSE, TRUE) RETURNING id`,
			testedPart, serial).Scan(&id); err != nil {
			t.Fatalf("seed record: %v", err)
		}
		return id
	}
	rec1 := mkRecord()
	rec2 := mkRecord()
	var unitID int
	defer func() {
		// Records reference the unit via unit_id FK — delete them before the unit.
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id IN ($1,$2)`, rec1, rec2)
		if unitID != 0 {
			smokeExec(ctx, h, `DELETE FROM unit WHERE id = $1`, unitID)
		}
	}()

	save := func(recID int) {
		req := withID(postForm(fmt.Sprintf("/records/%d/edit", recID), url.Values{
			"lot_id":   {strconv.Itoa(provLot)},
			"build_id": {strconv.Itoa(provBuild)},
		}), recID)
		rr := httptest.NewRecorder()
		h.SaveResults(rr, req)
		assertStatus(t, "SaveResults(serial)", rr, http.StatusSeeOther)
	}
	save(rec1)

	// Record 1: unit_id set, lot_id/build_id NULL (Q8 — read through the unit).
	var gotUnit, gotLot, gotBuild sql.NullInt64
	if err := h.queryRowContext(ctx,
		`SELECT unit_id, lot_id, build_id FROM form_record WHERE id = $1`, rec1).
		Scan(&gotUnit, &gotLot, &gotBuild); err != nil {
		t.Fatalf("read record 1 (ArxDev may need reseed): %v", err)
	}
	if !gotUnit.Valid {
		t.Fatal("record 1 unit_id not set after serial save")
	}
	if gotLot.Valid || gotBuild.Valid {
		t.Errorf("record 1 lot_id/build_id should be NULL (Q8), got lot=%v build=%v", gotLot, gotBuild)
	}
	unitID = int(gotUnit.Int64)

	// The unit carries the provenance and the record's serial.
	var uLot, uBuild sql.NullInt64
	var uSerial string
	if err := h.queryRowContext(ctx,
		`SELECT lot_id, build_id, serial_number FROM unit WHERE id = $1`, unitID).
		Scan(&uLot, &uBuild, &uSerial); err != nil {
		t.Fatalf("read unit: %v", err)
	}
	if uSerial != serial {
		t.Errorf("unit serial = %q, want %q", uSerial, serial)
	}
	if int(uLot.Int64) != provLot || int(uBuild.Int64) != provBuild {
		t.Errorf("unit provenance lot=%v build=%v, want %d/%d", uLot, uBuild, provLot, provBuild)
	}

	// Retest (record 2, same serial): re-links the SAME unit, no duplicate row.
	save(rec2)
	var gotUnit2 sql.NullInt64
	if err := h.queryRowContext(ctx,
		`SELECT unit_id FROM form_record WHERE id = $1`, rec2).Scan(&gotUnit2); err != nil {
		t.Fatalf("read record 2: %v", err)
	}
	if int(gotUnit2.Int64) != unitID {
		t.Errorf("retest linked unit %d, want same unit %d", gotUnit2.Int64, unitID)
	}
	var unitCount int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM unit WHERE part_id = $1 AND serial_number = $2`, testedPart, serial).
		Scan(&unitCount); err != nil {
		t.Fatalf("count units: %v", err)
	}
	if unitCount != 1 {
		t.Errorf("unit count for (part,serial) = %d, want 1 (retest must not duplicate)", unitCount)
	}
}

// cleanupSerialRecords removes the records and unit that a saveSerialRecord test left for serial.
func cleanupSerialRecords(h *Handler, serial string) {
	ctx := context.Background()
	smokeExec(ctx, h, `DELETE FROM form_record WHERE part_id = 3013 AND serial_number = $1`, serial)
	smokeExec(ctx, h, `DELETE FROM unit WHERE part_id = 3013 AND serial_number = $1`, serial)
}

// saveSerialRecord inserts an unlinked record of 3013 (lot_serial) for serial, saves it with
// form, and returns the record id (#422). Callers defer cleanupSerialRecords(h, serial) after
// liveHandler's defer, so it runs while the DB is still open.
func saveSerialRecord(t *testing.T, h *Handler, serial string, form url.Values) int {
	t.Helper()
	ctx := context.Background()
	var recID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active) VALUES (6001, 3013, $1, 'ASM-1003', 'Widget Deluxe Assembly', '', '', FALSE, TRUE) RETURNING id`,
		serial).Scan(&recID); err != nil {
		t.Fatalf("seed record: %v", err)
	}
	rr := httptest.NewRecorder()
	h.SaveResults(rr, withID(postForm(fmt.Sprintf("/records/%d/edit", recID), form), recID))
	assertStatus(t, "SaveResults(serial)", rr, http.StatusSeeOther)
	return recID
}

// A hand-added unit with no provenance is enriched by the record's pick and becomes a test unit (#422).
func TestIntegration_SaveResults_FillsManualUnitProvenance(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	serial := smokeUniq("SN-422A")
	defer cleanupSerialRecords(h, serial)
	var unitID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO unit (part_id, serial_number, source) VALUES (3013, $1, 'manual') RETURNING id`, serial).Scan(&unitID); err != nil {
		t.Fatalf("seed unit: %v", err)
	}
	recID := saveSerialRecord(t, h, serial, url.Values{"build_id": {"8203"}})

	var recUnit, recLot, recBuild, uBuild sql.NullInt64
	var source string
	if err := h.queryRowContext(ctx, `SELECT unit_id, lot_id, build_id FROM form_record WHERE id = $1`, recID).Scan(&recUnit, &recLot, &recBuild); err != nil {
		t.Fatal(err)
	}
	if int(recUnit.Int64) != unitID || recLot.Valid || recBuild.Valid {
		t.Errorf("record unit/lot/build = %v/%v/%v; want %d/NULL/NULL", recUnit, recLot, recBuild, unitID)
	}
	if err := h.queryRowContext(ctx, `SELECT build_id, source FROM unit WHERE id = $1`, unitID).Scan(&uBuild, &source); err != nil {
		t.Fatal(err)
	}
	if uBuild.Int64 != 8203 || source != "test" {
		t.Errorf("unit build %v source %q; want 8203, test", uBuild, source)
	}
}

// A later save never overwrites a unit's existing build (#422).
func TestIntegration_SaveResults_KeepsExistingUnitProvenance(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	serial := smokeUniq("SN-422B")
	defer cleanupSerialRecords(h, serial)
	if _, err := h.inventory().CreateManualUnit(ctx, 3013, serial, nil, intPtr(8203)); err != nil {
		t.Fatalf("seed unit: %v", err)
	}
	otherBuild, err := h.inventory().CreateBuild(ctx, 3013, decimal.NewFromInt(1), time.Now(), "itest", "")
	if err != nil {
		t.Fatalf("seed second build: %v", err)
	}
	defer smokeExec(ctx, h, `DELETE FROM build WHERE id = $1`, otherBuild)
	saveSerialRecord(t, h, serial, url.Values{"build_id": {strconv.Itoa(otherBuild)}})

	var build sql.NullInt64
	if err := h.queryRowContext(ctx, `SELECT build_id FROM unit WHERE part_id = 3013 AND serial_number = $1`, serial).Scan(&build); err != nil {
		t.Fatal(err)
	}
	if build.Int64 != 8203 {
		t.Errorf("unit build = %v; want 8203 (unchanged)", build)
	}
}

// A record whose serial matches an existing unit links to it even with no lot/build picked (#422).
func TestIntegration_SaveResults_LinksExistingUnitWithoutPick(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	serial := smokeUniq("SN-422C")
	defer cleanupSerialRecords(h, serial)
	unitID, err := h.inventory().CreateManualUnit(ctx, 3013, serial, nil, intPtr(8203))
	if err != nil {
		t.Fatalf("seed unit: %v", err)
	}
	recID := saveSerialRecord(t, h, serial, url.Values{})

	var recUnit sql.NullInt64
	if err := h.queryRowContext(ctx, `SELECT unit_id FROM form_record WHERE id = $1`, recID).Scan(&recUnit); err != nil {
		t.Fatal(err)
	}
	if int(recUnit.Int64) != unitID {
		t.Errorf("record unit_id = %v; want %d", recUnit, unitID)
	}
	var source string
	if err := h.queryRowContext(ctx, `SELECT source FROM unit WHERE id = $1`, unitID).Scan(&source); err != nil {
		t.Fatal(err)
	}
	if source != "manual" {
		t.Errorf("source = %q; a no-pick link must leave it manual", source)
	}
}

// No existing unit and nothing picked still mints no unit (Q5 rule, #422).
func TestIntegration_SaveResults_NoUnitWithoutProvenance(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	serial := smokeUniq("SN-422D")
	defer cleanupSerialRecords(h, serial)
	recID := saveSerialRecord(t, h, serial, url.Values{})

	var recUnit sql.NullInt64
	var n int
	if err := h.queryRowContext(ctx, `SELECT unit_id FROM form_record WHERE id = $1`, recID).Scan(&recUnit); err != nil {
		t.Fatal(err)
	}
	if err := h.queryRowContext(ctx, `SELECT COUNT(*) FROM unit WHERE part_id = 3013 AND serial_number = $1`, serial).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if recUnit.Valid || n != 0 {
		t.Errorf("record unit_id %v, units %d; want NULL, 0", recUnit, n)
	}
}

// TestIntegration_SaveDoesNotDuplicateUnitOnSerialMismatch verifies #876: saving a
// serial/lot_serial record that's already linked to a unit reuses that unit via
// record.UnitID rather than re-deriving it from record.SerialNumber. Editing a
// unit's serial_number after linking (#799, Part → Units) desyncs it from the
// record's serial; before the fix, the next save of the record would silently
// mint a duplicate unit and repoint the record at it, orphaning the original.
func TestIntegration_SaveDoesNotDuplicateUnitOnSerialMismatch(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const testedPart = 3013 // ASM-1003, tracking_mode lot_serial in seed
	const provBuild = 8203  // a build of 3013
	origSerial := smokeUniq("SN-MISMATCH-ORIG")

	// Mint a unit directly (as SaveResults would) and a record linked to it.
	insertUnit := `INSERT INTO unit (part_id, build_id, serial_number, source) VALUES ($1, $2, $3, 'test') RETURNING id`
	var unitID int
	if err := h.queryRowContext(ctx, insertUnit, testedPart, provBuild, origSerial).Scan(&unitID); err != nil {
		t.Fatalf("seed unit: %v", err)
	}

	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active, unit_id) VALUES (6001, $1, $2, 'ASM-1003', 'Widget Deluxe Assembly', '', '', FALSE, TRUE, $3) RETURNING id`,
		testedPart, origSerial, unitID).Scan(&recordID); err != nil {
		t.Fatalf("seed record: %v", err)
	}
	defer func() {
		// Records reference the unit via unit_id FK — delete them before the unit(s).
		// unitID is deleted directly since its serial_number is renamed mid-test; also
		// sweep any duplicate unit the bug would have minted under the original serial.
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id = $1`, recordID)
		smokeExec(ctx, h, `DELETE FROM unit WHERE id = $1`, unitID)
		smokeExec(ctx, h, `DELETE FROM unit WHERE part_id = $1 AND serial_number = $2`, testedPart, origSerial)
	}()

	// Simulate #799: the unit's serial is corrected after linking, diverging it
	// from the (unchangeable) record.serial_number.
	if _, err := h.execContext(ctx, `UPDATE unit SET serial_number = $1 WHERE id = $2`,
		smokeUniq("SN-MISMATCH-RENAMED"), unitID); err != nil {
		t.Fatalf("rename unit serial: %v", err)
	}

	// Save the record with no changes — this alone must not touch unit linkage.
	req := withID(postForm(fmt.Sprintf("/records/%d/edit", recordID), url.Values{}), recordID)
	rec := httptest.NewRecorder()
	h.SaveResults(rec, req)
	assertStatus(t, "SaveResults(unit serial mismatch)", rec, http.StatusSeeOther)

	var gotUnit sql.NullInt64
	if err := h.queryRowContext(ctx,
		`SELECT unit_id FROM form_record WHERE id = $1`, recordID).Scan(&gotUnit); err != nil {
		t.Fatalf("read record: %v", err)
	}
	if !gotUnit.Valid || int(gotUnit.Int64) != unitID {
		t.Errorf("record unit_id = %v, want unchanged %d (reuse, not re-derive)", gotUnit, unitID)
	}

	var dupCount int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM unit WHERE part_id = $1 AND serial_number = $2`, testedPart, origSerial).
		Scan(&dupCount); err != nil {
		t.Fatalf("count units with original serial: %v", err)
	}
	if dupCount != 0 {
		t.Errorf("found %d unit row(s) still/newly carrying the original serial %q — save minted a duplicate unit", dupCount, origSerial)
	}
}

// TestIntegration_UnitGenealogyTrace verifies slice 9 (#746): the generalized walk
// resolves a serialized unit's mixed lot+unit ancestry from the genealogy edge table.
// Seed unit 8501 (top assembly 3013) has a unit parent (8503) and a lot parent (8301)
// via genealogy edges 8404/8405 — the walk must surface both, tagged by node type.
func TestIntegration_UnitGenealogyTrace(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const rootUnit = 8501 // serial of 3013, seeded with unit+lot parents
	const parentUnit = 8503
	const parentLot = 8301

	ancestors, err := h.genealogyTrace(ctx, rootUnit, "unit", true)
	if err != nil {
		t.Fatalf("genealogyTrace unit ancestors (ArxDev may need reseed): %v", err)
	}
	var sawUnitParent, sawLotParent bool
	for _, a := range ancestors {
		if a.NodeType == "unit" && a.ID == parentUnit {
			sawUnitParent = true
		}
		if a.NodeType == "lot" && a.ID == parentLot {
			sawLotParent = true
			if !a.IsVendorLot {
				t.Errorf("parent lot %d not flagged as vendor lot", parentLot)
			}
		}
	}
	if !sawUnitParent {
		t.Errorf("unit %d ancestry missing unit parent %d", rootUnit, parentUnit)
	}
	if !sawLotParent {
		t.Errorf("unit %d ancestry missing lot parent %d", rootUnit, parentLot)
	}
}

// TestIntegration_BuildAtTestTime verifies slice 10 (#747): saving a record with the
// inline build panel (build_panel=1) builds ONE unit of the part in the same
// transaction — consuming components, receiving output — and links the record to the
// resulting build via a minted unit (Q8: lot/build NULL on the record, carried on the
// unit). Part 3013 (lot_serial) consumes lot-tracked components 3012 (lot 8302) and
// 3007 (lot 8301) per its seed BOM.
func TestIntegration_BuildAtTestTime(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const testedPart = 3013
	const comp1, comp1Lot = 3012, 8302
	const comp2, comp2Lot = 3007, 8301
	const seedMaxBuild = 8203 // highest seeded build id for 3013
	serial := smokeUniq("BAT")

	var recordID, buildID, unitID, outputLotID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active) VALUES (6001, $1, $2, 'ASM-1003', 'Widget Deluxe Assembly', '', '', FALSE, TRUE) RETURNING id`,
		testedPart, serial).Scan(&recordID); err != nil {
		t.Fatalf("seed record: %v", err)
	}
	defer func() {
		// FK-ordered teardown: record (→unit) → unit → genealogy(→output lot) →
		// ledger(→build) → build → output lot; then restore consumed stock.
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id = $1`, recordID)
		if unitID != 0 {
			smokeExec(ctx, h, `DELETE FROM unit WHERE id = $1`, unitID)
		}
		if buildID != 0 {
			if outputLotID == 0 {
				_ = h.queryRowContext(ctx, `SELECT COALESCE(output_lot_id,0) FROM build WHERE id=$1`, buildID).Scan(&outputLotID)
			}
			if outputLotID != 0 {
				smokeExec(ctx, h, `DELETE FROM genealogy WHERE child_lot_id = $1`, outputLotID)
			}
			smokeExec(ctx, h, `DELETE FROM inventory_transaction WHERE note = $1`, fmt.Sprintf("Build #%d", buildID))
			smokeExec(ctx, h, `DELETE FROM build WHERE id = $1`, buildID)
			if outputLotID != 0 {
				smokeExec(ctx, h, `DELETE FROM lot WHERE id = $1`, outputLotID)
			}
		}
		for _, id := range []int{comp1, comp2, testedPart} {
			smokeExec(ctx, h,
				`UPDATE part SET stock_on_hand = (SELECT COALESCE(SUM(qty),0) FROM inventory_transaction WHERE part_id=$1) WHERE id=$1`, id)
		}
	}()

	req := withID(postForm(fmt.Sprintf("/records/%d/edit", recordID), url.Values{
		"build_panel":                 {"1"},
		"record_date":                 {"2026-03-04"},
		fmt.Sprintf("lot[%d]", comp1): {strconv.Itoa(comp1Lot)},
		fmt.Sprintf("lot[%d]", comp2): {strconv.Itoa(comp2Lot)},
	}), recordID)
	rec := httptest.NewRecorder()
	h.SaveResults(rec, req)
	assertStatus(t, "SaveResults(build_panel)", rec, http.StatusSeeOther)

	if err := h.queryRowContext(ctx, `SELECT MAX(id) FROM build WHERE part_id=$1`, testedPart).Scan(&buildID); err != nil {
		t.Fatalf("find build (ArxDev may need reseed): %v", err)
	}
	if buildID <= seedMaxBuild {
		t.Fatalf("no new build created for %d (max id %d)", testedPart, buildID)
	}
	_ = h.queryRowContext(ctx, `SELECT COALESCE(output_lot_id,0) FROM build WHERE id=$1`, buildID).Scan(&outputLotID)

	// The posted record date is saved and dates the build and its ledger rows.
	var recDate, bDate string
	var offDate int
	if err := h.queryRowContext(ctx, `SELECT to_char(record_date,'YYYY-MM-DD'),
		(SELECT to_char(build_date,'YYYY-MM-DD') FROM build WHERE id=$2),
		(SELECT COUNT(*) FROM inventory_transaction WHERE note=$3 AND txn_date::date <> '2026-03-04')
		FROM form_record WHERE id=$1`, recordID, buildID, fmt.Sprintf("Build #%d", buildID)).Scan(&recDate, &bDate, &offDate); err != nil {
		t.Fatalf("read dates: %v", err)
	}
	if recDate != "2026-03-04" || bDate != "2026-03-04" || offDate != 0 {
		t.Errorf("record/build date = %s/%s, %d ledger rows on another date, want 2026-03-04 throughout", recDate, bDate, offDate)
	}

	// Record points at a minted unit; lot/build NULL on the record (Q8).
	var gotUnit, gotLot, gotBuild sql.NullInt64
	if err := h.queryRowContext(ctx, `SELECT unit_id, lot_id, build_id FROM form_record WHERE id=$1`, recordID).
		Scan(&gotUnit, &gotLot, &gotBuild); err != nil {
		t.Fatalf("read record: %v", err)
	}
	if !gotUnit.Valid {
		t.Fatal("record unit_id not set after build-at-test-time")
	}
	if gotLot.Valid || gotBuild.Valid {
		t.Errorf("record lot/build should be NULL (Q8), got lot=%v build=%v", gotLot, gotBuild)
	}
	unitID = int(gotUnit.Int64)

	// The minted unit carries the new build as provenance.
	var uBuild sql.NullInt64
	if err := h.queryRowContext(ctx, `SELECT build_id FROM unit WHERE id=$1`, unitID).Scan(&uBuild); err != nil {
		t.Fatalf("read unit: %v", err)
	}
	if int(uBuild.Int64) != buildID {
		t.Errorf("unit build_id=%v, want new build %d", uBuild, buildID)
	}

	// Both lot-tracked components were issued against the build.
	var issues int
	if err := h.queryRowContext(ctx, `SELECT COUNT(*) FROM inventory_transaction WHERE note=$1 AND qty < 0`,
		fmt.Sprintf("Build #%d", buildID)).Scan(&issues); err != nil {
		t.Fatalf("count issues: %v", err)
	}
	if issues < 2 {
		t.Errorf("component issues for build = %d, want >= 2 (3012 + 3007)", issues)
	}
}

// TestIntegration_ManualUnitCreate verifies #799: a unit can be created directly
// (no test record) with both lot_id and build_id blank — the case the now-dropped
// CK_unit_provenance CHECK used to reject — and reads back with source = 'manual'.
func TestIntegration_ManualUnitCreate(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const partID = 3005 // tracking_mode 'serial'
	serial := smokeUniq("SN-MANUAL")

	var unitID int
	defer func() {
		if unitID != 0 {
			smokeExec(ctx, h, `DELETE FROM unit WHERE id = $1`, unitID)
		}
	}()

	req := withID(postForm(fmt.Sprintf("/part/%d/units", partID), url.Values{
		"serial_number": {serial},
	}), partID)
	rec := httptest.NewRecorder()
	h.UnitCreate(rec, req)
	assertStatus(t, "UnitCreate(manual, no lot/build)", rec, http.StatusSeeOther)

	var lotID, buildID sql.NullInt64
	var source string
	if err := h.queryRowContext(ctx,
		`SELECT lot_id, build_id, source FROM unit WHERE part_id = $1 AND serial_number = $2`,
		partID, serial).Scan(&lotID, &buildID, &source); err != nil {
		t.Fatalf("read created unit (ArxDev may need reseed): %v", err)
	}
	if lotID.Valid || buildID.Valid {
		t.Errorf("manual unit lot_id/build_id should both be NULL, got lot=%v build=%v", lotID, buildID)
	}
	if source != "manual" {
		t.Errorf("manual unit source = %q, want %q", source, "manual")
	}
	if err := h.queryRowContext(ctx,
		`SELECT id FROM unit WHERE part_id = $1 AND serial_number = $2`, partID, serial).Scan(&unitID); err != nil {
		t.Fatalf("read created unit id: %v", err)
	}
}

// TestIntegration_ManualUnitDuplicateSerial verifies #799: creating a unit with a
// serial that already exists for the part surfaces the friendly duplicate message
// (the UQ_unit_serial string-match pattern), not a raw driver error.
func TestIntegration_ManualUnitDuplicateSerial(t *testing.T) {
	h := liveHandler(t)

	const partID = 3005
	const existingSerial = "SN-3005-001" // seed unit 8503's serial

	req := withID(postForm(fmt.Sprintf("/part/%d/units", partID), url.Values{
		"serial_number": {existingSerial},
	}), partID)
	rec := httptest.NewRecorder()
	h.UnitCreate(rec, req)
	if !strings.Contains(rec.Body.String(), "already exists") {
		t.Errorf("UnitCreate(duplicate serial): expected friendly duplicate message, got body: %s", rec.Body.String())
	}
	if strings.Contains(strings.ToLower(rec.Body.String()), "uq_unit_serial") {
		t.Errorf("UnitCreate(duplicate serial): leaked raw constraint name into response: %s", rec.Body.String())
	}
}

// TestIntegration_ManualUnitTestedCountUnaffected verifies #799: PartBuild's
// completeness numerator (TestedCount) is unchanged by adding a manual unit that
// names an existing build — a back-filled unit was never tested, so it must not
// inflate the "Tested" count. Build 8203 (part 3013, qty 1) already has seeded
// unit 8501 (source 'test') as its sole tested unit, so TestedCount is 1 before
// and after.
func TestIntegration_ManualUnitTestedCountUnaffected(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const partID = 3013
	const buildID = 8203

	buildPage := func() string {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/part/%d/build", partID), nil)
		rec := httptest.NewRecorder()
		h.PartBuild(rec, withID(req, partID))
		assertStatus(t, "PartBuild", rec, http.StatusOK)
		return rec.Body.String()
	}

	before := buildPage()
	if !strings.Contains(before, "1 / 1") {
		t.Fatalf("PartBuild(3013) before: expected tested count \"1 / 1\" for build %d, got body: %s", buildID, before)
	}

	serial := smokeUniq("SN-MANUAL-BUILD")
	insertUnit := `INSERT INTO unit (part_id, build_id, serial_number, source) VALUES ($1, $2, $3, 'manual') RETURNING id`
	var unitID int
	if err := h.queryRowContext(ctx, insertUnit, partID, buildID, serial).Scan(&unitID); err != nil {
		t.Fatalf("insert manual unit: %v", err)
	}
	defer smokeExec(ctx, h, `DELETE FROM unit WHERE id = $1`, unitID)

	after := buildPage()
	if strings.Contains(after, "2 / 1") {
		t.Errorf("PartBuild(3013) after adding manual unit: tested count inflated to \"2 / 1\", got body: %s", after)
	}
	if !strings.Contains(after, "1 / 1") {
		t.Errorf("PartBuild(3013) after adding manual unit: expected tested count still \"1 / 1\", got body: %s", after)
	}
}

// TestIntegration_UnitSerialLocked verifies #799's unitSerialLocked: true once any
// locked form_record points at the unit, false otherwise. Seed unit 8504 (manual,
// #799) has no form_record pointing at it at all, covering the false case; a
// temporary locked record is inserted against seed unit 8501 to cover the true
// case without disturbing the existing (unlocked) seed records 7013/7014 that
// also reference 8501.
func TestIntegration_UnitSerialLocked(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const lockedUnit = 8501
	const unlockedUnit = 8504 // manual unit, #799 — no records reference it

	var recID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active, unit_id) VALUES (6001, 3013, $1, 'ASM-1003', 'Widget Deluxe Assembly', '', '', TRUE, TRUE, $2) RETURNING id`,
		smokeUniq("SN-LOCK"), lockedUnit).Scan(&recID); err != nil {
		t.Fatalf("seed locked record (ArxDev may need reseed): %v", err)
	}
	defer smokeExec(ctx, h, `DELETE FROM form_record WHERE id = $1`, recID)

	locked, err := h.inventory().UnitSerialLocked(ctx, lockedUnit)
	if err != nil {
		t.Fatalf("unitSerialLocked(%d): %v", lockedUnit, err)
	}
	if !locked {
		t.Errorf("unitSerialLocked(%d) = false, want true (locked record %d points at it)", lockedUnit, recID)
	}

	unlocked, err := h.inventory().UnitSerialLocked(ctx, unlockedUnit)
	if err != nil {
		t.Fatalf("unitSerialLocked(%d): %v", unlockedUnit, err)
	}
	if unlocked {
		t.Errorf("unitSerialLocked(%d) = true, want false (no record references it)", unlockedUnit)
	}
}
