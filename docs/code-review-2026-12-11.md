# Code review — 2026-12-11

A code-level review of the whole repo for **simplification, modularity and idiomatic code**. It follows
the structural [architecture review of 2026-09-24](architecture-review-2026-09-24.md), and doesn't
reopen anything on that review's "Deliberately left alone" list. It is not a bug hunt, but the bugs
noticed along the way are listed below.

**Scope.** All production Go in `arx_go/` and `internal/` (about 28k lines, excluding the generated
`internal/dbq`), the `internal/*/*.sql` queries, the `SQL/` DDL and triggers, the templates
(11k lines), `static/` JS and CSS (3.7k lines), and the test-code structure (35k lines, sampled).

**Method.**
1. Machine pass: `golangci-lint` (unused, unparam, dupl, gocognit, nestif, gocritic, perfsprint,
   staticcheck) and `go fix -diff` (the Go 1.27 modernizers). This found 135 production lint
   findings, modernizer suggestions in 20 files, and 24 test-duplication pairs.
2. Ten lane reviews (Sonnet), each covering one vertical slice, for **157 findings**.
3. One architecture pass (Opus) over the merged results. It produced 10 recommendations, one
   proposed shared API and 18 amendments to lane findings.
4. Coordinator verification: every high-leverage claim was checked against the code. One false
   positive was removed: B2#16. `PartHasLot` and `PartHasBuild` are used as method values in
   `records.go:1570`.

The per-lane tables, with sketches, are in [code-review-2026-12-11/](code-review-2026-12-11/). The
finding ids below (e.g. `B3#7`) refer to them. Line numbers are as of `main` at 731f308.
The status of each finding after the #505 epic is in [LEDGER.md](code-review-2026-12-11/LEDGER.md).

## Status of the 2026-09-24 review

| Item | Status |
|---|---|
| 1 Central server | Deferred (#189) |
| 2 Postgres cutover, 4 sqlc data layer, 6 timestamptz, 8 reference-data tables, 10 single module, 11 runtime snapshot | Done |
| 3 Migrations as schema | Runner done (#91); the app deliberately doesn't apply migrations itself |
| 5 One tx per business operation | Done for the write paths; the tx *scaffolding* is now the cost (R1) |
| 7 Decimal | Done (`shopspring/decimal`) |
| 9 Audit/versioning design | Planned for v0.9 (#25) |
| 12 Parse templates once / typed page data | Parse-once done; typed page data **deferred** (see R2) |

## Summary

The codebase is healthy. The data layer, the locks and the lifecycle tables are sound, and most files
are well commented. The cost is **repetition, not complexity**:
- the same transaction scaffold 24 times;
- the same path-id parse about 74 times;
- hand-built page maps with 96 redundant keys;
- three struct layers per entity, with hand copies between them;
- twin handlers per storage root;
- about 1,300 lines of inline JS.

The biggest lever is a **small shared handler API** (R1 and R2) that can be adopted one handler at a time. Keep `arx_go` as one
`package main` for now (R3).

| # | Change | Size | Est. net Δ lines |
|---|---|---|---|
| R1 | Transaction helper: `txLogger` rollback no-op after commit + `h.inTx` | S+M | -140 |
| R2 | Request helpers: `pathID`, `partTab`, error-returning phases, `render(map)` | M | -300 |
| R3 | Split package-main files by concern; one route table with group helper; test harness split | M | -500 (mostly tests) |
| R4 | Delete pass-through wrappers and type aliases; one service-accessor file | S | -150 |
| R5 | One template set (fold the records set into the core set) | S | -60 |
| R6 | One type per entity, domain by domain; `arx_go/models` goes away | L (4 PRs) | -600 |
| R7 | Domain moves that pay for themselves: `internal/docfiles`, PO lifecycle, `internal/digikey` | M each | -200 |
| R8 | Frontend JS convention (one file per feature, `data-*` wiring), then extraction | M | -500 |
| R9 | Collapse serial GET round trips | S | -20 (and about 400 ms on Settings) |
| R10 | Schema simplifications, non-breaking first (expand/contract) | M each | -600 SQL/Go |

## Shared handler API

```go
// dbwrap.go: transactions
type txLogger struct {
	*sql.Tx
	logFn func(string, ...any)
	done  bool // set by Commit/Rollback; a later Rollback is a silent no-op (no log, nil)
}
// inTx begins a tx, runs fn, commits on nil and rolls back otherwise. fn builds its services over tx,
// so statement order and locks stay in the handler. Never call it inside parallel().
func (h *Handler) inTx(ctx context.Context, fn func(tx *txLogger) error) error

// errors.go: the error string is the user-facing message (the existing pageErr + renderError convention)
func loadErr(what string, err error) error   // sql.ErrNoRows → "<what> not found"; else pageErr("Error loading "+what, err)
type statusErr struct{ Code int; Msg string } // JSON endpoints only
func writeJSONErr(w http.ResponseWriter, err error)

// request.go
func (h *Handler) pathID(w http.ResponseWriter, r *http.Request, name string) (int, bool) // bad id → 404 page

// render.go
func (h *Handler) render(w http.ResponseWriter, r *http.Request, page string, data map[string]any) // was `data any`

// parts_page.go: replaces partPageBase / partTabPage / partTabGate / partForMutation / requireTab
func (h *Handler) partTab(w http.ResponseWriter, r *http.Request, detailTab string,
	fetch func(ctx context.Context, partID int) error) (data map[string]any, p models.Part, ok bool)
func (h *Handler) partForWrite(w http.ResponseWriter, r *http.Request, detailTab string) (models.Part, bool)

// services.go: every h.<svc>() accessor in one place, plus the missing h.users()
```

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
```

Handler signatures stay `http.HandlerFunc`, so the 57 same-package test files keep calling `h.X(w, r)`.

## Recommendations

### R1. Transaction helper
There are 15 `committed := false; defer func(){ if !committed { tx.Rollback() } }()` scaffolds and 9
hand-rolled transaction sites in `records.go`. `recordsTx`, `attachmentTx` and `savePartCategories`
already use a bare `defer tx.Rollback()`. `txLogger.Rollback` always logs `ROLLBACK`
(handlers.go:374), so in debug mode those three paths **already log a false ROLLBACK after every
COMMIT**. The flag at the other sites only hides that.

Fix: add a `done` flag to `txLogger`, so that `Rollback` after `Commit` is a silent no-op. Add one `h.inTx`.
Convert all 24 sites, and delete `recordsTx` and `attachmentTx`. The tx-in-handler rule is unchanged,
because the closure builds the services over `tx`.
Closes B1#4, B2#7, B3#3, B4#4.

### R2. Request helpers
- **Ids.** About 74 `strconv.Atoi(r.PathValue(..))` sites, and part ids passed around as `string` and
  re-parsed.
- **Page maps.** 21+ hand-built maps in parts.go, and **96** `"TestMode": h.cfg().TestMode` entries
  that `render` overwrites anyway (handlers.go:838).
- **`render` type.** `render(…, data any)` silently drops the common keys for a non-map. Every caller
  passes a map today (verified), so tightening the parameter type costs nothing.
- **Error chains.** Long chains of early-return error renders.

Fix: the API above. Delete the redundant `TestMode`/`CSRFToken` keys. Write-handler phases return
errors, rendered once at the boundary. The JSON endpoints in `api.go` get `statusErr` and stop
returning `[]` on a DB error.
Closes B1#2, B2#8, B2#14, B4#3, and the `PartUpdate` bug below. It also sets the pattern for splitting
`SettingsSave`, `SaveFormDef` and `SaveResults` (gocognit 61, 95 and 125).

**Typed page data stays deferred.** `render(map)` plus the pre-filled `partTab` maps get most of
the value. `html/template` only checks fields at run time, so converting about 191 sites buys little.

### R3. File organisation; keep `package main`
- **Files.** Split `handlers.go` (8 concerns) into `handler.go`, `dbwrap.go`, `middleware.go`,
  `render.go`, `navcontext.go` and `userprefs.go`. Split `records.go` (2.8k lines) into 6 files
  (B4#13). Split `api.go` by domain into the domain files. Add `services.go`.
- **Routes.** Move `buildRouter` to `routes.go` with a `g := b.group(withAuth); g.get(p, fn)` helper.
  Keep **one** route table, so the admin gates stay auditable in one place (#120).
- **Lint test.** Update `sqlc_converted_lint_test.go`'s exempt file from `handlers.go` to `dbwrap.go`.
- **Tests.** Split `integration_test.go` (7.5k lines) into a harness file plus per-domain files, and
  register `t.Cleanup` inside `liveHandler`. That deletes about 280 `defer cleanup()` lines (T#1, T#13).

Subpackages (`arx_go/web/<domain>`) become worth it only when **both** of these hold:
1. A domain has no calls into handler helpers in other domains' files. Today `partTabPage` is used from
   6 files, and `createLot` and `recordPOStatusChange` are called across domains.
2. There's a concrete driver: #189, a second binary, test-compile pain, or a second regular contributor.

When that happens, pilot with `contacts`. The lint test must then switch from `Glob` to `WalkDir`, or
it will silently skip subpackages. Per-domain handler structs inside package main were rejected: they
add indirection without encapsulation.

### R4. Pass-through wrappers and aliases
- About 17 inventory and 15 reports one-line `Handler` wrappers, plus 12+ type aliases that only
  rename service types.
- 14 inline `auth.New(handlerDB{h})` sites; auth is the only domain without an `h.<svc>()` accessor.

Call the services directly, and add `h.users()`. Keep the wrappers that add behaviour (e.g.
`recordInventoryTxn` stamps the actor).
Closes B2#2, B5#4, B1#12, B3#14, B6#10 (accessor part).

### R5. One template set
`parseTemplates` builds `records:*` without `partials.html`, so record pages can't use shared partials.
`renderRecords` copies `render`'s 10 keys line for line. Only three FuncMap names collide
(`formatDate`, `formatDateInput`, `formatDateTime`), and they are used at 4 call sites.

Rename the records variants, merge the FuncMaps, parse records pages as `layout:records/<page>`, and
delete `renderRecords` and `renderPrintRecords`.
Closes B4#11. Unblocks shared partials (F2#1) on record pages.

### R6. One type per entity
Most entities exist three times: dbq row → `internal/<domain>` struct → `arx_go/models` struct, with
hand copies at each step. Rules:
1. The entity type lives in `internal/<domain>`, and the template-called methods move there
   (`ShowBOM`, `TabsForCategory` → parts; `CalcPF`, `Effective*`, `OrderedTestIDs` → records).
2. 1:1 with a row and no methods → alias (`type X = dbq.Row`). Needs methods → defined type over the row
   (`type Part dbq.GetPartBasicRow`). Then `Part(r)` is a free conversion. Make sibling queries return
   identical rows with per-query `AS` aliases. Avoid sqlc `rename:`, which is global across all queries
   (amends B3#7).
3. Use a generic `mapRows` (in `internal/db`) only where an alias can't apply. Use hand copies only
   for genuinely different view shapes, which live next to their handler.
4. `arx_go/models` shrinks with each domain and is then deleted.

Order:
1. reports + inventory
2. purchasing (B3#1, B3#2, B3#7)
3. parts (B1#1, plus the BOM cost engine, B1#3)
4. records (B4#5, B4#7, B4#8, plus the step engine; about 10 template field renames)

Each domain PR must extend `templates_parse_test.go` execution coverage, because a renamed field only
fails at render time.

### R7. Domain moves that pay for themselves
- **`internal/docfiles`.** About 300 lines of HTTP-free filesystem logic. Once the root is a
  parameter, these collapse into one flow:
  - the Local/Supplier file/dir/upload twins (B2#1);
  - PO-vs-supplier folders (B3#11);
  - the `splatParts` loop, written 5 times.

  It is also the one place to make the path code Linux-clean. The traversal guards are
  security-relevant, so their tests move with them and the PR gets an Opus review.
- **PO lifecycle.** Add `purchasing.Service.ChangeStatus` over the tx-bound service, so
  `POStatusTransition` and `POReceive` share one rule site (B3#4). `RFQConvert`'s base-number check
  moves inside the lock (B3#8).
- **`internal/digikey`.** The HTTP client and token cache become testable with `httptest` (B1#6).

Refined rule: a service may sequence statements and take row locks *within one domain* on a tx it was
handed. Cross-domain sequences (receive, build) stay in the handler closure.

Moves that only relocate lines go inside the matching R6 domain PR, not on their own: the BOM cost
engine (B1#3), the step engine (B4#5), the backup export (B5#6), unit minting (B4#2) and
`performBuild` (B2#6).

### R8. Frontend JS convention, then extraction
The duplication:
- about 1,000 lines of inline JS in 24 templates, plus 270 lines in `settings.html`;
- typeahead ×4, copy-to-clipboard ×6, expand/collapse tree ×3, `escHtml` ×4;
- 650 inline styles.

Agree the convention **before** extracting anything:
- One file per *feature*, `static/shared/<feature>.js`, which auto-binds on a `data-<feature>`
  attribute.
- Scalars reach the page as `data-*` on its root element; structured data as
  `<script type="application/json" id="page-data">`.
- No inline `on*=` handlers.

Then do one feature per PR: typeahead first (F2#3, about -250), then clipboard, tree, the pagination
footer (F2#6, 15 copies) and settings.html (F1#2, F1#3). Convert inline styles to Bootstrap utilities
when a file is touched, not in a sweep.

### R9. Collapse serial GET round trips
At ~80 ms per round trip:
- `settingsData`: about 6 serial reads → one `parallel` group (B5#8), saving about 400 ms.
- `PartBOM`: fold the primary attachment into `GetPartBasic` (B1#11).
- `PartTransactions`: move the lots read into the `partTab` fetch.
- Startup and connection-save reloads: 4 serial loaders → `h.reloadDBState` via `parallel` (B6#12).
  This was verified safe: the loaders write separate state fields, and `update` serialises them under
  `stateMu`.

### R10. Schema, non-breaking first
ArxProd is live, and every per-user exe is gated by `schema_version`, so a breaking column change
forces every user to upgrade at the same moment.

No migration needed:
- Delete the orphan checks for FK-enforced columns (S#4).
- Derive `is_active` in the `CreatePO`/`SetPOStatus` SQL instead of a generated column (B3#16).
- Consolidate query variants with `sqlc.narg` (S#3, B2#9).
- Add sqlc nullable `bool`/`timestamp` pointer overrides (B4#9).

Count columns (S#1) in two phases:
- **Phase A:** add any missing FK indexes and switch the 6 reads to correlated counts or `NOT EXISTS`.
- **Phase B:** drop the 4 columns, 4 functions and 12 triggers, but only together with the next
  unavoidable `schema_version` bump.

`NOT NULL` for the `DEFAULT ''` columns (S#2): table by table, and only for columns that neither the
current nor the last-released binary writes NULL to. Low priority, since the only gain is removing
`COALESCE` noise.

## Quick wins (dead code and leftovers, verified)
- **Go:**
  - `rowLineTotal`;
  - `isImageRow`/`isFileRow` and the unused `imageResult` FuncMap entry;
  - `fmtFloat`, and `formatFileSize` as a FuncMap entry;
  - the `FormEvent`, `EventSnapshot`, `IsUnitLevel`, `UnitSerial` and `HasSnapshot` items in `trmodels.go`;
  - `applyPODefaults`' always-nil first result;
  - the `contactFromForm` no-op block.
- **Config:**
  - the `DATABASE_DSN` SQL-Server parse (`config.go:67`);
  - `migrateLegacy` (two-app config layout, about -250 lines with tests; owner to confirm no install
    still uses it);
  - `go.work.sum`;
  - SQL-Server wording in `.env.example`.
- **Frontend:**
  - the `data-paginate` IIFE in `static/records/app.js` (no template emits it);
  - `records/not_found.html` (never rendered);
  - `.header-app-link` in `app.css`.
- **Docs:** stale Azure, rename-history and "converted so far" prose in `SQL/SCHEMA.md` (S#5).
- **`cmd/backfill_attachment_hash`:** delete only after the owner confirms that ArxProd has no
  `part_attachment`/`company_attachment` rows with `hash IS NULL`.
- **CI:** the `postgres-integration` job re-implements `SQL/compose.yml` (B6#4).

## Bugs found in passing
Verified:
- `settings.html:645`: `onsubmit="return resetPwForm(this)"`, and `resetPwForm` is defined nowhere.
  Every password-reset submit throws a ReferenceError; the form still submits.
- `parts.go:561,581` (`PartUpdate` error paths): the `ok` from `partPageBase` is discarded. On a
  missing or gated part, an error page is rendered and then `part_edit` is rendered onto the same writer.
- In debug mode, a false `ROLLBACK` line is logged after every commit on the `recordsTx`, `attachmentTx`
  and `savePartCategories` paths (R1).

Reported by a lane, plausible, not yet verified:
- Image hover previews never load on `mfg_parts` and `part_sourcing`.
- The JSON search endpoints in `api.go` swallow DB errors and return `[]`.
- `config.Load` ignores `LoadLocal`/`LoadSecrets` errors.
- `SaveFormDef` inserts new steps in map order.
- `RFQConvert`'s base-number check runs outside the lock.
- `PartsNextNumber` returns 200 with `{"error"}`.
- `handleDirUpload` leaves a partial file when the copy fails.
- Mojibake in comments in `records.go` and `named_query.go`.

## Rejected or amended
| Finding | Verdict | Reason |
|---|---|---|
| Bare `defer tx.Rollback()` (B1#4, B2#7) | Amend | Correct only after R1's `done` flag. |
| B2#16 (`PartHasLot`/`PartHasBuild` dead) | Reject | Used as method values at `records.go:1570,1575`. |
| B5#13 (drop `Count`) | Amend | `utilities.html:19-20` reads `.Count`, so the template must switch to `len .Rows`. |
| B6#13 (drop `withNotFound`) | Reject | Returns correct 405s; pinned by a test (#319). -45 lines isn't worth the behaviour change. |
| B6#16 (collapse middleware) | Agree: don't collapse | The four policies differ in security-relevant ways. Only `RequireAdmin`/`RequireAdminJSON` merge into `requireAdmin(deny)`. |
| B6#9 (`toggleUser` factory) | Amend | Keep the four exported names as wrappers (tests call them). `invalidateUserCache` runs after the flip. |
| B6#10 (bcrypt into `auth.Service`) | Safe with conditions | `Authenticate` returns `(nil, nil)` on bad credentials and an error only on DB failure. The hash never enters the cached `auth.User`. Separate PR, Opus review. |
| B3#16 (generated `is_active`) | Reject the generated column | Every deployed exe inserts `is_active`. Derive it in SQL instead. |
| B4#6 (`go/parser` for mathexpr) | Reject | Changes the grammar of stored live formulas (`08`, `.5`, `1_0`). Use the safe variant, with a parity test over the seed formulas. |
| S#1, S#2 | Amend | Expand/contract; see R10. |
| B3#7 (sqlc `rename:`) | Amend | Use per-query `AS` aliases. |
| B1#3, B4#5, B5#6, B2#6 | Amend | They only move lines; bundle each with its R6 domain PR. |
| Typed page data | Defer | See R2. |
| F1#14 (URL-only filter state) | Owner's call | The only loss is filters persisting when a list is reopened from the main tab. |

## PR slate
∥ marks items that can run in parallel with the other ∥ items in the same step. Model follows CLAUDE.md:
Sonnet for pattern-following, Opus for the DB layer, auth, multi-package or security-relevant work,
and Sonnet 5.5 high for migrations.

1. Quick wins and verified bug fixes. S, Sonnet.
2. File split (R3, except tests), `routes.go` and group helper, `services.go`, lint exempt update. M,
   Sonnet. **Merge fast**: everything below rebases on it.
3. Transaction helper (R1). S–M. Opus for the `txLogger`/`inTx` commit; Sonnet for the rollout.
4. Request helpers (R2). M, Sonnet.
5. Four parallel tracks:
   - ∥ Template set unification (R5). S, Sonnet.
   - ∥ Wrappers/aliases + `h.users()` + B6#9/#16 (R4). S, Sonnet. The bcrypt move (B6#10) is a
     separate PR, Opus.
   - ∥ GET round trips (R9). S, Sonnet.
   - ∥ Test harness split, `t.Cleanup`, shared seed helpers, table-driven duplicate pairs (rest of R3,
     lane T). M, Sonnet.
6. Four parallel tracks:
   - ∥ JS convention + typeahead (R8), then one feature per PR. M each, Sonnet.
   - ∥ Types (a): reports + inventory (R6). M, Sonnet.
   - ∥ `internal/docfiles` + twin collapse (R7). M, Opus.
   - ∥ Schema non-breaking (R10: S#4, B3#16, S#3, B4#9, S#1 phase A). M, Sonnet 5.5 high.
7. Types (b): purchasing, then the PO lifecycle + `RFQConvert` move. M + M, Opus.
8. Types (c): parts + BOM cost engine + `internal/digikey`. L, Opus.
9. Types (d): records + step engine (safe mathexpr variant) + the `SaveResults`/`SaveFormDef`/
   `ResyncRecord` phase splits. L, Opus.
10. ∥ `SettingsSave` phase split (B5#2), alongside 7–9. M, Sonnet.
11. S#2 per table, after the owner checks what the last-released binary writes. S#1 phase B with
    the next unavoidable `schema_version` bump. M each, Sonnet 5.5 high.
