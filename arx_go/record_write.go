package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"arx/internal/docfiles"
	"arx/internal/inventory"
	"arx/internal/parts"
	"arx/internal/records"
)

// serialAllocLockNS namespaces the per-form advisory lock that serializes
// auto serial allocation in CreateRecord (arx-legacy#369, #33).
const serialAllocLockNS = 369

// isAutoSerial reports whether the submitted serial number is the unchanged
// GET-time suggestion (the user accepted the default), meaning the server should
// re-derive it atomically. A differing value is a deliberate manual override.
func isAutoSerial(submitted, suggested string) bool {
	return strings.TrimSpace(submitted) == strings.TrimSpace(suggested)
}

// NewRecord — GET /forms/{id}/records/new
func (h *Handler) NewRecord(w http.ResponseWriter, r *http.Request) {
	formID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	form, err := h.records().GetFormHeader(r.Context(), formID)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	// BOM lookup: parts listed under the form's own part number in PL. Best-effort: an error leaves the picker empty.
	bomParts, _ := h.records().ListBOMParts(r.Context(), form.PartNumberID)

	// Next serial number: form prefix + (max matching numeric suffix + 1), defaulting to 1 if none exist.
	// This is only a suggestion shown in the form; CreateRecord re-derives the SN
	// atomically under a lock when the user accepts it, closing the concurrent-create race (#369).
	nextSNStr := records.FormatSerial(form.SerialPrefix, form.SerialPad, 1)
	if sn, err := h.records().NextSerial(r.Context(), formID, form.SerialPrefix, form.SerialPad, nil); err == nil {
		nextSNStr = sn
	}

	h.render(w, r, "records/record_new.html", map[string]any{
		"Form":      form,
		"BOMParts":  bomParts,
		"NextSN":    nextSNStr,
		"Today":     h.userNow(r).Format("2006-01-02T15:04"),
		"ActiveTab": "records",
	})
}

// NewRecordUnits — GET /forms/{id}/records/new/units?bom_pnid=N. For the new-record serial picker (#451):
// the selected Unit Under Test's existing unit serials, plus the suggested next serial for that UUT
// (what CreateRecord will allocate for an accepted default).
func (h *Handler) NewRecordUnits(w http.ResponseWriter, r *http.Request) {
	formID, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	pnid, err := strconv.Atoi(r.URL.Query().Get("bom_pnid"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	hdr, err := h.records().GetFormHeader(r.Context(), formID)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	units, err := h.inventory().ListPartUnits(r.Context(), pnid)
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	next, err := h.records().NextSerial(r.Context(), formID, hdr.SerialPrefix, hdr.SerialPad, &pnid)
	if err != nil {
		serverError(w, "serial number error", err)
		return
	}
	serials := make([]string, 0, len(units))
	for _, u := range units {
		serials = append(serials, u.SerialNumber)
	}
	writeJSON(w, map[string]any{"serials": serials, "next": next})
}

// CreateRecord — POST /forms/{id}/records/new
func (h *Handler) CreateRecord(w http.ResponseWriter, r *http.Request) {
	formID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}

	form, err := h.records().GetFormHeader(r.Context(), formID)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	serialNumber := strings.TrimSpace(r.FormValue("serial_number"))
	suggestedSN := strings.TrimSpace(r.FormValue("suggested_serial_number"))
	recordType := strings.TrimSpace(r.FormValue("record_type"))
	instrumentType := strings.TrimSpace(r.FormValue("instrument_type"))

	// Resolve the selected BOM part into denormalized PN fields.
	var snPN, snDesc string
	var partNumberID *int
	if pnidStr := r.FormValue("bom_pnid"); pnidStr != "" {
		if pnid, convErr := strconv.Atoi(pnidStr); convErr == nil {
			pn, description, lookupErr := h.records().GetPartLabel(r.Context(), pnid)
			switch {
			case lookupErr == nil:
				snPN = pn
				snDesc = description
				partNumberID = &pnid
			case !errors.Is(lookupErr, sql.ErrNoRows): // an unknown part id just leaves the subject blank
				serverError(w, "query error", lookupErr)
				return
			}
		}
	}

	recordDate := h.userNow(r)
	if rdStr := r.FormValue("record_date"); rdStr != "" {
		if rd, parseErr := time.Parse("2006-01-02T15:04", rdStr); parseErr == nil {
			recordDate = rd
		} else if rd, parseErr := time.Parse("2006-01-02", rdStr); parseErr == nil {
			recordDate = rd
		}
	}

	var abort func()
	var newID int
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := records.New(tx)

		// SN allocation is atomic when the user accepted the suggested default (#369).
		// Re-derive the next per-form SN inside the transaction under a lock so two
		// concurrent creates for the same form get N and N+1, not the same value.
		// A user-typed override (serialNumber != suggestedSN) is inserted as-is.
		if isAutoSerial(serialNumber, suggestedSN) {
			// Serialize concurrent auto-allocations for this form: the xact-scoped
			// advisory lock is held until tx commit/rollback, so the MAX()+1 read and
			// the INSERT below are atomic w.r.t. other creates on the same form.
			if err = svc.LockSerialAllocation(r.Context(), serialAllocLockNS, formID); err != nil {
				abort = func() { serverError(w, "serial lock error", err) }
				return errTxAbort
			}
			// Also skip past the chosen UUT's existing unit serials (#450), so the default never reuses one.
			serialNumber, err = svc.NextSerial(r.Context(), formID, form.SerialPrefix, form.SerialPad, partNumberID)
			if err != nil {
				abort = func() { serverError(w, "serial number error", err) }
				return errTxAbort
			}
		}

		newID, err = svc.InsertRecord(r.Context(), records.NewRecord{
			FormID: formID, PartID: partNumberID, SerialNumber: serialNumber, SubjectPartNumber: snPN,
			SubjectPnDescription: snDesc, RecordType: recordType, InstrumentType: instrumentType,
			TestOrder: form.TestOrder, RecordDate: recordDate, FormRevision: form.Revision,
		})
		if err != nil {
			abort = func() { serverError(w, "insert error", err) }
			return errTxAbort
		}

		// Freeze the record from the start: materialize a snapshot row per applicable step (#487).
		rec := records.Record{
			ID: newID, FormID: formID, SerialNumber: serialNumber,
			SubjectPartNumber: snPN, SubjectPnDescription: snDesc, RecordType: recordType,
			InstrumentType: instrumentType, RecordDate: &recordDate, TestOrder: form.TestOrder,
		}
		if err := h.materializeRecordSteps(r.Context(), svc, &rec, &form); err != nil {
			abort = func() { serverError(w, "materialize error", err) }
			return errTxAbort
		}

		return nil
	}); err != nil {
		if abort != nil {
			abort()
		} else {
			serverError(w, "commit error", err)
		}
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/records/%d/edit", newID), http.StatusSeeOther)
}

// materializeRecordSteps creates a frozen result snapshot row for every applicable step in the
// form's order at record creation (#487): headings included (type > 0); archived and non-applicable
// instrument-type data steps skipped. The definition is copied as-is — tokens, math and queries resolve
// at render/save (#468), so a later record-type edit still reaches {record.type}. result/comment/pass_fail
// start empty. svc runs on the caller's tx, the step read included.
func (h *Handler) materializeRecordSteps(ctx context.Context, svc *records.Service, record *records.Record, form *records.TestForm) error {
	steps, err := h.loadSteps(ctx, svc, form.ID)
	if err != nil {
		return err
	}
	ids := record.OrderedTestIDs()
	if len(ids) == 0 {
		ids = form.OrderedTestIDs()
	}
	for _, tid := range ids {
		step, ok := steps[tid]
		if !ok {
			continue
		}
		if step.Archived {
			continue
		}
		if step.Type == 0 && !stepAppliesToRecord(step.InstrumentTypes, record.InstrumentType) {
			continue
		}
		if err := svc.InsertResult(ctx, record.ID, tid, resultDef(step), nil, nil, nil); err != nil {
			return err
		}
	}
	return nil
}

// DuplicateRecord — POST /records/{id}/duplicate
// Creates a new WIP record with the same serial number as the source, copying all result rows.
// Redirects to the new record's edit view on success.
func (h *Handler) DuplicateRecord(w http.ResponseWriter, r *http.Request) {
	recordID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	var abort func()
	var newID int
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := records.New(tx)

		// A duplicate is a fresh re-test: dated now and capturing the CURRENT form revision, not the
		// source's frozen one (#260). unit_id is carried over unchanged: a retest points at the SAME
		// serialized unit as the source record (#745, design §2/§5), never a new unit row.
		var err error
		newID, err = svc.DuplicateRecord(r.Context(), recordID)
		if errors.Is(err, sql.ErrNoRows) {
			abort = func() { http.NotFound(w, r) }
			return errTxAbort
		}
		if err != nil {
			abort = func() { serverError(w, "insert error", err) }
			return errTxAbort
		}
		if err := svc.CopyResults(r.Context(), recordID, newID); err != nil {
			abort = func() { serverError(w, "insert error", err) }
			return errTxAbort
		}

		return nil
	}); err != nil {
		if abort != nil {
			abort()
		} else {
			serverError(w, "commit error", err)
		}
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/records/%d/edit", newID), http.StatusSeeOther)
}

// claimWIPRecord takes the WIP record's row lock (#191) and reads it. The claim runs first so the row lock
// serializes against Lock/Complete and a concurrent save; a locked record (claim took no row) is a
// redirectErr to its view page, a missing one a 404. claimMsg is the 500 message for a failed claim.
func claimWIPRecord(ctx context.Context, svc *records.Service, recordID int, claimMsg string) (records.Record, error) {
	claimed, err := svc.ClaimRecord(ctx, recordID)
	if err != nil {
		return records.Record{}, serverErr(claimMsg, err)
	}
	record, err := svc.GetRecord(ctx, recordID)
	if errors.Is(err, sql.ErrNoRows) {
		return records.Record{}, &statusErr{Code: http.StatusNotFound, Msg: "404 page not found"}
	}
	if err != nil {
		return records.Record{}, serverErr("query error", err)
	}
	if !claimed {
		return records.Record{}, &redirectErr{URL: fmt.Sprintf("/records/%d", recordID)}
	}
	return record, nil
}

// SaveResults — POST /records/{id}/edit
func (h *Handler) SaveResults(w http.ResponseWriter, r *http.Request) {
	recordID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}

	// #468: named queries a spec bound or nominal needs run first, outside the tx, so a remote query
	// never holds the record's row lock or needs a second pool connection mid-tx (#432).
	queries, err := h.saveQueryValues(r.Context(), recordID, r.Form)
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	// #191: every write below happens in this one transaction.
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := records.New(tx)
		record, err := claimWIPRecord(r.Context(), svc, recordID, "could not save record")
		if err != nil {
			return err
		}
		if err := h.persistResults(r, svc, recordID, record, queries); err != nil {
			return err
		}

		// #677: lot/build linkage saves with the record's other metadata (blank clears it).
		// invSvc is tx-backed (#432) so these reads don't need a second pool connection
		// while this handler's own save transaction is open.
		invSvc := inventory.New(tx)
		save, trackingMode, err := h.recordSaveArgs(r, svc, invSvc, record.PartID)
		if err != nil {
			return err
		}
		if err := h.buildAtTest(r, invSvc, &record, trackingMode, &save); err != nil {
			return err
		}

		// #872: the lot-note box on this page contributes an append-only delta — only the new
		// text is posted and appendLotNote concatenates server-side, so two testers with this
		// page open for a whole session both land their line instead of one overwriting the
		// other's page-load copy. Placed here so a note can follow a lot the build above just
		// created, and while save.LotID still holds the lot — the Q8 reset below nils it out.
		if lotNote := strings.TrimSpace(r.FormValue("lot_note")); lotNote != "" && save.LotID != nil {
			username := ""
			if u := h.currentUser(r); u != nil {
				username = u.Username
			}
			if err := h.appendLotNote(r.Context(), tx, *save.LotID, lotNote, username); err != nil {
				return serverErr("could not save lot note", err)
			}
		}

		if save.UnitID, err = recordUnit(r.Context(), invSvc, &record, trackingMode, save.BuildID, save.LotID); err != nil {
			return err
		}
		if save.UnitID != nil {
			save.LotID, save.BuildID = nil, nil // Q8: provenance lives on the unit, not the record
		}
		if err := svc.UpdateRecordAfterSave(r.Context(), recordID, save); err != nil {
			return serverErr("could not save record", err)
		}
		return nil
	}); err != nil {
		fail(w, r, err, "commit error")
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/records/%d", recordID), http.StatusSeeOther)
}

// persistResults writes a results save's result rows and stored evaluations (#468, #487): changed rows
// are updated, a legacy record's first value materializes its snapshot row, and every existing row's
// bounds and P/F are re-stored. svc runs on the save's tx.
func (h *Handler) persistResults(r *http.Request, svc *records.Service, recordID int, record records.Record, queries map[string]string) error {
	// Form context for resolving {form.X} tokens when snapshotting (#487).
	form, err := svc.GetFormHeader(r.Context(), record.FormID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return serverErr("query error", err) // a failed statement aborts the Postgres tx
	}

	// Load steps for pass_fail computation and INSERT snapshots.
	steps, err := h.loadSteps(r.Context(), svc, record.FormID)
	if err != nil {
		return serverErr("query error", err)
	}

	// Load existing results keyed by form_row_id — used for change detection and UPDATE vs INSERT.
	// The frozen snapshot is what edits re-evaluate P/F against, not the live definition (#487).
	existing := map[int]records.TestResult{}
	saved, err := svc.ListResults(r.Context(), recordID)
	if err != nil {
		return serverErr("query error", err)
	}
	for _, x := range saved {
		existing[x.FormRowID] = x
	}

	// #468: resolve every step against the full submitted value map (so a changed upstream value
	// re-evaluates downstream P/F), with the queries run afresh before the tx (a query that failed
	// keeps its stored value). The record type being saved is what {record.type} sees.
	results := testResults(saved)
	evalRec := record
	if _, ok := r.Form["record_type"]; ok {
		evalRec.RecordType = strings.TrimSpace(r.FormValue("record_type"))
	}
	sc := records.RecordStepCtx(results, &evalRec, &form)
	sc.Queries, sc.RerunQueries = queries, true
	submittedValues(sc.Values, r.Form)
	stepSet := records.RecordStepSet(results, steps)
	noSnapshot := func(x records.TestResult) bool { return x.SpecMin == "" && x.SpecMax == "" && x.PfType == "" }
	for id, x := range existing {
		// A pre-#487 row with empty snapshot columns whose value changes evaluates against the live
		// definition, as before #468.
		changed := sc.Values[id] != x.Result || strings.TrimSpace(r.FormValue(fmt.Sprintf("comment_%d", id))) != x.Comment
		if s, ok := steps[id]; ok && noSnapshot(x) && changed && r.Form.Has(fmt.Sprintf("result_%d", id)) {
			stepSet[id] = s
		}
	}
	res := records.NewStepResolver(stepSet, sc)
	passFailOf := func(id int) *bool { return res.Step(id).PassFail(sc.Values[id], stepSet[id].PFType) }

	for key, vals := range r.Form {
		if !strings.HasPrefix(key, "result_") {
			continue
		}
		testID, err := strconv.Atoi(strings.TrimPrefix(key, "result_"))
		if err != nil {
			continue
		}
		step, ok := steps[testID]
		if !ok {
			continue
		}
		result := strings.TrimSpace(vals[0])
		comment := strings.TrimSpace(r.FormValue(fmt.Sprintf("comment_%d", testID)))

		if prev, exists := existing[testID]; exists {
			// Only UPDATE if result or comment actually changed
			if result != prev.Result || comment != prev.Comment {
				// #251: insert into TestResultHistory here when per-result change history is added
				if err := svc.UpdateResultValue(r.Context(), prev.ID, result, comment, passFailOf(testID)); err != nil {
					return serverErr("could not save result", err)
				}
			}
		} else if result != "" || comment != "" {
			// Legacy path: a pre-#487 record's previously-unrecorded row gets its first value.
			// Materialize it now as a frozen snapshot, identical in shape to creation-time
			// materialization (the definition as-is).
			if err := svc.InsertResult(r.Context(), recordID, testID, resultDef(step), &result, &comment, passFailOf(testID)); err != nil {
				return serverErr("could not save result", err)
			}
		}
	}

	// #468: store what every existing row now evaluates to — its bounds and its P/F, which an
	// upstream change may have moved without the row's own value changing.
	var evals []records.ResultEvalUpdate
	for id, x := range existing {
		rs := res.Step(id)
		if rs == nil || (stepSet[id] != steps[id] && noSnapshot(x)) {
			continue // an unchanged row with an empty snapshot has no bounds of its own to re-evaluate
		}
		ev := records.ResultEvals(rs.Evals)
		pf := passFailOf(id)
		if ev != (records.ResultEvals{Min: x.EvalMin, Nom: x.EvalNom, Max: x.EvalMax}) || !records.BoolPtrEqual(pf, x.PassFail) {
			evals = append(evals, records.ResultEvalUpdate{ID: x.ID, ResultEvals: ev, PassFail: pf})
		}
	}
	if err := svc.UpdateResultEvals(r.Context(), evals); err != nil {
		return serverErr("could not save result", err)
	}
	return nil
}

// recordSaveArgs parses a results save's record-level fields (#677, #447, #870) and reads the part's
// tracking mode. LotID/BuildID are the dropdown picks; UnitID is left for recordUnit.
func (h *Handler) recordSaveArgs(r *http.Request, svc *records.Service, inv *inventory.Service, partID int) (records.RecordSave, string, error) {
	save := records.RecordSave{
		RecordType:     strings.TrimSpace(r.FormValue("record_type")),
		InstrumentType: strings.TrimSpace(r.FormValue("instrument_type")),
		Notes:          strings.TrimSpace(r.FormValue("notes")), // #870: record-level session remark
	}
	lotArg, buildArg, linkErr := h.recordLinkageArgs(r, inv, partID)
	if linkErr != nil {
		log.Printf("invalid lot/build selection: %v", linkErr)
		return records.RecordSave{}, "", badRequest("invalid lot or build selection")
	}
	save.LotID, save.BuildID = lotArg, buildArg

	pt, e := svc.GetPartTracking(r.Context(), partID)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return records.RecordSave{}, "", serverErr("could not read part tracking mode", e)
	}

	if rdStr := r.FormValue("record_date"); rdStr != "" {
		if t, e := time.Parse("2006-01-02T15:04", rdStr); e == nil {
			save.RecordDate = &t
		} else if t, e := time.Parse("2006-01-02", rdStr); e == nil {
			save.RecordDate = &t
		}
	}

	// #447: next due date saves with the record; blank clears it.
	if ndStr := strings.TrimSpace(r.FormValue("next_due_date")); ndStr != "" {
		t, e := time.Parse("2006-01-02", ndStr)
		if e != nil {
			return records.RecordSave{}, "", badRequest("invalid next due date")
		}
		save.NextDueDate = &t
	}
	return save, pt.TrackingMode, nil
}

// buildAtTest is build-at-test-time (#747). When the inline build panel was submitted, build this
// part in the same transaction and use the new build (and its output lot) as the record's
// provenance: it overwrites save.BuildID/LotID. Both build workflows converge on the same end state:
// the standalone Build tab (build-first) and this test-time build.
// #867: a serial/lot_serial record IS the one unit under test, so it always builds
// qty=1. A lot/none record has no single unit (Q8: whole-lot/batch testing
// enumerates no individual units) — it builds a user-entered qty instead.
func (h *Handler) buildAtTest(r *http.Request, inv *inventory.Service, record *records.Record, trackingMode string, save *records.RecordSave) error {
	if fv(r, "build_panel") != "1" {
		return nil
	}
	// Don't re-build a record already linked to a build/unit — a second build would
	// silently re-consume stock and orphan itself (the unit upsert reuses the
	// existing unit by serial and would not reference the new build).
	if record.UnitID != nil || record.BuildID != nil {
		return badRequest("This record is already linked to a build.")
	}
	qty := decimal.NewFromInt(1)
	if parts.TracksSerials(trackingMode) {
		// A serial/lot_serial part must carry a serial before building — otherwise
		// the unit can't be minted and the build would consume stock for a unit
		// that never exists, landing lot/build straight on the record (violating Q8).
		if record.SerialNumber == "" {
			return badRequest("Enter a serial number before building this unit.")
		}
	} else {
		parsedQty, qerr := parseBuildQty(r)
		if qerr != nil {
			log.Printf("invalid build quantity: %v", qerr)
			return badRequest("Invalid quantity")
		}
		qty = parsedQty
	}
	outputLotTracked := parts.TracksLots(trackingMode)
	lines, lerr := inv.ListBuildLines(r.Context(), record.PartID)
	if lerr != nil {
		return serverErr("could not load BOM", lerr)
	}
	if len(lines) == 0 {
		return badRequest("This part has no BOM, so there is nothing to build.")
	}
	issues, err := h.buildIssues(r, lines)
	if err != nil {
		return err
	}
	buildDate := h.userNow(r)
	if save.RecordDate != nil {
		buildDate = *save.RecordDate
	}
	bID, outLot, berr := inv.PerformBuild(r.Context(), inventory.BuildInput{
		PartID: record.PartID, LotTracked: outputLotTracked, Qty: qty, Date: buildDate,
		Username: h.actorName(r), Issues: issues,
	})
	if berr != nil {
		return serverErr("could not build", berr)
	}
	save.BuildID = &bID // the new build is this unit's provenance, overriding any dropdown pick
	if outputLotTracked {
		save.LotID = &outLot
	}
	return nil
}

// recordUnit returns the unit a saved record points at (#745); nil when it points at none.
// A record already linked to a unit keeps it rather than re-deriving from serial_number. A unit's
// serial can be edited after the fact (#799, Part → Units), which would otherwise desync it from
// record.SerialNumber; re-deriving by serial on every save would then silently mint a duplicate unit
// and orphan the original (#876). There is no UI to change a record's serial_number after creation,
// so the record<->unit link, once set, is authoritative. Otherwise a serial/lot_serial part with a
// serial gets the unit inventory.ResolveTestUnit finds or mints for the picked build/lot.
func recordUnit(ctx context.Context, inv *inventory.Service, record *records.Record, trackingMode string, buildID, lotID *int) (*int, error) {
	if record.UnitID != nil {
		return record.UnitID, nil
	}
	if !parts.TracksSerials(trackingMode) || record.SerialNumber == "" {
		return nil, nil
	}
	unitID, err := inv.ResolveTestUnit(ctx, record.PartID, record.SerialNumber, buildID, lotID)
	if err != nil {
		return nil, serverErr("could not record unit", err)
	}
	return unitID, nil
}

// ResyncRecord — POST /records/{id}/resync
// Re-pulls the current (live) definition into the record's frozen snapshot (#487): refreshes the
// snapshot definition fields (incl. type/hide_formula/default_result) on every existing row,
// materializes rows for steps added since creation, recomputes pass_fail against the current limits,
// and refreshes the record's test_order. Locked records are rejected. Rows for steps removed/archived
// from the form are left untouched, preserving their historical result; an archived step with no
// recorded value or comment is dropped from the record.
func (h *Handler) ResyncRecord(w http.ResponseWriter, r *http.Request) {
	recordID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		return h.resyncRecord(r.Context(), records.New(tx), recordID)
	}); err != nil {
		fail(w, r, err, "resync error")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/records/%d", recordID), http.StatusSeeOther)
}

// resyncRecord runs ResyncRecord's statements, in order, on svc's tx. The claim comes first, like
// SaveResults (#191), so the reads below can't go stale before the writes.
func (h *Handler) resyncRecord(ctx context.Context, svc *records.Service, recordID int) error {
	record, err := claimWIPRecord(ctx, svc, recordID, "resync error")
	if err != nil {
		return err
	}
	form, err := svc.GetFormHeader(ctx, record.FormID)
	if err != nil {
		return serverErr("query error", err)
	}

	// Live definition (full) and the record's existing snapshot rows.
	steps, err := h.loadSteps(ctx, svc, record.FormID)
	if err != nil {
		return serverErr("query error", err)
	}
	saved, err := svc.ListResults(ctx, recordID)
	if err != nil {
		return serverErr("query error", err)
	}

	drop, refresh := resyncPlan(form.OrderedTestIDs(), steps, saved, record.InstrumentType)
	for _, rowID := range drop {
		if err := svc.DeleteResult(ctx, rowID); err != nil {
			return serverErr("resync error", err)
		}
	}
	if err := refreshResults(ctx, svc, &record, &form, steps, saved, refresh); err != nil {
		return err
	}

	// Refresh the record's step-order snapshot so newly added steps appear on edit/view.
	// Re-pulling the live definition also re-captures the form's current revision (#260):
	// the snapshot now represents that revision.
	if err := svc.ResyncRecordHeader(ctx, recordID, form.TestOrder, form.Revision); err != nil {
		return serverErr("resync error", err)
	}
	return nil
}

// resyncPlan walks the form's CURRENT order (so newly added steps are materialized too). An archived step
// keeps its row only if it recorded a value or comment; its empty row's id goes in drop. A live step that
// applies to the record's instrument type goes in refresh. Both lists keep walk order.
func resyncPlan(order []int, steps map[int]*records.TestStep, saved []records.TestResult, instrumentType string) (drop, refresh []int) {
	emptyRows := map[int]int{} // form_row_id -> result row id, for rows with no recorded value or comment
	for _, x := range saved {
		if x.Result == "" && x.Comment == "" {
			emptyRows[x.FormRowID] = x.ID
		}
	}
	for _, tid := range order {
		step, ok := steps[tid]
		if !ok {
			continue
		}
		if step.Archived {
			if rowID, ok := emptyRows[tid]; ok {
				drop = append(drop, rowID)
			}
			continue
		}
		if step.Type == 0 && !stepAppliesToRecord(step.InstrumentTypes, instrumentType) {
			continue
		}
		refresh = append(refresh, tid)
	}
	return drop, refresh
}

// refreshResults re-evaluates bounds and P/F (#468) for the refresh steps against their live definition and
// the record's own results, then writes each in order: RefreshResult for an existing row, an empty
// InsertResult for a step added to the form since the record was created.
func refreshResults(ctx context.Context, svc *records.Service, record *records.Record, form *records.TestForm,
	steps map[int]*records.TestStep, saved []records.TestResult, refresh []int) error {
	existing := map[int]int{} // form_row_id -> result row id
	for _, x := range saved {
		existing[x.FormRowID] = x.ID
	}
	results := testResults(saved)
	stepSet := records.RecordStepSet(results, steps)
	for _, tid := range refresh {
		stepSet[tid] = steps[tid] // resolve against the definition this row is refreshed to
	}
	rc := records.RecordStepCtx(results, record, form)
	clearChangedEvals(rc.Stored, results, steps, refresh)
	res := records.NewStepResolver(stepSet, rc)
	for _, tid := range refresh {
		step := steps[tid]
		rs := res.Step(tid)
		if rowID, ok := existing[tid]; ok {
			passFail := rs.PassFail(results[tid].Result, step.PFType)
			if err := svc.RefreshResult(ctx, rowID, resultDef(step), records.ResultEvals(rs.Evals), passFail); err != nil {
				return serverErr("resync error", err)
			}
		} else {
			// Step added to the form since this record was created — materialize an empty row.
			if err := svc.InsertResult(ctx, record.ID, tid, resultDef(step), nil, nil, nil); err != nil {
				return serverErr("resync error", err)
			}
		}
	}
	return nil
}

// clearChangedEvals drops a refresh step's stored evaluated min/nom/max whose definition field changed
// (#468). No query runs on resync: a query-derived value keeps what the last save stored until the next
// edit + save — unless that field's definition changed, when the stored value belongs to the old query.
func clearChangedEvals(stored map[int]records.StepEvals, results map[int]*records.TestResult, steps map[int]*records.TestStep, refresh []int) {
	for _, tid := range refresh {
		old, step := results[tid], steps[tid]
		if old == nil {
			continue
		}
		ev := stored[tid]
		if old.SpecMin != step.SpecMin {
			ev.Min = ""
		}
		if old.SpecNom != step.SpecNom {
			ev.Nom = ""
		}
		if old.SpecMax != step.SpecMax {
			ev.Max = ""
		}
		stored[tid] = ev
	}
}

// parseRecordStepPath parses the {id}/{tid} path values shared by every
// attach-step endpoint, writing a 404 JSON response and returning ok=false on
// failure.
func parseRecordStepPath(w http.ResponseWriter, r *http.Request) (recordID, testID int, ok bool) {
	if recordID, ok = pathIDJSON(w, r, "id"); !ok {
		return
	}
	testID, ok = pathIDJSON(w, r, "tid")
	return
}

// loadAttachStepRecord validates a test-record step is a writable attach
// target (record exists, not locked) and returns its serial/part number.
// Shared by APIRecordPasteResultImage and APIRecordUploadResultFile.
func (h *Handler) loadAttachStepRecord(ctx context.Context, recordID int) (serial, partNumber string, err error) {
	rec, err := records.New(handlerDB{h}).GetHeader(ctx, recordID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", &httpErr{http.StatusNotFound, "Record not found"}
	}
	if err != nil {
		return "", "", &httpErr{http.StatusInternalServerError, "Error loading record: " + err.Error()}
	}
	if rec.Locked {
		return "", "", &httpErr{http.StatusConflict, "Record is locked"}
	}
	return rec.Serial, rec.PartNumber, nil
}

// httpErr is an error that carries the HTTP status its JSON response uses.
type httpErr struct {
	status int
	msg    string
}

func (e *httpErr) Error() string { return e.msg }

// writeAttachErr writes err as a JSON error, with its status when it is an
// *httpErr and 500 otherwise.
func writeAttachErr(w http.ResponseWriter, err error) {
	if e, ok := errors.AsType[*httpErr](err); ok {
		writeJSONError(w, e.status, e.msg)
		return
	}
	writeJSONError(w, http.StatusInternalServerError, err.Error())
}

// saveAttachResultFile writes the decoded attach-step bytes to IMAGE_ROOT
// under the same filename scheme every attach-step write uses, returning the
// filename or an *httpErr. saveNoun customizes the save-failure
// message ("image" for the paste path, "file" for the browse path). Shared
// by APIRecordPasteResultImage and APIRecordUploadResultFile.
func (h *Handler) saveAttachResultFile(partNumber, serial string, recordID, testID int, ext string, data []byte, saveNoun string) (filename string, err error) {
	// docfiles.SanitizeFileNamePart here must match the folder name the "imageURL" and
	// "sanitizedPartNumber" template funcs build for display (render_tr.go), so
	// both sides of the write/read path use the same folder. Target refuses a
	// part number that names IMAGE_ROOT itself or escapes it ("", ".", "..",
	// or a symlinked folder) (#554).
	dir, err := docfiles.Target(h.cfg().ImageRoot, docfiles.SanitizeFileNamePart(partNumber))
	if err != nil {
		// Target also fails when IMAGE_ROOT can't be resolved (offline share,
		// permissions); report that as the IO error it is, not a bad part number.
		if _, serr := os.Stat(h.cfg().ImageRoot); serr != nil {
			return "", &httpErr{http.StatusInternalServerError, "Error opening image folder: " + serr.Error()}
		}
		return "", &httpErr{http.StatusBadRequest, "Part number can't be used as an image folder name"}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", &httpErr{http.StatusInternalServerError, "Error creating image folder: " + err.Error()}
	}

	name := docfiles.BuildResultImageName(serial, recordID, testID, ext)
	existed, err := docfiles.WriteInto(dir, name, data)
	if err != nil {
		return "", &httpErr{http.StatusInternalServerError, "Error saving " + saveNoun + ": " + err.Error()}
	}
	if existed {
		// BuildResultImageName's uniqueness comes from a 1-second-resolution
		// timestamp; on the rare collision (e.g. a double-click), fail loudly
		// instead of silently keeping the old file but reporting success.
		return "", &httpErr{http.StatusConflict, "A file with this name was just created; please try again."}
	}
	return name, nil
}

// saveAttachResult is the shared tail of the attach-step upload and paste
// handlers: save the bytes, then answer with the filename or the error.
func (h *Handler) saveAttachResult(w http.ResponseWriter, partNumber, serial string, recordID, testID int, ext string, data []byte, saveNoun string) {
	name, err := h.saveAttachResultFile(partNumber, serial, recordID, testID, ext, data, saveNoun)
	if err != nil {
		writeAttachErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "filename": name})
}

// APIRecordUploadResultFile saves a file browsed from disk to the same
// location/naming scheme as APIRecordPasteResultImage, for a test-record
// result step (pf_type = "attach"), accepting the same four image types plus
// PDF (#446). POST /api/record/{id}/step/{tid}/upload-result-file,
// multipart/form-data, field "file".
func (h *Handler) APIRecordUploadResultFile(w http.ResponseWriter, r *http.Request) {
	recordID, testID, ok := parseRecordStepPath(w, r)
	if !ok {
		return
	}
	if h.cfg().ImageRoot == "" {
		writeJSONError(w, http.StatusBadRequest, "IMAGE_ROOT is not configured; cannot save uploaded files.")
		return
	}

	serial, partNumber, err := h.loadAttachStepRecord(r.Context(), recordID)
	if err != nil {
		writeAttachErr(w, err)
		return
	}

	// RequireCsrfOnPost has already called r.ParseMultipartForm for every POST
	// (see attachmentUploads's doc comment) — do not call it again here.
	ups := attachmentUploads(r, "file")
	if len(ups) == 0 {
		writeJSONError(w, http.StatusBadRequest, "No file was uploaded.")
		return
	}
	f, err := ups[0].Open()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "Error reading upload: "+err.Error())
		return
	}
	data, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "Error reading upload: "+err.Error())
		return
	}

	// Validated by sniffing content (http.DetectContentType), the same
	// approach SettingsCompanyLogoSave uses — not by trusting the browsed
	// file's name/extension, so a renamed/disguised file is still rejected.
	mime := http.DetectContentType(data)
	ext, ok := attachResultExts[mime]
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "Unsupported file type: "+mime)
		return
	}

	h.saveAttachResult(w, partNumber, serial, recordID, testID, ext, data, "file")
}

// APIRecordPasteResultImage saves a clipboard-pasted image to disk for a
// test-record result step (pf_type = "attach") and returns its filename.
// It does not touch result — the caller drops the returned filename into
// the step's result input, and the existing SaveResults handler persists it
// along with the rest of the record's edits.
// POST /api/record/{id}/step/{tid}/paste-image.
func (h *Handler) APIRecordPasteResultImage(w http.ResponseWriter, r *http.Request) {
	recordID, testID, ok := parseRecordStepPath(w, r)
	if !ok {
		return
	}
	if h.cfg().ImageRoot == "" {
		writeJSONError(w, http.StatusBadRequest, "IMAGE_ROOT is not configured; cannot save pasted images.")
		return
	}

	// Check the record before doing any decode work, so a locked/missing record
	// is rejected cheaply rather than after paying for the base64 decode.
	serial, partNumber, err := h.loadAttachStepRecord(r.Context(), recordID)
	if err != nil {
		writeAttachErr(w, err)
		return
	}

	var body struct {
		ImageData string `json:"image_data"`
	}
	if !decodeJSONBody(w, r, &body) {
		return
	}

	// attachResultExts (not pasteImageExts) so a PDF pasted via the raw Ctrl+V
	// listener (paste_result_image.js) is accepted here too (#446) — the
	// "Grab from clipboard" button itself stays image-only, since
	// navigator.clipboard.read() only ever yields image types.
	ext, data, err := decodeDataURL(body.ImageData, attachResultExts)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	h.saveAttachResult(w, partNumber, serial, recordID, testID, ext, data, "image")
}
