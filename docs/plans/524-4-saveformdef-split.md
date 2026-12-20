# #524 G4 — `SaveFormDef` phase split

Group 4 of 5 on the #524 branch (G1 types → G2 engine move → G3 SaveResults → **G4 SaveFormDef** → G5 ResyncRecord).
No behaviour change: same tx, same statements in the same order, same responses.

## Baseline (after G1–G3)

- `SaveFormDef` (`arx_go/form_def.go`, `func (h *Handler) SaveFormDef`) uses no `models.*` type, so G1/G2 leave it as it is on `main` today. G2 moves `buildTimeline`/`timelinePositions` out of this file; G4 doesn't touch them.
- `records.StepDef` is the param type of `svc.UpdateStep`/`svc.InsertStep`. If G1 renamed or merged it, use whatever type those two methods take now. That's a mechanical substitution.
- Existing helpers that G4 reuses: `h.inTx` + `errTxAbort` (`arx_go/dbwrap.go`), `h.pathID` (`arx_go/request.go`), `serverError` (`arx_go/auth.go`), `sortedRowIdxs` (`arx_go/form_def.go`).
- **No boundary error helper exists on `main`** (no `statusErr`/`h.fail`). Use the boundary helper introduced in G3 (`docs/plans/524-3-saveresults-split.md`). G4 needs it to cover these four response shapes, all present today:
  - **(A) client error:** `http.Error(w, msg, code)`, nothing logged (the two 400s).
  - **(B) logged server error:** `serverError(w, msg, cause)`, i.e. a 500 that sends the per-site `msg` and logs the cause.
  - **(C) raw 500:** `http.Error(w, "could not insert new step: "+err.Error(), 500)`, nothing logged. This is shape (A) with code 500.
  - **(D) fallback:** any other error from `inTx` (begin/commit) → `serverError(w, "could not save steps", err)`.

  In this plan, `statusErr(code, msg)` stands for (A)/(C), `serverErr(msg, cause)` for (B), and `fail(w, err, "could not save steps")` for the boundary write with fallback (D). Swap in G3's names. **If G3's helper can't express all four shapes, stop and ask.**

## Current DB statement order (must stay identical)

1. `BEGIN` (`h.inTx`)
2. `SetAuditUser`, only if `h.currentUser(r) != nil`. Best-effort: its error is ignored.
3. `UpdateStep` once per existing step (ids from `original_parameter_<id>` keys) whose submitted fields differ from the `original_*` fields. Iteration is **Go map order** (see Open question 1).
4. `InsertStep` once per non-blank new row, in ascending row index (`sortedRowIdxs`).
5. If `step_order` (trimmed) is non-empty or any row was inserted: `GetFormHeader`, then `SetFormTestOrder` only if the normalized orders differ.
6. `SetFormTypes`, only if trimmed `record_types`/`instrument_types` differ from `original_*`.
7. Validate serial prefix (more than 50 chars → 400). Then `SetFormSerialFormat`, only if prefix/clamped pad differ from `original_*`.
8. Validate recurrence (not an integer ≥ 1 → 400). Then `SetFormRecurrence`, only if the trimmed string differs from `original_recurrence_days`.
9. `COMMIT`. Any error rolls back first (deferred `Rollback`) and the response is written after that.

After the split: `SaveFormDef` calls `saveChangedSteps` (3) → `insertNewSteps` (4) → `saveStepOrder` (5) → `saveFormSettings` (6, 7, 8) inside the same `inTx` closure, after step 2. Each helper runs its statements in the same order and with the same guards as the code it replaces. A helper that returns an error stops the closure, so the tx rolls back and the boundary writes the same response as today's `abort`. The order is identical.

## File changes

### `arx_go/form_def.go`

Everything goes in this file, directly below `SaveFormDef`. No import changes (`fmt`, `sql`, `url`, `strconv`, `strings` are already imported; `cmp`/`maps`/`slices` stay because `sortedRowIdxs` uses them).

**1. Replace the body of `SaveFormDef`** (keep its `// SaveFormDef — POST /forms/{id}/def/edit` comment) with:

```go
func (h *Handler) SaveFormDef(w http.ResponseWriter, r *http.Request) {
	formID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}

	// Open a transaction so the transaction-local arx.username GUC is seen by the
	// trg_form_row_history trigger on every UPDATE in this batch.
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		ctx, svc := r.Context(), records.New(tx)
		if u := h.currentUser(r); u != nil {
			svc.SetAuditUser(ctx, u.Username) // best-effort, as before: a failure only leaves history unattributed
		}
		if err := saveChangedSteps(ctx, svc, r, formID); err != nil {
			return err
		}
		newIDs, err := insertNewSteps(ctx, svc, r.Form, formID)
		if err != nil {
			return err
		}
		if err := saveStepOrder(ctx, svc, formID, strings.TrimSpace(r.FormValue("step_order")), newIDs); err != nil {
			return err
		}
		return saveFormSettings(ctx, svc, r, formID)
	}); err != nil {
		fail(w, err, "could not save steps") // G3 boundary helper: (A)/(B)/(C) as built, else (D)
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/forms/%d/def", formID), http.StatusSeeOther)
}
```

The `var abort func()` and the `errTxAbort` returns leave this handler. `errTxAbort` stays in `dbwrap.go` because other handlers still use it.

**2. Add `saveChangedSteps`.** It replaces the `sid`/`orig` closures, the `stepIDs` collection (moving it inside the tx adds no statement) and the update loop:

```go
// saveChangedSteps updates each existing step whose submitted fields differ from the original_* values the
// page loaded with. This handles concurrency: if person B changed a field A didn't touch, A's submitted value
// equals A's original, so the step is skipped and B's change is kept. No SELECT needed.
func saveChangedSteps(ctx context.Context, svc *records.Service, r *http.Request, formID int) error {
	stepIDs := map[int]bool{}
	for key := range r.Form {
		if after, ok := strings.CutPrefix(key, "original_parameter_"); ok {
			if id, err := strconv.Atoi(after); err == nil {
				stepIDs[id] = true
			}
		}
	}
	for id := range stepIDs {
		d := stepDefFrom(func(f string) string {
			v := r.FormValue(fmt.Sprintf("%s_%d", f, id))
			if f == "hide" {
				v = strings.TrimSpace(v) // only the hide formula is trimmed on an existing step
			}
			return v
		})
		if d == stepDefFrom(func(f string) string { return r.FormValue(fmt.Sprintf("original_%s_%d", f, id)) }) {
			continue
		}
		if err := svc.UpdateStep(ctx, formID, id, d); err != nil {
			return serverErr("could not save step", err)
		}
	}
	return nil
}
```

This keeps every comparison edge of the 15-term `&&` chain:
- `type` is compared numerically on both sides, non-numeric → 0, so `""` equals `"0"`.
- Only the submitted `hide` is trimmed; `original_hide` is raw.
- Every other field is compared as the raw string.
- `StepDef` has only comparable fields, so `==` works. Do not add a `stepFields` slice: the struct compare replaces it.

**3. Add `stepDefFrom`:**

```go
// stepDefFrom builds a step from its editor fields by name; get does any trimming. A non-numeric type is 0.
func stepDefFrom(get func(field string) string) records.StepDef {
	stepType := 0
	if t, err := strconv.Atoi(get("type")); err == nil {
		stepType = t
	}
	return records.StepDef{
		Type: stepType, Parameter: get("parameter"), Specification: get("specification"),
		SpecNom: get("spec_nom"), SpecMin: get("spec_min"), SpecMax: get("spec_max"),
		SpecUnits: get("spec_units"), PFType: get("pf_type"), DefaultResult: get("default_result"),
		HideFormula: get("hide"), Category: get("category"), SheetName: get("sheet_name"),
		InstrumentTypes: get("instrument_types"), Format: get("format"), Comment: get("comment"),
	}
}
```

Keep the explicit `err == nil` check. Do not use `t, _ := strconv.Atoi(...)`: on a range error that returns a clamped non-zero value, while today's code gives 0.

The field names are verified against the template (`templates/records/form_def_edit.html`): existing rows post `<field>_<id>`/`original_<field>_<id>`, and new rows post `new_row[IDX][<field>]`. There are 15 fields: type, parameter, specification, spec_nom, spec_min, spec_max, spec_units, pf_type, default_result, hide, category, sheet_name, instrument_types, format, comment. Heading rows post only type/parameter/hide. The other fields read `""` on both sides, as today.

**4. Add `parseNewRows`.** It replaces the `newRowData` struct and the 15-case switch:

```go
// parseNewRows groups the editor's new_row[IDX][field] inputs by IDX, values trimmed.
func parseNewRows(form url.Values) map[string]map[string]string {
	rows := map[string]map[string]string{}
	for key, vals := range form {
		rest, ok := strings.CutPrefix(key, "new_row[")
		if !ok {
			continue
		}
		idx, after, ok := strings.Cut(rest, "][")
		if !ok {
			continue
		}
		val := ""
		if len(vals) > 0 {
			val = strings.TrimSpace(vals[0])
		}
		if rows[idx] == nil {
			rows[idx] = map[string]string{}
		}
		rows[idx][strings.TrimSuffix(after, "]")] = val
	}
	return rows
}
```

This is the same key parse as today (including `TrimSuffix`, so `new_row[1][type` still sets type). Unknown field names still create the row entry; `stepDefFrom` just never reads them.

**5. Add `insertNewSteps`:**

```go
// insertNewSteps inserts each non-blank new row in row-index order and returns row index → new step id.
// Blank data rows are skipped; headings are kept even with no parameter.
func insertNewSteps(ctx context.Context, svc *records.Service, form url.Values, formID int) (map[string]int, error) {
	rows := parseNewRows(form)
	newIDs := map[string]int{}
	for _, idx := range sortedRowIdxs(rows) {
		row := rows[idx]
		d := stepDefFrom(func(f string) string { return row[f] })
		if d.Type == 0 && d.Parameter == "" {
			continue
		}
		id, err := svc.InsertStep(ctx, formID, d)
		if err != nil {
			return nil, statusErr(http.StatusInternalServerError, "could not insert new step: "+err.Error()) // shape (C), unchanged
		}
		newIDs[idx] = id
	}
	return newIDs, nil
}
```

**6. Add `saveStepOrder`, `resolveStepOrder` and a package-level `normalizeOrder`.** Move the `normalizeOrder` closure body unchanged into the package-level func.

```go
// saveStepOrder saves the editor's step order, with new_IDX tokens resolved, when one was posted or rows were
// added and it differs from the stored order (same tx: new steps and the order that shows them commit together).
func saveStepOrder(ctx context.Context, svc *records.Service, formID int, order string, newIDs map[string]int) error {
	if order == "" && len(newIDs) == 0 {
		return nil
	}
	order = resolveStepOrder(order, newIDs)
	current, err := svc.GetFormHeader(ctx, formID)
	if err != nil && err != sql.ErrNoRows { // a missing form reads as an empty order
		return serverErr("could not read step order", err)
	}
	if order == normalizeOrder(current.TestOrder) {
		return nil
	}
	if err := svc.SetFormTestOrder(ctx, formID, order); err != nil {
		return serverErr("could not save step order", err)
	}
	return nil
}

// resolveStepOrder replaces each new_IDX token in order with the id that row was inserted as (dropping rows
// that were skipped), appends inserted ids order lacks in row-index order, and returns the normalized order.
func resolveStepOrder(order string, newIDs map[string]int) string {
	if order != "" {
		parts := strings.Split(order, ",")
		kept := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if idx, ok := strings.CutPrefix(p, "new_"); ok {
				if id, ok := newIDs[idx]; ok {
					kept = append(kept, strconv.Itoa(id))
				}
			} else if p != "" {
				kept = append(kept, p)
			}
		}
		order = strings.Join(kept, ",")
	}
	inOrder := map[string]bool{}
	for p := range strings.SplitSeq(order, ",") {
		inOrder[strings.TrimSpace(p)] = true
	}
	for _, idx := range sortedRowIdxs(newIDs) {
		if id := strconv.Itoa(newIDs[idx]); !inOrder[id] {
			if order != "" {
				order += ","
			}
			order += id
		}
	}
	return normalizeOrder(order)
}

// normalizeOrder trims each id in a comma-separated step order and drops empty entries.
func normalizeOrder(s string) string { /* body of today's closure, verbatim */ }
```

Why this is equivalent:
- Today the append loop walks every parsed index and skips the ones that weren't inserted. `sortedRowIdxs(newIDs)` yields exactly the inserted ones, in the same comparator order.
- Returning `normalizeOrder(order)` is safe because `normalizeOrder` is idempotent and today's only later uses are `normalizeOrder(stepOrder)`.
- Appended ids are **already deterministic** on `main`: `sortedRowIdxs` came in with #507 and is pinned by `TestIntegration_RecordsWrites_SaveFormDefNewRowOrder`. B4#1's "deterministic order" note is stale and needs no change.

**7. Add `saveFormSettings`.** Move today's three form-level blocks (record/instrument types, serial format #450, recurrence #447) into it **verbatim and in the same order**, with `r.FormValue` unchanged. Only the exits change:
- `abort = func() { http.Error(w, "serial prefix must be 50 characters or fewer", http.StatusBadRequest) }; return errTxAbort` → `return statusErr(http.StatusBadRequest, "serial prefix must be 50 characters or fewer")`
- `abort = func() { http.Error(w, "recurrence must be a whole number of days, 1 or more", http.StatusBadRequest) }; return errTxAbort` → `return statusErr(http.StatusBadRequest, "recurrence must be a whole number of days, 1 or more")`
- `abort = func() { serverError(w, "could not save record types", err) }` → `return serverErr("could not save record types", err)`. Do the same for `"could not save serial format"` and `"could not save recurrence"`.
- End with `return nil`.

Signature: `func saveFormSettings(ctx context.Context, svc *records.Service, r *http.Request, formID int) error`. Doc comment: `// saveFormSettings saves the form-level types, serial format (#450) and recurrence (#447), each only when it differs from the original_* value the page loaded with.`

### `arx_go/form_def_test.go` (new, untagged unit tests)

See Test plan §3.

### `arx_go/records_writes_integration_test.go`

Add the characterization tests from Test plan §2 under the `// ── SaveFormDef ──` section.

## Test plan

### 1. Coverage audit (existing)

| Test | Covers |
|---|---|
| `forms_integration_test.go` `TestIntegration_SaveFormDef_UpdatesStepSkipsUnchangedAndReordersWithNewRow` | parameter edit; unchanged step skipped (updated_at sentinel); new row; `new_0` substituted in step_order |
| `forms_integration_test.go` `TestIntegration_SaveFormDef_DoesNotAlterLockedRecordSnapshot` | step update leaves a locked record's snapshot alone |
| `records_writes_integration_test.go` `TestIntegration_RecordsWrites_SaveFormDef` | update of several fields with `""` → NULL; history `changed_by`; heading with blank param kept; blank data row (param `"  "`) skipped and its `new_b` token dropped; record_types changed / instrument_types `""` → NULL |
| `records_writes_integration_test.go` `TestIntegration_RecordsWrites_SaveFormDefNewRowOrder` | 12 new rows inserted in numeric index order; ids not in order appended in that order |
| `records_writes_integration_test.go` `TestIntegration_RecordsWrites_SaveFormDefIsAtomic` | a SetFormTypes failure → 500 and everything rolled back |
| `nonparts_request_test.go` (bad path id table) | bad `{id}` → 404 |
| `review_lane_bugs_test.go` `TestSortedRowIdxs` | index sort |

Uncovered branches:
- Not every field is mapped: pf_type, default_result, hide, category, sheet_name, instrument_types, format and comment are never asserted, on update or insert.
- type `""`/`"0"` equality; hide trim (submitted only); existing-step values untrimmed; new-row values trimmed; non-numeric new-row type.
- step_order normalization (spaces/empty tokens); new ids missing from a non-empty order; the no-op skip when the normalized order is unchanged; blank step_order with new rows.
- record_types skip when unchanged; trimming.
- Serial format: save, pad clamp, 51-char → 400 + rollback, skip when unchanged, omitted fields.
- Recurrence: save, clear → NULL, 400s + rollback, skip when unchanged.
- Error bodies for UpdateStep/InsertStep failures.

### 2. Characterization tests (integration, local docker container, must pass on unchanged code)

Add them to `records_writes_integration_test.go` and use `recForm` + `wCleanupForm(t, h, f.formID, false)` + `wPost` + `wScan` + `repExec`. Because the form-level columns have no `updated_at`, prove each "skip" like this: first set the DB to value X, then post submitted = original = Y ≠ X, then assert the DB still holds X.

Run with: `docker compose -f SQL/compose.yml up -d --wait db`, then `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration -run 'SaveFormDef' ./arx_go/...`.

1. **`TestIntegration_SaveFormDef_UpdateWritesAllFields`**
   - Post all 15 `<field>_<s2>` with distinct values and every `original_*_<s2>` = `"o"`. Use `type_` = `"2"`, `parameter_` = `" P2 "`, `hide_` = `" H "` and `spec_nom_` = `""`.
   - Assert every column: parameter `" P2 "` (untrimmed), hide_formula `"H"` (trimmed), type 2, spec_nom NULL, and the other 11 values exactly as posted.
2. **`TestIntegration_SaveFormDef_SkipEdges`**
   - s2: post `type_`=`""` with `original_type_`=`"0"`; `hide_`=`" HX "` with `original_hide_`=`"HX"`; `parameter_` = `original_parameter_` = `"Ghost"`.
   - Assert s2's parameter is still `"Output Voltage"` and s2 has 0 `form_row_history` rows.
   - s3 (sanity): one differing field → it is updated.
3. **`TestIntegration_SaveFormDef_InsertWritesAllFieldsTrimmed`**
   - `new_row[0]`: all 15 fields, each padded with spaces; `type` = `" 2 "`. Assert type 2 and every column trimmed.
   - `new_row[1]`: type `"abc"`, parameter `""` → not inserted.
   - `new_row[2]`: type `"abc"`, parameter `"Q"` → inserted with type 0.
4. **`TestIntegration_SaveFormDef_StepOrderEdges`**
   - Post `step_order` = `" <s3> , ,new_5, <s1>,<s2> "` with rows `new_row[5]` and `new_row[7]` (7 is not in the order).
   - Assert test_order = `s3,id5,s1,s2,id7`.
5. **`TestIntegration_SaveFormDef_StepOrderUnchangedNotWritten`**
   - `repExec` test_order to `"<s1>, <s2>,<s3>"` (raw space).
   - (a) Post no step_order and no new rows → the raw value survives.
   - (b) Post `step_order` = `"<s1>,<s2>,<s3>"` → the raw value still survives (normalized compare skipped the write).
6. **`TestIntegration_SaveFormDef_BlankStepOrderWithNewRows`**: **locks in a latent bug (Open question 3).**
   - Post no step_order and one new row.
   - Assert test_order = just the new id, so s1–s3 drop out of the order.
7. **`TestIntegration_SaveFormDef_FormTypes`**
   - Post `record_types` = `original_record_types` = `"Z"` → DB stays `"New Release,Re-Test"`.
   - Post `" Z "` with original `"Z"` → still unchanged (trim).
   - Post `instrument_types` `"Scope"` with original `""` → saved.
8. **`TestIntegration_SaveFormDef_SerialFormat`**
   - Prefix `"SK-"`/pad `"4"` with originals `""`/`"0"` → saved.
   - Pad `"-3"` → 0; `"99"` → 20; `"abc"` → 0.
   - Skip when unchanged: DB `'SK-'`/4, post `"ZZ-"`/`"7"` with the same originals → DB unchanged.
   - 51-char prefix plus a step parameter change → 400, body `"serial prefix must be 50 characters or fewer\n"`, step change rolled back.
   - **Locks in a quirk (Open question 4):** DB `'SK-'`/4, post with no serial fields at all → DB `''`/0.
9. **`TestIntegration_SaveFormDef_Recurrence`**
   - `"30"` with original `""` → 30.
   - `""` with original `"30"` → NULL.
   - Skip when unchanged: DB 45, post `" 30 "` with original `"30"` → still 45.
   - `"0"` and `"abc"` → each 400 with body `"recurrence must be a whole number of days, 1 or more\n"`, and an accompanying step change rolled back.
10. **`TestIntegration_SaveFormDef_ErrorBodies`**
    - Existing-step `parameter_` of 300 chars (VARCHAR(255)) → 500, body `"could not save step\n"`.
    - New-row parameter of 300 chars → 500, body starts with `"could not insert new step: "`. **Locks in shape (C) (Open question 2).**

### 3. Red tests (`arx_go/form_def_test.go`, untagged)

First add compiling stubs to `form_def.go` that return zero values: `resolveStepOrder` → `""`, `stepDefFrom` → `records.StepDef{}`, `parseNewRows` → `nil`. Write the tests and watch them fail. Then implement. Each test fails today because the stub returns the zero value.

- **`TestResolveStepOrder`** (table). Asserts:
  - `("5, new_1 ,,7", {"1":10})` → `"5,10,7"`
  - `("5,new_9", {})` → `"5"` (skipped row dropped)
  - `("5", {"10":30,"2":20})` → `"5,20,30"` (append in numeric index order)
  - `("", {"0":9})` → `"9"`
  - `("9", {"0":9})` → `"9"` (no duplicate)
  - `(" 5 ,, 7 ", nil)` → `"5,7"`
- **`TestStepDefFrom`**. Asserts:
  - A getter over a map of all 15 distinct values fills each `StepDef` field from the right name.
  - Type `"2"` → 2, `""` → 0, `"abc"` → 0, `"99999999999999999999"` → 0.
  - `" x "` stays untrimmed.
- **`TestParseNewRows`**. Asserts:
  - `new_row[0][parameter]`=`" P "` → `rows["0"]["parameter"]=="P"`.
  - `new_row[3]` and a non-`new_row` key → ignored.
  - `new_row[2][type]` with an empty value slice → `rows["2"]["type"]==""`, entry present.
  - `new_row[4][bogus]` → `rows["4"]` exists.

### 4. Manual-only

- Edit a form definition in the browser: change one field on a data row and on a heading row, add a heading and a data row, leave one new row blank, drag to reorder, save. Check that the def view's order and values are right, the blank row is absent, and the history shows your username.
- Change serial prefix/pad, recurrence and record/instrument types. Save, reopen the editor and check the values persisted.
- Save with nothing changed → redirect to `/forms/{id}/def`, and the form history shows no new entries.

## Verify

`go build ./...`, `go vet ./...`, `go test ./...` (repo root), plus the integration suite against the local container (command in §2). All existing SaveFormDef tests plus §2 and §3 must pass.

## Resolved decisions (2026-12-19). These override the plan body where they differ.

**Boundary helper (from G3).** The shared contract lives in `docs/plans/524-3-saveresults-split.md` under "Resolved decisions". Substitutions in this plan:
- `statusErr(http.StatusBadRequest, msg)` → `badRequest(msg)`
- `serverErr(msg, cause)` is the G3 function, so it needs no change
- `fail(w, err, "could not save steps")` → `fail(w, r, err, "could not save steps")`
- Shape (C) is gone (Q2 below).

**Q1: (b) sort the UpdateStep ids ascending.** In `saveChangedSteps`, the loop becomes `for _, id := range slices.Sorted(maps.Keys(stepIDs)) {`. `maps` and `slices` are already imported.
- Add to test §2.2 (post-change assertion, not red: map order is random, so the pre-change failure isn't reliable). Change both s3 and s2 in one post. Assert that `form_row_history` rows for this post are ordered by `form_row_id` ascending when sorted by history `id` (s2's row id < s3's row id).
- Read `form_row_history`'s DDL in `SQL/` for the PK and FK column names first. If the history rows can't be ordered by insert, use the `changed_at` timestamp only if it is per-statement (`clock_timestamp`). If neither works, drop this assertion and note it in the PR.

**Q2: (b) the InsertStep failure becomes `serverError`.** In `insertNewSteps`: `return nil, serverErr("could not insert new step", err)`.
- §2.10's second bullet becomes a **red test** (`TestIntegration_SaveFormDef_ErrorBodies` new-row case). Assert 500 and body exactly `"could not insert new step\n"`. It fails today because the body carries the driver text.

**Q3: (b) fix the blank `step_order` with new rows. New rows append to the stored order.** Restructure `saveStepOrder`. Statement order is unchanged: still `GetFormHeader`, then a conditional `SetFormTestOrder`.
```go
func saveStepOrder(ctx context.Context, svc *records.Service, formID int, order string, newIDs map[string]int) error {
	if order == "" && len(newIDs) == 0 {
		return nil
	}
	current, err := svc.GetFormHeader(ctx, formID)
	if err != nil && err != sql.ErrNoRows { // a missing form reads as an empty order
		return serverErr("could not read step order", err)
	}
	if order == "" {
		order = current.TestOrder // no order posted: new rows append to the stored one
	}
	order = resolveStepOrder(order, newIDs)
	if order == normalizeOrder(current.TestOrder) {
		return nil
	}
	if err := svc.SetFormTestOrder(ctx, formID, order); err != nil {
		return serverErr("could not save step order", err)
	}
	return nil
}
```
- Update the doc comment: `// saveStepOrder saves the editor's step order, with new_IDX tokens resolved, when one was posted or rows were added and it differs from the stored order. With no order posted, new rows append to the stored order. Same tx: new steps and the order that shows them commit together.`
- §2.6 becomes a **red test** `TestIntegration_SaveFormDef_BlankStepOrderWithNewRows`. Post no step_order and one new row, then assert `test_order` = `s1,s2,s3,<newid>` (`wOrder(f.s1, f.s2, f.s3)` + new id). It fails today with just the new id.

**Q4: (b) fix it. Save the serial format only when the serial fields are posted.** In `saveFormSettings`, wrap the whole serial-format block (prefix and pad parse, the 50-char 400, and the compare-and-save) in `if r.Form.Has("serial_prefix") || r.Form.Has("serial_pad") {`. Update its comment to `// Update the form's serial-number format if posted and changed (#450).`
- §2.8's last bullet becomes a **red test**: DB `'SK-'`/4, then post with no serial fields at all. The DB stays `'SK-'`/4. It fails today because the DB becomes `''`/0.

**CHANGELOG:** Q2–Q4 are behaviour changes. The batch entry gets a `### Fixed` part covering them: SaveFormDef no longer drops existing steps from the order when the order is missing, no longer resets the serial format when its fields are absent, and logs insert errors instead of echoing them.

## Open questions (resolved above)

1. **UpdateStep order is Go map order** (non-deterministic). Options:
   - (a) Keep iterating the map, identical to today.
   - (b) Sort ids ascending.

   **Recommend (a):** the issue says the statement order stays unchanged. The plan is written for (a).
2. **The InsertStep failure sends the raw driver error to the client** (`"could not insert new step: "+err.Error()`, not logged), unlike the `serverError` convention (#110). Options:
   - (a) Keep it (no behaviour change) and file a follow-up.
   - (b) Switch to `serverErr("could not insert new step", err)`.

   **Recommend (a).** The plan is written for (a).
3. **A blank `step_order` with new rows replaces `test_order` with only the new ids** (existing steps drop out of the order). Only reachable if the editor JS fails to fill `step_order`. Options:
   - (a) Keep it, lock it in with characterization test §2.6, and file a follow-up.
   - (b) Fix it here.

   **Recommend (a):** it's a behaviour change, so out of scope.
4. **A POST without serial fields resets the serial format to `''`/0**, because pad `"0"` ≠ the missing original `""`. The template always posts both fields, so only non-template clients hit it. Options:
   - (a) Keep it and lock it in (§2.8).
   - (b) Fix it.

   **Recommend (a).**
