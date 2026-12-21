# #574 Redact bcrypt hashes from the debug SQL log

## File changes

1. `arx_go/dbwrap.go`
   - Add above `logSQL`:
     ```go
     // redactArgs masks bcrypt hashes ($2a$/$2b$/$2y$ prefixed strings) so they never reach the debug log (#574).
     func redactArgs(args []any) []any {
         out := make([]any, len(args))
         for i, a := range args {
             if s, ok := a.(string); ok && (strings.HasPrefix(s, "$2a$") || strings.HasPrefix(s, "$2b$") || strings.HasPrefix(s, "$2y$")) {
                 out[i] = "[REDACTED]"
             } else {
                 out[i] = a
             }
         }
         return out
     }
     ```
   - In `logSQL`, change the `log.Printf` arg `args` to `redactArgs(args)`. Format string unchanged.
   - All 4 wrappers and `txLogger.logFn` already route through `logSQL`; no other edits.
2. `arx_go/dbwrap_tx_test.go` (or a new `arx_go/dbwrap_log_test.go`; same package, reuses `txFakeHandler` and `captureLog`): add the tests below.
3. `CHANGELOG.md`: add under the top `## [0.8.x]` entry (new version per PR convention if not already created for this branch) `### Security`: "Debug SQL log redacts bcrypt password hashes ([#574](https://github.com/Jolls/arx/issues/574))".

No schema, sqlc, or auth-service changes. `golang.org/x/crypto` is already in go.mod (used by the test for a real hash).

## Test plan

### 1. Coverage audit
- `logSQL` / wrappers are not unit-tested directly.
- `arx_go/dbwrap_tx_test.go`: `TestTxLogger_RollbackAfterCommitIsSilentNoop`, `TestInTx_CommitsWhenFnReturnsNil`, `TestInTx_RollsBackWhenFnErrors`, `TestInTx_CommitErrorNoFalseRollback`, `TestResyncRecord_StatementErrorResponse` exercise `logSQL` only via `COMMIT`/`ROLLBACK` strings (no args).
- `arx_go/slim_queries_integration_test.go` (integration tag) reads `[SQL] ` lines for statement shape only.
- Redaction/args formatting: none.

### 2. Characterization tests (pass on unchanged code)
In `arx_go/dbwrap_tx_test.go`, using `txFakeHandler(t, "tx-fake")` (DebugMode on) and `captureLog(t)`:
- `TestLogSQL_PrintsNonSecretArgs`: `h.logSQL("SELECT  *\n FROM part WHERE id = $1 AND name = $2", 7, "widget")`; assert the log contains `[SQL] SELECT * FROM part WHERE id = $1 AND name = $2 | args=[7 widget]` (whitespace collapsed, existing format).
- `TestLogSQL_DebugOffLogsNothing`: handler with `DebugMode=false` (build as in `txFakeHandler` but cfg.DebugMode unset); `h.logSQL("SELECT 1")`; assert log buffer empty.

### 3. Red tests (fail today, pass after)
No new signature needs stubbing; tests call the existing `h.logSQL`, so they compile and fail on the assertion.
- `TestLogSQL_RedactsBcryptHash` (acceptance criteria 1+2): generate a real hash with `bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)` (`golang.org/x/crypto/bcrypt`); call `h.logSQL("UPDATE users SET password_hash = $1 WHERE id = $2", hash, 42)` (query text copied from `SetUserPassword` in `internal/auth/auth.sql`, adjust column names to match). Assert log does not contain the hash, contains `[REDACTED]`, and still contains `42`. Fails today: the hash is printed.
- `TestLogSQL_RedactsAllBcryptPrefixes`: table over `$2a$10$...`, `$2b$10$...`, `$2y$10$...` literal strings (60-char fixed fakes), each absent from the log and replaced by `[REDACTED]`. Fails today for the same reason.
- `TestLogSQL_DoesNotMutateCallerArgs`: pass `args := []any{hash}` via `h.logSQL("q $1", args...)`; assert `args[0]` still equals the hash afterward (guards the real query args). Passes today; keep with the red set as a guard on the new code.
- `TestLogSQL_RedactsInsideTx`: `h.beginTx`, `tx.logFn("INSERT ... $1", hash)` (or `tx.ExecContext` is not usable on the fake driver); assert redacted, covering the `txLogger` path. Fails today.

### 4. Manual-only
- With `DEBUG_MODE=true`, change a user's password in Settings and create a user; confirm the console `[SQL]` lines show `[REDACTED]` for the hash and other args unchanged, and the login with the new password still works.

## Open questions
- None.
