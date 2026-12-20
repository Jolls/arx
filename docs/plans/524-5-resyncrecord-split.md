# #524 G5 — `ResyncRecord` phase split

Scope: `arx_go/record_write.go` `ResyncRecord` only, its new helpers, and tests. No behaviour change: same tx (`h.inTx`), same claim, same statement order, same responses (status, body, Location, log line).

Planned against the tree after G1–G4. Names used below:
- `records.Record` = today's `models.TestRecord` (G1). The `testRecord(got)` conversion: use whatever G1 left (the call, or `got` directly).
- `records.TestForm`, `records.TestStep`, `records.TestResult` = today's `models.*` (G1). `testForm`, `testResults`, `loadSteps`, `resultDef`, `stepAppliesToRecord`: whatever names G1/G2 left.
- `svcRow` below = the element type `svc.ListResults` returns (today `records.ResultRow`, fields `ID`, `FormRowID`, `Result`, `Comment`). Use G1's name for it.
- Engine (G2): `records.NewStepResolver`, `records.RecordStepSet`, `records.RecordStepCtx`, resolver `.Step(id)`, resolved `.PassFail(value, pfType)`, the step ctx's stored-evals map (today `rc.stored`), the G2 evals type (today `stepEvals` / `records.ResultEvals`). Use the exact identifiers G2 exported; this plan writes them as `Step`, `PassFail`, `Stored`, `Evals`.

## Current DB statement order (ResyncRecord)

1. `BEGIN` (`h.inTx`)
2. `svc.ClaimRecord` — `UPDATE form_record SET updated_at … WHERE id AND is_locked=FALSE`
3. `svc.GetRecord`
4. (not claimed → stop, rollback, 303 `/records/{id}`)
5. `svc.GetFormHeader`
6. `svc.ListFormSteps` (via `h.loadSteps`)
7. `svc.ListResults`
8. `svc.DeleteResult` × n — one per archived step with an empty row, in `form.OrderedTestIDs()` order
9. Per refresh step, in `form.OrderedTestIDs()` order: `svc.RefreshResult` (row exists) or `svc.InsertResult` (no row), interleaved
10. `svc.ResyncRecordHeader`
11. `COMMIT` (any error above → `ROLLBACK`)

Step 8 today runs inside the walk that also builds the refresh list; that walk does no other I/O, so computing both lists first and then issuing the deletes in list order gives the same statements in the same order (duplicate ids in `test_order` repeat in both, as today). Post-split order: identical 1–11 (see `resyncRecord` below, top to bottom).

## Current responses (must stay byte-identical)

| Condition | Response |
|---|---|
| bad `{id}` | `h.pathID` (unchanged) |
| BEGIN/COMMIT error | `serverError(w, "resync error", err)` |
| ClaimRecord error | `serverError(w, "resync error", err)` |
| GetRecord `sql.ErrNoRows` | `http.NotFound(w, r)` (= `http.Error(w, "404 page not found", 404)`) |
| GetRecord other error | `serverError(w, "query error", err)` |
| not claimed (locked) | `http.Redirect(w, r, "/records/{id}", 303)` |
| GetFormHeader error (incl. `sql.ErrNoRows`) | `serverError(w, "query error", err)` |
| loadSteps / ListResults error | `serverError(w, "query error", err)` |
| DeleteResult / RefreshResult / InsertResult / ResyncRecordHeader error | `serverError(w, "resync error", err)` |
| success | `http.Redirect(w, r, "/records/{id}", 303)` |

## Shared helpers (G3 contract)

SaveResults' claim phase is identical to ResyncRecord's except the ClaimRecord error message (`"could not save record"` vs `"resync error"`). G3 (`docs/plans/524-3-saveresults-split.md`, not yet written when this plan was made) is expected to introduce the boundary error types and the claim helper. G5 reuses them. **If G3 landed helpers with these semantics under other names, call G3's names and add nothing. If G3 added none of them, add them exactly as below** (types + `fail` in `arx_go/errors.go`, `claimWIPRecord` in `arx_go/record_write.go` directly above `ResyncRecord`; SaveResults is not touched in G5).

```go
// arx_go/errors.go (add import "net/http")

// statusErr is a write-phase error the client sees as-is: Msg with Code, nothing logged.
type statusErr struct {
	Code int
	Msg  string
}

func (e statusErr) Error() string { return e.Msg }

// serverErr is a write-phase failure: logged as "Msg: Err", the client sees only Msg with a 500 (serverError).
type serverErr struct {
	Msg string
	Err error
}

func (e serverErr) Error() string { return e.Msg + ": " + e.Err.Error() }
func (e serverErr) Unwrap() error { return e.Err }

// redirectErr ends a write phase with a 303 to URL (e.g. a locked record back to its view page).
type redirectErr struct{ URL string }

func (e redirectErr) Error() string { return "redirect to " + e.URL }

// fail writes the response for an error returned from h.inTx: the phase's redirectErr, statusErr or
// serverErr, else (BEGIN/COMMIT) serverError with fallback.
func fail(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	var re redirectErr
	var se statusErr
	var ve serverErr
	switch {
	case errors.As(err, &re):
		http.Redirect(w, r, re.URL, http.StatusSeeOther)
	case errors.As(err, &se):
		http.Error(w, se.Msg, se.Code)
	case errors.As(err, &ve):
		serverError(w, ve.Msg, ve.Err)
	default:
		serverError(w, fallback, err)
	}
}
```

```go
// arx_go/record_write.go

// claimWIPRecord takes the WIP record's row lock (#191) and reads it. The claim runs first so the row lock
// serializes against Lock/Complete and a concurrent save; a locked record (claim took no row) returns a
// redirectErr to its view page, a missing one a 404. claimMsg is the 500 message for a failed claim.
func claimWIPRecord(ctx context.Context, svc *records.Service, recordID int, claimMsg string) (records.Record, error) {
	claimed, err := svc.ClaimRecord(ctx, recordID)
	if err != nil {
		return records.Record{}, serverErr{claimMsg, err}
	}
	got, err := svc.GetRecord(ctx, recordID)
	if errors.Is(err, sql.ErrNoRows) {
		return records.Record{}, statusErr{http.StatusNotFound, "404 page not found"}
	}
	if err != nil {
		return records.Record{}, serverErr{"query error", err}
	}
	if !claimed {
		return records.Record{}, redirectErr{fmt.Sprintf("/records/%d", recordID)}
	}
	return testRecord(got), nil // or `got` if G1 removed testRecord
}
```

It uses no `h` state, so it is a plain function. If G3 already added it as a method, call `h.claimWIPRecord(…)`.

## File changes

### `arx_go/record_write.go`

Replace the body of `ResyncRecord` (keep its doc comment unchanged) and add three helpers below it, in this order: `resyncRecord`, `resyncPlan`, `refreshResults`, `clearChangedEvals`. Code moves verbatim except the `abort = …; return errTxAbort` pairs, which become `return serverErr{…}` / helper errors with the same message.

```go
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

// resyncRecord runs ResyncRecord's statements, in order, on svc's tx.
func (h *Handler) resyncRecord(ctx context.Context, svc *records.Service, recordID int) error {
	record, err := claimWIPRecord(ctx, svc, recordID, "resync error") // or h.claimWIPRecord per G3
	if err != nil {
		return err
	}
	hdr, err := svc.GetFormHeader(ctx, record.FormID)
	if err != nil {
		return serverErr{"query error", err}
	}
	form := testForm(hdr)

	// Live definition (full) and the record's existing snapshot rows.
	steps, err := h.loadSteps(ctx, svc, record.FormID)
	if err != nil {
		return serverErr{"query error", err}
	}
	saved, err := svc.ListResults(ctx, recordID)
	if err != nil {
		return serverErr{"query error", err}
	}

	drop, refresh := resyncPlan(form.OrderedTestIDs(), steps, saved, record.InstrumentType)
	for _, rowID := range drop {
		if err := svc.DeleteResult(ctx, rowID); err != nil {
			return serverErr{"resync error", err}
		}
	}
	if err := refreshResults(ctx, svc, &record, &form, steps, saved, refresh); err != nil {
		return err
	}

	// Refresh the record's step-order snapshot so newly added steps appear on edit/view.
	// Re-pulling the live definition also re-captures the form's current revision (#260):
	// the snapshot now represents that revision.
	if err := svc.ResyncRecordHeader(ctx, recordID, form.TestOrder, form.Revision); err != nil {
		return serverErr{"resync error", err}
	}
	return nil
}

// resyncPlan walks the form's CURRENT order (so newly added steps are materialized too). An archived step
// keeps its row only if it recorded a value or comment; its empty row's id goes in drop. A live step that
// applies to the record's instrument type goes in refresh. Both lists keep walk order.
func resyncPlan(order []int, steps map[int]*records.TestStep, saved []svcRow, instrumentType string) (drop, refresh []int) {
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
	steps map[int]*records.TestStep, saved []svcRow, refresh []int) error {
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
			if err := svc.RefreshResult(ctx, rowID, resultDef(step), rs.Evals, passFail); err != nil {
				return serverErr{"resync error", err}
			}
		} else {
			// Step added to the form since this record was created — materialize an empty row.
			if err := svc.InsertResult(ctx, record.ID, tid, resultDef(step), nil, nil, nil); err != nil {
				return serverErr{"resync error", err}
			}
		}
	}
	return nil
}

// clearChangedEvals drops a refresh step's stored evaluated min/nom/max whose definition field changed
// (#468). No query runs on resync: a query-derived value keeps what the last save stored until the next
// edit + save — unless that field's definition changed, when the stored value belongs to the old query.
func clearChangedEvals(stored map[int]Evals, results map[int]*records.TestResult, steps map[int]*records.TestStep, refresh []int) {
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
```

Notes for the implementer (mechanical, not choices):
- `rs.Evals` is passed straight to `RefreshResult` because G2 collapses the evals types; if `RefreshResult` still takes a separate type after G2, build it from `rs.Evals.Min/Nom/Max` exactly as today's line `ev := records.ResultEvals{Min: …}`.
- `record.ID == recordID` (GetRecord by id), so `InsertResult(ctx, record.ID, …)` issues the same statement as today's `InsertResult(…, recordID, …)`.
- Original `existing` was filled in the same loop as `emptyRows`; both are last-wins over `saved` in the same order, so splitting the loop changes no map content.
- Remove imports this orphans in `record_write.go` (check `database/sql` — still used by SaveResults; `errors` — needed by `claimWIPRecord` if added here). `go build` decides.
- `errTxAbort` stays (other handlers use it).

### `arx_go/errors.go`
Only if G3 did not add them: `statusErr`, `serverErr`, `redirectErr`, `fail` as above; add `net/http` import.

### Tests
See test plan. New file `arx_go/record_write_resync_test.go` (unit, no build tag); additions to `arx_go/records_writes_integration_test.go` and `arx_go/dbwrap_tx_test.go`.

## Test plan

### 1. Coverage audit (existing)
- `records_writes_integration_test.go` `TestIntegration_RecordsWrites_ResyncRecord`: refresh of an existing row (s2: def + pass_fail), InsertResult for unmaterialized steps (s1, s3), archived empty row dropped (s4), archived row with value kept (s6), removed-step row untouched (999999999), other-instrument step skipped (s5), header test_order + form_revision, locked → 303 + Location + no write, missing → 404, NULL serial → 303.
- `records_writes_integration_test.go` `TestIntegration_RecordsWrites_SaveResultsEvaluatesBounds`: resync re-evaluates a changed math `spec_max`, keeps a stored query `eval_max`, clears `eval_max` when the query `spec_max` changes.
- `records_writes_integration_test.go` `TestIntegration_RecordsWrites_ResyncLockRaceWritesNothing`: claim blocks on a concurrent lock; resync then redirects and writes nothing.
- `dbwrap_tx_test.go` `TestTxBeginFailure_Responses` (ResyncRecord case): BEGIN failure → 500 `"resync error\n"`.
- `nonparts_request_test.go` (ResyncRecord case, line ~99): bad `{id}`.
- Uncovered: ClaimRecord error → `"resync error"`; GetRecord non-NoRows error; GetFormHeader error (incl. missing form → 500 `"query error"`); loadSteps/ListResults errors; DeleteResult/RefreshResult/InsertResult/ResyncRecordHeader errors; `spec_min` / `spec_nom` change clearing (only `spec_max` covered); stored evals kept when the definition is unchanged for min/nom.

### 2. Characterization tests (write and run on unchanged code first; all must pass before the refactor)
Run: local container per CLAUDE.md (`docker compose -f SQL/compose.yml up -d --wait db`, `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration ./arx_go/ -run 'Resync'`). If any assertion fails on unchanged code, stop and report the observed values to the coordinator before changing the test.

a. `dbwrap_tx_test.go` — `TestResyncRecord_StatementErrorResponse` (unit, default `go test`):
   - `h := txFakeHandler(t, "tx-fake")`; `logs := captureLog(t)`; POST with path `id=5`, empty form (same request building as `TestTxBeginFailure_Responses`).
   - Assert status 500, body `"resync error\n"` (ClaimRecord fails: the fake driver has no statements), `assertTxLog(t, logs.String(), false, true)` (rolled back, no commit).

b. `records_writes_integration_test.go` — `TestIntegration_RecordsWrites_ResyncMissingForm`, placed after `TestIntegration_RecordsWrites_ResyncRecord`:
   - `f := recForm(t, h)`; `r := recRecord(t, h, f, nil, "83", "2026-07-01 10:00", "New Release", false, true, 0)`.
   - `repExec(t, h, "UPDATE form_record SET form_id=2147483000, updated_at='2020-01-01' WHERE id=$1", r)` (no FK on `form_record.form_id`).
   - `rec := wPost(h.ResyncRecord, "/records/x/resync", nil, r)`; assert status 500, body `"query error\n"`.
   - Assert `to_char(updated_at,'YYYY-MM-DD') = '2020-01-01'` (claim rolled back) and `test_order` still `wOrder(f.s1, f.s2, f.s3)`.
   - Comment on the test: pins current behaviour; SaveResults instead tolerates a missing form header (`sql.ErrNoRows`). Not a known bug.

c. `records_writes_integration_test.go` — `TestIntegration_RecordsWrites_ResyncClearsChangedEvals`, placed after (b):
   - `f := recForm(t, h)`; `qname := smokeUniq("limit")`; named query via `repInsert` exactly as in `TestIntegration_RecordsWrites_SaveResultsEvaluatesBounds` (`SELECT ''4''`, cleanup `DELETE FROM named_queries WHERE id=$1`).
   - `q := func(p string) string { return "query:" + qname + "(@x=" + p + ")" }`.
   - `sQ := wStep(t, h, f.formID, 0, "Queried bounds", map[string]any{"spec_min": q("1"), "spec_nom": q("2"), "spec_max": q("3"), "pf_type": "range"})`; `UPDATE form SET test_order=wOrder(sQ)`.
   - `r := recRecord(t, h, f, nil, "84", "2026-07-01 10:00", "New Release", false, true, 0)`; `UPDATE form_record SET test_order=wOrder(sQ)`.
   - `INSERT INTO result (form_record_id, form_row_id, type, parameter, spec_min, spec_nom, spec_max, pf_type, result, eval_min, eval_nom, eval_max) VALUES (r, sQ, 0, 'Queried bounds', q("1"), q("2"), q("3"), 'range', '5', '3', '5', '7')`.
   - Helper reads `COALESCE(eval_min,''), COALESCE(eval_nom,''), COALESCE(eval_max,''), pass_fail` for (r, sQ) (same shape as `get`/`check` in the bounds test; `pfString`).
   - Resync (303) → evals `3/5/7`, pf `PASS` (unchanged definition keeps stored values).
   - `UPDATE form_row SET spec_nom=q("9") WHERE id=sQ`; resync → `3//7`, `PASS`.
   - `UPDATE form_row SET spec_min=q("8") WHERE id=sQ`; resync → `//7`, `PASS`.

### 3. Red tests (pure helpers) — `arx_go/record_write_resync_test.go`
Stub first in `record_write.go` (`resyncPlan` returning `nil, nil`; `clearChangedEvals` with an empty body), write the tests, confirm they fail, then fill in the bodies above.
- `TestResyncPlan` (table-driven): steps map with ids 1 (live, data), 2 (archived, empty row), 3 (archived, row with result), 4 (data, `InstrumentTypes: "Scope"`), 5 (heading `Type: 1`, `InstrumentTypes: "Scope"`), 6 (live, no row); `saved` rows for 2 (`ID: 20`, empty), 3 (`ID: 30`, `Result: "x"`), 7 (`ID: 70`, comment only, not in steps); order `7,1,2,3,4,5,6,99`; `instrumentType "Meter"` → `drop [20]`, `refresh [1 5 6]`. Second case `instrumentType ""` → `refresh [1 4 5 6]`. Third case: order `2,2` → `drop [20 20]` (duplicate ids repeat, as today).
- `TestClearChangedEvals`: results for 1 (`SpecMin "a", SpecNom "b", SpecMax "c"`) and 2 (same); steps 1 (`SpecMin "a", SpecNom "B", SpecMax "c"`), 2 (`"A","b","C"`), 3 (no result); stored `{1: {1,2,3}, 2: {1,2,3}}` (strings "1","2","3"); refresh `[1 2 3]` → stored `1: {"1","","3"}`, `2: {"","2",""}`, and no entry added for 3.

### 4. Manual-only
- Open a WIP record whose form gained a step since creation, click Resync: new row appears, page lands on the record view.
- Resync a locked record (e.g. via a second tab after Complete): lands on the record view, nothing changes.

## Verify
1. `go build ./... && go vet ./... && go test ./...` (repo root).
2. Integration suite on the local container (command above, full `./arx_go/...`); restart the container between runs.
3. Characterization tests (2a–2c) pass before and after the refactor without edits.
4. Diff touches only `ResyncRecord`, the new helpers, the G3-contract helpers if G3 did not add them, and tests.

## Resolved decisions (2026-12-19)
- **Q1: shared contract.** G3 already adds `statusErr` (pointer, with an optional `Err`), `badRequest`, `serverErr(msg, err)` (a **function**, not a struct), `*redirectErr`, `fail(w, r, err, fallback)` and `claimWIPRecord(ctx, svc, recordID, claimMsg)`. See the "Resolved decisions" section in `docs/plans/524-3-saveresults-split.md`. G5 adds **none** of them. Mechanical substitutions in this plan's code:
  - `serverErr{"msg", err}` → `serverErr("msg", err)`
  - `claimWIPRecord(...)` is the plain function G3 added; call it as written
  - `hdr, err := svc.GetFormHeader` … `form := testForm(hdr)` → `form, err := svc.GetFormHeader(...)` (G1 deletes `testForm`)
  - `svcRow` → `records.TestResult` (G1). Its fields are `ID`, `FormRowID`, `Result`, `Comment`.
  - `testResults(saved)` keeps its name (G1 rewrites its body).
- **Q2: (a).** G2 exports `StepCtx.Stored` (`map[int]records.StepEvals`), and `StepEvals` is the merged evals type with json tags. `clearChangedEvals(stored map[int]records.StepEvals, results map[int]*records.TestResult, ...)` stays in arx_go. After G2, `RefreshResult` takes `records.ResultEvals`, so pass `records.ResultEvals(rs.Evals)` exactly as G2 Step 4(d) does at the other sites.
- `step.PFType` stays `PFType` on `records.TestStep`. Only `TestResult` has `PfType`.

## Open questions (resolved above)
1. **G3 helper contract.** G3's plan did not exist when this was written. This plan assumes `statusErr`/`serverErr`/`redirectErr`/`fail(w, r, err, fallback)` and `claimWIPRecord(ctx, svc, recordID, claimMsg)`. Options: (a) G3 adopts this contract and SaveResults uses `claimWIPRecord` with `"could not save record"`; (b) G3 uses different names/shape — G5 switches to them as long as they map the redirect, the 404 body, the per-call 500 message and the BEGIN/COMMIT fallback as in the table above; (c) G3 adds nothing — G5 adds them as written. **Recommend (a).** G4's plan (`524-4-saveformdef-split.md`) assumes the same 500/status/fallback shapes, written as `fail(w, err, fallback)`. G5 also needs a redirect shape (locked record), so `fail` needs `r`. SaveResults has the same redirect, so G3 needs it too.
2. **Stored-evals access after G2.** `clearChangedEvals` mutates the step ctx's stored-evals map (today unexported `rc.stored`). Options: (a) G2 exports the field (`Stored`) and the G2 evals type — plan as written; (b) G2 keeps it unexported and moves `clearChangedEvals` into `internal/records` as an exported func (unit test moves to `internal/records`). **Recommend (a)** (keeps G5 to arx_go).
