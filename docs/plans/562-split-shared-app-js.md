# #562 Split `shared/app.js` into one file per feature

Branch: `feature/562-split-app-js`, off `main`. Pure move: no logic change, no reformatting, no renames. Line numbers below are from `arx_go/static/shared/app.js` (1327 lines) at plan time; cut by the named declarations if they have drifted. Repo is not gofmt-clean, so edit Go files surgically.

## Facts that drive the split
- Classic scripts: top-level `let`/`const` are shared across files through the global lexical scope; top-level `function` declarations also become `window.*` (records_index.html relies on `window.syncColWidths`, `window.onRowsRendered`, `window.__trColState`; inline `onclick="exportCSV()"` on parts/pos list pages relies on a global `exportCSV`). Keep every moved function a plain `function` declaration.
- No other file uses a moved global at load time. At call time: `tree.js` uses `BOM_SOURCE_BADGES`, `PO_STATUS_BADGES`, `allRows`, `escHtml`; `paste_result_image.js` uses `wireImgHoverPreview`; `price_history.js` and `typeahead.js` use `escHtml`; `records_index.html` uses `window.syncColWidths` / `window.__trColState` / sets `window.onRowsRendered`.
- Multi-tab confirmed: list engine (`data-rows-url` on contacts, parts, pos, records, suppliers), columns (`data-col-table` on parts and records), popout (`data-popout-url` on contacts, parts, pos, records, reports, suppliers), image hover (`attachment_link` in `shared/partials.html`, plus records pages), section tabs (layout), scrolling tables (`.table-wrapper` on every tab), detail tabs (`.detail-tabs` on parts, records, suppliers, contacts, pos, reports). Only `[data-dashboard-card]` is single-tab (reports/dashboard.html).
- Listener-order constraint (must be preserved): the list `DOMContentLoaded` listener (calls `initColumnOrder()`, which sets `colTable`) must be registered BEFORE the column-visibility `DOMContentLoaded` listener (its `applyState` checks `table === colTable`). So `list.js` loads before `columns.js`. All other `DOMContentLoaded` listeners and the immediately-run blocks touch disjoint DOM and are order-independent; they keep their original relative order anyway. The delegated `click` listeners keep order: page-nav (list.js) before section popdown close-all (section-tabs.js).
- No load-time cross-file use: `list.js` and `columns.js` reference each other's names only inside function bodies / event listeners (`filterThs`, `colKeyAt`, `defaultIndex`, `colKeys`, `initColumnOrder`, `syncColWidths`, `allRows`, `applyFilters`), all run after every script has loaded.

## New file layout (all under `arx_go/static/`)
Each moved block is cut verbatim, with its existing comment, and appended to the new file after the first-line comment shown. `;(function` in popout.js keeps its leading semicolon.

| File | First line (exact) | Receives (from current app.js) |
|---|---|---|
| `shared/app.js` (kept) | banner rewritten, see below | `escHtml` (145-148), `fetchJSON` and its comment (150-158), `useFixedDropdownStrategy` + its comment + its `DOMContentLoaded` listener (712-723). Reason: page-wide Bootstrap/helper code, not list-specific. |
| `shared/list.js` | `// List engine (#562): row builders, filters, sort, pagination, URL view state, CSV export. Moved out of shared/app.js; loaded by layout.html after app.js and before columns.js (its DOMContentLoaded listener must register first).` | lines 5-143 (`ROWS_PER_PAGE`, `currentPage`, `allRows`, `sortCol`, `sortDir`, `activeTable`, `PO_STATUS_BADGES`, `RFQ_STATUS_BADGES`, `BOM_SOURCE_BADGES`, `_applyState`, `saveFilterStateToURL`, `restoreFilterStateFromURL`); lines 160-710 (`DASH`, `dashIfEmpty`, `noteCell`, `ROW_BUILDERS`, `CELL_TEXT`, `TR_STATUS_BADGE`, `ROW_BUILDER_PATTERNS`, `resolveRowConfig`, `compileGlob` ... `loadListRows`, `exportCSV`, incl. the `[data-page-nav]` click listener); lines 725-741 (the list-init `DOMContentLoaded` listener); lines 1190-1200 (the #258 filter-input `aria-label` listener). Reason for badges/ROW_BUILDERS/CELL_TEXT: list-engine data. The aria-label listener moves up to sit after the list-init listener; it only sets attributes, so its order relative to the other listeners is irrelevant. |
| `shared/columns.js` | `// Column reorder, resize and visibility (#101, #20, #386). Moved out of shared/app.js; loads after list.js so its DOMContentLoaded listener runs after the list init that sets colTable.` | lines 743-1084 in order: `COL_PINNED`, `colKeys`, `colOrder`, `colOrderKey`, `colResetBar`, `COL_MIN_W`, `colWidths`, `colWidthsKey`, `colTable`, `colWidthsBar`, `colKeyAt`, `defaultIndex`, `filterThs`, `reorderRowCells`, `applyColumnOrder`, `moveColumn`, `initColumnOrder`, `saveColWidths`, `syncColWidths`, `resetColWidths`, `initColumnResize`, and the column-visibility `DOMContentLoaded` listener. (`colKeyAt`/`defaultIndex`/`filterThs` are used by list.js at call time; they stay here because they read column state.) |
| `shared/popout.js` | `// Hover popout (#365). Moved out of shared/app.js; loaded by layout.html.` | lines 1086-1160 (comment + `;(function () { ... })()`). |
| `shared/section-tabs.js` | `// Section tab popdown and section memory. Moved out of shared/app.js; loaded by layout.html.` | lines 1233-1310: the `if (window.matchMedia('(hover: hover)').matches) { ... }` popdown block, then the section-memory IIFE (keep this order). |
| `shared/scroll-regions.js` | `// Keyboard-reachable scrolling table boxes (#258). Moved out of shared/app.js; loaded by layout.html.` | lines 1202-1231 (`markScrollingTables` + the `ResizeObserver` listener). |
| `shared/detail-tabs.js` | `// Phone detail-tab row (#16). Moved out of shared/app.js; loaded by layout.html.` | lines 1178-1188 (the centre-active-tab listener). |
| `shared/img-hover.js` | `// Lazy image hover preview. Moved out of shared/app.js; loaded by layout.html. wireImgHoverPreview is global: records/paste_result_image.js calls it.` | lines 1312-1327 (`wireImgHoverPreview` + its listener). |
| `reports/dashboard.js` (new dir `static/reports/`; `//go:embed static` picks it up) | `// Reports dashboard lazy cards (#435). Moved out of shared/app.js; loaded by templates/reports/dashboard.html only.` | lines 1162-1176. |

Drop the original `// Reports dashboard lazy cards (#435): ...` first comment line only if it duplicates the new first line; otherwise keep the original comment under the new first line.

New `app.js` banner (replace lines 1-3):
```
/* =============================================================
   Arx Parts Master — shared helpers (escHtml, fetchJSON, ...)
   Loads first; the feature files in static/shared/ follow it.
   ============================================================= */
```

## Template edits
1. `arx_go/templates/shared/layout.html`, replace line 64 (`app.js` tag) and keep lines 65-66, so the block reads, in this order, each as `<script src="/static/shared/X.js?v={{.AppVersion}}"></script>`:
   `app.js`, `list.js`, `columns.js`, `popout.js`, `section-tabs.js`, `scroll-regions.js`, `detail-tabs.js`, `img-hover.js`, `tree.js`, `typeahead.js`; then the existing `ExtraScript` line and inline script unchanged. (copy.js and table-sort.js stay before app.js.) tree.js after list.js because it reads `BOM_SOURCE_BADGES`, `PO_STATUS_BADGES`, `allRows`.
2. `arx_go/templates/reports/dashboard.html`: in the `content` template, add before its closing `{{end}}` (after the last `</div>`, currently line ~147), following the settings.html pattern: `<script src="/static/reports/dashboard.js?v={{.AppVersion}}"></script>`.
3. Comment-only edits:
   - `templates/reports/dashboard.html:154` `arx_go/static/shared/app.js` -> `arx_go/static/reports/dashboard.js`.
   - `templates/shared/partials.html:195` `shared/app.js renderRows` -> `shared/list.js renderRows`.
   - `templates/shared/popouts.html:2` `static/shared/app.js` -> `static/shared/popout.js`.
   - `static/app.css:119` `shared/app.js` -> `shared/section-tabs.js`; `static/app.css:205` `from app.js (#258)` -> `from shared/scroll-regions.js (#258)`.
   - `static/records/paste_result_image.js:5-6` `static/shared/app.js` -> `static/shared/img-hover.js`.
   - Leave `price_history.js:156` and `settings/settings.js:4` (they name escHtml/fetchJSON, still in app.js), and every `records/app.js` reference.

## Go test edits (all in `arx_go/`)
New helper, in `popout_cache_test.go`, replacing `readAppJS` (rename every caller):
```go
// sharedJSFiles is the former shared/app.js, split per feature (#562), in layout load order.
var sharedJSFiles = []string{"static/shared/app.js", "static/shared/list.js", "static/shared/columns.js",
	"static/shared/popout.js", "static/shared/section-tabs.js", "static/shared/scroll-regions.js",
	"static/shared/detail-tabs.js", "static/shared/img-hover.js", "static/reports/dashboard.js"}

// readAllSharedJS concatenates sharedJSFiles, for "this string is nowhere in the old app.js" checks.
func readAllSharedJS(t *testing.T) string { ... readStatic each, join "\n;\n" ... }
```
(`readStatic` is in typeahead_static_test.go.)

| File / test | Edit |
|---|---|
| `export_csv_test.go` `runExportCSV` (line 46) and doc comment (38) | read `static/shared/list.js` (all six functions are there); comment "runs list.js exportCSV()". |
| `filter_terms_test.go` `runFilterCases` (58) | read `static/shared/list.js`; `jsFunc` fatal message "not found in app.js" -> "not found in source". |
| `supplier_parts_ordered_test.go` `runAppJS` (55-70) | rename to keep; read `static/shared/app.js` then `static/shared/list.js` and pass `appSrc + "\n" + listSrc` as `src` (renderRows is in list.js; `TestSupplierPOLineRowBuilder` slices `src[:index of "\nfunction compileGlob("]`, which then includes app.js's `escHtml` and list.js's row builders, as before). Update the comment on line 55. |
| `filter_row_test.go` `TestRowBuildersCoverListEndpoints` (59, 65) | `os.ReadFile("static/shared/list.js")`; message "list.js: ...". |
| `list_pager_test.go` `TestAppJS_PageNavDelegated` (118-125) | rename `TestListJS_PageNavDelegated`; read `static/shared/list.js`; message "list.js has no delegated ..."; line 14 and 117 comments -> list.js. |
| `list_state_test.go` `TestListStateURLOnly` | `src := readAllSharedJS(t)`; messages say "shared JS". |
| `popout_cache_test.go` | `TestPopoutJS_CachesByURL`, `TestPopoutJS_CacheHasTTL`: `readStatic(t, "static/shared/popout.js")`, messages "popout.js ..."; `TestPopoutJS_GridBelowMinURLInterpolated`: `readStatic(t, "static/shared/list.js")`. Replace `readAppJS` with `readAllSharedJS` as above. |
| `popout_unit_build_test.go` | `TestPopoutJS_ThumbMechanismRemoved` (102): `readAllSharedJS(t)`; `TestUnitAndBuildCellTriggers` (145-146): `readStatic(t, "static/shared/list.js")`, label "list.js", comment line 143 -> list.js. |
| `review_lane_bugs_test.go` `TestImgHoverWiring_SharedOnly` (56-62) | `shared := read("static/shared/img-hover.js")`; messages "static/shared/img-hover.js should define and apply wireImgHoverPreview" / "it should live only in shared/img-hover.js". |
| `tree_test.go` | `treeSources` (13) and line 283: `readAllSharedJS(t)` instead of `readAppJS(t)`. Line 287-289 unchanged (tree still after app.js). |
| `typeahead_static_test.go` | no change (escHtml stays in app.js). |
| `decimal_test.go:43` comment | `shared/app.js` -> `shared/tree.js` (the `toFixed` calls are in tree.js `formatBOMCost`). |
| `popout_integration_test.go:205` comment | "checked in app.js" -> "checked in shared/list.js". |

## Docs
- `docs/conventions.md` line 141: replace the Shared helpers bullet with:
  `- **Shared helpers** (\`escHtml\`, \`fetchJSON\`) live once in \`static/shared/app.js\`, which loads first; don't redefine them in a page. The shared features are one file each, loaded by \`layout.html\` after it in this order: \`list.js\` (list engine: row builders, filters, sort, pagination, URL state, CSV export), \`columns.js\` (column order/resize/visibility; must follow \`list.js\`), \`popout.js\`, \`section-tabs.js\`, \`scroll-regions.js\`, \`detail-tabs.js\`, \`img-hover.js\`, then \`tree.js\` and \`typeahead.js\`. A feature file may use another file's globals only inside functions and listeners, never at load time. The dashboard cards are single-tab, so \`static/reports/dashboard.js\` is loaded by \`reports/dashboard.html\` alone. These files load at the end of \`layout.html\`, after the page content, so inline page code calls them from \`DOMContentLoaded\` or an event handler, not at parse time.`
- `CLAUDE.md` line 108 (`escHtml`/`fetchJSON` live only in `shared/app.js`) stays correct; no edit.
- `CHANGELOG.md`: above the current top entry (`## [0.8.156] - 2026-12-18`) add:
```
## [0.8.157] - 2026-12-18
### Changed
- `static/shared/app.js` is split into one file per feature (`list.js`, `columns.js`, `popout.js`, `section-tabs.js`, `scroll-regions.js`, `detail-tabs.js`, `img-hover.js`, and `static/reports/dashboard.js` for the dashboard cards); `app.js` keeps only `escHtml`, `fetchJSON` and the dropdown helper, with no behaviour change ([#562](https://github.com/Jolls/arx/issues/562))
```
(Version is parsed from the top CHANGELOG entry; do not touch main.go.)

## Test plan

### 1. Coverage audit (existing tests that already cover moved code; must pass after the edits above)
- List engine: `export_csv_test.go` TestExportCSV_PartsCharacterization / _UnknownURLNoop / _Lots / _LotsFiltered / _LotsAllPages / _Units / _Builds (exportCSV, matchesRow, filter terms via node); `filter_terms_test.go` TestFilterTermsJS_Characterization, TestFilterTermsJS_Terms (compileGlob, termMatcher, parseFilterTerms, makeTextFilter, matchesRow via node); `filter_row_test.go` TestRowBuildersCoverListEndpoints; `supplier_parts_ordered_test.go` TestRenderRows_NoRowsWithoutEmptyMessage, TestRenderRows_EmptyMessage, TestSupplierPOLineRowBuilder (renderRows, resolveRowConfig/ROW_BUILDERS via node); `list_pager_test.go` TestAppJS_PageNavDelegated (-> TestListJS_PageNavDelegated); `list_state_test.go` TestListStateURLOnly; `popout_cache_test.go` TestPopoutJS_GridBelowMinURLInterpolated; `popout_unit_build_test.go` TestUnitAndBuildCellTriggers.
- Popout: `popout_cache_test.go` TestPopoutJS_CachesByURL, TestPopoutJS_CacheHasTTL; `popout_unit_build_test.go` TestPopoutJS_ThumbMechanismRemoved.
- Image hover: `review_lane_bugs_test.go` TestImgHoverWiring_SharedOnly.
- Helpers kept in app.js: `typeahead_static_test.go` TestEscHtmlBehaviour_AppJS, TestEscHtmlDefinedOnlyInAppJS, TestTypeaheadJSLoadedByLayout.
- Tree/layout order: `tree_test.go` TestTreeRowBuilders, TestTreeEngine, TestTreeWiring.
- Dashboard cards: `templates_parse_test.go` TestReportsDashboardCardsRender covers the server fragments only; nothing covers the client loader.
- Not covered by any test: column reorder/resize/visibility, section popdown + memory, scrolling-table marks, detail-tab centering, DOMContentLoaded order, global/lexical-scope integrity across the split.

### 2. Characterization tests (new, in `arx_go/app_js_split_test.go`; must pass on the unchanged single-app.js code)
- `TestLayoutScriptsLoadInOrder`: feasible with the node pattern in `export_csv_test.go` / `copy_clipboard_test.go`. Steps: parse `templates/shared/layout.html` for every `<script src="/static/shared/...js?v={{.AppVersion}}">` tag at or after the `app.js` tag, in document order; read each from `staticFS`; run under node (`exec.LookPath("node")`, else `t.Skip`) with `vm.createContext` holding a minimal stub (`document` with `addEventListener` recording `[type, fn]`, `querySelector` -> null, `querySelectorAll` -> `[]`, `getElementById` -> null, `body`; `window` = the context with `matchMedia: () => ({matches: false})`, `location: {pathname: '/', search: '', hash: ''}`, `localStorage` get/set/remove no-ops, `history.replaceState`, `ResizeObserver` class, `getComputedStyle`, `CSS.escape`, `bootstrap.Dropdown.getOrCreateInstance`, `fetch` returning a never-resolving promise, `performance`, `URL.createObjectURL`). Run each file with `new vm.Script(src, {filename}).runInContext(ctx)` in layout order (this shares the global lexical scope, so a redeclared `let/const` or a load-time ReferenceError throws). Then call every recorded `DOMContentLoaded` listener in registration order. Assert no throw, and `vm.runInContext('typeof X')` is not `'undefined'` for `escHtml`, `fetchJSON`, `exportCSV`, `loadListRows`, `renderRows`, `initColumnOrder`, `syncColWidths`, `markScrollingTables`, `wireImgHoverPreview`, `buildBOMSubRow`. If tree.js or typeahead.js need more stubs than a few lines, extend the stub; if a script still cannot load under the stub, report it instead of dropping it silently (open item for the implementer, not a decision to skip). Passes today because the single app.js defines all of them.

### 3. Red tests (new, same file; fail on current code, pass after)
- `TestAppJSSplit_FeatureFilesDefineEntryPoints`: table path -> required substrings: `list.js`: `function loadListRows(`, `function exportCSV(`, `const ROW_BUILDERS`, `function saveFilterStateToURL(`; `columns.js`: `function initColumnOrder(`, `function initColumnResize(`, `data-col-table`; `popout.js`: `TTL_MS = 45000`; `section-tabs.js`: `.section-popdown`, `arx.section.`; `scroll-regions.js`: `function markScrollingTables(`; `detail-tabs.js`: `.detail-tabs .detail-tab.active`; `img-hover.js`: `function wireImgHoverPreview(`; `reports/dashboard.js`: `data-dashboard-card`. Fails today: the files do not exist.
- `TestAppJSSplit_AppJSKeepsOnlyHelpers`: app.js contains `function escHtml(`, `function fetchJSON(`, `function useFixedDropdownStrategy(`; contains none of `ROW_BUILDERS`, `function loadListRows`, `initColumnOrder`, `TTL_MS`, `section-popdown`, `markScrollingTables`, `wireImgHoverPreview`, `data-dashboard-card`, `detail-tab`. Fails today: app.js still holds all of them.
- `TestAppJSSplit_DashboardLoaderOnlyOnDashboardPage`: `templates/reports/dashboard.html` contains `<script src="/static/reports/dashboard.js?v={{.AppVersion}}"></script>`; no other `.html` under templates (use `walkSources`) mentions `reports/dashboard.js`, so `layout.html` does not load it; among `.js` files, only `static/reports/dashboard.js` contains `dashboardCard`. Fails today: no script tag, and app.js contains `dashboardCard`.
- `TestAppJSSplit_LayoutScriptOrder`: each tag `<script src="/static/shared/X.js?v={{.AppVersion}}"></script>` is present in `layout.html` with strictly increasing index in this order: `app.js`, `list.js`, `columns.js`, `popout.js`, `section-tabs.js`, `scroll-regions.js`, `detail-tabs.js`, `img-hover.js`, `tree.js`, `typeahead.js`. Fails today: new tags absent. This also pins the list-before-columns listener-order constraint.
- Existing tests updated in the table above also act as red tests (they read the new paths and fail until the files exist).

### 4. Manual-only (browser)
- Parts, POs, Lots, Units, Builds, Suppliers, Contacts, Records lists: rows load, filter, sort, paginate; reload and Back keep the URL view; Export CSV downloads.
- Column drag-reorder, resize handle (incl. double-click reset), Reset buttons, and the Columns dropdown hide/show; hidden columns survive a reload and a page change; Records list select column still lines up after toggling columns.
- Hover popouts (part number, PO, unit, build, Below Min badge, reports page) open, flip, and stay open when moving onto them.
- Reports -> Dashboard: every card fills in; a failed card shows "Failed to load." Open another page and confirm no console errors referencing `dashboard`.
- Section tabs: hover popdown opens/closes, ArrowDown/Left/Right/Esc keyboard nav, remembered section label after switching main tabs.
- Narrow-window phone layout: active detail tab centred; a table box that overflows gets a tab stop; image attachment hover preview (parts, records, a freshly pasted result image); expand/collapse trees on BOM, Lots, RFQs.
- Browser console clean on first load (no ReferenceError / "already been declared").

## Resolved decisions
- #258 filter-input aria-label listener → `list.js`, after the list-init listener (as specified above).
- `useFixedDropdownStrategy` stays in `app.js`.
- Phone detail-tab centering → `shared/detail-tabs.js`.
- Test helper: `readAllSharedJS` for absence checks, specific file for presence checks (as specified above).
- `TestLayoutScriptsLoadInOrder` covers every layout shared script from `app.js` on, including `tree.js` and `typeahead.js`; extend the stub as needed, and stop and ask if one still can't load.

## Verification
From repo root: `go build ./... && go vet ./... && go test ./arx_go/...` (node on PATH for the node-run tests). Then grep to confirm no stale pointers: `rg -n "shared/app\.js" arx_go --glob '!**/records/**'` should show only escHtml/fetchJSON references and `layout.html`.
