# #514 Cut serial DB reads on Settings, part BOM/transactions, startup and connection save

All paths are under the repo root. Round trips are the critical path (`parallel` adds the longest branch). Assumes #512 is applied first: the call is `h.inventory().ListActiveLots(ctx, partID)` (no `activeLotsForPart` wrapper). No `gofmt -w`.

## Resolved decisions
- Primary-attachment JOIN keeps today's semantics exactly: `GetPartAttachment` does NOT filter `is_active` (a soft-deleted primary still shows) and matches `id AND part_id` (a primary id belonging to another part shows nothing). The JOIN must be `LEFT JOIN part_attachment pa ON pa.id = p.primary_attachment_id AND pa.part_id = p.id` with no `is_active` condition.
- `CheckSchemaVersion` returns nothing and has no error path (it writes `schemaMismatch`/`dbConnError` via `update`); startup and connection save both ignore it identically, so there is no behaviour to preserve beyond order independence.
- Reload loaders are safe to run concurrently: each writes a distinct field (`schemaMismatch`+`dbConnError`; `companyLogo`; `partCategories`; `cfg.DigiKeyClientID/Secret`) only inside `h.update` (copy-and-swap under `stateMu`), and none reads `dbConnError`. They read through `appConfigGetOr`/`h.parts()` which only need `h.database()`.
- `fetchContactOptions` and `fetchSupplierOptions` change from `(r *http.Request, ...)` to `(ctx context.Context, ...)` so the parallel branch uses its own ctx (stats and cancellation). Two callers: `settingsData` and `arx_go/auth_settings_integration_test.go` (lines ~417, 421, 432; pass `req.Context()`).
- Seed: part 3004 (MFG-1001, category MFG so the BOM tab applies) gets primary attachment 8102 (seeded Drawing attachment, `https://example.com/drawings/widget-housing.pdf`). No seeded part has a primary today (seed line 73 NULLs them; nothing sets one). Lot-tracked part with lots already exists: 3007 (RAW-1002, `tracking_mode='lot'`, active lots 8301 and 8303, ledger rows 5901-5904, category RAW has inventory visible). 3005 is `serial`, so not lot-tracked (existing 1 round trip / 2 queries pin stays valid for the BOM tab; the transactions pin changes, see below).

- User-confirmed (2026-12-15): the seed row 3004 → 8102 above; the `ctx` signature change above; the primary attachment lives in a new `PrimaryAtt *models.Attachment` field on `models.Part`, filled by `fetchPartBasic` (no signature change for `fetchPartBasic`).
- Settings budget: set it to the count the `[PROFILE]` line reports on the local-container run (derived as 2). If the measured count differs from 2, use the measured count and note it in the plan.

## 1. Settings: one parallel group (`arx_go/settings.go`)

`settingsData`, inside `if h.database() != nil && !connectionOnly {`:
1. Keep the `if u := h.currentUser(r); u != nil { ... }` block but remove only the `poContacts = ...` / `poSuppliers = ...` calls and the `poReceiverName` loop from it (keep `poContactID`, `poReceiverID`, accent/landing/timezone assignments). Hoist `u := h.currentUser(r)` above the group so branches can read it.
2. Replace the six serial reads and the existing 2-branch `parallel` with one `_ = parallel(r.Context(), ...)` of 8 branches, each returning nil and writing only its own variables:
   - `attachmentCategories = strings.Join(h.loadAttachmentCategories(ctx), ",")`
   - `partNumbering = h.loadBaseNumberConfig(ctx)`
   - `if u != nil { poContacts = h.fetchContactOptions(ctx, poReceiverID) }` (`poReceiverID` is set before the group)
   - `if u != nil { poSuppliers = h.fetchSupplierOptions(ctx) }`
   - users: `var err error; users, err = h.listUsers(ctx); if err != nil { usersError = "could not load users: " + err.Error() }`
   - named queries: same shape with `h.loadNamedQueriesFull(ctx)` and `namedQueriesError = "could not load named queries: " + err.Error()`
   - `partNumberingPreview, _ = h.nextBaseNumber(ctx)`
   - `numberingDoc, numberingDocErr = h.numberingDoc(ctx)`
   Each branch declares its own `err` (no shared `err`).
3. After the group: `for _, s := range poSuppliers { if s.ID == poReceiverID { poReceiverName = s.Name; break } }` (only meaningful when `u != nil`; `poReceiverID` is 0 otherwise, as today).
4. Update the comment above the old pair ("Neither read is fatal...") to cover the whole group.
5. `fetchContactOptions(ctx context.Context, companyID int)` / `fetchSupplierOptions(ctx context.Context)`: call `settings.New(handlerDB{h}).ContactOptions(ctx, companyID)` / `SupplierOptions(ctx)`. Check `net/http` is still imported (yes, used elsewhere). Update the 3 test call sites noted above.

New Settings budget: **2**. Derivation: before = 8 (six serial reads at 1 each + the pair, whose longest branch `nextBaseNumber` is 2: `loadBaseNumberConfig` then `ListPartNumbers`). After, everything is one group and the longest branch is still `nextBaseNumber` = 2. `arx_go/route_budget_test.go` line 111: change `8` to `2` (the `"settings"` row only). Confirm with the `[PROFILE] settings` line from `TestIntegration_RouteRoundTrips` before committing the number; if it prints something other than 2, use the printed count.

## 2. Part BOM: primary attachment inside `GetPartBasic`

1. `internal/parts/parts.sql` `GetPartBasic`: add to the select list `pa.id AS primary_att_id, COALESCE(pa.file_name, '') AS primary_att_file_name, COALESCE(pa.category, '') AS primary_att_category, COALESCE(pa.part_revision, '') AS primary_att_part_revision` and change `FROM part p WHERE p.id = ...` to `FROM part p LEFT JOIN part_attachment pa ON pa.id = p.primary_attachment_id AND pa.part_id = p.id WHERE p.id = sqlc.arg(id)`. Update the leading comment (header + primary attachment). Run `sqlc generate` (repo root); commit `internal/dbq`.
2. `internal/parts/parts.go`: add `PrimaryAttID *int`, `PrimaryAttFileName`, `PrimaryAttCategory`, `PrimaryAttRevision string` to `PartBasic`; map them in `GetPartBasic`.
3. `arx_go/models/part.go`: add `PrimaryAtt *Attachment // primary attachment row when set and it belongs to this part; nil otherwise` to `Part`.
4. `arx_go/parts.go` `fetchPartBasic`: after building `p`, `if b.PrimaryAttID != nil { p.PrimaryAtt = &models.Attachment{ID: *b.PrimaryAttID, FileName: b.PrimaryAttFileName, Category: b.PrimaryAttCategory, PartRevision: b.PrimaryAttRevision} }`.
5. `PartBOM` (`arx_go/parts.go` ~664): replace `data["PrimaryAtt"] = h.partPrimaryAttachment(r.Context(), p)` with `data["PrimaryAtt"] = p.PrimaryAtt`. `partPrimaryAttachment` stays (still used by `PartDetail`, ~line 187).

## 3. Part transactions: lots in the `partTab` fetch

`PartTransactions` (`arx_go/inventory.go`): replace the `fetch` closure and the post-`partTab` lot block:
- Declare `var lots []LotOption` and `var lotsErr error` beside `rows`.
- `fetch` becomes a nested `parallel(ctx, ...)` (nestable) with two branches returning nil: ledger (`rows, ledgerErr = h.inventory().ListLedger(ctx, pid)`) and lots (`lots, lotsErr = h.inventory().ListActiveLots(ctx, pid)`); `fetch` returns `pageErr("Error retrieving transactions", ledgerErr)`.
- After `partTab` succeeds: `if p.IsLotTracked { if lotsErr != nil { h.renderError(w, r, "Error retrieving lots: "+lotsErr.Error()); return } } else { lots = nil }`. Order is preserved: ledger error (via `partTab`) still wins over the lots error; a lots error for a non-lot-tracked part is ignored.
- Delete the old `if p.IsLotTracked { ... activeLotsForPart ... }` block.
- Cost accepted by the issue: one extra (discarded) query for non-lot-tracked parts, no extra round trip.

## 4. `reloadDBState` (`arx_go/handler.go`, next to the loaders)

```go
// reloadDBState refreshes everything cached from the database after a connect or a
// connection change. The loaders write separate state fields through update (serialised
// by stateMu), so they run in one parallel group (#514).
func (h *Handler) reloadDBState(ctx context.Context) {
	_ = parallel(ctx,
		func(ctx context.Context) error { h.CheckSchemaVersion(ctx); return nil },
		func(ctx context.Context) error { h.loadCompanyLogo(ctx); return nil },
		func(ctx context.Context) error { h.loadPartCategories(ctx); return nil },
		func(ctx context.Context) error { h.loadDigiKeyCredentials(ctx); return nil },
	)
}
```
- `arx_go/main.go` ~66-69: replace the four calls with `h.reloadDBState(context.Background())`.
- `arx_go/settings.go` `SettingsSave` ~638-641: replace the four calls with `h.reloadDBState(r.Context())` (keep `old.close()` after it).
- `SettingsSaveDigiKey` (settings.go ~332) unchanged.

## 5. Other files
- `arx_go/route_budget_test.go`: settings budget 8 to 2 (section 1).
- `SQL/seed_test_data.sql`: after the `part_attachment` insert at line ~302-304 (the 8101/8102 block), add `UPDATE part SET primary_attachment_id = 8102 WHERE id = 3004;` with a comment (#514: part BOM primary-attachment fixture). No new table, no setval change, no migration, no SCHEMA.md change. Part 3005's sentinel row is untouched.
- ArxDev needs a human reseed for this seed row (tell the user; do not run it). The local container gets a fresh seed.
- `CHANGELOG.md`: one entry (Changed) under the branch's version, link `https://github.com/Jolls/arx/issues/514`.

## Test plan

Run integration tests on the local throwaway container (restart `db` before the run for a fresh seed).

### 1. Coverage audit
- Settings page: `TestIntegration_RouteRoundTrips` (settings row, marker "tester"); `TestSettings_ShowsLoadWarnings` (`settings_load_errors_test.go`); `TestIntegration_SettingsOptions_ContactsAndSuppliers`, `TestIntegration_SettingsAttachmentCategories_OrderAndClear`, `TestIntegration_SettingsPrefs_SaveAndInvalid` (`auth_settings_integration_test.go`).
- Not covered: the Settings page's users / named-queries / numbering degraded states (`UsersError`, `NamedQueriesError`, `NumberingDocFailed`).
- Part BOM: `TestIntegration_PartTabs_*` (`part_tab_parallel_integration_test.go`: NotFound, InvalidID, NotApplicable, TabErrorSurfaces, PartLoadErrorWins, RoundTrips) at part 3005; `TestIntegration_RouteRoundTrips` "part BOM"; `part_nav_render_integration_test.go`. Not covered: a part that has a primary attachment.
- Part transactions: same `PartTabs` tests at 3005 (not lot-tracked); `TestIntegration_RouteRoundTrips` "part transactions"; `inventory_integration_test.go` (renders 3007 transactions, status only); `popout_integration_test.go:153` (3007 transactions contains `/popout/po/`). Not covered: the lot picker options for a lot-tracked part, lots error surfacing.
- Reloaders: `TestIntegration_CheckSchemaVersionStates` (`reports_integration_test.go`), `categories_integration_test.go` (`loadPartCategories`), `TestIntegration_SettingsSave_TestModeSwap` (`settings_save_integration_test.go`, asserts `partCategories` populated after save).
- `DetailPage` for `PartDetail` primary attachment is untouched (uses `partPrimaryAttachment`).

### 2. Characterization tests (must pass on unchanged code, after the seed row is added)
In `arx_go/part_tab_parallel_integration_test.go` unless noted. Tests that mutate seed rows restore them with `defer`.
- `TestIntegration_PartBOM_PrimaryAttachmentShown`: GET BOM for 3004; body contains `https://example.com/drawings/widget-housing.pdf` inside the header bar (`Primary Attachment` cell). Pins the header link.
- `TestIntegration_PartBOM_PrimaryAttachmentSoftDeletedStillShown`: set `part_attachment` 8102 `is_active = FALSE` (via `h.database().ExecContext`), GET BOM 3004, link still present, restore. Knowingly locks in current behaviour (the primary renders even when soft-deleted); the issue requires identical semantics.
- `TestIntegration_PartBOM_PrimaryAttachmentOfOtherPartIgnored`: set 3004's `primary_attachment_id = 8101` (belongs to 3002), GET BOM 3004, body has no `example.com/datasheets/m3x8-shcs.pdf` link in the header bar; restore to 8102.
- `TestIntegration_PartTransactions_LotPicker`: GET transactions for 3007; body contains `<option value="8301">` and `<option value="8303">` (labels `8301 (vendor SS304-LOT-0088)`, `8303`). Pins the lot picker for a lot-tracked part.
- `TestIntegration_PartTransactions_NoLotPickerForUntracked`: GET transactions for 3005 (serial, not lot-tracked); body has no `name="lot_id"` options (`<option value="83`).
- `TestIntegration_PartTransactions_LotsErrorSurfaces`: `withFault(t, h, "ListActiveLots")`, GET 3007; body has `Error retrieving lots:` and `injected fault`.
- `TestIntegration_PartTransactions_LotsErrorIgnoredWhenUntracked`: same fault, GET 3005; status 200, body has no `injected fault` (lots are never read today for 3005; must stay true after the unconditional read).
- `TestIntegration_Settings_ReadFailuresDegrade` (new, in `arx_go/auth_settings_integration_test.go`): for each of `ListNamedQueries` and `ListUsers`, `withFault`, GET `/settings` through `getThroughMux` as the seeded admin; status 200 and body has `could not load named queries` / `could not load users`. Pins that a failed read degrades one card, not the page.

### 3. Red tests (fail on current code, pass after)
- `TestIntegration_RouteRoundTrips` with the settings budget lowered 8 to 2 (`route_budget_test.go`). Fails today: 8 round trips (6 serial reads plus the 2-deep pair).
- `TestIntegration_PartBOM_PrimaryAttachmentRoundTrips` (in `part_tab_parallel_integration_test.go`): BOM for 3004 via `withStats`; asserts 1 round trip / 2 queries (part-with-JOIN, `ListBOMLines`). Fails today: 2 round trips / 3 queries (separate `GetPartAttachment` after `partTab`).
- `TestIntegration_PartTransactions_LotTrackedRoundTrips`: transactions for 3007 via `withStats`; asserts 1 round trip / 3 queries (part, ledger, active lots). Fails today: 2 round trips / 3 queries.
- Update the `partTabs` table row for `transactions` (3005) from `1, 2` to `1, 3`: the lots read now runs unconditionally. Fails today (2 queries); `TestIntegration_PartTabs_RoundTrips` then passes. The `bom` row (3005, no primary) stays `1, 2`.

### 4. Manual-only
- Startup: launch the app against ArxDev; schema-mismatch banner, company logo, part categories and DigiKey credentials all populated; startup is not slower than before.
- Connection save: Settings, save a changed connection (and the test-mode swap); page reloads with the new database's logo, categories, DigiKey fields and the correct schema-version / connection-error state.
- Settings page in the browser: all tabs (My Preferences contacts/suppliers dropdowns, users, named queries, numbering preview and document) look as before.
- Part BOM for 3004 shows the primary attachment in the header bar; transactions for 3007 shows the lot picker.
- ArxDev reseed (human action) before running the integration suite there.
