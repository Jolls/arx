# #577 part A: sourcing handlers (B1#5, B1#7)

Behavior-preserving refactor of `arx_go/sourcing.go` and `arx_go/mfg_parts.go`. No other non-test file is touched (none of the group 1 files: parts.go, record_write.go, attachments.go, build.go, pdfthumb.go). `attachments.go` calls `fetchSupplierLinks` and `fetchMfgParts`; both stay, so it is unaffected. CHANGELOG is handled once for the whole PR, not in this part.

## Current differences that must be preserved

Sourcing page (`parts/part_sourcing.html`), three builders:

| | `PartSourcing` (GET) | `SupplierPartEdit` (GET) | `renderSourcingWithError` |
|---|---|---|---|
| Part load | `partTab` with parallel fetch | `partTab(nil)`, then sequential loads | `partTab(nil)`, then sequential loads |
| Editing link | none | `GetSupplierPart(spID, p.ID)` after `pathID("spID")`; not found -> `renderError("Supplier link not found")`; other error -> `renderError("Error retrieving supplier link: "+err)` | `editing` argument |
| Links load error | fatal, `pageErr("Error retrieving supplier links", err)` | fatal, `renderError("Error retrieving supplier links: "+err)` (same text) | ignored |
| Units, prices, attachments | errors ignored | errors ignored | errors ignored |
| Manufacturers | loaded only if `DigiKeyEnabled()`, error ignored | same | same |
| Map keys set | Links, PricesBySupplier, AttachmentsByLink, Units, Manufacturers, DigiKeyEnabled | those + EditingLink | those + EditingLink, AddDraft, Error |

The template treats an absent key and a nil pointer the same (`{{if .EditingLink}}`, `{{if not .EditingLink}}`, `{{if .AddDraft}}`, `{{if .Error}}`), so always setting `EditingLink`, `AddDraft` and `Error` is output-identical.

Mfg-parts page (`parts/mfg_parts.html`), three builders:

| | `PartMfgParts` | `MfgPartEdit` | `renderMfgPartsWithError` |
|---|---|---|---|
| Part load | `partTab` with sequential fetch func | `partTab(nil)`, then sequential loads | `partTab(nil)`, then sequential loads |
| Editing row | none | `GetMfgPart(mid, p.ID)` after `pathID("mid")`; not found -> `renderError("Manufacturer part not found")`; other error -> `renderError("Error retrieving manufacturer part: "+err)` | none (the add form shows, not the edit form) |
| `ListMfgParts` / `ListManufacturers` error | fatal, `pageErr("Error retrieving manufacturer parts" / "Error retrieving manufacturers", err)` | fatal, same text via `renderError` | ignored |
| Map keys | MfgParts, Manufacturers, AttachmentsByLink | those + EditingMfgPart | those + Error |

Write handlers:
- `SupplierPartCreate` failures re-render with `draft` set (`editing` nil), draft ID unset, and messages `"Supplier is required"`, `"Error adding supplier link: "+Atoi err`, the `prepareDigiKeyFiles` error text, or the tx error text (`"Error adding supplier link: ..."` or an `applyDigiKeyImportExtras` error).
- `SupplierPartUpdate` failures re-render with `editing` set to the form values with `ID = spID` (`draft` nil), messages identical except `"Error updating supplier link"`.
- `MfgPartCreate`: empty `mfg_id` or `mpn` -> `renderMfgPartsWithError("Manufacturer and MPN are required")`; Atoi or DB error -> `renderMfgPartsWithError("Error adding manufacturer part: "+err)`; success -> 302 `/part/{id}/mfg-parts`.
- `MfgPartUpdate`: same required check and re-render; Atoi or DB error -> `renderError("Error updating manufacturer part: "+err)` (a plain error page, not the re-render); success -> 302.

## Changes

### arx_go/sourcing.go

1. Add, replacing `renderSourcingWithError`:
   ```go
   type sourcingOpts struct {
       LoadEditing bool                // GET edit page: load the link named by path value "spID"
       Editing     *parts.SupplierPart // failed update: the user's edited values
       Draft       *parts.SupplierPart // failed create: the user's entered values
       Err         string
   }
   func (h *Handler) renderSourcing(w http.ResponseWriter, r *http.Request, opts sourcingOpts)
   ```
   Body: take the body of `PartSourcing` (the `partTab` call with the five parallel branches) with one change: `lenient := opts.Err != ""`; in the links branch, return `pageErr(...)` only when `!lenient`, otherwise ignore the error. After `partTab` returns ok, and if `opts.LoadEditing`: `spID, ok := h.pathID(w, r, "spID")`, `GetSupplierPart(r.Context(), spID, p.ID)`, same two error renders as the current `SupplierPartEdit`, then `opts.Editing = &sp`. The map is the union: Links, EditingLink (`opts.Editing`), AddDraft (`opts.Draft`), PricesBySupplier, AttachmentsByLink, Units, Manufacturers, DigiKeyEnabled, Error (`opts.Err`). `partTab`'s `p` return is needed for the editing lookup.
2. `PartSourcing` becomes `h.renderSourcing(w, r, sourcingOpts{})`. `SupplierPartEdit` becomes `h.renderSourcing(w, r, sourcingOpts{LoadEditing: true})`. Keep the `// ── ... ──` section comments.
3. Add `saveSupplierPart`, holding the sequence now duplicated in `SupplierPartCreate` and `SupplierPartUpdate`:
   ```go
   func (h *Handler) saveSupplierPart(w http.ResponseWriter, r *http.Request, p parts.Part, action string,
       write func(ctx context.Context, svc *parts.Service, sp *parts.SupplierPart) error,
       fail func(msg string))
   ```
   `action` is `"adding"` or `"updating"`. Sequence, in the current order: trim `supplier_id`; empty -> `fail("Supplier is required")`; `Atoi` error -> `fail("Error " + action + " supplier link: " + err.Error())`; `prepareDigiKeyFiles` error -> `fail(err.Error())`; `h.inTx` building `sp := supplierPartFromForm(r)`, calling `write(ctx, parts.New(tx), sp)` and wrapping its error as `fmt.Errorf("Error %s supplier link: %w", action, err)`, then `applyDigiKeyImportExtras`; tx error -> `fail(err.Error())` (after `inTx` has returned, so the rollback has happened, #432); `ensureDefaultSupplier` if prices were inserted; `generateThumbnailFromPhoto` if a photo came back; 302 to `/part/%d/suppliers`. Move the explanatory comments (#62, #432, best-effort thumbnail) with the code.
4. `SupplierPartCreate`: `partForWrite`, then `h.saveSupplierPart(w, r, p, "adding", write, fail)` where `write` sets `sp.PartID = p.ID` and calls `CreateSupplierPart(ctx, *sp)`, and `fail` calls `h.renderSourcing(w, r, sourcingOpts{Draft: supplierPartFromForm(r), Err: msg})`. Keep the doc comment about the DigiKey import (#27).
5. `SupplierPartUpdate`: `partForWrite`, `pathID("spID")`, then `saveSupplierPart(..., "updating", write, fail)` where `write` sets `sp.ID, sp.PartID = spID, p.ID` and calls `UpdateSupplierPart`, and `fail` builds `draft := supplierPartFromForm(r); draft.ID = spID` and calls `h.renderSourcing(w, r, sourcingOpts{Editing: draft, Err: msg})`.
6. Delete `renderSourcingWithError`. Check imports after the edit (`maps`, `sql`, `errors` should all still be used; remove only what the change orphans).

### arx_go/mfg_parts.go

1. Add, replacing `renderMfgPartsWithError`:
   ```go
   type mfgPartsOpts struct {
       LoadEditing bool            // GET edit page: load the row named by path value "mid"
       Err         string
   }
   func (h *Handler) renderMfgParts(w http.ResponseWriter, r *http.Request, opts mfgPartsOpts)
   ```
   Body: the `partTab` call from `PartMfgParts` (sequential fetch func) with `lenient := opts.Err != ""`; when lenient, ignore the `fetchMfgParts` and `ListManufacturers` errors, otherwise return `pageErr` with the current two prefixes. After ok, if `opts.LoadEditing`: `pathID("mid")`, `GetMfgPart(r.Context(), mid, p.ID)`, same two error renders as the current `MfgPartEdit`. Map: MfgParts, EditingMfgPart (nil unless loaded), Manufacturers, AttachmentsByLink, Error.
2. Call `h.parts().ListManufacturers(ctx)` directly and delete `fetchManufacturers`.
3. `PartMfgParts` -> `h.renderMfgParts(w, r, mfgPartsOpts{})`; `MfgPartEdit` -> `mfgPartsOpts{LoadEditing: true}`.
4. Add `mfgPartFromForm(r *http.Request) (parts.MfgPart, error)`: trims `mfg_id`, `mfg_part_number`, `description`; empty `mfg_id` or `mpn` returns a package-level `errMfgPartRequired = errors.New("Manufacturer and MPN are required")`; `strconv.Atoi(mfg_id)` failure returns the raw Atoi error. The caller sets `PartID` (and `ID` for update).
5. `MfgPartCreate`: `mp, err := mfgPartFromForm(r)`; if `errors.Is(err, errMfgPartRequired)` render `Err: err.Error()`; otherwise on any other error, or on `CreateMfgPart` error, render `Err: "Error adding manufacturer part: "+err.Error()`. Success unchanged.
6. `MfgPartUpdate`: same, except non-required errors (Atoi or `UpdateMfgPart`) go to `h.renderError(w, r, "Error updating manufacturer part: "+err.Error())`.

### Test files (comments only)

`arx_go/mfg_parts_integration_test.go` line 43: the comment names `fetchManufacturers`; reword to `ListManufacturers`.

## Test plan

### 1. Coverage audit (existing)
All integration (live DB, `liveHandler`), in `arx_go/`:
- `sourcing_integration_test.go`: `TestIntegration_PartSourcing` (page contains seed row), `TestIntegration_SupplierPartEdit` (+ `_NotFound`, `_WrongPartScope`), `TestIntegration_SupplierPartUpdate` (302 and persisted fields), `_MissingSupplier` (200, "Supplier is required", no write), `TestIntegration_SupplierPartCreate_Fields` (302, trimmed fields, and an update clearing optionals), the `SupplierPartCreate_DigiKey*` tests (prices, new/existing manufacturer, price/MPN exists, `ManufacturerNameTaken` error render and no row, import with files and thumbnail), `SupplierPartDelete*`.
- `mfg_parts_integration_test.go`: `TestIntegration_PartMfgParts`, `MfgPartEdit` (+ `_NotFound`, `_WrongPartScope`), `MfgPartUpdate` (+ `_MissingRequired`, `_WrongPartScope`), `MfgPartCreate` (+ `_EmptyDescription`, `_MissingRequired`, `_Duplicate` re-render), `MfgPartDelete*`.
- `tx_pool_during_tx_integration_test.go`: `TestIntegration_PoolDuringTx_SupplierPartCreate_Failure` and `_SupplierPartUpdate_Failure` (error message shown, no pool deadlock with one connection). These also exercise the new parallel re-render path.
- `part_tab_parallel_integration_test.go` (`partTabs` rows "mfg-parts" and "suppliers": not found, bad id, gate, fault surfaces as the "Error retrieving ..." text), `part_write_gates_integration_test.go` (Create/Update/Edit gates), `route_budget_test.go` (round-trip budgets for `PartMfgParts`, `PartSourcing`, `MfgPartEdit`, `SupplierPartEdit`; budgets are maxima, so the edit pages may only improve), `smoke_post_test.go` (create posts).
- Unit tests: none exist for these handlers.

### 2. Characterization tests (new; must pass on unchanged code)
All integration, added to the existing files. They use existing seed rows only (part 3002, supplier link 4002 under supplier 1002, mfg part 4101 "CX-4471") plus the existing `seedPart`/`seedSupplier`/`seedSupplierPart`/`seedMfgPart` helpers. None knowingly locks in a bug.

In `sourcing_integration_test.go`:
- `TestIntegration_SupplierPartCreate_MissingSupplier_KeepsDraft`: POST create with empty `supplier_id` and `supplier_pn`, `lead_time`, `supplier_name` set; expect 200, "Supplier is required", the entered values in the body, `<details open>` for the add form, no "Edit Supplier Link", and 0 rows written.
- `TestIntegration_SupplierPartCreate_BadSupplierID`: `supplier_id=abc`; expect 200 and "Error adding supplier link: strconv.Atoi".
- `TestIntegration_SupplierPartCreate_FailureKeepsDraft`: `unit_id=999999999` (FK failure, as in the pool test); expect "Error adding supplier link", the entered `supplier_pn` in the body, add form open, 0 rows.
- `TestIntegration_SupplierPartUpdate_FailureKeepsEditing`: `unit_id=999999999`; expect 200, "Error updating supplier link", "Edit Supplier Link" present, the entered `supplier_pn` in the edit form, `action="/part/{id}/suppliers/{spID}"`, no add-form `<details`, and the stored row unchanged.
- `TestIntegration_SupplierPartUpdate_BadSupplierID`: `supplier_id=abc`; expect 200 and "Error updating supplier link: strconv.Atoi".
- `TestIntegration_PartSourcing_NoEditForm`: `PartSourcing(3002)` body contains the add form and not "Edit Supplier Link". `TestIntegration_SupplierPartEdit` already asserts the row appears; extend a new test `TestIntegration_SupplierPartEdit_ShowsEditFormOnly` asserting "Edit Supplier Link", the `action` URL with 4002, and no add-form `<details`.
- `TestIntegration_SupplierPartCreate_Redirect`: assert the 302 `Location` is `/part/{id}/suppliers` (existing tests only call `assert302`); same for update.

In `mfg_parts_integration_test.go`:
- `TestIntegration_MfgPartCreate_BadMfgID`: `mfg_id=abc`; expect 200 re-render with "Error adding manufacturer part: strconv.Atoi".
- `TestIntegration_MfgPartUpdate_BadMfgID`: `mfg_id=abc`; expect the plain error page with "Error updating manufacturer part: strconv.Atoi" (not the re-render: no "Add Manufacturer Part" form), row unchanged.
- `TestIntegration_MfgPartUpdate_MissingRequired_ShowsAddForm`: extend the existing check (or new test) to assert the re-render contains "Add Manufacturer Part" and not "Edit Manufacturer Part" (current behavior: the edit state is dropped).
- `TestIntegration_MfgPartCreate_Redirect` / `MfgPartUpdate` redirect: assert `Location` is `/part/{id}/mfg-parts`.
- `TestIntegration_MfgPartEdit_ShowsEditFormOnly`: "Edit Manufacturer Part" present, no "Add Manufacturer Part".

### 3. Red tests
None: behavior-preserving refactor.

### 4. Manual-only
- With DigiKey configured, open a part's Suppliers tab, confirm the manufacturer picker in the DigiKey lookup still lists manufacturers (the integration suite has `DigiKeyEnabled()` false, so the `Manufacturers` load on the sourcing page is not covered).
- DigiKey lookup then add a supplier with prices and photo; confirm redirect, prices, and thumbnail.
- Edit a supplier link, submit an invalid value, and confirm the edit form stays open with the typed values.

New seed data: none.

## Verification
`go build ./... && go vet ./... && go test ./...` from the repo root, then the integration suite against the local container (`docker compose -f SQL/compose.yml up -d --wait db`, explicit `ARX_TEST_DSN`, restart `db` between runs). Run the new characterization tests against the unchanged code first, then after the refactor.

## Resolved decisions
1. Load errors: preserve today's behavior exactly. List-load errors are ignored when `opts.Err != ""` (error re-render) and fatal otherwise, as described above.
2. Load order: accepted. The merged render loads the lists through `partTab` first and the editing row after it. The only visible change is a missing editing row combined with a simultaneous list-load failure, which then shows the list error instead of "not found".
