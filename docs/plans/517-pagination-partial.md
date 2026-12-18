# #517 Pagination footer: one shared `list_pager` partial

Branch: `feature/517-pagination-partial`. No schema, migration, or seed change. One small JS change (Resolved decision 1).

## Resolved decisions
1. **Pager buttons bind through data attributes, not inline `onclick`** (CLAUDE.md: no inline `on*=` in moved code). In the partial, each button drops `onclick=...` and gains `data-page-nav="prev"` / `data-page-nav="next"`; the classes `page-link page-nav prev|next` stay (renderRows toggles `disabled` through them). In `arx_go/static/shared/app.js`, directly after `function nextPage() {...}` (~line 639), add one delegated listener:
   ```js
   document.addEventListener('click', e => {
       const btn = e.target.closest('[data-page-nav]');
       if (!btn) return;
       if (btn.dataset.pageNav === 'prev') prevPage(); else nextPage();
   });
   ```
   `prevPage`/`nextPage` stay as they are (no other callers once the templates drop `onclick`). Pagination stays in `app.js` (it is part of the list-rendering state, not a separable feature).
2. Footer margin 15px becomes `mt-3` (per the issue).

## Current state (verified)
- 15 templates each paste the same two blocks, back to back, as the last thing in the page's content block (before `{{end}}`, `</div>`, or a `<script>` on the records pages):
  1. `<nav aria-label="Pagination" class="d-flex justify-content-between align-items-center mt-3 pt-3 border-top">` holding `<span class="pagination-info text-body-secondary"></span>` and `<ul class="pagination mb-0">` with two `<li class="page-item"><button type="button" class="page-link page-nav prev|next" onclick="prevPage()|nextPage()">` buttons (labels `&#8592; Previous` / `Next &#8594;`).
  2. `<p class="text-body-secondary" style="margin-top:15px; text-align:right;">Total matching: <strong><span class="record-count">0</span></strong></p>`.
- `arx_go/static/shared/app.js` `renderRows` (~lines 610-627) finds `.pagination-info`, `.record-count`, `.page-nav.prev`, `.page-nav.next` by class via `document.querySelector`. No ids are used. `prevPage()`/`nextPage()` are globals (app.js ~632).
- Every page parses `shared/partials.html` (`arx_go/templates.go`, `files := layout, partials, page`), so a new `{{define}}` in partials.html is visible to all 15 with no `templates.go` change.

## Per-page variations (all 15 diffed)
- Nav block: identical on all 15 apart from leading indentation (8-space on most, 2-space on `records/*`, 4-space nav on `contacts`, etc.). No page-specific ids, labels, or extra elements. No params needed.
- Footer `<p>`: 14 pages have an inline style. Spacing differs only cosmetically: `margin-top:15px; text-align:right;` vs `margin-top: 15px; text-align: right;` (`parts/index`, `records/*`). 15px is about `mt-3` (1rem). `suppliers/supplier_parts_ordered` already uses `class="text-body-secondary text-end mt-3"` with no style; that is the target markup.
- All 15 have the footer; none lacks it.
- Per-page placement is the only difference: the pager always follows the table wrapper `</div>`.

## Partial markup (`list_pager`, no params)
Added to `arx_go/templates/shared/partials.html`:
- the `<nav>` block as above, with `onclick=...` replaced by `data-page-nav="prev|next"` (Resolved decision 1); classes and labels unchanged;
- followed by `<p class="text-body-secondary text-end mt-3">Total matching: <strong><span class="record-count">0</span></strong></p>`.

## File changes
1. `arx_go/templates/shared/partials.html`: add `{{define "list_pager"}}...{{end}}` (place near other small list partials, e.g. after `note_cell`).
2. In each of these 15 files delete the `<nav ...>...</nav>` and the following `<p ...>...</p>` and put `{{template "list_pager"}}` at the same spot (keep the surrounding indentation):
   - `arx_go/templates/contacts/contacts.html`
   - `arx_go/templates/parts/index.html`, `all_builds.html`, `all_lots.html`, `all_units.html`, `part_lot_trace.html`, `part_records.html`, `part_unit_trace.html`
   - `arx_go/templates/pos/pos.html`, `rfqs.html`
   - `arx_go/templates/records/index.html`, `records_index.html`, `test_report.html`
   - `arx_go/templates/suppliers/suppliers.html`, `supplier_parts_ordered.html`
3. `arx_go/static/shared/app.js`: add the delegated listener from Resolved decision 1.
4. `CHANGELOG.md`: one `### Changed` line under the current top version: shared list pager partial, footer inline style replaced by `mt-3 text-end` ([#517](https://github.com/Jolls/arx/issues/517)).
5. Tick the three "Pagination footer" checkboxes in #517 after merge.

## Test plan

### 1. Coverage audit (existing)
- `arx_go/templates_parse_test.go`: `TestParseTemplates` (every page has a `layout:` key), `TestCoreTemplatesParse` (each page parses with layout + partials; would catch an undefined `list_pager` only at parse time of the page that calls it? Go's parser accepts a `{{template}}` to an undefined name, so it does NOT catch a typo; it fails at execute time).
- `arx_go/templates_parse_test.go`: `TestAllListPagesLinkEachOther` renders `parts/all_units` and `all_builds` but asserts only cross-links, not the pager.
- `arx_go/supplier_parts_ordered_test.go`: `TestSupplierPartsOrderedTemplate` asserts `aria-label="Pagination"` appears after the column headers on that page (stays valid). `TestRenderRows_NoRowsWithoutEmptyMessage` / `TestRenderRows_EmptyMessage` run app.js `renderRows` with a stubbed `.pagination-info` (JS side, unchanged).
- `arx_go/filter_row_test.go` / `filter_table_char_test.go` cover filter rows, not the pager.
- Nothing renders the pager markup on the other 13 pages.

### 2. Characterization tests (new; must pass on unchanged code)
New file `arx_go/list_pager_test.go`:
- `TestListPages_PagerHooks`: table of the 15 page keys (`layout:parts/index.html`, ... as listed above). For each, take the template from `parseTemplates(templatesFS)`, render `layout` via `renderToString` + `coreLayoutFakeData` with `ActiveTab` for that dir and the minimum extra keys the page needs to execute (e.g. `Categories`, `TypeOptions`, `Part`, `Supplier`; add whatever an execute error demands). Assert the output contains exactly one each of `class="pagination-info text-body-secondary"`, `page-link page-nav prev`, `page-link page-nav next`, `onclick="prevPage()"`, `onclick="nextPage()"`, `<span class="record-count">0</span>`, `Total matching:`, `aria-label="Pagination"`. Pins what app.js `renderRows` needs on every page. **Knowingly locks in the inline `onclick`**: in the change step, swap those two assertions for `data-page-nav="prev"` / `data-page-nav="next"` and assert no `onclick=` inside the nav.
- Pager text order: `pagination-info` before `page-nav prev` before `page-nav next` before `record-count` (use existing `wantOrder` helper from `supplier_parts_ordered_test.go`).

### 3. Red tests (acceptance criteria; fail today, pass after)
In `arx_go/list_pager_test.go`:
- `TestListPager_PartialDefined`: parse `templates/shared/partials.html` alone with `coreTemplateFuncs()`, execute `list_pager`; assert it contains the nav ids/classes above and `class="text-body-secondary text-end mt-3"`. Fails today: template `list_pager` does not exist.
- `TestListPager_NoPageKeepsOwnCopy`: walk `templatesFS` `templates/**/*.html`; for every file except `shared/partials.html`, assert it does not contain `pagination-info`, `page-nav`, or `record-count`. Fails today on 15 files (`app.js` is not a template, so it is not scanned).
- `TestListPager_AllPagesCallPartial`: for each of the 15 files assert it contains `{{template "list_pager"}}`. Fails today (none do).
- `TestListPager_FooterNoInlineStyle`: for each of the 15 rendered pages (reuse the table from test 2) assert the output between `Total matching:`'s enclosing `<p ` and `</p>` has no `style=` and the `<p` carries `mt-3` and `text-end`. Fails today on 14 pages (supplier_parts_ordered already passes).
- `TestListPager_NoInlineOnclick`: the rendered `list_pager` contains `data-page-nav="prev"` and `data-page-nav="next"` and no `onclick=`. Fails today (partial missing; pages use `onclick`).
- `TestAppJS_PageNavDelegated`: `static/shared/app.js` contains `closest('[data-page-nav]')`. Fails today.
- Update `TestListPages_PagerHooks` to also assert `strings.Count(out, "pagination-info") == 1` (guards double inclusion); passes before and after.

### 4. Manual-only
- On each of the 15 pages: Previous/Next buttons enable and disable at the ends, the "Showing x-y of n (Page p of q)" text updates, and "Total matching" shows the filtered count, right-aligned with similar spacing to before.
- Visual check that the footer gap on the 14 changed pages looks right (15px became 1rem).

## Open questions
None (see Resolved decisions).
