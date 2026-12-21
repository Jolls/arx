# Plan: #570 suppliers/contacts path ids parsed once into `int`

Helpers (arx_go/request.go): `h.pathID(w, r, name)` (HTML, renders 404 page) and `pathIDJSON(w, r, name)` (JSON 404 `{"error":"Not found"}`). Pattern at each HTML site:

```go
id, ok := h.pathID(w, r, "id")
if !ok {
	return
}
```

Do NOT touch `== sql.ErrNoRows` / `errors.Is` (#580). No route/template changes. Remove the `strconv` import from contacts.go only if it becomes unused (it will: only user is the two Atoi calls); suppliers.go keeps `strconv` (used by `strconv.Itoa`, `atoiOrZero`, `intPtrOrNil`, `SupplierSetPrimaryAttachment` form parse).

## arx_go/suppliers.go

Helpers (signature changes):
- `fetchSupplier(w, r, id string)` -> `fetchSupplier(w, r, id int)`. Delete the `n, _ := strconv.Atoi(id)` line; call `GetSupplier(r.Context(), id)`.
- `renderSupplierAttachments(w, r, id string, extra)` -> `id int`. Only passes `id` to `fetchSupplier`.
- `companyAttachmentDuplicateWarning(w, r, id, attID, hash string, ...)` -> `id int`; `attID` stays `string` (see Open questions). Passes `id` to `renderSupplierAttachments`.
- `serveSupplierFile(w, r, s, id string)` -> `id int`; prefix `fmt.Sprintf("/supplier/%s/file/", id)` -> `%d`.

Handlers (all HTML, use `h.pathID`; JSON one uses `pathIDJSON`):
- `SupplierDetail`: `id := r.PathValue("id")` -> pathID block; `fetchSupplier(w, r, id)`.
- `SupplierEdit`: same.
- `SupplierUpdate`: replace `id := r.PathValue("id")` and the `idInt` Atoi block with pathID block (place first, before `fv(r,"name")`). `contactsForSupplier(r, id)`, `UpdateSupplier(r.Context(), id, ...)`, redirect `/supplier/%d` with `id`. Remove `idInt`.
- `SupplierParts`, `SupplierPOs`: pathID block; `fetchSupplier(w, r, id)`.
- `SupplierPartsOrdered`: replace `r.PathValue("id")` argument with pathID block + `fetchSupplier(w, r, id)`.
- `SupplierPOLineRows` (JSON): already `pathIDJSON`; no change.
- `SupplierAttachments`: pathID block, then `h.renderSupplierAttachments(w, r, id, nil)`.
- `SupplierAttachmentCreate`: pathID block first. Redirects `/supplier/%s/attachments` (2 places + final) -> `%d`. `companyAttachmentDuplicateWarning(w, r, id, "", ...)` and `renderSupplierAttachments(..., id, ...)` take int. Delete `supplierID, err := strconv.Atoi(id)` / `if err == nil {` wrapper: declare `var err error`-free form: `err := h.inTx(r.Context(), func(tx *txLogger) error { ... SupplierID: id ... EnsureCompanyPrimary(r.Context(), id) })`, keeping the `if err != nil` renderError after it.
- `SupplierAttachmentDelete`: already pathID for `id` and `attID`; no change.
- `SupplierAttachmentUpdate`: pathID for `"id"` then pathID for `"attID"` (like Delete) replacing `id`, `attID`, `attIDInt, _ :=`. Rename uses of `attIDInt` -> `attID`; `supplierID` -> `id` (drop `supplierID, err := strconv.Atoi(id)`; load `oldFilePath, err := h.attachments().CompanyAttachmentPath(r.Context(), attID, id)`; drop the `if err == nil` wrapper). `companyAttachmentDuplicateWarning(w, r, id, strconv.Itoa(attID), hash, attID, ...)` (attID string param kept). `att := attachments.CompanyAttachment{ID: attID, SupplierID: id, ...}`; `deleteAttachmentFileIfUnshared(..., attID, ...)`. Redirect `%s` -> `%d`. `renderSupplierAttachments(w, r, id, ...)` int.
- `SupplierSetPrimaryAttachment`: replace `id` + `idInt, _ :=` with pathID block; `SetCompanyPrimary(r.Context(), id, val)`; redirect `%d`. Form `attachment_id` parse unchanged (out of scope).
- `SupplierFolderUploadSub`: pathID block; `splat := TrimPrefix(r.URL.Path, fmt.Sprintf("/supplier/%d/folder-upload/", id))` (see Open question 1). Then `h.supplierFolderUpload(w, r, subParts)`.
- `supplierFolderUpload`: pathID block; `fetchSupplier(w, r, id)`. (Reached via `SupplierFolderUpload` too, so the parse stays here only; `SupplierFolderUploadSub` parses separately for the prefix, so double-parse is harmless but acceptable. Alternative in Open question 2.)
- `SupplierFolder`: pathID block; `fetchSupplier(w, r, id)`.
- `SupplierFolderSub`: pathID block; `fetchSupplier(w, r, id)`; prefix `/supplier/%d/folder/`.
- `SupplierFile`: pathID block; `fetchSupplier(w, r, id)`; `h.serveSupplierFile(w, r, s, id)`.
- `PopoutSupplier`: already `pathID`; no change.

## arx_go/contacts.go

- `fetchContact(w, r, id string)` -> `id int`: remove the Atoi/"Contact not found" parse branch; `h.contacts().Get(r.Context(), id)`; rest unchanged.
- `ContactDetail`, `ContactEdit` (HTML): pathID block replaces `id := r.PathValue("id")`; `fetchContact(w, r, id)`.
- `ContactUpdate` (HTML): pathID block first; delete `contactID, err := strconv.Atoi(id)` and its "Contact not found" branch; `Update(r.Context(), id, contactInput(r))` (rename `contactID` -> `id`); redirect `/contact/%d`. Remove `strconv` import.
- `APISupplierContacts` (JSON): already `pathIDJSON`; no change. `PopoutContact` (HTML): already `pathID`; no change.

## Test call-site updates (needed to compile)
- arx_go/files_traversal_test.go lines ~87 and ~308: `serveSupplierFile(..., acme, "1")` -> `1`.
- grep for any other `renderSupplierAttachments`/`fetchSupplier`/`fetchContact`/`companyAttachmentDuplicateWarning` test callers (none found in `*_test.go` at plan time).

## Test plan

### 1. Coverage audit (existing)
Unit (no DB):
- arx_go/files_test.go: `TestServeSupplierFile_RootUnconfigured`, `_FallsBackToDocControlRoot`, `_NotFound`, `_PDFInline`, `_ImageInline` (call `serveSupplierFile`/via handler; recheck whether they pass an id string).
- arx_go/files_traversal_test.go: supplier file/folder traversal cases (call `serveSupplierFile(..., "1")` and `renderSupplierFolder`).
- arx_go/nonparts_request_test.go: `TestNonPartsPages_BadID_Is404Page` (covers `PopoutSupplier`, `PopoutContact`, `SupplierAttachmentDelete` id/attID), `TestNonPartsJSON_BadID_Is404JSON` (`SupplierPOLineRows`).
- arx_go/detail_tabs_render_test.go: `TestSupplierDetailTabs_Characterization`.
- arx_go/route_budget_test.go (integration-style, DB): rows for SupplierDetail/Parts/POs/PartsOrdered/Attachments/Edit, ContactDetail/Edit.

Integration (`//go:build integration`):
- arx_go/suppliers_integration_test.go: `TestIntegration_SupplierDetail`, `_SupplierDetail_NotFound` (999999999 -> body "Supplier not found"), `_SupplierEdit`, `_SupplierEdit_NotFound`, `_SupplierUpdate`, `_SupplierUpdate_MissingName`, `_SupplierUpdate_InvalidFolderStub`.
- arx_go/suppliers_sqlc_integration_test.go: SupplierDetail/POs/Parts page tests (`supplierPage`), SupplierParts not-found (line ~284), bulk-order SupplierUpdate test (~332).
- arx_go/supplier_parts_ordered_integration_test.go: SupplierPartsOrdered.
- arx_go/attachments_integration_test.go: `TestIntegration_SupplierAttachments_ListUpdateDelete` (SupplierAttachments, SupplierAttachmentUpdate, SupplierSetPrimaryAttachment 302, SupplierAttachmentDelete), `TestIntegration_SupplierAttachmentUpdate_RemovesOldFileFromSupplierRoot`, SupplierAttachmentCreate cases (~710, ~1012, ~1298).
- arx_go/contacts_integration_test.go: `TestIntegration_ContactDetail`, `_ContactDetail_NotFound`, `_ContactEdit`, `_ContactEdit_NotFound`, `_ContactUpdate`, `_ContactUpdate_MissingName`.
- Gaps: no test for SupplierFolder/FolderSub/FolderUpload/SupplierFile handlers (only the inner helpers), SupplierPOs/SupplierAttachments "not found", SupplierUpdate redirect Location value, SupplierAttachmentCreate/Update duplicate-warning re-render, `ContactUpdate` nonexistent id.

### 2. Characterization tests (pass on unchanged code)
Integration, add to arx_go/suppliers_integration_test.go / contacts_integration_test.go (seed: suppliers 1001 Acme Fasteners, 1002 Precision Machining Co; contacts 2001 John Doe, 2003 Bob Lee; nonexistent 999999999):
- `TestIntegration_SupplierUpdate_RedirectLocation`: POST SupplierUpdate on 1002 with valid form (use the existing round-trip pattern that restores data) -> 302 and `Location == "/supplier/1002"`.
- `TestIntegration_ContactUpdate_RedirectLocation`: same for contact 2003 -> `Location == "/contact/2003"`.
- `TestIntegration_SupplierSubPages_NotFound`: SupplierPOs, SupplierPartsOrdered, SupplierAttachments, SupplierFolder, SupplierFile with id 999999999 -> 200 and body contains "Supplier not found" (SupplierParts already covered).
- `TestIntegration_SupplierAttachmentCreate_RedirectLocation`: no-op submit (empty `file_path`) on 1001 -> 302 `Location == "/supplier/1001/attachments"`.
- `TestIntegration_ContactUpdate_NotFoundID`: ContactUpdate with valid name on 999999999 -> check current behavior (Update on nonexistent row) and pin it; if it is non-deterministic, skip and note.

### 3. Red tests (fail today)
Unit (no DB): add rows to the `cases` table in `TestNonPartsPages_BadID_Is404Page` (arx_go/nonparts_request_test.go; uses `templateHandler`, nil DB; `pathID` fails before any DB call). Each asserts status 404 and body "Page not found.". They fail today with 200 error page (or nil-DB panic since `fetchSupplier`/`fetchContact` reach the DB layer):
- `{"SupplierDetail", h.SupplierDetail, bad}`, `SupplierEdit`, `SupplierUpdate`, `SupplierParts`, `SupplierPOs`, `SupplierPartsOrdered`, `SupplierAttachments`, `SupplierAttachmentCreate`, `SupplierAttachmentUpdate` (id and attID rows), `SupplierSetPrimaryAttachment`, `SupplierFolder`, `SupplierFolderSub`, `SupplierFolderUpload`, `SupplierFolderUploadSub`, `SupplierFile`, `ContactDetail`, `ContactEdit`, `ContactUpdate`.
- Acceptance asks for one test minimum; the table rows are the single test that covers it.
- Note: `callJSON` issues GET with no body; POST handlers fail at pathID before reading the form, so this works. `SupplierAttachmentUpdate` with id "1" and attID "abc" must 404 before any DB call (pathID order: id then attID, both before `attachmentUploads`).

### 4. Manual-only
- Browse /supplier/abc, /supplier/abc/edit, /contact/abc -> 404 page; /supplier/999999999 and /contact/999999999 -> "not found" error page.
- Edit/save a supplier and contact; confirm redirect and the attachments add/edit/primary/delete flow.
- Supplier folder browse and file open/upload for an ACME-style supplier with a configured root.

## Resolved decisions
1. Splat prefix: build the trim prefix from the raw `r.PathValue("id")` text (`fmt.Sprintf("/supplier/%s/folder/", r.PathValue("id"))`, same for `folder-upload/` and `file/` in `serveSupplierFile`), so trimming matches the URL exactly as today. Only the id handed to helpers is an `int`. For `serveSupplierFile`, which takes `id int`, read `r.PathValue("id")` inside it for the prefix.
2. `supplierFolderUpload(w, r, id int, sub)` takes the parsed id. `SupplierFolderUpload` and `SupplierFolderUploadSub` each call `h.pathID` once and pass it down; `supplierFolderUpload` does not parse.
3. `companyAttachmentDuplicateWarning`'s `attID string` stays a string.

## Open questions (resolved above)
1. Folder/file handlers derive the splat by trimming `r.URL.Path` with a `%s`-formatted id prefix. With an `int` id, `%d` differs from the URL text for ids like `007` or `+7` (Atoi accepts them), so the trim would not match. Default proposed: use `fmt.Sprintf("%d")` as above and accept that non-canonical ids misbehave on folder/file sub-paths; alternative: keep building the prefix from `r.PathValue("id")`. Confirm.
2. `SupplierFolderUploadSub` parses the id and then `supplierFolderUpload` parses again from the request. Default: leave as-is (two `pathID` calls). Alternative: change `supplierFolderUpload` to take `id int`. Confirm.
3. `companyAttachmentDuplicateWarning`'s `attID string` is a template value (empty for create), not a path id; default: keep as `string`. Confirm vs changing to `int` (0 = none).
