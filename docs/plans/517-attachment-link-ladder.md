# Plan: #517 — Attachment-link ladder (F2#1)

## Resolved decisions (owner, 2026-12-18)
All five questions below are resolved as option **A** / yes, which is what the plan body already assumes:
1. PDF **and** image `LOCAL:` files open in a new tab on every page; other files download.
2. `where_used` uses the shared rule (non-PDF/non-image files download).
3. Abs paths render `abspath_link` everywhere (where_used gains the copy button); PO passes `TextOnly` and keeps showing `VendorPartNumber`.
4. Default folder label is `displayLink` (part_detail drops the raw `LOCAL:` prefix; where_used shows the relative path).
5. Plain text uses Bootstrap `font-monospace small`; abs-path output is wrapped in the same span where `TextClass` is set.

This deliberately changes visible link text and open behavior on some pages; #517's "what users see stays the same per page" criterion is superseded by these decisions.

Implementation notes (as built):
- `attachTarget` also carries `Label` (the default visible text per kind), so the partial needs no per-kind label logic.
- The popout's "folder opens in a new tab" is a `FolderNewTab` param (affects folder links only), not a general `NewTab`.
- `TextClass` is `font-monospace` (not `font-monospace small`) for `attachment_link`, supplier attachments and popouts: the span wraps abs paths too, and `small` would shrink `abspath_link` a second time. The status bar passes `part-status-value`.
- `localDirURL`, `supplierLocalFileURL`, `supplierLocalDirURL` and `isAbsPath` template funcs had no callers left and were removed.
- Tests: `arx_go/attach_link_test.go` (`TestAttachHref`, `TestAttachSites_HrefAndLabel` characterization, `TestAttachSites_OneRule`, `TestNoHandWrittenAttachmentLadder`).

### Original questions (for reference)
1. **Image files outside the hover wrapper.** Today non-PDF `LOCAL:` files download everywhere except `attachment_link`/popouts, where images open in a new tab.
   - A: `attachHref` returns NewTab for PDF *and* image extensions on every page (part_detail x2, status bar, PO, supplier_detail, supplier_attachments, where_used then open images in a tab instead of downloading). **Recommended** — one rule, matches the issue's popout bullet.
   - B: image NewTab only when the caller passes `NewTab`; other sites keep download (needs popouts + `attachment_link` to pass it).
2. **`where_used` non-PDF files** open `target=_blank` with no download today (every LOCAL file). Options: A (recommended) use the shared rule (non-PDF/non-image downloads); B keep via `NewTab` param.
3. **abs-path and plain fallbacks for pages that print bare text today** (part_detail x2 plain, where_used abs, PO abs/plain, supplier_detail plain).
   - A (recommended): partial renders `abspath_link` for abs paths everywhere (where_used gains the copy button) and plain text for the rest; PO passes `TextOnly` so abs/plain show the label text, no copy button (PO cell must keep showing VendorPartNumber).
   - B: PO also gets `abspath_link` (its cell would show the path basename instead of the vendor part number — rejected).
4. **Default folder label.** Callers with no `Label` get `displayLink` (the path without `LOCAL:`). part_detail dir currently prints raw `$f` (shows `LOCAL:dir/`), where_used prints `fileBaseName`. Options: A (recommended) accept `displayLink` for both; B add a `DirLabel` param to preserve where_used basename.
5. **`TextClass` wrapper.** `attachment_link` plain was `<span class="font-monospace" style="font-size:0.9em">`; plan uses Bootstrap `font-monospace small` and also wraps abs-path output in that span. OK?  Recommended yes (Bootstrap-first, per CLAUDE.md).

## Normalized rule (the one rule applied to every caller)
- http(s): `target="_blank" rel="noopener noreferrer" title="<URL>"`.
- dir: `title="Open folder"`, `&#128193; ` prefix, same tab (popout passes `NewTab` -> `target="_blank"`).
- file: `title="<fileBaseName>"`. PDF/image -> `target="_blank"`; other -> `download="<fileBaseName>"` (Q1).
- abs path -> `abspath_link`; plain -> text (unchanged `abspath_link` markup).
- No `title` on a link is never emitted; the label (visible text) is the caller's `Label` or the default (http URL / dir `displayLink` / file basename).

## Code changes

1. `arx_go/templatefuncs.go` — add (next to `attachLabel`, line ~262):
   - `type attachTarget struct { Kind, Href, Title, Download string; NewTab bool }`, `Kind` in `http|dir|file|abs|text`.
   - `func attachHref(file, scope string) attachTarget` — `scope` `"part"` uses `/local/` + `/local-dir/`; `"supplier"` uses `/supplier-local/` + `/supplier-local-dir/`; any other scope panics-free: treat as `"part"`. Branch order = current ladder (`IsHTTPURL`, `IsLocalDir`, `IsLocalFile` (NewTab if `IsPDF || IsImage(FileBaseName)`, else `Download=FileBaseName`), `IsAbsPath`, text). Fill `Title` per the rule above.
   - Register `"attachHref": attachHref` in `coreTemplateFuncs()` (line ~74). Existing funcs stay (still used elsewhere: part_detail icon cells, thumbnails, records).
2. `arx_go/templates/shared/partials.html` — add `define "attachment_anchor"` (pipeline `dict`: `File`, `Scope`, optional `Label`, `Class`, `NewTab`, `TextOnly`, `TextClass`). Body: `{{$t := attachHref .File .Scope}}`, one `if` on `$t.Kind` rendering the anchor from the rule above; `Class` goes on the `<a>`; for abs/text, wrap in `<span class="{{.TextClass}}">` only when `TextClass` set; `TextOnly` makes abs/text print `Label` instead of `abspath_link`/raw file text.
3. Same file — rewrite `attachment_link` (lines 11-35) as: image `LOCAL:` file -> keep the `img-hover-wrap` span (`data-src="{{localFileURL .}}"` stays, `img-hover-preview` span stays) around `{{template "attachment_anchor" (dict "File" . "Scope" "part")}}`; otherwise just the partial with `"TextClass" "font-monospace small"`. Pipeline stays the file_name string; existing 4 callers untouched. Update its comment.
4. Replace each hand-written ladder (table below). Leave `abspath_link` define as is.

## Call sites (current -> replacement)

| # | file:line | scope | label | class | current title / prefix | current branches | replacement |
|---|---|---|---|---|---|---|---|
| 1 | `shared/partials.html:14-35` (`attachment_link`) | part | default (URL / `displayLink` / basename) | none | http title=URL; dir "Open folder"+📁; file title=basename; image hover wrapper | http, dir, pdf, image (hover), other (download), abs, plain (mono span title) | item 3 above |
| 2 | `shared/partials.html:360-374` (`part_status_bar`) | part | `attachLabel $f $n` | `part-status-value d-block text-truncate` | none; dir has 📁 | http, dir, pdf, other, abs (span.part-status-value wrap), plain (span.part-status-value) | `{{template "attachment_anchor" (dict "File" $f "Scope" "part" "Label" (attachLabel $f $n) "Class" "part-status-value d-block text-truncate" "TextClass" "part-status-value")}}`; abs/plain keep span; wrap stays inside the `{{if .PrimaryAtt}}` |
| 3 | `parts/part_detail.html:275-279` (Primary) | part | http `$f`; dir `$f`; file basename (default except dir, Q4) | none | none; dir 📁 | http, dir, pdf, other, abs (bare `abspath_link`), plain bare `$f` | `{{template "attachment_anchor" (dict "File" $f "Scope" "part")}}`; keep `{{if $n}}…({{$n}}){{end}}` after it |
| 4 | `parts/part_detail.html:292-296` (TopAtts range) | part | same as #3 | none | same as #3 | same as #3 | same call as #3 |
| 5 | `parts/attachment_where_used.html:12-20` | part | http `$f`; dir basename (Q4); file basename | none | dir title+📁; file title=basename; http none | http, dir, any LOCAL file `_blank` (Q2); **no** abs branch; plain bare | `{{template "attachment_anchor" (dict "File" $f "Scope" "part")}}` (Q2, Q3) |
| 6 | `pos/po_detail.html:240-250` | part | `.VendorPartNumber` | none | none, **no 📁 on dir** (gains 📁 + title) | http, dir, pdf, other, no abs, plain = label | `{{template "attachment_anchor" (dict "File" $f "Scope" "part" "Label" .VendorPartNumber "TextOnly" true)}}`; outer `{{if .AttID}}…{{else}}{{.VendorPartNumber}}{{end}}` stays |
| 7 | `suppliers/supplier_detail.html:146-150` | supplier | `attachLabel $f $n` | none | none; dir 📁 | http, dir, pdf, other, abs (`abspath_link`), plain bare | `{{template "attachment_anchor" (dict "File" $f "Scope" "supplier" "Label" (attachLabel $f $n))}}` |
| 8 | `suppliers/supplier_attachments.html:57-71` | supplier | default | none | http title=URL; dir "Open folder"+📁; file title; plain mono span title | http, dir, pdf, other, abs, plain (mono span) | `{{template "attachment_anchor" (dict "File" $f "Scope" "supplier" "TextClass" "font-monospace small")}}`; keep the `$isPrimary` star line above |
| 9 | `shared/popouts.html:206` (`popout_part_attachments`) | part | default / basename | none | dir "Open folder"+📁 `_blank`; image plain `_blank` no hover; other via `attachment_link` | dir (`_blank`), image plain link, then `attachment_link` fallthrough | `{{template "attachment_anchor" (dict "File" .FileName "Scope" "part" "NewTab" true "TextClass" "font-monospace small")}}` (replaces the whole inline `if` chain; no hover wrapper — keep, the lazy preview is not wired in popouts); keep `Category`/`PartRevision` prefix span |

Out of scope, with reason:
- `parts/part_detail.html:269-272` and `:286-289`: the separate `<i class="bi …">` icon branches are not anchors and use `isLocalDir` only to pick an icon; leave untouched (not trivially foldable: one icon per kind, `fileIcon`).
- `parts/part_detail.html:47-48` (photo thumbnail `localFileURL`), `records/*`, `shared/local_dir.html`, `part_attachments.html:141` (thumbnail button gate): not link ladders.
- `pos/po_detail.html` abs-paths are not offered a copy button (Q3).

## Test plan

### 1. Coverage audit
- `arx_go/numbering_doc_test.go` `TestAttachmentLinkTemplate_ByKind`: asserts one substring per kind (url/pdf/other/image/dir/abspath) for part scope only; no title/prefix/class/plain assertions.
- `TestPopoutPartAttachmentsFragment`, `…_ImageIsPlainLink`, `…_FolderOpensNewTab` (same file): pin popout href, image has no hover/`<img`, folder has `_blank`.
- `arx_go/handlers_test.go` `TestAttachLabel`: covers `attachLabel`.
- `internal/urlutil/urlutil_test.go`: covers every predicate and URL builder (`IsHTTPURL`…`IsImage`, `LocalFileURL`, `LocalDirURL`, `FileBaseName`, `StripLocalPrefix`).
- Nothing covers supplier scope, `part_status_bar`'s attachment cell, `attachment_where_used`, PO line vendor-part link, part_detail/supplier_detail attachment cards, or supplier_attachments. No test for a new func.

### 2. Characterization tests (must pass on unchanged code)
New file `arx_go/attach_link_char_test.go`, helper over `parseTemplates(templatesFS)` + `renderToString` (`templates_parse_test.go:100`); pages that need heavy fake data use `coreLayoutFakeData(...)` and the page's `content` define, or an inline test-only template that calls the same define when a page cannot be rendered cheaply (then record the page as manual-only).
- `TestAttachCharPartScope_ByKind`: `attachment_link` for http/dir/pdf/other/image/abs/plain; assert full `<a …>` strings incl. `title=` (locks in current attachment_link titles, which are already the normalized rule — keep).
- `TestAttachCharSupplierScope_ByKind`: render `layout:suppliers/supplier_attachments.html` `content` with one attachment per kind; assert `/supplier-local/`, `/supplier-local-dir/`, `download=`, `_blank`, mono plain span. Locks in current titles (match rule).
- `TestAttachCharStatusBar`: `part_status_bar` with `PrimaryAtt` per kind; assert class `part-status-value d-block text-truncate`, `attachLabel` text, 📁, abs/plain `span.part-status-value`. **Locks in: no title attributes** (inconsistency to normalize — update in step 3 red test).
- `TestAttachCharPartDetailCards`: `layout:parts/part_detail.html` primary + `TopAtts` per kind (integration-style fake data; if infeasible, move to manual). **Locks in: no titles, dir label shows raw `LOCAL:…`.**
- `TestAttachCharWhereUsed`: `layout:parts/attachment_where_used.html` `FileLink` per kind. **Locks in: no http title, dir label basename, abs path = bare text, non-PDF `_blank`.**
- `TestAttachCharPODetailLine`: `layout:pos/po_detail.html` one line with `AttID` + `AttFileName` per kind; label = `VendorPartNumber`. **Locks in: dir has no 📁/title, abs = label text, plain = label text.**
- `TestAttachCharSupplierDetail`: `layout:suppliers/supplier_detail.html` `PrimaryAtt` per kind; label `attachLabel`. **Locks in: no titles.**
- Popout cases already pinned (see audit); add `TestPopoutAttachments_OtherFileDownloads` (non-image/non-PDF -> `download=`) and abs/plain.

### 3. Red tests (fail today)
- `TestAttachHref` in `arx_go/templatefuncs_test.go` — table over kinds x scopes: `Href` prefix (`/local/`, `/local-dir/` vs `/supplier-local/`, `/supplier-local-dir/`), `NewTab`, `Download`, `Kind`, `Title`; unknown scope == part. Stub `func attachHref(file, scope string) attachTarget` first (returns zero value) so the test compiles and fails.
- `TestAttachmentAnchorPartial` — render `attachment_anchor` with `Label`, `Class`, `NewTab`, `TextOnly`, `TextClass`; assert label/class placement. Fails: define missing.
- `TestNoHandWrittenAttachmentLadder` — walk `templatesFS`; fail on any template line containing `isLocalDir` that is neither inside `define "attachment_anchor"` nor a `<i class="bi` icon line (part_detail). Fails today on #1-#8.
- `TestAttachmentTitlesAndFolderPrefixNormalized` — for every call site from step 2: dir links contain `&#128193;` and `title="Open folder"`, http links contain `title="<url>"`, file links contain `title="<basename>"`. Fails today: PO (no 📁/title), status bar/part_detail/supplier_detail/where_used (no title), where_used http.
- `TestStatusBarAndPODirLabelKeeps` — PO still shows `VendorPartNumber` as label text and status bar still shows `attachLabel`; guards label retention (passes today, keep after).
- `TestAttachmentImageOpensNewTabEverywhere` — image file at every site has `_blank`, no `download` (Q1 A). Fails today at part_detail/status bar/PO/supplier.

### 4. Manual-only
- Part detail page: Attachments card links (http, folder, PDF, non-PDF, image, abs path, plain).
- Part header status bar primary attachment (same kinds), including truncation and tooltip.
- `/part/{id}/attachments` table (4 existing callers), image hover preview still works.
- Supplier detail Default attachment and `/supplier/{id}/attachments` (folder + file open under supplier mount).
- PO detail line vendor-part-number link per kind; abs/plain show text only.
- Attachment "Where used" page header link.
- Part popouts (hover attachments badge on parts list): folder opens in new tab, image opens in new tab.
