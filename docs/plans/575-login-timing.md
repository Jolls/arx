# #575 Login timing: dummy bcrypt compare on the no-row path

Branch: same branch as #573 (implemented after it). Edits confined to the no-row branch, the compare call, the doc comment, and one new const + var.

## File changes

### `internal/auth/auth.go`
1. Add, directly above the `Authenticate` doc comment:
```go
// dummyHash is a bcrypt hash (cost bcrypt.DefaultCost) of a throwaway password. Authenticate
// compares against it when no active user matches, so unknown/inactive usernames cost the same
// bcrypt time as known ones (#575).
const dummyHash = "$2a$10$m0eElhN9d/m8wq4Ij2mn2.oVPgPwene8rngZ2XkO3PWw2nk3WpSeC"

// compareHash is swapped in tests to observe the compare.
var compareHash = bcrypt.CompareHashAndPassword
```
2. Replace the `Authenticate` doc comment's last sentence ("An unknown username returns without a bcrypt compare.") with: "An unknown or inactive username still runs a bcrypt compare against dummyHash, so login timing does not reveal whether a username exists (#575)."
3. In `Authenticate`, no-row branch becomes:
```go
	if errors.Is(err, sql.ErrNoRows) {
		compareHash([]byte(dummyHash), []byte(password))
		return nil, nil
	}
```
4. Change `bcrypt.CompareHashAndPassword([]byte(r.PasswordHash), []byte(password)) != nil` to `compareHash([]byte(r.PasswordHash), []byte(password)) != nil`.
   Do not touch loginUser, the query, the DB-error branch, or anything #573 added.

### `internal/auth/auth_test.go`
Add imports `"database/sql/driver"`, `"errors"`, `"io"` (and `"golang.org/x/crypto/bcrypt"` for the characterization test). Add a minimal fake driver (test seam; no new dependency):
- `type fakeDriver struct{ rows [][]driver.Value }` implementing `driver.Driver`; `Open` returns a `fakeConn`. `fakeConn` implements `Prepare` (returns `fakeStmt`), `Close`, `Begin` (return error). `fakeStmt`: `Close`, `NumInput() int { return -1 }`, `Exec` (error), `Query` returns `fakeRows` over `rows`. `fakeRows`: `Columns()` returns the columns of `GetActiveUserByUsername` as currently generated, in order (read `internal/dbq/auth.sql.go` at implementation time, since #573 may add columns); `Next(dest)` returns `io.EOF` when exhausted, else copies the row; `Close`.
- Helper `fakeService(t, rows [][]driver.Value) *Service`: `sql.Register` is global and panics on a duplicate name, so register once per name via a unique name (`fmt.Sprintf("fakeauth-%s", t.Name())` is NOT valid for subtests; use a package-level `atomic` counter), `sql.Open(name, "")`, `t.Cleanup(db.Close)`, return `New(db)`.
- Helper `stubCompare(t) *int`: saves `compareHash`, replaces it with a wrapper that increments a counter and delegates to the original, restores in `t.Cleanup`. Tests using it must not use `t.Parallel()`.

## Test plan

### 1. Coverage audit
- `internal/auth/auth_test.go` `TestAuthenticate_DBErrorReturnsError`: DB error path only.
- `arx_go/auth_settings_integration_test.go` `TestIntegration_AuthAuthenticate` (subtests correct / wrong password / unknown user / inactive): all return-value paths against live DB (build tag `integration`, not in default run).
- No unit-level coverage of the no-row, wrong-password, or success paths.

### 2. Characterization tests (must pass on unchanged code)
In `auth_test.go`, using `fakeService`:
- `TestAuthenticate_NoRowReturnsNilNil`: zero rows -> `(nil, nil)`.
- `TestAuthenticate_WrongPasswordReturnsNilNil`: one row with `PasswordHash` = `bcrypt.GenerateFromPassword("right", bcrypt.MinCost)`, password "wrong" -> `(nil, nil)`.
- `TestAuthenticate_SuccessReturnsLoginUser`: same row, password "right" -> non-nil user with the row's ID/Username/DisplayName/DefaultRoute, nil error.
(Inactive == no-row at the query level, so it is covered by the no-row test; DB error stays covered by the existing test.)

### 3. Red tests
- `TestAuthenticate_NoRowRunsDummyCompare`: `stubCompare`, zero rows, call `Authenticate`; assert counter == 1, and that the hash passed was `dummyHash` (capture it in the wrapper), and result is `(nil, nil)`. Fails today: no compare runs on the no-row path (counter 0; `dummyHash` and `compareHash` also don't exist, so it fails to compile until the seam is added).
- `TestAuthenticate_KnownUserRunsOneCompare`: `stubCompare`, one row, wrong password; assert counter == 1 (guards against double compare). Passes after the seam exists; fails to compile today.
- `TestDummyHashIsDefaultCost`: `bcrypt.Cost([]byte(dummyHash))` == `bcrypt.DefaultCost`. Fails today (symbol absent); guards against a future cost bump going stale.

### 4. Manual-only
- None (timing is not asserted; compare is verified deterministically).

## Verify
`go build ./... && go vet ./... && go test ./internal/auth/...`; integration test unchanged (return values unchanged), run per CLAUDE.md pre-commit step 2 against the local container.
Changelog: one `### Security` bullet under the branch's version entry, linking #575.
