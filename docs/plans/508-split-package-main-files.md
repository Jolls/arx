# Plan: #508 split `package main` files (no behaviour change)

Branch: `feature/508-split-package-main-files`. Two commits: (1) pure moves, (2) edits.

Facts checked against the tree at `c90e9c5`:
- `handlers.go` 1226 lines, `records.go` 2846, `records_history.go` 195, `api.go` 1148, `main.go` 531. The issue's line ranges are stale, so this plan works by declaration name.
- `buildRouter` is `main.go:146-501`. It has 234 `b.handle(` lines and 14 `b.handleWildcard(` lines, which register 262 routes in total. Only GET and POST are used.
- There are 7 `h.<svc>()` accessors:
  - `attachments.go`: `attachments`
  - `categories.go`: `parts`
  - `contacts.go`: `contacts`
  - `inventory.go`: `inventory`
  - `records.go`: `records`
  - `reports.go`: `reports`
  - `suppliers.go`: `purchasing`
- The `buildRouter` tail is `var router = withNotFound(...)` followed by six `router = ...` reassignments.
- `main.go` imports `io/fs` only for `fs.Sub` inside `buildRouter`, so commit 1 removes that import.
- Every raw-SQL regex hit of the lint test in `handlers.go` is inside the `queryContext`..`handlerDB` block, so that block goes to `dbwrap.go` whole.

## Resolved decisions
- **Unplaced records helpers:** placed by use, as in 1b.
- **Unplaced handlers.go declarations:** the app_config loaders, `DB`/`CloseDB` and `userCacheTTL` go to `handler.go`; `pageErr` goes to `dbwrap.go`.
- **api.go placements:** as in 1d.
- **Route conversion:** a line-targeted scratchpad script with the strict regex below is allowed. It may touch only matching lines:
  `^\tb\.handle\(http\.Method(Get|Post), ("[^"]*"), (withAuth|withAdmin|withAdminJSON|withAdminOnceConnected|nil), (h\.\w+)\)(\s*//.*)?$`
  It should convert 232 lines.
- **Router shape:**
  - the 14 `handleWildcard` lines stay unchanged;
  - `limitBody` is a package-level func in `router.go`;
  - the 4 nil-middleware routes go in `open := b.group(nil)`;
  - the two `/settings` one-offs use inline `b.group(chain(...))`.
- **Golden route test:** kept permanently. Write it first, against the unchanged tree. It is committed in commit 2, so commit 1 stays moves-only.
- **Stale file-name comments:** update every reference listed in section 4 in commit 2, plus the CLAUDE.md Debug-mode `dbwrap.go` pointer.
- **`templates.go`:** left as it is.
- **CHANGELOG:** one `### Changed` entry under the next 0.8.x patch, in commit 2.

## 1. Move map

Keys are `Name` for a func, type, var or const, and `Recv.Name` for a method. A grouped `const (`/`var (` block is keyed by its first name. Within each destination, chunks keep their original order, and `records.go` chunks come before `records_history.go` chunks.

### 1a. `handlers.go` (deleted after the move)
- **handler.go**:
  - `dbConn`, `dbConn.close`, `newDBConn`, `runtimeState`, `Handler`
  - `Handler.st`, `Handler.cfg`, `Handler.update`, `Handler.database`, `Handler.dbUnusable`, `New`
  - `Handler.DB`, `Handler.CloseDB`, `Handler.CheckSchemaVersion`
  - `Handler.loadCompanyLogo`, `Handler.loadDigiKeyCredentials`, `Handler.companyLogoURL`
  - `Handler.appConfigGet`, `Handler.appConfigGetOr`, `Handler.appConfigSet`, `userCacheTTL`
- **dbwrap.go**:
  - `Handler.logSQL`, `slowQueryThreshold`, `sqlStats`, `recordHiddenEvent`, `init`, `sqlStats.hiddenSummary`
  - `recordRoundTrip`, `timeQuery`, `timeQueryErr`, `parallel`, `pageErr`
  - `Handler.queryContext`, `Handler.queryRowContext`, `Handler.queryReadOnlyContext`, `Handler.execContext`
  - `txLogger` and all its methods, `Handler.beginTx`, `handlerDB` and all its methods
- **middleware.go**:
  - `Handler.RequireAuth`, `RequireAuthOnceConnected`, `canEditConnection`, `RequireAdminOnceConnected`
  - `signedOutConnection`, `AllowSignedOutConnection`, `RequireConnectionEditor`
  - `RequireAdmin`, `RequireAdminJSON`, `RequireLocalHost`, `RequireCsrfOnPost`
  - `fileServingPrefixes`, `isFileServingPath`, `routeAccumulator`, `Handler.logRouteSummary`, `Handler.profileRequest`
- **render.go**: `Handler.renderPrint`, `renderPopout`, `pmTabFavicons`, `Handler.render`, `Handler.NotFound`, `sameOriginRefererPath`, `Handler.renderError`.
- **navcontext.go**: `listPaths` (the `// --- Nav context ---` divider moves with it), `resourceBase`, `Handler.setNavContext`, `navBack`.
- **templatefuncs.go**: `localTime` (the `// --- Template functions (core) ---` divider moves with it), `localTimePtr`, `coreTemplateFuncs`, `formatDate`, `formatFileSize`, `splitCSV`, `attachLabel`.
- **userprefs.go**:
  - `accentTheme`, `accentThemes`, `isValidAccentTheme`, `Handler.accentThemeClass`
  - `defaultTimezone`, `timezoneOption`, `commonTimezones`, `isValidTimezone`
  - `Handler.userLocation`, `userNow`, `userLocationCtx`, `tzCache`
- **auth.go** (append): `Handler.session`, `Handler.csrfToken`, `Handler.verifyCsrf`.
- **categories.go** (append): `UnitOption` (the `// ── Units of measure ──` divider moves with it), `Handler.fetchUnits`.

### 1b. `records.go` (deleted after the move)
- **services.go**: `Handler.records`.
- **forms.go**: `FormsList`, `FormsRows`, `LockForm`, `UnlockForm`, `formPN`, `formPNList`, `copyFormSteps`, `NewForm`, `CreateForm`, `DuplicateForm`, `CreateDuplicate`.
- **form_def.go**: `FormDef`, `historyPoint`, `buildTimeline`, `timelinePositions`, `FormDefHistory`, `EditFormDef`, `sortedRowIdxs`, `SaveFormDef`, `loadSteps`, `ArchiveStep`.
- **record_view.go**:
  - `RecordsList`, `RecordsRows`, `scopedRecordRow`, `scopedRecordsRows`, `scopedRecordTypeOptions`
  - `loadRecordResults`, `testResults`, `loadFrozenRows`, `frozenRows`, `resolveRows`, `resolveReadOnlyRows`
  - `RecordDetail`, `RecordPrint`, `EditRecord`, `RecordTrace`, `loadRecordTrace`, `containsLotOption`, `recordLinkageArgs`, `resultDef`
  - `testForm`, `testRecord`, `recordDueStatus`, `recordStatus`, `stepAppliesToRecord`, `stepVisibleOnRecord`, `stepFromResult`
- **record_write.go**: `BOMPart`, `NewRecord`, `NewRecordUnits`, `CreateRecord`, `materializeRecordSteps`, `SaveResults`, `ResyncRecord`, `DuplicateRecord`, `serialAllocLockNS`, `isAutoSerial`.
- **record_lifecycle.go**: `LockRecord`, `ApproveRecord`, `UnlockRecord`, `BulkLockRecords`, `Handler.recordsTx`.
- **test_report.go**: `TestReport`, `TestReportRows`.

### 1c. `records_history.go` (deleted after the move)
All of it goes to **record_lifecycle.go**: `errRecordNeedsLot`, `snapshotRecordResults`, `orderedResultIDs`, `loadEventSnapshots`, `completeRecordTx`, `logCompletionSnapshot`, `diffSnapshot`, `boolPtrEqual`.

### 1d. `api.go` (deleted after the move)
- **jsonapi.go**: `decodeJSONBody`, `writeJSONError`, `writeJSON`.
- **suppliers.go**: `APISupplierSearch`, `PopoutSupplier`.
- **contacts.go**: `APISupplierContacts`, `PopoutContact`.
- **parts.go**:
  - `APIPartSearch`, `APIPartBOMChildren`, `PopoutPartWhereUsed`, `PopoutPartBelowMin`, `PopoutPartStock`, `PopoutPartBOMComponent`, `PopoutPartAttachments`, `PopoutPartThumb`
  - `APIPartAttachmentName`, `APIPartPasteAttachment`, `APIPartPasteAttachmentReplace`
  - the `const (previewCategory...)` block, `isGeneratedCategory`, the `var (generateThumbnailLocksMu...)` block, `lockPartForThumbnail`
  - `APIPartGenerateThumbnail`, `upsertGeneratedAttachment`, `saveGeneratedAttachment`, `generateThumbnailFromPhoto`
  - the `_ "image/jpeg"` blank import and its comment, added by hand
- **lot.go**: `APILotSources`, `PopoutLotConsumers`.
- **pos.go**: `PopoutPO`.
- **unit.go**: `PopoutUnit`.
- **build.go**: `PopoutBuild`.
- **settings.go**: `APIBrowseFolder`.
- **attachments.go**: `pasteImageExts`, `attachResultExts`, `decodeDataURL`, `decodePastedImage`.
- **record_write.go**: `parseRecordStepPath`, `loadAttachStepRecord`, `saveAttachResultFile`, `APIRecordUploadResultFile`, `APIRecordPasteResultImage`.
- **sourcing.go**: `APISupplierPN`.
- **digikey.go**: `APIDigiKeyLookup`.
- **render.go**: `popoutRows`, `capPopoutRows`.

### 1e. `services.go` (new)
Holds the accessors in this order: `attachments`, `contacts`, `inventory`, `parts`, `purchasing`, `records`, `reports`, each taken out of its current file.

### 1f. `main.go`
- `buildRouter` moves to **routes.go**, which imports `io/fs` and `net/http`.
- `main.go` drops its `io/fs` import.
- `router.go` keeps `registeredRoute`, `routeBuilder`, `chain`, `withNotFound` and the middleware.

## 2. Mechanics

Do not run `gofmt -w`, `goimports -w` or `sed -i`. The moves are done by a throwaway, stdlib-only Go program in the scratchpad, which is never committed.

**Inputs.** `moves.tsv`, one line per declaration: `dest<TAB>srcfile<TAB>key`.

**Parsing.**
- Parse each source file with `go/parser` (`ParseComments`), working on raw bytes. Abort on `\r\n`.
- A chunk starts on the line after the previous top-level declaration ended, or after the import block for the first declaration. Leading blank lines are trimmed, so floating comments and dividers travel with the next declaration.
- A chunk ends at the end of the line containing `decl.End()`.
- Fail when a declaration is unmapped, mapped twice, or missing, or when anything other than whitespace follows the last declaration.

**Writing.**
- A new file is `package main`, then an import block, then its chunks in (source order, position) order, separated by single blank lines.
- The import block holds the imports whose name is used as a `SelectorExpr` X in the moved chunks. Group them stdlib / third-party / `arx/...`, each group sorted.
- Chunks bound for an existing file are appended to it, each preceded by one blank line.
- Source files that stay lose each moved chunk plus one adjoining blank line.
- The program prints imports that are now missing or unused. Fix those by hand with Edit.
- Finally, `git rm` the dead files and run `go build ./arx_go/...`.

**Moves-only proof.** Normalise all non-test `.go` lines for HEAD and for the working tree: drop the import blocks, `package` lines and blank lines, then sort. The two results must diff empty.

## 3. Router edits (commit 2)

Add to `router.go`:
```go
// group registers routes that share one middleware stack; every route is still recorded on b.routes.
type group struct {
	b  *routeBuilder
	mw func(http.Handler) http.Handler
}

func (b *routeBuilder) group(mw func(http.Handler) http.Handler) group { return group{b, mw} }

func (g group) get(pattern string, handler http.HandlerFunc) {
	g.b.handle(http.MethodGet, pattern, g.mw, handler)
}

func (g group) post(pattern string, handler http.HandlerFunc) {
	g.b.handle(http.MethodPost, pattern, g.mw, handler)
}
```

Create the groups in `buildRouter`, after the `with*` variables:
```go
open := b.group(nil)
authed := b.group(withAuth)
admin := b.group(withAdmin)
adminJSON := b.group(withAdminJSON)
adminOnce := b.group(withAdminOnceConnected)
```

Conversion rule. Each route stays at its current position:

| Old `b.handle(...)` | New | Count |
|---|---|---|
| `(http.MethodGet, P, withAuth, F)` | `authed.get(P, F)` | 141 |
| `(http.MethodPost, P, withAuth, F)` | `authed.post(P, F)` | 75 |
| `withAdmin` | `admin.get` / `admin.post` | 2 GET, 7 POST |
| `withAdminJSON` | `adminJSON.post` | 2 POST |
| `withAdminOnceConnected` | `adminOnce.get` | 1 GET |
| `nil` | `open.get` / `open.post` | 2 GET, 2 POST |
| `chain(h.AllowSignedOutConnection)` GET `/settings` | `b.group(chain(h.AllowSignedOutConnection)).get("/settings", h.Settings)` | 1 |
| `chain(h.RequireConnectionEditor)` POST `/settings` | `b.group(chain(h.RequireConnectionEditor)).post("/settings", h.SettingsSave)` | 1 |

Trailing comments and the comment blocks between routes are kept. The 14 `b.handleWildcard` lines stay unchanged.

**`limitBody`** becomes a package-level func in `router.go`, next to `loggingMiddleware`. Carry the existing "Must run before RequireCsrfOnPost ... (#36)" comment verbatim:
```go
func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
		next.ServeHTTP(w, r)
	})
}
```

**Tail.** The current reassignment order, innermost first, is: CSRF, body-limit, profileRequest, recoverer, logging, RequireLocalHost. It becomes:
```go
return chain(
	h.RequireLocalHost,
	loggingMiddleware,
	recovererMiddleware,
	h.profileRequest,
	limitBody,
	h.RequireCsrfOnPost,
)(withNotFound(b.mux, h.NotFound)), b.routes
```

## 4. Lint test and CLAUDE.md (commit 2)
- `arx_go/sqlc_converted_lint_test.go`: in the comment, `handlers.go defines` becomes `dbwrap.go defines`; `exemptFiles := map[string]bool{"handlers.go": true}` becomes `{"dbwrap.go": true}`.
- `CLAUDE.md`, sqlc paragraph: `its only allowances are \`handlers.go\` (the DB wrappers/DBTX adapters)` becomes `\`dbwrap.go\``.
- `CLAUDE.md`, Debug mode: `(*txLogger, Commit/Rollback promoted from *sql.Tx).` becomes `(*txLogger, Commit/Rollback promoted from *sql.Tx; all defined in \`dbwrap.go\`).`

Stale file-name comments:
- `handlers.go`: `files.go:273`, `route_budget_test.go:201`, `templates_parse_test.go:119`, `docs/conventions.md:133`
- `api.go`: `digikey.go:122`, `trfiles.go:12`, `pdfthumb_render_test.go:86`
- `records.go`/`records_history.go`: `records_lock_integration_test.go:16,18,337`, `SQL/form_row_history.sql:5`
- `main.go`: `settings_admin_gate_test.go:123`

## 5. Test plan

### 5.1 Coverage audit
- `middleware_test.go`:
  - `TestBuildRouter_RejectsForeignHost`
  - `TestBuildRouter_WildcardRoutesPreserveChiMatchingSemantics`
  - `TestBuildRouter_WildcardRoutesHaveBarePrefixSibling`
  - `TestBuildRouter_MethodMismatchIsNotFalseNotFound`
  - `TestBuildRouter_AllAppRoutesRequireAuth` (at least 150 routes, all anonymous requests get a 303 to /login)
  - the `TestRequireAuth*` and `TestRequireCsrfOnPost_*` tests
- `settings_admin_gate_test.go`:
  - `TestAdminOnlyRoutes_RefuseNonAdmin` (11 routes through `buildRouter`)
  - `TestRequireAdminMiddlewares`, `TestRequireConnectionEditor`, `TestAllowSignedOutConnection_GET`, `TestRequireAdminOnceConnected`
- `route_budget_test.go`: `TestRouteBudgetsCoverAllGETRoutes`, `TestRouteBudgetTargetsMatchPatterns`.
- `supplier_parts_ordered_test.go`: `TestSupplierPartsOrderedRoutes`.
- `sqlc_converted_lint_test.go`: `TestSQLCConvertedFilesHaveNoRawSQL`.
- `api_test.go`: `TestDecodeDataURL_AttachResultExtsAcceptsPDF`, `TestDecodePastedImage`, `TestIsGeneratedCategory`, `TestLockPartForThumbnail`. Also `records_history_test.go` and `templates_parse_test.go`.
- Integration: `TestIntegration_PostRoutesSmoke`, `records_*_integration_test.go`.

Gaps:
- Nothing pins the exact route list.
- Nothing tells `withAuth` and `withAdmin` apart for routes outside the admin list.
- The position of `limitBody` is not observable.

### 5.2 Characterization tests
1. `arx_go/route_table_test.go`, `TestBuildRouter_RouteTableGolden`. It compares `"METHOD pattern\n"` per route, in registration order, against `arx_go/testdata/route_table.golden` (262 lines). Generate the golden from the unchanged tree. It must pass after commit 1 and after commit 2.
2. Middleware per route: a throwaway scratchpad comparison, not committed. It parses the old `buildRouter` (`git show HEAD:arx_go/main.go`) and the new `routes.go`, and resolves each group variable back to its middleware. The ordered `(method, pattern, mw expression, handler)` tuples must be identical.

### 5.3 Red tests
None. This is a pure refactor with no behaviour change. A test asserting that the old files are gone would only pin file names.

### 5.4 Manual-only
- Review the converted route table in the PR diff.
- Smoke the app: log in, open a part page, create a test record, and paste an image on a part.

## 6. Verification
- **Commit 1:**
  - `go build ./... && go vet ./... && go test ./...`
  - the moves-only proof diffs empty
  - `git diff --color-moved=dimmed-zebra --stat`
  - the integration suite against the local container
  - `build.bat`
  - no `handlers.go`, `records.go`, `records_history.go` or `api.go` remains
- **Commit 2:**
  - the same commands, with the golden test passing
  - the middleware comparison shows no differences
  - the integration suite against the local container
