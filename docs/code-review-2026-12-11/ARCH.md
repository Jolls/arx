# Architecture pass
Summary: Keep `arx_go` as one `package main` for now and split it into files by concern. Most of the simplification comes from a small handler kernel: a `txLogger` done-flag plus `h.inTx`, `pathID`, a `partTab` that parses the id once and returns a pre-filled data map, a `render` that only accepts `map[string]any`, and phases that return errors whose text is the user message. The kernel can be adopted one handler at a time, and it removes most of C2, C3, C7 and the parts half of C4 (about 400 lines) without breaking the 33.6k lines of same-package tests. Splitting into subpackages is blocked by the coupling between handlers in different domains (`partTabPage` is used from 6 files; `recordInventoryTxn`, `createLot` and `recordPOStatusChange` are called across pos, build, inventory and records), so it should wait until the C6 moves have removed that coupling and there is a concrete reason to split. Type unification (C1) should follow one rule: an alias, then a defined-type conversion, then a hand copy only when it can't be avoided. Methods move onto the `internal/<domain>` types and `arx_go/models` eventually goes away. For schema items, prefer expand/contract or SQL-only variants. Each Arx.exe runs per user and is gated by `schema_version`, so a breaking column change makes every user upgrade at the same moment.

## Recommendations (≤10, ranked by leverage)

### R1. Transaction kernel: `txLogger.done` + `h.inTx`
- Problem: C2. There are 15 `committed := false` scaffolds (pos 7, parts 2, sourcing 2, build, inventory, rfq_bom, records_history) and 9 hand-rolled tx sites in records.go. `recordsTx` (records.go:27), `attachmentTx` (attachments.go:545) and `savePartCategories` (categories.go:78) already use a bare `defer tx.Rollback()`, so in debug mode they already log a spurious ROLLBACK after every COMMIT (handlers.go:374). The flag elsewhere only hides the symptom.
- Proposal: make `Rollback` after `Commit` a silent no-op inside `txLogger`. Then add one `inTx` that runs a closure, so the handler still owns statement order and locks (it builds `purchasing.New(tx)` etc. inside the closure). Delete `recordsTx` and `attachmentTx`; call sites write `h.inTx(ctx, func(tx *txLogger) error { svc := records.New(tx); ... })`. Signatures are in the Kernel API section.
- Subsumes: B1#4, B2#7, B3#3, B4#4, the C2 sites in records_history/sourcing/rfq_bom/build/inventory; it makes the C8 splits of POReceive/SaveResults/ResyncRecord mechanical.
- Cost/risk: low. `sql.Tx` isn't used concurrently, so `done` needs no lock. `tx_boundaries_integration_test.go` and `po_state_locks_integration_test.go` cover the semantics. Size S (kernel) + M (rollout). Net about -140 lines.
- Depends on: none (R3's file split first makes the diff cleaner).

### R2. Request kernel: `pathID`, `partTab`, error-returning phases, `render(map)`
- Problem: C3 has about 74 `strconv.Atoi(r.PathValue(..))` sites and ids passed as `string` that get re-parsed (`fetchPartBasic(ctx, id string)` re-runs Atoi; `partTabPage` closures re-parse, parts.go:786, inventory.go:66). C4: 21+ hand-built maps in parts.go alone, and **96** `"TestMode": h.cfg().TestMode` entries that `render()` overwrites anyway (handlers.go:838). `render(…, data any)` silently drops the common keys for a struct, but every current caller passes a map (checked), so the type can simply be tightened. C7: chains of `renderError` early returns. There is also the incidental PartUpdate bug (parts.go:561,581, discarded `ok`).
- Proposal:
  - `render`/`renderRecords` take `data map[string]any`. A struct then becomes a compile error, and no typed-page machinery is needed yet.
  - `pathID(w, r, name) (int, bool)` renders the 404 page on a bad id.
  - `partTab(w, r, detailTab, fetch func(ctx, partID int) error) (map[string]any, models.Part, bool)` parses `{id}` once, runs `fetchPartBasic` and `fetch` in `parallel` (the latency behaviour from #431 is unchanged), applies the not-found/gate/tab-error rendering, and returns the map pre-filled with `Part, ActiveTab:"parts", ActiveDetailTab, NavBackURL, NavBackLabel`. `partForWrite(w, r, detailTab) (models.Part, bool)` replaces `partPageBase`/`requireTab`/`partForMutation`. Both use the int id internally.
  - Error phases: keep `http.HandlerFunc` signatures (57 test files call `h.X(w, r)` directly). Inside, the body becomes `err := h.inTx(...)` or a `func() error` phase, with a single `h.renderError(w, r, err.Error())` at the boundary. This keeps today's convention that the error string is the user message (already true for `pageErr` + `partTabPage`). Add `loadErr(what, err)` for `sql.ErrNoRows`→"X not found". For the JSON endpoints in api.go, add `statusErr{Code,Msg}` and `writeJSONErr`; they also stop returning `[]` on a DB error (B2 incidental).
  - Mechanical: delete the 96 redundant `TestMode` keys and any `CSRFToken` keys in maps that go to `render`/`renderRecords`. `renderPrint`/`renderPopout`/`renderLogin` don't stamp keys, so leave those maps alone.
  - Optional: the `if err := r.ParseForm(); err != nil` blocks in POST handlers can never fail in production (`RequireCsrfOnPost` already parsed the body). Delete them only where the handler reads `FormValue` and never `r.Form`/`r.PostForm`, because tests call handlers without the middleware.
- Subsumes: B1#2, B2#8, B2#14, B4#3 (`formFromPath`/`recordFromPath` become `pathID` + `loadErr`), the C4 parts maps, the C7 shape, and the PartUpdate incidental bug. It also gives a pattern for splitting SettingsSave, SaveFormDef and SaveResults (C8).
- Cost/risk: behaviour drift in error text, e.g. commit errors become "Error saving: …". Some sites that render "Invalid ID" will show the 404 page instead. Both are acceptable. Size M. Net about -300.
- Depends on: R1 (for the tx-phase examples).

### R3. Package-main file organisation (structure option c)
- Problem: C9. handlers.go has 8 concerns, records.go is 2.8k lines with 7 concerns, `buildRouter` is about 350 lines in main.go, service accessors are spread over 8 files, and integration_test.go is 7.5k lines.
- Proposal: pure moves, reviewable with `git diff --color-moved`.
  - handlers.go → `handler.go` (Handler, runtimeState, New, update), `dbwrap.go` (wrappers, txLogger, handlerDB, sqlStats, parallel, the future inTx), `middleware.go` (Require*, CSRF, profile, localhost), `render.go` (render*, templates.go, FuncMaps), `navcontext.go`, `userprefs.go` (themes, timezones).
  - records.go → the 6 files in B4's table.
  - New `services.go` holds every `h.<svc>()` accessor, plus the new `h.users()`.
  - Move `buildRouter` to `routes.go`, keeping **one** route table (handlers.go:692's comment wants the admin gates visible in one place). Add a `g := b.group(withAuth); g.get(p, fn); g.post(p, fn)` helper, about -60 lines.
  - integration_test.go → `harness_integration_test.go` + per-domain files. Use `t.Cleanup` inside `liveHandler` (T#1 plus the ~426 `defer cleanup()` lines).
  - Update `sqlc_converted_lint_test.go`'s `exemptFiles` from `handlers.go` to `dbwrap.go`.
- Subsumes: B6#2, B6#3, B4#13, T#1, the T cleanup finding, B2's api.go note (split api.go by domain into the domain files).
- Cost/risk: merge churn against feature branches, so land it as the first PR and keep it short-lived. Size M. Net about -500 (mostly tests). Sonnet is enough.
- When does structure option (b) become worth it? Two conditions must both hold. (1) For some domain, a grep finds no calls to handler helpers defined in another domain's files; C6/R7 make this true for contacts, suppliers and reports first. (2) There is a concrete driver: #189 central server, a second binary reusing routes, test-compile pain, or a second regular contributor. Then pilot with `contacts` (11 methods, 224 lines) as `arx_go/web/contacts`, over an exported `arx_go/web` kernel. At that point the lint test must switch from `filepath.Glob("*.go")` to `WalkDir`; as written it would silently skip subpackages. Per-domain handler structs inside package main (option a) add indirection with no encapsulation and break `h.X` in 57 test files, so reject that.

### R4. Delete pass-through wrappers and aliases; one accessor file
- Problem: C5. About 17 inventory and about 15 reports one-line `Handler` wrappers, 12+ type aliases, 14 inline `auth.New(handlerDB{h})` sites, and `fetchUnits`/`UnitOption` in handlers.go:1228.
- Proposal: call `h.inventory().X(...)` directly and rename alias uses with `replace_all`. Add `h.users()`; `listUsers` returns `[]auth.Listed` (templates resolve `.ID` etc. on structs). Keep wrappers that add behaviour (e.g. `recordInventoryTxn` stamps `actorName`). Keep `userByID` as the `lookupUser` seam.
- Subsumes: B2#2, B5#4, B1#12, B3#14, B6#10 (accessor part).
- Cost/risk: integration tests call some wrappers (e.g. `h.createLot`), so update them in the same PR. Size S. Net about -150. Sonnet.

### R5. One template set (fold records into core)
- Problem: C4/F2 note and B4#11. `parseTemplates` builds `records:*` without `partials.html` (templates.go:82), with its own FuncMap, so records pages can't use shared partials. `renderRecords` copies `render`'s 10 keys line for line.
- Proposal: only three FuncMap names collide (`formatDate`, `formatDateInput` meaning datetime-local in records, `formatDateTime` on `*time.Time` vs `time.Time`). They are used at 4 call sites in records templates (records_show.html ×3, record_edit.html ×1; records' `formatDate` has 0 uses). Rename the records variants to `formatDateTimePtr`/`formatDateTimeInput` and merge `recordsTemplateFuncs` into `coreTemplateFuncs`. Parse `templates/records/*.html` as `layout:records/<page>` with layout + partials + audit_log; no `define` names collide (checked). `render` derives Title/ExtraScript for `ActiveTab=="records"` (the favicon is already in `pmTabFavicons`). Delete `renderRecords` and `renderPrintRecords` (`print:records/record_print.html` goes in `corePrintPages`).
- Subsumes: B4#11, the F2 records-partials note. It unblocks F2#1's attachment-link partial on record pages.
- Cost/risk: `templates_parse_test.go`/`render_records_test.go` keys change. Size S. Net about -60.
- Depends on: R2 (render signature).

### R6. One type per entity (C1), domain by domain
- Problem: C1. Many entities exist as a dbq row, then an `internal/<domain>` struct, then a `models` struct, with hand copies at each step (`testForm`/`testRecord` records.go:40-59, `modelCategory`/`serviceCategory` categories.go:35-44, B1/B3/B4 tables).
- Proposal (rules):
  1. The entity type lives in `internal/<domain>`. Template-called methods move there too (`ShowBOM`/`TabsForCategory` → parts, `CalcPF`/`Effective*`/`OrderedTestIDs` → records); they are domain rules.
  2. If it is 1:1 with a dbq row and needs no methods, use an alias (`type X = dbq.Row`, as records already does). Slices return with no copy.
  3. If it needs methods, use a defined type over the row (`type Part dbq.GetPartBasicRow`). A defined type can carry methods, and `Part(r)` is a free conversion from any row with identical field names and types (tags are ignored). Make sibling queries produce identical rows with per-query `AS` aliases. Use sqlc.yaml `rename:` only for a globally consistent column→field name, since it applies to every query.
  4. Use a generic `mapRows[S, D any](rs []S, f func(S) D) []D` (put it in `internal/db`; never put hand-written files in generated `internal/dbq`) only where rule 2 can't apply.
  5. Hand copies only for genuinely different shapes (computed or nested view types). Those view types live next to the handler that builds them.
  6. `arx_go/models` shrinks with each domain and is deleted at the end.
- Order: (a) reports + inventory (mechanical aliases/`mapRows`, establishes the pattern); (b) purchasing (`models.PurchaseOrder`/`Supplier`, B3#1/#2/#7); (c) parts (`models.Part`/Category plus the BOM cost engine B1#3; touches every part tab after R2); (d) records (merge `TestRecord`→`records.Record` etc. plus the step engine B4#5; about 10 templates rename fields such as `SerialNumberPN`→`SubjectPartNumber`).
- Subsumes: B1#1, B3#1, B3#2, B3#7, B3#13, B4#5, B4#7, B4#8, B2#10, B5#3, the S note on per-query row types.
- Cost/risk: template field renames fail only at render time, so each domain PR must extend `templates_parse_test.go` execution coverage for its pages. Size L total (4 PRs). Net about -600.
- Depends on: R2 (parts), R5 (records).

### R7. Domain moves that pay for themselves (C6)
- Problem: C6/C10. These are worth moving because they remove duplication or entanglement:
  - **`internal/docfiles`**: the about 300 lines of filesystem logic (path guards like `docControlTarget`, dir listing, upload, hash). It is HTTP-free, and the root becomes a parameter, so the Local/Supplier twins (B2#1, -90), PO-vs-supplier folders (B3#11) and the 5× `splatParts` loop collapse into one root-parameterised flow. It is also the single place to make the path code Linux-clean (Cross-Platform).
  - **PO lifecycle**: `purchasing.Service.ChangeStatus(ctx, poNum, target, actor)` does lock, rule check, event, update and approval reset over the tx-bound service, so POStatusTransition and POReceive share one rule site (B3#4). RFQConvert's base-number check moves inside the lock (B3#8, fixes the incidental bug).
  - **`internal/digikey`** (B1#6): the HTTP client and token cache get isolated, and httptest works without `Handler`.
  - Rule refinement: a service method may sequence statements and take row locks **within one domain** on a tx it was handed. Sequences that span domains (receive = purchasing + inventory + lots; build) stay in the handler closure.
- These just move lines (and pure code in package main is already unit-testable): the BOM cost engine (B1#3), the step engine (B4#5), the backup export (B5#6), unit minting (B4#2) and `performBuild` (B2#6). Do them only inside the matching R6 domain PR, where the types move anyway.
- Subsumes: B2#1, B2#19, B3#4, B3#8, B3#11, B1#6, C10.
- Cost/risk: docfiles is security-relevant (traversal guards), so its tests must move with it and the code needs an Opus review. Size M each. Net about -200.
- Depends on: R1. The PO lifecycle move depends on R6(b).

### R8. Frontend JS convention (C11)
- Problem: about 1,000 lines of inline JS in 24 templates plus 270 lines in settings.html. Typeahead ×4, clipboard ×6, tree ×3, `escHtml` ×4. The incidental bug: `resetPwForm` (settings.html:645) is undefined.
- Proposal: one file per **feature**, not per page: `static/shared/<feature>.js` that auto-binds on a `data-<feature>` attribute (e.g. `<input data-typeahead="/api/parts/search" data-typeahead-target="#part_id">`). Scalars go to the page via `data-*` on the root element. Structured data goes in `<script type="application/json" id="page-data">` (html/template escapes it), parsed once. No inline `on*=` handlers. The layout loads `shared/*.js`, and per-tab scripts go through `ExtraScript`. Delete the dead records/app.js pagination IIFE. Inline styles: convert the recurring patterns to Bootstrap utilities as files are touched, not in a sweep.
- Subsumes: F1#2, F1#5, F1#15, F2#2, F2#3, F2#6, the 6 clipboard copies, `escHtml`×4, the resetPwForm bug.
- Cost/risk: UI regressions are only caught manually, so do one feature per PR. Size M. Net about -500. Sonnet.
- Depends on: R5 for record pages. Otherwise it is independent and can run in parallel with everything else.

### R9. Collapse GET round trips
- Problem: latency principle #290.
  - `settingsData` makes about 6 serial reads (settings.go:155-190).
  - `PartBOM` makes a serial `partPrimaryAttachment` call (parts.go:776).
  - `PartTransactions` makes a serial `activeLotsForPart` call after `partTabPage` (inventory.go:88).
  - Startup and the connection-save reload are 4 serial loaders (main.go:67-70, settings.go:640-643).
- Proposal:
  - Put every `settingsData` read into a single `parallel(...)` group.
  - Fold the primary attachment into `GetPartBasic` with a PK `LEFT JOIN` that keeps `GetPartAttachment`'s `part_id`/active match.
  - Move the lots read into the `partTab` fetch closure, unconditionally. It is an empty result for parts that aren't lot-tracked and costs no extra wait.
  - Add `h.reloadDBState(ctx)` running the 4 loaders through `parallel`.
- Subsumes: B5#8, B1#11, B6#12, plus the new PartTransactions item.
- Cost/risk: low. Size S. Net about -20. The gain is about 400 ms on Settings, 80 ms on BOM and lot-tracked Transactions, and about 240 ms at startup.
- Depends on: R2 (partTab).

### R10. Schema simplifications via expand/contract or SQL-only variants
- Problem: C12.
- Proposal:
  - S#4: delete the dead orphan-check queries. No schema change.
  - B3#16: derive `is_active` in the `CreatePO`/`SetPOStatus` SQL. No migration, and no generated column.
  - S#3: `sqlc.narg` query consolidation.
  - S#1 in two phases. Phase A: add any missing FK indexes (non-breaking) and switch the 6 reads to correlated counts or `NOT EXISTS`, keeping the columns and triggers. Phase B, bundled with the next unavoidable `schema_version` bump: drop the 4 columns, 4 functions and 12 triggers.
  - S#2: per table, `UPDATE … SET col='' WHERE col IS NULL; ALTER COLUMN SET NOT NULL` only for columns that no current **or last-released** binary writes NULL to. Strip the COALESCEs in a follow-up PR. sqlc's Go types don't change, because COALESCE already yields `string`.
- Subsumes: S#1, S#2, S#3, S#4, B2#9, B3#16, S#7 (views; low value, optional), B4#9.
- Cost/risk: migrations on live ArxProd. The non-breaking steps don't force a lockstep exe upgrade. Size M each. Net about -600 SQL/Go.
- Depends on: none. Use Sonnet 5.5 high per CLAUDE.md for migration PRs.

## Kernel API (exact signatures + 3–6 line usage example)
```go
// dbwrap.go — transactions
type txLogger struct {
	*sql.Tx
	logFn func(string, ...any)
	done  bool // set by Commit/Rollback; a later Rollback is a silent no-op (no log, nil)
}
func (t *txLogger) Commit() error   // t.done = true; log COMMIT; t.Tx.Commit()
func (t *txLogger) Rollback() error // if t.done { return nil }; t.done = true; log ROLLBACK; t.Tx.Rollback()

// inTx begins a tx, runs fn, commits on nil, and rolls back otherwise. fn builds its services over tx,
// so statement order and locks stay in the handler. Never call it inside parallel().
func (h *Handler) inTx(ctx context.Context, fn func(tx *txLogger) error) error
//   body: tx, err := h.beginTx(ctx); if err != nil { return pageErr("Error starting transaction", err) }
//         defer tx.Rollback(); if err := fn(tx); err != nil { return err }; return pageErr("Error saving", tx.Commit())

// errors.go — the error string is the user-facing message (existing convention of pageErr + renderError)
func pageErr(prefix string, err error) error // existing (handlers.go:315): nil-preserving "prefix: err"
func loadErr(what string, err error) error  // sql.ErrNoRows → "<what> not found"; else pageErr("Error loading "+what, err)
type statusErr struct{ Code int; Msg string } // JSON/plain endpoints only
func (e statusErr) Error() string
func writeJSONErr(w http.ResponseWriter, err error) // statusErr → {Code,{"error":Msg}}; else log + 500 generic (no driver text, #110)

// request.go
func (h *Handler) pathID(w http.ResponseWriter, r *http.Request, name string) (int, bool) // bad/≤0 id → h.NotFound

// render.go
func (h *Handler) render(w http.ResponseWriter, r *http.Request, page string, data map[string]any) // was data any

// parts_page.go — replaces partPageBase / partTabPage / partTabGate / partForMutation / requireTab
func (h *Handler) partTab(w http.ResponseWriter, r *http.Request, detailTab string,
	fetch func(ctx context.Context, partID int) error) (data map[string]any, p models.Part, ok bool)
func (h *Handler) partForWrite(w http.ResponseWriter, r *http.Request, detailTab string) (models.Part, bool)
func (h *Handler) fetchPartBasic(ctx context.Context, id int) (models.Part, error) // was id string

// services.go
func (h *Handler) users() *auth.Service // joins parts(), purchasing(), records(), inventory(), reports(), attachments()…
```
Usage:
```go
func (h *Handler) PartWhereUsed(w http.ResponseWriter, r *http.Request) {
	var used []parts.WhereUsed
	data, _, ok := h.partTab(w, r, "where-used", func(ctx context.Context, pid int) (err error) {
		used, err = h.parts().ListWhereUsed(ctx, pid)
		return pageErr("Error retrieving where-used", err)
	})
	if !ok { return }
	data["WhereUsedItems"] = whereUsedItems(used)
	h.render(w, r, "parts/part_where_used.html", data)
}

func (h *Handler) POStatusTransition(w http.ResponseWriter, r *http.Request) {
	num, target := r.PathValue("id"), fv(r, "target")
	err := h.inTx(r.Context(), func(tx *txLogger) error {
		st, err := purchasing.New(tx).LockPOState(r.Context(), num)
		if err != nil { return loadErr("Purchase order", err) }
		if !poCanTransition(st.Status, target) { return fmt.Errorf("Cannot change status from %q to %q.", st.Status, target) }
		return pageErr("Error updating PO status", h.recordPOStatusChange(r, tx, st.ID, st.Status, target))
	})
	if err != nil { h.renderError(w, r, err.Error()); return }
	http.Redirect(w, r, "/po/"+num, http.StatusFound)
}
```
This replaces: `recordsTx`, `attachmentTx` and all 15 `committed` scaffolds (by `inTx`); `partTabPage`, `partPageBase`, `partTabGate`, `partForMutation` and `requireTab` (by `partTab`/`partForWrite`); `formFromPath`/`recordFromPath` preambles (by `pathID` + `loadErr`); `renderRecords`/`renderPrintRecords` (by R5's unified `render`). Typed page data is deliberately not part of the kernel (see R2 and the Templates answer below).

**Templates (Q5):**
- Unify the records set now (R5): it's cheap and the collisions are known.
- Typed page data: not now. Tighten `render` to `map[string]any` and use `partTab`-style base maps; that removes the silent-drop hazard and the duplication. html/template still checks fields only at run time, so structs buy little over maps for the cost of about 191 sites. Revisit only for pages with complex data, when they are touched.
- Inline JS needs the R8 convention (data-* attributes, a JSON page-data block, one file per feature) before any extraction starts. Otherwise 24 ad-hoc files will replace 24 inline blocks.

## Verdicts on flagged items 1–6
1. **Auth.**
   - **#9 `toggleUser` factory: safe with conditions.**
     - Keep the four exported method names as one-line wrappers. `auth_settings_integration_test.go:248-284` and `integration_test.go:2811ff` call them directly, and the route table keeps listing 4 routes behind `withAdmin`.
     - Signature: `toggleUser(w, r, flip func(*auth.Service, context.Context, int) error, selfGuardMsg string)`. An empty `selfGuardMsg` means no guard; the approve toggles have none today, so keep it that way.
     - `invalidateUserCache(id)` must run after a successful flip. These are POST requests, so `withUser` takes the synchronous lookup path, and the latency split is untouched.
     - Net about -25 (not -35).
   - **#10 `h.users()` + bcrypt into `auth.Service`: safe with conditions.**
     - `Authenticate(ctx, username, password) (*User, error)` must return `(nil, nil)` for an unknown user or a wrong password, and `err` only for DB failures. LoginPost still sends DB errors to `serverError` and counts only bad credentials in `noteLoginFail`.
     - The hash must never enter `auth.User`, which is cached in `userCache` and stamped into every page as `CurrentUser`.
     - Login throttling stays in the handler.
     - `userByID` stays as the default `h.lookupUser` seam. Don't route `cachedUserByID` through the accessor.
     - bcrypt (x/crypto) is pure Go, so it is fine for Linux.
   - **#16: agree (safe).** The 4 policies differ in security-relevant ways: `RequireAuth` redirects on a schema mismatch, `OnceConnected` doesn't, and `AllowSignedOut` lets signed-out callers through. Collapse only `RequireAdmin`/`RequireAdminJSON` into `requireAdmin(deny http.HandlerFunc)`.
2. **B6#13 (`withNotFound`/`responseProbe`): keep it.** It returns correct HTTP 405s, is isolated and pinned by a test (#319). About -45 lines doesn't justify changing behaviour.
3. **S#1: safe with conditions, as expand/contract (R10).**
   - The correlated counts add no round trips and are index lookups per row. That is fine at shop scale once `po_line(part_id)`, `part_attachment(part_id)`, `supplier_part(supplier_id)` and `purchase_order(supplier_id)` are indexed. Check with `EXPLAIN ANALYZE` on ArxDev.
   - The real cost is operational. Dropping columns is a breaking `schema_version` bump that forces every per-user exe to upgrade at once. So switch the reads first and drop later, in a release that bumps anyway.
   - If phase B is never wanted, the 4-row-level-trigger variant is the non-breaking fallback (about -120).
4. **S#2: safe with conditions; low priority.**
   - Work per table, inside the runner's single transaction: backfill, then `SET NOT NULL`. The tables are small, so the ACCESS EXCLUSIVE lock is brief.
   - Convert a column only if no write path in the current **and** last-released binary sends NULL (check sqlc param types for `*string`/`sql.NullString` and `nullText` callers) and no trigger or history copy writes NULL into it.
   - Readers don't break. The gain is SQL noise only, so it doesn't block anything else.
5. **B4#6: take only the safe variant**, and only when mathexpr moves to `internal/records` (R6(d)). The `go/parser` variant changes the accepted grammar (`08`, `.5`, `1_0`, newlines). Stored form formulas are live ArxProd data that a resync re-evaluates. Either variant needs a parity test over every formula in the seed's `form_row` specs, in addition to `mathexpr_test.go`.
6. **F1#14: a product call.** Architecturally, URL-only (written with `history.replaceState`) is simpler, survives back/forward and can be bookmarked. The only UX it loses is filters persisting when the user re-enters a list from the main tab rather than with Back. Let the owner decide on that point alone.

## Disputed / amended Phase-1 findings
| Finding | Verdict | Reason |
|---|---|---|
| B1#4, B2#7 (bare `defer tx.Rollback()`) | Amend | Correct only after `txLogger.done` (R1). Without it, debug mode logs a spurious ROLLBACK after each COMMIT. |
| B4#4 ("committed flag redundant"; `recordsTx(tx, svc)` signature) | Amend | It is redundant for SQL but not for the debug log. Use generic `h.inTx` and delete `recordsTx` instead of widening it. |
| DIGEST C2 ("probably why the flag exists") | Amend | `recordsTx`, `attachmentTx` and `savePartCategories` already bare-defer, so the log noise exists today. R1 fixes it everywhere. |
| S#1 | Amend | Use expand/contract. A one-step column drop forces a lockstep upgrade of every per-user exe. |
| S#2 | Amend / deprioritise | Writers in the last-released binary are the risk. The gain is SQL noise only. |
| B3#16 (generated `is_active`) | Reject generated column; accept SQL derivation | Converting to a generated column means drop + re-add on a live table, and inserts that pass `is_active` (every deployed exe) would error. Deriving it in the `CreatePO`/`SetPOStatus` SQL gets the -40 lines with no migration. |
| B1#11 | Agree | One PK LEFT JOIN on a query that already carries a subquery. It removes a serial GET round trip. Keep the part_id/active match. |
| B5#8 | Agree | Every branch is read-only, outside any tx, and writes its own variable, which fits `parallel`'s contract. Use one group. |
| B6#12 | Agree (verified safe) | The loaders write disjoint `runtimeState` fields. `update` copies under `stateMu`, so concurrent updates serialize and none is lost. Each one swallows its own error. Small gain: about 3 RTT on startup or connection save. |
| B6#13 | Reject | See verdict 2. |
| B4#6 (go/parser variant) | Reject | It changes the grammar for stored live formulas. Use the safe variant. |
| B3#7 (sqlc `rename:`) | Amend | Prefer per-query `AS` aliases. `rename:` is global across all queries. |
| B1#3, B4#5, B5#6, B2#6 (pure-logic moves) | Amend | They only move lines, since pure code in package main is already unit-testable. Bundle each with its R6 domain PR. |
| B2#19 ("also deletes backfill hash copy") | Amend | It conflicts with C13 deleting the cmd. docfiles is justified anyway by the twin collapse (C10) and Linux path hygiene. |
| C13 backfill cmd deletion | Condition | The owner must confirm on ArxProd that no `hash IS NULL` rows exist. Claude must not query ArxProd. |
| B6#2 (router) | Amend | Use the group helper, but keep one route table file. Per-domain route functions would scatter the admin-gate audit trail (#120). |
| C4 typed page data (~191 sites) | Defer | `render(map)` + `partTab` base maps get most of the value. html/template doesn't type-check fields at compile time. |
| B6#9 sketch (factory replaces methods) | Amend | Keep the method names as wrappers, because tests call them. |

## PR slate
Ordered. ∥ = can run in parallel with the other ∥ items in the same step.
1. **Dead code + verified bug fixes**: C13 (except the backfill cmd), S#4, records pagination IIFE, `records/not_found.html`, unused funcs, the `resetPwForm` bug, the PartUpdate `ok` bug. S, Sonnet. ∥ with 2 only if no file overlaps (it is otherwise first).
2. **File split (R3 minus tests)**: handlers.go/records.go/api.go splits, `routes.go` + group helper, `services.go`, lint `exemptFiles` update. Prereq: none. M, Sonnet. Merge fast, because everything below rebases on it.
3. **Tx kernel (R1)**: `txLogger.done` + `inTx`, convert all 24 sites, delete `recordsTx`/`attachmentTx`. Prereq: 2. S–M, Opus for the kernel commit (DB layer), Sonnet for the rollout in the same PR.
4. **Request kernel (R2)**: `render(map)`, `pathID`, `loadErr`, `partTab`/`partForWrite`, int ids, delete redundant `TestMode`/`CSRFToken` keys, `statusErr` for api.go. Prereq: 3. M, Sonnet (pattern-following once the signatures above are fixed).
5. ∥ **Template set unification (R5)**. Prereq: 4. S, Sonnet.
5. ∥ **Wrappers/aliases + `h.users()` (R4)** + auth items #9/#16. Prereq: 4. S, Sonnet. The **bcrypt move (#10)** is a separate small PR, Opus (auth).
5. ∥ **GET round-trip collapses (R9)**. Prereq: 4. S, Sonnet.
5. ∥ **Test harness (rest of R3)**: integration_test split, `t.Cleanup` in `liveHandler`, shared part-seeding helper, table-driving the dupl pairs (T lane). Prereq: 2. M, Sonnet.
6. ∥ **Frontend convention + typeahead** (R8 first feature), then clipboard, tree, pagination footer, settings.html JS, one PR each. Prereq: 5 (records templates). M each, Sonnet.
6. ∥ **Types (a)**: reports + inventory aliases/`mapRows`. Prereq: 4. M, Sonnet.
6. ∥ **docfiles + Local/Supplier/PO twin collapse (R7)**. Prereq: 3. M, Opus (path-traversal guards).
6. ∥ **Schema (R10) non-breaking**: B3#16 SQL derivation, S#3 narg consolidation, S#1 phase A (indexes + reads). Prereq: none. M, Sonnet 5.5 high.
7. **Types (b)**: purchasing, then the **PO lifecycle + RFQConvert move (R7)**. Prereq: 6(a). M + M, Opus (multi-package internal/+arx_go).
8. **Types (c)**: parts + BOM cost engine + DigiKey into `internal/digikey`. Prereq: 4, 7. L, Opus.
9. **Types (d)**: records + step engine (mathexpr safe variant with the seed-formula parity test) + SaveResults/SaveFormDef/ResyncRecord phase splits (C8). Prereq: 5, 8. L, Opus.
10. ∥ **SettingsSave phase split (C8/B5)**. Prereq: 3, 4. M, Sonnet. ∥ with 7–9.
11. **Schema S#2 per table**, then S#1 phase B only alongside the next unavoidable `schema_version` bump. Prereq: an owner check of last-released writers. M each, Sonnet 5.5 high.
