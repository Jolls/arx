# Plan: #578 Remove duplicated paste/upload preludes and simplify batch import

Behavior-preserving refactor. Paths are relative to `arx_go/` unless noted. Line numbers were checked against the current tree. The review's `api.go` references are stale: the part paste handlers now live in `parts.go`, and the record handlers in `record_write.go`.

## File changes

### 1. `parts.go` (B2#4)
- Add a type and a helper next to `APIPartPasteAttachment` (about line 1971):
  - `type pastedPhoto struct { Rev string; OrderID *int; Comment, FinalName, Hash string }`
  - `func (h *Handler) readPastedPhoto(w http.ResponseWriter, r *http.Request, partID int) (pastedPhoto, bool)`
- The helper does, in this order, and writes the JSON error itself on failure (returning `false`):
  1. Decode the body into the shared anonymous struct (`image_data`, `rev`, `order_id`, `comment`) with `decodeJSONBody`.
  2. `decodePastedImage(body.ImageData)`: 400 with `err.Error()`.
  3. `h.fetchPartBasic`: 404 with `"Error loading part: "+err.Error()`.
  4. `docfiles.BuildAttachmentFileName(p.PartNumber, body.Rev, p.Description, "Photo", ext)`, then `docfiles.WriteIntoUnique(h.cfg().DocControlRoot, name, ext, data)`: 500 with `"Error saving image: "+err.Error()`.
  5. Return `pastedPhoto{Rev: body.Rev, OrderID: intPtrOrNil(body.OrderID), Comment: body.Comment, FinalName: finalName, Hash: docfiles.HashBytes(data)}`.
- `APIPartPasteAttachment`: keep the `pathIDJSON` parse and the `DocControlRoot == ""` check (400, same message) in the handler, then call the helper, then `h.insertAttachmentRow(..., "LOCAL:"+ph.FinalName, ph.Rev, "Photo", ph.OrderID, ph.Comment, nil, nil, ph.Hash)` with the existing 500 `"Error adding attachment: "` message.
- `APIPartPasteAttachmentReplace`: keep the order id, attID, root check, `GetPartAttachment` (404 `"Attachment not found"` / 500 `"Error loading attachment: "`), then the helper, then `ReplacePartAttachmentPhoto` and the old-file cleanup block unchanged.
- Keep the root check in each handler, not in the helper (see Open question 1).

### 2. `record_write.go` (B2#5)
- Add `type httpErr struct { status int; msg string }` with `func (e *httpErr) Error() string { return e.msg }`, near `loadAttachStepRecord`.
- `loadAttachStepRecord(ctx, recordID) (serial, partNumber string, err error)`: return `&httpErr{...}` with the same four statuses and messages (404 `"Record not found"`, 500 `"Error loading record: "+err.Error()`, 409 `"Record is locked"`).
- `saveAttachResultFile(partNumber, serial string, recordID, testID int, ext string, data []byte, saveNoun string) (filename string, err error)`: return `&httpErr{...}` with the same statuses and messages (500 open/create/save, 400 part-number, 409 collision).
- Add a shared tail `func (h *Handler) saveAttachResult(w http.ResponseWriter, partNumber, serial string, recordID, testID int, ext string, data []byte, saveNoun string)`. It calls `saveAttachResultFile`, on error calls `writeAttachErr(w, err)`, otherwise `writeJSON(w, map[string]any{"ok": true, "filename": name})`.
- Add `func writeAttachErr(w http.ResponseWriter, err error)`: `errors.As` to `*httpErr`, then `writeJSONError(w, e.status, e.msg)`. Place it in `record_write.go`.
- `APIRecordUploadResultFile` and `APIRecordPasteResultImage` keep their current order: path parse, `ImageRoot` check, `loadAttachStepRecord` (before any body/upload read), input decode, then `h.saveAttachResult(..., "file")` / `(..., "image")`. Replace the `status != 0` blocks with `if err != nil { writeAttachErr(w, err); return }`.

### 3. `attachments.go` (B2#20)
- Add `type batchCtx struct { id int; rev, comment string; oID, supplierPartID, mfgPartID *int; dir string; total int }` above `importAttachmentBatch`.
- Change the signature to `func (h *Handler) importAttachmentBatch(w http.ResponseWriter, r *http.Request, bc batchCtx, staged, categories []string, allowLinkExisting bool)`.
- Replace the recursion with `for i := range staged`. Per iteration:
  - Resolve with `h.resolveAttachmentFileInput(r.Context(), r, bc.id, bc.rev, categories[i], bc.comment, "", &upload, allowLinkExisting && i == 0)`, where `upload := stagedUploadSource(filepath.Join(bc.dir, staged[i]))`.
  - On `in.ErrMsg`: `os.RemoveAll(bc.dir)`, render `Error`, return (unchanged).
  - On `in.Collision`: set `BatchDir`, `BatchTotal = strconv.Itoa(bc.total)`, `BatchIndex = strconv.Itoa(bc.total - len(staged[i:]) + 1)`, `BatchRemaining = strings.Join(staged[i:], ",")`, `BatchCategories = strings.Join(categories[i:], ",")`, render `ImportCollision`, return. This is the same data the recursion produced for the current file. Today the recursion passes the sliced `staged`/`categories`, so `staged[i:]` is the exact equivalent.
  - Otherwise compute the hash and call `insertAttachmentRow` with the `bc` fields; on error `os.RemoveAll(bc.dir)` and `renderError` (unchanged).
- After the loop: `os.RemoveAll(bc.dir)` then the 302 to `/part/%d/attachments` (the current `len(staged) == 0` branch).
- Update the doc comment: it no longer recurses.
- Callers: `startAttachmentBatch` (line 233) and `resumeAttachmentBatch` (line 282) build `batchCtx{id, rev, comment, oID, supplierPartID, mfgPartID, dir, total}` and pass `false` / `true`. Their own signatures, and the call at `parts.go:1132`, do not change.

### 4. `build.go` (B2#15)
- In `PartBuildCreate`, before `h.inTx` (line 311), add `recID, convErr := strconv.Atoi(fv(r, "return_record")); hasRec := convErr == nil`.
- The lock block (line 314) becomes `if hasRec { ...LockRecord(ctx, recID)... }`.
- The link block (lines 330-345) drops the `rr != ""` check and the nested `Atoi`, and becomes `if hasRec { ... }`. An empty string fails `Atoi`, so the `rr != ""` guard is redundant.
- Do not touch line 124 (the GET `ReturnRecord` template value).

### 5. `pdfthumb.go` (B2#18)
- `src := render.Result.Image` becomes `src := render.Result.RenderedImage` (go-pdfium v1.21.6 `responses/render.go`, a plain `image.Image`). The copy to `*image.RGBA` before `Cleanup` is kept.
- `resizeLongEdge`: remove the `nw, nh := w, h` line and the two `if nw < 1 / nh < 1` clamps. Use `var nw, nh int`, then `nw, nh = maxPx, max(1, h*maxPx/w)` in the `w >= h` branch and `nw, nh = max(1, w*maxPx/h), maxPx` in the else branch. `go.mod` is `go 1.27.0`, so the `max` builtin is available.

## Test plan

### 1. Coverage audit
- `APIPartPasteAttachment`: `TestIntegration_APIPartPasteAttachment` in `attachments_api_integration_test.go` (subtests `happy_path`, `doc_control_root_not_configured`, `malformed_image_data`, `part_not_found`, `non_numeric_order_id`). `TestIntegration_...BadID` cases in `part_bad_id_integration_test.go` (non-numeric id).
- `APIPartPasteAttachmentReplace`: `TestIntegration_APIPartPasteAttachmentReplace` in `attachments_api_integration_test.go` (`happy_path`, `shared_old_file_preserved`, `invalid_attID`, `doc_control_root_not_configured`, `attachment_not_found`, `malformed_image_data`). Bad-id cases in `part_bad_id_integration_test.go`.
- `APIRecordPasteResultImage`: `TestIntegration_PasteResultImageGuards` (missing 404, locked 409) and `TestIntegration_PasteResultImageWrite` (`happy_path`, `malformed_image_data`) in `record_result_files_integration_test.go`.
- `APIRecordUploadResultFile`: `TestIntegration_UploadResultFile_PDF`, `_PNGViaBrowse`, `_RejectsUnsupportedType` in the same file. `TestIntegration_AttachStepPassFail` there is not about the handlers.
- `saveAttachResultFile`: unit tests in `record_write_attach_test.go` (`TestSaveAttachResultFile_WritesIntoSanitizedFolder`, `_RejectsEscapingPartNumber`, `_UnreachableRoot`, `_RejectsSymlinkedFolder`). They assert on the `(status, msg)` pair and must be edited in this change to assert `*httpErr` status and msg (same expected values). `loadAttachStepRecord` has no direct test.
- Batch import (`startAttachmentBatch`, `resumeAttachmentBatch`, `importAttachmentBatch`): no test. `attachments_integration_test.go` covers only the single-file path through `PartAttachmentCreate` (`createPartAttachment`, `TestIntegration_AttachmentDuplicateHash`) and `TestIntegration_ResolveAttachmentFileInput`.
- Build `return_record`: `TestIntegration_BuildReturnsToRecord` in `build_units_integration_test.go` (valid id only).
- `resizeLongEdge`: `TestResizeLongEdge` in `pdfthumb_test.go` (landscape, portrait, square, no-upscale). No clamp case. `renderPDFFirstPage` and the resize and encode chain: `pdfthumb_render_test.go`.

### 2. Characterization tests (must pass on unchanged code)
All are in existing files; none lock in a bug.
- `pdfthumb_test.go`, extend the `TestResizeLongEdge` table (unit): `{"wide-clamp", 1000, 1, 100, 100, 1}`, `{"tall-clamp", 1, 1000, 100, 1, 100}`, `{"exact-max", 100, 50, 100, 100, 50}`.
- `attachments_api_integration_test.go`, new subtests (integration):
  - Replace `error_order`:
    - Root unset with a missing attachment returns 400 (root check precedes the attachment load).
    - Root set, missing attachment and a malformed JSON body returns 404 (attachment load precedes the body decode).
    - Existing attachment with a valid part and malformed JSON returns 400.
  - Both handlers `bad_json_body`: body `{` returns 400 and writes no file.
  - Both handlers `decode_before_part_lookup`: invalid `image_data` with a nonexistent part returns 400, not 404.
  - Both handlers: on the happy path assert the response body is exactly `{"ok":true}` and the stored `file_name`, `hash` and `part_revision`. This is mostly already asserted, so add only the fields missing.
- `record_result_files_integration_test.go`, new subtests (integration):
  - Paste: `ImageRoot` empty returns 400 `"IMAGE_ROOT is not configured; cannot save pasted images."`.
  - Upload: `ImageRoot` empty returns 400 `"IMAGE_ROOT is not configured; cannot save uploaded files."`.
  - Upload: a locked record with no file returns 409 (record check precedes upload read).
  - Upload: an unlocked record with no `file` field returns 400 `"No file was uploaded."`.
  - Paste: a locked record with malformed JSON returns 409 (record check precedes body decode).
  - Reuse the seeding helpers already in this file.
- `attachments_integration_test.go`, new `TestIntegration_AttachmentBatchImport` (integration). A new test helper `postMultipartFiles` goes in `integration_testutil_test.go`, taking a slice of `{field, name, body}`, like `postMultipart` and calling `ParseMultipartForm`. Fields: `batch_category` once per file (use two different categories so the file names differ) and `upload_file` per file. Use `tempDocControlRoot` and `seedThrowawayPart`. Subtests:
  - `no_collision`: two files returns 302 to `/part/{id}/attachments`, two active rows with the expected `file_name` and hash, files on disk, and the batch temp dir removed.
  - `collision_first_then_link_existing`: pre-create the first file's expected name in the root. The response is 200 containing `Importing file 1 of 2`. Parse `batch_dir`, `batch_remaining` and `batch_categories` from the rendered page. POST the resume (`batch_dir`, `batch_total`, `batch_remaining`, `batch_categories`, `link_existing=1`, `link_name`). Expect 302, two rows, the first row linked to the existing file, and the temp dir removed.
  - `collision_second_file`: the page says `2 of 2` and `BatchRemaining` holds only the second file; the first row is already inserted.
  - `resume_link_applies_to_first_file_only`: both files collide; the resume with `link_existing=1` links the first, then renders a new collision page for the second instead of silently linking it. This pins the `allowLinkExisting && i == 0` rule.
  - `cancel_resume`: resume with empty `batch_remaining`/`batch_categories` returns 302, no new rows, temp dir removed.
  - `expired_batch`: a `batch_dir` that fails `isBatchTempDir` returns the "expired or invalid" error page.
- `build_units_integration_test.go`, new `TestIntegration_BuildReturnToRecordEdgeCases` (integration): reuse the seed and cleanup pattern of `TestIntegration_BuildReturnsToRecord`. Cases: `return_record=abc` and `return_record=` both build and redirect to `/part/{id}/build?built=1`, with no record link; a numeric `return_record` for a nonexistent id: record the observed status and location on current code and pin it (likely the same build redirect, or the "Error locking test record" error page; verify by running before the refactor).

### 3. Red tests
None: behavior-preserving refactor.

### 4. Manual-only
- Paste a photo onto a part (new attachment, and replace of an existing one); confirm the file name and the old file removal.
- On a test record attach step, paste and browse-upload an image and a PDF; confirm the file name and the SaveResults round trip.
- Batch-import three files where the second collides with an existing Doc Control file: "Link to existing" completes the rest; "Cancel" leaves the first imported.
- Build a part via "Build this unit" from a test record and confirm the return to the record editor.
- Regenerate a PDF thumbnail on a part and compare it visually with before.

No new seed rows are needed; the tests use throwaway parts, forms and records created and removed by the tests (no human reseed).

## Verification
- `go build ./...`, `go vet ./...`, `go test ./...` from the repo root.
- Integration: `docker compose -f SQL/compose.yml up -d --wait db`, then `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration ./arx_go/...` (use the port override per memory if 55432 is reserved). Run the new characterization tests against unchanged code first, then after the refactor.
- No `CHANGELOG.md` entry is added in this group; the batch's single changelog entry is written once for the combined PR.

## Resolved decisions
1. Root check placement: the root check stays in each handler, and `readPastedPhoto` starts after it. Error-response order is unchanged.
2. The collision page keeps encoding the colliding file onward (`staged[i:]`) for `BatchRemaining`, as the code does today. The updated issue text no longer mentions `staged[1:]`.
