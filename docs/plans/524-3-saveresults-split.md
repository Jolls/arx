# #524 G3: SaveResults phase split + `inventory.Service.ResolveTestUnit`

Group 3 of 5 on the #524 branch, after G1 (types) and G2 (engine move). This plan is written against the tree as it
will be after G1+G2:
- The view type `testRecord(got)` returns: `models.TestRecord` today, `records.Record` after G1 (per the G1 naming
  rule). G1 has to resolve the clash with today's `internal/records.Record`, the row type `svc.GetRecord` returns.
  Wherever this plan says `records.Record`, use whatever type `testRecord` returns after G1.
- `TracksSerials` is not in trmodels. It is `parts.TracksSerials` (`internal/parts/part.go:129`) and stays put.
  (`record_view.go:500` also has a struct field with that name. G3 leaves it alone.)
- The persist-results block (current `record_write.go` lines 361–464) is moved **verbatim as it reads after G2**:
  `newStepResolver`/`res.step`/`passFail`/`recordStepCtx`/`recordStepSet`/`submittedValues`/`resultDef`/`loadSteps`
  and the G2 evals type keep G2's names. G3 changes only the error returns inside that block.

Files touched: `arx_go/errors.go`, `arx_go/record_write.go`, `internal/inventory/inventory.go`,
`arx_go/request_test.go`, `arx_go/inventory_integration_test.go`, new `arx_go/save_results_phases_integration_test.go`.
No SQL, no sqlc, no schema, no CHANGELOG in this group (the batch PR has one changelog entry).

## What #509/#510/#531 already provide (reused, not re-invented)
- `h.inTx` + `errTxAbort` + the local `abort func()` pattern (`dbwrap.go`). G3 keeps `inTx`, and keeps `abort` for the
  claim block only (404 via `http.NotFound`, redirect when not claimed). Both are unchanged code.
- `h.pathID`, `fv`, `serverError`, `loadErr`/`pageErr`. Nothing in the tree carries a response status out of a
  helper, so G3 adds one small type, `statusErr` (B4 #4 sketch), in `errors.go`. G4/G5 reuse it (see Open questions).

## Step 1: `arx_go/errors.go`: add `statusErr`
Add `"net/http"` to the imports, then append:

```go
// statusErr is a handler phase's failure carrying the response to send (#524). With Err set it is
// serverError(w, Msg, Err): a 500, Err logged, only Msg sent. Without, it is http.Error(w, Msg, Code).
type statusErr struct {
	Code int
	Msg  string
	Err  error
}

func (e *statusErr) Error() string {
	if e.Err != nil {
		return e.Msg + ": " + e.Err.Error()
	}
	return e.Msg
}

// badRequest is a 400 phase failure showing msg.
func badRequest(msg string) error { return &statusErr{Code: http.StatusBadRequest, Msg: msg} }

// serverErr is a 500 phase failure: err is logged, only msg is sent.
func serverErr(msg string, err error) error {
	return &statusErr{Code: http.StatusInternalServerError, Msg: msg, Err: err}
}

// writeStatusErr writes err's response when it is a *statusErr and reports whether it did.
func writeStatusErr(w http.ResponseWriter, err error) bool {
	var se *statusErr
	if !errors.As(err, &se) {
		return false
	}
	if se.Err != nil {
		serverError(w, se.Msg, se.Err)
	} else {
		http.Error(w, se.Msg, se.Code)
	}
	return true
}
```

## Step 2: `internal/inventory/inventory.go`: `ResolveTestUnit`, unexport the leaves
`grep` confirms that `UpsertTestUnit`, `FindOrCreateTestUnit` and `FindUnitIDBySerial` (the Service methods) are
called only from `record_write.go` SaveResults and `arx_go/inventory_integration_test.go`. The `s.q.FindUnitIDBySerial`
dbq call is a different method and does not change.
- Rename the methods `UpsertTestUnit` → `upsertTestUnit`, `FindOrCreateTestUnit` → `findOrCreateTestUnit` and
  `FindUnitIDBySerial` → `findUnitIDBySerial` (lines 475–504). Change only the first word of each doc comment to the
  new name, and the `UpsertTestUnit` mention inside the comments.
- Insert directly above `upsertTestUnit`:

```go
// ResolveTestUnit returns the unit a test record of a serial-tracked part refers to for (partID, serial)
// (#745, Q5). With a build or lot picked, it finds or creates the unit, filling only a NULL lot/build (#422).
// With neither, a part with no BOM (#452: it can never offer provenance) finds or mints a provenance-less
// source='test' unit. A part that has a BOM only looks the unit up (nil when there is none), so a forgotten
// build/lot pick stays visible instead of silently minting an untraceable unit.
func (s *Service) ResolveTestUnit(ctx context.Context, partID int, serial string, buildID, lotID *int) (*int, error) {
	if buildID != nil || lotID != nil {
		id, err := s.upsertTestUnit(ctx, partID, serial, buildID, lotID)
		if err != nil {
			return nil, err
		}
		return &id, nil
	}
	lines, err := s.ListBuildLines(ctx, partID)
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		id, err := s.findOrCreateTestUnit(ctx, partID, serial)
		if err != nil {
			return nil, err
		}
		return &id, nil
	}
	return s.findUnitIDBySerial(ctx, partID, serial)
}
```

Leave the comment in `internal/inventory/inventory.sql` (and the generated `dbq` copy) that mentions
`FindOrCreateTestUnit` as it is, because editing it would need `sqlc generate`.

## Step 3: `arx_go/record_write.go`: split SaveResults
### 3a. New SaveResults body
Everything up to and including the `!claimed` redirect (current lines 315–359) stays byte-for-byte. Replace current
lines 361–651 (from `// Form context for resolving…` through the `return nil` before `}); err != nil {`) with:

```go
		if err := h.persistResults(r, svc, recordID, record, queries); err != nil {
			return err
		}

		// #677: lot/build linkage saves with the record's other metadata (blank clears it).
		// invSvc is tx-backed (#432) so these reads don't need a second pool connection
		// while this handler's own save transaction is open.
		invSvc := inventory.New(tx)
		save, trackingMode, err := h.recordSaveArgs(r, svc, invSvc, record.PartNumberID)
		if err != nil {
			return err
		}
		if err := h.buildAtTest(r, tx, invSvc, &record, trackingMode, &save); err != nil {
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
```

Replace the post-`inTx` error block (current lines 653–658) with:

```go
		if abort != nil {
			abort()
		} else if !writeStatusErr(w, err) {
			serverError(w, "commit error", err)
		}
```

(The `err` from `claimed, err := svc.ClaimRecord(...)` is already in scope, so `save, trackingMode, err :=` declares
only the two new names.)

### 3b. New helpers, placed directly below SaveResults (above ResyncRecord), in this order

**`persistResults`** (phase 1: result rows and evals)
```go
// persistResults writes a results save's result rows and stored evaluations (#468, #487): changed rows
// are updated, a legacy record's first value materializes its snapshot row, and every existing row's
// bounds and P/F are re-stored. svc runs on the save's tx.
func (h *Handler) persistResults(r *http.Request, svc *records.Service, recordID int, record records.Record, queries map[string]string) error {
	<current lines 361–464, as they read after G2, moved verbatim>
	return nil
}
```
Inside the moved block, replace each `abort = func() { serverError(w, MSG, ERR) }` + `return errTxAbort` pair
with `return serverErr(MSG, ERR)`, keeping MSG and ERR exactly:
- GetFormHeader (keep the trailing `// a failed statement aborts the Postgres tx` comment on the return line):
  `serverErr("query error", err)`
- loadSteps and ListResults: `serverErr("query error", err)`
- UpdateResultValue, InsertResult and UpdateResultEvals: `serverErr("could not save result", err)`

Leave everything else alone, including `evalRec := record`, the `noSnapshot`/`changed` logic and the `r.Form` loop.

**`recordSaveArgs`** (phase 2: record metadata)
```go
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
	if e != nil && e != sql.ErrNoRows {
		return records.RecordSave{}, "", &statusErr{Code: http.StatusInternalServerError, Msg: "could not read part tracking mode: " + e.Error()}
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
```
(The tracking-mode 500 stays `http.Error` with the error text, exactly as today, so it carries no `Err`.)

**`buildAtTest`** (phase 3: build-at-test-time)
```go
// buildAtTest is build-at-test-time (#747). When the inline build panel was submitted, build this
// part in the same transaction and use the new build (and its output lot) as the
// record's provenance: it overwrites save.BuildID/LotID. Both build workflows converge on the same end state:
// the standalone Build tab (build-first) and this test-time build.
// #867: a serial/lot_serial record IS the one unit under test, so it always builds
// qty=1. A lot/none record has no single unit (Q8: whole-lot/batch testing
// enumerates no individual units) — it builds a user-entered qty instead.
func (h *Handler) buildAtTest(r *http.Request, tx *txLogger, inv *inventory.Service, record *records.Record, trackingMode string, save *records.RecordSave) error {
	if fv(r, "build_panel") != "1" {
		return nil
	}
	<body of current lines 521–573, with these substitutions only:>
```
- `abort = func() { http.Error(w, MSG, http.StatusBadRequest) }` + `return errTxAbort` → `return badRequest(MSG)`.
  This covers "This record is already linked to a build.", "Enter a serial number before building this unit.",
  "Invalid quantity", "This part has no BOM, so there is nothing to build." and `pickErr`. Keep the
  `log.Printf("invalid build quantity: %v", qerr)` line before its return.
- `abort = func() { serverError(w, "could not load BOM", lerr) }` → `return serverErr("could not load BOM", lerr)`.
  `serverError(w, "could not build", berr)` becomes `return serverErr("could not build", berr)` the same way.
- `h.loadBuildLines(r.Context(), invSvc, …)` → `h.loadBuildLines(r.Context(), inv, …)`.
- `if rd != nil { buildDate = *rd }` → `if save.RecordDate != nil { buildDate = *save.RecordDate }`.
- `buildArg = &bID` → `save.BuildID = &bID` (keep the trailing comment). `lotArg = &outLot` → `save.LotID = &outLot`.
- End the function with `return nil`.

**`recordUnit`** (phase 5: unit)
```go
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
	unitID, err := inv.ResolveTestUnit(ctx, record.PartNumberID, record.SerialNumber, buildID, lotID)
	if err != nil {
		return nil, serverErr("could not record unit", err)
	}
	return unitID, nil
}
```

Imports in `record_write.go` stay the same set. `decimal`, `log`, `time`, `sql`, `parts` and `inventory` are all still
used. G1 removes the `models` import.

## Statement order: before and after (identical)
The table shows DB statements inside the tx in execution order, for a request that reaches every branch. Statements
from unchanged helpers are listed by helper name.

| # | Today (inline in SaveResults) | After split |
|---|---|---|
| 1 | `svc.ClaimRecord` | same, inline (unchanged) |
| 2 | `svc.GetRecord` | same, inline (unchanged) |
| 3 | `svc.GetFormHeader` | `persistResults` |
| 4 | `h.loadSteps` → `ListFormSteps` | `persistResults` |
| 5 | `svc.ListResults` | `persistResults` |
| 6 | per changed `result_N` in `r.Form` map order: `UpdateResultValue` / `InsertResult` | `persistResults` (same loop) |
| 7 | `svc.UpdateResultEvals` (no-op when empty) | `persistResults` |
| 8 | `recordLinkageArgs`: `PartHasLot` if `lot_id`, then `PartHasBuild` if `build_id` | `recordSaveArgs` |
| 9 | `svc.GetPartTracking` | `recordSaveArgs` |
| 10 | build panel only: `loadBuildLines` → `ListBuildLines`, then `performBuild` (CreateBuild, [CreateLot, SetBuildOutputLot], component issues, receipt) | `buildAtTest` |
| 11 | `appendLotNote` → `AppendLotNote` if `lot_note` set and a lot is held | inline (collapsed `&&`) |
| 12 | `record.UnitID` set: none. Serial part with serial: pick → `UpsertTestUnit`; else `ListBuildLines`, then no BOM → `InsertTestUnitIfAbsent` [→ `FindUnitIDBySerial`], BOM → `FindUnitIDBySerial` | `recordUnit` → `ResolveTestUnit`: same branches, same statements |
| 13 | `svc.UpdateRecordAfterSave` | inline |
| 14 | COMMIT (`inTx`) | same |

The validations that run between statements keep their positions:
- Invalid lot/build (400) comes after #8.
- Tracking-mode read failure (500) comes after #9.
- record_date parsing and next_due_date validation (400) come after #9 and before #10.
- In #10, the already-linked, serial-required and qty checks run before `ListBuildLines`. The no-BOM and lot-pick
  checks run after it and before `performBuild`.

The unit phase now goes through the `invSvc` instance instead of a second `inventory.New(tx)`. The Service is
stateless (`&Service{q: dbq.New(db)}` over the same tx), so the statements are the same.

## Test plan
### 1. Coverage audit (existing)
| Phase / branch | Covered by |
|---|---|
| Bad path id → 404 page | `nonparts_request_test.go` `TestNonPartsPages_BadID_Is404Page` (`SaveResults` case) |
| Missing record → 404 | `tx_boundaries_integration_test.go` `TestIntegration_SaveResults_NotFound` |
| Locked / lock race → redirect, nothing written | `TestIntegration_SaveResults_LockedRecordWritesNothing`, `TestIntegration_SaveResults_LockRaceWritesNothing` |
| Persist: update / unchanged skip / legacy insert / unknown step / metadata / record_date kept | `records_writes_integration_test.go` `TestIntegration_RecordsWrites_SaveResults`; `TestIntegration_SaveResults_HappyPathUpdatesResultAndRecord` |
| Persist: evals, upstream re-eval, query bounds | `TestIntegration_RecordsWrites_SaveResultsEvaluatesBounds` |
| Persist: NULL serial | `TestIntegration_RecordsWrites_SaveResultsNullColumns` |
| Persist: attach result | `record_result_files_integration_test.go` (SaveResults attach filled/cleared) |
| Metadata: lot/build linkage on a non-serial part stays on the record; foreign lot → 400 | `build_units_integration_test.go` `TestIntegration_RecordLinkageSave` |
| 400 rolls back result writes (foreign lot; build with no BOM) | `TestIntegration_SaveResults_FailureAfterResultWritesRollsBack` (status only, not body) |
| Build panel, serial part, success | `TestIntegration_BuildAtTestTime`, `tx_pool_during_tx_integration_test.go` `TestIntegration_PoolDuringTx_SaveResults_BuildPanel` |
| Unit: linked unit reused | `TestIntegration_RecordsWrites_SaveResults_RetestReusesLinkedUnit_Characterization`, `TestIntegration_SaveDoesNotDuplicateUnitOnSerialMismatch` |
| Unit: serial + build/lot → upsert | `TestIntegration_SerialUnitCreationAndRetest`, `TestIntegration_SaveResults_FillsManualUnitProvenance`, `TestIntegration_SaveResults_KeepsExistingUnitProvenance`, `TestIntegration_RecordsWrites_SaveResults_LotTrackedProvenanceUnaffected_Characterization` |
| Unit: no BOM, no pick → find-or-create | `TestIntegration_RecordsWrites_SaveResults_NoBOMSerialAutoMints`, `…_NoBOMSerialRetestFindsExistingUnit` |
| Unit: BOM, no pick → find-by-serial (found / none) | `TestIntegration_SaveResults_LinksExistingUnitWithoutPick`, `TestIntegration_SaveResults_NoUnitWithoutProvenance` |
| Leaf inventory methods | `inventory_integration_test.go` `TestIntegration_InventoryUpsert*`, `…FindOrCreateTestUnit_*`, `…FindUnitIDBySerial` |
| Lot note append (helper only) | `inventory_integration_test.go` (direct `h.appendLotNote`) |

**Not covered:**
- 400 response bodies.
- next_due_date (valid write, clear, invalid → 400).
- The build panel's 400s: already linked, serial required, invalid qty, missing lot pick.
- Build panel on a lot (non-serial) part: build and output lot stored on the record.
- The lot note through SaveResults, including that it is written before the Q8 reset.
- Phase-order precedence between 400s.
- Every DB-failure 500, the tracking-mode 500, and commit failure.

### 2. Characterization tests (new; must pass on unchanged code)
New file `arx_go/save_results_phases_integration_test.go`, `//go:build integration`, `package main`. It reuses the
existing helpers `seedSRRecord`, `saveResults`, `resultOf` (tx_boundaries), `recForm`, `recRecord`, `repPart`,
`repInsert`, `repExec`, `noBOMSerialPart`, `wCleanupUnit`, `seedBuildReturnRecord`, `smokeUniq` and `assertStatus`.
All data is created in-test. No seed changes.

1. `TestIntegration_SaveResults_BadRequestBodies`: table-driven. Each case calls `seedSRRecord` (a record with no
   part, so no BOM), posts `result_<testID>=9.99` plus the extras, then asserts 400, the exact body, and
   `resultOf == "5.00"`.
   | case | extra form | pre-step | body |
   |---|---|---|---|
   | bad lot | `lot_id=abc` | none | `invalid lot or build selection\n` |
   | bad due date | `next_due_date=2027-13-45` | none | `invalid next due date\n` |
   | bad qty | `build_panel=1, qty=abc` | none | `Invalid quantity\n` |
   | no BOM | `build_panel=1, qty=1` | none | `This part has no BOM, so there is nothing to build.\n` |
   | already linked | `build_panel=1` | `UPDATE form_record SET build_id=8201 WHERE id=$1` | `This record is already linked to a build.\n` |
   | lot before due date | `lot_id=abc, next_due_date=bad` | none | `invalid lot or build selection\n` |
   | due date before build | `next_due_date=bad, build_panel=1, qty=abc` | none | `invalid next due date\n` |
2. `TestIntegration_SaveResults_BuildPanelSerialNeedsSerial`: create `partID := noBOMSerialPart(t, h)`, `f := recForm`
   and `recRecord(t, h, f, partID, "", "2026-07-01 10:00", "New Release", false, true, 2)`. Post `build_panel=1` and
   expect 400 with `Enter a serial number before building this unit.\n`. The serial check comes before the no-BOM check.
3. `TestIntegration_SaveResults_BuildPanelMissingLotPick`: insert a record with
   `repInsert(…INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active) VALUES (6001, 3013, $1, 'ASM-1003', 'Widget Deluxe Assembly', '', '', FALSE, TRUE) RETURNING id…, DELETE FROM form_record WHERE id=$1)`
   using serial `smokeUniq("SN-G3-PICK")`. Post `build_panel=1` with no `lot[...]` and expect 400. The body has prefix
   `Select a lot to consume for lot-controlled component `.
4. `TestIntegration_SaveResults_BuildPanelLotPartLinksBuildAndLot`: call
   `recordID, cl := seedBuildReturnRecord(t, h, ctx, false)` and `defer cl()`, then
   `repExec(UPDATE form_record SET subject_part_number='ASM-1002', subject_pn_description='Sub-Assembly', record_type='', test_order='' WHERE id=$1)`.
   Post `build_panel=1, qty=2, lot[3007]=8301` and expect 303. The record's `build_id` is a new build of 3012, its
   `lot_id` equals that build's `output_lot_id`, and `unit_id IS NULL`.
5. `TestIntegration_SaveResults_LotNoteAppendsToPickedLot`: create `partID := repPart(t, h, "ASM")` and
   `repExec(UPDATE part SET tracking_mode='lot' WHERE id=$1)`. Create a lot with
   `lotID := repInsert(INSERT INTO lot (part_id, lot_number, lot_description) VALUES ($1,$2,'g3 lot') RETURNING id, UPDATE form_record SET lot_id=NULL WHERE lot_id=$1, DELETE FROM lot WHERE id=$1)`
   and a record with `recRecord(f, partID, smokeUniq("SN-G3-LN"), …)`. Post `lot_id=<lotID>, lot_note="  g3 note  "`
   and expect 303. The lot's `notes` contains `[admin ` and ends with `] g3 note`, and the record's `lot_id = lotID`.
6. `TestIntegration_SaveResults_LotNoteWithoutLotIgnored`: call `seedSRRecord` and post `lot_note=x`. Expect 303 and
   `record_type` saved (pins the `lotNote != "" && lot != nil` guard).
7. `TestIntegration_SaveResults_LotNoteBeforeQ8Reset`: create `partID := noBOMSerialPart`, a lot on `partID`
   (same repInsert as #5), a record with `serial := smokeUniq("SN-G3-Q8")`, then `wCleanupUnit(t, h, partID, serial, r)`
   **after** the lot. Post `lot_id, lot_note=q8 note` and expect 303. The lot notes end with `] q8 note`, the record
   has `lot_id IS NULL` and `unit_id` set, and the unit's `lot_id = lotID`.
8. `TestIntegration_SaveResults_NextDueDateSavedAndCleared`: call `seedSRRecord` and post `next_due_date=2027-01-15`.
   Expect 303 and `to_char(next_due_date,'YYYY-MM-DD') = '2027-01-15'`. Post `{}` and expect 303 and
   `next_due_date IS NULL`.

None of these tests knowingly locks in a bug. Two existing oddities are preserved but not pinned: a DB error inside
`recordLinkageArgs` surfaces as the 400 "invalid lot or build selection", and the tracking-mode 500 sends `e.Error()`
to the client instead of using `serverError` (#110). Both are out of scope (no behaviour change).

### 3. Red tests
Stub first so everything compiles and the tests fail on behaviour:
- `errors.go`: add the `statusErr` type and `Error()`, plus `func writeStatusErr(http.ResponseWriter, error) bool { return false }`.
- `inventory.go`: add `func (s *Service) ResolveTestUnit(...) (*int, error) { return nil, nil }`.

1. `request_test.go` `TestWriteStatusErr` (unit). Today it fails to compile; with the stub it fails on the return
   value and body. It asserts:
   - `&statusErr{Code: 400, Msg: "bad"}` returns true, code 400, body `bad\n`.
   - `serverErr("could not x", errors.New("secret"))` returns true, code 500, body `could not x\n` (body does not
     contain "secret").
   - `&statusErr{Code: 500, Msg: "m: detail"}` returns true, code 500, body `m: detail\n`.
   - `fmt.Errorf("wrap: %w", badRequest("w"))` returns true, code 400.
   - `errors.New("plain")` returns false with nothing written (`rec.Body.Len()==0`).
2. `inventory_integration_test.go` `TestIntegration_InventoryResolveTestUnit_PickUpserts`: `invTx`, then
   `ResolveTestUnit(ctx, 3005, smokeUniq("SN-G3-UP"), &b8201, nil)` returns non-nil. The unit row has build 8201,
   lot NULL and source `test`. It fails with the stub (nil id).
3. `TestIntegration_InventoryResolveTestUnit_NoBOMMintsWithoutProvenance`: call `partID, _ := noBOMSerialPart(t, h)`
   **before** `invTx`, so the tx rolls back before the part is deleted. `ResolveTestUnit(ctx, partID, smokeUniq("SN-G3-NB"), nil, nil)`
   returns non-nil, and the unit has lot NULL, build NULL and source `test`. It fails with the stub.
4. `TestIntegration_InventoryResolveTestUnit_BOMWithoutPickOnlyLooksUp`: part 3005 (it has a BOM). `"SN-3005-001"`
   resolves to 8503. A new `smokeUniq("SN-G3-LU")` resolves to nil, and `SELECT count(*) FROM unit WHERE part_id=3005 AND serial_number=$1`
   in the tx is 0. It fails with the stub on the 8503 assertion.

**Existing leaf tests in `inventory_integration_test.go`.** These must be rewritten in Step 2, because the methods
become unexported and the tests live in `package main`. Keep the test names. Each call becomes
`ResolveTestUnit(...)`, which returns `*int`: dereference after a nil-check that `t.Fatal`s, and compare `*id`.
- `TestIntegration_InventoryUpsertUnitForRecord`: first call `(3005, serial, &build8201, nil)`. The second call
  changes from `nil, nil` to `&b8202, nil` with `b8202 := 8202`, so it still takes the upsert path, and the comment
  stays true.
- `TestIntegration_InventoryUpsertTestUnit_ExistingSeedSerial`: `(3005, "SN-3005-001", &b8202, nil)`. Seed unit 8503
  has build 8201 and a NULL lot, so the row is unchanged and the assertion holds.
- `…FindOrCreateTestUnit_CreatesWhenAbsent` / `…FindOrCreateTestUnit_PreservesExistingUnit`: replace part 3005 with
  `partID, _ := noBOMSerialPart(t, h)`, called **before** `invTx`. Call `ResolveTestUnit(ctx, partID, serial, nil, nil)`.
  `CreateManualUnit` uses `partID` too. Update each test's leading comment to say "a no-BOM part's
  ResolveTestUnit with no pick" instead of naming FindOrCreateTestUnit.
- `…SamePartSerialDifferentPart`, `…KeepsExistingProvenance`, `…FillsNullProvenanceOnManualUnit`, `…FillsOnlyNullSide`:
  same arguments. Only the method name and the `*int` dereference change.
- `concurrentUpsertSameSerial`: use `ResolveTestUnit` and dereference into `id1`/`id2`. In the goroutine, set `id2`
  only when the returned pointer is non-nil.
- `TestIntegration_InventoryUpsertTestUnit_ConcurrentProvenanceKept`: pass `&b2` (`b2 := 8202`) instead of `nil` as
  the second build. With `nil` the call would take the lookup path, which does not wait for tx1. The assertions
  stay the same (build 8201, source test).
- `TestIntegration_InventoryFindUnitIDBySerial`: the three calls become `ResolveTestUnit(ctx, part, serial, nil, nil)`.
  Parts 3005 and 3012 both have a BOM, so this is the lookup path and the assertions are unchanged.

### 4. Manual-only
- Record edit page, serial part, pick a build, Save: the record links to the unit, and the unit's Units tab shows
  the build.
- Build panel on a serial part (builds 1) and on a lot part (qty field): both save and link correctly. Submitting
  without a lot pick shows the 400 text.
- Lot-note box with a lot picked: the note appears on the lot page as `[user date] text`.
- A no-BOM serial part saved with no pick mints a unit. A BOM part with no pick and no unit leaves the record
  unlinked.

### Run order / verification
1. Write the characterization tests (§2). Run them against the unchanged tree on the local container
   (`docker compose -f SQL/compose.yml up -d --wait db`, then
   `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration -run 'TestIntegration_SaveResults_' ./arx_go/...`).
   All pass.
2. Add the stubs and red tests (§3). `go vet -tags integration ./arx_go/...` compiles. The red tests fail.
3. Do Step 2 (ResolveTestUnit, unexport, rewrite the leaf tests). Then do Steps 1 and 3.
4. Run `go build ./... && go vet ./... && go test ./...` and `go vet -tags integration ./...`. Then run the full
   integration suite on the container (`restart db` first): everything passes, including the red tests and all
   tests in §1.

## Resolved decisions (2026-12-19). These override Steps 1 and 3a where they differ.
- **Q1: shared errors.go contract.** G3 introduces it, and G4 and G5 use it unchanged. Replace Step 1 with:
  ```go
  // arx_go/errors.go (add "net/http")

  // statusErr is a handler phase's failure carrying the response to send (#524). With Err set it is
  // serverError(w, Msg, Err): a 500, Err logged, only Msg sent. Without, it is http.Error(w, Msg, Code).
  type statusErr struct {
  	Code int
  	Msg  string
  	Err  error
  }

  func (e *statusErr) Error() string {
  	if e.Err != nil {
  		return e.Msg + ": " + e.Err.Error()
  	}
  	return e.Msg
  }

  func (e *statusErr) Unwrap() error { return e.Err }

  // badRequest is a 400 phase failure showing msg.
  func badRequest(msg string) error { return &statusErr{Code: http.StatusBadRequest, Msg: msg} }

  // serverErr is a 500 phase failure: err is logged, only msg is sent.
  func serverErr(msg string, err error) error {
  	return &statusErr{Code: http.StatusInternalServerError, Msg: msg, Err: err}
  }

  // redirectErr ends a write phase with a 303 to URL (a locked record back to its view page).
  type redirectErr struct{ URL string }

  func (e *redirectErr) Error() string { return "redirect to " + e.URL }

  // fail writes the response for an error a handler's phases (or h.inTx) returned: a *redirectErr or
  // *statusErr as it says, anything else (BEGIN/COMMIT) serverError with fallback.
  func fail(w http.ResponseWriter, r *http.Request, err error, fallback string) {
  	var re *redirectErr
  	var se *statusErr
  	switch {
  	case errors.As(err, &re):
  		http.Redirect(w, r, re.URL, http.StatusSeeOther)
  	case errors.As(err, &se) && se.Err != nil:
  		serverError(w, se.Msg, se.Err)
  	case errors.As(err, &se):
  		http.Error(w, se.Msg, se.Code)
  	default:
  		serverError(w, fallback, err)
  	}
  }
  ```
  `writeStatusErr` is **not** added: `fail` replaces it.
  - **Claim helper:** add it in `record_write.go`, directly above SaveResults:
    ```go
    // claimWIPRecord takes the WIP record's row lock (#191) and reads it. The claim runs first so the row lock
    // serializes against Lock/Complete and a concurrent save; a locked record (claim took no row) is a
    // redirectErr to its view page, a missing one a 404. claimMsg is the 500 message for a failed claim.
    func claimWIPRecord(ctx context.Context, svc *records.Service, recordID int, claimMsg string) (records.Record, error) {
    	claimed, err := svc.ClaimRecord(ctx, recordID)
    	if err != nil {
    		return records.Record{}, serverErr(claimMsg, err)
    	}
    	record, err := svc.GetRecord(ctx, recordID)
    	if err == sql.ErrNoRows {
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
    ```
    `http.NotFound` is `http.Error(w, "404 page not found", 404)`, so the response is byte-identical. G1 has `GetRecord` return `records.Record` directly.
  - **SaveResults:** replace the claim block (from `claimed, err := svc.ClaimRecord` through the `!claimed` redirect) with `record, err := claimWIPRecord(r.Context(), svc, recordID, "could not save record"); if err != nil { return err }`. Delete `var abort func()`. The post-`inTx` block becomes `fail(w, r, err, "commit error"); return`. With `abort` gone, every `abort = …; return errTxAbort` pair left in SaveResults becomes a `serverErr`/`badRequest` return. `errTxAbort` stays, because other handlers use it.
  - **Tracking-mode 500** (`recordSaveArgs`): keep `&statusErr{Code: 500, Msg: "could not read part tracking mode: " + e.Error()}` with no Err, so `http.Error` behaves as today.
  - **Red test** 1 becomes `TestFail` in `request_test.go`. Stub `fail` with an empty body. Assert:
    - the four statusErr/serverErr cases above, through `fail(rec, req, err, "fb")`;
    - `&redirectErr{URL: "/records/5"}` gives 303 with `Location: /records/5`;
    - `errors.New("plain")` gives 500 with body `fb\n`;
    - a wrapped `fmt.Errorf("x: %w", badRequest("w"))` gives 400.
- **Q2: (a).** One "could not record unit" message for all three unit-phase DB failures, as written.
- **Q3: (a).** Rewrite the leaf tests in place through `ResolveTestUnit`, as written.
- **Q4:** G1 merges `models.TestRecord` into `records.Record` (`type Record dbq.GetRecordRow`) and deletes `testRecord()`. Field renames from G1 that apply here: `PartNumberID`→`PartID` (so `record.PartNumberID` → `record.PartID`; `form.PartNumberID` is unchanged), the old `records.ResultRow` → `records.TestResult`, `TestID`→`FormRowID`. See the rename table in `docs/plans/524-1-records-types.md`.

## Open questions (resolved above)
1. **Response mechanism for phase helpers.** (a) Add `statusErr` + `badRequest`/`serverErr`/`writeStatusErr` in
   `errors.go`, following the B4 #4 sketch (this plan). (b) Keep only `abort` closures and pass `&abort` into each
   helper. **Recommend (a).** (b) is not "error-returning phases". If (a) is chosen, the G4/G5 plans must reuse this
   type, not define their own. G3 lands first on the branch.
2. **The unit phase's three 500 messages collapse into one.** Today a DB failure says "could not record unit"
   (upsert/mint), "could not load BOM" (the no-pick BOM check) or "could not look up unit" (lookup). With one
   `ResolveTestUnit` call, the handler sends "could not record unit" for all three. Only the 500 body text of two
   DB-failure paths changes, and the log still carries the underlying error. Options: (a) accept the single message
   (this plan). (b) Have `ResolveTestUnit` wrap errors with a stage the handler maps back to the three messages
   (more code). **Recommend (a).**
3. **Existing leaf-method integration tests.** (a) Rewrite them in place through `ResolveTestUnit`, with the argument
   changes listed in §3 (this plan). (b) Move them into `internal/inventory` as in-package tests, which needs a new DB
   harness there (none exists). **Recommend (a).**
4. **G1 type name.** This plan assumes `testRecord(got)` returns `records.Record` after G1. Today that name belongs to
   the row type `svc.GetRecord` returns. Whatever G1 renames either one to, substitute it in the `persistResults`,
   `buildAtTest` and `recordUnit` signatures. Nothing else in G3 depends on it.
