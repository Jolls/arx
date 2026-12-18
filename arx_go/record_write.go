package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"arx/arx_go/models"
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

// BOMPart is one row from the form's BOM (PL → PN join).
type BOMPart struct {
	PartNumberID int
	PartNumber   string
	Description  string
}

// NewRecord — GET /forms/{id}/records/new
func (h *Handler) NewRecord(w http.ResponseWriter, r *http.Request) {
	formID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	hdr, err := h.records().GetFormHeader(r.Context(), formID)
	if err == sql.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	form := testForm(hdr)

	// BOM lookup: parts listed under the form's own part number in PL.
	var bomParts []BOMPart
	if bomRows, err := h.records().ListBOMParts(r.Context(), form.PartNumberID); err == nil {
		for _, p := range bomRows {
			bomParts = append(bomParts, BOMPart{PartNumberID: p.ID, PartNumber: p.PartNumber, Description: p.Description})
		}
	}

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
	if err == sql.ErrNoRows {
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

	hdr, err := h.records().GetFormHeader(r.Context(), formID)
	if err == sql.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	form := testForm(hdr)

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
			case lookupErr != sql.ErrNoRows: // an unknown part id just leaves the subject blank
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
		rec := models.TestRecord{
			ID: newID, FormID: formID, SerialNumber: serialNumber,
			SerialNumberPN: snPN, SerialNumberDesc: snDesc, RecordType: recordType,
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
func (h *Handler) materializeRecordSteps(ctx context.Context, svc *records.Service, record *models.TestRecord, form *models.TestForm) error {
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
		if err == sql.ErrNoRows {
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
	var abort func()
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := records.New(tx)

		// #191: claim the WIP record inside the tx. The row lock serializes against
		// Lock/Complete; false = locked (or missing — told apart by the read below).
		claimed, err := svc.ClaimRecord(r.Context(), recordID)
		if err != nil {
			abort = func() { serverError(w, "could not save record", err) }
			return errTxAbort
		}

		got, err := svc.GetRecord(r.Context(), recordID)
		if err == sql.ErrNoRows {
			abort = func() { http.NotFound(w, r) }
			return errTxAbort
		}
		if err != nil {
			abort = func() { serverError(w, "query error", err) }
			return errTxAbort
		}
		record := testRecord(got)
		if !claimed {
			abort = func() { http.Redirect(w, r, fmt.Sprintf("/records/%d", recordID), http.StatusSeeOther) }
			return errTxAbort
		}

		// Form context for resolving {form.X} tokens when snapshotting (#487).
		hdr, err := svc.GetFormHeader(r.Context(), record.FormID)
		if err != nil && err != sql.ErrNoRows {
			abort = func() { serverError(w, "query error", err) } // a failed statement aborts the Postgres tx
			return errTxAbort
		}
		form := testForm(hdr)

		// Load steps for pass_fail computation and INSERT snapshots.
		steps, err := h.loadSteps(r.Context(), svc, record.FormID)
		if err != nil {
			abort = func() { serverError(w, "query error", err) }
			return errTxAbort
		}

		// Load existing results keyed by form_row_id — used for change detection and UPDATE vs INSERT.
		// The frozen snapshot is what edits re-evaluate P/F against, not the live definition (#487).
		existing := map[int]records.ResultRow{}
		saved, err := svc.ListResults(r.Context(), recordID)
		if err != nil {
			abort = func() { serverError(w, "query error", err) }
			return errTxAbort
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
		sc := recordStepCtx(results, &evalRec, &form)
		sc.queries, sc.rerunQueries = queries, true
		submittedValues(sc.values, r.Form)
		stepSet := recordStepSet(results, steps)
		noSnapshot := func(x records.ResultRow) bool { return x.SpecMin == "" && x.SpecMax == "" && x.PfType == "" }
		for id, x := range existing {
			// A pre-#487 row with empty snapshot columns whose value changes evaluates against the live
			// definition, as before #468.
			changed := sc.values[id] != x.Result || strings.TrimSpace(r.FormValue(fmt.Sprintf("comment_%d", id))) != x.Comment
			if s, ok := steps[id]; ok && noSnapshot(x) && changed && r.Form.Has(fmt.Sprintf("result_%d", id)) {
				stepSet[id] = s
			}
		}
		res := newStepResolver(stepSet, sc)
		passFailOf := func(id int) *bool { return res.step(id).passFail(sc.values[id], stepSet[id].PFType) }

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
						abort = func() { serverError(w, "could not save result", err) }
						return errTxAbort
					}
				}
			} else if result != "" || comment != "" {
				// Legacy path: a pre-#487 record's previously-unrecorded row gets its first value.
				// Materialize it now as a frozen snapshot, identical in shape to creation-time
				// materialization (the definition as-is).
				if err := svc.InsertResult(r.Context(), recordID, testID, resultDef(step), &result, &comment, passFailOf(testID)); err != nil {
					abort = func() { serverError(w, "could not save result", err) }
					return errTxAbort
				}
			}
		}

		// #468: store what every existing row now evaluates to — its bounds and its P/F, which an
		// upstream change may have moved without the row's own value changing.
		var evals []records.ResultEvalUpdate
		for id, x := range existing {
			rs := res.step(id)
			if rs == nil || (stepSet[id] != steps[id] && noSnapshot(x)) {
				continue // an unchanged row with an empty snapshot has no bounds of its own to re-evaluate
			}
			ev := records.ResultEvals{Min: rs.Evals.Min, Nom: rs.Evals.Nom, Max: rs.Evals.Max}
			pf := passFailOf(id)
			if ev != (records.ResultEvals{Min: x.EvalMin, Nom: x.EvalNom, Max: x.EvalMax}) || !boolPtrEqual(pf, x.PassFail) {
				evals = append(evals, records.ResultEvalUpdate{ID: x.ID, ResultEvals: ev, PassFail: pf})
			}
		}
		if err := svc.UpdateResultEvals(r.Context(), evals); err != nil {
			abort = func() { serverError(w, "could not save result", err) }
			return errTxAbort
		}

		recordType := strings.TrimSpace(r.FormValue("record_type"))
		instrumentType := strings.TrimSpace(r.FormValue("instrument_type"))
		notes := strings.TrimSpace(r.FormValue("notes")) // #870: record-level session remark

		// #677: lot/build linkage saves with the record's other metadata (blank clears it).
		// invSvc is tx-backed (#432) so these reads don't need a second pool connection
		// while this handler's own save transaction is open.
		invSvc := inventory.New(tx)
		lotArg, buildArg, linkErr := h.recordLinkageArgs(r, invSvc, record.PartNumberID)
		if linkErr != nil {
			log.Printf("invalid lot/build selection: %v", linkErr)
			abort = func() { http.Error(w, "invalid lot or build selection", http.StatusBadRequest) }
			return errTxAbort
		}

		// #745: a serial/lot_serial part mints (or, on retest, re-links) the serialized
		// unit this record refers to, with a picked build/lot as provenance — or, for a part with
		// no BOM (#452), without one (the unit mints with both left NULL). The
		// record then points at the unit via unit_id and leaves lot_id/build_id NULL — lot/build
		// are read through the unit (Q8 FK-consistency invariant).
		pt, e := svc.GetPartTracking(r.Context(), record.PartNumberID)
		if e != nil && e != sql.ErrNoRows {
			abort = func() { http.Error(w, "could not read part tracking mode: "+e.Error(), http.StatusInternalServerError) }
			return errTxAbort
		}
		trackingMode := pt.TrackingMode

		var rd *time.Time
		if rdStr := r.FormValue("record_date"); rdStr != "" {
			if t, e := time.Parse("2006-01-02T15:04", rdStr); e == nil {
				rd = &t
			} else if t, e := time.Parse("2006-01-02", rdStr); e == nil {
				rd = &t
			}
		}

		// #447: next due date saves with the record; blank clears it.
		var nextDue *time.Time
		if ndStr := strings.TrimSpace(r.FormValue("next_due_date")); ndStr != "" {
			t, e := time.Parse("2006-01-02", ndStr)
			if e != nil {
				abort = func() { http.Error(w, "invalid next due date", http.StatusBadRequest) }
				return errTxAbort
			}
			nextDue = &t
		}

		// #747: build-at-test-time. When the inline build panel was submitted, build this
		// part in the same transaction and use the new build (and its output lot) as the
		// record's provenance below. Both build workflows converge on the same end state:
		// the standalone Build tab (build-first) and this test-time build.
		// #867: a serial/lot_serial record IS the one unit under test, so it always builds
		// qty=1. A lot/none record has no single unit (Q8: whole-lot/batch testing
		// enumerates no individual units) — it builds a user-entered qty instead.
		if fv(r, "build_panel") == "1" {
			// Don't re-build a record already linked to a build/unit — a second build would
			// silently re-consume stock and orphan itself (the unit upsert reuses the
			// existing unit by serial and would not reference the new build).
			if record.UnitID != nil || record.BuildID != nil {
				abort = func() { http.Error(w, "This record is already linked to a build.", http.StatusBadRequest) }
				return errTxAbort
			}
			qty := decimal.NewFromInt(1)
			if parts.TracksSerials(trackingMode) {
				// A serial/lot_serial part must carry a serial before building — otherwise
				// the unit can't be minted and the build would consume stock for a unit
				// that never exists, landing lot/build straight on the record (violating Q8).
				if record.SerialNumber == "" {
					abort = func() { http.Error(w, "Enter a serial number before building this unit.", http.StatusBadRequest) }
					return errTxAbort
				}
			} else {
				parsedQty, qerr := parseBuildQty(r)
				if qerr != nil {
					log.Printf("invalid build quantity: %v", qerr)
					abort = func() { http.Error(w, "Invalid quantity", http.StatusBadRequest) }
					return errTxAbort
				}
				qty = parsedQty
			}
			outputLotTracked := parts.TracksLots(trackingMode)
			lines, lerr := h.loadBuildLines(r.Context(), invSvc, record.PartNumberID)
			if lerr != nil {
				abort = func() { serverError(w, "could not load BOM", lerr) }
				return errTxAbort
			}
			if len(lines) == 0 {
				abort = func() { http.Error(w, "This part has no BOM, so there is nothing to build.", http.StatusBadRequest) }
				return errTxAbort
			}
			lotPicks, pickErr := h.collectLotPicks(r, lines)
			if pickErr != "" {
				abort = func() { http.Error(w, pickErr, http.StatusBadRequest) }
				return errTxAbort
			}
			buildDate := h.userNow(r)
			if rd != nil {
				buildDate = *rd
			}
			bID, outLot, berr := h.performBuild(r, tx, record.PartNumberID, outputLotTracked, qty, buildDate, "", lines, lotPicks)
			if berr != nil {
				abort = func() { serverError(w, "could not build", berr) }
				return errTxAbort
			}
			buildArg = &bID // the new build is this unit's provenance, overriding any dropdown pick
			if outputLotTracked {
				lotArg = &outLot
			}
		}

		// #872: the lot-note box on this page contributes an append-only delta — only the new
		// text is posted and appendLotNote concatenates server-side, so two testers with this
		// page open for a whole session both land their line instead of one overwriting the
		// other's page-load copy. Placed here so a note can follow a lot the build above just
		// created, and while lotArg still holds the lot — the Q8 reset below nils it out.
		if lotNote := strings.TrimSpace(r.FormValue("lot_note")); lotNote != "" {
			if lotArg != nil {
				username := ""
				if u := h.currentUser(r); u != nil {
					username = u.Username
				}
				if err := h.appendLotNote(r.Context(), tx, *lotArg, lotNote, username); err != nil {
					abort = func() { serverError(w, "could not save lot note", err) }
					return errTxAbort
				}
			}
		}

		var unitArg *int
		if record.UnitID != nil {
			// Already linked to a unit — reuse it rather than re-deriving from
			// serial_number. A unit's serial can be edited after the fact (#799, Part →
			// Units), which would otherwise desync it from record.SerialNumber; re-deriving
			// by serial on every save would then silently mint a duplicate unit and orphan
			// the original (#876). There is no UI to change a record's serial_number after
			// creation, so the record<->unit link, once set, is authoritative.
			unitArg = record.UnitID
		} else if parts.TracksSerials(trackingMode) && record.SerialNumber != "" {
			// Find or lazily create the unit for (part, serial) (#745, Q5): a retest re-links the
			// existing unit, filling only a NULL lot/build (#422). With a picked build/lot the unit
			// is minted/filled via UpsertTestUnit. With neither, only a part with no BOM (#452 — it
			// can never offer provenance) mints a provenance-less source='test' unit; a part that
			// has a BOM keeps the lookup-only behavior, so a forgotten build/lot pick stays visible
			// instead of silently minting an untraceable unit.
			inv := inventory.New(tx)
			if buildArg != nil || lotArg != nil {
				uid, uerr := inv.UpsertTestUnit(r.Context(), record.PartNumberID, record.SerialNumber, buildArg, lotArg)
				if uerr != nil {
					abort = func() { serverError(w, "could not record unit", uerr) }
					return errTxAbort
				}
				unitArg = &uid
			} else {
				bomLines, berr := inv.ListBuildLines(r.Context(), record.PartNumberID)
				if berr != nil {
					abort = func() { serverError(w, "could not load BOM", berr) }
					return errTxAbort
				}
				if len(bomLines) == 0 {
					uid, uerr := inv.FindOrCreateTestUnit(r.Context(), record.PartNumberID, record.SerialNumber)
					if uerr != nil {
						abort = func() { serverError(w, "could not record unit", uerr) }
						return errTxAbort
					}
					unitArg = &uid
				} else {
					uid, uerr := inv.FindUnitIDBySerial(r.Context(), record.PartNumberID, record.SerialNumber)
					if uerr != nil {
						abort = func() { serverError(w, "could not look up unit", uerr) }
						return errTxAbort
					}
					unitArg = uid
				}
			}
		}
		if unitArg != nil {
			lotArg, buildArg = nil, nil // Q8: provenance lives on the unit, not the record
		}
		if err := svc.UpdateRecordAfterSave(r.Context(), recordID, records.RecordSave{
			RecordDate: rd, RecordType: recordType, Notes: notes, InstrumentType: instrumentType,
			LotID: lotArg, BuildID: buildArg, UnitID: unitArg, NextDueDate: nextDue,
		}); err != nil {
			abort = func() { serverError(w, "could not save record", err) }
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

	http.Redirect(w, r, fmt.Sprintf("/records/%d", recordID), http.StatusSeeOther)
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

	var abort func()
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := records.New(tx)

		// Claim the WIP record first, like SaveResults (#191): the row lock serializes against
		// Lock/Complete and a concurrent save, so the reads below can't go stale before the writes.
		claimed, err := svc.ClaimRecord(r.Context(), recordID)
		if err != nil {
			abort = func() { serverError(w, "resync error", err) }
			return errTxAbort
		}
		got, err := svc.GetRecord(r.Context(), recordID)
		if err == sql.ErrNoRows {
			abort = func() { http.NotFound(w, r) }
			return errTxAbort
		}
		if err != nil {
			abort = func() { serverError(w, "query error", err) }
			return errTxAbort
		}
		if !claimed {
			abort = func() { http.Redirect(w, r, fmt.Sprintf("/records/%d", recordID), http.StatusSeeOther) }
			return errTxAbort
		}
		record := testRecord(got)

		hdr, err := svc.GetFormHeader(r.Context(), record.FormID)
		if err != nil {
			abort = func() { serverError(w, "query error", err) }
			return errTxAbort
		}
		form := testForm(hdr)

		// Live definition (full) and the record's existing snapshot rows.
		steps, err := h.loadSteps(r.Context(), svc, record.FormID)
		if err != nil {
			abort = func() { serverError(w, "query error", err) }
			return errTxAbort
		}
		existing := map[int]int{} // form_row_id -> result row id
		saved, err := svc.ListResults(r.Context(), recordID)
		if err != nil {
			abort = func() { serverError(w, "query error", err) }
			return errTxAbort
		}
		emptyRows := map[int]int{} // form_row_id -> result row id, for rows with no recorded value or comment
		for _, x := range saved {
			existing[x.FormRowID] = x.ID
			if x.Result == "" && x.Comment == "" {
				emptyRows[x.FormRowID] = x.ID
			}
		}

		// Walk the form's CURRENT order so newly added steps are materialized too.
		results := testResults(saved)
		stepSet := recordStepSet(results, steps)
		var refresh []int
		for _, tid := range form.OrderedTestIDs() {
			step, ok := steps[tid]
			if !ok {
				continue
			}
			if step.Archived {
				// Keep an archived step only if it recorded a value; drop its empty row so it leaves the record.
				if rowID, ok := emptyRows[tid]; ok {
					if err := svc.DeleteResult(r.Context(), rowID); err != nil {
						abort = func() { serverError(w, "resync error", err) }
						return errTxAbort
					}
				}
				continue
			}
			if step.Type == 0 && !stepAppliesToRecord(step.InstrumentTypes, record.InstrumentType) {
				continue
			}
			stepSet[tid] = step // resolve against the definition this row is refreshed to
			refresh = append(refresh, tid)
		}

		// #468: re-evaluate bounds and P/F against the refreshed definition and the record's own results. No
		// query runs here: a query-derived value keeps what the last save stored until the next edit + save —
		// unless that field's definition changed, when the stored value belongs to the old query.
		rc := recordStepCtx(results, &record, &form)
		for _, tid := range refresh {
			old, step := results[tid], steps[tid]
			if old == nil {
				continue
			}
			ev := rc.stored[tid]
			if old.SpecMin != step.SpecMin {
				ev.Min = ""
			}
			if old.SpecNom != step.SpecNom {
				ev.Nom = ""
			}
			if old.SpecMax != step.SpecMax {
				ev.Max = ""
			}
			rc.stored[tid] = ev
		}
		res := newStepResolver(stepSet, rc)
		for _, tid := range refresh {
			step := steps[tid]
			rs := res.step(tid)
			if rowID, ok := existing[tid]; ok {
				ev := records.ResultEvals{Min: rs.Evals.Min, Nom: rs.Evals.Nom, Max: rs.Evals.Max}
				passFail := rs.passFail(results[tid].Result, step.PFType)
				if err := svc.RefreshResult(r.Context(), rowID, resultDef(step), ev, passFail); err != nil {
					abort = func() { serverError(w, "resync error", err) }
					return errTxAbort
				}
			} else {
				// Step added to the form since this record was created — materialize an empty row.
				if err := svc.InsertResult(r.Context(), recordID, tid, resultDef(step), nil, nil, nil); err != nil {
					abort = func() { serverError(w, "resync error", err) }
					return errTxAbort
				}
			}
		}

		// Refresh the record's step-order snapshot so newly added steps appear on edit/view.
		// Re-pulling the live definition also re-captures the form's current revision (#260):
		// the snapshot now represents that revision.
		if err := svc.ResyncRecordHeader(r.Context(), recordID, form.TestOrder, form.Revision); err != nil {
			abort = func() { serverError(w, "resync error", err) }
			return errTxAbort
		}

		return nil
	}); err != nil {
		if abort != nil {
			abort()
		} else {
			serverError(w, "resync error", err)
		}
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/records/%d", recordID), http.StatusSeeOther)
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
func (h *Handler) loadAttachStepRecord(ctx context.Context, recordID int) (serial, partNumber string, status int, msg string) {
	rec, err := records.New(handlerDB{h}).GetHeader(ctx, recordID)
	if err == sql.ErrNoRows {
		return "", "", http.StatusNotFound, "Record not found"
	}
	if err != nil {
		return "", "", http.StatusInternalServerError, "Error loading record: " + err.Error()
	}
	if rec.Locked {
		return "", "", http.StatusConflict, "Record is locked"
	}
	return rec.Serial, rec.PartNumber, 0, ""
}

// saveAttachResultFile writes the decoded attach-step bytes to IMAGE_ROOT
// under the same filename scheme every attach-step write uses, returning the
// filename or an error status/message. saveNoun customizes the save-failure
// message ("image" for the paste path, "file" for the browse path). Shared
// by APIRecordPasteResultImage and APIRecordUploadResultFile.
func (h *Handler) saveAttachResultFile(partNumber, serial string, recordID, testID int, ext string, data []byte, saveNoun string) (filename string, status int, msg string) {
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
			return "", http.StatusInternalServerError, "Error opening image folder: " + serr.Error()
		}
		return "", http.StatusBadRequest, "Part number can't be used as an image folder name"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", http.StatusInternalServerError, "Error creating image folder: " + err.Error()
	}

	name := docfiles.BuildResultImageName(serial, recordID, testID, ext)
	existed, err := docfiles.WriteInto(dir, name, data)
	if err != nil {
		return "", http.StatusInternalServerError, "Error saving " + saveNoun + ": " + err.Error()
	}
	if existed {
		// BuildResultImageName's uniqueness comes from a 1-second-resolution
		// timestamp; on the rare collision (e.g. a double-click), fail loudly
		// instead of silently keeping the old file but reporting success.
		return "", http.StatusConflict, "A file with this name was just created; please try again."
	}
	return name, 0, ""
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

	serial, partNumber, status, msg := h.loadAttachStepRecord(r.Context(), recordID)
	if status != 0 {
		writeJSONError(w, status, msg)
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

	name, status, msg := h.saveAttachResultFile(partNumber, serial, recordID, testID, ext, data, "file")
	if status != 0 {
		writeJSONError(w, status, msg)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "filename": name})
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
	serial, partNumber, status, msg := h.loadAttachStepRecord(r.Context(), recordID)
	if status != 0 {
		writeJSONError(w, status, msg)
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

	name, status, msg := h.saveAttachResultFile(partNumber, serial, recordID, testID, ext, data, "image")
	if status != 0 {
		writeJSONError(w, status, msg)
		return
	}

	writeJSON(w, map[string]any{"ok": true, "filename": name})
}
