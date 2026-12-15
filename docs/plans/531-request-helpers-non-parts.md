# #531 Adopt request helpers (pathID, loadErr) in non-parts domains

Pattern reference: `git show a302a3a`. Helpers: `arx_go/request.go` (`(h *Handler) pathID` = 404 page via `h.NotFound`; `pathIDJSON` = 404 `{"error":"Not found"}`), `arx_go/errors.go` (`loadErr`).
All paths are under `arx_go/`. After each file edit, drop the `strconv` import if nothing else in the file uses it (`go build` tells). Where a replaced `formID, err := strconv.Atoi(...)` leaves a later bare `err =` assignment, change it to `:=`.

## Resolved decisions
- The lint bans both `"TestMode":` and `"CSRFToken":` (section 5 as written).
- `loadErr` applies only to `fetchSupplier`/`fetchContact`. The pos.go chains and `fetchPO` stay as they are (section 2 as written).
- The `abort func()` write phases stay as they are. Only `SupplierAttachmentDelete` becomes error-returning (section 3 as written).
- Delete the two pos.go `tplData["CSRFToken"] = ...` assignments. Popouts and `RecordPrint` use the HTML `pathID`. `FormDefHistory` uses `pathIDJSON` (section 1 as written).

## 1. Replace every `strconv.Atoi(r.PathValue(` (42 sites outside request.go)

Mechanical form. HTML: `x, ok := h.pathID(w, r, "name"); if !ok { return }`. JSON: `x, ok := pathIDJSON(w, r, "name"); if !ok { return }`. The `if err != nil { http.NotFound... return }` block goes away. A handler with two ids does two calls (as parts does).

HTML vs JSON per site (HTML = endpoint answers with a page, redirect, or HTML fragment; JSON = endpoint answers with JSON):

auth.go (all HTML: POST from `<form method="post">` in settings.html, answer is a redirect)
- `SettingsUsersResetPassword`, `SettingsUsersToggleActive`, `SettingsUsersToggleApprove`, `SettingsUsersToggleApproveRecords`, `SettingsUsersToggleAdmin`: `h.pathID(w, r, "userID")`. In ResetPassword the ParseForm block stays before it.

contacts.go
- `PopoutContact` (~252): HTML (hover popout fragment; parts popouts also use `h.pathID`). `h.pathID(w, r, "id")`.

forms.go (all HTML: form POST/GET pages)
- `LockForm`, `UnlockForm`, `DuplicateForm`, `CreateDuplicate` (`sourceID`): `h.pathID(w, r, "id")`.

form_def.go
- `FormDef`, `EditFormDef`, `SaveFormDef`: HTML, `"id"`.
- `FormDefHistory` (~214): JSON (fetched by `static/records/app.js:582`, `r.json()`). `pathIDJSON(w, r, "id")`. Changes 400 plain "bad id" to 404 JSON.
- `ArchiveStep` (~682/687): HTML (form POST built in `form_def_edit.html:394`), `"id"` then `"testID"`.

records_failure_modes.go `RecordsFailureModes`, records_yield.go `RecordsYieldSummary`: HTML, `"id"`.

record_lifecycle.go (all HTML, form POST redirects): `LockRecord`, `ApproveRecord`, `UnlockRecord` (`recordID`, `"id"`), `BulkLockRecords` (`formID`, `"id"`).

record_view.go
- `RecordsList`, `RecordDetail`, `RecordPrint`, `EditRecord`: HTML pages, `"id"`.
- `RecordsRows` (~146): JSON (table rows). `pathIDJSON(w, r, "id")`.

record_write.go
- `NewRecord`, `CreateRecord`, `DuplicateRecord`, `SaveResults`, `ResyncRecord`: HTML, `"id"`.
- `NewRecordUnits` (~91): JSON (`record_new.html:154` fetch, treats !ok as null). Split the combined check: `formID, ok := pathIDJSON(w, r, "id"); if !ok { return }` then `pnid, err := strconv.Atoi(r.URL.Query().Get("bom_pnid")); if err != nil { http.NotFound(w, r); return }` (query param, not a path value: unchanged behavior). Later `hdr, err :=` stays valid.
- `parseRecordStepPath` (~827, called by `APIRecordPasteResultImage` and `APIRecordUploadResultFile`, both JSON): keep the function, body becomes `if recordID, ok = pathIDJSON(w, r, "id"); !ok { return }` / `testID, ok = pathIDJSON(w, r, "tid"); return`. Fix its comment ("400" becomes "404 JSON"). This is the "Invalid record/test id" 400 -> 404 change.

suppliers.go
- `SupplierPOLineRows` (~289): JSON (`data-rows-url` table), `pathIDJSON(w, r, "id")`.
- `PopoutSupplier` (~893): HTML popout, `h.pathID(w, r, "id")`.
- `SupplierAttachmentDelete` (~505): HTML (form POST, redirect). Both ids via `h.pathID` (`"id"` -> `supplierID`, `"attID"` -> `attID`), then the `inTx` block and error render become unconditional (drop the `if err == nil` wrappers and the `var attID int`; declare `err :=` via `if err := h.inTx(...); err != nil { h.renderError(...); return }`). Redirect uses `fmt.Sprintf("/supplier/%d/attachments", supplierID)`; the `id := r.PathValue("id")` line is removed. This is the write-phase simplification (section 3). Bad id was an "Error deleting attachment: strconv..." error page; now the 404 page.

test_report.go
- `TestReport` (~14/19): HTML, `"id"` then `"testID"`.
- `TestReportRows` (~58/63): JSON, `pathIDJSON` for both.

Behavior changes to state in the CHANGELOG: bad path id is now the styled 404 page (JSON endpoints: 404 `{"error":"Not found"}`) instead of plain-text 404 (and instead of 400 at `FormDefHistory` and the record attach-step endpoints).

Out of scope, leave: `strconv.Atoi(id)` on string ids in `fetchContact`, `fetchSupplier`, `SupplierUpdate`, `ContactUpdate` (they do not match the `strconv.Atoi(r.PathValue(` rule).

## 2. loadErr

Apply only where text stays identical for "not found" and the not-found/error chain is explicit:
- `suppliers.go` `fetchSupplier` (~596): replace both branches after `GetSupplier` with
  `if err != nil { h.renderError(w, r, loadErr("supplier", err).Error()); return models.Supplier{}, false }`. "Supplier not found" is unchanged; other errors change "Error retrieving supplier: x" to "Error loading supplier: x".
- `contacts.go` `fetchContact` (~189): same with `loadErr("contact", err)`; "Contact not found" unchanged (pinned by `contacts_integration_test.go:100,126`); other errors "Error retrieving contact" -> "Error loading contact". Keep the separate `Atoi(id)` not-found branch above it.
Not converted (text would change or pinned by tests): `fetchPO` (`parallel_pages_integration_test.go:183` asserts "Error retrieving purchase order:"), pos.go "Purchase order not found"/"Error loading PO"/"Error loading RFQ" chains, `loadAttachStepRecord` (returns status+msg, not an error).

## 3. Error-returning write phases
- Only `SupplierAttachmentDelete` (section 1). The `abort func()` closures in `SaveFormDef`, `ArchiveStep`, `CreateForm`, `CreateDuplicate`, `CreateRecord`, `DuplicateRecord`, `SaveResults`, `ResyncRecord` carry different responses (`serverError` logging, plain 400s, redirects, `http.NotFound`), so a single boundary render would change behavior; leave them.

## 4. Delete redundant `"TestMode":` / `"CSRFToken":` keys

`render` and `renderRecords` always set both. Delete the entries in every map that ends up in them (remove the whole line when it holds only these keys; otherwise just the entries on the shared line).

Remove `"TestMode"` (and `"CSRFToken"` where present) in:
- attachments.go (~689, TestMode; `render`)
- contacts.go (8 maps: `ContactsList`, `ContactDetail`, `ContactsNew`, `ContactsCreate` x2, `ContactEdit`, `ContactUpdate` x2; `render`)
- files.go `renderDirListing` data map (~271; `render`). Leave its trailing comment.
- find.go `Find` (~82; `data` only goes to `h.render`, ~134)
- forms.go (`FormsList` TestMode; `NewForm` ~180/182; `DuplicateForm` ~273/275; all `renderRecords`)
- form_def.go (~104/106 `FormDef`, ~323/325 `EditFormDef`; `renderRecords`)
- pos.go (`render` maps at ~244, 278, 429+437 (`tplData`), 534/535, 700, 921/922, 968/969, 986, 1893/1894, 1943/1944, 2096/2097). For `tplData` also delete the two `tplData["CSRFToken"] = h.csrfToken(w, r)` assignments (~444, ~448): `tplData` goes to `h.render` at ~451.
- records_failure_modes.go (~72), records_yield.go (~128), test_report.go (~50), record_write.go (~81/83), record_view.go (`RecordsList` ~135/137, `RecordDetail` ~443/445, `EditRecord` ~746/748): all `renderRecords`
- render.go: `NotFound` map (~77) and `renderError` map (~95)
- settings.go `settingsData` (~225; only used with `h.render`)
- suppliers.go (all 14 maps: ~44, 109, 117, 127, 135, 145, 166, 183, 192, 201, 246, 265, 283, 374; `render`)
- utilities.go (~53)

Keep (renderer does not set them):
- auth.go ~258 `TestMode` in the `renderLogin` map (`renderLogin` sets CSRFToken, CompanyLogo, SchemaMismatch, not TestMode; login.html uses `.TestMode`).
- pos.go ~1029 `POPrint`: `renderPrint` map keeps `TestMode` and `CSRFToken`.
- record_view.go ~493 `RecordPrint`: `renderPrintRecords` map keeps `TestMode`.

Verify: `grep -rn '"TestMode":' arx_go --include=*.go` (non-test) lists only auth.go, pos.go:~1029, record_view.go:~493; same for `"CSRFToken":` (only pos.go:~1029).

## 5. Lint test: `arx_go/request_helpers_lint_test.go`

Rename `TestPartsDomain_NoLegacyRequestBoilerplate` to `TestNoLegacyRequestBoilerplate` (no other references exist). Replace the parts-file loop with a scan of every non-`_test.go` `*.go` in `arx_go` (`filepath.Glob("*.go")`, skip `_test.go`):
- Every line containing `strconv.Atoi(r.PathValue(` is an error unless the file is `request.go`. Message: `parse path ids with pathID/pathIDJSON`.
- Every line containing `"TestMode":` or `"CSRFToken":` is an error unless it sits inside a map literal opened by a line matching `h\.(renderLogin|renderPrint|renderPrintRecords)\(`. Track `inAllowed`: set true on such a call line; set false on a line whose trimmed text starts with `})` or on a line starting with `func `. Message: `render/renderRecords already set TestMode and CSRFToken`.
Keep unchanged: the `APISupplierContacts` body check, the legacy-helper regexp loop (`partPageBase|partTabPage|...`), and the `render` signature check. The (now covered) parts-file Atoi/TestMode loop is removed.

## 6. CHANGELOG.md
Add a new top version entry (next patch after 0.8.129) with `### Changed`: non-parts domains use `pathID`/`pathIDJSON`/`loadErr`; non-numeric path ids show the 404 page (JSON endpoints 404 `{"error":"Not found"}`; was plain-text 404, and 400 for the form history and record attach-step endpoints); supplier/contact load failures read "Error loading supplier/contact: ..." ([#531](https://github.com/Jolls/arx/issues/531)).

## Test plan

### 1. Coverage audit (existing)
Unit (no DB): `request_test.go` (`TestPathID_*`, `TestPathIDJSON_BadID`, `TestLoadErr*`), `json_endpoints_test.go` (`TestAPIPartBOMChildren_BadID_Returns404JSON`, `TestAPISupplierContacts_BadID_Returns404JSON`; helpers `callJSON`, `wantJSONError`, `closedDBHandler`), `request_helpers_lint_test.go`, `templates_parse_test.go`, `render_records_test.go` (`ApproveRecord`/`RecordPrint` rendering), `route_budget_test.go` (GET route round-trip budgets incl. `PopoutContact`, `PopoutSupplier`, `RecordsList`, `RecordDetail`, `RecordPrint`, `EditRecord`, `NewRecordUnits`, `SupplierPOLineRows`, `TestReport`, `TestReportRows`, `FormDef`, `EditFormDef`, `FormDefHistory`, `RecordsFailureModes`, `RecordsYieldSummary`, `DuplicateForm`), `dbwrap_tx_test.go` (`LockForm`, `ArchiveStep`, `DuplicateRecord`, `ResyncRecord` tx behavior).
Integration (`-tags integration`, `ARX_TEST_DSN`): `records_reads_integration_test.go` (RecordsList/Rows/Detail/Print/Edit, FormDef/History/Edit, DuplicateForm, FailureModes, Yield, TestReport/Rows incl. 404s ~381-417), `records_writes_integration_test.go` (Lock/Unlock form+record, CreateDuplicate, SaveFormDef, CreateRecord, DuplicateRecord, SaveResults, ResyncRecord), `records_lock_integration_test.go` (Lock/Approve/Unlock/BulkLock), `records_create_integration_test.go` (NewRecordUnits, CreateRecord), `integration_test.go` (ArchiveStep, SaveResults, EditRecord, `APIRecordPasteResultImage`/`UploadResultFile`, `SupplierAttachmentDelete` ~5990), `attachments_integration_test.go:363` (SupplierAttachmentDelete 302), `auth_settings_integration_test.go` (SettingsUsers* handlers), `popout_integration_test.go` (PopoutContact/Supplier), `contacts_integration_test.go:100,126` ("Contact not found"), `supplier_parts_ordered_integration_test.go` (SupplierPOLineRows), `suppliers_integration_test.go`/`suppliers_sqlc_integration_test.go`.
No existing test asserts the old 400 ("bad id", "Invalid record id", "Invalid test id") or plain-text 404 for a bad path id in these handlers.

### 2. Characterization tests (pass before and after)
New file `arx_go/nonparts_request_test.go` (unit):
- `TestRender_SetsTestModeAndCSRFToken`: `templateHandler(t)` with `cfg.TestMode = true` (needs a cfg variant of `templateHandler`: build with `&arxbase.Config{TestMode: true, SessionSecret: "x"}` locally); call `h.render(rec, req, "shared/not_found.html", map[string]any{})` and `h.renderRecords(rec, req, "index.html", m)` with empty maps `m`; assert afterwards `m["TestMode"] == true` and `m["CSRFToken"]` is a non-empty string. Pins the invariant that makes the key deletion safe.
- `TestRenderLogin_KeepsTestModeFromHandler`: call `h.renderLogin` with a map lacking `TestMode`, `cfg.TestMode = true`; assert the body does not contain "TEST MODE"; with `"TestMode": true` in the map, assert it does. Pins why the auth.go key stays (login.html:23).
No characterization of the 400/plain-404 behavior (knowingly changed; covered by the red tests).

### 3. Red tests (fail on current code, pass after)
All in `arx_go/nonparts_request_test.go`, unit-level (no DB; the bad id short-circuits first).
- `TestNonPartsPages_BadID_Is404Page`: `h := templateHandler(t)`; table of (name, handler, method, path values) for every HTML site in section 1: the 5 `SettingsUsers*` (`userID=abc`), `PopoutContact`/`PopoutSupplier` (`id=abc`), `LockForm`, `UnlockForm`, `DuplicateForm`, `CreateDuplicate`, `FormDef`, `EditFormDef`, `SaveFormDef`, `ArchiveStep` (id=abc, and id=1 testID=abc), `RecordsFailureModes`, `RecordsYieldSummary`, `LockRecord`, `ApproveRecord`, `UnlockRecord`, `BulkLockRecords`, `RecordsList`, `RecordDetail`, `RecordPrint`, `EditRecord`, `NewRecord`, `CreateRecord`, `DuplicateRecord`, `SaveResults`, `ResyncRecord`, `TestReport` (id=abc; id=1 testID=abc), `SupplierAttachmentDelete` (id=abc; id=1 attID=abc). Asserts status 404 and body contains "Page not found.". Fails today: `http.NotFound` writes plain "404 page not found" (and `SupplierAttachmentDelete` renders an error page).
- `TestNonPartsJSON_BadID_Is404JSON`: `closedDBHandler()` + `callJSON` + `wantJSONError(..., 404)` plus `body["error"] == "Not found"`, for `RecordsRows`, `TestReportRows` (id=abc; id=1 testID=abc), `SupplierPOLineRows`, `FormDefHistory` (id=abc, no `at`), `NewRecordUnits` (id=abc, query `bom_pnid=1`), `APIRecordPasteResultImage` and `APIRecordUploadResultFile` (id=abc; id=1 tid=abc). Fails today: plain-text 404 (no JSON content type) for most; 400 at `FormDefHistory` ("bad id") and the two attach endpoints ("Invalid record id"/"Invalid test id").
- `TestNewRecordUnits_BadPNID_StaysPlain404`: id=1, `bom_pnid=abc` -> 404 (plain). Passes before and after (put in section 2 file; pins the unchanged query-param branch). Note: it must not reach the DB, so use `closedDBHandler()`.
- `TestNoLegacyRequestBoilerplate` (section 5, in `request_helpers_lint_test.go`): fails today on 42 Atoi sites and ~50 `"TestMode":` / ~30 `"CSRFToken":` keys across the files listed above; passes once sections 1 and 4 are done and with the allowlist (`request.go`; `renderLogin`/`renderPrint`/`renderPrintRecords` maps).
- Optional integration regression (`//go:build integration`, in `part_bad_id_integration_test.go` style, new file `nonparts_bad_id_integration_test.go`): `fetchSupplier`/`fetchContact` with id 999999999 still show "Supplier not found"/"Contact not found" (contacts case already covered; add the supplier case via `SupplierEdit`).

### 4. Manual-only
- Open `/settings?tab=users` and use each action (reset password, toggle active/approve/admin): redirects unchanged.
- Hover a supplier and a contact link: popout still renders; `/popout/supplier/abc` shows the 404 page.
- Visit `/forms/abc/def`, `/records/abc`, `/supplier/1/attachments/abc/delete` (POST via devtools): styled 404 page.
- Test-mode banner and CSRF-protected form posts still work on suppliers, contacts, POs, records pages (TestMode key deletion); login page shows "TEST MODE" in test mode; PO print and record print pages still show test-mode marker if they have one.
- Records "new record" serial picker still loads suggestions.
