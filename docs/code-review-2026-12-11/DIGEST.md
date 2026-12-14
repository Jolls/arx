# Phase 1 digest: 10 lanes, 157 findings

The coordinator's merge of the lane files in this folder (`B1.md` … `T.md`), written as input
for the architecture pass (`ARCH.md`). Cluster ids C1–C13 are defined here. Corrections made after
this digest are in the main report, [../code-review-2026-12-11.md](../code-review-2026-12-11.md).

## Lane verdicts (one line each)
- **B1 Parts** (15): parts.go mixes handlers, a pure BOM cost engine (~330 lines) and form plumbing. Part types are triplicated (dbq / `parts.X` / `models.X`). 11 tab handlers share a skeleton by hand.
- **B2 Inventory/attachments/api** (20): repetition, not complexity. Local/Supplier file-handler twins (6 handlers), byte/reader twins, ~17 one-line Handler wrappers + 6 type aliases over `internal/inventory`. ~300 lines of HTTP-free filesystem logic in package main.
- **B3 Purchasing** (17): the PO lifecycle is already table-driven and the locks are correct. `models.PurchaseOrder`/`Supplier` duplicate `purchasing.*`; ~20 service methods only copy dbq rows into same-shaped structs; 7× tx scaffold in pos.go; lifecycle rules + RFQConvert sit in handlers.
- **B4 Records** (13): `records.go` 2.8k lines / 7 concerns. `SaveFormDef` (gocognit 95), `SaveResults` (125), `ResyncRecord` (49). A load-or-404 preamble 14×. stepexpr.go is a regex resolver, not a parser (it can't share with mathexpr). ~1.1k lines of pure step engine live in package main/models.
- **B5 Reports/settings** (16): 9 identical dashboard-card handlers; `SettingsSave` 240 lines (gocognit 61); 12 copy loops in internal/reports; ~15 pass-through wrappers + 6 aliases; settings GET does ~6 serial DB reads.
- **B6 Platform** (19): runtimeState, user cache and middleware ordering are good. Leftovers: backfill cmd, `migrateLegacy`, SQL-Server `DATABASE_DSN`, `go.work.sum`, CI re-implementing compose. `buildRouter` is ~270 verbose lines; handlers.go has 8 concerns; 3 layers of logging DB wrappers.
- **S Schema/SQL** (10): runner and sqlc config are fine. 4 display-only count columns cost 12 triggers (~190 lines plpgsql); nullable `DEFAULT ''` columns cause ~350 `COALESCE`s; repeated query variants that `sqlc.narg` collapses; SCHEMA.md has stale Azure/rename prose.
- **F1 Shared frontend** (17): settings.html (1.1k lines, 159 inline styles, 270 lines of inline JS); shared/app.js 1.6k lines / 8 features; 3 copies of the expand/collapse tree; 6 copies of copy-to-clipboard; dead pagination engine in records/app.js.
- **F2 Domain templates** (15): attachment-link ladder pasted 7×; ~1,000 lines of inline `<script>` in 24 templates incl. 4 typeahead copies; pagination footer pasted 15×; 443 inline styles (215 fixed px widths).
- **T Tests** (15): integration_test.go 7.5k lines mixes harness + 137 tests; part seeding re-implemented ~25×; ~426 `defer cleanup()` lines that `t.Cleanup` inside `liveHandler` would remove; dupl pairs to table-drive.

## Cross-lane clusters (raw material for your recommendations)

**C1. Type triplication: dbq row → `internal/<domain>` struct → `arx_go/models` struct, with hand copies.**
B1#1 (-140), B3#1 (-90), B3#2 (-45), B3#7 (-120: sqlc `rename:` so `T(r)` conversions compile), B3#13, B4#5/#7/#8, B2#10 and B5#3 (`out[i]=f(r)` loop in every service → generic `mapRows`), S note (one row type per query is why the loops exist).
The `models` types survive mainly because templates call methods on them (`ShowBOM`, `TabsForCategory`, `OrderedTestIDs`, `CalcPF`, `Effective*`...). B4 says `records.Record` already nearly twins `models.TestRecord`; merging renames ~10 template fields.

**C2. Transaction scaffold.** `committed := false; defer func(){ if !committed { tx.Rollback() } }()` at 15 sites (pos 7, parts 2, sourcing 2, build, inventory, rfq_bom, records_history), plus 9 hand-rolled tx sites in records.go. Local helpers already exist: `recordsTx` (records.go:27) and `attachmentTx`.
**Verified by coordinator:** `txLogger.Rollback()` always calls `logFn("ROLLBACK")` (handlers.go:374). A bare `defer tx.Rollback()` (B1#4/B2#7's proposal) would log a spurious ROLLBACK after every commit in debug mode, which is probably why the flag exists. The fix needs either a done-flag inside `txLogger` (Rollback after Commit = silent no-op) or a single `h.inTx(ctx, func(tx) error)` (B3#3, B4#4).

**C3. Path id parsing + load-or-404.** About 70 `strconv.Atoi(r.PathValue(...))` + 404 sites; ids travel as `string` through helpers that re-`Atoi` (39 sites in B1's lane). `partTabPage` closures each re-parse (B1#2, B2#8, B2#14). `formFromPath`/`recordFromPath` preambles 14× (B4#3). Proposed: `pathID(w, r, name) (int, bool)` plus per-aggregate `xFromPath` helpers.

**C4. Page rendering / common keys.** Every detail handler hand-builds `ActiveTab`, `ActiveDetailTab`, `NavBackURL`, `NavBackLabel`, `TestMode`, `CSRFToken` (21 maps in parts.go alone). `render()` stamps 11 keys only when `data` is `map[string]any`, so a struct silently loses `CurrentUser`/CSRF/nav (B6 note). `renderRecords` copies `render()`'s 10 keys (B4#11). `map[string]any` at ~191 sites. `parseTemplates` builds a separate records template set without `partials.html`, so records pages can't use shared partials (F2 note). Part tabs are driven by 7 `Show*` flags; a Go-built `[]DetailTab` was suggested (F2 note).

**C5. Thin Handler wrappers + type aliases over services.** B2#2 (~17 wrappers + 6 aliases, inventory), B5#4 (~15 + 6 aliases, reports), B1#12, B3#14. Auth is the only domain with no `h.<svc>()` accessor (14 inline `auth.New(handlerDB{h})`, B6#10). Service accessors are spread across 8 files.

**C6. Domain logic in handlers that belongs in `internal/<domain>`.** BOM cost/rollup/build-cost/paste classification (B1#3, ~330 lines); DigiKey import (B1#6); `performBuild` (B2#6); PO lifecycle `ChangeStatus` + `RFQConvert` (B3#4, #8); unit-minting rules (B4#2); step engine stepexpr/mathexpr/pass-fail/timeline/yield/diff (B4#5, ~1.1k lines); backup export (B5#6); filesystem primitives → `internal/docfiles` (B2#19; also deletes the backfill cmd's hand-kept hash copy). Constraint: a handler that owns a tx keeps statement order/locks; services are built over the tx.

**C7. Error-handling shape.** Handlers are long chains of `if err != nil { serverError/renderError(...); return }` (SaveResults has 25+ of them). Proposed: error-returning phases with one `h.fail(w, err)` / `statusErr{Code,Msg}` at the boundary (B4#4, B2#5 `httpErr`, B3#3).

**C8. Oversized functions** (gocognit): SaveResults 125, SaveFormDef 95, SettingsSave 61, ResyncRecord 49, scanNamedParams 42, POReceive 39, config.Load 39, lintStep 39, PartDetail 37. Each lane gave a local fix; most fall out of C2/C3/C7.

**C9. File organisation.** handlers.go (8 concerns → handler/dbwrap/middleware/render/navcontext/templatefuncs/userprefs, B6#3); records.go (7 concerns → 6 files, B4#13); api.go grouped by request type, not domain (B2 note); `buildRouter` ~270 lines in main.go with a `group{mw}.get/post` helper (B6#2); integration_test.go 7.5k → harness file + per-domain files (T#1); shared/app.js → per-feature files (F1#15).

**C10. Twin flows by root/owner.** Local vs Supplier file serving/dir/upload (B2#1, -90; mirrored in tests T#6/#7); part vs company attachment flows (B2 note, F2#8); PO folder vs supplier folder (B3#11); `splatParts` loop 5×.

**C11. Frontend extraction.** ~1,000 lines of inline JS in 24 templates + 270 in settings.html (F1#2, F2#2); typeahead ×4 (F2#3, -250); tree ×3 (F1#5); attachment-link ladder ×7 → Go `attachLink` func + partial (F2#1); 650 inline styles (mostly a handful of patterns + px widths); pagination footer ×15 (F2#6); `escHtml` redefined 4×.

**C12. Schema-level simplifications (need migration + DDL + seed + SCHEMA.md).** Nullable `DEFAULT ''`/bool columns → NOT NULL to drop ~350 COALESCEs (S#2, domain by domain); drop the count columns + 12 triggers and use correlated counts (S#1; lower-risk variant: 1 row-level trigger per table); `is_active` as a generated column (B3#16); views for repeated subqueries (S#7). Non-schema: sqlc nullable bool/timestamp pointer overrides (B4#9); `sqlc.narg` query consolidation (S#3, B2#9); dead orphan-check queries for FK-enforced columns (S#4).
Context: ArxProd went live 2026-10-01 with real users, so schema changes are migrations on live data.

**C13. Leftovers / dead code.** backfill_attachment_hash cmd (-169; owner must confirm no `hash IS NULL` rows on ArxProd), `migrateLegacy` (-250 with tests), `DATABASE_DSN` SQL-Server parse, `go.work.sum`, `.env.example` SQL Server wording, SCHEMA.md stale prose (S#5), records/app.js pagination IIFE (verified dead), `records/not_found.html` (verified unrendered), `isImageRow`/`isFileRow`, `PartHasLot`/`PartHasBuild`, `rowLineTotal`, trmodels dead types, unused template funcs (`fmtFloat`, custom `not`).

## Items flagged for your verification or judgement
1. **Auth `[opus-verify]` (B6)**:
   - #9: collapse 4 user-toggle handlers into a `toggleUser(flip, selfGuardMsg)` factory.
   - #10: add an `h.users()` accessor and move bcrypt into `auth.Service`.
   - #16: B6 recommends NOT collapsing the Require*/Allow* middleware (4 real policies); only `RequireAdmin` vs `RequireAdminJSON` → `requireAdmin(deny)`.
   Constraint: CLAUDE.md's latency principle (stale-while-revalidate user cache on GET/HEAD only; writes look the user up synchronously).
2. **B6#13**: delete `withNotFound`/`responseProbe` by registering the catch-all `"/"`. This trades 405→404 for wrong-method requests; a test pins today's behaviour (#319). Owner's call.
3. **S#1**: replacing trigger-maintained counts with correlated subqueries adds no round trips but makes list queries heavier (list pages load all rows; DB ~80 ms RTT away).
4. **S#2**: NOT NULL conversion across many columns on live prod data.
5. **B4#6**: the `go/parser` variant of mathexpr has grammar-parity traps (`08`, `.5`, `1_0`); B4 offers a safe variant.
6. **F1#14**: drop the sessionStorage filter persistence in favour of URL-only (a product call).

## Incidental bugs reported (coordinator-verified ones marked ✔)
- ✔ `settings.html:645` `onsubmit="return resetPwForm(this)"`: `resetPwForm` is defined nowhere (ReferenceError on every password-reset submit).
- ✔ `parts.go:561,581` (`PartUpdate` error paths) discard `partPageBase`'s `ok`; if the part is missing or the tab is gated, an error page is rendered and then `part_edit` is rendered onto the same writer.
- Image hover previews never load on mfg_parts and part_sourcing (no script wires `.img-hover-wrap` there) (F1).
- JSON search endpoints in api.go swallow DB errors and return `[]` (B2).
- `config.Load` ignores `LoadLocal`/`LoadSecrets` errors; a corrupt local.json silently drops all overrides (B6).
- `SaveFormDef` inserts new steps in map order (B4). `RFQConvert` base-number check runs outside the lock (B3; the unique constraint catches it, but the user sees a raw error). `PartsNextNumber` returns 200 with `{"error"}` (B1). `handleDirUpload` leaves a partial file on copy failure (B2). Mojibake in comments of records.go/named_query.go.
