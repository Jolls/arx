//go:build integration

package main

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// SaveResults phase coverage (#524): the 400 bodies and their precedence, the build panel's checks and
// its lot-part path, the lot note, and next_due_date — the branches the phase split moves that nothing
// else pinned. All data is created in-test.

// TestIntegration_SaveResults_BadRequestBodies pins each 400's exact body, which phase's 400 wins when
// several apply, and that the result written before the failure rolls back.
func TestIntegration_SaveResults_BadRequestBodies(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	cases := []struct {
		name  string
		extra url.Values
		pre   string
		body  string
	}{
		{"bad lot", url.Values{"lot_id": {"abc"}}, "", "invalid lot or build selection\n"},
		{"bad due date", url.Values{"next_due_date": {"2027-13-45"}}, "", "invalid next due date\n"},
		{"bad qty", url.Values{"build_panel": {"1"}, "qty": {"abc"}}, "", "Invalid quantity\n"},
		{"no BOM", url.Values{"build_panel": {"1"}, "qty": {"1"}}, "", "This part has no BOM, so there is nothing to build.\n"},
		{"already linked", url.Values{"build_panel": {"1"}}, `UPDATE form_record SET build_id=8201 WHERE id=$1`,
			"This record is already linked to a build.\n"},
		{"lot before due date", url.Values{"lot_id": {"abc"}, "next_due_date": {"bad"}}, "", "invalid lot or build selection\n"},
		{"due date before build", url.Values{"next_due_date": {"bad"}, "build_panel": {"1"}, "qty": {"abc"}}, "",
			"invalid next due date\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recordID, testID, cleanup := seedSRRecord(t, h, ctx)
			defer cleanup()
			if c.pre != "" {
				repExec(t, h, c.pre, recordID)
			}
			vals := url.Values{"result_" + strconv.Itoa(testID): {"9.99"}}
			for k, v := range c.extra {
				vals[k] = v
			}
			rec := saveResults(h, recordID, vals)
			assertStatus(t, c.name, rec, 400)
			if got := rec.Body.String(); got != c.body {
				t.Errorf("body = %q, want %q", got, c.body)
			}
			if got := resultOf(t, h, ctx, recordID, testID); got != "5.00" {
				t.Errorf("result = %q, want 5.00 (rolled back)", got)
			}
		})
	}
}

// TestIntegration_SaveResults_BuildPanelSerialNeedsSerial: a serial part's build panel needs the record's
// serial, and that check runs before the no-BOM check.
func TestIntegration_SaveResults_BuildPanelSerialNeedsSerial(t *testing.T) {
	h := liveHandler(t)
	partID, _ := noBOMSerialPart(t, h)
	f := recForm(t, h)
	r := recRecord(t, h, f, partID, "", "2026-07-01 10:00", "New Release", false, true, 2)
	rec := wPost(h.SaveResults, "/records/x/save", url.Values{"build_panel": {"1"}}, r)
	assertStatus(t, "serial needed", rec, 400)
	if got, want := rec.Body.String(), "Enter a serial number before building this unit.\n"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

// TestIntegration_SaveResults_BuildPanelMissingLotPick: building a part whose BOM has a lot-controlled
// component without picking that component's lot is a 400.
func TestIntegration_SaveResults_BuildPanelMissingLotPick(t *testing.T) {
	h := liveHandler(t)
	r := repInsert(t, h, `INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description,
		record_type, test_order, is_locked, is_active) VALUES (6001, 3013, $1, 'ASM-1003', 'Widget Deluxe Assembly', '', '', FALSE, TRUE)
		RETURNING id`, []any{smokeUniq("SN-G3-PICK")}, `DELETE FROM form_record WHERE id=$1`)
	rec := wPost(h.SaveResults, "/records/x/save", url.Values{"build_panel": {"1"}}, r)
	assertStatus(t, "missing pick", rec, 400)
	if got, want := rec.Body.String(), "Select a lot to consume for lot-controlled component "; !strings.HasPrefix(got, want) {
		t.Errorf("body = %q, want prefix %q", got, want)
	}
}

// TestIntegration_SaveResults_BuildPanelLotPartLinksBuildAndLot: a lot part's build panel builds the posted
// qty and links the record to the new build and its output lot, with no unit.
func TestIntegration_SaveResults_BuildPanelLotPartLinksBuildAndLot(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	recordID, cl := seedBuildReturnRecord(t, h, ctx, false)
	defer cl()
	repExec(t, h, `UPDATE form_record SET subject_part_number='ASM-1002', subject_pn_description='Sub-Assembly',
		record_type='', test_order='' WHERE id=$1`, recordID)
	rec := wPost(h.SaveResults, "/records/x/save", url.Values{"build_panel": {"1"}, "qty": {"2"}, "lot[3007]": {"8301"}}, recordID)
	assertStatus(t, "lot build", rec, 303)
	var buildPart, outLot, lotID int
	var unitNull bool
	wScan(t, h, `SELECT b.part_id, COALESCE(b.output_lot_id,0), COALESCE(r.lot_id,0), r.unit_id IS NULL
		FROM form_record r JOIN build b ON b.id = r.build_id WHERE r.id=$1`, []any{recordID}, &buildPart, &outLot, &lotID, &unitNull)
	if buildPart != brOutputPart || outLot == 0 || lotID != outLot || !unitNull {
		t.Errorf("build part %d, output lot %d, record lot %d, unit null %v; want part %d, record lot = output lot, no unit",
			buildPart, outLot, lotID, unitNull, brOutputPart)
	}
}

// g3Lot creates a lot of partID, cleaned up after the records that point at it.
func g3Lot(t *testing.T, h *Handler, partID int) int {
	t.Helper()
	return repInsert(t, h, `INSERT INTO lot (part_id, lot_number, lot_description) VALUES ($1,$2,'g3 lot') RETURNING id`,
		[]any{partID, smokeUniq("LOT-G3")}, `UPDATE form_record SET lot_id=NULL WHERE lot_id=$1`, `DELETE FROM lot WHERE id=$1`)
}

func lotNotes(t *testing.T, h *Handler, lotID int) string {
	t.Helper()
	var notes string
	wScan(t, h, `SELECT COALESCE(notes,'') FROM lot WHERE id=$1`, []any{lotID}, &notes)
	return notes
}

// TestIntegration_SaveResults_LotNoteAppendsToPickedLot: the lot-note box appends a stamped, trimmed
// line to the picked lot.
func TestIntegration_SaveResults_LotNoteAppendsToPickedLot(t *testing.T) {
	h := liveHandler(t)
	partID, _ := repPart(t, h, "ASM")
	repExec(t, h, `UPDATE part SET tracking_mode='lot' WHERE id=$1`, partID)
	lotID := g3Lot(t, h, partID)
	f := recForm(t, h)
	r := recRecord(t, h, f, partID, smokeUniq("SN-G3-LN"), "2026-07-01 10:00", "New Release", false, true, 2)
	rec := wPost(h.SaveResults, "/records/x/save", url.Values{"lot_id": {strconv.Itoa(lotID)}, "lot_note": {"  g3 note  "}}, r)
	assertStatus(t, "lot note", rec, 303)
	if n := lotNotes(t, h, lotID); !strings.Contains(n, "[admin ") || !strings.HasSuffix(n, "] g3 note") {
		t.Errorf("lot notes = %q, want an [admin <date>] g3 note line", n)
	}
	var got int
	wScan(t, h, `SELECT COALESCE(lot_id,0) FROM form_record WHERE id=$1`, []any{r}, &got)
	if got != lotID {
		t.Errorf("record lot = %d, want %d", got, lotID)
	}
}

// TestIntegration_SaveResults_LotNoteWithoutLotIgnored: a lot note with no lot picked is dropped and the
// save still succeeds.
func TestIntegration_SaveResults_LotNoteWithoutLotIgnored(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	recordID, _, cleanup := seedSRRecord(t, h, ctx)
	defer cleanup()
	rec := saveResults(h, recordID, url.Values{"lot_note": {"x"}, "record_type": {"Re-Test"}})
	assertStatus(t, "note without lot", rec, 303)
	var rt string
	wScan(t, h, `SELECT COALESCE(record_type,'') FROM form_record WHERE id=$1`, []any{recordID}, &rt)
	if rt != "Re-Test" {
		t.Errorf("record_type = %q, want Re-Test", rt)
	}
}

// TestIntegration_SaveResults_LotNoteBeforeQ8Reset: on a serial part the lot note lands on the picked lot
// even though the record's lot moves onto the minted unit (Q8) in the same save.
func TestIntegration_SaveResults_LotNoteBeforeQ8Reset(t *testing.T) {
	h := liveHandler(t)
	partID, _ := noBOMSerialPart(t, h)
	lotID := g3Lot(t, h, partID)
	f := recForm(t, h)
	serial := smokeUniq("SN-G3-Q8")
	r := recRecord(t, h, f, partID, serial, "2026-07-01 10:00", "New Release", false, true, 2)
	wCleanupUnit(t, h, partID, serial, r)
	rec := wPost(h.SaveResults, "/records/x/save", url.Values{"lot_id": {strconv.Itoa(lotID)}, "lot_note": {"q8 note"}}, r)
	assertStatus(t, "q8 note", rec, 303)
	if n := lotNotes(t, h, lotID); !strings.HasSuffix(n, "] q8 note") {
		t.Errorf("lot notes = %q, want a q8 note line", n)
	}
	var recLotNull, unitSet bool
	var unitLot int
	wScan(t, h, `SELECT r.lot_id IS NULL, r.unit_id IS NOT NULL, COALESCE(u.lot_id,0)
		FROM form_record r LEFT JOIN unit u ON u.id = r.unit_id WHERE r.id=$1`, []any{r}, &recLotNull, &unitSet, &unitLot)
	if !recLotNull || !unitSet || unitLot != lotID {
		t.Errorf("record lot null %v, unit set %v, unit lot %d; want true, true, %d", recLotNull, unitSet, unitLot, lotID)
	}
}

// TestIntegration_SaveResults_NextDueDateSavedAndCleared: next_due_date saves with the record and a blank
// one clears it.
func TestIntegration_SaveResults_NextDueDateSavedAndCleared(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	recordID, _, cleanup := seedSRRecord(t, h, ctx)
	defer cleanup()
	assertStatus(t, "set due", saveResults(h, recordID, url.Values{"next_due_date": {"2027-01-15"}}), 303)
	var due string
	wScan(t, h, `SELECT COALESCE(to_char(next_due_date,'YYYY-MM-DD'),'') FROM form_record WHERE id=$1`, []any{recordID}, &due)
	if due != "2027-01-15" {
		t.Errorf("next_due_date = %q, want 2027-01-15", due)
	}
	assertStatus(t, "clear due", saveResults(h, recordID, url.Values{}), 303)
	wScan(t, h, `SELECT COALESCE(to_char(next_due_date,'YYYY-MM-DD'),'') FROM form_record WHERE id=$1`, []any{recordID}, &due)
	if due != "" {
		t.Errorf("next_due_date = %q, want cleared", due)
	}
}
