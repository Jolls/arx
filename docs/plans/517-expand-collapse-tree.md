# #517 Expand/collapse tree: one engine for BOM, Lots and RFQ (F1#5)

Branch `feature/517-expand-collapse-tree`. Scope: the "Expand/collapse tree" section of #517 (see the issue's acceptance criteria). Not in scope:
- renaming the `.bom-expand-toggle`/`.bom-sub-row` CSS classes
- the other list-row templates in `app.js`

## Current state (verified)
`static/shared/app.js` holds the three trees:

| | Code | Rows | Notes |
|---|---|---|---|
| BOM | lines 1111-1235: `bomSourceBadge`, `formatBOMQty`, `formatBOMCost`, `buildBOMSubRow`, `insertBOMChildren`, `expandBOMRow`, `collapseBOMRow`, `toggleBOMRow`, `expandAllBOM` (25-level guard), `collapseAllBOM` | `tr[data-item]` | after an insert, re-applies `window.__trColState['bom-table']` |
| Lots | lines 1237-1330: `buildLotSubRow`, `expandLotRow`, `collapseLotRow`, `toggleLotRow`, `expandAllLots`, `collapseAllLots` | `tr[data-path]` | `table.dataset.partId` |
| RFQ | lines 1556-1605: `buildRFQQuoteRow`, `expandRFQRow`, `collapseRFQRow`, `toggleRFQRow`, `expandAllRFQs`, `collapseAllRFQs` | quote rows carry `data-gid` | children are `allRows.find(gid).quotes`, with no fetch |

Inline handlers:
- `ROW_TEMPLATES['/api/rfqs/rows']` (app.js ~289) builds the list row's caret with `onclick="toggleRFQRow(this)"`.
- `templates/parts/part_bom.html:12-13,56`, `templates/parts/part_lots.html:14-15,33` and `templates/pos/rfqs.html:5-6` use inline `onclick` for the caret and for Expand All/Collapse All.
- `buildBOMSubRow` and `buildLotSubRow` emit `onclick` in their caret markup.

`static/table-sort.js:4-5` runs `collapseAllBOM`/`collapseAllLots` (guarded by typeof) at the top of `sortTable`.

`popout_unit_build_test.go` `TestPopoutJS_LotSubRowUnitTrigger` greps `app.js` for `buildLotSubRow`'s popout URL.

`layout.html:62-65` loads `copy.js`, `table-sort.js`, `app.js` and `typeahead.js`.

## Design (names pinned)
New file `static/shared/tree.js`.

**Builders.** These stay top-level functions with unchanged names and bodies, moved verbatim from app.js:
- `bomSourceBadge`
- `formatBOMQty`
- `formatBOMCost`
- `buildBOMSubRow`, minus the `onclick`
- `buildLotSubRow`, minus the `onclick`
- `buildRFQQuoteRow`

**Engine.** An IIFE that exposes `window.Tree = { expand, collapse, expandAll, collapseAll }`.
- A table opts in with `data-tree="bom|lots|rfq"`. `CONFIGS[name]` is `{ children(btn, tr, table) -> array | Promise<array>, buildRow(node, i, tr, btn) -> tr, isDescendant(row, tr) -> bool, afterInsert?(table) }`.
- DOM use is limited to:
  - `closest('tr')` and `closest('table')`
  - `table.querySelectorAll('tbody tr')` and `table.querySelectorAll('.bom-expand-toggle')`, filtered in JS
  - `insertAdjacentElement('afterend')`, `remove()`
  - `get`/`setAttribute('aria-expanded')`, `innerHTML`, `classList.contains`, `dataset`
- `expand(btn)`:
  - returns a Promise that resolves `true` on success and `false` on failure; it never rejects;
  - runs `Promise.resolve().then(() => cfg.children(...))`, then inserts the rows in order after `tr` and calls `afterInsert`;
  - sets the caret open (`aria-expanded="true"`, `&#9662;`);
  - on failure, runs `console.error('Failed to expand row:', err)` and leaves the caret closed.
- `collapse(btn)` removes every `tbody tr` where `isDescendant(row, tr)`, then sets the caret closed (`false`, `&#9656;`).
- `expandAll(table)` is async. It loops while closed toggles exist, with a guard of `MAX_LEVELS = 25` levels. Past the guard it logs `console.error('Expand All: stopped after 25 levels — check for a circular reference.')` and returns. It also returns at the first failed `expand`.
- `collapseAll(table)` removes every `tbody tr` that has class `bom-sub-row`, and closes every open toggle.
- One delegated `document` click listener handles three targets:
  - `e.target.closest('.bom-expand-toggle')` whose `closest('table')` has `data-tree`: toggles it.
  - `closest('[data-tree-expand-all]')`: `expandAll(getElementById(value))`.
  - `closest('[data-tree-collapse-all]')`: `collapseAll(getElementById(value))`.

**Configs.**
- `bom`:
  - children: `fetchJSON('/api/part/' + btn.dataset.partId + '/bom-children')`, then `|| []`
  - buildRow: `buildBOMSubRow(node, tr.dataset.item + '.' + (i + 1))`
  - isDescendant: `row.dataset.item` starts with `tr.dataset.item + '.'`
  - afterInsert: re-apply `window.__trColState[table.id]` if present
- `lots`:
  - children: `fetchJSON('/api/part/' + table.dataset.partId + '/lots/' + btn.dataset.lotId + '/sources')`, then `|| []`
  - buildRow: `buildLotSubRow(node, tr.dataset.path)`
  - isDescendant: `row.dataset.path` starts with `tr.dataset.path + '/'`
- `rfq`:
  - children: find the group in `allRows` by `String(g.gid) === btn.dataset.gid`. If none, throw `new Error('RFQ not loaded')`. Return `group.quotes`.
  - buildRow: `buildRFQQuoteRow(node, btn.dataset.gid)`
  - isDescendant: `row.classList.contains('bom-sub-row') && row.dataset.gid === tr.dataset.gid`

## File changes
1. **Add** `arx_go/static/shared/tree.js` per the design. Delete the moved code from `app.js`: lines 1111-1330 (BOM and Lots blocks, with their section comments) and 1556-1605 (RFQ block).
2. `app.js` `ROW_TEMPLATES['/api/rfqs/rows']`: drop ` onclick="toggleRFQRow(this)"` from the caret.
3. `layout.html`: add `<script src="/static/shared/tree.js?v={{.AppVersion}}"></script>` right after the `app.js` line.
4. Templates:
   - `part_bom.html`:
     - `#bom-table` gets `data-tree="bom"`.
     - The caret loses its `onclick`.
     - The Expand All button gets `data-tree-expand-all="bom-table"` and Collapse All gets `data-tree-collapse-all="bom-table"`; both lose `onclick`.
   - `part_lots.html`: the same changes, with `data-tree="lots"` and `lots-table`.
   - `rfqs.html`: the same buttons, with `rfqs-table`, and `#rfqs-table` gets `data-tree="rfq"`.
5. `table-sort.js:4-5` becomes `var sortedTable = th.closest('table'); if (sortedTable.dataset.tree && window.Tree) Tree.collapseAll(sortedTable);`.
6. `popout_unit_build_test.go` `TestPopoutJS_LotSubRowUnitTrigger` reads `static/shared/tree.js` instead of app.js; the message text says tree.js.
7. `CHANGELOG.md`: add a new `0.8.151` entry under `### Changed`.

## Test plan
### 1. Coverage audit
- `TestPopoutJS_LotSubRowUnitTrigger` is a string pin on `buildLotSubRow`. It moves with the code (file change 6).
- `json_endpoints_test.go` and `route_budget_test.go` cover the `bom-children` and lot `sources` endpoints server-side. They are unaffected.
- No JS behaviour test covers any tree.

### 2. Characterization tests (pass before and after)
New file `arx_go/tree_test.go`. `TestTreeRowBuilders` (node) extracts `buildBOMSubRow`, `buildLotSubRow`, `buildRFQQuoteRow`, `formatBOMQty`, `formatBOMCost` and `bomSourceBadge` with `jsFunc` from `app.js` plus `tree.js` (whichever has each). It stubs:
- `document.createElement`
- `escHtml`
- `BOM_SOURCE_BADGES`/`PO_STATUS_BADGES`

It snapshots each row's `className`, `dataset` and `innerHTML`, with ` onclick="…"` stripped. Cases:
- a BOM child with and without `ChildHasBOM`, plus qty/cost formatting
- a lot with sources
- a lot already in its chain (no caret)
- a unit node
- an RFQ quote row

### 3. Red tests (fail today)
- `TestTreeEngine` (node). It uses a small fake DOM that covers only the DOM calls the design lists; a `tr`'s innerHTML setter parses its first `<button …>` into a fake toggle. It loads `tree.js` and reports `typeof Tree`, so it fails on an assertion today, not a ReferenceError. It asserts:
  - Clicking a BOM caret inserts `1.1` and `1.2` after row `1` (before `2`), opens the caret, and re-applies col state once. A second click removes them and closes the caret.
  - Expand All expands nested levels (`1`, `1.1`, `1.1.1`, `1.2`, `2`), and Collapse All returns to `1`, `2` with every caret closed.
  - A failed fetch leaves the rows unchanged and the caret closed, and Expand All stops after one call.
  - With a circular BOM (each child is the same part), Expand All stops at 25 levels (25 sub-rows).
  - Lots: expanding inserts `12/7` and `12/12`, with no caret on the cycle row. Collapse removes only the descendants.
  - RFQ: the quotes from `allRows` are inserted with `data-gid`. An unknown gid inserts nothing and leaves the caret closed.
  - Expand All and Collapse All buttons with `data-tree-expand-all`/`data-tree-collapse-all` drive the engine through the document click.
- `TestTreeWiring` (static). It asserts:
  - No source under templates/static mentions `toggleBOMRow`, `toggleLotRow`, `toggleRFQRow`, `expandAllBOM`, `collapseAllBOM`, `expandAllLots`, `collapseAllLots`, `expandAllRFQs` or `collapseAllRFQs`.
  - The three tables carry `data-tree="bom|lots|rfq"`, and their pages have the expand-all and collapse-all data attributes.
  - `app.js` has no `bom-sub-row`.
  - `layout.html` loads `shared/tree.js` after `shared/app.js`.
  - `table-sort.js` calls `Tree.collapseAll`.

### 4. Manual-only
- Part → BOM:
  - The carets expand and collapse.
  - Expand All goes through every level; Collapse All resets.
  - Sorting a column collapses first.
  - Hidden columns stay hidden in the inserted rows.
- Part → Lots: the carets, Expand All and Collapse All work. A unit row has no caret.
- POs → RFQs: the carets show the quotes. This holds after paging or filtering too, since the rows are re-rendered. Expand All and Collapse All work.
