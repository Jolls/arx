package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gorilla/sessions"
	"github.com/jackc/pgx/v5/pgconn"

	"arx/internal/auth"
	arxbase "arx/internal/config"
)

// contextKey is an unexported type for context keys in this package.
type contextKey int

const ctxUserKey contextKey = 1
const ctxSQLStatsKey contextKey = 2
const ctxConnKey contextKey = 3 // *dbConn, see withConn

// User holds the identity of the logged-in user.
type User = auth.User

// --- DB helpers ---

func (h *Handler) userByID(ctx context.Context, id int) (*User, error) {
	return h.users().ByID(ctx, id)
}

// userCacheEntry holds a cached session user with a TTL-based expiry.
type userCacheEntry struct {
	user       *User
	expires    time.Time
	refreshing bool // a background refresh is in flight; guarded by Handler.userMu
}

// userRefreshTimeout bounds a background user refresh, which outlives the request.
const userRefreshTimeout = 10 * time.Second

// cachedUserByID returns the session user from h.userCache when a fresh entry
// exists, otherwise fetches it via lookupUser and caches the result. Only
// successful (non-nil) lookups are cached, so an inactive or deleted user is
// never cached and is re-checked (and rejected) on every request.
//
// With allowStale (read-only requests), an expired entry is returned
// immediately and refreshed in the background so page loads don't wait on a DB
// round trip; mutating requests always take the synchronous path so writes
// never act on stale permissions.
func (h *Handler) cachedUserByID(ctx context.Context, id int, allowStale bool) (*User, error) {
	h.userMu.RLock()
	entry, ok := h.userCache[id]
	gen := h.userGen
	h.userMu.RUnlock()
	if ok && time.Now().Before(entry.expires) {
		return entry.user, nil
	}
	if ok && allowStale {
		h.refreshUserAsync(id, entry)
		return entry.user, nil
	}

	u, err := h.lookupUser(ctx, id)
	if err != nil || u == nil {
		return u, err
	}

	h.userMu.Lock()
	// Not if invalidated during the lookup, when u may be pre-change data (#619), nor if u is from a
	// database Settings has switched away from (#640).
	if h.userGen == gen && h.connFor(ctx) == h.st().conn {
		h.userCache[id] = &userCacheEntry{user: u, expires: time.Now().Add(userCacheTTL)}
	}
	h.userMu.Unlock()
	return u, nil
}

// refreshUserAsync re-fetches an expired cache entry in the background, at most
// one refresh per entry. A failed lookup keeps the stale entry for a retry on
// the next request; an inactive or deleted user evicts it. The result is
// dropped if the entry was invalidated or replaced meanwhile, so a lookup that
// started before invalidateUserCache can't re-cache pre-change data.
func (h *Handler) refreshUserAsync(id int, entry *userCacheEntry) {
	h.userMu.Lock()
	if h.userCache[id] != entry || entry.refreshing {
		h.userMu.Unlock()
		return
	}
	entry.refreshing = true
	h.userMu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), userRefreshTimeout)
		defer cancel()
		u, err := h.lookupUser(ctx, id)

		h.userMu.Lock()
		defer h.userMu.Unlock()
		switch {
		case h.userCache[id] != entry:
		case err != nil:
			entry.refreshing = false
		case u == nil:
			delete(h.userCache, id)
		default:
			h.userCache[id] = &userCacheEntry{user: u, expires: time.Now().Add(userCacheTTL)}
		}
	}()
}

// invalidateUserCache evicts a user's cached entry so the next request
// re-fetches current fields from the DB. Called after any UPDATE that changes
// a field cachedUserByID caches (is_active, can_approve_po, can_approve_records, session_epoch).
func (h *Handler) invalidateUserCache(id int) {
	h.userMu.Lock()
	delete(h.userCache, id)
	h.userGen++
	h.userMu.Unlock()
}

// swapDatabase publishes a state change that replaces the connection, and evicts every cached
// user in the same step: the same id can be a different user in the new database.
func (h *Handler) swapDatabase(fn func(s *runtimeState)) {
	h.userMu.Lock()
	h.update(fn)
	clear(h.userCache)
	h.userGen++
	h.userMu.Unlock()
}

func (h *Handler) userByUsername(ctx context.Context, username string) (*User, error) {
	return h.users().ByUsername(ctx, username)
}

func (h *Handler) userCount(ctx context.Context) (int, error) {
	return h.users().CountActive(ctx)
}

// serverError logs the full error and sends the client only msg — driver errors
// can carry the DB host, login and database name (#110).
func serverError(w http.ResponseWriter, msg string, err error) {
	log.Printf("%s: %v", msg, err)
	http.Error(w, msg, http.StatusInternalServerError)
}

// loginDBError reports a failed user lookup at login. A missing column (42703) means the
// database is older than this exe, so say that instead of a bare 500.
func loginDBError(w http.ResponseWriter, r *http.Request, err error) {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "42703" {
		log.Printf("login: %v", err)
		http.Redirect(w, r, "/login?error=this+database+needs+migrating+before+this+version+of+Arx+can+use+it", http.StatusSeeOther)
		return
	}
	serverError(w, "database error", err)
}

// --- Session helpers ---

// currentUser returns the logged-in user stored on the request context by RequireAuth.
func (h *Handler) currentUser(r *http.Request) *User {
	u, _ := r.Context().Value(ctxUserKey).(*User)
	return u
}

// sessionIdleTimeout logs a session out after this long with no authenticated
// request, independent of the cookie's 30-day absolute lifetime (#757). This
// is a shop tool where a session may be left open for long stretches, so the
// window is generous.
const sessionIdleTimeout = 7 * 24 * time.Hour

// withUser fetches the session user from the DB and stashes it on r's context.
// It also enforces sessionIdleTimeout: a session whose last authenticated
// request predates the timeout is treated as logged out. A session whose stamped
// epoch differs from the user's session_epoch (bumped by a password reset or
// toggle-active, #573) is also treated as logged out, and so is one signed in on
// another database, where the same id can be a different user (#621). The returned request's
// statements stay on the database the user was read from (#640).
func (h *Handler) withUser(w http.ResponseWriter, r *http.Request) (*http.Request, *User) {
	sess := h.session(r)
	id, ok := sess.Values["user_id"].(int)
	if !ok || id <= 0 {
		return r, nil
	}
	conn := h.st().conn
	ctx := withConn(r.Context(), conn)
	now := time.Now().Unix()
	target, _ := sess.Values["db_target"].(string)
	if last, ok := sess.Values["last_activity"].(int64); ok && now-last > int64(sessionIdleTimeout/time.Second) || conn == nil || target != conn.target {
		delete(sess.Values, "user_id")
		sess.Save(r, w)
		return r, nil
	}
	u, err := h.cachedUserByID(ctx, id, r.Method == http.MethodGet || r.Method == http.MethodHead)
	if err != nil || u == nil {
		return r, nil
	}
	// A cookie from before #573 has no epoch and reads as 0.
	epoch, _ := sess.Values["session_epoch"].(int)
	if epoch > u.SessionEpoch {
		// The cookie saw a bump the cached entry predates (a login or self-reset after the cache
		// was filled, possibly in another Arx.exe): re-read before deciding.
		h.invalidateUserCache(id)
		if u, err = h.cachedUserByID(ctx, id, false); err != nil || u == nil {
			return r, nil
		}
	}
	// The target again, because the database may have been swapped during the lookup.
	if epoch != u.SessionEpoch || target != h.dbTarget() {
		delete(sess.Values, "user_id")
		sess.Save(r, w)
		return r, nil
	}
	// Only re-stamp last_activity (and re-save the cookie) once it's gone stale
	// by more than a coarse granularity — every authenticated request re-signing
	// and re-writing the session cookie is unnecessary work when the idle
	// timeout only needs minute-level precision, not per-request precision.
	const activityStampGranularity = 5 * time.Minute
	if last, ok := sess.Values["last_activity"].(int64); !ok || now-last > int64(activityStampGranularity/time.Second) {
		sess.Values["last_activity"] = now
		sess.Save(r, w)
	}
	return r.WithContext(context.WithValue(ctx, ctxUserKey, u)), u
}

// --- Login throttling (#757) ---
// Keyed by lowercased username, not RemoteAddr: the app binds 127.0.0.1 only
// (main.go), so every request's RemoteAddr is loopback and per-IP keying would
// be meaningless. A short fixed cooldown (not an escalating hard lock) is the
// intended tradeoff for this localhost-only, single-shop threat model.
type loginAttempt struct {
	fails   int
	lockCap time.Time // requests before this are rejected
}

const loginMaxFails = 10
const loginLockout = 1 * time.Minute

// maxTrackedLogins caps loginAttempts so failed logins against arbitrary
// (attacker-supplied) usernames can't grow the map without bound. The map only
// holds transient throttle counters, so dropping them under a flood costs at
// most a re-accumulation window.
const maxTrackedLogins = 1024

func (h *Handler) loginBlocked(user string) bool {
	h.loginMu.Lock()
	defer h.loginMu.Unlock()
	a, ok := h.loginAttempts[user]
	return ok && a.fails >= loginMaxFails && time.Now().Before(a.lockCap)
}

func (h *Handler) noteLoginFail(user string) {
	h.loginMu.Lock()
	defer h.loginMu.Unlock()
	a, ok := h.loginAttempts[user]
	if ok && a.fails >= loginMaxFails && time.Now().After(a.lockCap) {
		// A prior lockout has fully elapsed — start the count over so a legit
		// user isn't stuck at one attempt per lockout window forever.
		delete(h.loginAttempts, user)
		ok = false
	}
	if !ok {
		if len(h.loginAttempts) >= maxTrackedLogins {
			h.loginAttempts = make(map[string]*loginAttempt)
		}
		a = &loginAttempt{}
		h.loginAttempts[user] = a
	}
	a.fails++
	if a.fails >= loginMaxFails {
		a.lockCap = time.Now().Add(loginLockout)
	}
}

func (h *Handler) noteLoginOK(user string) {
	h.loginMu.Lock()
	defer h.loginMu.Unlock()
	delete(h.loginAttempts, user)
}

// --- Login / logout handlers ---

// GET /login
func (h *Handler) LoginGet(w http.ResponseWriter, r *http.Request) {
	if h.dbUnusable() {
		http.Redirect(w, r, "/settings", http.StatusSeeOther)
		return
	}
	if _, u := h.withUser(w, r); u != nil && h.st().schemaMismatch == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	n, err := h.userCount(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	h.renderLogin(w, r, map[string]any{
		"Bootstrap":       n == 0,
		"Error":           r.URL.Query().Get("error"),
		"Notice":          r.URL.Query().Get("notice"),
		"TestMode":        h.cfg().TestMode,
		"AppVersion":      h.cfg().Version,
		"DefaultUsername": os.Getenv("USERNAME"),
	})
}

// POST /login
func (h *Handler) LoginPost(w http.ResponseWriter, r *http.Request) {
	if h.dbUnusable() {
		http.Redirect(w, r, "/settings", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}

	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")

	conn := h.st().conn
	r = r.WithContext(withConn(r.Context(), conn))
	n, err := h.userCount(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}

	// Bootstrap path: create first admin.
	if n == 0 {
		displayName := strings.TrimSpace(r.FormValue("display_name"))
		if username == "" || password == "" || displayName == "" {
			http.Redirect(w, r, "/login?error=all+fields+required", http.StatusSeeOther)
			return
		}
		if err := h.createUser(r.Context(), username, displayName, password, true); err != nil {
			http.Redirect(w, r, "/login?error=could+not+create+user", http.StatusSeeOther)
			return
		}
		u, _ := h.userByUsername(r.Context(), username)
		if u != nil {
			h.saveSessionUser(w, r, u, conn.target)
		}
		http.Redirect(w, r, landingRoute(u), http.StatusSeeOther)
		return
	}

	// Normal login.
	loginKey := strings.ToLower(username)
	if h.loginBlocked(loginKey) {
		http.Redirect(w, r, "/login?error=too+many+attempts,+try+again+shortly", http.StatusSeeOther)
		return
	}
	u, err := h.users().Authenticate(r.Context(), username, password)
	if err != nil {
		loginDBError(w, r, err)
		return
	}
	if u == nil {
		h.noteLoginFail(loginKey)
		http.Redirect(w, r, "/login?error=invalid+username+or+password", http.StatusSeeOther)
		return
	}
	h.noteLoginOK(loginKey)
	h.saveSessionUser(w, r, u, conn.target)
	http.Redirect(w, r, landingRoute(u), http.StatusSeeOther)
}

// landingRoute returns the path the app root ("/") redirects each user to,
// honoring their default_route preference (issue #282). Stored values are
// same-origin relative paths (sanitized on save); anything unset or unexpected
// falls back to the parts list. A value whose path is the root itself ("/" or
// "/?…") would redirect back to the dispatcher and loop, so it also falls back
// to "/parts". The "//" guard is defense-in-depth against a protocol-relative
// value.
func landingRoute(u *User) string {
	if u != nil {
		p := u.DefaultRoute
		if strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && !strings.HasPrefix(p, `/\`) &&
			p != "/" && !strings.HasPrefix(p, "/?") {
			return p
		}
	}
	return "/parts"
}

// POST /logout
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	sess := h.session(r)
	delete(sess.Values, "user_id")
	delete(sess.Values, "csrf_token")
	sess.Save(r, w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// saveSessionUser signs u in. target is that of the database u was read from, so a login that
// overlaps a database swap isn't valid in the new database (#621).
func (h *Handler) saveSessionUser(w http.ResponseWriter, r *http.Request, u *User, target string) {
	sess := h.session(r)
	sess.Values["user_id"] = u.ID
	sess.Values["session_epoch"] = u.SessionEpoch    // the epoch this session is valid under (#573)
	sess.Values["db_target"] = target                // the database this user id belongs to (#621)
	sess.Values["last_activity"] = time.Now().Unix() // reset the idle clock on login (#757)
	delete(sess.Values, "csrf_token")                // rotate CSRF across the privilege change (#757)
	sess.Save(r, w)
}

// --- User creation / management ---

// createUser inserts a user. admin seeds is_admin — true only for the first-run
// bootstrap user (issue #750); users added later via Settings start non-admin.
func (h *Handler) createUser(ctx context.Context, username, displayName, password string, admin bool) error {
	return h.users().Create(ctx, username, displayName, password, admin)
}

func (h *Handler) listUsers(ctx context.Context) ([]map[string]any, error) {
	users, err := h.users().List(ctx)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, u := range users {
		out = append(out, map[string]any{
			"ID":                u.ID,
			"Username":          u.Username,
			"DisplayName":       u.DisplayName,
			"IsActive":          u.IsActive,
			"CanApprovePO":      u.CanApprovePO,
			"CanApproveRecords": u.CanApproveRecords,
			"IsAdmin":           u.IsAdmin,
		})
	}
	return out, nil
}

// isAdmin reports whether the session user is an admin. The RequireAdmin and
// RequireAdminJSON middlewares (and canEditConnection) build on it.
func (h *Handler) isAdmin(r *http.Request) bool {
	cu := h.currentUser(r)
	return cu != nil && cu.IsAdmin
}

// POST /settings/users — create a new user.
func (h *Handler) SettingsUsersCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	displayName := strings.TrimSpace(r.FormValue("display_name"))
	password := r.FormValue("password")
	if username == "" || displayName == "" || password == "" {
		http.Redirect(w, r, "/settings?tab=users&error=all+fields+required", http.StatusSeeOther)
		return
	}
	if err := h.createUser(r.Context(), username, displayName, password, false); err != nil {
		http.Redirect(w, r, "/settings?tab=users&error=could+not+create+user", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/settings?tab=users", http.StatusSeeOther)
}

// POST /settings/users/{userID}/password — reset a user's password.
func (h *Handler) SettingsUsersResetPassword(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}
	id, ok := h.pathID(w, r, "userID")
	if !ok {
		return
	}
	password := r.FormValue("password")
	if password == "" {
		http.Redirect(w, r, "/settings?tab=users&error=password+required", http.StatusSeeOther)
		return
	}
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
}

// toggleUser builds a user-admin toggle handler: flip one flag on the user in the
// path, then evict their cached row so the change applies on their next request.
// A non-empty selfGuardMsg refuses the caller's own account with that error.
func (h *Handler) toggleUser(flip func(*auth.Service, context.Context, int) error, selfGuardMsg string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.pathID(w, r, "userID")
		if !ok {
			return
		}
		if selfGuardMsg != "" {
			if cu := h.currentUser(r); cu != nil && cu.ID == id {
				http.Redirect(w, r, "/settings?tab=users&error="+selfGuardMsg, http.StatusSeeOther)
				return
			}
		}
		if err := flip(h.users(), r.Context(), id); err != nil {
			http.Redirect(w, r, "/settings?tab=users&error=could+not+update+user", http.StatusSeeOther)
			return
		}
		h.invalidateUserCache(id)
		http.Redirect(w, r, "/settings?tab=users", http.StatusSeeOther)
	}
}

// POST /settings/users/{userID}/toggle-active — toggle is_active.
func (h *Handler) SettingsUsersToggleActive(w http.ResponseWriter, r *http.Request) {
	h.toggleUser((*auth.Service).ToggleActive, "cannot+deactivate+your+own+account")(w, r)
}

// POST /settings/users/{userID}/toggle-approve — toggle can_approve_po (PO approver, #267).
func (h *Handler) SettingsUsersToggleApprove(w http.ResponseWriter, r *http.Request) {
	h.toggleUser((*auth.Service).ToggleApprovePO, "")(w, r)
}

// POST /settings/users/{userID}/toggle-approve-records — toggle can_approve_records (TR reviewer, #249).
func (h *Handler) SettingsUsersToggleApproveRecords(w http.ResponseWriter, r *http.Request) {
	h.toggleUser((*auth.Service).ToggleApproveRecords, "")(w, r)
}

// POST /settings/users/{userID}/toggle-admin — toggle is_admin (issue #750).
// An admin can't remove their own admin rights, mirroring the self-deactivate
// guard, so the last admin can't accidentally lock everyone out of user admin.
func (h *Handler) SettingsUsersToggleAdmin(w http.ResponseWriter, r *http.Request) {
	h.toggleUser((*auth.Service).ToggleAdmin, "cannot+remove+your+own+admin+rights")(w, r)
}

// --- Login template ---

func (h *Handler) renderLogin(w http.ResponseWriter, r *http.Request, data map[string]any) {
	data["CSRFToken"] = h.csrfToken(w, r)
	data["CompanyLogo"] = h.companyLogoURL()
	data["SchemaMismatch"] = h.st().schemaMismatch
	tmpl := h.tmpl(w, "login")
	if tmpl == nil {
		return
	}
	if err := tmpl.ExecuteTemplate(w, "login.html", data); err != nil {
		serverError(w, "template error", err)
	}
}

func (h *Handler) session(r *http.Request) *sessions.Session {
	s, _ := h.store.Get(r, arxbase.SessionCookieName)
	return s
}

// --- CSRF ------------------------------------------------------------------

func (h *Handler) csrfToken(w http.ResponseWriter, r *http.Request) string {
	sess := h.session(r)
	if token, ok := sess.Values["csrf_token"].(string); ok && token != "" {
		return token
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	sess.Values["csrf_token"] = token
	sess.Save(r, w)
	return token
}

func (h *Handler) verifyCsrf(r *http.Request) bool {
	sess := h.session(r)
	token, _ := sess.Values["csrf_token"].(string)
	got := r.FormValue("csrf_token")
	if token == "" || got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}
