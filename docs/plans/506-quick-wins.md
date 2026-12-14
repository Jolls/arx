# Plan: #506 — quick wins (dead code, leftovers, two bugs)

All line numbers verified against `main` at 70bd822 (2026-12-14). `cmd/backfill_attachment_hash` is NOT touched.
Branch: `feature/506-quick-wins`. CHANGELOG: next version is `0.8.126` (top entry is `0.8.125`); the manager writes the combined entry, lines for this group are at the end.

## 1. Bug fixes

### 1a. `arx_go/templates/settings/settings.html:645`
- Delete the line `                              onsubmit="return resetPwForm(this)">` and end the previous line with `>` so the tag reads `<form method="post" action="/settings/users/{{.ID}}/password" class="m-0">`.
- `resetPwForm` is defined nowhere (grep: only this reference). `promptPw(this)` on the button (line 649, defined line 1133) stays.

### 1b. `arx_go/parts.go` `PartUpdate` (lines 561, 581)
- Line 561: `p, backURL, backLabel, _ := h.partPageBase(w, r, id, "edit")` becomes `p, backURL, backLabel, ok := h.partPageBase(w, r, id, "edit")` followed by `if !ok { return }`, before `pf := partFromForm(r)`.
- Line 581: same change (inside `if err != nil {`), `if !ok { return }` before `units, _ := h.fetchUnits(...)`.
- `partPageBase` already rendered the error page (not found / load error / tab gate) when `ok` is false; today the handler then renders `part_edit.html` a second time into the same response.
- No other `PartUpdate`-style `_` discard of `partPageBase` exists (grep: only these two; all other callers use `ok`).

## 2. Go dead code

### 2a. `rowLineTotal`
- `arx_go/pos.go:220-228`: delete the function (and its trailing blank line). `polRow` stays (used by `extractPolRows`, `polRowToArgs`). `decimal` import stays.
- `arx_go/helpers_test.go:94-107`: delete `TestRowLineTotal`.
- `arx_go/decimal_test.go:55-64`: delete `TestDecimalArithmeticIsExact` and its 2-line comment (its only assertion is `rowLineTotal`). Helper `d` stays (used elsewhere in the file).

### 2b. `isImageRow` / `isFileRow` / `imageResult` FuncMap entry
- `arx_go/render_records.go:200-205` delete `isImageRow`; `:214-218` delete `isFileRow`. Update the `isAttachRow` comment (`:208`, "any row isImageRow or isFileRow accepts") to "any row `attachRowKind` classifies as an image or file". `attachRowKind` and `isAttachRow` stay.
- `arx_go/render_records.go:87` delete the `"imageResult": imageResult,` FuncMap entry. Keep the `imageResult` function and `imageResultRe` (used by `attachRowKind`). No template references it (grep of `arx_go/templates`, `static`: none).
- `arx_go/render_records_test.go:13-55`: rewrite the three tests to call `attachRowKind` instead (same rows):
  - `TestIsImageRow_AttachStepAnyValueIsImage` -> `TestAttachRowKind_AttachStepAnyValueIsImage`, assert `attachRowKind(row) == "image"`.
  - `TestIsFileRow_PDFAttachStepIsFileNotImage` -> `TestAttachRowKind_PDFAttachStepIsFile`, assert `== "file"`.
  - `TestIsImageRow_LegacyNonAttachRowMatchingRegexStillImage` -> `TestAttachRowKind_LegacyNonAttachRowMatchingRegexStillImage`, assert `== "image"`.
  - Update the doc comments (`isImageRow`/`isFileRow` mentions at lines 13-15, 27-29, 43-46) and error strings accordingly. Mentions at lines 88-90, 259, 276 are about `imageResult`/`imageResultRe` and stay.
- `arx_go/helpers_tr_test.go:175-190` (`TestImageResult`) stays (function kept).
- `docs/conventions.md:110` mentions `imageResult()`: stays (function kept). `docs/plans/*` mentions are history: leave.

### 2c. `fmtFloat` and `formatFileSize` FuncMap entries
- `arx_go/handlers.go:1154-1159` delete the `"fmtFloat": func...` entry (no template uses it; grep clean). `strconv` import stays (other uses in file; confirm with `go build`).
- `arx_go/handlers.go:1065` delete `"formatFileSize": formatFileSize,`. Keep the function (`handlers.go:1196`, used by `files.go:244`, tested by `handlers_test.go:89`).

### 2d. `arx_go/models/trmodels.go`
- Delete `UnitSerial string` field (line 83), `IsUnitLevel` + its comment (lines 88-91), `HasSnapshot` + its comment (lines 165-171), `FormEvent` struct + comment (lines 204-213), `EventSnapshot` struct + comment (lines 258-263). Grep: no Go/template/JS use of any of these (the only `UnitSerial` hits elsewhere are `internal/inventory` `UnitSerialLocked` and `TestIntegration_UnitSerialLocked`, unrelated). `RecordEvent`'s comment line directly after `FormEvent` (`// RecordEvent is a row in the record_events table.`) must stay attached to its type: check the blank-line/comment structure after deletion.
- `arx_go/models/trmodels_test.go:97-120`: delete `TestHasSnapshot`. `boolPtr` in this file (line 44) is a different function used by `ComputePassFail` tests: keep.
- Leave `docs/plans/415-cross-link-audit.md` mentions (history).

### 2e. `applyPODefaults` always-nil first result
- `arx_go/pos.go:492` signature becomes `(receiverContacts []ContactSummary, noDefaultReceiver bool)`; line 525 `return supplierContacts, receiverContacts, noDefaultReceiver` becomes `return receiverContacts, noDefaultReceiver`. Update the doc comment (lines 488-491) only if it mentions the supplier list (it says "contact dropdown lists"; change to "receiver contact dropdown list").
- Callers: `pos.go:539` (`PONew`) and `pos.go:1923` (`RFQNew`) — both then pass `"SupplierContacts"` to the template from the removed variable. Check `arx_go/templates/pos/po_edit.html` for `SupplierContacts`: if the template ranges over it, keep the key with `nil` literal (`"SupplierContacts": nil`) so rendering is unchanged; if unused, drop the key. (Read the template before editing.)
- `arx_go/rfq_bom.go:270` `h.applyPODefaults(r, &po)` discards results: no change.
- `arx_go/po_reads_integration_test.go:486`: `sup, recv, noDefault := ...` becomes `recv, noDefault := ...`; delete the `if sup != nil { ... }` block (lines 487-489) and change `run`'s return to `(models.PurchaseOrder, []ContactSummary, bool)` unchanged.

### 2f. `contactFromForm` no-op block
- `arx_go/contacts.go:219-222` delete the `if v := fv(r, "CNSUID"); v != "" { _ = v }` block. Nothing else reads `CNSUID` in Go (grep before editing; also check `templates/contacts/` for a `CNSUID` input — leave the template untouched, it is out of scope).

### 2g. Unused test helpers
- `arx_go/records_history_test.go:9-10` delete `//go:fix inline` and `func boolPtr(...)`.
- `arx_go/part_detail_integration_test.go:73` change to `func intPtr(v int) *int { return &v }` (delete `floatPtr` only; `intPtr` stays).

## 3. Config

- `internal/config/config.go:67-79` delete the `// Backward compat: parse DATABASE_DSN ...` block; remove the now-unused `"net/url"` import (line 9; only use is line 70).
- `internal/config/config_test.go:20` remove `"DATABASE_DSN",` from `clearConfigEnv`'s key list. Update the comment at lines 38-39 ("so LoadLocal never falls into migrateLegacy") to say the file is written so `LoadLocal` doesn't read a missing file's default path.
- `internal/config/local.go`: delete `migrateLegacy` (lines 61-end); in `LoadLocal` delete the `if lc := migrateLegacy(); lc != nil { _ = SaveLocal(lc); return lc, nil }` block (lines 37-40) so a missing file still returns `&LocalConfig{}, nil`; update the `LoadLocal` doc comment (lines 29-30) to drop the two-app migration sentence. `encoding/json` and `os` imports stay (used by `LoadLocal`/`SaveLocal`).
- `internal/config/local_test.go`: delete the whole file (every test and both helpers are legacy-only; `writeLegacyFile`/`assertBoolPtr` have no other users — grep confirmed).
- `go.work.sum`: `git rm go.work.sum` (no `go.work` exists; single module). No other file references it (README/CI/docs grep: only historical CHANGELOG/review text).
- `.env.example`: replace `# SQL Server / Azure SQL` (line 6) — see Open question 1 for exact wording.

## 4. Frontend

- `arx_go/static/records/app.js:45-120`: delete the whole pagination IIFE including its two-line leading comment (`// --- Client-side pagination ... ---` through `}())`), keeping the blank line separation before `// --- Pass/fail badge computation for edit view ---`. No template emits `data-paginate` (grep clean). `history_hidden_test.go` reads other functions of this file: unaffected.
- `arx_go/static/table-sort.js:24` delete `if (window.__trRepaginate) window.__trRepaginate();` (hook is only set by the deleted IIFE).
- `arx_go/templates/records/not_found.html`: `git rm`. Not rendered anywhere; `NotFound` renders `shared/not_found.html`. `templates_parse_test.go` references only `shared/not_found.html`: unaffected (templates.go globs `records/*.html`).
- `arx_go/static/app.css:100-101`: delete the `.header-app-link` and `.header-app-link:hover` rules (no template/JS use; grep clean).

## 5. Docs and CI

### 5a. `SQL/SCHEMA.md` (per review row S#5; keep column semantics, drop history/azure/run-this-migration prose)
- Lines 38-45: delete the `### Db-table-rename effort — complete` section (heading through the "...old name and abbreviation." paragraph) and its trailing blank line.
- Line 61: delete the sentence ` Converted so far: contacts, part categories.`
- Lines 144-: delete the `> **Dropped trigger:** trg_Tests_history ...` note (one line plus its surrounding blank line).
- Line 187: `The SQL Server (Azure) DDL and migrations live only at the archive/release-0.7 tag.` — see Open question 2.
- Line 246: delete the `` `SQL/azure/...` paths below are historical pointers ... `` sentence once no `SQL/azure` text remains in the table.
- Table reference rows, remove these exact fragments (line numbers current; do not reflow other text):
  - Line 250 (`part`): `(renamed from \`PN\` in commit 6, then \`part_number\`→\`part\` in commit 8; the \`part_number\` column keeps its name; Go struct fields were aligned to the columns in #693)` (keep the remainder of that sentence about the `part_number` column only if it is still true — the full parenthetical is the rename history); `, \`SQL/azure/migrations/migrate_release_status_check.sql\`` inside the `(#540, ...)` parenthetical; `(was \`PNFILLinks\`)` and `(was \`PNPOLinks\`)`.
  - Line 253 (`part_attachment`): `(Renamed from \`FIL\` in db-table-rename commit 3; Go struct fields aligned to the columns in #693.)`; ` Run \`SQL/azure/migrations/migrate_71_attachment_hash.sql\`.`
  - Line 254 (`bom`): `(Renamed from \`PL\` in db-table-rename commit 2; Go struct fields aligned to the columns in #693.)` (full parenthetical).
  - Line 255 (`company`): `(formerly \`SUNumOfLNKs\`/\`SUNumOfPOs\`, renamed in #31)`.
  - Line 256 (`company_attachment`): ` Run \`SQL/azure/migrations/migrate_71_attachment_hash.sql\`.`
  - Line 257 (`contact`): `(Renamed from \`CN\` in db-table-rename commit 1; Go struct fields were aligned to the columns in #693. ...)` — keep only the fact that `user_account_link` was dropped in #534/#540, minus the `see \`SQL/azure/migrations/...\`` pointer.
  - Line 258 (`purchase_order`): `(renamed from \`PO\` in db-table-rename commit 4)`; the clause `; nothing parses it as an int except \`TRY_CAST\` in \`SQL/azure/seed_test_data.sql\`'s \`PO_Number_Seq\` restart, which safely ignores the \`R\`-suffixed rows` (keep `\`number\` is VARCHAR`); the final sentence `Run \`SQL/azure/migrations/migrate_po_status_lifecycle.sql\`, then ... to migrate existing databases.`
  - Line 259 (`purchase_order_history`): `; renamed from \`PO_history\` in db-table-rename commit 4`.
  - Line 260 (`po_line`): `(Renamed from \`POL\` in db-table-rename commit 5; Go struct fields were aligned to the columns in #693.)`.
  - Line 261 (`inventory_transaction`): `(FK added in \`SQL/azure/lot.sql\` after \`lot\` exists)` and `\`FK_inv_txn_build\` added in \`SQL/azure/build.sql\` after \`build\` exists` (keep the rest of each sentence).
  - Line 263 (`lot`): `VARCHAR(MAX) NULL` -> `TEXT NULL` only if the DDL says TEXT (check `SQL/lot.sql` column type first; use the DDL's actual type); ` Run \`SQL/azure/migrations/migrate_872_lot_and_record_notes.sql\`.`
  - Line 265 (`unit`): ` Run \`SQL/azure/migrations/migrate_740_unit_table.sql\` ... \`migrate_799_unit_source.sql\` to drop \`CK_unit_provenance\` and add \`source\`.`
  - Line 270 (`form`): `(renamed from \`Forms\` in db-table-rename commit 7; Go struct fields still use old names)`.
  - Line 272 (`form_record`): `(renamed from \`TestRecords\` in db-table-rename commit 7)`; ` Run \`SQL/azure/migrations/migrate_742_form_record_unit_fk.sql\` to add ...`; `— renamed from \`comments\` in #874`; `VARCHAR(MAX) NULL` (same DDL-type check against `SQL/form_record.sql`); ` Run \`SQL/azure/migrations/migrate_872_lot_and_record_notes.sql\`.`
  - Line 275 (`form_row_history`): rewrite the `changed_by` sentence to drop `SYSTEM_USER`/SQL Server `CONTEXT_INFO`: `changed_by`: the real app username via the Postgres `arx.username` GUC (#207); rows before the #207 cutover (2026-06-19, v0.5.24) carry OS/DB logins, normalized where identifiable (#630).
  - Line 276 (`result`): `(renamed from \`TestResults\` in db-table-rename commit 7)`.
  - Line 277 (`record_event_results`): ` Run \`SQL/azure/migrations/migrate_record_event_results.sql\` to add the table to existing databases.`
  - Line 278 (`users`): the five ` Run \`SQL/azure/migrations/migrate_*.sql\` to add this column(s) to existing databases ...` sentences (750_users_is_admin incl. its backfill note, users_po_defaults, users_accent_color, users_default_route, 847_users_timezone incl. "existing rows get the default, so no separate backfill step is needed").
- After editing: `grep -n "SQL/azure\|VARCHAR(MAX)\|CONTEXT_INFO\|SYSTEM_USER\|TRY_CAST\|PNFILLinks\|PNPOLinks\|SUNumOf\|db-table-rename" SQL/SCHEMA.md` returns nothing (apart from the line 187 decision in Open question 2).
- Do not edit `docs/plans/*`, `CHANGELOG.md` history, or `docs/code-review-*`.

### 5b. `SQL/triggers.sql`
- Line 1: `-- Postgres port of SQL/triggers.sql (issue #625, #670).` -> `-- Denormalized counts and the form_row audit history (issues #625, #670).`
- Lines 10-12: `-- Like the SQL Server set, the count triggers recompute ...` -> `-- The count triggers recompute ...` (drop `Like the SQL Server set,`; keep the rest of the sentence).
- Lines 14-15: `— the closest match to SQL Server's inserted/deleted pseudo-tables: they fire once per statement ...` -> drop the `the closest match to SQL Server's inserted/deleted pseudo-tables:` clause, keep `they fire once per statement over the whole affected set`.
- Not a DDL change: no migration, no `checksums.txt`, no seed edit. Run `sqlc diff` afterwards (comments in `SQL/*.sql` are in sqlc's schema list).

### 5c. `SQL/form_row_history.sql:13`
- `-- set by trigger when ported.` -> `-- set by trigger.` (the trigger sets it).

### 5d. `.github/workflows/test.yml` (`postgres-integration`, lines 42-77)
- Env: `ARX_TEST_DSN: postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require`.
- Move `actions/checkout@v7` and `setup-go` steps to the top; delete steps "Start Postgres (TLS)", "Install psql", "Load schema, triggers, and seed data".
- Add first after checkout: `- name: Start Postgres (SQL/compose.yml)` / `run: docker compose -f SQL/compose.yml up -d --wait db`.
- Keep "Integration test" (`go test -tags integration ./arx_go/...`) and "Migration runner smoke test (#91)" unchanged (they reuse `$ARX_TEST_DSN`).
- Comment lines 42-43: replace `against postgres:18` with `against the container in SQL/compose.yml` (the pin now lives only there).

### 5e. `.github/workflows/postgres-version-check.yml:51`
- In the `body=` string: `in \`SQL/compose.yml\` and \`.github/workflows/test.yml\`` -> `in \`SQL/compose.yml\``.

## 6. Reference sweep (run after edits; each must return nothing outside `docs/plans/`, `docs/code-review*`, `CHANGELOG.md`, `.local/`)
`rowLineTotal|isImageRow|isFileRow|"imageResult"|fmtFloat|"formatFileSize"|FormEvent\b|EventSnapshot\b|IsUnitLevel|HasSnapshot|\.UnitSerial\b|migrateLegacy|DATABASE_DSN|local\.pm|local\.tr|data-paginate|__trRepaginate|header-app-link|resetPwForm|floatPtr|go\.work`. (`InsertFormEvent`, `loadEventSnapshots`, `UnitSerialLocked`, `boolPtr` in `models/trmodels_test.go` and `boolPtrEqual` are different identifiers and stay; `formatFileSize` function and `imageResult` function stay.)

## 7. Verification commands
- `go build ./... && go vet ./... && go vet -tags integration ./... && go test ./...`
- `sqlc diff` (after SQL comment edits)
- Integration (local container, per CLAUDE.md): `docker compose -f SQL/compose.yml up -d --wait db`, `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration ./arx_go/...`, `restart db` between runs, `down` at end.

## Test plan

### 1. Coverage audit (existing)
- `PartUpdate` success path: `integration_test.go` (line 347, description persisted), `part_detail_integration_test.go:236`, `part_summary_details_integration_test.go` `TestIntegration_PartSave_RedirectsToDetails`, `parts_integration_test.go:53` (tracking modes). No test covers either `PartUpdate` error path (empty part number, update error, missing part).
- `partPageBase` not-found/invalid-id: `part_tab_parallel_integration_test.go` `TestIntegration_PartTabs_NotFound` / `_InvalidID` / `_NotApplicable` (GET tabs only; `PartEdit` included there only via GET).
- `rowLineTotal`: `helpers_test.go` `TestRowLineTotal`, `decimal_test.go` `TestDecimalArithmeticIsExact` (both deleted).
- `attachRowKind`/`isImageRow`/`isFileRow`: `render_records_test.go` `TestIsImageRow_AttachStepAnyValueIsImage`, `TestIsFileRow_PDFAttachStepIsFileNotImage`, `TestIsImageRow_LegacyNonAttachRowMatchingRegexStillImage` (retargeted to `attachRowKind`); template-level cell rendering in the same file (lines ~88, ~259). `imageResult`: `helpers_tr_test.go` `TestImageResult`.
- `formatFileSize`: `handlers_test.go` (~line 89). `fmtFloat`: none.
- `HasSnapshot`: `models/trmodels_test.go` `TestHasSnapshot` (deleted). The other `trmodels.go` items: none.
- `applyPODefaults`: `po_reads_integration_test.go` `TestIntegration_POReads_ApplyPODefaults`; `PONew`/`RFQNew`: `route_budget_test.go` rows (lines 165-166), `integration_test.go:3642`; `PartCreateRFQsConfirm`: `rfq_integration_test.go:324`.
- `contactFromForm`: `contacts_integration_test.go` `TestIntegration_ContactUpdate`, `_MissingName`, `TestIntegration_ContactsNew`.
- Config: `internal/config/config_test.go` (`TestLoad_*`), `local_test.go` `TestMigrateLegacy_*` (deleted), `session_secret_test.go` `TestMigrateSecretsFromSharedConfig` (unrelated, stays).
- Templates: `templates_parse_test.go` `TestParseTemplates`, `TestSharedStandaloneTemplatesParse`; settings users reset-password handler: `auth_settings_integration_test.go:294`, `integration_test.go:2754,2791` (handler only, not the template markup).
- JS: `history_hidden_test.go` (reads `static/records/app.js` for `hiddenChangedSteps`); no test touches the pagination IIFE or `table-sort.js`.

### 2. Characterization tests (new; must pass on unchanged code)
Add to `arx_go/part_detail_integration_test.go` (or a new `arx_go/part_update_errors_integration_test.go`, `//go:build integration`), using `liveHandler`, `seedPart`, `postForm`, `withID`, `assertStatus`, `wantBody`, `wantNoBody`:
- `TestIntegration_PartUpdate_EmptyPartNumber_ExistingPart`: seed a part (`seedPart(t, h, ctx, "BUY")`), POST `PartUpdate` with `part_number=""` -> 200, body contains `Part Number is required` and `name="part_number"`, exactly one `</html>`. Pins the guard when `ok` is true; passes before and after.
- `TestIntegration_PartUpdate_MissingPart_NonEmptyNumber_Redirects`: POST `PartUpdate` for id `999999999` with `part_number=X` -> 302 to `/part/999999999/details` (`UpdatePart` is an `:exec` and does not error on zero rows). Locks in current behavior that the change does not touch (not a bug-lock for this issue; see Open question 4).
- No other characterization needed: all deletions are of unreferenced code, and `attachRowKind` behavior is already pinned by the retargeted tests.

### 3. Red tests (fail on current code, pass after)
All in the same integration file. CSRF: integration tests call handlers directly (no `RequireAuth`/`RequireCsrfOnPost` middleware; see the comment at `integration_test.go:1232`), so no token is added.
- `TestIntegration_PartUpdate_MissingPart_RendersOnePage`: `h.PartUpdate(rec, withID(postForm("/part/999999999", url.Values{"part_number": {""}}), 999999999))`. Assert: `rec.Code == 200`; body contains `Part not found`; `strings.Count(body, "</html>") == 1` and `strings.Count(body, "<html") == 1`; body does NOT contain `name="part_number"` (part_edit marker) nor `Part Number is required`. Fails today: `partPageBase` renders the error page, `ok` is discarded, then `part_edit.html` is rendered into the same response (two `</html>`, edit form present).
- `TestIntegration_PartUpdate_InvalidID_RendersOnePage`: build the request with `req := postForm("/part/abc", url.Values{"part_number": {"X"}}); req.SetPathValue("id", "abc")`. Assert: body contains `Error retrieving part:`; one `</html>`; no `name="part_number"`. Fails today: the `Atoi` error enters the line-581 path, `partPageBase` renders the error page, then the edit page is appended.
- `TestAttachRowKind_*` (the three retargeted tests) are red only in the sense that they require the renamed call; they fail to compile before `isImageRow`/`isFileRow` removal is irrelevant — they pass on both. Not counted as red.
- Compile-level red for dead code: none (removals verified by the sweep in section 6 and `go vet`, `go vet -tags integration`).

### 4. Manual-only
- Settings -> Users: click Reset password, enter a password in the prompt, confirm the form posts and the password changes; open the browser console and confirm no `resetPwForm is not defined` error on submit. Cancel the prompt: confirm nothing is submitted and no console error.
- Records list page (sort a column on a page with a table): no console error after the `__trRepaginate` hook removal.
- `/does-not-exist` still shows the shared 404 page.
- CI: push the branch and confirm the `postgres-integration` job (compose-based) and `build-vet-test` pass; manually trigger `postgres-version-check` via `workflow_dispatch` is optional (only the issue body text changed).

## CHANGELOG lines for this group (manager merges)
### Fixed
- Part save errors (missing part / invalid id) render one error page instead of an error page followed by the edit form ([#506](https://github.com/Jolls/arx/issues/506))
- Settings -> Users: Reset password no longer logs a console error on submit ([#506](https://github.com/Jolls/arx/issues/506))
### Removed
- Dead code and leftovers: unused Go helpers/FuncMap entries/model types, the SQL Server `DATABASE_DSN` parse, the two-app `local.pm.json`/`local.tr.json` config migration, `go.work.sum`, the unused records pagination script, `records/not_found.html` and `.header-app-link` ([#506](https://github.com/Jolls/arx/issues/506))
### Changed
- `postgres-integration` CI job now starts `SQL/compose.yml`; stale Azure/rename-history prose removed from `SQL/SCHEMA.md` and SQL comments ([#506](https://github.com/Jolls/arx/issues/506))

## Resolved decisions (owner, 2026-12-14) — these override the Open questions below
1. `.env.example`: line 1 -> `# Shared .env for Arx.`; line 3 -> `# DB password is NOT stored here — enter it in the Settings UI on first run.`; line 5 -> `# Postgres`; line 6 -> `DB_SERVER=yourserver.postgres.database.azure.com`; line 17 `(can also be set per-app in the Settings UI)` -> `(can also be set in the Settings UI)`.
2. Keep `SQL/SCHEMA.md:187` and line 216 unchanged. The section-6 sweep exception for line 187 stands.
3. No further pruning: remove only the fragments listed in 5a.
4. Only the two `ok` checks. Red tests limited to the empty-part-number and invalid-id paths; the missing-id + valid-number 302 characterization test stays as written.
5. Remove `"DB_ENGINE"` and `"TEST_DB_ENGINE"` from the env list in `internal/config/config_test.go:16-17` (no other edits there beyond the `DATABASE_DSN` entry).
6. Update both: `SQL/build_schema.sh:4` -> `# Used by SQL/compose_init.sh (local container and the postgres-integration CI job, #19).`; in `SQL/SCHEMA.md:155` replace `(the CI \`postgres-integration\` job uses it)` with `(\`SQL/compose_init.sh\` uses it for the local container and the CI \`postgres-integration\` job)`.
7. `po_edit.html:88` ranges over `.SupplierContacts`, but a missing map key renders the same as the always-nil value (no options). Drop the `"SupplierContacts": supplierContacts,` key at the two `applyPODefaults` call sites (`pos.go` ~542 and ~1926) only; leave the other three `SupplierContacts` keys in `pos.go` untouched.
8. `git rm go.work.sum` confirmed (no `go.work` in the repo).

## Open questions (all resolved above)
1. `.env.example`: exact replacement for `# SQL Server / Azure SQL` and the example `DB_SERVER=yourserver.database.windows.net` (e.g. `# Postgres` and `yourserver.example.com`)? Also the header lines "Shared .env for all Arx Go apps" / "each app's Settings UI" are two-app wording: in scope?
2. `SQL/SCHEMA.md:187` ("The SQL Server (Azure) DDL and migrations live only at the `archive/release-0.7` tag.") and line 216 ("Both environments live on the same Azure server", accurate for Azure Postgres): keep both?
3. S#5 also says the 36-line `part` and 25-line `purchase_order` table-reference cells are "changelog, not reference". Plan removes only the rename/azure/run-migration fragments listed above; prune further (which sentences)?
4. `PartUpdate` for a missing numeric id with a non-empty part number returns 302 to `/part/<id>/details` (zero-row UPDATE is not an error), not a not-found page. Acceptance criterion says "missing part renders one page": is the red test limited to the empty-part-number / invalid-id paths (as planned), or should the missing-id + valid-number case also render not-found (behavior change beyond the two `ok` checks)?
5. `internal/config/config_test.go:16-17` still clears `DB_ENGINE`/`TEST_DB_ENGINE` (SQL Server leftovers, not in the issue's list): remove?
6. `SQL/build_schema.sh:4` and `SQL/SCHEMA.md:155` say the `postgres-integration` CI job uses `build_schema.sh`; it now does so indirectly via `compose_init.sh`. Update wording or leave?
7. `applyPODefaults` callers pass `"SupplierContacts"` to `pos/po_edit.html`: keep the key as `nil` or drop it (depends on whether the template reads it; decide after reading the template)?
8. `git rm go.work.sum` assumes no local `go.work` is expected by any developer; confirm.
