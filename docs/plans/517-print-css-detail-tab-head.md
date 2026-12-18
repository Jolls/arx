# #517 Print CSS and detail-tab head

Branch: `feature/517-print-css-detail-tab-head` (own PR). Scope: `po_print.html` + `record_print.html` shared CSS; back-link + tab-link helpers for `supplier_detail_tabs`, `po_detail_tabs`, `part_detail_tabs`. `part_bom_paste_preview.html` is out of scope.

## Resolved decisions
1. `po_print`'s `* { print-color-adjust:exact }` rule stays inline in `po_print`'s own `@media print` (each page renders exactly as before).
2. `reports_detail_tabs` is converted too: every `<a ... class="detail-tab...">` in it uses `detail_tab_link` (it has no back link, so no `detail_back_link`). Its rendered hrefs/labels/active class stay unchanged.
3. PO flex row: `d-flex flex-wrap align-items-center justify-content-between gap-2 mb-3` on the outer div, `mb-0` on the inner `.detail-tabs`.
4. Define names: `detail_back_link`, `detail_tab_link`.
5. Back-link default labels stay exactly "Vendors List" / "POs List" / "Parts List".
6. `<span class="detail-tab disabled">` placeholders in `part_detail_tabs` stay hand-written.

## Findings (verified in code)
- Print pages render standalone (`templates.go`: `corePrintPages`, key `print:<page>`, parsed with `coreTemplateFuncs()` + only the page file). They do NOT load `shared/partials.html` or the layout. Irrelevant to CSS; a `<link>` to `/static/...` works (`routes.go` serves `staticFS` sub `static` at `/static/*`). The detail-tab partials are in `partials.html`, parsed with every layout page, so new defines there are visible to all three.
- `dict` exists in `coreTemplateFuncs()` (`templatefuncs.go:48`, string-key pairs, errors on odd args/non-string keys).
- Shared CSS between the two pages is byte-identical after renaming, with these exceptions:
  - Root wrapper: `.po-doc` (po_print) vs `.doc` (record_print), both `max-width:800px; margin:0 auto`; print override `max-width:100%`.
  - `po_print` `@media print` additionally has `* { -webkit-print-color-adjust:exact; print-color-adjust:exact; }`; `record_print` does not. Decision: keep each page exact, so that rule stays inline in `po_print`'s own `@media print` block.
  - `po_print` has `.po-meta-strip`, `.po-header`, `.po-meta` names; `record_print` already uses `.doc-header`, `.doc-meta`, `.meta-strip`, `.doc`.
- Shared rule set (goes to the new stylesheet, using `record_print`'s names): `*`, `body`, `.print-btn` (+ `button`, `a`), `.doc`, `.doc-header` (+ `h1`, `.doc-meta`, `.doc-meta strong`), `.meta-strip` (+ `.cell`, `.cell:last-child`, `.cell label`, `.cell span`), `table`, `thead tr`, `th`, `td`, `@page { margin:0 }`, and `@media print { .print-btn{display:none !important} body{padding:12mm} .doc{max-width:100%} }`.
- Page-specific, stays inline:
  - `po_print`: `.po-parties`, `.po-box*`, `td.num`, `tfoot td`, `.totals-row td`, `.total-row td`, `.po-notes*`, and the `* { print-color-adjust }` rule inside `@media print`.
  - `record_print`: `.row-heading`, `.row-heading-2`, `.row-heading-3`, `.pf-pass`, `.pf-fail`, `.pf-missing`.
- Back-link blocks: supplier and po use `class="btn btn-sm btn-secondary mb-2"`; part's has no `mb-2` (its wrapper div already has `mb-2`). Defaults are the literal strings "Back to Vendors List" (`/suppliers`), "Back to POs List" (`/pos`), "Back to Parts List" (`/parts`). Preserve exactly.
- Tab link variants to support: plain; supplier "Edit" has extra class `detail-tab-edit`; part tabs use `$id`/`$sub` locals and sit inside `{{if}}` blocks; part also has `<span class="detail-tab disabled" title=...>` (not links, unchanged).
- Existing `po_detail_tabs` inline styles: outer `display:flex; flex-wrap:wrap; align-items:center; justify-content:space-between; gap:8px; margin-bottom:16px;`, inner `.detail-tabs` `margin-bottom:0;`. Bootstrap equivalents: `d-flex flex-wrap align-items-center justify-content-between gap-2 mb-3` and `mb-0`. (`gap-2` = 0.5rem, `mb-3` = 1rem; 8px/16px at default 16px root. Confirm `.detail-tabs` in `app.css` has no rule making `mb-0` lose; Bootstrap utilities use `!important` so it wins.)

## File changes

### 1. New `arx_go/static/shared/print.css`
Shared rules listed above, in the existing order/values, with `.doc-*` / `.meta-strip` names. Plain CSS, no hardcoded-colour test applies (`layout_theme_test.go` only checks layout head/theme.js; verified it scans no CSS).

### 2. `arx_go/templates/records/record_print.html`
- Add `<link rel="stylesheet" href="/static/shared/print.css">` in `<head>` before `<style>`.
- Remove the shared rules from `<style>`; keep `.row-heading*`, `.pf-*`. Markup unchanged (already `.doc*`, `.meta-strip`).

### 3. `arx_go/templates/pos/po_print.html`
- Add the same `<link>` before `<style>`.
- Remove shared rules; keep `.po-parties`, `.po-box*`, `td.num`, `tfoot td`, `.totals-row td`, `.total-row td`, `.po-notes*`, and an `@media print { * { -webkit-print-color-adjust:exact; print-color-adjust:exact; } }` block.
- Markup renames: `po-doc` -> `doc` (open tag and close usage), `po-header` -> `doc-header`, `po-meta` -> `doc-meta`, `po-meta-strip` -> `meta-strip`. Do not rename `po-parties`, `po-box`, `po-notes`.
- Cascade note: the `<link>` precedes `<style>`, so inline page rules keep winning on equal specificity as before.

### 4. `arx_go/templates/shared/partials.html`
- Add `{{define "detail_back_link"}}` taking a dict: `Nav` (the page's `.`), `Default` URL, `DefaultLabel`, `Class`. Renders `<a href=... class="btn btn-sm btn-secondary{{if .Class}} {{.Class}}{{end}}"><i class="bi bi-arrow-left"></i> Back to {{label}}</a>` where href/label are `NavBackURL`/`NavBackLabel` if `NavBackURL` set, else Default/DefaultLabel. Called as `{{template "detail_back_link" dict "Nav" . "Default" "/suppliers" "DefaultLabel" "Vendors List" "Class" "mb-2"}}` (part passes `"Class" ""`).
- Add `{{define "detail_tab_link"}}` taking a dict: `Href`, `Label`, `Key`, `Active` (current `ActiveDetailTab`), `Class` (extra, optional, e.g. `detail-tab-edit`). Renders `<a href="{{.Href}}" class="detail-tab{{if .Class}} {{.Class}}{{end}}{{if eq .Active .Key}} active{{end}}">{{.Label}}</a>`. Note: the Go `html/template` contextual escaper must accept `.Href` built via `printf` in the caller (e.g. `(printf "/supplier/%d" .Supplier.ID)`); keep hrefs identical in output.
- Replace the back-link blocks and every `<a ... class="detail-tab...">` in `supplier_detail_tabs`, `po_detail_tabs`, `part_detail_tabs` with those calls. Replace every `<a ... class="detail-tab...">` in `reports_detail_tabs` with `detail_tab_link` (Resolved decision 2). Leave `<span class="detail-tab disabled">` spans untouched.
- `po_detail_tabs`: swap the two inline `style=` attributes for the Bootstrap classes above.
- Part: keep `{{$id}}`/`{{$sub}}` locals; pass `$sub` as `Active`.

### 5. `CHANGELOG.md`
Top entry (new patch version), `### Changed`: shared print stylesheet for PO and record print pages; shared detail-tab back link and tab-link partials, used by the supplier, PO, part and reports detail tabs ([#517](https://github.com/Jolls/arx/issues/517)).

## Test plan

### 1. Coverage audit (existing)
- `new_part_button_test.go`: `TestPartDetailTabs_NewPartButton` (back link text for set/unset NavBackURL, order link < New Part button < `class="detail-tabs"`).
- `supplier_parts_ordered_test.go`: `TestSupplierDetailTabs_ExistingLinks` (hrefs in order, exactly one ` active`, `class="detail-tab active"` before "Order History"), `TestSupplierDetailTabs_PartsOrdered`.
- `templates_parse_test.go`: `TestPOPrintTemplateRenders` (po_print renders; money, PO number, part number present); plus `parseTemplates` parse coverage of all pages.
- `render_records_test.go`: `TestRecordPrintMainCell_AttachStepNonMatchingSerial`, `TestRecordPrintMainCell_AttachStepPDFNonMatchingSerial` (record_print renders).
- `copy_clipboard_test.go` lines ~132/176/182: po_print markers (`printPO(this)`, `folder-hint`, `copy.js` script tag) - must still pass.
- No test covers `po_detail_tabs` output, and no test pins back-link classes or the part/supplier/po tab labels or per-tab active class.

### 2. Characterization tests (new, must pass on unchanged code)
New file `arx_go/detail_tabs_render_test.go`, reusing `parseTemplates`, `renderToString`:
- `TestSupplierDetailTabs_Characterization`: render with `Supplier{ID:7}`, `ActiveDetailTab` "edit". Assert exact substrings: back link `class="btn btn-sm btn-secondary mb-2"` with "Back to Vendors List" and `href="/suppliers"` when `NavBackURL==""`; with `NavBackURL:"/po/1", NavBackLabel:"PO 1"` -> `href="/po/1"` and "Back to PO 1". Each of 7 tabs: href + label; Edit anchor has `detail-tab detail-tab-edit active`; other tabs `class="detail-tab"`.
- `TestPODetailTabs_Characterization`: `PO` fixture with `Number`, `Status` draft and rfq; same back-link assertions (`mb-2`, "Back to POs List", `/pos`); tabs Details/Edit/Print / PDF/Folder hrefs (`/po/<n>`, `/edit`, `/print`, `/folder`), active class on the chosen one only; right-side buttons (Duplicate PO / Start RFQ for draft; Add Supplier Quote for rfq) present.
- `TestPartDetailTabs_Characterization`: `parts.Part` with Show* flags all true and again all false; assert back-link classes `btn btn-sm btn-secondary` WITHOUT `mb-2` ("Back to Parts List", `/parts`; set case "Back to PO 1"); each tab href/label and active class; disabled spans (BOM, Build, Order History, Transactions, Pricing) present when flags false with their titles.
- `TestReportsDetailTabs_Characterization`: render `reports_detail_tabs` once per `ActiveDetailTab` key it uses; assert each tab's href + label and that exactly the chosen tab has ` active`.
- Count `class="detail-tab` occurrences per partial (all four) to pin tab counts.

### 3. Red tests (fail today, pass after)
In the same new file or `print_css_test.go`, using `readTemplate`:
- `TestPartialsNoHandWrittenActiveClass`: the whole of `partials.html` contains no `detail-tab{{if eq` and no `"detail-tab{{` outside `define "detail_tab_link"`. Fails today (~37 hits, incl. `reports_detail_tabs`).
- `TestPartialsBackLinkSingleSource`: the three partials contain no literal `Back to {{.NavBackLabel}}`; the shared define contains it exactly once. Fails today (3 copies).
- `TestPODetailTabs_NoInlineStyle`: `po_detail_tabs` body contains no `style=`. Fails today.
- `TestPrintPagesLinkSharedStylesheet`: `po_print.html` and `record_print.html` each contain `href="/static/shared/print.css"`, and `static/shared/print.css` exists in `staticFS`. Fails today.
- `TestPrintPagesNoDuplicatedRules`: neither inline `<style>` contains `.print-btn`, `.doc-header {`, `.meta-strip {`, `table {`. Fails today.
- `TestPOPrintUsesCommonDocClasses`: rendered po_print (reuse `TestPOPrintTemplateRenders` setup) contains `class="doc"`, `doc-header`, `meta-strip`, and none of `po-header`, `po-doc`, `po-meta-strip`, `po-meta"`. Fails today.
- Rendered-output tests from part 2 must stay green (unchanged hrefs/labels/classes).

### 4. Manual-only
- PO print page (`/po/<n>/print`) and an RFQ print: compare screen and print preview before/after (header rule, meta strip, tables, totals, colour shading still prints in PO, buttons hidden in print).
- Record print page: same comparison (row-heading shading, P/F colours, screenshots grid).
- Reports detail tabs: each tab still links and highlights correctly.
- Supplier, PO (draft and RFQ), and Part detail pages: back link, tab bar wrap/spacing, PO buttons row alignment (Bootstrap utilities vs old inline), dark-theme appearance.

## Open questions
None (see Resolved decisions).
