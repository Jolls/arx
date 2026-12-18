# #517 Copy-to-clipboard: one shared helper (6 sites)

Branch `feature/517-copy-to-clipboard`. Scope: only the six `navigator.clipboard.writeText` sites. Not in scope: exportCSV, rest of po_print's script, JS type-checking.

## Current state (verified)
- `arx_go/static/table-sort.js`: `copyTableTSV(tableId, btnId, header, cellFn)` and `copyBulkOrderList(tableId, btnId, delimiter)` each bind a click listener on `#btnId` and call `navigator.clipboard.writeText(...)` with their own `Copied!`/`Copy failed` feedback (2 s). Callers: `templates/parts/part_build_cost.html` (`copyTableTSV`, inside DOMContentLoaded), `templates/pos/po_detail.html:437` (`copyBulkOrderList`).
- `arx_go/templates/records/test_report.html`: inline script, click on `#copy-report` builds TSV from `window.currentFilteredRows` with `HEADERS`, own feedback.
- `arx_go/templates/shared/local_dir.html`: `<button onclick="copyDirPath()" id="copy-btn" ...>Copy Path</button>`, plus a `<script>` defining `copyDirPath()` reading `#dir-path` textContent.
- `arx_go/templates/shared/partials.html` `abspath_link` (line ~1): icon-only button with `data-path` and inline `onclick="navigator.clipboard.writeText(...)"`, no feedback.
- `arx_go/templates/pos/po_print.html`: standalone page (own `<html>`, NOT the shared layout, rendered by `renderPrint`; data has no `AppVersion`). `printPO(btn)` calls `navigator.clipboard.writeText(path)` then sets `#folder-hint` to "Folder path copied".
- `arx_go/templates/shared/layout.html` lines 62-65 load `table-sort.js`, `shared/app.js`, `shared/typeahead.js` at end of body (`?v={{.AppVersion}}`).
- `static/shared/typeahead.js` auto-bind pattern: `bind(el)`, `bindAll(root)`, `init()` runs `bindAll(document)` and a `MutationObserver` on added nodes, `readyState` check, `window.Typeahead = {...}`.

## Design (names pinned)
New file `arx_go/static/shared/copy.js` (used by PM, PO, TR, suppliers tabs), IIFE, same bind/MutationObserver/readyState structure as typeahead.js. Exposes `window.Copy = { copyText, bind }`.

- `Copy.copyText(text, btn)` returns the `navigator.clipboard.writeText(text)` promise chain. `btn` optional.
  - If `navigator.clipboard` is missing, treat as failure (rejected promise path).
  - With `btn`: store original `innerHTML` once (on `btn._copyOrig`, only if no feedback is currently showing; clear any pending `btn._copyTimer` first), set feedback via `innerHTML`, `setTimeout(restore, 2000)` restoring `btn._copyOrig`.
  - Icon-only = `btn.textContent.trim() === ''` (checked before the swap). Feedback markup:
    - labelled success: `<i class="bi bi-check-lg"></i> Copied!`
    - labelled failure: `Copy failed`
    - icon-only success: `<i class="bi bi-check-lg"></i>`
    - icon-only failure: `<i class="bi bi-x-lg"></i>`
  - Promise resolves on success; failure is swallowed after feedback (no unhandled rejection) and resolves to `false`; success resolves `true`. (po_print uses this boolean.)
- Auto-bind attribute: `data-copy` on any `button`. Text source, in order: `data-copy-target="<element id>"` (uses that element's `textContent`), else `data-copy="<literal text>"`. Click handler calls `Copy.copyText(text, btn)`. Bound once per element (mark `btn._copyBound`).

## File changes
1. **Add** `arx_go/static/shared/copy.js` per design above.
2. `arx_go/templates/shared/layout.html`: add `<script src="/static/shared/copy.js?v={{.AppVersion}}"></script>` immediately before the `table-sort.js` line (so it is defined before every later script and inline page script).
3. `arx_go/static/table-sort.js`: in `copyTableTSV` and `copyBulkOrderList` remove `defaultLabel`, and replace the `navigator.clipboard.writeText(...).then().catch()` block with `Copy.copyText(lines.join('\n'), btn);`. Signatures, selectors, row filtering and output unchanged.
4. `arx_go/templates/records/test_report.html`: in the click handler replace `original` + writeText chain with `Copy.copyText(lines.join('\n'), btn);`. `HEADERS` and row mapping unchanged. Button markup unchanged (labelled).
5. `arx_go/templates/shared/local_dir.html`: button becomes `<button type="button" data-copy data-copy-target="dir-path" id="copy-btn" class="btn btn-secondary" style=...>Copy Path</button>` (no `onclick`); delete the whole `<script>function copyDirPath...</script>` block (orphaned by this change).
6. `arx_go/templates/shared/partials.html` `abspath_link`: button drops `onclick`, uses `data-copy="{{.}}"` (remove now-redundant `data-path`; grep confirmed only this partial uses it: re-grep `data-path` before deleting).
7. `arx_go/templates/pos/po_print.html`: add `<script src="/static/shared/copy.js"></script>` in `<head>` (see Open question 1). In `printPO`, replace the `navigator.clipboard.writeText(path).then(...).catch(...)` with `Copy.copyText(path).then(function(ok) { if (!ok) return; ...same hint update... });`. Keep `if (path)` guard, `onclick="printPO(this)"`, the hint text and the rest of the script untouched.
8. `CHANGELOG.md`: add to the current top version under `### Changed`: one line "Copy buttons share one helper; the path-copy icon now shows Copied/failed feedback ([#517](https://github.com/Jolls/arx/issues/517))". Check whether an unreleased 0.8.x entry for this PR exists first; add under it, else new top entry.
9. `docs/conventions.md` #516 section: no change except where it says "Existing ones move as each feature is extracted (#517)": leave as is (other #517 items remain).

## Test plan

### 1. Coverage audit
- `arx_go/rollup_cost_integration_test.go:614` (integration): asserts part_build_cost page contains `id="copy-build-cost"`, "Copy for Excel", `copyTableTSV(`. Covers the caller wiring only.
- `arx_go/templates_parse_test.go`: `TestPOPrintTemplateRenders` (po_print renders with `POFolderPath:""`; does not check printPO/hint), template parse tests list `shared/local_dir.html` (parse/render only, line ~250).
- `arx_go/typeahead_static_test.go`: `walkSources`, `readStatic`, `readStaticOrEmpty`, `TestEscHtmlBehaviour_AppJS` (node pattern, uses `jsFunc` from `filter_terms_test.go`, skips if node missing), `TestEscHtmlDefinedOnlyInAppJS`, `TestSupplierTypeaheadRemoved`. Pattern to copy.
- Nothing covers `copyBulkOrderList`, test_report copy, `abspath_link`, `local_dir` copy button, or any JS clipboard behavior. No existing test pins the code being replaced as-is (no test references `copyDirPath`, `writeText`, or abspath `onclick`).

### 2. Characterization tests (pass on unchanged code)
New file `arx_go/copy_clipboard_test.go` (package main):
- `TestCopyHelpers_TableSortOutput` (node, skip if missing): load `static/table-sort.js` into `node -e` with stub `navigator.clipboard.writeText` capturing the arg, fake `document.getElementById` returning a fake button (`innerHTML`, `addEventListener` capturing the click handler), fake `document.querySelector('#t tbody')` returning fake rows. Assert `copyTableTSV` output: header joined by `\t`, rows with `style.display==='none'` skipped, `cellFn` honored; `copyBulkOrderList` with `comma`, `tab`, `newline` delimiters and rows missing `data-bulk-pn`/`data-bulk-qty` skipped. Captured text must be identical before and after the change.
- `TestCopySites_PagesKeepCallers`: string-pins that `part_build_cost.html` contains `copyTableTSV('build-cost-table', 'copy-build-cost'`, `po_detail.html` contains `copyBulkOrderList('po-line-items-table', 'copy-bulk-order-btn'`, `test_report.html` contains `id="copy-report"` and the HEADERS list `['Serial Number', 'Part Number', 'Record Date', 'Result Date', 'Result', 'P/F', 'Comment']`, `po_print.html` contains `onclick="printPO(this)"`, `Folder path copied`, `id="folder-hint"`.

### 3. Red tests (fail today, pass after)
Same file:
- `TestWriteTextInExactlyOnePlace`: via `walkSources`, count files containing `navigator.clipboard.writeText`; assert exactly one and it is `static/shared/copy.js`. Fails today: 6 files.
- `TestNoInlineOnclickInCopyButtons`: `shared/partials.html` abspath_link block and `shared/local_dir.html` contain `data-copy` and no `onclick`; `local_dir.html` has no `copyDirPath`. Fails today: both have `onclick`.
- `TestAbspathLinkRender`: render `abspath_link` (template set as in `templates_parse_test.go`) with a path; output has `data-copy="<path>"` and no `onclick`. Fails today.
- `TestLayoutLoadsCopyBeforeTableSort`: `layout.html` contains `/static/shared/copy.js` at an index lower than `/static/table-sort.js`. Fails today.
- `TestPOPrintLoadsCopyJS`: `po_print.html` contains `shared/copy.js` and no `writeText`. Fails today.
- `TestCopyText_Feedback` (node, skip if missing; stubs: `window={}`, `document={readyState:'complete',addEventListener(){},querySelectorAll(){return []}}`, `MutationObserver` no-op class, `setTimeout` capturing fn+delay, `navigator.clipboard.writeText` resolve/reject). Table cases, fake button `{innerHTML, textContent}`:
  - labelled + success: innerHTML `<i class="bi bi-check-lg"></i> Copied!`, delay 2000, after running timer innerHTML restored to original.
  - labelled + failure: `Copy failed`, restored after timer.
  - icon-only (`textContent:''`) success: `<i class="bi bi-check-lg"></i>`; failure: `<i class="bi bi-x-lg"></i>`; both restored.
  - no `navigator.clipboard`: failure path, no throw.
  - double click during feedback: restored value is the true original, not the feedback markup.
  - `copyText` with no btn resolves `true`/`false`.
  Fails today: `static/shared/copy.js` does not exist.
- `TestCopyBinding_DataAttr` (node, same stubs plus fake `document.querySelectorAll('[data-copy]')` returning buttons with `getAttribute`/`addEventListener` capturing click; fake `getElementById` for `data-copy-target`): clicking a `data-copy="x"` button writes `x`; a `data-copy` + `data-copy-target="dir-path"` button writes that element's textContent. Fails today (no file).
- `TestTableSortUsesSharedCopy`: `table-sort.js` contains `Copy.copyText(` and no `writeText`; `test_report.html` contains `Copy.copyText(`. Fails today.

### 4. Manual-only
- Browser: build-cost "Copy for Excel", PO "bulk order" copy, test report "Copy for Excel" (paste across pages, default column order), local dir "Copy Path": each shows Copied! then original label after 2 s.
- abspath_link icon (part detail, supplier attachments): icon flips to check for 2 s; paste to confirm path.
- Failure feedback (e.g. insecure context / clipboard denied): "Copy failed" / X icon.
- PO print page: Print / Save PDF copies folder path, hint reads "Folder path copied", print dialog still opens.
- Elements added after load (any dynamically inserted `data-copy` button) copy on click.

## Resolved decisions
1. po_print loads `<script src="/static/shared/copy.js"></script>` with no `?v=` query. `pos.go` is unchanged. Static files carry no cache headers and the embedded FS sends no Last-Modified, so browsers revalidate rather than cache heuristically.
2. A single `data-copy` attribute, as designed: literal text in its value, or empty plus `data-copy-target="<id>"`.
