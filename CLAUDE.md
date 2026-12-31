1. Think Before Coding: don't assume/hide confusion. State assumptions; if multiple interpretations, present don't pick; suggest simpler approach if exists, push back when warranted; if unclear, stop and ask.

2. Simplicity First: minimum code, nothing speculative. No unrequested features/abstractions/flexibility/error-handling for impossible cases. If 200 lines could be 50, rewrite. Test: "would a senior engineer call this overcomplicated?"

3. Surgical Changes: touch only what's needed. Don't improve/refactor/reformat adjacent code; match existing style; mention unrelated dead code, don't delete it. Remove imports/vars/funcs YOUR change orphaned; don't remove pre-existing dead code unless asked. Every changed line should trace to the request.

4. Goal-Driven Execution: define verifiable success criteria, loop until met (e.g. bug fix → repro test → make pass; feature → tests for invalid inputs → pass). For multi-step tasks state brief plan with verify step per item.

5. Tests after bug fixes/features: suggest a regression test when it'd meaningfully catch breakage (non-obvious edge cases, silent-break logic) — briefly, and only write if user agrees. Skip for trivial/UI-only/well-covered changes.

6. Token-Efficient Messages: keep messages short by leaving out what the reader doesn't need, not by clipping the grammar. Write complete, plain sentences. No preamble/restating/unrequested trailing summary, no just-in-case caveats. Alternatives welcome (standard/idiomatic ones) but skip esoteric ones unless asked. Prefer short direct statements over headers unless content has genuinely distinct parts. Bullet/Outline style communication is preferred. 

7. Model Selection: default Sonnet 5.6 at medium effort, which is also the minimum for sessions and agents (`/code-review` levels are separate). For schema/new-table/migration changes recommend Sonnet 5.6 at high effort or higher (not Opus). Suggest Opus once (don't repeat if user stays on Sonnet) for: cross-cutting architecture (auth/DB layer/rendering/config), security review (auth/CSRF/session/input validation), multi-package refactor spanning internal/+arx_go/. Not for routine feature work/bugfixes/UI/pattern-following handlers.

# Arx Parts Master
@CLAUDE.local.md
(`CLAUDE.local.md` is a maintainer-local file, gitignored and not committed — this import only resolves for the maintainer; it is not present in the public repo.)

Parts master/purchasing system for engineering/manufacturing shop. One Go binary (`arx_go/Arx.exe`):
- `arx_go/` — catalog, suppliers, POs, test records. Port 4568. `package main`.
- `internal/` — config/DB/URL utils, sqlc-generated queries, domain services. Infrastructure: `config / appconfig / db / dbq / migrate / urlutil / folderpick / docfiles / usererr`; domain services: `attachments / auth / contacts / digikey / inventory / parts / purchasing / records / reports / settings`.

Archived/removed, ignore in history: Ruby Sinatra apps, VBA workbooks (`archive/`), old separate `parts_master_go/`/`test_records_go/`.

## Building
`cd arx_go; build.bat` → outputs `Arx.exe`, runs `go test ./...` and `govulncheck` first (when it reports a Go standard library issue, raise the `go` line in `go.mod`), uses `-H windowsgui` (systray). Exe gitignored. Version auto-parsed from top `## [x.y.z]` in CHANGELOG.md — never set AppVersion in main.go.
User does quick iteration via `go run .` in `arx_go/` (no exe/systray/full tests) — use build.bat only for shipping or full test sweep.
Do not run the app yourself (go run, launching exe, curling routes) to verify — use go build/vet/test, describe manual verification for user instead.
WSL: a native Linux Go toolchain (not the Windows `go.exe`) works directly against the Linux-filesystem checkout — no cross-OS path/locking issues. `Arx.exe` still can't run from WSL (systray ships via `-H windowsgui`, Windows-only); this only enables build/vet/test.

## Tooling gotchas (Windows)
- Single Go module (`arx`) at the repo root; `go build/vet/test ./...` works from root. Ship builds via `arx_go\build.bat`.
- Run `.bat` files via PowerShell tool, not Bash (Bash only captures cmd banner). PowerShell: `cd arx_go; .\build.bat`.
- No `jq` installed — use `gh ... --json <fields> --template '{{...}}'` or PowerShell `ConvertFrom-Json`.
- `gh issue view`/`gh pr view` plain-text (no --json) silently return empty in both Bash/PowerShell tools (pager swallows output, exits 0). Always use `--json title,body,labels,comments` etc.
- WSL build/vet/test: install a native Linux Go toolchain (`apt install golang-go`, matching the version pinned in `go.mod`). `fyne.io/systray` talks to the Linux desktop over D-Bus in pure Go, so no cgo and no extra system package (`libayatana-appindicator3-dev`) are needed. Windows-only source (`syscall`-based files like `internal/folderpick`, `arx_go/console_windows.go`) needs a `!windows`-tagged counterpart to compile on Linux; check for new ones after adding OS-specific code.
- Go files are `gofmt`-clean and CI checks it (#628); run `gofmt -w` on the Go files you change. No other bulk rewrites (`sed -i` and the like): they produce noisy diffs, so edit via the Edit tool instead (`replace_all` per file for bulk renames). `.gitattributes` keeps source files LF (`eol=crlf` for `.bat`/`.ps1`/`.cmd`).

## Key facts
arx_go: package main, port 4568, stdlib net/http.ServeMux router, fyne.io/systray, templates `templates/{contacts,parts,pos,records,reports,settings,shared,suppliers}/` embedded (one nav tab per subfolder, shared layout). internal: one package per directory (see the list above).

## Config load order (later wins)
1. `.env` (godotenv, from `../.env` then `.env`) 2. env vars 3. `config/local.json` (always wins; gitignored) 4. per-user secrets store.
local.json resolves relative to Arx.exe's cwd — run from arx_go/. First run: Settings writes it. PO defaults (contact/receiver) are per-user, stored in the database (users.default_po_contact_id/default_po_receiver_id) via Settings → My Preferences. Attachment category options in the `attachment_category` table and part categories in `part_category`, edited via Settings UI.
Secrets (`db_password`, `test_db_password`, `session_secret`) do NOT live in `config/local.json` — they're per-user in `%APPDATA%\Arx\local.json` (`~/.config/Arx/local.json` on Linux, via `os.UserConfigDir()`), so a shared/OneDrive exe doesn't leak them across users (#732). `internal/config/secrets.go`: `LoadSecrets`/`SaveSecrets`/`SecretsConfig`. First run after upgrade migrates any secrets out of `config/local.json` into the per-user file and scrubs them from the shared file. DB password never in `.env`; first-run prompt via /settings saves it to the per-user store.

## Test mode
`TEST_MODE=true` in .env swaps DB connection via `Config`'s active-profile helpers; table names identical prod/dev, only connection changes.
Full second connection profile (not just DB-name swap): TestDBServer/TestDBName/TestDBUser/TestDBPassword/TestDBSSLMode, each overriding prod counterpart only when non-empty (blank inherits prod) — so same-server name-only swap still works, but can also point at a fully separate server/creds (#672).
Overrides: env (TEST_DB_SERVER/TEST_DB_NAME[default ArxDev]/TEST_DB_USER/TEST_DB_SSLMODE) or local.json (test_db_server/test_db_name/test_db_user/test_db_sslmode); test password lives in the per-user secrets store (`%APPDATA%\Arx\local.json`, `test_db_password`), never in `config/local.json` or .env (#732). Editable in Settings UI Test Connection section.

New table → update all 3 or test mode breaks (exception: `schema_migrations`, the migration ledger #48 — guarded DDL with no DROP, no seed block, since only the migrate runner (#91) touches it): 1) `SQL/<table>.sql` DDL (same schema prod+ArxDev) + its entry in `SQL/build_schema.sh`'s table list and `sqlc.yaml`'s `schema` list 2) `SQL/seed_test_data.sql` DELETE+fixed-ID INSERT block (+ `setval` sequence reset) 3) `SQL/SCHEMA.md` table reference section.

`main` is Postgres-only (#29); SQL Server/Azure lives only at the `archive/release-0.7` tag (tip of the retired `release/0.7` branch). Every schema change ships a migration in `SQL/migrations/YYYYMMDDHHMMSS_<issue>_<description>.sql` (timestamp = authoring time) plus the edit to `SQL/*.sql` DDL + seed — `SQL/*.sql` is reference DDL, never auto-run. Migrations are goose files (#91): header comments, `-- +goose Up`, `-- +goose StatementBegin`, body, `-- +goose StatementEnd` as the last line. The runner wraps each file in one transaction and writes its `schema_migrations` row, so: no `BEGIN`/`COMMIT`, no `current_database()` guard, no `INSERT INTO schema_migrations`, no `-- +goose Down`/`NO TRANSACTION`. Still idempotent (`IF [NOT] EXISTS` / `information_schema` checks). Add the file's `sha256sum --text` line to `SQL/migrations/checksums.txt`; never edit a committed migration — write a new one. `TestMigrationsGooseFormat`/`TestMigrationChecksums` fail the build otherwise. Breaking migrations still bump `app_config.schema_version` too (different job: binary↔DB gate). Column renames must `CREATE OR REPLACE` plpgsql functions naming the column and patch `named_queries`. Details in `SQL/SCHEMA.md#migrations`. Fresh DB load: `bash SQL/build_schema.sh | psql ...` (also baselines the ledger).
Running migrations: `go run ./arx_go/cmd/migrate status` / `... up` (repo root; logic in `internal/migrate`). Credentials only from `ARX_MIGRATE_DSN` (DDL-capable login; never app config/secrets); the app never auto-applies. You may run `status`/`up` against **ArxDev only**, and only when `ARX_MIGRATE_DSN` is already set in your environment — never construct, read, or echo it; never pass `--yes`; stop if the printed `Target:` database isn't ArxDev. If it's unset, ask the user to run it. A throwaway local container you created is fine. ArxProd stays off-limits.

FK-promotion migrations (adding a FK constraint to a column that previously held only a historically-logical reference) need an orphan check in the migration before the `ADD CONSTRAINT`, since ArxDev's seed is clean and won't surface orphans ArxProd may have accumulated. The runner discards `SELECT` output, so the check must raise:
```sql
DO $$
DECLARE bad text;
BEGIN
  SELECT string_agg(child.id::text, ', ') INTO bad
  FROM <child_table> child
  LEFT JOIN <parent_table> p ON p.id = child.<fk_col>
  WHERE child.<fk_col> IS NOT NULL AND p.id IS NULL;
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'orphaned <child_table>.<fk_col> rows (ids: %); fix them before adding the FK', bad;
  END IF;
END $$;
```

### Integration tests (live DB, test data only)
Build-tagged `arx_go/*_integration_test.go` (harness in `integration_testutil_test.go`; `//go:build integration`), excluded from default `go test ./...` and build.bat. Claude runs these itself (Bash tool, from repo root, pre-approved in `.claude/settings.local.json`):
```
ARX_TEST_FROM_CONFIG=1 go test -tags integration ./arx_go/...
```
**Prefer the local throwaway container** (#300; needs only docker, ~1 min suite vs >10 min against remote ArxDev, fresh seed every time): `docker compose -f SQL/compose.yml up -d --wait db`, run with explicit `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require` (never `ARX_TEST_FROM_CONFIG=1` — that is the shared ArxDev), `docker compose -f SQL/compose.yml restart db` to reset between runs (leftover rows from a prior run can fail e.g. `TestIntegration_DashboardRecentActivity`), `down` when done. Claude may run it itself. Use shared ArxDev only to check against the real remote server/migrations state.
`ARX_TEST_FROM_CONFIG=1` builds the DSN in-process from the test-mode profile (`config/local.json` + per-user secrets store) — never read the secrets file or construct/echo a DSN yourself (#207). An explicit `ARX_TEST_DSN` still overrides. `TestMain` refuses, before connecting, any non-`postgres://` DSN, any database name containing `arxprod`, and anything not exactly `ArxDev` (case-insensitive).
`liveHandler` also doesn't trust the DSN's database name alone — after connecting it queries the fixed-ID seed part `id=3005` and `t.Fatal`s unless it matches `part_number='ASM-1001'`/`description='Skyrunner Standard Drone (Serialized)'`, the row seeded in `SQL/seed_test_data.sql`. That's the safeguard against accidentally running against a real database. The same sentinel (part 3005 / ASM-1001 / Skyrunner Standard Drone (Serialized)) is shared by the seed file's own guard (#286, refuses a prod-named DB or a non-empty `part` lacking this row) and `liveHandler` — keep both in sync if that seed row ever changes. db_user/db_server from arx_go/config/local.json; the password (db_password) is in the per-user secrets store `%APPDATA%\Arx\local.json` (#732), both gitignored — use database=ArxDev not ArxProd.
Any ad-hoc script/DSN outside the integration tests should verify it's pointed at test data before running — don't rely on the database name alone.
Reseeding ArxDev is a human action — don't run SQL/seed_test_data.sql against it yourself (a throwaway local container you created is fine). If a test fails on stale seed data (e.g. TestIntegration_UpdatedAtSentinel), tell user to reseed, don't do it yourself. Same for ArxDev's ledger baseline: if `migrate status` reports it isn't baselined ("missing zero version"/not applied), tell the user to backfill it (`SQL/SCHEMA.md#migrations`); don't do it yourself.

## Database — Postgres
Driver `github.com/jackc/pgx/v5/stdlib` (`sql.Open("pgx", dsn)`). DSN: `postgres://user:password@host:5432/MyDB?sslmode=require` (built by `Config.BuildDSN`; TLS always required; `sslmode` is `require` or `verify-full` from `db_sslmode`/`DB_SSLMODE`, blank = `require`, #683). Placeholders are `$1, $2, ...`; named-query `@name` tokens are rewritten by `arxdb.RewriteNamedParams`.
Column-name gotcha: Postgres folds unquoted identifiers to lowercase — scan by position, and match constraint names in errors case-insensitively.

## Data access (sqlc, #190)
Every domain is converted (#190 done). Per domain: queries in `internal/<domain>/<domain>.sql` (plain table names; add the file to `sqlc.yaml`'s `queries`), service in `internal/<domain>` over the generated `internal/dbq`, handlers in `arx_go` only parse/call/render. Run `sqlc generate` (repo root; installed at `~/go/bin`) after editing a query or the DDL and commit `internal/dbq`; CI's `sqlc diff` fails on stale code. Handlers pass `handlerDB{h}` (or a `*txLogger` inside a tx) as the `dbq.DBTX`, so a statement uses the current connection (or the tx). `sqlc.yaml` overrides give `int` for `int4` and pointers for nullable int/timestamp/date columns; `COALESCE(col, '')` where Go flattens NULL to `""`; `sqlc.arg(x)::text`/`::int` to get plain Go types for params on nullable columns. A handler that owns a tx builds the service over it (`records.New(tx)`), so statement order and locks stay in the handler. `arx_go/sqlc_converted_lint_test.go` fails on raw SQL in any non-test `arx_go` file; its only allowances are `dbwrap.go` (the DBTX adapters) and `execQuery` (admin-authored named queries, #250).

## DB schema
Naming/DDL rules: `SQL/SCHEMA.md`. ER diagram: `SQL/schema_diagram.md`. Per-table reference (PKs/trigger side-effects/column semantics): `SQL/SCHEMA.md#table-reference`. All DDL in `SQL/*.sql` (reference/migration, not auto-run).

## Attachment/folder conventions
See `docs/conventions.md`: FILFileName URL format (http, LOCAL:, LOCAL:dir/), PO folder naming.

## Debug mode
`DEBUG_MODE=true` in .env (or Settings UI) logs SQL queries to terminal. Logging, masking (`redactArgs`) and per-request counts happen in `h.observeSQL`, which pgx's query tracer (`internal/db`, `SetQueryObserver`) calls for every statement on both pools, so code that runs SQL needs no logging of its own (#629). `begin`/`commit`/`rollback` are logged but not counted; times cover sending the statement and reading its rows, not waiting for or opening a connection. Never use the `*sql.DB` directly: handlers call the domain services (`h.parts()` etc., built over `handlerDB{h}`), and `h.inTx(ctx, func(tx *txLogger) error {…})` for transactions (tests may call `h.beginTx` directly, and `h.queryContext`/`h.queryRowContext`/`h.execContext` from `dbwrap_helpers_test.go`; *txLogger is a plain *sql.Tx; all defined in `arx_go/dbwrap.go`).

## Frontend — Bootstrap 5.3
Prefer Bootstrap classes over custom CSS/inline styles. Buttons always pair base+variant (`btn btn-primary`, never `btn-primary` alone). Use Bootstrap components for alerts/badges/tables/forms before custom styles; utilities (mb-3, d-flex, gap-2, px-4) before inline margin/padding/display. Inline styles last resort only (no Bootstrap equivalent, or exact pixel value needed). When writing template HTML ask: does Bootstrap have a class for this?
Tab terms: **main tabs** (top nav, `ActiveTab`), **section tabs** (pop-down row under a main tab, e.g. Vendors|Contacts; `section_tabs.go`, `SectionTab`), **detail tabs** (row on a record's page; `.detail-tab`, `ActiveDetailTab`). Say "section tab"/"detail tab" in new code, comments and changelog; "sub-tab" is ambiguous.
JS convention (#516, details in `docs/conventions.md#frontend-javascript-516`):
- One file per feature: `static/shared/<feature>.js` if more than one main tab uses it, otherwise `static/<tab>/<feature>.js`.
- The file auto-binds on `data-<feature>`, including elements added after load.
- Scalars reach page scripts as `data-*` on the root element; structured data goes in `<script type="application/json" id="page-data">`.
- No inline `on*=` handlers in new or moved code.
- Inline styles become Bootstrap utilities when a file is touched, not in a sweep.
- `escHtml`/`fetchJSON` live only in `shared/app.js`.
- Typeaheads use `data-typeahead` plus the `typeahead:select` event (`static/shared/typeahead.js`).

## Auth/middleware
`RequireAuth` redirects all app routes to /settings when h.db==nil. Settings + /static/* always accessible. The session is the gorilla cookie `arx-session`. CSRF: `refuseCrossOrigin` (Go's `http.CrossOriginProtection`, #648) checks every POST by its headers, so forms and scripts carry no token. `parsePostBody` parses every POST's form before the handler and refuses one that is cut off or too large. `stale_page.js` blocks a page loaded under another user or database (`pageSession`); a standalone page that posts must include it.
Latency principle (#290): DB is remote (~80 ms RTT to Azure), so optimize round trips on GET/HEAD (display) first; POST/PUT/PATCH/DELETE may pay an extra round trip for freshness. Session-user cache (`cachedUserByID`, 60 s TTL, per-process): expired entry is served stale + refreshed in background on GET/HEAD only; mutating requests always look the user up synchronously so writes never use stale permissions. Preserve that split in any auth/cache change.

## Plans
Post implementation plans (Plan Mode, issue-tied) as a comment on the tracking issue (`gh issue comment <issue-id> --body-file <plan>.md`), not as a committed file.

## Branching
Never commit to main. Before first commit in session, check current branch; if on main, create the branch yourself using the standard below — don't ask for a name. Naming: `feature/<issue-id>-<short-slug>` when the work maps to a GitHub issue (e.g. `feature/754-settings-backup-table-list`), else `feature/<short-description>`. Push branch + open PR, never push main directly.
`main` = 0.8 development (CHANGELOG versions `0.8.x`, starting at 0.8.0). The 0.7 maintenance branch `release/0.7` is retired; its tip is tagged `archive/release-0.7`.

Commit messages: no `Claude-Session:` trailer (links a private web session; #172). The `Co-Authored-By` line stays.

## Pre-commit sequence
1. go build/vet/test and `golangci-lint run ./...` pass.
2. If SQL/handlers/integration-covered code touched, run live ArxDev integration tests, report pass/fail; if fails on stale seed data ask user to reseed (never do it yourself).
3. Present multi-select question for review passes to run (recommend based on diff risk, mark "(Recommended)"), then run chosen ones — `/simplify` first (if chosen), then `/code-review`, so the review sees the cleaned-up diff. After a code review, automatically fix high/critical findings; for medium and lower, evaluate each, implement your own recommendation (fix or skip with reason), then summarize what you did:
   - `/code-review low` — cheap high-confidence pass, no agent spawn. Default for small/low-risk diffs.
   - `/code-review medium` — broader pass. Default for normal feature branches. Spawn agents only if token-efficient to do so.
   - `/code-review high`/Opus-High single agent — deep review. Default for large/risky/cross-cutting (schema/auth/multi-package).
   - `/simplify` — quality-only cleanup (reuse/simplification/efficiency/altitude), no bug-hunting. Combine with a code-review pass or standalone for cleanup diffs.
   - Skip review.
4. Pause for user manual testing.
5. On approval, commit. Never commit without the user's explicit go-ahead — including follow-up fixes on an already-open PR, not just the first commit.

## Repo history
This repo is `Jolls/arx`. History before 2026-08-26 was imported from a private predecessor repo,
where issue numbers ran to #887. Existing CHANGELOG/docs links referencing issue numbers above 33
point at that predecessor **on purpose** — those numbers only resolve there; do not rewrite them to
`Jolls/arx`. New entries use `Jolls/arx`. The 33 issues open at migration were renumbered 1–33.

## Changelog
Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Update CHANGELOG.md once per PR/merge (not per commit); all branch changes under one version entry, grouped under `### Added`/`### Changed`/`### Fixed`/`### Removed`/`### Security`/`### Deprecated` subheadings (only include the subheadings you need). Format:
```
## [0.3.X] - YYYY-MM-DD
### Added
- <one-line summary> ([#NNN](https://github.com/Jolls/arx/issues/NNN))
```
Link is a pointer to the issue; omit only if no issue. No comparison links in the footer — the repo doesn't tag every version, so they'd mostly be dead links.
Don't tag per PR/version bump. Tag `vX.Y.Z` only when a user release ships (the version that gets a `RELEASE_NOTES.md` entry and goes out to users), and only when the user asks. No retroactive tagging of historical versions.
While major `x` is 0 (pre-1.0), `z` (patch) increments with every PR; `y` (minor) only bumps for a deliberate milestone release (e.g. 0.6.0), (0.8.0 started the current `main` line).

## Release Notes
`arx_go/RELEASE_NOTES.md`, embedded at compile time, shown in-app. Update per user-facing release (not per patch), one entry covering all changes since last public release, grouped NEW FEATURES/BUG FIXES, plain text (no markdown), user-facing language:
```
Arx vX.Y.Z — Month YYYY
========================

NEW FEATURES

  <Feature Name>
  One sentence, for users not devs, no technical detail. Keep it terse —
  a single plain-language line beats a paragraph; skip caveats/detail a
  user doesn't need to act on.

BUG FIXES

  <brief description>
```

## Cross-Platform Direction
Future release targets Windows + Linux. Not needed now, but avoid design choices (cgo/native deps, OS-specific APIs, path/systray assumptions) that would block it later; flag if an approach paints us into a corner.

## Roadmap
`ROADMAP.md` — milestone plan, unscheduled work, deferred decisions, long-term vision. Read before proposing structural/schema changes. On implementing a listed feature, remove it (no strikethroughs); items link to `Jolls/arx` issues.

## Issue Triage
Sizing before implementing: `/evaluate-issue <NNN>` skill (Sonnet 5.6 medium) scopes work, recommends model/reasoning level + whether sub-agents help for the manager/impl session. Recommends only, doesn't implement.

### Milestones (in order)
`v0.8.0`, `v0.9.0` — new user-facing features, in that order. (`v0.7.0` is closed.) Leave unmilestoned only for process/meta items or ongoing doc cleanup with no release dependency.

### Agents
Prefer agents only if token efficient or need different models/effort level. Don't use agents to save time.

### Labels
Severity (any defect): `sev: critical` security hole/data loss/shipped crash; `sev: high` user-visible correctness bug; `sev: med` latent bug, low practical risk; `sev: low` cosmetic/log noise/style.
Area (all issues): `area: security` auth/CSRF/session/crypto; `area: db` queries/tx/pool/schema; `area: build` build scripts/go.mod/toolchain; `area: infra` startup/systray/OS/config; `area: refactor` cleanup no behavior change; `area: test` coverage/test mode.
Existing feature-area labels (ux, export, search, analytics, audit, batch, form-mgmt, data-quality, record-lifecycle) used for feature issues.

### Closing issues
Fill in the PR template's `Closes #` line(s) (`.github/PULL_REQUEST_TEMPLATE.md`) for auto-close. Add a one-sentence resolution comment before closing.

## What NOT to touch
SQL/*.sql = reference DDL only, not a migration runner (keep in sync but never auto-run). No DB password in .env. No raw SQL in handlers — queries go in `internal/<domain>/<domain>.sql`. Never edit `internal/dbq` by hand — `sqlc generate`. Never query/connect ArxProd directly.
