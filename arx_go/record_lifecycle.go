package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"arx/arx_go/models"
	"arx/internal/records"
)

// recordsTx runs fn against a records service bound to one transaction, so a state change and the
// audit event that records it commit or roll back together.
func (h *Handler) recordsTx(ctx context.Context, fn func(*records.Service) error) error {
	tx, err := h.beginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(records.New(tx)); err != nil {
		return err
	}
	return tx.Commit()
}

// LockRecord — POST /records/{id}/lock
// Sets locked=1 on the record and writes a 'locked' event to record_events.
func (h *Handler) LockRecord(w http.ResponseWriter, r *http.Request) {
	recordID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	username := ""
	if u := h.currentUser(r); u != nil {
		username = u.Username
	}

	// Lock and, on transition, log the 'completed' event + result snapshot (#251).
	if _, err := h.completeRecordTx(r.Context(), recordID, 0, username); err != nil {
		if errors.Is(err, errRecordNeedsLot) {
			http.Error(w, errRecordNeedsLot.Error(), http.StatusBadRequest)
			return
		}
		serverError(w, "lock error", err)
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/records/%d", recordID), http.StatusSeeOther)
}

// ApproveRecord — POST /records/{id}/approve
// Reviewer sign-off (#249). Requires the can_approve_records permission and a Complete
// record (is_locked=1, is_approved=0). Sets is_approved=1 and logs an 'approved' event.
func (h *Handler) ApproveRecord(w http.ResponseWriter, r *http.Request) {
	recordID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	u := h.currentUser(r)
	if u == nil || !u.CanApproveRecords {
		http.Error(w, "you do not have permission to approve records", http.StatusForbidden)
		return
	}

	if err := h.recordsTx(r.Context(), func(svc *records.Service) error {
		approved, err := svc.ApproveRecord(r.Context(), recordID)
		if err != nil || !approved {
			return err
		}
		_, err = svc.InsertRecordEvent(r.Context(), recordID, "approved", u.Username, "")
		return err
	}); err != nil {
		serverError(w, "approve error", err)
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/records/%d", recordID), http.StatusSeeOther)
}

// UnlockRecord — POST /records/{id}/unlock
// Requires a comment, returns the record to WIP, and writes an 'unlocked' event. Unlocking an
// approved record requires the can_approve_records permission (#249).
func (h *Handler) UnlockRecord(w http.ResponseWriter, r *http.Request) {
	recordID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}

	comment := strings.TrimSpace(r.FormValue("comment"))
	if comment == "" {
		http.Error(w, "a comment is required to unlock a record", http.StatusBadRequest)
		return
	}

	// Approved records may only be unlocked by a TR reviewer. This read gives the 403; the UPDATE
	// re-checks under the row lock, so an approval that lands in between still wins.
	rec, err := h.records().GetRecord(r.Context(), recordID)
	if err == sql.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "unlock error", err)
		return
	}
	u := h.currentUser(r)
	reviewer := u != nil && u.CanApproveRecords
	if rec.IsApproved && !reviewer {
		http.Error(w, "only a TR reviewer can unlock an approved record", http.StatusForbidden)
		return
	}

	username := ""
	if u != nil {
		username = u.Username
	}

	if err := h.recordsTx(r.Context(), func(svc *records.Service) error {
		unlocked, err := svc.UnlockRecord(r.Context(), recordID, reviewer)
		if err != nil || !unlocked {
			return err
		}
		_, err = svc.InsertRecordEvent(r.Context(), recordID, "unlocked", username, comment)
		return err
	}); err != nil {
		serverError(w, "unlock error", err)
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/records/%d", recordID), http.StatusSeeOther)
}

// BulkLockRecords — POST /forms/{id}/records/bulk-lock
// Marks multiple WIP records as Complete (is_locked=1) and logs a 'completed' event per record.
// The form_id guard in the UPDATE ensures records belong to this form.
func (h *Handler) BulkLockRecords(w http.ResponseWriter, r *http.Request) {
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}

	username := ""
	if u := h.currentUser(r); u != nil {
		username = u.Username
	}

	var locked int
	for _, raw := range r.Form["record_ids[]"] {
		id, err := strconv.Atoi(raw)
		if err != nil || id <= 0 {
			continue
		}
		if ok, err := h.completeRecordTx(r.Context(), id, formID, username); err == nil && ok {
			locked++
		}
	}

	http.Redirect(w, r, fmt.Sprintf("/forms/%d/records?locked=%d", formID, locked), http.StatusSeeOther)
}

// errRecordNeedsLot is returned by completeRecordTx when a lot-tracked part's record has
// no lot linked yet (#687) — surfaced by callers as a 400, not a server error.
var errRecordNeedsLot = errors.New("a lot must be selected before this record can be completed — the tested part is lot-tracked")

// snapshotRecordResults copies the record's current data-row results (result) into
// record_event_results, linked to the given Complete event, with parameter/specification/units
// resolved as the record view shows them (#468; query-derived values from the last save). Rows are
// inserted in the record's frozen display order (test_order, falling back to form_row_id order) so the
// snapshot renders by id. Headings (type > 0) are not captured. svc runs on the caller's tx.
func (h *Handler) snapshotRecordResults(ctx context.Context, svc *records.Service, eventID, recordID int) error {
	rec, err := svc.GetRecord(ctx, recordID)
	if err != nil {
		return err
	}
	rows, err := svc.ListResults(ctx, recordID)
	if err != nil {
		return err
	}
	hdr, err := svc.GetFormHeader(ctx, rec.FormID)
	if err != nil {
		return err
	}
	liveSteps, err := h.loadSteps(ctx, svc, rec.FormID)
	if err != nil {
		return err
	}
	record, form, results := testRecord(rec), testForm(hdr), testResults(rows)
	res := newStepResolver(recordStepSet(results, liveSteps), recordStepCtx(results, &record, &form))
	byTest := map[int]models.RecordResultSnapshot{}
	for _, r := range rows {
		if r.Type != 0 {
			continue
		}
		rs := res.step(r.FormRowID)
		s := models.RecordResultSnapshot{TestID: r.FormRowID, Parameter: rs.Parameter, Specification: rs.Specification,
			SpecUnits: rs.SpecUnits, Result: r.Result, Comment: r.Comment}
		if r.PassFail.Valid {
			s.PassFail = &r.PassFail.Bool
		}
		byTest[s.TestID] = s
	}

	for _, tid := range orderedResultIDs(rec.TestOrder, byTest) {
		s := byTest[tid]
		if err := svc.InsertEventResult(ctx, records.EventResult{EventID: eventID, FormRowID: tid, Parameter: s.Parameter,
			Specification: s.Specification, SpecUnits: s.SpecUnits, Result: s.Result, PassFail: s.PassFail, Comment: s.Comment}); err != nil {
			return err
		}
	}
	return nil
}

// orderedResultIDs returns the form_row_ids present in byTest, ordered by their position in the
// record's test_order; ids absent from test_order (or all of them when test_order is empty,
// e.g. a legacy record) are appended in ascending numeric order so nothing is dropped.
func orderedResultIDs(testOrder string, byTest map[int]models.RecordResultSnapshot) []int {
	var out []int
	seen := map[int]bool{}
	for _, tid := range (&models.TestRecord{TestOrder: testOrder}).OrderedTestIDs() {
		if _, ok := byTest[tid]; ok && !seen[tid] {
			out = append(out, tid)
			seen[tid] = true
		}
	}
	var rest []int
	for tid := range byTest {
		if !seen[tid] {
			rest = append(rest, tid)
		}
	}
	sort.Ints(rest)
	return append(out, rest...)
}

// loadEventSnapshots returns the result snapshot for each Complete event of a record, keyed
// by event_id and already diffed against the previous Complete snapshot (added/changed/
// unchanged). Events without a snapshot are absent from the map.
func (h *Handler) loadEventSnapshots(ctx context.Context, recordID int) (map[int][]models.SnapshotDiffRow, error) {
	rows, err := h.records().ListEventResults(ctx, recordID)
	if err != nil {
		return nil, err
	}

	var order []int // event ids in chronological order
	grouped := map[int][]models.RecordResultSnapshot{}
	for _, e := range rows {
		s := models.RecordResultSnapshot{EventID: e.EventID, TestID: e.FormRowID, Parameter: e.Parameter,
			Specification: e.Specification, SpecUnits: e.SpecUnits, Result: e.Result, PassFail: e.PassFail, Comment: e.Comment}
		if _, ok := grouped[s.EventID]; !ok {
			order = append(order, s.EventID)
		}
		grouped[s.EventID] = append(grouped[s.EventID], s)
	}

	out := map[int][]models.SnapshotDiffRow{}
	var prev []models.RecordResultSnapshot
	for _, eid := range order {
		out[eid] = diffSnapshot(grouped[eid], prev)
		prev = grouped[eid]
	}
	return out, nil
}

// completeRecordTx locks one WIP record and, on transition, logs the 'completed' event and
// captures the result snapshot (#251) — all in a single tx. When formID > 0 the UPDATE is
// scoped to that form (bulk complete). Returns true if the record was newly completed.
func (h *Handler) completeRecordTx(ctx context.Context, recordID, formID int, username string) (bool, error) {
	tx, err := h.beginTx(ctx)
	if err != nil {
		return false, err
	}
	committed := false
	defer func() {
		if !committed {
			tx.Rollback()
		}
	}()

	// #677/#687 — the lot-tracked-needs-a-lot gate is disabled for 0.6.0: the lot/build
	// picker UI is hidden (unfinished, deferred to v0.7.0 #702), so there's no way for a
	// user to satisfy this check. Re-enable alongside the picker. See
	// docs/plans/677-hide-testrecord-lot-linkage.md

	svc := records.New(tx)
	completed, err := svc.CompleteRecord(ctx, recordID, formID)
	if err != nil {
		return false, err
	}
	if completed {
		if err := h.logCompletionSnapshot(ctx, svc, recordID, username); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	committed = true
	return completed, nil
}

// logCompletionSnapshot writes the 'completed' record_events row for a just-locked record and
// captures its result snapshot, within the caller's tx (svc). Shared by single + bulk lock.
func (h *Handler) logCompletionSnapshot(ctx context.Context, svc *records.Service, recordID int, username string) error {
	eventID, err := svc.InsertRecordEvent(ctx, recordID, "completed", username, "")
	if err != nil {
		return err
	}
	return h.snapshotRecordResults(ctx, svc, eventID, recordID)
}

// diffSnapshot annotates each row of a Complete-event result snapshot with how it changed
// vs. the previous Complete snapshot, matching on form_row_id. prev is nil for the earliest
// snapshot, in which case every row is "unchanged" (a plain baseline with nothing to diff).
func diffSnapshot(curr, prev []models.RecordResultSnapshot) []models.SnapshotDiffRow {
	prevByTest := make(map[int]models.RecordResultSnapshot, len(prev))
	for _, p := range prev {
		prevByTest[p.TestID] = p
	}

	out := make([]models.SnapshotDiffRow, 0, len(curr))
	for _, row := range curr {
		status := "unchanged"
		if prev != nil {
			p, ok := prevByTest[row.TestID]
			switch {
			case !ok:
				status = "added"
			case row.Result != p.Result || row.Comment != p.Comment || !boolPtrEqual(row.PassFail, p.PassFail) ||
				row.Specification != p.Specification || row.SpecUnits != p.SpecUnits || row.Parameter != p.Parameter:
				status = "changed"
			}
		}
		out = append(out, models.SnapshotDiffRow{RecordResultSnapshot: row, Status: status})
	}
	return out
}

// boolPtrEqual reports whether two *bool hold the same value (both nil counts as equal).
func boolPtrEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
