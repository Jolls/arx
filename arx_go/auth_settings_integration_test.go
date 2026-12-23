//go:build integration

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"arx/internal/settings"
)

// Characterization tests for the auth + settings handlers (#251, #247, #224): gaps the older
// integration tests left, written against the pre-sqlc code. Fixture users/companies/contacts are
// committed rows removed with t.Cleanup; seeded users 8001/8002 are only read.

// asUser puts u on req's context, the shape RequireAuth injects.
func asUser(req *http.Request, u *User) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), ctxUserKey, u))
}

// authUser inserts a user row (committed) and returns its id. defaultRoute/accent may be nil.
func authUser(t *testing.T, h *Handler, username string, active bool, defaultRoute, accent *string) int {
	t.Helper()
	return repInsert(t, h, `INSERT INTO users (username, display_name, password_hash, is_active, default_route, accent_color)
		VALUES ($1, 'Auth Fixture', $2, $3, $4, $5) RETURNING id`,
		[]any{username, "hash-" + username, active, defaultRoute, accent},
		`DELETE FROM users WHERE id=$1`)
}

func userField[T any](t *testing.T, h *Handler, col string, id int) T {
	t.Helper()
	var v T
	if err := h.queryRowContext(context.Background(), fmt.Sprintf(`SELECT %s FROM users WHERE id=$1`, col), id).Scan(&v); err != nil {
		t.Fatalf("read users.%s: %v", col, err)
	}
	return v
}

func TestIntegration_AuthUserByID_FieldsAndInactive(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	u, err := h.userByID(ctx, 8001)
	if err != nil || u == nil {
		t.Fatalf("userByID(8001) = %v, %v", u, err)
	}
	if u.Username != "admin" || u.DisplayName != "Admin User" || !u.CanApprovePO || !u.CanApproveRecords || !u.IsAdmin ||
		u.AccentColor == "" || u.Timezone != "America/Los_Angeles" || u.DefaultPOContactID != 2005 || u.DefaultPOReceiverID != 1003 {
		t.Errorf("userByID(8001) = %+v (ArxDev may need reseeding)", *u)
	}

	un := smokeUniq("auth-null")
	nullID := authUser(t, h, un, true, nil, nil)
	nu, err := h.userByID(ctx, nullID)
	if err != nil || nu == nil {
		t.Fatalf("userByID(null fixture) = %v, %v", nu, err)
	}
	if nu.AccentColor != "" || nu.DefaultRoute != "" || nu.DefaultPOContactID != 0 || nu.DefaultPOReceiverID != 0 ||
		nu.Timezone != "America/Los_Angeles" || nu.CanApprovePO || nu.CanApproveRecords || nu.IsAdmin {
		t.Errorf("NULL-column user = %+v, want zero prefs and DDL-default timezone", *nu)
	}

	inactiveID := authUser(t, h, smokeUniq("auth-off"), false, nil, nil)
	if got, err := h.userByID(ctx, inactiveID); got != nil || err != nil {
		t.Errorf("userByID(inactive) = %v, %v, want nil, nil", got, err)
	}
	if got, err := h.userByID(ctx, 987654321); got != nil || err != nil {
		t.Errorf("userByID(missing) = %v, %v, want nil, nil", got, err)
	}
}

func TestIntegration_AuthUserByUsername(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	route := "/pos"
	name := smokeUniq("auth-un")
	id := authUser(t, h, name, true, &route, nil)
	u, err := h.userByUsername(ctx, name)
	if err != nil || u == nil {
		t.Fatalf("userByUsername = %v, %v", u, err)
	}
	if u.ID != id || u.Username != name || u.DisplayName != "Auth Fixture" || u.DefaultRoute != "/pos" {
		t.Errorf("userByUsername = %+v", *u)
	}

	nullName := smokeUniq("auth-unnull")
	authUser(t, h, nullName, true, nil, nil)
	if u, err := h.userByUsername(ctx, nullName); err != nil || u == nil || u.DefaultRoute != "" {
		t.Errorf("NULL default_route: %v, %v, want DefaultRoute \"\"", u, err)
	}

	offName := smokeUniq("auth-unoff")
	authUser(t, h, offName, false, nil, nil)
	if u, err := h.userByUsername(ctx, offName); u != nil || err != nil {
		t.Errorf("inactive userByUsername = %v, %v, want nil", u, err)
	}
	// Username match is exact (case-sensitive), which the login throttle key does not mirror.
	if u, err := h.userByUsername(ctx, strings.ToUpper(name)); u != nil || err != nil {
		t.Errorf("uppercased username matched: %v, %v", u, err)
	}
}

// Authenticate returns the login user only for an active user with the right
// password; every other case is (nil, nil), not an error (#513).
func TestIntegration_AuthAuthenticate(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	name := smokeUniq("auth-authn")
	if err := h.createUser(ctx, name, "Authn", "right-pw", false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { smokeExec(ctx, h, `DELETE FROM users WHERE username=$1`, name) })
	var id int
	if err := h.queryRowContext(ctx, `SELECT id FROM users WHERE username=$1`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}

	t.Run("correct", func(t *testing.T) {
		u, err := h.users().Authenticate(ctx, name, "right-pw")
		if err != nil || u == nil {
			t.Fatalf("Authenticate = %v, %v", u, err)
		}
		if u.ID != id || u.Username != name || u.DisplayName != "Authn" || u.DefaultRoute != "" {
			t.Errorf("Authenticate = %+v", *u)
		}
	})
	refused := func(t *testing.T, username, password string) {
		t.Helper()
		if u, err := h.users().Authenticate(ctx, username, password); u != nil || err != nil {
			t.Errorf("Authenticate(%q) = %v, %v; want nil, nil", username, u, err)
		}
	}
	t.Run("wrong password", func(t *testing.T) { refused(t, name, "wrong-pw") })
	t.Run("unknown user", func(t *testing.T) { refused(t, smokeUniq("authn-missing"), "right-pw") })
	t.Run("inactive", func(t *testing.T) { // last: deactivates the fixture user
		repExec(t, h, `UPDATE users SET is_active=FALSE WHERE id=$1`, id)
		refused(t, name, "right-pw")
	})
}

func TestIntegration_AuthLoginPost_InactiveUserRefused(t *testing.T) {
	h := liveHandler(t)
	name := smokeUniq("auth-login-off")
	if err := h.createUser(context.Background(), name, "Off", "pw-12345", false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { smokeExec(context.Background(), h, `DELETE FROM users WHERE username=$1`, name) })
	repExec(t, h, `UPDATE users SET is_active=FALSE WHERE username=$1`, name)

	rec := httptest.NewRecorder()
	h.LoginPost(rec, postForm("/login", url.Values{"username": {name}, "password": {"pw-12345"}}))
	assertStatus(t, "LoginPost(inactive)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/login?error=invalid+username+or+password" {
		t.Errorf("Location = %q", loc)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Error("session cookie set for an inactive user")
	}
}

// LoginPost's throttle end to end (#513): failures below the cap still get the
// invalid-credentials error and a success clears the count; at the cap even the
// right password is refused with the lockout error.
func TestIntegration_AuthLoginPost_LockoutAndReset(t *testing.T) {
	h := liveHandler(t)
	name := smokeUniq("auth-lockout")
	if err := h.createUser(context.Background(), name, "Lockout", "right-pw", false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { smokeExec(context.Background(), h, `DELETE FROM users WHERE username=$1`, name) })

	login := func(pw string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.LoginPost(rec, postForm("/login", url.Values{"username": {name}, "password": {pw}}))
		assertStatus(t, "LoginPost", rec, http.StatusSeeOther)
		return rec
	}

	for i := 0; i < loginMaxFails-1; i++ {
		if loc := login("wrong-pw").Header().Get("Location"); loc != "/login?error=invalid+username+or+password" {
			t.Fatalf("fail %d: Location = %q", i+1, loc)
		}
	}
	if loc := login("right-pw").Header().Get("Location"); loc != "/parts" {
		t.Fatalf("login below the cap: Location = %q, want /parts", loc)
	}
	h.loginMu.Lock()
	_, tracked := h.loginAttempts[strings.ToLower(name)]
	h.loginMu.Unlock()
	if tracked {
		t.Error("fail count not cleared by a successful login")
	}

	for i := 0; i < loginMaxFails; i++ {
		login("wrong-pw")
	}
	rec := login("right-pw")
	if loc := rec.Header().Get("Location"); loc != "/login?error=too+many+attempts,+try+again+shortly" {
		t.Errorf("locked-out login: Location = %q", loc)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Error("session cookie set for a locked-out login")
	}
}

// A stored hash bcrypt can't parse is bad credentials, not a 500 (#513).
func TestIntegration_AuthLoginPost_MalformedHashRefused(t *testing.T) {
	h := liveHandler(t)
	name := smokeUniq("auth-badhash")
	authUser(t, h, name, true, nil, nil) // stores the non-bcrypt "hash-"+name

	rec := httptest.NewRecorder()
	h.LoginPost(rec, postForm("/login", url.Values{"username": {name}, "password": {"hash-" + name}}))
	assertStatus(t, "LoginPost(malformed hash)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/login?error=invalid+username+or+password" {
		t.Errorf("Location = %q", loc)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Error("session cookie set for a malformed stored hash")
	}
}

// A password bcrypt refuses (over 72 bytes) fails the create with the usual
// error and inserts nothing (#513).
func TestIntegration_SettingsUsersCreate_TooLongPassword(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	name := smokeUniq("auth-create-long")
	t.Cleanup(func() { smokeExec(ctx, h, `DELETE FROM users WHERE username=$1`, name) })

	rec := httptest.NewRecorder()
	h.SettingsUsersCreate(rec, adminCtx(postForm("/settings/users", url.Values{
		"username": {name}, "display_name": {"Too Long"}, "password": {strings.Repeat("x", 73)},
	})))
	assertStatus(t, "SettingsUsersCreate(too long)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/settings?tab=users&error=could+not+create+user" {
		t.Errorf("Location = %q", loc)
	}
	var n int
	if err := h.queryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE username=$1`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d users rows inserted, want 0", n)
	}
}

func TestIntegration_AuthLoginPost_LandsOnDefaultRoute(t *testing.T) {
	h := liveHandler(t)
	name := smokeUniq("auth-login-route")
	if err := h.createUser(context.Background(), name, "Route", "pw-12345", false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { smokeExec(context.Background(), h, `DELETE FROM users WHERE username=$1`, name) })
	repExec(t, h, `UPDATE users SET default_route='/reports' WHERE username=$1`, name)

	rec := httptest.NewRecorder()
	h.LoginPost(rec, postForm("/login", url.Values{"username": {name}, "password": {"pw-12345"}}))
	if loc := rec.Header().Get("Location"); loc != "/reports" {
		t.Errorf("Location = %q, want /reports", loc)
	}
}

func TestIntegration_AuthUserCountAndList(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	before, err := h.userCount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	prefix := smokeUniq("auth-list")
	aID := authUser(t, h, prefix+"-b", true, nil, nil)
	offID := authUser(t, h, prefix+"-a", false, nil, nil)
	after, err := h.userCount(ctx)
	if err != nil || after != before+1 {
		t.Errorf("userCount %d -> %d (err %v), want +1: only the active fixture counts", before, after, err)
	}

	list, err := h.listUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mine []map[string]any
	for _, r := range list {
		if strings.HasPrefix(r["Username"].(string), prefix) {
			mine = append(mine, r)
		}
	}
	if len(mine) != 2 || mine[0]["ID"] != offID || mine[1]["ID"] != aID {
		t.Fatalf("fixture rows = %+v, want [%d(-a inactive) %d(-b)] ordered by username", mine, offID, aID)
	}
	want := map[string]any{"ID": offID, "Username": prefix + "-a", "DisplayName": "Auth Fixture",
		"IsActive": false, "CanApprovePO": false, "CanApproveRecords": false, "IsAdmin": false}
	if !reflect.DeepEqual(mine[0], want) {
		t.Errorf("inactive row = %#v, want %#v", mine[0], want)
	}
}

func TestIntegration_AuthCreateUser_HashAndDuplicate(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	name := smokeUniq("auth-create")
	t.Cleanup(func() { smokeExec(ctx, h, `DELETE FROM users WHERE username=$1`, name) })

	if err := h.createUser(ctx, name, "Created", "s3cret-pw", true); err != nil {
		t.Fatal(err)
	}
	u, err := h.userByUsername(ctx, name)
	if err != nil || u == nil {
		t.Fatalf("lookup: %v, %v", u, err)
	}
	hash := userField[string](t, h, "password_hash", u.ID)
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte("s3cret-pw")) != nil {
		t.Error("stored hash does not verify against the password")
	}
	if strings.Contains(hash, "s3cret-pw") {
		t.Error("stored hash contains the plaintext password")
	}
	if !userField[bool](t, h, "is_admin", u.ID) {
		t.Error("is_admin false, want true (admin arg)")
	}
	if userField[bool](t, h, "can_approve_po", u.ID) || userField[bool](t, h, "can_approve_records", u.ID) {
		t.Error("approver flags set on a new user")
	}
	if err := h.createUser(ctx, name, "Dup", "other", false); err == nil {
		t.Error("duplicate username accepted, want unique-constraint error")
	}
}

func TestIntegration_AuthUserUpdates_BumpUpdatedAtAndTargetOneRow(t *testing.T) {
	h := liveHandler(t)
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	a := authUser(t, h, smokeUniq("auth-upd-a"), true, nil, nil)
	b := authUser(t, h, smokeUniq("auth-upd-b"), true, nil, nil)
	reset := func() {
		repExec(t, h, `UPDATE users SET updated_at=$1 WHERE id IN ($2,$3)`, old, a, b)
	}
	stamp := func(id int) time.Time { return userField[time.Time](t, h, "updated_at", id) }

	// Each user-admin handler bumps updated_at on the target only. Each needs an admin caller (8001).
	type call struct {
		name string
		do   func(id int) *httptest.ResponseRecorder
	}
	mk := func(fn func(http.ResponseWriter, *http.Request), path string, vals url.Values) func(int) *httptest.ResponseRecorder {
		return func(id int) *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			fn(rec, withUserID(adminCtx(postForm(fmt.Sprintf("/settings/users/%d/%s", id, path), vals)), id))
			return rec
		}
	}
	for _, c := range []call{
		{"reset", mk(h.SettingsUsersResetPassword, "password", url.Values{"password": {"new-pw"}})},
		{"toggle-active", mk(h.SettingsUsersToggleActive, "toggle-active", url.Values{})},
		{"toggle-approve", mk(h.SettingsUsersToggleApprove, "toggle-approve", url.Values{})},
		{"toggle-approve-records", mk(h.SettingsUsersToggleApproveRecords, "toggle-approve-records", url.Values{})},
		{"toggle-admin", mk(h.SettingsUsersToggleAdmin, "toggle-admin", url.Values{})},
	} {
		reset()
		rec := c.do(a)
		assertStatus(t, c.name, rec, http.StatusSeeOther)
		if loc := rec.Header().Get("Location"); loc != "/settings?tab=users" {
			t.Errorf("%s: Location = %q", c.name, loc)
		}
		if !stamp(a).After(old) {
			t.Errorf("%s: updated_at not bumped on the target", c.name)
		}
		if !stamp(b).Equal(old) {
			t.Errorf("%s: updated_at changed on an untouched user", c.name)
		}
	}

	// Reset stores a verifying hash.
	reset()
	c := call{"reset", mk(h.SettingsUsersResetPassword, "password", url.Values{"password": {"final-pw"}})}
	c.do(a)
	if bcrypt.CompareHashAndPassword([]byte(userField[string](t, h, "password_hash", a)), []byte("final-pw")) != nil {
		t.Error("reset password hash does not verify")
	}
	if userField[string](t, h, "password_hash", b) != "hash-"+userField[string](t, h, "username", b) {
		t.Error("reset changed another user's hash")
	}
}

func TestIntegration_AuthToggle_MissingUserIsSilentSuccess(t *testing.T) {
	h := liveHandler(t)
	for name, fn := range map[string]func(http.ResponseWriter, *http.Request){
		"active": h.SettingsUsersToggleActive, "approve": h.SettingsUsersToggleApprove,
		"approve-records": h.SettingsUsersToggleApproveRecords, "admin": h.SettingsUsersToggleAdmin,
	} {
		rec := httptest.NewRecorder()
		fn(rec, withUserID(adminCtx(postForm("/settings/users/987654321/x", url.Values{})), 987654321))
		assertStatus(t, name, rec, http.StatusSeeOther)
		if loc := rec.Header().Get("Location"); loc != "/settings?tab=users" {
			t.Errorf("toggle-%s missing user: Location = %q, want success redirect (0 rows updated is not an error)", name, loc)
		}
	}
	rec := httptest.NewRecorder()
	h.SettingsUsersResetPassword(rec, withUserID(adminCtx(postForm("/settings/users/987654321/password", url.Values{"password": {"x"}})), 987654321))
	if loc := rec.Header().Get("Location"); loc != "/settings?tab=users" {
		t.Errorf("reset missing user: Location = %q", loc)
	}
}

// TestIntegration_AuthToggle_InvalidatesCache: every toggle evicts the target's cached
// user after a successful flip (only toggle-active pinned this before #512).
func TestIntegration_AuthToggle_InvalidatesCache(t *testing.T) {
	h := liveHandler(t)
	const id = 987654321 // no such user: the flip updates 0 rows and succeeds
	for name, fn := range map[string]func(http.ResponseWriter, *http.Request){
		"active": h.SettingsUsersToggleActive, "approve": h.SettingsUsersToggleApprove,
		"approve-records": h.SettingsUsersToggleApproveRecords, "admin": h.SettingsUsersToggleAdmin,
	} {
		h.userCache[id] = &userCacheEntry{user: &User{ID: id}, expires: time.Now().Add(time.Minute)}
		rec := httptest.NewRecorder()
		fn(rec, withUserID(adminCtx(postForm("/settings/users/987654321/x", url.Values{})), id))
		assertStatus(t, name, rec, http.StatusSeeOther)
		if _, ok := h.userCache[id]; ok {
			t.Errorf("toggle-%s: cache entry still present after a successful flip", name)
		}
	}
}

func TestIntegration_SettingsPrefs_SaveAndInvalid(t *testing.T) {
	h := liveHandler(t)
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	id := authUser(t, h, smokeUniq("auth-prefs"), true, nil, nil)
	repExec(t, h, `UPDATE users SET updated_at=$1 WHERE id=$2`, old, id)
	me := &User{ID: id}
	// valid: the write happened, so the user cache entry must be dropped; invalid input returns early.
	call := func(fn func(http.ResponseWriter, *http.Request), valid bool, vals url.Values) *httptest.ResponseRecorder {
		h.userCache[id] = &userCacheEntry{user: me, expires: time.Now().Add(time.Minute)}
		rec := httptest.NewRecorder()
		fn(rec, asUser(postForm("/settings/x", vals), me))
		if _, ok := h.userCache[id]; ok == valid {
			t.Errorf("user cache entry kept=%v for valid=%v input", ok, valid)
		}
		return rec
	}

	call(h.SettingsAccentColorSave, true, url.Values{"accent_color": {"teal"}})
	if got := userField[sql.NullString](t, h, "accent_color", id); got.String != "teal" {
		t.Errorf("accent_color = %v, want teal", got)
	}
	call(h.SettingsAccentColorSave, false, url.Values{"accent_color": {"not-a-theme"}})
	if got := userField[sql.NullString](t, h, "accent_color", id); got.String != "teal" {
		t.Errorf("invalid accent changed the value to %v", got)
	}

	call(h.SettingsTimezoneSave, true, url.Values{"timezone": {"America/New_York"}})
	if got := userField[string](t, h, "timezone", id); got != "America/New_York" {
		t.Errorf("timezone = %q", got)
	}
	call(h.SettingsTimezoneSave, false, url.Values{"timezone": {"Mars/Olympus"}})
	if got := userField[string](t, h, "timezone", id); got != "America/New_York" {
		t.Errorf("invalid timezone changed the value to %q", got)
	}

	call(h.SettingsDefaultRouteSave, true, url.Values{"landing_choice": {"/pos"}})
	if got := userField[sql.NullString](t, h, "default_route", id); got.String != "/pos" {
		t.Errorf("default_route = %v, want /pos", got)
	}
	call(h.SettingsDefaultRouteSave, true, url.Values{"landing_choice": {"custom"}, "custom_route": {"http://evil.example/parts?f=1"}})
	if got := userField[sql.NullString](t, h, "default_route", id); got.String != "/parts?f=1" {
		t.Errorf("custom default_route = %v, want /parts?f=1 (host dropped)", got)
	}
	call(h.SettingsDefaultRouteSave, false, url.Values{"landing_choice": {"bogus"}})
	if got := userField[sql.NullString](t, h, "default_route", id); got.String != "/parts?f=1" {
		t.Errorf("invalid landing choice changed the value to %v", got)
	}

	// None of the preference saves touch updated_at.
	if got := userField[time.Time](t, h, "updated_at", id); !got.Equal(old) {
		t.Errorf("preference saves bumped updated_at to %v", got)
	}

	// PO defaults: ids stored, 0 stored as NULL.
	co, _ := repCompany(t, h)
	ct := repInsert(t, h, `INSERT INTO contact (display_name, company_id) VALUES ('Auth Contact', $1) RETURNING id`, []any{co},
		`DELETE FROM contact WHERE id=$1`)
	// The users row references these ids logically only, so clear them before the company/contact go.
	t.Cleanup(func() {
		smokeExec(context.Background(), h, `UPDATE users SET default_po_contact_id=NULL, default_po_receiver_id=NULL WHERE id=$1`, id)
	})
	rec := call(h.SettingsPreferencesSave, true, url.Values{"po_default_contact_id": {fmt.Sprint(ct)}, "po_default_receiver_id": {fmt.Sprint(co)}})
	assertStatus(t, "SettingsPreferencesSave", rec, http.StatusSeeOther)
	if got := userField[sql.NullInt64](t, h, "default_po_contact_id", id); got.Int64 != int64(ct) {
		t.Errorf("default_po_contact_id = %v, want %d", got, ct)
	}
	if got := userField[sql.NullInt64](t, h, "default_po_receiver_id", id); got.Int64 != int64(co) {
		t.Errorf("default_po_receiver_id = %v, want %d", got, co)
	}
	call(h.SettingsPreferencesSave, true, url.Values{"po_default_contact_id": {"0"}, "po_default_receiver_id": {"abc"}})
	if got := userField[sql.NullInt64](t, h, "default_po_contact_id", id); got.Valid {
		t.Errorf("contact 0 stored as %v, want NULL", got)
	}
	if got := userField[sql.NullInt64](t, h, "default_po_receiver_id", id); got.Valid {
		t.Errorf("receiver non-numeric stored as %v, want NULL", got)
	}
	if got := userField[time.Time](t, h, "updated_at", id); !got.Equal(old) {
		t.Errorf("PO-default save bumped updated_at to %v", got)
	}
}

func TestIntegration_SettingsPrefs_AnonymousRedirectsToLogin(t *testing.T) {
	h := liveHandler(t)
	for name, fn := range map[string]func(http.ResponseWriter, *http.Request){
		"accent": h.SettingsAccentColorSave, "tz": h.SettingsTimezoneSave,
		"route": h.SettingsDefaultRouteSave, "prefs": h.SettingsPreferencesSave,
	} {
		rec := httptest.NewRecorder()
		fn(rec, postForm("/settings/x", url.Values{"accent_color": {"teal"}}))
		assertStatus(t, name, rec, http.StatusSeeOther)
		if loc := rec.Header().Get("Location"); loc != "/login" {
			t.Errorf("%s anonymous: Location = %q, want /login", name, loc)
		}
	}
}

func TestIntegration_SettingsOptions_ContactsAndSuppliers(t *testing.T) {
	h := liveHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/settings", nil)

	co, coName := repCompany(t, h)
	off := repInsert(t, h, `INSERT INTO company (name, supplier_code, is_active) VALUES ($1,'OFF',FALSE) RETURNING id`,
		[]any{smokeUniq("RPT-OFF")}, `DELETE FROM company WHERE id=$1`)
	other, _ := repCompany(t, h)
	ins := func(name string, company int, active any) int {
		return repInsert(t, h, `INSERT INTO contact (display_name, company_id, is_active) VALUES ($1,$2,$3) RETURNING id`,
			[]any{name, company, active}, `DELETE FROM contact WHERE id=$1`)
	}
	zed := ins("ZZ-auth-zed", co, true)
	amy := ins("ZZ-auth-amy", co, true)
	ins("ZZ-auth-off", co, false)
	ins("ZZ-auth-null", co, nil)
	stray := ins("ZZ-auth-other", other, true)

	scoped := h.fetchContactOptions(req.Context(), co)
	if want := []settings.Option{{ID: amy, Name: "ZZ-auth-amy"}, {ID: zed, Name: "ZZ-auth-zed"}}; !reflect.DeepEqual(scoped, want) {
		t.Errorf("fetchContactOptions(company) = %+v, want %+v (active only, ordered by name)", scoped, want)
	}
	all := h.fetchContactOptions(req.Context(), 0)
	var ids []int
	for _, c := range all {
		if strings.HasPrefix(c.Name, "ZZ-auth-") {
			ids = append(ids, c.ID)
		}
	}
	if want := []int{amy, stray, zed}; !reflect.DeepEqual(ids, want) {
		t.Errorf("fetchContactOptions(0) fixture ids = %v, want %v", ids, want)
	}

	sups := h.fetchSupplierOptions(req.Context())
	var gotCo, gotOff bool
	for _, s := range sups {
		if s.ID == co {
			gotCo = s.Name == coName
		}
		if s.ID == off {
			gotOff = true
		}
	}
	if !gotCo || gotOff {
		t.Errorf("supplier options: active fixture present=%v, inactive present=%v", gotCo, gotOff)
	}
}

func TestIntegration_SettingsAttachmentCategories_OrderAndClear(t *testing.T) {
	h := liveHandler(t)
	withRestoredAttachmentCategories(t, h)
	ctx := context.Background()

	if err := h.saveAttachmentCategories(ctx, []string{"b", "a", "c"}); err != nil {
		t.Fatal(err)
	}
	if got := h.loadAttachmentCategories(ctx); !reflect.DeepEqual(got, []string{"b", "a", "c"}) {
		t.Errorf("loaded = %v, want insertion order [b a c]", got)
	}
	// Same sort_order can't collide here, but ties fall back to display_name.
	repExec(t, h, `UPDATE attachment_category SET sort_order=0`)
	if got := h.loadAttachmentCategories(ctx); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Errorf("loaded with tied sort_order = %v, want name order [a b c]", got)
	}
	if err := h.saveAttachmentCategories(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got := h.loadAttachmentCategories(ctx); len(got) != 0 {
		t.Errorf("after saving an empty list: %v, want none", got)
	}
}

// backupNames is the set of CSVs the backup writes, in order: the table list, then users, then app_config.
var backupNames = []string{
	"part", "bom", "company", "contact", "purchase_order", "po_line", "part_attachment", "price",
	"mfg_part", "supplier_part", "company_attachment", "uom",
	"form", "form_record", "result", "form_row", "form_events", "record_events",
	"named_queries", "form_row_history", "inventory_transaction", "build", "lot", "unit",
	"genealogy", "purchase_order_history", "record_event_results", "part_category", "attachment_category",
	"users", "app_config",
}

func TestIntegration_SettingsBackup_FileSetAndSecretRows(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	secret := smokeUniq("secret_backup_test")
	plain := smokeUniq("plain_backup_test")
	t.Cleanup(func() { smokeExec(ctx, h, `DELETE FROM app_config WHERE setting_key IN ($1,$2)`, secret, plain) })
	if err := h.appConfigSet(ctx, secret, "TOPSECRET"); err != nil {
		t.Fatal(err)
	}
	if err := h.appConfigSet(ctx, plain, "visible"); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	h.SettingsBackup(rec, httptest.NewRequest(http.MethodGet, "/settings/backup", nil))
	assertStatus(t, "SettingsBackup", rec, http.StatusOK)
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	files := map[string]string{}
	for _, f := range zr.File {
		names = append(names, strings.TrimSuffix(f.Name, ".csv"))
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		files[strings.TrimSuffix(f.Name, ".csv")] = string(b)
	}
	if !reflect.DeepEqual(names, backupNames) {
		t.Errorf("backup files = %v\nwant %v", names, backupNames)
	}
	if !strings.Contains(files["app_config"], plain) {
		t.Error("app_config.csv lacks a normal row")
	}
	if strings.Contains(files["app_config"], secret) || strings.Contains(files["app_config"], "TOPSECRET") {
		t.Error("app_config.csv carries a secret_ row")
	}
	if !strings.Contains(files["users"], "admin") || strings.Contains(strings.ToLower(files["users"]), "password_hash") {
		t.Error("users.csv should list users but never password_hash")
	}
	if !strings.Contains(files["part"], "ASM-1001") {
		t.Error("part.csv lacks the seeded ASM-1001 row")
	}
}

// TestIntegration_UserPODefaults verifies userByID scans the per-user PO defaults
// columns (#463): admin (8001) is seeded with receiver 1003 + contact 2005; tester
// (8002) has none (NULL → 0). Guards the new SELECT/scan and the seed alignment.
// Read-only — no cleanup.
func TestIntegration_UserPODefaults(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	admin, err := h.userByID(ctx, 8001)
	if err != nil || admin == nil {
		t.Fatalf("userByID(8001): %v", err)
	}
	if admin.DefaultPOReceiverID != 1003 || admin.DefaultPOContactID != 2005 {
		t.Errorf("admin PO defaults = receiver %d / contact %d, want 1003 / 2005 (ArxDev may need reseeding)",
			admin.DefaultPOReceiverID, admin.DefaultPOContactID)
	}

	tester, err := h.userByID(ctx, 8002)
	if err != nil || tester == nil {
		t.Fatalf("userByID(8002): %v", err)
	}
	if tester.DefaultPOReceiverID != 0 || tester.DefaultPOContactID != 0 {
		t.Errorf("tester PO defaults = receiver %d / contact %d, want 0 / 0 (NULL columns)",
			tester.DefaultPOReceiverID, tester.DefaultPOContactID)
	}
}

// TestIntegration_LoginPost_ValidCredentials exercises LoginPost's normal-login
// success branch (issue #758) — bcrypt compare, session cookie set, redirect to
// the fallback landing route for a fresh user with no DefaultRoute. Every
// redirect in this codebase's handlers uses http.StatusSeeOther (303), not 302.
func TestIntegration_LoginPost_ValidCredentials(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	username := "itest-login-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	const password = "correct-horse-battery-staple"
	if err := h.createUser(ctx, username, "Integration Test User", password, false); err != nil {
		t.Fatalf("createUser: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM users WHERE username=$1`, username)
	}()

	rec := httptest.NewRecorder()
	h.LoginPost(rec, postForm("/login", url.Values{"username": {username}, "password": {password}}))
	assertStatus(t, "LoginPost(valid)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/parts" {
		t.Errorf("Location = %q, want /parts (fallback landing route)", loc)
	}
	if len(rec.Result().Cookies()) == 0 {
		t.Error("no session cookie set on successful login")
	}
}

// TestIntegration_LoginPost_InvalidPassword and TestIntegration_LoginPost_UnknownUsername
// both hit the same "invalid username or password" branch — a wrong password for
// a real user, and a username that doesn't exist at all.
func TestIntegration_LoginPost_InvalidPassword(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	username := "itest-login-badpw-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.createUser(ctx, username, "Integration Test User", "the-real-password", false); err != nil {
		t.Fatalf("createUser: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM users WHERE username=$1`, username)
	}()

	rec := httptest.NewRecorder()
	h.LoginPost(rec, postForm("/login", url.Values{"username": {username}, "password": {"wrong-password"}}))
	assertStatus(t, "LoginPost(wrong password)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/login?error=") {
		t.Errorf("Location = %q, want prefix /login?error=", loc)
	}
}

func TestIntegration_LoginPost_UnknownUsername(t *testing.T) {
	h := liveHandler(t)

	rec := httptest.NewRecorder()
	h.LoginPost(rec, postForm("/login", url.Values{
		"username": {"itest-nonexistent-" + strconv.FormatInt(time.Now().UnixNano(), 10)},
		"password": {"whatever"},
	}))
	assertStatus(t, "LoginPost(unknown username)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/login?error=invalid+username+or+password" {
		t.Errorf("Location = %q, want /login?error=invalid+username+or+password", loc)
	}
}

// TestIntegration_SettingsUsersCreate_Success/_MissingFields cover
// SettingsUsersCreate's two branches with a real admin in context.
func TestIntegration_SettingsUsersCreate_Success(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	username := "itest-create-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	rec := httptest.NewRecorder()
	h.SettingsUsersCreate(rec, adminCtx(postForm("/settings/users", url.Values{
		"username": {username}, "display_name": {"Integration Test User"}, "password": {"a-password"},
	})))
	assertRedirect(t, rec, "/settings?tab=users")

	var isAdmin bool
	if err := h.queryRowContext(ctx,
		`SELECT is_admin FROM users WHERE username=$1`, username,
	).Scan(&isAdmin); err != nil {
		t.Fatalf("SELECT after create: %v", err)
	}
	if isAdmin {
		t.Error("user created via SettingsUsersCreate has is_admin=1, want 0 (only bootstrap creates an admin)")
	}
	_, _ = h.execContext(ctx, `DELETE FROM users WHERE username=$1`, username)
}

func TestIntegration_SettingsUsersCreate_MissingFields(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	username := "itest-create-missing-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	rec := httptest.NewRecorder()
	h.SettingsUsersCreate(rec, adminCtx(postForm("/settings/users", url.Values{
		"username": {username}, "display_name": {"Integration Test User"}, "password": {""},
	})))
	assertRedirect(t, rec, "/settings?tab=users&error=all+fields+required")

	var n int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM users WHERE username=$1`, username,
	).Scan(&n); err != nil {
		t.Fatalf("count after rejected create: %v", err)
	}
	if n != 0 {
		t.Errorf("row count for %q = %d, want 0 (no row should be inserted)", username, n)
	}
}

// TestIntegration_SettingsUsersResetPassword_Success/_EmptyPassword cover both
// branches of the password-reset handler.
func TestIntegration_SettingsUsersResetPassword_Success(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	userID := seedUser(t, h, ctx, "itest-resetpw-", "old-password")

	rec := httptest.NewRecorder()
	h.SettingsUsersResetPassword(rec, withUserID(adminCtx(postForm(
		fmt.Sprintf("/settings/users/%d/password", userID), url.Values{"password": {"new-password"}},
	)), userID))
	assertStatus(t, "SettingsUsersResetPassword", rec, http.StatusSeeOther)

	var hash string
	if err := h.queryRowContext(ctx,
		`SELECT password_hash FROM users WHERE id=$1`, userID,
	).Scan(&hash); err != nil {
		t.Fatalf("SELECT password_hash: %v", err)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte("new-password")) != nil {
		t.Error("password_hash does not match the new password after reset")
	}
}

func TestIntegration_SettingsUsersResetPassword_EmptyPassword(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	userID := seedUser(t, h, ctx, "itest-resetpw-empty-", "old-password")
	beforeHash := userField[string](t, h, "password_hash", userID)

	rec := httptest.NewRecorder()
	h.SettingsUsersResetPassword(rec, withUserID(adminCtx(postForm(
		fmt.Sprintf("/settings/users/%d/password", userID), url.Values{"password": {""}},
	)), userID))
	assertRedirect(t, rec, "/settings?tab=users&error=password+required")

	var afterHash string
	if err := h.queryRowContext(ctx,
		`SELECT password_hash FROM users WHERE id=$1`, userID,
	).Scan(&afterHash); err != nil {
		t.Fatalf("SELECT password_hash after rejected reset: %v", err)
	}
	if afterHash != beforeHash {
		t.Error("password_hash changed despite empty password being rejected")
	}
}

// A password bcrypt refuses (over 72 bytes) gets the reset-failed redirect, not
// a bare 500, and leaves the hash alone (#513).
func TestIntegration_SettingsUsersResetPassword_TooLongPassword(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	userID := seedUser(t, h, ctx, "itest-resetpw-long-", "old-password")
	beforeHash := userField[string](t, h, "password_hash", userID)

	rec := httptest.NewRecorder()
	h.SettingsUsersResetPassword(rec, withUserID(adminCtx(postForm(
		fmt.Sprintf("/settings/users/%d/password", userID), url.Values{"password": {strings.Repeat("x", 73)}},
	)), userID))
	assertRedirect(t, rec, "/settings?tab=users&error=could+not+reset+password")

	var afterHash string
	if err := h.queryRowContext(ctx,
		`SELECT password_hash FROM users WHERE id=$1`, userID,
	).Scan(&afterHash); err != nil {
		t.Fatalf("SELECT password_hash after rejected reset: %v", err)
	}
	if afterHash != beforeHash {
		t.Error("password_hash changed despite the too-long password being rejected")
	}
}

// TestIntegration_SettingsUsersToggleActive_Success flips is_active both
// directions and confirms invalidateUserCache ran on each toggle.
func TestIntegration_SettingsUsersToggleActive_Success(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	userID := seedUser(t, h, ctx, "itest-toggleactive-", "a-password")

	readActive := func() bool {
		var active bool
		if err := h.queryRowContext(ctx,
			`SELECT is_active FROM users WHERE id=$1`, userID,
		).Scan(&active); err != nil {
			t.Fatalf("read is_active: %v", err)
		}
		return active
	}
	toggle := func() {
		h.userCache[userID] = &userCacheEntry{user: &User{ID: userID}, expires: time.Now().Add(time.Minute)}
		rec := httptest.NewRecorder()
		h.SettingsUsersToggleActive(rec, withUserID(adminCtx(postForm(
			fmt.Sprintf("/settings/users/%d/toggle-active", userID), url.Values{},
		)), userID))
		assertStatus(t, "SettingsUsersToggleActive", rec, http.StatusSeeOther)
		if _, ok := h.userCache[userID]; ok {
			t.Error("userCache entry still present after toggle; invalidateUserCache did not run")
		}
	}

	if !readActive() {
		t.Fatal("newly created user is_active = false, want true (DDL default)")
	}
	toggle()
	if readActive() {
		t.Error("is_active still true after first toggle, want false")
	}
	toggle()
	if !readActive() {
		t.Error("is_active still false after second toggle, want true")
	}
}

// TestIntegration_SettingsUsersToggle_SelfGuard: an admin can't deactivate their
// own account or remove their own admin rights; the flag is left unchanged.
func TestIntegration_SettingsUsersToggle_SelfGuard(t *testing.T) {
	h := liveHandler(t)
	for _, c := range []struct {
		name, suffix, column, wantLoc string
		call                          func(*Handler, http.ResponseWriter, *http.Request)
	}{
		{"Active", "toggle-active", "is_active", "/settings?tab=users&error=cannot+deactivate+your+own+account",
			(*Handler).SettingsUsersToggleActive},
		{"Admin", "toggle-admin", "is_admin", "/settings?tab=users&error=cannot+remove+your+own+admin+rights",
			(*Handler).SettingsUsersToggleAdmin},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := userField[bool](t, h, c.column, 8001)
			rec := httptest.NewRecorder()
			c.call(h, rec, withUserID(adminCtx(postForm("/settings/users/8001/"+c.suffix, url.Values{})), 8001))
			assertRedirect(t, rec, c.wantLoc)
			if after := userField[bool](t, h, c.column, 8001); after != before {
				t.Errorf("admin %s changed despite the self guard", c.column)
			}
		})
	}
}

// TestIntegration_SettingsUsersToggleFlag_Success mirrors ToggleActive's success
// shape for can_approve_po / can_approve_records (neither has a self-guard,
// unlike ToggleActive/ToggleAdmin) and is_admin.
func TestIntegration_SettingsUsersToggleFlag_Success(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	for _, c := range []struct {
		name, prefix string
		call         func(*Handler, http.ResponseWriter, *http.Request)
		suffix       string
		column       string
	}{
		{"Approve", "itest-toggleapprove-", (*Handler).SettingsUsersToggleApprove, "toggle-approve", "can_approve_po"},
		{"ApproveRecords", "itest-toggleapproverec-", (*Handler).SettingsUsersToggleApproveRecords, "toggle-approve-records", "can_approve_records"},
		{"Admin", "itest-toggleadmin-", (*Handler).SettingsUsersToggleAdmin, "toggle-admin", "is_admin"},
	} {
		t.Run(c.name, func(t *testing.T) {
			userID := seedUser(t, h, ctx, c.prefix, "a-password")
			rec := httptest.NewRecorder()
			c.call(h, rec, withUserID(adminCtx(postForm(
				fmt.Sprintf("/settings/users/%d/%s", userID, c.suffix), url.Values{},
			)), userID))
			assertStatus(t, c.name, rec, http.StatusSeeOther)
			if !userField[bool](t, h, c.column, userID) {
				t.Errorf("%s still false after toggle, want true", c.column)
			}
		})
	}
}

// SettingsBackup's users.csv drops password_hash on Postgres, where
// rows.Columns() returns lowercase-folded names (#28).
func TestIntegration_SettingsBackup_UsersExcludesPasswordHash(t *testing.T) {
	h := liveHandler(t)

	rec := httptest.NewRecorder()
	h.SettingsBackup(rec, httptest.NewRequest(http.MethodGet, "/settings/backup", nil))
	assertStatus(t, "SettingsBackup", rec, http.StatusOK)
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	for _, f := range zr.File {
		if !strings.HasSuffix(f.Name, "users.csv") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open users.csv: %v", err)
		}
		header, err := csv.NewReader(rc).Read()
		rc.Close()
		if err != nil {
			t.Fatalf("read users.csv header: %v", err)
		}
		for _, col := range header {
			if strings.EqualFold(col, "password_hash") {
				t.Fatalf("users.csv header %v includes password_hash", header)
			}
		}
		return
	}
	t.Fatal("backup zip has no users.csv")
}

// loginCookies signs username in through LoginPost and returns the session cookies (#573).
func loginCookies(t *testing.T, h *Handler, username, password string) []*http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	h.LoginPost(rec, postForm("/login", url.Values{"username": {username}, "password": {password}}))
	if rec.Code != http.StatusSeeOther || len(rec.Result().Cookies()) == 0 {
		t.Fatalf("LoginPost(%s): status %d, %d cookies; want 303 + a session cookie", username, rec.Code, len(rec.Result().Cookies()))
	}
	return rec.Result().Cookies()
}

// sessionUser replays cookies on a GET through withUser, the way RequireAuth resolves a session.
func sessionUser(h *Handler, cookies []*http.Cookie) *User {
	req := httptest.NewRequest(http.MethodGet, "/parts", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	_, u := h.withUser(httptest.NewRecorder(), req)
	return u
}

func TestIntegration_LoginPost_StampsSessionEpoch(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	id := seedUser(t, h, ctx, "itest-epoch-login-", "pw-epoch")
	repExec(t, h, `UPDATE users SET session_epoch=4 WHERE id=$1`, id)

	cookies := loginCookies(t, h, userField[string](t, h, "username", id), "pw-epoch")
	req := httptest.NewRequest(http.MethodGet, "/parts", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	if got, ok := h.session(req).Values["session_epoch"].(int); !ok || got != 4 {
		t.Errorf("session_epoch = %v (int ok=%v), want 4", got, ok)
	}
}

// A login still running when the database is switched doesn't carry over to the new one (#621).
func TestIntegration_LoginPost_DatabaseSwitchedMeanwhile(t *testing.T) {
	h := liveHandler(t)
	id := seedUser(t, h, context.Background(), "itest-switch-login-", "pw-switch")
	username := userField[string](t, h, "username", id)
	defer withSlowQueries(t, h, 300*time.Millisecond)()

	timer := time.AfterFunc(100*time.Millisecond, func() {
		h.update(func(s *runtimeState) { s.conn = &dbConn{db: s.conn.db, target: "other"} })
	})
	defer timer.Stop()
	cookies := loginCookies(t, h, username, "pw-switch")

	req := httptest.NewRequest(http.MethodGet, "/parts", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	if h.dbTarget() != "other" {
		t.Fatal("the database was not switched during the login")
	}
	if _, u := h.withUser(httptest.NewRecorder(), req); u != nil {
		t.Errorf("user = %+v, want nil", u)
	}
}

func TestIntegration_ResetPassword_EndsOtherSession(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	id := seedUser(t, h, ctx, "itest-epoch-reset-", "old-pw")
	cookies := loginCookies(t, h, userField[string](t, h, "username", id), "old-pw")
	if sessionUser(h, cookies) == nil {
		t.Fatal("fresh login session did not resolve")
	}
	if h.userCache[id] == nil {
		t.Fatal("session lookup did not cache the user")
	}

	rec := httptest.NewRecorder()
	h.SettingsUsersResetPassword(rec, withUserID(adminCtx(postForm(
		fmt.Sprintf("/settings/users/%d/password", id), url.Values{"password": {"new-pw"}},
	)), id))
	assertRedirect(t, rec, "/settings?tab=users")

	if got := userField[int](t, h, "session_epoch", id); got != 1 {
		t.Errorf("session_epoch = %d after reset, want 1", got)
	}
	if h.userCache[id] != nil {
		t.Error("cache entry still present after reset")
	}
	if u := sessionUser(h, cookies); u != nil {
		t.Errorf("old session still resolves to %+v after reset, want logged out", u)
	}
}

func TestIntegration_ResetPassword_SelfKeepsActingSession(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	id := seedUser(t, h, ctx, "itest-epoch-self-", "old-pw")
	username := userField[string](t, h, "username", id)
	acting := loginCookies(t, h, username, "old-pw")
	other := loginCookies(t, h, username, "old-pw")

	req := postForm(fmt.Sprintf("/settings/users/%d/password", id), url.Values{"password": {"new-pw"}})
	for _, c := range acting {
		req.AddCookie(c)
	}
	r2, u := h.withUser(httptest.NewRecorder(), req)
	if u == nil || u.ID != id {
		t.Fatalf("acting session resolved to %+v, want user %d", u, id)
	}
	rec := httptest.NewRecorder()
	h.SettingsUsersResetPassword(rec, withUserID(r2, id))
	assertRedirect(t, rec, "/settings?tab=users")

	restamped := rec.Result().Cookies()
	if len(restamped) != 1 {
		t.Fatalf("%d cookies written by self-reset, want 1 (re-stamped session)", len(restamped))
	}
	if u := sessionUser(h, restamped); u == nil || u.ID != id {
		t.Errorf("re-stamped acting session resolved to %+v, want user %d", u, id)
	}
	if u := sessionUser(h, other); u != nil {
		t.Errorf("other session still resolves to %+v after self-reset, want logged out", u)
	}
}

func TestIntegration_DeactivateReactivate_DoesNotReviveSession(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	id := seedUser(t, h, ctx, "itest-epoch-toggle-", "pw-toggle")
	cookies := loginCookies(t, h, userField[string](t, h, "username", id), "pw-toggle")
	if sessionUser(h, cookies) == nil {
		t.Fatal("fresh login session did not resolve")
	}

	toggle := func() {
		rec := httptest.NewRecorder()
		h.SettingsUsersToggleActive(rec, withUserID(adminCtx(postForm(
			fmt.Sprintf("/settings/users/%d/toggle-active", id), url.Values{},
		)), id))
		assertRedirect(t, rec, "/settings?tab=users")
	}
	toggle()
	if u := sessionUser(h, cookies); u != nil {
		t.Fatalf("session resolves to %+v while deactivated, want logged out", u)
	}
	toggle()
	if !userField[bool](t, h, "is_active", id) {
		t.Fatal("user not active after the second toggle")
	}
	if got := userField[int](t, h, "session_epoch", id); got != 2 {
		t.Errorf("session_epoch = %d after two toggles, want 2", got)
	}
	if u := sessionUser(h, cookies); u != nil {
		t.Errorf("reactivation revived the old session (%+v), want logged out", u)
	}
}

// A login after another process bumped the epoch must not be rejected by this process's
// older cached entry: the cookie carries the newer epoch, so the cache is re-read (#573).
func TestIntegration_ReloginAfterRemoteBump_NotRejectedByStaleCache(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	id := seedUser(t, h, ctx, "itest-epoch-relogin-", "pw-relogin")
	username := userField[string](t, h, "username", id)
	if sessionUser(h, loginCookies(t, h, username, "pw-relogin")) == nil {
		t.Fatal("fresh login session did not resolve")
	}
	// Another Arx.exe reset the password: the DB epoch moves on, this process's cache doesn't.
	repExec(t, h, `UPDATE users SET session_epoch = session_epoch + 1 WHERE id=$1`, id)

	if u := sessionUser(h, loginCookies(t, h, username, "pw-relogin")); u == nil || u.ID != id {
		t.Errorf("new login resolved to %+v, want user %d (stale cache must be re-read)", u, id)
	}
}
