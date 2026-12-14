# Lane T: Test code structure
Verdict: Tests are healthy and well-guarded (sentinel and DSN checks are in the right place), but integration_test.go is a 7.5k-line grab bag (137 liveHandler tests plus about 25 shared helpers) that every other *_integration_test.go file implicitly depends on. Part-seeding is re-implemented about 25 times (`INSERT INTO part` in 19 files) while three seed helpers already exist in three different files. Biggest opportunity: split integration_test.go into a `testutil_integration_test.go` (helpers) plus per-domain files, and consolidate the part/user/PO seeders there. I read about 1.2k lines (helpers, dupl hits, middleware/files/pos samples) and sampled the rest by grep, so line numbers outside the cited ones are unverified.

## Findings
| # | Location | Kind | Lev | Eff | Conf | Finding | Fix | ~Δ lines |
|---|---|---|---|---|---|---|---|---|
| 1 | arx_go/integration_test.go (1-7531) | modularity | H | M | high | One file mixes TestMain, liveHandler, about 25 helpers and about 137 tests across auth, settings users, PO, RFQ, records, forms, attachments, migrations-text checks. Other files depend on its helpers (`postForm`, `adminCtx`, `assertStatus`, `seedThrowaway*`), so the dependency direction is hidden. | Split as sketched below. Pure move, no behaviour change, `//go:build integration` kept on each file. | 0 (readability) |
| 2 | arx_go/integration_test.go:5259, smoke_post_test.go:68, api_part_integration_test.go:19, plus 16 other files with `INSERT INTO part` (about 25 sites: integration_test.go 269/274/437/568/1510/3051/4439/4707/5263; bom 57; part_detail 52/59; parts_list 37-41; po_reads 91/93; rfq 283; records_lock 32; numbering_doc 181; ...) | dup | H | M | high | Throwaway part creation is re-implemented per file with slightly different columns. Three shared seeders already exist (`seedThrowawayPart`, `seedPart` via PartsCreate, `seedAPIParts`). | One `seedPartRow(t,h,ctx, opts...)` helper in the shared file: functional options or a small struct (`PartSeed{Number, Rev, Desc, Category, SupplierID}`), returning `id` plus `cleanup`. Keep per-fixture multi-row seeders (`seedPartsList`, etc.) but have them call it. Do the same for users (see #3). | -120 to -200 |
| 3 | arx_go/integration_test.go:2864-3038 (dupl x5) | dup | M | S | high | Five SettingsUsers tests repeat create-user, lookup-id, defer-delete, POST toggle, assert 303, read column back. Pairs 2900/2936/2972 are identical apart from the handler, URL suffix and column. Items 3008 and 2864 mirror each other. | Add `seedUser(t,h,ctx,prefix) (id, cleanup)` and a table `{name, handler, urlSuffix, column}` for the three toggle tests. | -70 |
| 4 | arx_go/integration_test.go:7251-7270 vs 7299-7318, 7322-7348 vs 7376-7402 | dup | M | S | med | Two near-copy pairs. I did not read them; dupl says the bodies match for 20-27 lines. | Table-drive each pair, or extract the shared body into a helper that takes the varying input. | -40 |
| 5 | arx_go/middleware_test.go:202-274 | dup | M | S | high | Three `TestRequireAuth_*` tests (schema mismatch, conn error, ...) differ only in the state mutation, expected Location and message. Each builds request, recorder, `sentinel` and asserts 303 plus Location. | One table `{name, mutate func(*runtimeState), wantLoc}` looped with `t.Run`, plus helper `assertRedirect(t, rec, loc)`. | -35 |
| 6 | arx_go/pos_test.go:360-428 vs suppliers_test.go:116-184 | dup | M | S | high | `TestRenderPOFolder_SortOrderAndListing` and `TestRenderSupplierFolder_SortOrderAndListing` are 69-line copies. They differ in the root config field, folder name, render call and URL. | Extract `makeFolderFixture(t, root) base` (creates zzz-dir, Aaa-dir, Banana.txt, apple.txt) and `assertFolderListing(t, body)`. Both tests shrink to about 15 lines each. | -45 |
| 7 | arx_go/files_test.go:83-101 vs 188-206 | dup | L | S | high | `ServeLocalFile` and `ServeSupplierFile` dot-dot tests are the same apart from config field, URL prefix and handler. | Table `{cfgSet, prefix, serve}`. A table covers further handlers cheaply. | -18 |
| 8 | arx_go/api_part_integration_test.go:111-126 vs suppliers_sqlc_integration_test.go:470-485 | dup | L | S | med | Limit-26-parts test shape repeated for two endpoints. | Shared `seedNumberedParts(t,h,base,n)` plus a `limitCheck` helper. Fold into #2. | -12 |
| 9 | arx_go/models/trmodels_test.go:142-180; arx_go/trfiles_test.go:17-52 | dup | L | S | med | Adjacent test pairs reported as 19-line copies. | Table-drive each pair. | -35 |
| 10 | arx_go/records_history_test.go:10 (`boolPtr`), part_detail_integration_test.go:73 (`floatPtr`), :72 `intPtr` | dead | L | S | high | `boolPtr` and `floatPtr` are unused. Note `go fix` suggests `new(b)` for the *other* `boolPtr` in `models/trmodels_test.go:44`, which is in use. | Delete the two unused helpers. For `trmodels_test.go`, either inline `new(true)` at call sites (mechanical) or leave. Check that `intPtr` has callers, since unused did not flag it. | -3 |
| 11 | arx_go/integration_test.go:152-186 (`withID`, `withIDAndAttID`, `withIDAndTestID`, `withIDAndLotID`, `withIDAndUnitID`, `withUserID`, `withIDStr`, `withGroupParam`) | simplify | M | S | high | Eight near-identical `SetPathValue` wrappers, one per param name. | Single `withPath(req, kv ...string) *http.Request` calling `SetPathValue` pairwise. Keep `withID` as a one-line wrapper. Existing callers can migrate gradually (`replace_all` per name). | -35 |
| 12 | arx_go/integration_test.go:2657-2671, 3215 (`adminCtx`, `userCtxTZ`, `approverCtx`) | simplify | L | S | high | Three context builders all construct `&User{ID: 8001, ...}`. | `withUser(req, User)` plus the three as one-liners. | -8 |
| 13 | all *_integration_test.go: `h, cleanup := liveHandler(t); defer cleanup()` (about 426 `defer cleanup()` / `defer done()`) | idiom | M | S | high | Every test opens its own pool, checks the sentinel and loads templates, and registers cleanup by hand. `liveHandler` already takes `t`. | Register with `t.Cleanup(h.CloseDB)` inside `liveHandler` and return just `*Handler` (or keep the old signature during migration with a no-op func). This removes about 400 lines of `defer` boilerplate. A shared handler per package via `TestMain` would also speed the suite, but is riskier because of per-test config mutations. Do not touch the sentinel or DSN checks. | -400 |
| 14 | arx_go/integration_test.go:229-262 (`assert302`, `assertStatus`, `assertFloatEqual`) and inline `rec.Header().Get("Location")` checks (144 `NewRecorder` sites in this file alone) | simplify | M | M | med | Redirect assertion is hand-written (status plus Location) in many tests, as in #3 and #5. Only status has a helper. | `assertRedirect(t, rec, wantLoc)` next to `assertStatus`. Use it in new code and when touching tests. Do not mass-rewrite. | -60 over time |
| 15 | smoke_post_test.go:68-100 (`seedPart`, `seedSupplier` via handler), integration_test.go:1271 (`seedThrowawayPO`), 3192 (`seedPOLine`), 3587 (`seedRFQQuote`) | modularity | M | S | med | Two seeding styles coexist: through the handler (smoke) and direct SQL (integration_test.go). Neither is documented as the rule. | Say in the shared file's header which to use: handler-driven when the test is about the handler's side effects, SQL when it is only setup. Not a code change. | 0 |

### Sketches
#1 proposed split (all keep `//go:build integration`, same package `main`):
- `integration_testutil_test.go`: TestMain, checkIntegrationTarget, checkArxDevSentinel, liveHandler, `withPath`/`withID*`, `postForm`, `postMultipart`, `assert302`, `assertStatus`, `assertFloatEqual`, `adminCtx`/`userCtxTZ`/`approverCtx`/`withUserID`, `seedPartRow`, `seedUser`, `seedThrowawayPart`, `seedThrowawayPO`, `seedPOLine`, `setPOStatus`, `cleanupPO`, plus the `smoke_post_test.go` helpers (`smokeUniq`, `smokeExec`, `locID`, `seedPart`, `seedSupplier`). The sentinel and DSN code moves verbatim.
- `settings_users_integration_test.go`: lines about 2650-3190 (SettingsUsers*, toggles, login). Gets the table from #3.
- `po_lifecycle` or `po_misc_integration_test.go`: around 1271-1500 and 3190-3640 (PO, lines, RFQ quotes). Check for overlap with the existing po_* files first.
- `records_forms_integration_test.go`: serial records, definition history, form/lock seeders (2099-2200, 3985-4260, 4703-4760).
- `attachments_integration_test.go` already exists. Move `seedThrowawayAttachment`, `deleteAttachmentRow`, `tempDocControlRoot` (5259-5320) there.
- `migrations_text_integration_test.go`: `migrationBody`, `auditLogSection` and their tests (4252-4400). These do not need a DB, so consider dropping the build tag only if they never call `liveHandler`.
- `csvRowsContain` (6988) moves to reports_integration_test.go.
Do the move first with no edits, then the dedup (#2-#4) as separate commits, so the diff stays reviewable.

#13 before/after:
    h, cleanup := liveHandler(t)      ->    h := liveHandler(t)
    defer cleanup()                         // t.Cleanup(h.CloseDB) registered inside

#5 sketch:
    for _, c := range []struct{ name string; mut func(*runtimeState); loc string }{
        {"schema mismatch", func(s *runtimeState){ s.schemaMismatch = "x" }, "/login"},
        {"conn error", func(s *runtimeState){ s.dbConnError = "x" }, "/settings"},
    } { t.Run(c.name, func(t *testing.T){ h := testHandlerWithDB(); h.update(c.mut); ... assertRedirect(t, rec, c.loc) }) }

## Cross-lane notes
- `boolPtr`-style pointer helpers: Go 1.26+ `new(expr)` makes them unnecessary. Production code may have the same helpers (`go fix` flagged only test files in this lane).
- Tests build users, contexts and path values by hand (`ctxUserKey`, `SetPathValue`), so a production `withUser(ctx, u)` accessor would let production and tests share one definition.
- The same filesystem-handler pairs (PO folder vs supplier folder, local vs supplier file serving) are duplicated in production. The test duplication in #6 and #7 mirrors it, so a production unification would shrink both.

## Incidental bugs
None seen.

## Tool triage
- dupl (23 hits in 9 files): 15 are real table-test candidates (#3-#9). Hits inside integration_test.go 7251-7402 I did not verify by reading.
- unused: 2 hits (`boolPtr` in records_history_test.go, `floatPtr`). Both real, delete.
- go fix: modernizer wants `new(x)` in models/trmodels_test.go (about 20 call sites, mechanical, in-use helper). Low value, optional.
- No false positives found. The `intPtr` helper next to the unused one was not flagged, so it has callers.
