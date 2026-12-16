# #512 Delete pass-through wrappers and aliases, add h.users(), toggleUser, requireAdmin

Source: `docs/code-review-2026-12-11.md` R4 and "Rejected or amended" (B6#9, B6#16); lane findings B2#2, B5#4, B6#9, B6#10, B6#16.
All paths are under `arx_go/`. Edit with the Edit tool only (no gofmt -w). After each file, drop imports the edit orphaned (`go build` tells; known ones listed below). Leave `t.Errorf`/`t.Fatalf` message strings in tests as they are; only the calls and types change.

## Resolved decisions
- Delete only the inventory/reports one-line `Handler` wrappers listed in sections 1-2. Wrappers that add behaviour stay (listed per section, with the reason).
- Delete all 19 type aliases that rename a service type. `type User = auth.User` (auth.go) stays.
- `h.users()` replaces the 14 inline `auth.New(handlerDB{h})` sites. The `userByID`/`userByUsername`/`userCount`/`listUsers` helpers stay (their bodies switch to `h.users()`).
- B6#9: `toggleUser(flip, selfGuardMsg)` factory; the four exported handlers stay as thin wrappers; routes.go is unchanged.
- B6#16: only `RequireAdmin`/`RequireAdminJSON` merge into `requireAdmin(deny)`; both exported methods stay (routes.go and tests use them as method values).
- User-confirmed (2026-12-15), resolving the open questions:
  - B1#12/B3#14 items (`applyCategoryTabs`, `ensureDefaultSupplier`, `contactPOs`, `siblingContacts`, the `CNSUID` block) are **out of scope**; leave them untouched.
  - `userByID`/`userByUsername`/`userCount`/`listUsers` **stay**; only their bodies switch to `h.users()`.
  - **Also delete** `fetchUnits` (categories.go) and `listNamedQueries` (named_query.go). Rewrite every caller: `h.fetchUnits(X)` → `h.parts().ListUOMs(X)` at parts.go (`newPartFormLookups` parallel branch ~317, ~451, ~485), sourcing.go (~40, ~333, ~453), reports_integration_test.go (~562); `h.listNamedQueries(X)` → `h.records().ListActiveNamedQueries(X)` at form_def.go (~308), record_view.go (~691), records_writes_integration_test.go (~1031). Update the comment in named_query_settings.go (~41) that names `listNamedQueries` to name `records.ListActiveNamedQueries`.

## 1. Inventory wrappers (lot.go, unit.go, build.go)

Delete each function together with its doc comment, then rewrite every call site. `h.inventory().X(...)` for non-tx forms, `inventory.New(tx).X(...)` for the tx forms (in `performBuild` use the existing `inv` variable instead, same service over the same tx).

lot.go: delete `createLot`, `activeLotsForPart`, `lotBelongsToPart`, `recordGenealogy`, `lotsForPart`, `recentPartLots`, `buildCountForPart`, `fetchLotRow`. Drop the `github.com/shopspring/decimal` import (only `recordGenealogy` used it).
unit.go: delete `unitsForPart`, `recentPartUnits`, `fetchUnitRow`, `unitSerialLocked`. In the `UnitEdit` doc comment, change "(see\n// unitSerialLocked)" to "(see\n// inventory.Service.UnitSerialLocked)".
build.go: delete `activeBuildsForPart`, `fetchBuildOption`.

Kept (add behaviour):
- lot.go `appendLotNote`: stamps `time.Now().In(h.userLocationCtx(ctx))`.
- lot.go `genealogyTraceRoots`: maps `[]traceRoot` to `[]inventory.TraceRoot`. `genealogyTrace` and `traceRoot` stay (wrap a Handler method, not a service method).
- inventory.go `recordInventoryTxn`: stamps the actor (`h.actorName(r)`).

Call-site rewrites (old -> new):

| File / function | Old | New |
|---|---|---|
| build.go `performBuild` | `h.createLot(r.Context(), tx, partID, lotCreateArgs{...}, nil)` | `inv.CreateLot(r.Context(), partID, inventory.LotCreate{...}, nil)` |
| build.go `performBuild` | `h.lotBelongsToPart(r.Context(), tx, picked, l.componentPartID)` | `inv.LotBelongsToPart(r.Context(), picked, l.componentPartID)` |
| build.go `performBuild` | `h.recordGenealogy(r.Context(), tx, *lotID, outputLotID, consumed)` | `inv.RecordGenealogy(r.Context(), *lotID, outputLotID, consumed)` |
| build.go `loadBuildComponents` | `h.activeLotsForPart(ctx, comps[i].PartID)` | `h.inventory().ListActiveLots(ctx, comps[i].PartID)` |
| inventory.go `PartTransactions` | `h.activeLotsForPart(r.Context(), p.ID)` | `h.inventory().ListActiveLots(r.Context(), p.ID)` |
| inventory.go `PartStockAdjust` | `h.lotBelongsToPart(r.Context(), tx, picked, partID)` | `inventory.New(tx).LotBelongsToPart(r.Context(), picked, partID)` |
| inventory.go `PartStockAdjust` | `h.createLot(r.Context(), tx, partID, lotCreateArgs{...}, nil)` | `inventory.New(tx).CreateLot(r.Context(), partID, inventory.LotCreate{...}, nil)` |
| pos.go `POReceive` | `h.createLot(r.Context(), tx, *items[i].PartID, lotCreateArgs{...}, &polID)` | `inventory.New(tx).CreateLot(r.Context(), *items[i].PartID, inventory.LotCreate{...}, &polID)`; add import `"arx/internal/inventory"` |
| record_view.go `loadRecordTrace` | `h.fetchLotRow(ctx, *lotID)` | `h.inventory().GetLot(ctx, *lotID)` |
| record_view.go `loadRecordTrace` | `h.fetchBuildOption(ctx, *buildID)` | `h.inventory().GetBuildOption(ctx, *buildID)` |
| record_view.go `loadRecordTrace` | `h.activeLotsForPart(ctx, record.PartNumberID)` | `h.inventory().ListActiveLots(ctx, record.PartNumberID)` |
| record_view.go `loadRecordTrace` | `h.activeBuildsForPart(ctx, record.PartNumberID)` | `h.inventory().ListBuildOptions(ctx, record.PartNumberID)` |
| parts.go `PartDetail` | `h.recentPartLots(ctx, p.ID, 5)` | `h.inventory().ListRecentPartLots(ctx, p.ID, 5)` |
| parts.go `PartDetail` | `h.recentPartUnits(ctx, p.ID, 5)` | `h.inventory().ListRecentPartUnits(ctx, p.ID, 5)` |
| parts.go `PartDetail` | `h.buildCountForPart(ctx, p.ID)` | `h.inventory().CountPartBuilds(ctx, p.ID)` |
| lot.go `PartLots` | `h.lotsForPart(ctx, pid)` | `h.inventory().ListPartLots(ctx, pid)` |
| lot.go `PartLotTrace`, `LotEdit`, `LotUpdate` | `h.fetchLotRow(r.Context(), lotID)` | `h.inventory().GetLot(r.Context(), lotID)` |
| unit.go `PartUnits` | `h.unitsForPart(ctx, pid)` | `h.inventory().ListPartUnits(ctx, pid)` |
| unit.go `PartUnitTrace`, `UnitEdit`, `UnitUpdate` | `h.fetchUnitRow(r.Context(), unitID)` | `h.inventory().GetUnit(r.Context(), unitID)` |
| unit.go `PartUnitTrace` | `h.fetchBuildOption(ctx, *unit.BuildID)` | `h.inventory().GetBuildOption(ctx, *unit.BuildID)` |
| unit.go `UnitNew` | `h.activeLotsForPart(r.Context(), p.ID)` | `h.inventory().ListActiveLots(r.Context(), p.ID)` |
| unit.go `UnitNew` | `h.activeBuildsForPart(r.Context(), p.ID)` | `h.inventory().ListBuildOptions(r.Context(), p.ID)` |
| unit.go `UnitEdit`, `UnitUpdate` | `h.unitSerialLocked(r.Context(), unitID)` | `h.inventory().UnitSerialLocked(r.Context(), unitID)` |
| unit.go `PopoutUnit` | `h.fetchBuildOption(ctx, *u.BuildID)` | `h.inventory().GetBuildOption(ctx, *u.BuildID)` |

## 2. Reports wrappers (reports.go)

Delete each function with its doc comment: `dashboardOpenPOCount`, `dashboardLowestYieldForms`, `dashboardBelowReorderParts`, `dashboardRecentBuilds`, `querySpendBySupplier`, `querySpendByPart`, `queryOnTimeDelivery`, `queryPOCycleTime`, `queryPartsNoAttachments`, `queryPartsMissingDefaultSupplier`, `queryPartsStaleRollup`, `loadActiveFormOptions`. Then drop the `"arx/internal/inventory"` import (only `dashboardRecentBuilds` used the package; `h.inventory()` is a method).

Kept:
- `dashboardPOsReceivedThisMonth`: supplies `time.Now().In(h.userLocationCtx(ctx))`.
- `dashboardTopFailureModes`, `dashboardStaleWIPRecords`, `dashboardPendingApprovalPOs`, `dashboardRecentLots`, `dashboardRecentActivity`: map rows.

| Function | Old | New |
|---|---|---|
| `ReportsDashboard` | `h.dashboardOpenPOCount(ctx)` | `h.reports().OpenPOCount(ctx)` |
| `ReportsDashboardLowestYield` | `h.dashboardLowestYieldForms(r.Context(), 5)` | `h.reports().LowestYieldForms(r.Context(), 5)` |
| `ReportsDashboardBelowReorder` | `h.dashboardBelowReorderParts(r.Context(), 5)` | `h.reports().BelowReorderParts(r.Context(), 5)` |
| `ReportsDashboardRecentBuilds` | `h.dashboardRecentBuilds(r.Context(), 5)` | `h.inventory().ListRecentBuilds(r.Context(), 5)` |
| `ReportsSpend`, `ReportsSpendBySupplierExportCSV` | `h.querySpendBySupplier(r.Context(), rng)` | `h.reports().SpendBySupplier(r.Context(), rng.serviceRange())` |
| `ReportsSpend`, `ReportsSpendByPartExportCSV` | `h.querySpendByPart(r.Context(), rng)` | `h.reports().SpendByPart(r.Context(), rng.serviceRange())` |
| `ReportsOnTime`, `ReportsOnTimeExportCSV` | `h.queryOnTimeDelivery(r.Context(), rng)` | `h.reports().OnTimeDelivery(r.Context(), rng.serviceRange())` |
| `ReportsCycleTime`, `ReportsCycleTimeExportCSV` | `h.queryPOCycleTime(r.Context(), rng)` | `h.reports().POCycleTime(r.Context(), rng.serviceRange())` |
| `ReportsDataQuality` (ctx) + `ReportsDataQualityNoAttachmentsExportCSV` (r.Context()) | `h.queryPartsNoAttachments(...)` | `h.reports().PartsNoAttachments(...)` |
| `ReportsDataQuality` + `ReportsDataQualityMissingSupplierExportCSV` | `h.queryPartsMissingDefaultSupplier(...)` | `h.reports().PartsMissingDefaultSupplier(...)` |
| `ReportsDataQuality` + `ReportsDataQualityStaleRollupExportCSV` | `h.queryPartsStaleRollup(...)` | `h.reports().PartsStaleRollup(...)` |
| `ReportsYieldPicker`, `ReportsFailureModesPicker` | `h.loadActiveFormOptions(r.Context())` | `h.reports().ActiveFormOptions(r.Context())` |

## 3. Type aliases (19; `User` stays)

Delete each `type X = ...` line with its doc comment and replace every use with the target type. Add the package import where a file lacks it.

| Alias (file) | Target | Uses to rewrite |
|---|---|---|
| `BuildOption` (build.go) | `inventory.BuildOption` | record_view.go `RecordTrace.LinkedBuild`, `.Builds`; unit.go `PartUnitTrace` `var build` |
| `UnitOption` (categories.go) | `parts.UOM` | categories.go `fetchUnits` result; parts.go `newPartFormLookups` result; sourcing.go `PartSourcing` `var units` |
| `LotOption` (lot.go) | `inventory.LotOption` | build.go `buildComponent.Lots`; inventory.go `PartTransactions` `var lots`; record_view.go `RecordTrace.Lots`, the `LotOption{...}` literal in `loadRecordTrace`, `containsLotOption` param; unit.go `UnitNew` `var lots` |
| `lotCreateArgs` (lot.go) | `inventory.LotCreate` | the three literals in section 1 |
| `LotRow` (lot.go) | `inventory.LotRow` | lot.go `PartLots` `var lots`, `lotListRows` param; parts.go `PartDetail` `recentLots`; record_view.go `RecordTrace.LinkedLot` |
| `TraceNode` (lot.go) | `inventory.TraceNode` | lot.go `genealogyTrace`/`genealogyTraceRoots` results, `PartLotTrace` `var ancestors, descendants`; unit.go `PartUnitTrace` same |
| `UnitRow` (unit.go) | `inventory.UnitRow` | unit.go `PartUnits` `var units`, `UnitNew` `UnitRow{}` literal; lot.go `PartLotTrace` `var units`, `unitListRows` param; parts.go `PartDetail` `recentUnits` |
| `NamedQueryInfo` (named_query.go) | `records.NamedQueryInfo` | named_query.go `listNamedQueries` result |
| `dashboardFailureModeItem` (reports.go) | `reports.FailureMode` | `dashboardTopFailureModes` result |
| `dashboardYieldItem` | `reports.FormYield` | (only the deleted wrapper) |
| `dashboardBelowReorderItem` | `reports.BelowReorder` | (only the deleted wrapper) |
| `spendSupplierRow`, `spendPartRow` | `reports.SupplierSpend`, `reports.PartSpend` | (only the deleted wrappers) |
| `onTimeSupplierRow` | `reports.OnTimeSupplier` | (only the deleted wrapper) |
| `cycleTimeStageRow` | `reports.CycleStage` | (only the deleted wrapper) |
| `dataQualityPartRow` | `reports.DataQualityPart` | `dataQualityCSVRows` param |
| `formOption` | `reports.FormOption` | (only the deleted wrapper) |
| `contactOption`, `supplierOption` (settings.go) | `settings.Option` | settings.go `fetchContactOptions`/`fetchSupplierOptions` results, `settingsData` `var poContacts`/`var poSuppliers` |

New imports: parts.go `"arx/internal/inventory"`. (build.go, unit.go, lot.go, inventory.go, record_view.go, categories.go, named_query.go, settings.go, reports.go already import what they need.)

## 4. `h.users()` accessor

services.go: add import `"arx/internal/auth"` (first in the block) and, after `reports()`:
`func (h *Handler) users() *auth.Service { return auth.New(handlerDB{h}) }`

Replace `auth.New(handlerDB{h})` with `h.users()` at all 14 sites:
- auth.go: `userByID`, `userByUsername`, `userCount`, `createUser`, `listUsers`, `SettingsUsersResetPassword`, and the four toggles (these four go away in section 5).
- settings.go: `SettingsAccentColorSave` (~351), `SettingsTimezoneSave` (~374), `SettingsDefaultRouteSave` (~407), `SettingsPreferencesSave` (~747). Then drop settings.go's `"arx/internal/auth"` import (no other use).

## 5. `toggleUser` factory (auth.go)

Add above `SettingsUsersToggleActive`:
```go
// toggleUser builds a user-admin toggle handler: flip one flag on the user in the
// path, then evict their cached row so the change applies on their next request.
// A non-empty selfGuardMsg refuses the caller's own account with that error.
func (h *Handler) toggleUser(flip func(*auth.Service, context.Context, int) error, selfGuardMsg string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.pathID(w, r, "userID")
		if !ok {
			return
		}
		if selfGuardMsg != "" {
			if cu := h.currentUser(r); cu != nil && cu.ID == id {
				http.Redirect(w, r, "/settings?tab=users&error="+selfGuardMsg, http.StatusSeeOther)
				return
			}
		}
		if err := flip(h.users(), r.Context(), id); err != nil {
			http.Redirect(w, r, "/settings?tab=users&error=could+not+update+user", http.StatusSeeOther)
			return
		}
		h.invalidateUserCache(id)
		http.Redirect(w, r, "/settings?tab=users", http.StatusSeeOther)
	}
}
```
Replace each of the four bodies (keep each doc comment):
- `SettingsUsersToggleActive`: `h.toggleUser((*auth.Service).ToggleActive, "cannot+deactivate+your+own+account")(w, r)`
- `SettingsUsersToggleApprove`: `h.toggleUser((*auth.Service).ToggleApprovePO, "")(w, r)`
- `SettingsUsersToggleApproveRecords`: `h.toggleUser((*auth.Service).ToggleApproveRecords, "")(w, r)`
- `SettingsUsersToggleAdmin`: `h.toggleUser((*auth.Service).ToggleAdmin, "cannot+remove+your+own+admin+rights")(w, r)`

routes.go unchanged.

## 6. `requireAdmin(deny)` (middleware.go)

Replace the bodies of `RequireAdmin` and `RequireAdminJSON` (keep their doc comments) and add the helper between them:
```go
// requireAdmin runs next for an admin and deny for anyone else (including no user).
func (h *Handler) requireAdmin(deny http.HandlerFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !h.isAdmin(r) {
				deny(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
```
- `RequireAdmin(next)`: `return h.requireAdmin(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "forbidden", http.StatusForbidden) })(next)`
- `RequireAdminJSON(next)`: `return h.requireAdmin(func(w http.ResponseWriter, r *http.Request) {` then the existing three lines (`Content-Type: application/json`, `WriteHeader(403)`, `json.NewEncoder(w).Encode(map[string]string{"error": "Only an admin can do this."})`) `})(next)`

Leave `RequireAuth`, `RequireAuthOnceConnected`, `RequireAdminOnceConnected`, `AllowSignedOutConnection`, `RequireConnectionEditor` untouched.

## 7. Test files that reference deleted wrappers/aliases

Unit (default build):
- filter_row_test.go: `[]LotRow` -> `[]inventory.LotRow`, `[]UnitRow` -> `[]inventory.UnitRow` (inventory already imported).
- filter_table_char_test.go: `LotRow{}` -> `inventory.LotRow{}`, `UnitRow{}` -> `inventory.UnitRow{}`; add import `"arx/internal/inventory"`.
- unit_source_label_test.go: `UnitRow` (2x) -> `inventory.UnitRow`; add import.

Integration (`//go:build integration`):
- inventory_integration_test.go: `h.createLot(ctx, tx, A, lotCreateArgs{...}, P)` (lines ~94, ~103, ~176) -> `inventory.New(tx).CreateLot(ctx, A, inventory.LotCreate{...}, P)`; `[]TraceNode` (~218) -> `[]inventory.TraceNode`; `h.recentPartLots` -> `h.inventory().ListRecentPartLots`; `h.recentPartUnits` -> `h.inventory().ListRecentPartUnits`; `h.fetchUnitRow` -> `h.inventory().GetUnit`; `h.activeBuildsForPart` -> `h.inventory().ListBuildOptions`; `h.fetchBuildOption` -> `h.inventory().GetBuildOption`. `genealogyTrace`/`genealogyTraceRoots`/`traceRoot`/`appendLotNote` calls stay.
- timestamps_integration_test.go (~126): `h.createLot(ctx, tx, 3007, lotCreateArgs{Description: "itest-192"}, nil)` -> `inventory.New(tx).CreateLot(ctx, 3007, inventory.LotCreate{Description: "itest-192"}, nil)`; add import.
- integration_test.go: `h.unitSerialLocked` (~2570, ~2578) -> `h.inventory().UnitSerialLocked`; `h.lotBelongsToPart(ctx, tx, ...)` (~4863-4872, 4 calls) -> `inventory.New(tx).LotBelongsToPart(ctx, ...)`; `h.lotsForPart` (~4758, ~4787) -> `h.inventory().ListPartLots`; `h.fetchLotRow` (~4820, ~4831) -> `h.inventory().GetLot`; `h.dashboardBelowReorderParts` (~1410) -> `h.reports().BelowReorderParts`; `*dashboardBelowReorderItem` (~1415) -> `*reports.BelowReorder`; `h.querySpendBySupplier(context.Background(), reportDateRange{})` (~7010) -> `h.reports().SpendBySupplier(context.Background(), reports.DateRange{})`; same pattern for `querySpendByPart` (~7043, `SpendByPart`), `queryOnTimeDelivery` (~7081, `OnTimeDelivery`), `queryPOCycleTime` (~7109, `POCycleTime`); `h.queryPartsNoAttachments`/`MissingDefaultSupplier`/`StaleRollup` (~7148/7165/7175) -> `h.reports().PartsNoAttachments`/`PartsMissingDefaultSupplier`/`PartsStaleRollup`; `[]dataQualityPartRow` (~7138) -> `[]reports.DataQualityPart`. Add imports `"arx/internal/inventory"` and `"arx/internal/reports"`.
- reports_integration_test.go: `h.querySpendBySupplier(ctx, rng)` (~95) -> `h.reports().SpendBySupplier(ctx, rng.serviceRange())`; `h.querySpendByPart(ctx, reportDateRange{To: ...})` (~144) -> `h.reports().SpendByPart(ctx, reportDateRange{To: ...}.serviceRange())`; `*onTimeSupplierRow` (~162) -> `*reports.OnTimeSupplier` and `h.queryOnTimeDelivery(ctx, rng)` -> `h.reports().OnTimeDelivery(ctx, rng.serviceRange())`; `*cycleTimeStageRow` (~186) -> `*reports.CycleStage` and `h.queryPOCycleTime(ctx, rng)` -> `h.reports().POCycleTime(ctx, rng.serviceRange())`; `h.dashboardOpenPOCount(ctx)` (~219, ~242) -> `h.reports().OpenPOCount(ctx)`; `*dashboardFailureModeItem` (~267) -> `*reports.FailureMode`; `h.dashboardLowestYieldForms(ctx, 50)` (~284) -> `h.reports().LowestYieldForms(ctx, 50)`; `*dashboardYieldItem` (~288) -> `*reports.FormYield`; `h.loadActiveFormOptions(ctx)` (~364) -> `h.reports().ActiveFormOptions(ctx)`; `*UnitOption` (~584) -> `*parts.UOM`. `dashboardPOsReceivedThisMonth` calls stay. Add imports `"arx/internal/parts"` and `"arx/internal/reports"`.
- dashboard_recent_integration_test.go (~37): `h.dashboardRecentBuilds(t.Context(), 2)` -> `h.inventory().ListRecentBuilds(t.Context(), 2)`.
- auth_settings_integration_test.go (~418): `[]contactOption{...}` -> `[]settings.Option{...}`; add import `"arx/internal/settings"`.

## 8. CHANGELOG.md
New top entry `## [0.8.131] - <date>` with `### Changed`: handlers call the inventory/reports services directly instead of through one-line `Handler` wrappers, the type aliases that only renamed service types are gone (except `User`), auth gets an `h.users()` accessor, the four user-admin toggles share one `toggleUser` factory, and `RequireAdmin`/`RequireAdminJSON` share `requireAdmin`. No behaviour change ([#512](https://github.com/Jolls/arx/issues/512)).

## Verify
- `go build ./...`, `go vet ./...`, `go vet -tags integration ./arx_go/...` (compiles the integration tests), `go test ./...`.
- Integration suite on the local container (`docker compose -f SQL/compose.yml up -d --wait db`, `ARX_TEST_DSN=... go test -tags integration ./arx_go/...`).
- `grep -n "^type [A-Za-z_]* = " arx_go/*.go` lists only `auth.go: type User = auth.User`; `grep -n "auth.New(" arx_go/*.go` lists only services.go.

## Test plan

### 1. Coverage audit (existing)
- Admin gates: settings_admin_gate_test.go `TestRequireAdminMiddlewares` (nil/non-admin/admin through both middlewares; status only), `TestAdminOnlyRoutes_RefuseNonAdmin` (via `buildRouter`, non-admin on every admin route incl. the 4 toggles; plain body `"forbidden\n"`, JSON content type + non-empty `error`), `TestRequireAdminOnceConnected`, `TestRequireConnectionEditor`; middleware_test.go `TestBuildRouter_AllAppRoutesRequireAuth` (anonymous -> 303 `/login` on every route), `TestRequireAuth_*`.
- Latency principle (#290): auth_test.go `TestCachedUserByID_*` (stale GET served + background refresh, mutating request synchronous, no entry synchronous), `TestInvalidateUserCache_RemovesEntry`. None of this code changes.
- Toggles: nonparts_request_test.go `TestNonPartsPages_BadID_Is404Page` (bad `userID` on all 4 -> 404 page); integration_test.go `TestIntegration_SettingsUsersToggleActive_Success` (flip both ways + cache evicted), `_ToggleActive_CannotDeactivateSelf` and `_ToggleAdmin_CannotRemoveOwnAdmin` (exact Location, flag unchanged), `_ToggleApprove_Success`, `_ToggleApproveRecords_Success`, `_ToggleAdmin_Success`; auth_settings_integration_test.go `TestIntegration_AuthUserUpdates_BumpUpdatedAtAndTargetOneRow` (~248, success Location + updated_at on target only), `TestIntegration_AuthToggle_MissingUserIsSilentSuccess`.
- `h.users()` sites: auth_test.go `TestLoginPost_*`; auth_settings_integration_test.go (prefs, PO defaults, `fetchContactOptions` ~418, `SettingsPrefs_SaveAndInvalid`); integration_test.go `TestIntegration_SettingsUsersCreate_*`, reset-password tests.
- Inventory call sites: inventory_integration_test.go (createLot, recentPart*, fetchUnitRow, build options, trace), integration_test.go (lots ~4752-4873, `TestIntegration_UnitSerialLocked`, build ~1583, genealogy ~1824/2313), timestamps_integration_test.go, route_budget_test.go (GET round-trip budgets for PartDetail, lot/unit pages, popouts), filter_row_test.go / filter_table_char_test.go / unit_source_label_test.go (template rendering with LotRow/UnitRow).
- Reports call sites: reports_integration_test.go (spend, on-time, cycle-time, dashboard counts/cards, yield, form options), integration_test.go ~1410 and ~7003-7180, dashboard_recent_integration_test.go.

### 2. Characterization tests (pass before and after)
New file `arx_go/admin_toggle_char_test.go` (unit, no DB):
- `TestRequireAdminMiddlewares_DenyResponse`: for each of `RequireAdmin`, `RequireAdminJSON` and each caller (nil user, `&User{ID: 1}`), wrap `sentinel`, POST `/x` with the user on `ctxUserKey` (as in `TestRequireAdminMiddlewares`). Assert not reached and status 403. RequireAdmin: `Content-Type` == `text/plain; charset=utf-8`, `X-Content-Type-Options` == `nosniff`, body == `"forbidden\n"`. RequireAdminJSON: `Content-Type` == `application/json`, body == `{"error":"Only an admin can do this."}` + `"\n"`. Admin caller (`IsAdmin: true`): reached, status 200, `Content-Type` empty (middleware writes nothing).
- `TestToggleUser_SelfGuard`: `h := testHandler()` (no DB; the guard returns before any query). For `SettingsUsersToggleActive` and `SettingsUsersToggleAdmin`: POST with path value `userID=5` and `&User{ID: 5, IsAdmin: true}` on `ctxUserKey`; seed `h.userCache[5]`. Assert 303, Location `/settings?tab=users&error=cannot+deactivate+your+own+account` / `...&error=cannot+remove+your+own+admin+rights`, and `h.userCache[5]` still present.
- `TestToggleUser_NoSelfGuardOnApprove`: `h := closedDBHandler()`. For `SettingsUsersToggleApprove` and `SettingsUsersToggleApproveRecords`: same self request (id 5 = caller 5), seeded cache entry. Assert 303 with Location `/settings?tab=users&error=could+not+update+user` (reached the DB call, so no self-guard) and `h.userCache[5]` still present (cache not evicted when the flip fails).
- `TestToggleUser_DBErrorRedirect`: `closedDBHandler()`, all four toggles, target `userID=6`, caller `&User{ID: 5, IsAdmin: true}`, seeded `h.userCache[6]`. Assert Location `/settings?tab=users&error=could+not+update+user` and cache entry 6 still present.

Integration, add to auth_settings_integration_test.go:
- `TestIntegration_AuthToggle_InvalidatesCache`: `liveHandler`; create one user via `h.createUser` (username `itest-toggle-cache-<nanos>`, deleted in `t.Cleanup` via `DELETE FROM users WHERE id=$1`). For each of the four toggles: seed `h.userCache[id] = &userCacheEntry{user: &User{ID: id}, expires: time.Now().Add(time.Minute)}`, call with `withUserID(adminCtx(postForm(...)), id)`, assert 303 to `/settings?tab=users` and `h.userCache[id]` absent. (Only toggle-active pins eviction today.) No seed rows needed.

None of these lock in a bug.

### 3. Red tests (fail on current code, pass after)
New file `arx_go/service_wrappers_lint_test.go` (unit, `go/parser` over every non-`_test.go` `*.go` in `arx_go`):
- `TestNoServicePassThroughWrappers`: flag any `func (h *Handler) X(...)` whose body is exactly one `return` of a single call `S.M(args...)` where `S` is `h.inventory()`, `h.reports()`, `inventory.New(...)` or `reports.New(...)`, and no argument expression references the identifier `h`. Message: `call the service directly`. Fails today on the 26 wrappers in sections 1-2; `appendLotNote` and `dashboardPOsReceivedThisMonth` pass (their args use `h`), as do the mapping wrappers (more than one statement).
- `TestNoServiceTypeAliases`: flag any top-level `type X = <pkg>.<Y>` (`ast.TypeSpec` with `Assign` set and a `SelectorExpr` type) except `User`. Message: `use the service type directly`. Fails today on the 19 aliases.
- `TestAuthServiceViaAccessor`: flag any `auth.New(` call outside services.go. Message: `use h.users()`. Fails today on the 14 sites.
The toggle factory and `requireAdmin` are pure refactors with no red test (behaviour is pinned by section 2); `h.users()` existing alone would only be a compile check.

### 4. Manual-only
- Settings > Users as an admin: toggle active/approve/approve-records/admin on another user; each redirects back and the change shows. Toggle active and admin on yourself: error banner, no change.
- As a non-admin, POST a toggle URL and a named-query save (devtools): plain "forbidden" and JSON 403 respectively.
- Open a lot-tracked part: Lots tab, lot trace, lot edit, Units tab, unit trace/edit, Build tab (lot pickers), stock adjust with a new lot, receive a lot-tracked PO line; record edit page with lot/build pickers.
- Reports dashboard cards (open POs, lowest yield, below reorder, recent builds), Spend/On-time/Cycle-time pages and CSV exports, Data Quality page and its three CSVs, Yield and Failure Modes pickers.
