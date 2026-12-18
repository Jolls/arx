# #517 Clipboard paste helpers (F1#16)

Branch `feature/517-clipboard-paste`. Scope: the clipboard-paste section of #517 (see the issue's acceptance criteria). Not in scope: converting the `PASTE_*` globals to data attributes, the `part_bom_edit.html` BOM paste error, and the records `data-attach-btn` binding, which already follows the convention.

## Current state (verified)
- `arx_go/static/clipboard_paste.js` has `readImageFromClipboard`, `postRequestJSON` and `postImageDataURL`. Two pages load it, through per-page `<script>` tags:
  - `templates/parts/part_attachments.html:462`
  - `templates/records/record_edit.html:454`
- `static/parts/paste_attachment.js`:
  - `uploadPastedImage` and `pasteAttachmentFromClipboard` show and clear `#[edit_]paste-error` through `style.display`.
  - The `paste` listener scans `clipboardData.items` for `image/` and runs only while `#add_category` is `Photo`.
- `static/records/paste_result_image.js`:
  - `uploadPastedResultImage`, `uploadBrowsedResultFile` and `pasteResultImageFromClipboard` show and clear `[data-attach-error]` through `d-none`.
  - The `paste` listener scans for `image/` or `application/pdf` in the focused `[data-attach-cell]`.
- `part_attachments.html`:
  - Line 203: `onclick="pasteAttachmentFromClipboard(this, 'edit', {{.EditingAtt.ID}})"`.
  - Line 256: `onclick="pasteAttachmentFromClipboard(this)"`.
  - Error divs `#edit_paste-error` (209) and `#paste-error` (263) carry `style="display:none;"`.
  - The inline `attId(mode, name)` maps a mode to element ids.
- Test harness: `runCopyJS` in `arx_go/copy_clipboard_test.go` runs a fixed prelude plus static files in node, and skips when node is missing.

## Design (names pinned)
In `static/shared/clipboard_paste.js` (moved with `git mv`):
- `firstClipboardFile(e, types)` returns the `getAsFile()` of the first `e.clipboardData.items` entry whose `type` starts with any string in `types`. It returns `null` when nothing matches or `clipboardData` is missing. It does **not** call `preventDefault`; the caller does that.
- `showError(el, msg)` is a no-op when `el` is null. Otherwise it sets `el.textContent = msg || ''` and runs `el.classList.toggle('d-none', !msg)`.

Parts buttons bind through `data-paste-attachment="add|edit"`, plus `data-att-id="{{.EditingAtt.ID}}"` on the edit button. One delegated `document` click listener in `paste_attachment.js` does `e.target.closest('[data-paste-attachment]')` and calls `pasteAttachmentFromClipboard(btn, btn.dataset.pasteAttachment, btn.dataset.attId)`. Disabled buttons fire no click, so the Photo gating is unchanged.

## File changes
1. `git mv arx_go/static/clipboard_paste.js arx_go/static/shared/clipboard_paste.js`, then add the two helpers at the top, below the header comment.
2. `static/parts/paste_attachment.js`:
   - Every error show/clear becomes `showError(errEl, '')` or `showError(errEl, msg)`.
   - The paste listener body becomes `var file = firstClipboardFile(e, ['image/']); if (file) { uploadPastedImage(file); e.preventDefault(); }` after the category check.
   - Add the delegated click listener.
   - In the header comment, change the path to `static/shared/clipboard_paste.js`.
3. `static/records/paste_result_image.js`:
   - Every error show/clear becomes `showError(...)`.
   - The paste listener uses `firstClipboardFile(e, ['image/', 'application/pdf'])`.
   - In the header comment, change the path.
4. `part_attachments.html`:
   - The two buttons drop `onclick` and get `data-paste-attachment="edit" data-att-id="{{.EditingAtt.ID}}"` and `data-paste-attachment="add"`.
   - The two error divs swap `style="display:none;"` for the `d-none` class.
   - The script src becomes `/static/shared/clipboard_paste.js`.
5. `record_edit.html`: the script src becomes `/static/shared/clipboard_paste.js`.
6. `arx_go/copy_clipboard_test.go`: extract `runCopyJS`'s body into `runStaticJS(t, prelude, files, body, out)`, and make `runCopyJS` call it with `copyJSPrelude`.
7. `CHANGELOG.md`: add a new `0.8.150` entry under `### Changed`.

## Test plan
### 1. Coverage audit
- `review_lane_bugs_test.go:60-66` reads `paste_attachment.js` and `paste_result_image.js` (the hover-preview wiring). It is unaffected.
- `templates_parse_test.go` checks that `part_attachments.html` and `record_edit.html` parse.
- Nothing covers the Ctrl+V scan, the error show/clear, the button wiring or the endpoint URLs.

### 2. Characterization tests (pass before and after)
These go in a new file, `arx_go/clipboard_paste_test.go`. Its paste prelude has:
- a fake `document` whose listeners are captured by type, plus `getElementById` and `activeElement`;
- fake elements with `style` and `classList`;
- `visible(el)`, true when display is not `none` and the element has no `d-none`;
- `pasteEvent(types)`.

Each test loads the old and new `clipboard_paste.js` paths, whichever exists.
- `TestPasteCtrlV_Parts`. Override `uploadPastedImage` to capture its argument.
  - Photo with items [text/plain, image/png]: uploads the png, and the event is prevented.
  - A non-Photo category: no upload.
  - Photo with only application/pdf: no upload and not prevented.
  - No clipboardData: no upload.
- `TestPasteCtrlV_Records`. Override `uploadPastedResultImage`.
  - With the focus in a cell, pdf is accepted and image is accepted.
  - text/plain only: no upload.
  - With the focus outside a cell: no upload.
- `TestPasteErrors_ShowClear`. Override `postImageDataURL` and `postRequestJSON` to capture url/body and fail with `boom`.
  - Parts add: the url is `/api/part/7/paste-attachment?csrf_token=tok`, and the body carries rev/order_id/comment.
  - Parts edit (attID 42): the url is `/api/part/7/attachments/42/paste-attachment?csrf_token=tok`.
  - On failure: the error is visible with `boom` and the button is re-enabled. A starting visible error is hidden at call time.
  - The same failure check runs for records paste and browse.
  - `pasteAttachmentFromClipboard` and `pasteResultImageFromClipboard` with no `navigator.clipboard` show `Clipboard access is not available; use Ctrl+V instead.`

### 3. Red tests (fail today)
- `TestClipboardPasteHelpers` (node; reports `typeof`, so it fails on an assertion, not a ReferenceError):
  - `firstClipboardFile` picks the first matching type and honors the type list.
  - It returns null when nothing matches or there is no clipboardData.
  - It does not call preventDefault.
  - `showError` shows and hides through `d-none` and tolerates null.
- `TestPasteAttachment_ButtonBinding` (node): a document click whose target's `closest('[data-paste-attachment]')` is an edit button with `attId` 42 calls `pasteAttachmentFromClipboard(btn, 'edit', '42')`. It fails today because no click listener is registered.
- `TestClipboardPaste_SharedLocation`:
  - `static/shared/clipboard_paste.js` exists and `static/clipboard_paste.js` does not.
  - Both pages reference only the new path.
- `TestPasteScriptsUseHelpers`:
  - `clipboardData` appears under `static/` only in `shared/clipboard_paste.js`.
  - `paste_attachment.js` has no `style.display`.
  - Both scripts call `showError(` and `firstClipboardFile(`.
- `TestPartAttachmentsPasteMarkup`:
  - No `pasteAttachmentFromClipboard(` in the template.
  - It has `data-paste-attachment="add"`, and `data-paste-attachment="edit" data-att-id="{{.EditingAtt.ID}}"`.
  - Both paste-error divs have `d-none` and no `display:none`.

### 4. Manual-only
- Part → Attachments, Add form:
  - With category Photo, "Grab from clipboard" uploads a copied image.
  - With Photo, Ctrl+V uploads too.
  - With any other category, the button is disabled and Ctrl+V is ignored.
  - With an empty clipboard, the red error text shows, then hides on the next try.
- Part → Attachments, edit an attachment → "Grab from clipboard" replaces that attachment's file.
- Record edit with an attach step:
  - Grab from clipboard works.
  - Ctrl+V of an image or of a PDF copied from Explorer works in the focused cell.
  - File browse works.
  - An error, e.g. an empty clipboard, shows the red text.
