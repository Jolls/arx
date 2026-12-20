# #524 G1: records types (Scope item 1)

Pure type consolidation, with no behaviour change. Every `arx_go/models` type moves to `internal/records`, the twins are merged, B4#8's view-struct copies are removed, and `arx_go/models` is deleted.
Not in G1: the stepexpr/mathexpr/timeline/yield/diff moves (G2), the phase splits (G3–G5), and B4#7's dead-code and `parseIDList` rewrite (not in #524's scope).

## Renames that G2–G5 implementers must apply to their plans

| Before | After |
|---|---|
| `models.X` (every trmodels type and func) | `records.X`, same name, except the rows below |
| `models.TestRecord` | `records.Record`, now `type Record dbq.GetRecordRow`. Field renames: `PartNumberID`→`PartID`, `SerialNumberPN`→`SubjectPartNumber`, `SerialNumberDesc`→`SubjectPnDescription`. `FormRevision` is dropped (it was never populated from a read). |
| `models.TestRecord.FormRevLabel()` | `records.Listed.FormRevLabel()` |
| `records.FormHeader` alias plus `testForm()` | `records.TestForm`, now `type TestForm dbq.GetFormHeaderRow`. `GetFormHeader` returns it. The unused `IsActive` field is dropped. `testForm()` is deleted. |
| `testRecord()` | deleted: `GetRecord` returns `records.Record` |
| old `records.ResultRow` (= `dbq.ListRecordResultsRow`) | `records.TestResult` (an alias of the same dbq row) |
| `models.TestResult` fields `TestID`, `RecordID`, `PFType` | `FormRowID`, `FormRecordID`, `PfType` |
| `models.ResultRow` (render row) | `records.ResultRow`. The name is reused for the render row. |
| `records.EventResult` plus `models.RecordResultSnapshot` | `records.RecordResultSnapshot`, now `type RecordResultSnapshot dbq.ListRecordEventResultsRow`. `TestID` becomes `FormRowID`. |
| `records.Listed` (hand struct) | `type Listed dbq.ListScopedRecordsRow`. `SubjectPNDescription` becomes `SubjectPnDescription`. |
| `BOMPart` (main) | `records.BOMPart` (`.PartNumberID`→`.ID`) |
| `formPN`, `formPNList` | `records.PartOption` via `h.records().ListFormPartOptions` |
| `models.SupplierAttachment` | `attachments.CompanyAttachment` (`.SupplierAttachmentID`→`.ID`) |
| `TestStep`, `StepDef`, `ResultDef`, `RecordEvent`, `records.Event` | Unchanged apart from the package (see Open questions Q1) |

## Step 0: characterization tests first
Add the tests in Test plan §2 against the unchanged code, then run `go test ./arx_go/ ./arx_go/models/`. They must pass before any other edit.

## Step 1: `internal/records/records.sql`
In `ListFormRecords`, change the select-list tail from `..., is_locked, is_approved, form_revision` to
`..., is_locked, is_approved, form_revision, form_id, ''::text AS form_part_number, ''::text AS form_description`.
Leave FROM, WHERE and ORDER BY unchanged. Then run `sqlc generate` from the repo root.
- Verify that `dbq.ListFormRecordsRow` now ends with `FormID int; FormPartNumber string; FormDescription string`, in the same field order and types as `dbq.ListScopedRecordsRow`. The generic `listedFrom` below compiles only if they match.

## Step 2: `internal/records/records.go`
- In the type block (lines 41–55):
  - Delete `FormHeader = dbq.GetFormHeaderRow`.
  - Replace `ResultRow = dbq.ListRecordResultsRow` with `TestResult = dbq.ListRecordResultsRow // snapshot columns freeze the step definition at record time (#487)`.
- Replace the `Record` struct (lines 68–79) with:
  ```go
  // Record is one form_record with NULL text flattened to "".
  type Record dbq.GetRecordRow
  ```
- Replace the `Listed` struct (lines 81–92) with:
  ```go
  // Listed is one row of a records table. FormPartNumber / FormDescription are only set for the
  // cross-form (Part/Lot/Unit) tables.
  type Listed dbq.ListScopedRecordsRow
  ```
- Delete the `EventResult` struct (lines 107–113). It is replaced by `RecordResultSnapshot` in types.go.
- Change `GetFormHeader` to return `(TestForm, error)`, with the body `r, err := s.q.GetFormHeader(ctx, id); return TestForm(r), err`.
- Change the `GetRecord` body to `r, err := s.q.GetRecord(ctx, id); if err != nil { return Record{}, err }; return Record(r), nil`.
- Change the `ListFormRecords` body to `rows, err := s.q.ListFormRecords(ctx, formID); if err != nil { return nil, err }; return listedFrom(rows), nil`.
- In `ListScopedRecords`, replace the `out := make…` loop and its return with `return listedFrom(rows), nil`.
- Add the following below `ListScopedRecords`:
  ```go
  // listedFrom converts either records-table query's rows (same columns) to Listed.
  func listedFrom[R dbq.ListFormRecordsRow | dbq.ListScopedRecordsRow](rows []R) []Listed {
  	out := make([]Listed, len(rows))
  	for i, r := range rows {
  		out[i] = Listed(r)
  	}
  	return out
  }
  ```
- Change `ListResults` to return `([]TestResult, error)`.
- Change `ListEventResults` to return `([]RecordResultSnapshot, error)`, with the loop body `out[i] = RecordResultSnapshot(r)`.
- Change the `InsertEventResult` parameter to `e RecordResultSnapshot`. The body is unchanged because the field names are identical.

## Step 3: new `internal/records/types.go`
Move every declaration of `arx_go/models/trmodels.go` here verbatim (`package records`), except as follows:
- `TestForm` becomes `type TestForm dbq.GetFormHeaderRow`. Replace the field comments with one doc comment: "TestForm is a form with its part's number/description (GetFormHeader). Revision counts releases (0 = never released, "Draft", #260); SerialPrefix/SerialPad shape the suggested serial (#450); RecurrenceDays nil = not recurring (#447)." Keep its methods `OrderedTestIDs`, `InstrumentTypeList` and `RecordTypeList` unchanged.
- Delete the `TestRecord` struct. Keep its `OrderedTestIDs` method with receiver `(r *Record)`.
- Keep the `FormRevLabel` body, with receiver `(l Listed)` and `l.FormRevision`.
- Drop the `TestResult` struct, which is now the alias in records.go.
- `RecordResultSnapshot` becomes `type RecordResultSnapshot dbq.ListRecordEventResultsRow` and keeps its doc comment and its `PF()` method.
- `RecordEvent`'s doc says "on a Record" in place of "on a TestRecord".
- `TestStep`, `ResultRow` and its methods, `SnapshotDiffRow`, `ComputePassFail`, `decimalNumberRE`, `DecimalNumber`, `ListOptions`, `parseIDList` and `trim` move unchanged.
- Imports: `regexp`, `strconv`, `strings`, `time`, `arx/internal/dbq`.

## Step 4: new `internal/records/types_test.go`
Move `arx_go/models/trmodels_test.go` here (`package records`) with no edits, plus `TestFormRevLabel` from §2 with `TestRecord{FormRevision: x}` changed to `Listed{FormRevision: x}`.

## Step 5: arx_go Go edits
In every file below, replace the `"arx/arx_go/models"` import with `"arx/internal/records"`, or delete it where records is already imported. Then make these replacements in order:
1. `models.TestRecord` becomes `records.Record`.
2. Every other `models.` becomes `records.`.
3. The per-file edits listed below.

### record_view.go
- Delete `testForm` (lines 19–27) and `testRecord` (lines 29–39).
- `recordDueStatus(rec records.Record)`.
- In `stepFromResult(tid int, res *records.TestResult)`, set `PFType: res.PfType`.
- RecordsList: rename `hdr` to `form` on the GetFormHeader line and delete `form := testForm(hdr)`.
- RecordsRows and scopedRecordsRows. B4#8 has two parts:
  - Add these package-level declarations above `RecordsRows`:
    ```go
    // recordRow is one row of the form records table (RecordsRows); scopedRecordRow adds the form.
    type recordRow struct {
    	ID           int    `json:"id"`
    	PartNumberID int    `json:"pnId"`
    	SN           string `json:"sn"`
    	SNPN         string `json:"snPN"`
    	SNDesc       string `json:"snDesc"`
    	Date         string `json:"date"`
    	Type         string `json:"type"`
    	Status       string `json:"status"`
    	FormRev      string `json:"formRev"`
    }

    // recordRowFrom is a listed record's records-table row.
    func recordRowFrom(l records.Listed) recordRow {
    	rec := recordRow{ID: l.ID, PartNumberID: l.PartID, SN: l.SerialNumber, SNPN: l.SubjectPartNumber,
    		SNDesc: l.SubjectPnDescription, Type: l.RecordType, Status: recordStatus(l.IsLocked, l.IsApproved),
    		FormRev: l.FormRevLabel()}
    	if l.RecordDate != nil {
    		rec.Date = l.RecordDate.Format("2006-01-02 15:04")
    	}
    	return rec
    }
    ```
  - In `RecordsRows`:
    - Delete the local `type row struct`.
    - Change `out := make([]row, 0)` to `out := make([]recordRow, 0)`.
    - The loop body becomes `out = append(out, recordRowFrom(l))`.
  - Change `scopedRecordRow` to the following and keep its doc comment:
    ```go
    type scopedRecordRow struct {
    	recordRow
    	FormID    int    `json:"formId"`
    	FormLabel string `json:"formLabel"` // "<form part number> — <form description>"
    }
    ```
  - In the `scopedRecordsRows` loop, replace the `rec := scopedRecordRow{…}` statement and its `if l.RecordDate != nil {…}` block with `rec := scopedRecordRow{recordRow: recordRowFrom(l), FormID: l.FormID}`. Keep the `FormLabel` lines.
- `loadRecordResults`: the return type is `map[int]*records.TestResult`.
- Replace `testResults` (doc comment and body) with:
  ```go
  // testResults keys a record's result rows by form_row_id.
  func testResults(rows []records.TestResult) map[int]*records.TestResult {
  	results := map[int]*records.TestResult{}
  	for _, r := range rows {
  		results[r.FormRowID] = &r
  	}
  	return results
  }
  ```
  Go 1.22+ gives each iteration its own `r`, so this keeps the per-row copy.
- RecordDetail:
  - `rec, err :=` becomes `record, err :=`. Delete `record := testRecord(rec)`.
  - In the var block, `hdr records.FormHeader` becomes `form records.TestForm`.
  - The closure `hdr, err = h.records().GetFormHeader(...)` becomes `form, err = ...`.
  - Delete `form := testForm(hdr)`.
- RecordPrint and EditRecord: `rec, err :=` becomes `record, err :=` and the `record := testRecord(rec)` line is deleted. `hdr, err :=` becomes `form, err :=` and the `form := testForm(hdr)` line is deleted.
- EditRecord `pageCtx`: `record.SerialNumberPN` becomes `record.SubjectPartNumber` and `record.SerialNumberDesc` becomes `record.SubjectPnDescription`.
- In `loadRecordTrace`, replace every `record.PartNumberID` with `record.PartID`.

### record_write.go
- Delete the `BOMPart` type (lines 35–40).
- NewRecord:
  - `hdr`→`form` rename, and delete the `testForm` line.
  - Replace the `var bomParts []BOMPart` block (the comment plus lines 61–66) with:
    ```go
    // BOM lookup: parts listed under the form's own part number in PL. Best-effort: an error leaves the picker empty.
    bomParts, _ := h.records().ListBOMParts(r.Context(), form.PartNumberID)
    ```
- CreateRecord:
  - `hdr`→`form` rename, and delete the `testForm` line.
  - The `rec` literal becomes `records.Record{ID: newID, FormID: formID, SerialNumber: serialNumber, SubjectPartNumber: snPN, SubjectPnDescription: snDesc, RecordType: recordType, InstrumentType: instrumentType, RecordDate: &recordDate, TestOrder: form.TestOrder}`.
- `materializeRecordSteps(ctx, svc, record *records.Record, form *records.TestForm)`.
- SaveResults:
  - `got, err :=` becomes `record, err :=`. Delete `record := testRecord(got)`.
  - `hdr, err :=` becomes `form, err :=`. Delete `form := testForm(hdr)`.
  - `map[int]records.ResultRow{}` becomes `map[int]records.TestResult{}`.
  - `noSnapshot := func(x records.TestResult) bool`.
- ResyncRecord: the same `got`→`record` and `hdr`→`form` edits.
- In the whole file, replace every `record.PartNumberID` with `record.PartID` (8 sites: lines 474, 486, 547, 565, 612, 619, 625, 632). Leave `form.PartNumberID` unchanged.

### record_lifecycle.go (snapshotRecordResults, orderedResultIDs, loadEventSnapshots, diffSnapshot)
- snapshotRecordResults:
  - `rec, err :=` becomes `record, err :=`.
  - `hdr, err := svc.GetFormHeader(ctx, rec.FormID)` becomes `form, err := svc.GetFormHeader(ctx, record.FormID)`.
  - `loadSteps(ctx, svc, rec.FormID)` becomes `record.FormID`.
  - Line 190 becomes `results := testResults(rows)`.
  - The `byTest` literal uses `FormRowID: r.FormRowID`, and `byTest[s.TestID]` becomes `byTest[s.FormRowID]`.
  - `orderedResultIDs(rec.TestOrder, …)` becomes `record.TestOrder`.
  - The insert loop body becomes `s := byTest[tid]; s.EventID = eventID; if err := svc.InsertEventResult(ctx, s); err != nil { return err }`.
- orderedResultIDs: `(&records.Record{TestOrder: testOrder}).OrderedTestIDs()`.
- loadEventSnapshots: replace the loop with `for _, s := range rows {` and delete the `s := records.RecordResultSnapshot{…}` line.
- diffSnapshot: `p.TestID` becomes `p.FormRowID` and `row.TestID` becomes `row.FormRowID`.

### records_eval.go
- `got, err :=` becomes `record, err :=`. Delete `record := testRecord(got)`.
- In the var block, `hdr records.FormHeader` becomes `f records.TestForm`, and the closure `hdr, err =` becomes `f, err =`.
- Delete `f := testForm(hdr)`.
- `resultsUseQueries(rows []records.TestResult)`.

### steps_api.go
- `APIStepsResolve`:
  - `c.record = &records.Record{RecordType: req.Record.Type, SubjectPartNumber: req.Record.PN, SerialNumber: req.Record.SN, SubjectPnDescription: req.Record.PNDesc, RecordDate: req.Record.Date}`.
- `previewContext`:
  - `hdr, err :=` becomes `f, err :=`. Delete `f := testForm(hdr)`.
  - In the var block, `rec records.Record` becomes `record records.Record` and `rows []records.ResultRow` becomes `rows []records.TestResult`.
  - The closure `rec, err =` becomes `record, err =`.
  - `rec.FormID != formID` becomes `record.FormID != formID`.
  - Delete `record := testRecord(rec)`.

### stepexpr.go
- recordToken: `record.SerialNumberPN` becomes `record.SubjectPartNumber` and `record.SerialNumberDesc` becomes `record.SubjectPnDescription`.

### forms.go
- Delete `formPN` and `formPNList` (lines 109–128). Both `h.formPNList(r.Context())` calls become `h.records().ListFormPartOptions(r.Context())`.
- copyFormSteps: `src, err :=` becomes `form, err :=`. Delete `form := testForm(src)`.
- NewForm: rename `rows, err := h.records().ListSourceForms(...)` to `sourceForms, err := ...` and delete the `var sourceForms` loop. The `"SourceForms": sourceForms` entry stays.
- DuplicateForm: `hdr`→`form` rename, and delete the `testForm` line.

### form_def.go, records_failure_modes.go, records_yield.go, test_report.go
- Each GetFormHeader site: rename `hdr` to `form` on the GetFormHeader line and delete `form := testForm(hdr)`. The sites are form_def.go:31/40 and 278/287, records_failure_modes.go:37/46, records_yield.go:91/100 and test_report.go:22/31.
- form_def.go:575 (`current`) is unchanged.

### reports.go, render_records.go, templatefuncs.go
- Only the `models.`→`records.` swap.

### suppliers.go
- Drop the models import. `attachments` is already imported.
- SupplierDetail: `var primaryAtt *attachments.CompanyAttachment`, and the body becomes `if a, err := …; err == nil { primaryAtt = &a }`.
- renderSupplierAttachments:
  - Rename `rows, err :=` to `atts, err :=`.
  - Delete `var atts []models.SupplierAttachment` and the `atts = append(…)` line. Keep the nextOrderID loop, which now ranges over `atts` with variable `row`.
  - `var editingAtt *attachments.CompanyAttachment`.
  - `strconv.Itoa(atts[i].ID) == editID`.

### Test files
Apply the import change and the `models.` swaps (step 5 steps 1–2) to helpers_tr_test.go, records_history_test.go, records_one_set_test.go, render_records_test.go, stepexpr_test.go and templates_parse_test.go. Then:
- helpers_tr_test.go:161: `PFType: "range"` becomes `PfType: "range"`. This is the TestResult literal; line 166 is TestStep and stays.
- records_history_test.go:
  - `snap` literal: `TestID:` becomes `FormRowID:`.
  - Line 23: `row.TestID` becomes `row.FormRowID`.
  - Lines 66–67: `TestID:` becomes `FormRowID:`.
- `records.Record` literals: `SerialNumberPN:` becomes `SubjectPartNumber:` in records_one_set_test.go:70, render_records_test.go:58 and stepexpr_test.go:134.
- stepexpr_test.go:265–266: `TestID:` becomes `FormRowID:`.
- The new §2 tests: apply the "after G1" literal edits noted there.
- attach_link_test.go:126: map key `"SupplierAttachmentID"` becomes `"ID"`.

## Step 6: templates (exact field renames)
- records/records_show.html, records/record_edit.html, records/record_print.html. Use replace_all per file:
  - `.Record.PartNumberID` becomes `.Record.PartID`. Sites: show:33×2, 34×2; edit:17×2, 18×2.
  - `.Record.SerialNumberPN` becomes `.Record.SubjectPartNumber`. Sites: show:33×2, 342; edit:17×2; print:5, 37.
  - `.Record.SerialNumberDesc` becomes `.Record.SubjectPnDescription`. Sites: show:100; print:31×2.
- records/record_new.html:25, records/form_new.html:23, records/form_duplicate.html:30: `{{.PartNumberID}}` becomes `{{.ID}}`.
- suppliers/supplier_attachments.html: `.SupplierAttachmentID` becomes `.ID` at lines 52, 68, 73 and 77, and `.EditingAtt.SupplierAttachmentID` becomes `.EditingAtt.ID` at line 101.
- shared/audit_log.html:2: the comment `[]models.RecordEvent` becomes `[]records.RecordEvent`.
- Nothing else changes. `TestForm`, `TestStep`, `ResultRow` and the `TestResult` fields that templates read (`Result`, `Comment`, `UpdatedAt`) keep their names.

## Step 7: delete and clean up
- Delete arx_go/models/supplier.go, trmodels.go and trmodels_test.go, which removes the directory.
- static/records/app.js:51: the comment `(models/trmodels.go)` becomes `(internal/records/types.go)`.
- `git grep -n "arx_go/models\|models\.Test\|formPN\|testForm(\|testRecord("` must return nothing outside docs/ and CHANGELOG.
- CHANGELOG: no entry in G1. #524 gets one entry for the whole PR.

## Verify
1. `sqlc generate`, then `git diff --stat internal/dbq`. Only records.sql.go may change (the ListFormRecords row and scan).
2. `go build ./...`, `go vet ./...`, `go test ./...` (repo root).
3. Integration tests against the local container (CLAUDE.md): `docker compose -f SQL/compose.yml up -d --wait db`, then `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration ./arx_go/...`, then `down`.

## Test plan

### 1. Coverage audit (existing)
- **Moved methods.** arx_go/models/trmodels_test.go: TestParseIDList, TestOrderedTestIDs, TestComputePassFail, TestEffectiveValue, TestEffectiveParameter, TestEffectiveSpec, TestCalcPF. These move to types_test.go.
- **Record templates.**
  - render_records_test.go: TestRecordsShowMainCell_*, TestRecordPrintMainCell_*, TestRecordsShowAuditLog_RenderUnchanged, TestAuditLogPartial_FormEvents, TestAuditLogPartial_ResultsColumn.
  - records_one_set_test.go: TestRecordPages_HeadAndScript, TestRecordPages_DateHelpers, TestRecordPages_InCoreSet, TestRecordPrint_ViaRenderPrint.
  - templates_parse_test.go: TestYieldTemplateRenders.
- **Snapshot diff.** records_history_test.go: TestDiffSnapshot_*.
- **Step engine and records.** stepexpr_test.go: TestResolveStep_* (record/form tokens, recordStepSet, recordStepCtx), TestApplyResolved, TestStepLabel. helpers_tr_test.go: TestStepFromResult.
- **Suppliers.**
  - templates_parse_test.go: TestPurchasingPagesRender (supplier_detail without PrimaryAtt).
  - attach_link_test.go: TestAttachSites_HrefAndLabel and TestAttachSites_OneRule (supplier_detail and supplier_attachments with map data).
  - attachments_integration_test.go: TestIntegration_SupplierAttachments_ListUpdateDelete.
  - route_budget_test.go: supplier detail row.
- **Integration (records).**
  - records_reads_integration_test.go:
    - Pages: RecordDetail, RecordDetailNullColumns, RecordPrintAndEdit, NewRecord, FormPickers, FormDefPages, TestReport.
    - Records-table JSON: RecordsRows, RecordsRowsNullColumns and ScopedRecords. These pin the `pnId/snPN/snDesc/formRev/formId/formLabel` JSON keys and the "Rev 2" / "" / "Draft" labels.
  - records_writes_integration_test.go: CreateRecordMaterializes, CompletionSnapshotOrder, ResyncRecord, DuplicateRecord, SaveFormDef, CreateForm.
  - Other suites: records_lock_integration_test.go, due_dates_integration_test.go, steps_api_integration_test.go (StepsResolve_EditPageLive, _DefinitionPreview).

### 2. Characterization tests (new; must pass on unchanged code; none lock in a bug)
Shared values:
- `day := time.Date(2026, 5, 25, 9, 0, 0, 0, time.UTC)`, `unit := 8501`, `pass := true`.
- `form := models.TestForm{ID: 6001, PartNumberID: 3001, PartNumber: "FORM-1001", Description: "Drone ATP", RecordTypes: "New Release,Re-Test", InstrumentTypes: "ModelA,ModelB", Revision: 2}`.
- `rec := models.TestRecord{ID: 7001, FormID: 6001, PartNumberID: 3005, SerialNumber: "SN-42", SerialNumberPN: "ASM-1001", SerialNumberDesc: "Skyrunner Standard Drone", RecordType: "Re-Test", InstrumentType: "ModelA", Notes: "bench 2", UnitID: &unit, RecordDate: &day}`. After G1 it is `records.Record{… PartID: 3005, SubjectPartNumber: …, SubjectPnDescription: …}`.
- `step := &models.TestStep{ID: 11, FormID: 6001, Parameter: "Output Voltage", Specification: "1-10 V", SpecMin: "1", SpecMax: "10", SpecUnits: "V", PFType: "range", Category: "CAT-E", SheetName: "Sheet-1", StepComment: "cmt-11"}`.
- `rows := []models.ResultRow{{Step: &models.TestStep{ID: 10, Type: 1, Parameter: "Heading A"}, Level: 1}, {Step: step, Result: &models.TestResult{Result: "5", Comment: "ok-11"}}}`.

1. **`TestRecordPagesRender`** (templates_parse_test.go).
   - Mechanics: loop `executeKeyed(t, key, name, coreLayoutFakeData(data))` + `requireContains`, with base data `{"ActiveTab": "records", "TestMode": false, "UserLoc": time.UTC}`. Page cases use name `"layout"`. The print case uses key `print:records/record_print.html`, name `record_print.html`, and passes the data map directly.
   - `layout:records/records_show.html`:
     - Data:
       - `Form`, `Record: rec`, `Rows: rows`, `DebugMode: true`, `AuditResults: true`.
       - `Events: []models.RecordEvent{{ID: 1, EventType: "completed", Username: "u1", EventDate: &day}}`.
       - `Snapshots: map[int][]models.SnapshotDiffRow{1: {{RecordResultSnapshot: models.RecordResultSnapshot{Parameter: "Output Voltage", Result: "5", PassFail: &pass}, Status: "changed"}}}`.
     - Want:
       - `<a href="/part/3005">ASM-1001</a>`
       - `<a href="/part/3005/units/8501" class="font-mono">SN-42</a>`
       - `<td>Skyrunner Standard Drone</td>`
       - `SN: SN-42 &mdash; ASM-1001`
       - `<td>cmt-11</td>`
       - `Heading A`
       - `<td>PASS</td>`
   - `layout:records/record_edit.html`:
     - Data: `Form`, `Record: rec`, `Rows: rows`, `StepCtx: stepPageCtx{}`.
     - Want:
       - `<a href="/part/3005">ASM-1001</a>`
       - `<a href="/part/3005/units/8501" target="_blank" class="font-mono">SN-42</a>`
       - `<option value="ModelA"`
       - `Output Voltage`
   - `print:records/record_print.html`:
     - Data: `Form`, `Record: rec`, `Rows: rows`, `TestMode: false`.
     - Want:
       - `<title>SN SN-42 — ASM-1001</title>`
       - `<span style="font-size:9pt;">Skyrunner Standard Drone</span>`
       - `<label>Part Number</label><span>ASM-1001</span>`
   - `layout:records/record_new.html`:
     - Data: `Form`, `BOMParts: []BOMPart{{PartNumberID: 3005, PartNumber: "ASM-1001", Description: "Skyrunner"}}` (after G1: `[]records.BOMPart{{ID: 3005, …}}`), `NextSN: "100"`, `Today: "2026-05-25T09:00"`.
     - Want:
       - `<option value="3005">ASM-1001 &mdash; Skyrunner</option>`
       - `<option value="ModelA">ModelA</option>`
       - `<option value="New Release" selected>New Release</option>`
   - `layout:records/form_new.html`:
     - Data: `PNs: []formPN{{PartNumberID: 3020, PartNumber: "FORM-2001", Description: "Free form PN"}}` (after G1: `[]records.PartOption{{ID: 3020, …}}`), `SourceForms: []models.TestForm{{ID: 6001, PartNumber: "FORM-1001", Description: "Drone ATP"}}` (after G1: `[]records.SourceForm{…}`).
     - Want:
       - `<option value="3020">FORM-2001 &mdash; Free form PN</option>`
       - `<option value="6001">FORM-1001 &mdash; Drone ATP</option>`
   - `layout:records/form_duplicate.html`:
     - Data: `Form`, `StepCount: 3`, `PNs` (as above).
     - Want: the 3020 option.
   - `layout:records/form_def.html`:
     - Data: `Form`, `Steps: []*models.TestStep{step}`, `Events: []models.RecordEvent{{ID: 2, EventType: "locked", Username: "admin", EventDate: &day, Comments: "Released revision 2"}}`.
     - Want:
       - `<td data-col="col-comment" class="small text-muted">cmt-11</td>`
       - `Released revision 2`
   - `layout:records/form_def_edit.html`:
     - Data: `Form`, `Steps: []*models.TestStep{step}`.
     - Want: `name="comment_11" value="cmt-11" data-original="cmt-11"`.
2. **`TestPurchasingPagesRender`**: two new cases. Use `att := models.SupplierAttachment{SupplierAttachmentID: 9201, SupplierID: 1001, FilePath: "https://example.com/quote.pdf", Notes: "Quote", SortOrder: &two}`, with `two := 2`. After G1 it is `attachments.CompanyAttachment{ID: 9201, …}`, and the attachments import is added.
   - `layout:suppliers/supplier_detail.html` with the existing detail data plus `"PrimaryAtt": &att`. Want `href="https://example.com/quote.pdf"`.
   - `layout:suppliers/supplier_attachments.html`:
     - Data: `{"ActiveTab": "suppliers", "ActiveDetailTab": "attachments", "Supplier": supplier, "Attachments": []models.SupplierAttachment{att}, "EditingAtt": &att, "NextOrderID": 3}`.
     - Want:
       - `name="attachment_id" value="9201"`
       - `href="/supplier/1001/attachments?edit=9201#edit-form"`
       - `action="/supplier/1001/attachments/9201/delete"`
       - `action="/supplier/1001/attachments/9201" enctype`
3. **`TestFormRevLabel`** (arx_go/models/trmodels_test.go now; moves to types_test.go in Step 4). Table test: `TestRecord{FormRevision: nil}` gives `""`, `&0` gives `"Draft"`, `&3` gives `"Rev 3"`.
4. **`TestAPIStepsResolve_RecordAndFormTokens`** (stepexpr_test.go).
   - Call: `closedDBHandler().APIStepsResolve` on a POST with body `{"steps":[{"id":1,"parameter":"{record.pn}|{record.pndesc}|{record.sn}|{record.type}|{form.id}|{form.pnid}|{form.pn}"}],"record":{"pn":"PN-1","pndesc":"Desc-1","sn":"SN-9","type":"Re-Test"},"form":{"id":7,"pnid":3,"pn":"FORM-1"}}`.
   - Decode the response into `stepResolveResponse`.
   - Assert that `Steps[1].Parameter == "PN-1|Desc-1|SN-9|Re-Test|7|3|FORM-1"`. With FormID 0 and RunQueries false, there is no DB access.
   - This pins the steps_api record mapping and recordToken, which both change field names.

### 3. Red tests
None. Today's acceptance criteria are compile-time facts:
- Once `arx_go/models` is deleted, any import of it fails the build.
- "No twin types" is a structural property, not a runtime behaviour.

An "imports arx_go/models" lint test would only duplicate the compiler. Coverage of the renamed fields is supplied by §2. Those tests pass before and after, and they fail at execution if a template keeps an old field name.

### 4. Manual-only
- Form records list, and the Part/Lot/Unit records tables: SN/PN/description/date/status/form-rev columns and the part link.
- Record detail, edit and print headers: PN link, unit link, description.
- Edit page: live re-resolution of `{record.pn}` and `{record.pndesc}` in a step parameter.
- New record: the Unit Under Test picker lists BOM parts, and the saved record's subject PN and description match the pick.
- New form and duplicate form: the PN picker submits the right part, and "copy steps from" works.
- Complete a record, then view the audit log snapshot (P/F column).
- Supplier detail primary-attachment card. Supplier attachments: edit, delete and the primary star.

No new seed data.

## Resolved decisions (2026-12-19)
- Q1: **(a)**. `StepDef` and `TestStep` stay separate, as written.
- Q2: **(a)**. `attachments.CompanyAttachment`, as written.
- Q3: **(a)**. Align the `ListFormRecords` columns, then one generic `listedFrom`, as written.

## Open questions (resolved above)
**Q1. StepDef and TestStep.** The issue names `StepDef` as a twin. Options:
- (a) Keep them separate. `StepDef` is the posted write payload (no id, form, archived flag or timestamps), and `TestStep` is the read view built from 5 sources.
- (b) Make `TestStep` embed `StepDef`. `StepComment` becomes `Comment` in form_def.html:168, form_def_edit.html:266 and 302, and records_show.html:282, and about 15 keyed literals become nested.
- (c) `UpdateStep`/`InsertStep` take `TestStep`.

**Recommendation: (a).** (b) and (c) rewrite SaveFormDef's step building, which is G4's territory, and every `TestStep` literal that G2 moves. This plan is written for (a). The same reasoning keeps `TestStep` a hand struct rather than `type TestStep dbq.ListFormStepsRow`, because that would rename `PFType`→`PfType` at 36 sites.

**Q2. SupplierAttachment replacement type.** The handler never sees a dbq row: `attachments.Service` already returns `attachments.CompanyAttachment`. There are 3 uses, not 1 (suppliers.go:83, 337 and 351). Options:
- (a) `attachments.CompanyAttachment` (`.SupplierAttachmentID`→`.ID` in supplier_attachments.html).
- (b) Make the service return `dbq.ListCompanyAttachmentsRow` aliases.

**Recommendation: (a).** This plan is written for (a).

**Q3. listedFrom shape.** Options:
- (a) Give `ListFormRecords` the same columns as `ListScopedRecords` (`form_id, ''::text, ''::text`), make `Listed` a defined type over the row, and use one generic `listedFrom`. This follows R6 rule 2: "make sibling queries return identical rows". It is a SQL edit and needs `sqlc generate`, with no migration.
- (b) No SQL change: a non-generic `listedFrom` that takes the 10 shared fields as arguments.

**Recommendation: (a).** This plan is written for (a).
