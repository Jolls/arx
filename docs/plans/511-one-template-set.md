# #511 One template set for record pages

All paths under `arx_go/`. After each edit, drop imports the change orphaned (`go build` tells). No `gofmt -w`.

## Verified facts
- Records FuncMap (`render_records.go` `recordsTemplateFuncs`) vs core (`templatefuncs.go` `coreTemplateFuncs`):
  - Identical behaviour, already in core: `printf`, `filterRow`, `localTimePtr`, `isHTTPURL`, `isLocalFile`, `localFileURL`, `fileBaseName`, `fileIcon`, `isPDF`. Drop from records (core wins).
  - Collide, different behaviour: `formatDate` (records "" on nil; core "N/A"), `formatDateInput` (records `*time.Time` datetime-local `2006-01-02T15:04`; core date-only, used by po_edit.html and part_pricing_form.html), `formatDateTime` (records `*time.Time`, "" on nil, `2006-01-02 15:04`; core `time.Time`, "—" on zero, used by po_detail.html:356).
  - Records-only, no collision, move into core unchanged: `formatDateTimeFull`, `isQuerySpec`, `isAttachRow`, `imageURL`, `sanitizedPartNumber`, `pfBadge`, `applyFormat`.
- No records template calls records `formatDate` (grep of `templates/records/` and `shared/audit_log.html`): drop it. `recordsFormatDate` (the Go func) stays; `parts.go:130,2049` use it.
- `imageResult` is not in the FuncMap and no template calls it.
- Callers of the renamed helpers: `record_edit.html:36` (`formatDateInput` -> `formatDateTimeInput`); `records_show.html:258,283,284` and `shared/audit_log.html:19` (`formatDateTime` -> `formatDateTimePtr`). `formatDateTimeFull` (records_show.html:104, record_print.html:63) is unchanged.
- `{{define}}` names: records pages define only `content` (all pages), `stepPreviewBtn` (form_def_edit.html:418) and `record_print.html`. `audit_log.html` defines `audit_log`. None appears in `partials.html` or `layout.html`, so no collision when parsed together.
- `renderRecords` vs `render` keys: the same 9 keys set the same way (AppVersion, SchemaMismatch, DBConnError, TestMode, CurrentUser, UserLoc, CSRFToken, CompanyLogo, AccentThemeClass, plus `applySectionBar`). Differences: Title ("Arx: Test Records" vs "Arx Parts Master"), ExtraScript (`/static/records/app.js`, render sets none), Favicon/FaviconType (identical to `pmTabFavicons["records"]` + svg when `ActiveTab=="records"`). `renderRecords` takes `data any`; `render` takes `map[string]any`; every caller passes a map.
- Every `renderRecords` caller sets `"ActiveTab": "records"`: form_def.go:97,313; forms.go:17,174,263; record_view.go:130,424,731; record_write.go:75; records_failure_modes.go:64; records_yield.go:118; test_report.go:43 (13 calls in 7 files). `renderPrintRecords`: record_view.go:478 (one).
- `shared/audit_log.html` is already skipped by the `switch rel` in `parseTemplates`; only `records_show.html` and `form_def.html` include it.

## 1. `templatefuncs.go`
- Add the 7 records-only funcs to `coreTemplateFuncs` (move the bodies from `recordsTemplateFuncs` verbatim): `formatDateTimeFull`, `isQuerySpec`, `isAttachRow`, `imageURL`, `sanitizedPartNumber`, `pfBadge`, `applyFormat`. Add the `models` import (`"arx/arx_go/models"`).
- Add two entries next to core `formatDateInput`/`formatDateTime`, bodies copied verbatim from the records versions:
  - `"formatDateTimePtr"`: `func(t *time.Time) string`, "" on nil, `t.Format("2006-01-02 15:04")`.
  - `"formatDateTimeInput"`: `func(t *time.Time) string`, "" on nil, `t.Format("2006-01-02T15:04")`.
- Core `formatDate`, `formatDateInput`, `formatDateTime` unchanged.

## 2. `render_records.go`
- Delete `renderRecords`, `renderPrintRecords`, `recordsTemplateFuncs`. Keep `applyResultFormat`, `recordsFormatDate`, `imageResultRe`, `imageResult`, `attachRowKind`, `isAttachRow`, `splitAttachRows`. Remove orphaned imports (`net/http`, `html/template`, `time`, and `models`/`urlutil`/`strings` only if unused; `go build` tells).
- The file name stays (still holds records helpers).

## 3. `render.go`
In `render`, after the `pmTabFavicons` block, add: when `ActiveTab == "records"`, set `data["Title"] = "Arx: Test Records"` and `data["ExtraScript"] = "/static/records/app.js"`. Favicon needs no change (`pmTabFavicons["records"]` already equals the records icon, FaviconType svg).

## 4. `templates.go`
- Add `"records"` to `coreTabDirs` and `"records/record_print.html"` to `corePrintPages`. Update the `coreTabDirs` comment (no longer "except records").
- In the `switch rel` skip list nothing changes. `shared/audit_log.html` must be included in records pages only: in the final `add("layout:"+rel, ...)` call, include `"templates/shared/audit_log.html"` when `rel` starts with `records/`; other pages keep layout + partials + page.
- Delete the trailing `templates/records/*.html` loop and the `records` local; `core := coreTemplateFuncs()`.
- Update the key doc comment: remove `"records:<page>"` and `"recordsprint:<page>"`; print keys are `print:<dir>/<page>`, so the print page is `print:records/record_print.html`.

## 5. Callers (13 + 1)
- Replace `h.renderRecords(w, r, "<page>.html", map...)` with `h.render(w, r, "records/<page>.html", map...)` in: form_def.go (2), forms.go (3), record_view.go (3), record_write.go (1), records_failure_modes.go (1), records_yield.go (1), test_report.go (1).
- record_view.go:478: `h.renderPrintRecords(w, "record_print.html", ...)` -> `h.renderPrint(w, "records/record_print.html", ...)`. Its map keeps `"TestMode"` (renderPrint sets nothing).

## 6. Template call-site renames
- `templates/records/record_edit.html:36`: `formatDateInput` -> `formatDateTimeInput`.
- `templates/records/records_show.html:258,283,284` and `templates/shared/audit_log.html:19`: `formatDateTime` -> `formatDateTimePtr`.

## 7. Existing tests to update
- `templates_parse_test.go`: `TestParseTemplates` want-list: `"recordsprint:record_print.html"` -> `"print:records/record_print.html"`, `"records:yield.html"` -> `"layout:records/yield.html"` (the `coreTabDirs` loop then also covers every records page). `TestCoreTemplatesParse`/`TestCorePrintTemplatesParse` now cover records via `coreTabDirs`; it must parse records pages with `audit_log.html` too (add it to the `ParseFS` list when `dir == "records"`). Delete `TestRecordsTemplatesParse`. Replace `recordsTemplateFuncs()` with `coreTemplateFuncs()` in `TestYieldTemplateRenders` (and add `"templates/shared/partials.html"` to its parse list). Update the `coreLayoutFakeData` comment (drop `renderRecords`).
- `render_records_test.go`: replace all 6 `recordsTemplateFuncs()` with `coreTemplateFuncs()` (lines 89,110,131,152,201,261). Parse lists that include `records_show.html` or `audit_log.html` gain `partials.html` only if a parse error requires it.
- `filter_help_test.go:65`: key `"records:index.html"` -> `"layout:records/index.html"`.
- `filter_table_char_test.go:47-49`: keys `records:index.html`, `records:records_index.html`, `records:test_report.html` -> `layout:records/...`. Golden files in `testdata/filter_table/` must stay byte-identical (no regeneration).
- `nonparts_request_test.go` `TestRender_SetsTestModeAndCSRFToken`: replace the `renderRecords` case with `h.render(..., "records/index.html", m)`.
- `request_helpers_lint_test.go:22`: drop `renderPrintRecords` from `keepKeys`; fix the message text "render/renderRecords" -> "render".

## 8. CHANGELOG.md
New top entry (next patch after the current top version) `### Changed`: record pages use the shared template set, FuncMap and render path; records datetime helpers renamed `formatDateTimePtr`/`formatDateTimeInput` ([#511](https://github.com/Jolls/arx/issues/511)).

## Test plan

### 1. Coverage audit (existing)
- Records pages render with real data: `TestYieldTemplateRenders`, `TestRecordsShowMainCell_AttachStepNonMatchingSerial`, `TestRecordsShowMainCell_LegacyNonAttachRowStillRenders`, `TestRecordsShowAuditLog_RenderUnchanged` (pins audit-log date `2026-05-28 14:30` through `formatDateTime`), `TestAuditLogPartial_FormEvents`, `TestAuditLogPartial_ResultsColumn`, `TestRecordPrintMainCell_*` (print page incl. `formatDateTimeFull` not asserted), `TestFilterTable_ExistingTablesStructure` (records index/records_index/test_report through `parseTemplates`), `TestFilterHelp_RendersSharedContent`.
- Parse: `TestParseTemplates`, `TestRecordsTemplatesParse`, `TestCoreTemplatesParse`, `TestCorePrintTemplatesParse`.
- Handler/render: `TestRender_SetsTestModeAndCSRFToken` (nonparts_request_test.go), `route_budget_test.go`, integration `records_reads_integration_test.go` / `records_writes_integration_test.go` / `records_lock_integration_test.go` / `records_create_integration_test.go` / `integration_test.go` (every record page through handlers).
- Not pinned today: page `<title>`, favicon link, `app.js` script tag on record pages; `formatDateTime`/`formatDateInput` nil output; `record_edit.html` datetime-local value; `records_show.html` result/step timestamps; `formatDateTimeFull` output.

### 2. Characterization tests (pass on unchanged code)
New file `arx_go/records_one_set_test.go`. Use `templateHandler(t)` (request_test.go) and `callJSON`-style `httptest` recorders. Use the keys that exist today (`records:<page>`) via `h.renderRecords`; the same assertions are re-pointed at `h.render` in step 3.
- `TestRecordPages_HeadAndScript`: for pages `index.html`, `records_index.html` (data `{"ActiveTab":"records","LockedCount":0,"TypeOptions":[]string{"Acceptance"}}`), `test_report.html` (data `{"ActiveTab":"records"}`): call `h.renderRecords` with an `httptest` request, then assert the body contains `<title>Arx: Test Records</title>`, `href="/static/shared/icons/records.svg"` with `type="image/svg+xml"`, and `<script src="/static/records/app.js?v=`. (The head is the shared layout; these three pages are the ones already known to render with minimal data, so the full set is covered by the layout.)
- `TestRecordPrint_NoLayoutWrapper`: render `record_print.html` through `h.renderPrintRecords` with `minimalRecordsShowData(...)`; assert the body starts with `<!DOCTYPE html>` and has no `<script src="/static/records/app.js`.
- `TestRecordsDateHelpers_ThroughTemplates` (table, each case executes a real template with `recordsTemplateFuncs()`; pins nil and non-nil):
  - audit_log (`renderAuditLog`): event with `EventDate` = `2026-05-28 14:30 UTC` and `UserLoc: time.UTC` -> contains `2026-05-28 14:30`; event with nil `EventDate` -> the date cell is `<td class="text-nowrap text-muted"></td>`.
  - records_show (`minimalRecordsShowData` plus a row with `Result: &models.TestResult{Result: "1", UpdatedAt: &t}`, `t` = `2026-05-28 14:30 UTC`): output contains `2026-05-28 14:30`; same row with nil `UpdatedAt` -> no timestamp in the `col-updated` cell. `Record.RecordDate` = `2026-05-28 14:30` -> contains `2026-05-28 2:30 PM` (`formatDateTimeFull`); nil `RecordDate` -> the cell is empty.
  - records_show debug rows (`"DebugMode": true`, step with `StepCreatedAt`/`StepUpdatedAt` set, and nil): contains `2026-05-28 14:30` / empty `<td></td>` after `created_at`.
  - record_edit (`templates/records/record_edit.html` through `layout`, minimal `Form`, `Record` (`RecordDate` = `2026-05-28 14:30`), `Rows: nil`, `Trace` nil, plus any other key the template needs; add zero values until it executes): contains `name="record_date" value="2026-05-28T14:30"`; nil `RecordDate` -> `value=""`.
  If a field name above does not exist on the model, read the struct and use the actual `*time.Time` field the template line references.
- Core helper pin (so the merge cannot change core behaviour): `TestCoreDateHelpers_Unchanged`: `coreTemplateFuncs()` through a one-line template: `formatDate` nil -> `N/A`; `formatDateInput` of `2026-05-28 14:30` -> `2026-05-28`; `formatDateTime` of zero `time.Time` -> `—`, of `2026-05-28 14:30` -> `2026-05-28 14:30`.

### 3. Red tests (fail on current code, pass after)
In `records_one_set_test.go`, using the final API.
- `TestParseTemplates_RecordsInCoreSet`: `parseTemplates(templatesFS)`; every `templates/records/*.html` except `record_print.html` has key `layout:records/<page>`; `print:records/record_print.html` exists; keys `records:<page>` and `recordsprint:record_print.html` do not exist. Fails today: the keys are `records:`/`recordsprint:`.
- `TestRecordPages_ShareLayoutPartials`: for each `layout:records/<page>` template, `tmpl.Lookup("kebab_toggle")` (a `partials.html` define) and `tmpl.Lookup("audit_log")` are non-nil. Fails today: records sets contain layout + audit_log only (no partials). (`audit_log` present on all records pages is the issue's "layout + partials + audit_log".)
- `TestRender_RecordsTab_TitleScriptFavicon`: same as the characterization head test, but calls `h.render(..., "records/<page>.html", ...)` for the same three pages and asserts the same title, favicon (`/static/shared/icons/records.svg`, `image/svg+xml`) and `app.js` script. Fails today: `h.tmpl` has no `layout:records/...` key (500 "template not found").
- `TestRender_NonRecordsTab_NoRecordsScript`: `h.render(..., "shared/not_found.html", {"ActiveTab": ""})` and a suppliers page: body has `<title>Arx Parts Master</title>` and no `app.js`. Passes today and after; guards the `ActiveTab=="records"` condition.
- `TestRecordPrint_ViaRenderPrint`: `h.renderPrint(rec, "records/record_print.html", minimalRecordsShowData(row))` returns the print page (contains `<!DOCTYPE html>`). Fails today: no `print:records/record_print.html` key.
- `TestCoreFuncs_RecordsRenamedDateHelpers`: `coreTemplateFuncs()` has keys `formatDateTimePtr`, `formatDateTimeInput`, `formatDateTimeFull`, `pfBadge`, `applyFormat`; `formatDateTimePtr(nil)` == "", `formatDateTimeInput(2026-05-28 14:30)` == `2026-05-28T14:30`; core `formatDateInput` still returns `2026-05-28`. Fails today: keys absent in core.
- `TestNoRecordsRenderers`: lint-style (match `request_helpers_lint_test.go`): no non-test `*.go` in `arx_go` contains `renderRecords(`, `renderPrintRecords(` or `recordsTemplateFuncs(`. Fails today: 14 call sites plus definitions.
- Existing `TestParseTemplates`/`TestYieldTemplateRenders`/`filter_table`/`filter_help` updates in section 7 serve as the "every record page still renders" acceptance test: `TestFilterTable_ExistingTablesStructure` goldens unchanged prove output parity. Add `TestRecordsPages_AllExecute`: for every `layout:records/<page>` key execute `layout` against `coreLayoutFakeData` with `ActiveTab: "records"` and the data the page needs only for the pages already rendered in tests above; pages whose data is not already available (form_def, form_def_edit, form_new, form_duplicate, failure_modes, record_new) are covered by the existing integration tests instead (see manual list). Run integration: `docker compose -f SQL/compose.yml up -d --wait db` then `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration ./arx_go/...`.

No new fixture or seed rows.

### 4. Manual-only
- Open each record page (Forms list, form def, form def edit, new form, duplicate form, records list, record detail, record edit, new record, test report, yield, failure modes): browser tab title "Arx: Test Records", records favicon, page scripts work (filters, paste image, autosave draft).
- Record print page prints without layout and shows the Date row.
- Record edit "Test Date" field shows the stored datetime; record detail timestamps (results table updated column, audit log) match pre-change.

## Open questions
- None.
