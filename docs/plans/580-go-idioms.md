# #580 Go idioms and lint leftovers

Branch order: #574 and #570 are already applied. Locate every site by symbol (line numbers below are from `main` before #574/#570 and will have drifted, most in `suppliers.go`, `contacts.go`, `dbwrap.go`). Edit by hand with the Edit tool; no `gofmt -w` / `sed -i`. Do not redo anything #570 already did (`h.pathID` parsing in suppliers/contacts).

Order of work: (1) characterization tests on unchanged code, (2) mechanical lint/idiom edits, (3) behaviour changes with their red tests, (4) verify. Every new test in section 2 of the Test plan must pass before any production edit.

## Resolved decisions
1. ST1005: use `badRequest(msg)` (and `&statusErr{Code: 500, ...}` for `saveSupplierUpload`) as the plan describes; user text byte-identical, no handler changes.
2. Extractions: do both (`findRows`, `scanQueryRows`) first, behaviour-preserving, then characterization tests, then the change.
3. `saveSupplierUpload`: `statusErr` with 500, as stated.

## Open questions (resolved above)

1. ST1005 approach. The issue says "lower-case the string and move the prefix into the handler". For full-sentence messages (capitalised, ending in `.`) that would need a capitalise-and-append-period step in each handler, and some of those errors are wrapped DB errors on the same path. This plan instead returns the existing `badRequest(msg)` (`arx_go/errors.go`; `Error()` returns `msg` verbatim) so the text is byte-identical and no handler changes. Default if no answer: use `badRequest`. Say so if you want the literal lower-case + handler-prefix version.
2. Testability extractions. Two behaviour-preserving extractions are planned only so tests can reach the code: `findRows(res)` out of `Find` (also in the B5#9 lane sketch) and `scanQueryRows(rows rowScanner, ncols int, resultType string)` out of `execQuery` (B5#12; `Scan` cannot fail through a live DB with `sql.NullString` destinations). Default if no answer: do both.
3. `badRequest` carries HTTP 400, but `saveSupplierUpload`'s "not configured" error is a config problem. The plan uses `&statusErr{Code: http.StatusInternalServerError, Msg: ...}` for that one (no status is ever read; text only). Default: as stated.

## 1. ErrNoRows (48 sites) to `errors.Is`

Mechanical: `err == sql.ErrNoRows` -> `errors.Is(err, sql.ErrNoRows)`, `err != sql.ErrNoRows` -> `!errors.Is(err, sql.ErrNoRows)`. `database/sql` stays imported everywhere (the sentinel is still referenced). "Add errors" = add `"errors"` to the import block.

| file | sites | has "errors" |
|---|---|---|
| arx_go/forms.go | 2 | add |
| arx_go/form_def.go | 3 | add |
| arx_go/mfg_parts.go | 1 | add |
| arx_go/named_query.go (`runNamedQuery`) | 1 | yes |
| arx_go/parts.go | 8 | yes |
| arx_go/pos.go | 7 | yes |
| arx_go/records_eval.go | 1 | yes |
| arx_go/records_failure_modes.go | 1 | add |
| arx_go/records_yield.go | 1 | add |
| arx_go/record_lifecycle.go | 1 | yes |
| arx_go/record_view.go | 5 | add |
| arx_go/record_write.go | 9 | add |
| arx_go/sourcing.go | 1 | add |
| arx_go/test_report.go | 3 | add |
| internal/attachments/attachments.go | 2 | add |
| internal/inventory/inventory.go | 1 | yes |
| internal/parts/parts.go | 1 | yes |

Total 48. Find them with `grep -rnE '[!=]= sql\.ErrNoRows' --include=*.go arx_go internal` (non-test). Ignore doc comments and the `return ..., sql.ErrNoRows` lines in `internal/attachments`. Adds of `"errors"` also serve section 2 where the same file needs `errors.New` (attachments.go, record_view.go, sourcing.go in arx_go).

## 2. Lint (52 hits; re-run `golangci-lint run --config <g4lint.yml> --tests=false --max-issues-per-linter 0 --max-same-issues 0 ./...` at the end; expect 0)

Config: `C:\Users\JohnJolly\AppData\Local\Temp\claude\s\218976175945\scratchpad\g4lint.yml`.

### gosec G306 (1)
- `arx_go/attachments.go`, `os.WriteFile(filepath.Join(dir, batchPartIDMarker), ..., 0644)` -> `0600` (marker in a private `MkdirTemp` dir read by the same process).

### perfsprint errorf (18) -> `errors.New`
Strings unchanged. Verified in a scratch module that `errors.New` of these strings raises no ST1005, except the two marked.
- `arx_go/attachments.go` `resolveVendorScope`: 4 x "invalid linked vendor selection" / "that supplier or manufacturer is not linked to this part". Add `errors` import.
- `arx_go/attachments.go` `decodeDataURL`: "image_data must be a data: URL" -> `errors.New`.
- `arx_go/build.go` `parseBuildQty`: `fmt.Errorf("Enter a positive build quantity.")` -> `badRequest("Enter a positive build quantity.")` (would raise ST1005 as `errors.New`; text unchanged; shown via `renderError(err.Error())`).
- `arx_go/pdfthumb.go`: "pdf has no pages" -> `errors.New`; add `errors` import.
- `arx_go/record_view.go` `recordLinkageArgs`: "invalid selection", "selection does not belong to this record's part" -> `errors.New`; add `errors` import (also needed by section 1).
- `arx_go/sourcing.go`: "DOC_CONTROL_ROOT is not configured; cannot import DigiKey files" and "manufacturer name is required to create a new manufacturer" -> `errors.New`; add `errors` import (also section 1).
- `arx_go/suppliers.go` `validateFolderStub`: 2 strings -> `errors.New` (already imports errors).
- `arx_go/suppliers.go` `saveSupplierUpload`: "Supplier Files Root is not configured; cannot import files" -> `&statusErr{Code: http.StatusInternalServerError, Msg: "Supplier Files Root is not configured; cannot import files"}`; callers prefix "Error adding attachment: " / "Error updating attachment: " unchanged, so shown text is identical.
- `arx_go/templatefuncs.go` `dict`: "dict: odd number of arguments", "dict: keys must be strings" -> `errors.New`; add `errors` import.
- `internal/digikey/digikey.go`: "DigiKey rate limit reached; try again shortly" and "DigiKey authentication response had no access token" -> `errors.New`; add `errors` import.

### perfsprint integer-format (5) -> `strconv.Itoa`
- `arx_go/parts.go` `fmt.Sprintf("%d", atts[i].ID) == editID` -> `strconv.Itoa(atts[i].ID) == editID`.
- `arx_go/parts.go` `BOMExportCSV`: `fmt.Sprintf("%d", item.LineNumber)` -> `strconv.Itoa(item.LineNumber)`.
- `arx_go/reports.go` on-time CSV: `row.TotalLines`, `row.OnTimeLines` -> `strconv.Itoa(...)`; PO cycle CSV: `row.PoCount` -> `strconv.Itoa(row.PoCount)`. Add `"strconv"` import to reports.go. All three fields are `int`.

### staticcheck ST1005 (8) -> `badRequest(<same text>)`
Returned messages stay character-identical (they reach the page via `err.Error()`).
- `arx_go/attachments.go` `decodeDataURL`: `fmt.Errorf("Unsupported image type: %s", mime)` -> `badRequest("Unsupported image type: " + mime)`; `fmt.Errorf("Invalid base64 image data: %w", err)` -> `&statusErr{Code: http.StatusBadRequest, Msg: "Invalid base64 image data", Err: err}` (`Error()` yields "Invalid base64 image data: <err>"). The three callers (two `decodePastedImage` callers in `arx_go/parts.go`, one `decodeDataURL` caller in `arx_go/record_write.go`) already send `err.Error()` as a 400 JSON error; no caller change.
- `arx_go/inventory.go` `PartStockAdjust` tx closure, 4 sentences: "Choose an existing lot or enter a new lot number, not both.", "Invalid lot selection.", "Selected lot is not an active lot of this part.", "This part is lot-controlled — select a lot or enter a new lot number." -> `badRequest(...)` with the same text. The other `fmt.Errorf("Error ...: %w")` lines in that closure are not flagged; leave.
- `arx_go/parts.go` price-edit tx closure: `errors.New("A price already exists for this supplier and pack size. Deactivate the existing row first.")` -> `badRequest(...)`.
- `arx_go/settings.go` `(*settingsForm).restrict`: "Nothing was saved: sign in as an admin to change the server, database or user." -> `badRequest(...)` (handler does `err.Error()`).

### gocritic builtinShadow / importShadow (20): renames only (all uses within the scope)
- `arx_go/contacts.go` `APISupplierContacts`: local `contacts` -> `cs` (declaration, `make(..., len(cs))`, `range cs`).
- `arx_go/partnumber.go` `suggestBaseNumber`: `max` removed by the B1#13 rewrite (section 3).
- `arx_go/parts.go` `PartsRows`-style handler near "Thumb is the /parts hover-tooltip" (`parts, err := h.parts().ListParts`): `parts` -> `all` (decl, `len(all)`, `range all`).
- `arx_go/parts.go` `PartsExportCSV`: `parts` -> `all` (decl, `range all`).
- `arx_go/rfq_bom.go` `planRFQLines` param `parts` -> `byID` (2 uses: `byID[id].PartNumber`, `p := byID[id]`); `loadRFQGraph` local `parts` -> `byID` (decl, `byID[p.ID] = p`, return); `buildRFQPlan` `edges, parts, err :=` -> `edges, byID, err :=` and the `planRFQLines(...)` arg.
- `arx_go/suppliers.go` `SupplierEdit` and `SupplierUpdate`: local `contacts` -> `cs` (declaration plus every `"Contacts": contacts` map entry; 5 uses after #570, locate by symbol).
- `arx_go/templatefuncs.go` `cityLine`: `parts` -> `segs` (4 uses).
- `internal/contacts/contacts.go`, `internal/inventory/inventory.go`, `internal/parts/parts.go`, `internal/purchasing/purchasing.go`, `internal/reports/reports.go`: `func New(db dbq.DBTX)` -> `func New(conn dbq.DBTX)` and `dbq.New(conn)`.
- `internal/docfiles/paths.go` `resolveExisting`: `real` -> `resolved` (3 uses).
- `internal/records/stepexpr.go`: `min`, `max` locals -> `minV`, `maxV` (uses: `all` closure x2, `ResolvedStep` literal `SpecMin`/`SpecMax`, and the `if min.ok` / `if max.ok` block with `rs.Evals.Min/Max`).
- `internal/records/types.go` (two blocks near `DecimalNumber(step.SpecMin)` / `SpecMax`): `min`, `max` -> `minV`, `maxV` including the `f >= min` / `f <= max` comparisons.

## 3. Idiom changes

### B1#15 `APIPartLocalAttachments` (`arx_go/parts.go`)
Loop body becomes:
```go
fn := row.FileName
if !urlutil.IsLocalFile(fn) || urlutil.IsLocalDir(fn) { continue }
out = append(out, att{ID: row.ID, BaseName: urlutil.FileBaseName(fn)})
```
Drop the `a := att{...}` temp. Remove the `"path/filepath"` import from parts.go (its only use was this loop; confirm with a build). `strings` stays.

### S#10 `internal/migrate/migrate.go`
Replace `var pe *goose.PartialError; if errors.As(err, &pe) { res = pe.Applied }` with `if pe, ok := errors.AsType[*goose.PartialError](err); ok { res = pe.Applied }`. Keep the `errors` import (still used). Covered by `TestRun_*` only for other paths, hence no new test (mechanical, compiler-checked).

### B5#14 sort.Slice -> slices (8 sites)
Replace `"sort"` import with `"cmp"` and `"slices"` (only the sites below use `sort` in those files; `named_query.go` keeps `sort.Strings`, untouched). `sort.Slice` is unstable, so ties were unspecified before; stable is used only where input order is deterministic and ties are plausible.

| site | comparator | variant |
|---|---|---|
| `arx_go/files.go` `renderDirListing` (`[]os.DirEntry`) | dirs first, then `strings.ToLower(Name)`: `slices.SortStableFunc(rawEntries, func(a, b os.DirEntry) int { if a.IsDir() != b.IsDir() { if a.IsDir() { return -1 }; return 1 }; return cmp.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name())) })` | stable (input is `os.ReadDir` order, ties = names differing only in case) |
| `arx_go/reports.go` `dashboardRecentActivity` | newest first: `b.Timestamp.Compare(a.Timestamp)` | stable (items appended parts-then-PO events; equal timestamps keep that order) |
| `arx_go/rfq_bom.go` `planRFQLines` (`[]rfqLine`) | `cmp.Compare(a.Part.PartNumber, b.Part.PartNumber)` | stable (input is reverse DFS order, deterministic; same part number with different revisions can tie) |
| `arx_go/rfq_bom.go` `buildRFQPlan` (`plan.Groups`) | `cmp.Compare(a.SupplierName, b.SupplierName)` | plain `SortFunc` (input is built by ranging a map, order already random, nothing to preserve) |
| `internal/db/connerr.go` `redact` (`[]string`) | longest first: `cmp.Compare(len(b), len(a))` | plain `SortFunc` (equal-length distinct strings cannot contain each other, so order is irrelevant) |
| `internal/parts/cost.go` `BuildCost` (`result.Lines`) | `cmp.Compare(a.PartNumber, b.PartNumber)` | plain `SortFunc` (built from `range leaves`, a map) |
| `internal/reports/reports.go` `LowestYieldForms` (`[]FormYield`) | `cmp.Compare(a.FPYPct(), b.FPYPct())` | stable (built in first-seen `order`, deterministic; equal yields tie) |
| `internal/reports/reports.go` `OnTimeDelivery` | `cmp.Or(cmp.Compare(a.OnTimePct, b.OnTimePct), cmp.Compare(a.SupplierName, b.SupplierName))` | plain `SortFunc` (total order incl. name) |

### B5#10
- `arx_go/settings.go`: delete `firstNonEmpty`; in `selectConnectPassword` call `cmp.Or(testPosted, storedTest, posted, storedDB)` and `cmp.Or(posted, storedDB)`; add `"cmp"` import.
- `arx_go/decimalfmt.go`: delete `hasFlag`; use `strings.ContainsRune(flags, '+')` and `strings.ContainsRune(flags, '-')`; add `"strings"` import.

### B5#11 `parseQuerySpec` (`arx_go/named_query.go`)
```go
name, rest, found := strings.Cut(s, "(")
if !found { return strings.TrimSpace(s), params }
name = strings.TrimSpace(name)
paramStr := strings.Trim(rest, "()")
```
and per param: `key, val, ok := strings.Cut(p, "="); if !ok { continue }; params[strings.TrimSpace(key)] = strings.TrimSpace(val)`. Equivalent to the old `Index` code, including the quirk that `Trim("()")` strips all leading/trailing parens (pinned by the characterization tests).

### B6#15 `setNavContext` (`arx_go/navcontext.go`)
Replace the `if ref := r.Referer(); ref != ""` hand-parse with:
```go
if refPath := sameOriginRefererPath(r); refPath != "" {
    refPath, _, _ = strings.Cut(refPath, "?")
    refPath = strings.TrimRight(refPath, "/")
    if refPath == "" { refPath = "/" }
    ... existing resourceBase/listPaths block unchanged ...
}
```
Behaviour change (accepted): a cross-origin or unparsable Referer no longer touches nav context. `sameOriginRefererPath` is in `arx_go/render.go` and returns "" for a different host.

### B1#13 `partnumber.go`
- `suggestBaseNumber`: always `used := map[int]bool{}`, `top := 0`; in the loop `used[n] = true; top = max(top, n)` (builtin, no shadow); after the loop `next := top + 1; if cfg.Mode == "next_open_after" { next = cfg.Floor; for used[next] { next++ } }`; `return fmt.Sprintf("%0*d", cfg.Width, next)`. Drop `gapFill`/`var next int` branches.
- `PartsNextNumber`: replace the manual Content-Type + `json.NewEncoder(w).Encode(...)` with `writeJSON(w, map[string]string{"suggestion": suggestion})` (same bytes: `{"suggestion":"..."}\n`, `Content-Type: application/json`).
- `SettingsPartNumberingSave`: replace `_ = r.FormValue("numbering_doc_part_number") // parses the form` with `if err := r.ParseForm(); err != nil { http.Error(w, "bad form data", http.StatusBadRequest); return }` (repo convention, same text as forms.go/auth.go). Place after the `h.database() == nil` redirect.

### B5#7 rowJSON
- `arx_go/named_query.go`: add `json:"value"` / `json:"label"` tags to `QueryRow`. In `APINamedQuery` delete the local `rowJSON`; `resp.Rows` becomes `[]QueryRow` and the copy loop becomes `out := resp{ResultType: qr.ResultType, Rows: qr.Rows}`.
- `arx_go/named_query_settings.go` `SettingsNamedQueryTest`: same (anonymous struct `Rows []QueryRow`, `Rows: qr.Rows`, delete copy loop).
- A nil `qr.Rows` still encodes as `null`; empty non-nil slice never occurs (rows appended with `append`). Check no other code JSON-encodes `QueryRow` (`grep -rn QueryRow arx_go`).

### B5#9 `find.go` kindInfo
Replace the three `Kind` switches (`findURL`, `matchedLabel`, the label/kind block) with one table:
```go
type kindDetail struct {
    url     func(r inventory.FindResult) string
    matched string                                // name-match label
    kind    string                                // pick-list Kind column; "" = upper-cased first letter of r.Kind
    label   func(r inventory.FindResult) string  // nil = "<Kind> <ID>" using the upper-cased kind
}
var kindInfo = map[string]kindDetail{ ... }
var defaultKind = kindDetail{...}   // used for "build" and any unknown kind
```
Entries (current behaviour, keep verbatim):
- `unit`: url `/part/%d/units/%d` (PartID, ID); matched "Serial number".
- `lot`: url `/part/%d/lots/%d` (PartID, ID); matched "Lot number".
- `part`: url `/part/%d` (ID); matched "Part number".
- `po`: url `"/po/" + url.PathEscape(PoNumber)`; matched "PO number"; kind "PO"; label "PO "+PoNumber.
- `po_line`: same url as `po`; matched "PO vendor part number"; kind "PO vendor PN"; label "PO "+PoNumber.
- `company`: url `/supplier/%d` (ID); matched "Company name".
- `contact`: url `/contact/%d` (ID); matched "Contact name".
- `mfg_part`: url `/part/%d/suppliers` (PartID); matched "Manufacturer part number"; kind "MPN"; label "Part %d" (ID).
- `supplier_part`: url `/part/%d/suppliers` (PartID); matched "Supplier part number"; kind "Supplier PN"; label "Part %d" (ID).
- `defaultKind` (build/unknown): url = output-lot trace `/part/%d/lots/%d` (PartID, OutputLotID) when `OutputLotID != 0`, else `/part/%d/build`; matched "Lot number".
`findURL`, `matchedLabel` and the row loop look up `kindInfo[r.Kind]` falling back to `defaultKind`. Order: first extract `findRows(res []inventory.FindResult) []findRow` verbatim from `Find` (Open question 2), add its characterization test, then introduce the table.

### B5#12 scan loop (`execQuery`, `arx_go/named_query.go`)
Extract (behaviour-preserving first, so the new tests compile) from `execQuery`:
```go
type rowScanner interface { Next() bool; Scan(dest ...any) error; Err() error }
func scanQueryRows(rows rowScanner, ncols int, resultType string) (QueryResult, error)
```
`execQuery` calls it with `len(cols)` after `Columns()`. Stub phase keeps `continue` on Scan error; final phase:
```go
if err := rows.Scan(scanDest...); err != nil { return QueryResult{}, fmt.Errorf("scan: %w", err) }
val := vals[0]
if !val.Valid || val.String == "" { continue }
label := val.String
if ncols >= 2 && vals[1].Valid && vals[1].String != "" { label = vals[1].String }
result.Rows = append(result.Rows, QueryRow{Value: val.String, Label: label})
if resultType == "single" { break }
```
Keep the trailing `rows.Err()` check inside `scanQueryRows`. Label rule is equivalent to the old `label`/`lbl` pair (col 2 if present and non-empty, else value). `*sql.Rows` satisfies `rowScanner`. Callers (`APINamedQuery`, `SettingsNamedQueryTest`, `runNamedQuery`) already turn `execQuery` errors into 500 / 400.

### B6#19 `scanNamedParams` (`internal/db/namedparams.go`)
Add helpers (each returns the end index of the skipped span, `len(q)` when unterminated):
- `skipQuoted(q string, i int) int`: `c := q[i]; for e := i + 1; e < len(q); e++ { if q[e] == c { if e+1 < len(q) && q[e+1] == c { e++; continue }; return e + 1 } }; return len(q)`.
- `skipLineComment(q string, i int) int`: `if nl := strings.IndexByte(q[i:], '\n'); nl >= 0 { return i + nl }; return len(q)` (stops before the newline).
- `skipBlockComment(q string, i int) int`: `if cl := strings.Index(q[i+2:], "*/"); cl >= 0 { return i + 2 + cl + 2 }; return len(q)`.
- `paramEnd(q string, from int) int`: advance while `isParamNameByte`.
Main loop switch: `'\''`/`'"'` -> `end = skipQuoted`; `--` -> `skipLineComment`; `/*` -> `skipBlockComment`; `@@` -> `end = paramEnd(query, i+2)` (written through unchanged); `@` -> `end = paramEnd(query, i+1)`; if `end > i+1`, `sb.WriteString(fn(query[i+1:end])); i = end; continue`. Default `end = i + 1`. Also `"$" + strconv.Itoa(p)` in `RewriteNamedParams`; imports: drop `fmt`, add `strconv`. Existing three tests must pass unchanged; the refactor is about 40 lines, so it stays in this PR (if it grows past that, split it out as the issue allows).

## Test plan

### 1. Coverage audit (existing)
- `scanNamedParams`/`RewriteNamedParams`/`NamedParamRefs`: `internal/db/namedparams_test.go` `TestRewriteNamedParams`, `TestRewriteNamedParams_SkipsLiteralsAndComments` (single quote, double quote, `''` escape, `--`, `/* */`, `@@`, unknown name), `TestNamedParamRefs`. Not covered: unterminated string/comment, `--` at EOF without newline, lone `@`, `""` escape, adjacent tokens.
- `parseQuerySpec`: `arx_go/helpers_tr_test.go` `TestParseQuerySpec` (5 cases: plain name, params, no prefix, spaces, param without `=`). Not covered: empty parens, no closing paren, `=` inside value, nested/extra parens.
- `setNavContext`/`sameOriginRefererPath`: only `TestIntegration_PartTabs_NavBackLink` (`arx_go/part_nav_render_integration_test.go`, same-origin Referer through a real page). No unit test of either function.
- `suggestBaseNumber`: `arx_go/partnumber_test.go` `TestSuggestBaseNumber` (5 subtests). `PartsNextNumber`: `arx_go/review_lane_bugs_test.go` `TestPartsNextNumber_DBErrorReturns500` (error path only); success bytes untested. `SettingsPartNumberingSave`: `TestIntegration_SettingsPartNumberingSave_PersistsConfig` (`arx_go/numbering_doc_integration_test.go`).
- `find.go`: `arx_go/find_test.go` `TestFindURL`, `TestMatchedLabel`, `TestFindTemplateRenders`; integration `find_integration_test.go` (5 tests). The pick-list Kind/Label block is untested at unit level.
- Named-query JSON: `TestAPINamedQuery_BadSpecPrefix` (unit), `TestIntegration_APINamedQuery_EndToEnd` (only checks `"rows"` substring), `TestIntegration_RunNamedQuery_*`, `TestIntegration_SeededNamedQueries_Postgres`, `TestIntegration_RecordsWrites_SaveResults...NamedQueryCRUD`. `SettingsNamedQueryTest` response untested.
- Sort sites: `TestFolderListing_SortOrder` (`arx_go/files_test.go`, all four listings); `TestIntegration_DashboardRecentActivity` (newest-first); `TestPlanRFQLines` (`arx_go/rfq_bom_test.go`, quantities only, not line order); `TestIntegration_BuildRFQPlan_Graph` (one group only); `TestClassifyConnectError_DetailsRedactsSecrets` (not the longest-first rule); `TestIntegration_BuildCost*` (`rollup_cost_integration_test.go`, lookup by part number, not order); `TestIntegration_DashboardFailureModesAndYield` (lookup of form 6001, not order); `TestIntegration_QueryOnTimeDelivery` (one row).
- `firstNonEmpty`: `TestSelectConnectPassword_Precedence` (`arx_go/settings_save_test.go`, all fallbacks). `hasFlag`: `TestTemplatePrintf` (`arx_go/decimal_test.go`, `+` flag covered, `-` left-align not).
- User-visible ST1005 text: `TestDecodePastedImage` / `TestDecodeDataURL_AttachResultExtsAcceptsPDF` (`arx_go/api_test.go`, both decodeDataURL strings), `TestSettingsSave_Restricted_TargetChangeRefused` (substring "sign in as an admin to change the server"), `inventory_integration_test.go` (3 of 4 inventory sentences; "lot-controlled" one not), `pricing_integration_test.go` (price-exists sentence).
- `APIPartLocalAttachments`: `TestIntegration_APIPartLocalAttachments` (`arx_go/attachments_integration_test.go`).

### 2. Characterization tests (new; must pass on unchanged code)
Unit (default `go test ./...`):
- `internal/db/namedparams_test.go` `TestScanNamedParams_EdgeCases`, table through `RewriteNamedParams(in, []string{"pn"})`: unterminated `'abc @pn` unchanged; unterminated `/* @pn` unchanged; `-- @pn` at EOF no newline unchanged; `-- @pn\n@pn` -> comment kept, second `$1`; lone `@ ` and trailing `@` unchanged; `"a""b @pn"` unchanged; `@@pn @pn` -> `@@pn $1`; `a / b - c @pn` -> `$1` (single `/` and `-` not comments); `@pn@pn` -> `$1$1`; `@pn::text` -> `$1::text`.
- `arx_go/helpers_tr_test.go` extend `TestParseQuerySpec`: `query:foo()` -> name foo, no params; `query:foo(@a=1` -> a=1; `query:foo(@a=x=y)` -> a="x=y"; `query:foo((@a=1))` -> a=1; `query:foo(@a=(1))` -> a="(1" (pins the Trim quirk); `query:foo( @a = 1 , @b=2 )` -> a=1,b=2; `query:foo(=5)` -> key "" = "5".
- `arx_go/navcontext_test.go` (new) using `testHandler()`; helper `navReq(host-default example.com, referer, cookie)` and `navState(h, rec)` decoding the `arx-session` Set-Cookie through `h.session` + `navBack`. Cases: same-origin non-list Referer with a different `resourceBase` -> back = prior current URL/label; same-origin list Referer (`/pos`, `/`, with `?q=` and trailing `/`) -> back cleared; same-origin Referer with same `resourceBase` -> back unchanged; no Referer -> back unchanged; always sets current url/label.
- `arx_go/partnumber_test.go` extend `TestSuggestBaseNumber`: gap-fill with no parts and floor 5 -> `00005`; max_plus_one ignoring a negative segment (cfg Separator "_", SegmentIndex 1, part number `"x_-5"`) -> `00001`; width padding wider than number; gap-fill when used numbers below floor are ignored (already) plus contiguous run starting at floor.
- `arx_go/decimal_test.go` extend `TestTemplatePrintf`: `{"%-8.2f|", 1.5}` -> `"1.50    |"`; `{"%+-8.2f|", 1.5}` -> `"+1.50   |"`.
- `arx_go/build_test.go` (or existing build test file) `TestParseBuildQty`: `""`, `"0"`, `"-1"`, `"abc"` -> error text exactly `Enter a positive build quantity.`; `"2.5"` -> 2.5.
- `arx_go/settings_save_restricted_test.go` add `TestSettingsForm_Restrict_Message`: restricted form with changed `dbServer` -> error text exactly `Nothing was saved: sign in as an admin to change the server, database or user.`.
- `arx_go/api_test.go` add exact-text asserts for `decodeDataURL` errors: `"Unsupported image type: image/bmp"`, `"Invalid base64 image data: "` prefix (existing tests use `Contains`; add exact equality for the unsupported-type string and `HasPrefix` for base64).
- `arx_go/rfq_bom_test.go` `TestPlanRFQLines_SortedByPartNumber`: three purchased parts inserted in reverse PN order plus two with the same PN (different IDs) -> lines in PN order, same-PN pair in reverse-DFS input order (pins stable choice).
- `internal/db/connerr_test.go` `TestRedact_LongestFirst`: `redact("x pw-long y", []string{"pw", "pw-long"})` -> `"x *** y"`.
- `arx_go/find_test.go` `TestFindRows` (needs `findRows`, introduced by the verbatim extraction step before this test is written, then run on that code): one result per kind -> exact `findRow` Kind/Label/Number/PartNumber/PartDescription/Matched/URL, e.g. `lot` ID 8302 -> Kind "Lot", Label "Lot 8302"; `unit` -> "Unit 7"; `build` -> "Build N"; `part` -> "Part N"; `company` -> "Company N"; `contact` -> "Contact N"; `po` -> Kind "PO", Label "PO <number>"; `po_line` -> Kind "PO vendor PN", Label "PO <number>"; `mfg_part` -> Kind "MPN", Label "Part <ID>"; `supplier_part` -> Kind "Supplier PN", Label "Part <ID>". Also extend `TestFindURL`/`TestMatchedLabel` with an unknown kind (falls to build URL / "Lot number") and a `MatchedID`+`MatchedName` combo for `po`.
- `arx_go/named_query_unit_test.go` `TestScanQueryRows_Characterization` (needs `scanQueryRows`, introduced by the behaviour-preserving extraction): fake `rowScanner`; cases: 1 column -> label = value; 2 columns -> label = col 2; 2 columns with empty/NULL col 2 -> label = value; NULL/empty first column row skipped; `resultType=="single"` stops after first kept row; `Err()` non-nil -> error.
Integration (local container, `-tags integration`):
- `arx_go/named_query_readonly_integration_test.go` `TestIntegration_NamedQueryJSON_Bytes`: record exact bytes from the unchanged code and assert them: `SettingsNamedQueryTest` with `sql=SELECT part_number, description FROM part WHERE id = 3005` -> `{"result_type":"list","rows":[{"value":"ASM-1001","label":"Skyrunner Standard Drone (Serialized)"}]}\n`; same with `WHERE id = -1` -> `{"result_type":"list","rows":null}\n`; `APINamedQuery` with `query:parts_matching(@pattern=ASM-1001)` -> record the body from unchanged code and pin it. (Seed rows are fixed-ID; sentinel part 3005.)
- `arx_go/partnumber_integration_test.go` (or existing `rfq_bom_integration_test.go`): `TestIntegration_PartsNextNumber_Bytes`: body matches `^\{"suggestion":"\d+"\}\n$`, `Content-Type` exactly `application/json`.
- `arx_go/rollup_cost_integration_test.go`: in `TestIntegration_BuildCostConsolidation` add an assertion that `res.Lines` is sorted by `PartNumber`.
- `arx_go/reports_integration_test.go`: in `TestIntegration_DashboardFailureModesAndYield` assert `forms` is non-decreasing in `FPYPct()`.
- `arx_go/inventory_integration_test.go`: extend the existing stock-adjust test with the "lot-controlled" sentence (`This part is lot-controlled — select a lot or enter a new lot number.`) using a lot-tracked part posted with no lot.
No test knowingly locks in a bug.

### 3. Red tests (new; fail on the unchanged code at assertions)
- B5#12: `arx_go/named_query_unit_test.go` `TestScanQueryRows_ScanErrorReturned`: fake `rowScanner` whose first `Scan` returns `errors.New("boom")` after `Next()` true; assert `scanQueryRows` returns a non-nil error wrapping "boom" and an empty `QueryResult`. Today (after the stub extraction that keeps `continue`) it returns no error and silently drops the row, so it fails on the assertion. A second case: `Scan` ok on row 1, error on row 2 -> error returned, no partial result. Stub: the behaviour-preserving `scanQueryRows` extraction, compiled before this test is added. Not reachable through a live DB (`sql.NullString` destinations accept every driver value), so a fake is required.
- B6#15: `arx_go/navcontext_test.go` `TestSetNavContext_CrossOriginRefererIgnored`: first request to `/supplier/1` sets current; second request `/supplier/2` with Referer `http://evil.example/pos/5` and `req.Host` example.com; assert `navBack` is empty (no back URL set) and current is `/supplier/2`. Fails today because the hand-parse strips the host and treats `/pos/5` as a non-list page, copying the prior current into back. Also `TestSetNavContext_UnparsableReferer`: Referer `http://[bad` -> back unchanged. No stub needed (function exists).
- B1#13: `arx_go/partnumber_test.go` `TestSettingsPartNumberingSave_BadFormReturns400`: `testHandlerWithDB()` (or the `failing-driver` handler from `auth_test.go`), POST with `Content-Type: application/x-www-form-urlencoded` and body `a=%zz`; assert status 400. Fails today: `FormValue` swallows the parse error and the handler proceeds (redirect/200 or an error page). Use `failing-driver` so a today-path DB write returns an error instead of panicking on the `nop-driver` nil conn.

### 4. Manual-only
- Stock adjust (lot-tracked part): trigger each of the four lot messages and the price-edit duplicate message; confirm text and trailing period on the error page match before/after.
- Settings as a restricted (signed-out connection) user: change DB server and save; confirm the "Nothing was saved..." banner.
- Breadcrumb "back" link: navigate list -> detail -> sub-page in a browser, and confirm back link behaviour unchanged (same-origin).
- Directory listing, RFQ preview supplier order, and PO import picker (`APIPartLocalAttachments`) visually unchanged.
- Part numbering Settings: save with defaults, confirm redirect to `/settings`.

## Verify
1. `go build ./...`, `go vet ./...`, `go test ./...` from repo root.
2. Lint: expect 0 issues with the g4lint config (`--max-issues-per-linter 0 --max-same-issues 0`).
3. Acceptance greps (non-test code), all empty: `grep -rnE '[!=]= sql\.ErrNoRows' --include=*.go arx_go internal | grep -v _test`; `grep -rn 'sort\.Slice' --include=*.go arx_go internal | grep -v _test`; `grep -rnE 'firstNonEmpty|func hasFlag|rowJSON' arx_go`; `grep -n 'fn\[6:\]' arx_go/parts.go`. `grep -n 'errors.AsType' internal/migrate/migrate.go` has one hit.
4. Integration on the local container: `docker compose -f SQL/compose.yml up -d --wait db`; `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration ./arx_go/...` (use the port-override file if 55432 is Windows-reserved); `docker compose -f SQL/compose.yml restart db` between runs; `down` after. Never `ARX_TEST_FROM_CONFIG=1`.
5. CHANGELOG: under the branch's existing version entry add `### Changed` "Replace hand-rolled idioms with standard-library ones and clear lint leftovers (#580)" and `### Fixed` "Named-query pickers now report row scan errors instead of dropping rows; a cross-origin Referer no longer sets the breadcrumb back link (#580)".
