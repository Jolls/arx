# #573 End a user's sessions on admin password reset / deactivation (session epoch)

Fixed decisions:
- `users.session_epoch INTEGER NOT NULL DEFAULT 0`, an integer counter. Additive: no `schema_version` bump (`ExpectedSchemaVersion` stays `"14"`).
- Session value key `"session_epoch"`, Go type `int`. The gorilla `CookieStore` gob-encodes `sess.Values`; `user_id` is already stored as `int` and read back as `.(int)` (`arx_go/auth.go` `withUser`), so `int` round-trips the same way. A missing key reads as 0 via `epoch, _ := sess.Values["session_epoch"].(int)`.
- The reset bumps the epoch in the same `UPDATE` as the hash and returns it with `RETURNING session_epoch` (one statement, no extra round trip for the self-reset re-stamp).
- `ToggleUserActive` bumps the epoch on **every** toggle (both directions), in the same `UPDATE`. That's one unconditional expression, and an inactive user can't hold a live session (`GetActiveUserByID` filters `is_active`, login is refused), so a bump on reactivation ends nothing that's still alive.
- Self-reset re-stamps only `session_epoch` on the acting session: it doesn't call `saveSessionUser`, so there's no CSRF rotation and no `last_activity` reset.
- Epoch mismatch in `withUser` works like the idle-timeout path: delete `user_id`, `sess.Save`, return `(r, nil)`.
- **Added after `/code-review high`:** a cookie epoch *greater* than the cached user's means the cache is the stale side (a login or self-reset after the entry was filled, possibly in another `Arx.exe`). `withUser` evicts the entry and re-reads synchronously (`cachedUserByID(…, false)`) before comparing. A cookie epoch lower than the cache's always logs out without a lookup. Tests: `TestWithUser_CookieNewerThanCacheRereads` (unit; replaces the table's "cookie newer than user" case) and `TestIntegration_ReloginAfterRemoteBump_NotRejectedByStaleCache`.
- Cache bound (a fact, no change): each user runs their own `Arx.exe` on 127.0.0.1. `invalidateUserCache` only clears the cache of the process that handled the reset or toggle. In another process (for example the target's own exe) the old entry lives until `userCacheTTL` (60 s), then one GET may be served stale while the background refresh runs. Sign-out there takes effect within about 60 s plus one GET, the same bound deactivation has today (#290 split unchanged).
- **Resolved decision (owner, 2026-12-21):** accept the ~60 s cross-process bound above; no per-request DB check. Issue #573's criterion was reworded to "next request … within the same running app; other copies within the cache lifetime (~60 s) plus one page load".
- `Authenticate` is not edited: the epoch reaches the login user through `loginUser`, so #575's later edit to `Authenticate` doesn't conflict.

## File changes

1. **`SQL/migrations/20261221120000_573_users_session_epoch.sql`** (new):
   ```sql
   -- Session epoch (#573): users.session_epoch is stamped into the session cookie at login. An admin
   -- password reset or an active/inactive toggle increments it, and a cookie carrying an older epoch is
   -- treated as logged out. Existing rows get 0, which matches cookies from before this change (they
   -- carry no epoch and read as 0), so nobody is signed out by the upgrade itself.
   --
   -- Not breaking (no schema_version bump): additive NOT NULL column with a default; an older binary ignores it.
   -- Idempotent (ADD COLUMN IF NOT EXISTS).

   -- +goose Up
   -- +goose StatementBegin

   ALTER TABLE users ADD COLUMN IF NOT EXISTS session_epoch INTEGER NOT NULL DEFAULT 0;

   -- +goose StatementEnd
   ```
   The file must end with `-- +goose StatementEnd` as its last line.

2. **`SQL/migrations/checksums.txt`**: append the output of `sha256sum --text SQL/migrations/20261221120000_573_users_session_epoch.sql`, with the path cut down to the bare filename (format `<hash>  <filename>`, as in the existing lines). Run the command from Git Bash after the file is final. `.gitattributes` keeps it LF.

3. **`SQL/users.sql`**: after the `timezone` line, add:
   ```sql
       session_epoch INTEGER      NOT NULL DEFAULT 0,      -- incremented by admin password reset / toggle-active; sessions stamped with an older value are logged out (#573).
   ```

4. **`SQL/seed_test_data.sql`** users block (around line 182):
   - Add a comment line after the `#847` comment: `    -- Both users start at session_epoch 0 (#573).`
   - Add `session_epoch` to the `INSERT INTO users (...)` column list right after `timezone`, and `0` after `'America/Los_Angeles'` in both value rows (8001, 8002).

5. **`SQL/SCHEMA.md`** `users` row in the table reference (line ~263): add this before the closing ` |`, after the `timezone` sentence and before "The app sets the `arx.username`…":
   `` `session_epoch` (NOT NULL, default 0) = session generation counter (issue #573). Login stamps it into the `arx-session` cookie. An admin password reset (Settings → Users) and every active/inactive toggle increment it, and a session whose stamped value differs is treated as logged out, so a reset ends the user's existing sessions and reactivation doesn't revive old ones. A cookie from before #573 carries no epoch and reads as 0. An admin resetting their own password keeps the session they did it from (re-stamped). ``

6. **`SQL/schema_diagram.md`** `users` entity (line ~393): after `varchar timezone` add `        int     session_epoch`.

7. **`internal/auth/auth.sql`**:
   - Header comment, lines 1-2: replace the text `Sessions and CSRF live` / `-- in the signed cookie, not the DB, so this is the whole auth data layer.` with `Sessions and CSRF live` / `-- in the signed cookie; users.session_epoch (#573) lets a reset or deactivation end them.` (`Sessions and CSRF live` stays at the end of line 1, and only line 2's text changes.)
   - `GetActiveUserByID`: append `, session_epoch` after `timezone` in the SELECT list.
   - `GetActiveUserByUsername`: append `, session_epoch` after `COALESCE(default_route, '') AS default_route`.
   - Replace `SetUserPassword` with:
     ```sql
     -- name: SetUserPassword :one
     UPDATE users SET password_hash = sqlc.arg(password_hash), session_epoch = session_epoch + 1, updated_at = CURRENT_TIMESTAMP
     WHERE id = sqlc.arg(id)::int
     RETURNING session_epoch;
     ```
   - Replace `ToggleUserActive` with:
     ```sql
     -- name: ToggleUserActive :exec
     UPDATE users SET is_active = NOT is_active, session_epoch = session_epoch + 1, updated_at = CURRENT_TIMESTAMP WHERE id = sqlc.arg(id)::int;
     ```

8. **`internal/dbq`**: run `sqlc generate` from the repo root (`~/go/bin/sqlc`). Expected: `GetActiveUserByIDRow.SessionEpoch int`, `GetActiveUserByUsernameRow.SessionEpoch int`, and `SetUserPassword(ctx, SetUserPasswordParams) (int, error)`. Commit the regenerated files.

9. **`internal/auth/auth.go`**:
   - `User` struct: add after `Timezone`:
     ```go
     // SessionEpoch is users.session_epoch (#573): an admin password reset or toggle-active increments
     // it, and a session cookie stamped with a different value is logged out.
     SessionEpoch int
     ```
   - `ByID`: add `SessionEpoch: r.SessionEpoch` to the returned `User` literal.
   - `loginUser`: add `SessionEpoch: r.SessionEpoch` to the `User` literal. Change its doc comment to `// loginUser maps a GetActiveUserByUsername row to a User with only the login fields (and SessionEpoch, #573) filled.` Don't edit `ByUsername` or `Authenticate`.
   - Replace `SetPassword` with:
     ```go
     // SetPassword hashes password (bcrypt, DefaultCost), stores it and increments session_epoch, which
     // ends the user's existing sessions (#573). It returns the new epoch. A password bcrypt refuses (over
     // 72 bytes) returns its error and updates nothing. An unknown id updates nothing and returns (0, nil).
     func (s *Service) SetPassword(ctx context.Context, id int, password string) (int, error) {
     	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
     	if err != nil {
     		return 0, err
     	}
     	epoch, err := s.q.SetUserPassword(ctx, dbq.SetUserPasswordParams{PasswordHash: string(hash), ID: id})
     	if errors.Is(err, sql.ErrNoRows) {
     		return 0, nil
     	}
     	return epoch, err
     }
     ```
   - Above `ToggleActive`, after the existing `// The toggles flip one flag…` line, add: `// ToggleActive also increments session_epoch (either direction), so reactivating a user doesn't revive sessions from before the deactivation (#573).`

10. **`arx_go/auth.go`**:
    - `invalidateUserCache` doc: change `(is_active, can_approve_po, can_approve_records)` to `(is_active, can_approve_po, can_approve_records, session_epoch)`.
    - `withUser` doc: append the sentence `A session whose stamped epoch differs from the user's session_epoch (bumped by a password reset or toggle-active, #573) is also treated as logged out.`
    - `withUser`: right after the `if err != nil || u == nil { return r, nil }` block, insert:
      ```go
      	// A cookie from before #573 has no epoch and reads as 0.
      	if epoch, _ := sess.Values["session_epoch"].(int); epoch != u.SessionEpoch {
      		delete(sess.Values, "user_id")
      		sess.Save(r, w)
      		return r, nil
      	}
      ```
    - `saveSessionUser`: after the `user_id` line add `	sess.Values["session_epoch"] = u.SessionEpoch // the epoch this session is valid under (#573)`.
    - `SettingsUsersResetPassword`: replace the `SetPassword` call block through the final redirect with:
      ```go
      	epoch, err := h.users().SetPassword(r.Context(), id, password)
      	if err != nil {
      		http.Redirect(w, r, "/settings?tab=users&error=could+not+reset+password", http.StatusSeeOther)
      		return
      	}
      	h.invalidateUserCache(id)
      	// Resetting your own password keeps this session, re-stamped with the new epoch; your other sessions end (#573).
      	if cu := h.currentUser(r); cu != nil && cu.ID == id {
      		sess := h.session(r)
      		sess.Values["session_epoch"] = epoch
      		sess.Save(r, w)
      	}
      	http.Redirect(w, r, "/settings?tab=users", http.StatusSeeOther)
      ```
    - `toggleUser` / `SettingsUsersToggleActive`: no change (they already call `invalidateUserCache` after a successful flip).

11. **`CHANGELOG.md`**: new top entry `## [0.8.164] - 2026-12-21`, `### Security`:
    `- An admin password reset now signs the user out of every existing session (an admin resetting their own password stays signed in where they did it), and deactivating then reactivating a user no longer revives their old sessions ([#573](https://github.com/Jolls/arx/issues/573))`
    (#575 adds its line to this same entry later on the branch.)

No change to `SQL/build_schema.sh` or `sqlc.yaml` (the table is already listed), to `ROADMAP.md`, or to `RELEASE_NOTES.md`.

## Verify
1. `sqlc generate`, then `go build ./... && go vet ./... && go test ./...` from the repo root. This also runs `TestMigrationsGooseFormat`/`TestMigrationChecksums`.
2. Integration on the local container: `docker compose -f SQL/compose.yml up -d --wait db` (it loads the edited `SQL/users.sql`, so the column exists), then `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration ./arx_go/...`, then `down`.
3. ArxDev needs the migration applied (`go run ./arx_go/cmd/migrate up`, ArxDev only, per CLAUDE.md rules) before the app or integration tests run against it. No reseed is needed: `DEFAULT 0` fills the existing rows.

## Test plan

### 1. Coverage audit
- `cachedUserByID` / `refreshUserAsync` / `invalidateUserCache`, all unit tests in `arx_go/auth_test.go`: `TestCachedUserByID_ReturnsFreshEntryWithoutDB`, `_StaleGETReturnsImmediatelyAndRefreshes`, `_ExpiredMutatingRequestLooksUpSynchronously`, `_NoEntryLooksUpSynchronouslyEvenForGET`, `_RefreshOfInactiveUserEvictsEntry`, `_RefreshErrorKeepsStaleEntryAndRetries`, `_ConcurrentStaleGETsTriggerOneRefresh`, `_RefreshResultDroppedAfterInvalidation`, `TestInvalidateUserCache_RemovesEntry`. These pin the #290 split; the change doesn't touch these functions.
- `withUser`, unit tests in `arx_go/middleware_test.go`: `TestWithUser_IdleTimeoutLogsOut`, `TestWithUser_ActiveSessionProceeds`. The latter seeds a cookie with no `session_epoch` against a cached user with epoch 0, so it already exercises the pre-upgrade path and must keep passing. `TestRequireAuth_*` tests in the same file reach `withUser` through the middleware.
- `Logout`: `TestLogout_ClearsSessionAndRedirects` (`arx_go/auth_test.go`).
- `LoginPost`: unit `TestLoginPost_DBErrorDoesNotLeakConnectionDetails`, `TestLoginPost_RedirectsToSettingsWhenNoDB`, `TestLoginPost_BadFormData`; integration (`arx_go/auth_settings_integration_test.go`) `TestIntegration_LoginPost_ValidCredentials`, `_InvalidPassword`, `_UnknownUsername`, `TestIntegration_AuthLoginPost_InactiveUserRefused`, `_LockoutAndReset`, `_MalformedHashRefused`, `_LandsOnDefaultRoute`. None checks session contents.
- `ByID`/`ByUsername`/`Authenticate`: `TestIntegration_AuthUserByID_FieldsAndInactive`, `TestIntegration_AuthUserByUsername`, `TestIntegration_AuthAuthenticate`, `TestIntegration_UserPODefaults`; unit `TestAuthenticate_DBErrorReturnsError` (`internal/auth/auth_test.go`).
- `SettingsUsersResetPassword`: integration `TestIntegration_SettingsUsersResetPassword_Success`, `_EmptyPassword`, `_TooLongPassword`, `TestIntegration_AuthUserUpdates_BumpUpdatedAtAndTargetOneRow` (reset still bumps `updated_at` on the target only), `TestIntegration_AuthToggle_MissingUserIsSilentSuccess` (reset of an unknown id must still redirect to `/settings?tab=users`; this pins the `sql.ErrNoRows` → `(0, nil)` mapping the new `:one` query needs); unit `nonparts_request_test.go` bad-id case.
- `toggleUser` / `SettingsUsersToggleActive`: unit `TestToggleUser_Behaviour` (`arx_go/admin_toggle_char_test.go`); integration `TestIntegration_SettingsUsersToggleActive_Success`, `TestIntegration_AuthToggle_InvalidatesCache`, `TestIntegration_AuthToggle_MissingUserIsSilentSuccess`, `TestIntegration_SettingsUsersToggle_SelfGuard`.
- `saveSessionUser`: no direct test.
- Session-epoch behaviour: none.

### 2. Characterization tests (pass on unchanged code)
Unit, in `arx_go/auth_test.go`. Add this helper there (the new unit tests use it):
```go
// sessionCookies saves vals into a fresh session and returns the cookies to replay.
func sessionCookies(t *testing.T, h *Handler, vals map[string]any) []*http.Cookie
```
It builds a request, `h.session(req)`, sets each value, `Save`s to a recorder, and returns `rec.Result().Cookies()`.

- `TestWithUser_CookieWithoutEpochProceeds`: `testHandlerWithDB()`, cache `{ID: 7}` (epoch 0, fresh). Cookie with `user_id: 7`, `last_activity: time.Now().Unix()` and no `session_epoch`. GET through `h.withUser`; assert `u != nil && u.ID == 7`. Covers the acceptance criterion "a pre-upgrade cookie still works while the epoch is 0".
- `TestSettingsUsersResetPassword_FailureKeepsCacheAndSession`: `closedDBHandler()`, caller `&User{ID: 5, IsAdmin: true}` on the context. For target 5 (self) and 6: cache a fresh entry for the target, POST form `password=new-pw` (`Content-Type: application/x-www-form-urlencoded`), `SetPathValue("userID", …)`. Assert 303 to `/settings?tab=users&error=could+not+reset+password`, the cache entry is still present, and `len(rec.Result().Cookies()) == 0`. This pins that a failed reset neither evicts nor re-stamps.

No characterization test locks in the bug.

### 3. Red tests
Unit tests (`arx_go/auth_test.go`, no DB, cache seeded directly). Today they fail to **compile** because `User.SessionEpoch` doesn't exist. With only the field added they fail at runtime as noted.
- `TestWithUser_EpochMismatchLogsOut`: `testHandlerWithDB()`. Table of `(cookieEpoch, setCookieEpoch bool, cachedEpoch, wantUser bool)`:
  - no cookie epoch / cached 1 → logged out
  - 1 / 2 → logged out
  - 2 / 1 → logged out
  - 3 / 3 → proceeds

  Cookie `user_id: 7`, `last_activity: now`. For logged-out cases assert `u == nil`, `r2 == req`, and that replaying `rec`'s cookie shows `user_id` gone. For the match case assert `u.ID == 7`. Fails today because `withUser` has no epoch check, so mismatches return the user.
- `TestSaveSessionUser_StampsEpoch`: `testHandler()`. `h.saveSessionUser(rec, req, &User{ID: 7, SessionEpoch: 3})`; replay the cookie; assert `Values["session_epoch"].(int) == 3` with `ok == true` (which also proves the gob `int` round-trip). Fails today because nothing is stamped.

Integration tests (`//go:build integration`, `arx_go/auth_settings_integration_test.go`, DB via `liveHandler(t)`, fixture users via the existing `seedUser`). Add two helpers to that file:
```go
// loginCookies signs username in through LoginPost and returns the session cookies (fails unless 303 + a cookie).
func loginCookies(t *testing.T, h *Handler, username, password string) []*http.Cookie
// sessionUser replays cookies on a GET through withUser, the way RequireAuth resolves a session.
func sessionUser(h *Handler, cookies []*http.Cookie) *User
```
`loginCookies` needs the username, so `seedUser`'s generated name must be readable. In these tests, read it back with `userField[string](t, h, "username", id)`.

Today every one fails because `session_epoch` doesn't exist in the DDL. Each one's behavioural reason follows.
- `TestIntegration_LoginPost_StampsSessionEpoch`: `seedUser(…, "itest-epoch-login-", "pw-epoch")`, `repExec(UPDATE users SET session_epoch=4 WHERE id=$1)`, `loginCookies`, decode with `h.session(req with cookies)`, assert `session_epoch == 4`. Fails because login doesn't stamp.
- `TestIntegration_ResetPassword_EndsOtherSession`: seed user, then `loginCookies`. Assert `sessionUser` is non-nil, which also caches the user, and assert `h.userCache[id]` is present. Then the admin reset: `h.SettingsUsersResetPassword(rec, withUserID(adminCtx(postForm(".../password", {password: new-pw})), id))`, `assertRedirect(t, rec, "/settings?tab=users")`. Assert `userField[int](…, "session_epoch", id) == 1`, the cache entry is gone, and `sessionUser(h, cookies) == nil`. Fails because the reset leaves the fresh cache entry in place and there's no epoch check, so the old cookie still resolves.
- `TestIntegration_ResetPassword_SelfKeepsActingSession`: seed user X, then `cookies := loginCookies`. Build `postForm(".../password", {password: new-pw})` with `cookies` added and run `r2, u := h.withUser(rec, req)`; assert `u.ID == X`. Then call `h.SettingsUsersResetPassword(rec, withUserID(r2, X))` and `assertRedirect(…, "/settings?tab=users")`. Assert `len(rec.Result().Cookies()) == 1` (`withUser` writes none on a fresh login), `sessionUser(h, rec.Result().Cookies()).ID == X`, and `sessionUser(h, cookies) == nil`. Fails because the handler writes no cookie and the old cookie stays valid.
- `TestIntegration_DeactivateReactivate_DoesNotReviveSession`: seed user, `loginCookies`, assert `sessionUser` non-nil. Admin `SettingsUsersToggleActive` (`withUserID(adminCtx(postForm(".../toggle-active", {})), id)`); assert `sessionUser == nil` (already true today). Toggle again; assert `is_active` is true, `session_epoch == 2`, and `sessionUser(h, cookies) == nil`. Fails because reactivation revives the cookie.

No new seed rows: every test creates its own fixture user via `seedUser` (cleaned up with `t.Cleanup`).

### 4. Manual-only
- Two browsers (normal + private window) on one `Arx.exe`. Sign in as `tester` in browser 1. In browser 2 as `admin`, reset tester's password, then reload browser 1: you get the login page. The new password works and the old one fails.
- As admin in browser 2, reset admin's own password: browser 2 stays signed in. Browser 1, if signed in as admin, is signed out on its next reload.
- Deactivate then reactivate tester while browser 1 holds a tester session: browser 1 stays signed out, and tester can sign in again.
- Upgrade check: a session signed in before installing this build and applying the migration stays signed in afterward.
- Cross-process (optional): if the target runs their own `Arx.exe`, sign-out happens within about 60 s (`userCacheTTL`) plus one page load.
