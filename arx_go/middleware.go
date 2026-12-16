package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
)

// RequireAuth redirects to /settings when no DB is connected or the connection
// itself is unusable (#852), to /login when no user is logged in (including a
// plain schema-version mismatch on an otherwise-working connection), and
// otherwise stashes the user on the request context.
func (h *Handler) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.dbUnusable() {
			http.Redirect(w, r, "/settings", http.StatusSeeOther)
			return
		}
		if h.st().schemaMismatch != "" {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		r2, u := h.withUser(w, r)
		if u == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r2)
	})
}

// RequireAuthOnceConnected gates a route that must stay reachable during
// first-run setup (no DB connected) but requires a logged-in user once a database
// is connected. Used for /api/browse-folder (via RequireAdminOnceConnected); GET
// and POST /settings use AllowSignedOutConnection / RequireConnectionEditor
// instead (#401), with the handlers restricting a signed-out caller so they can't
// exfiltrate the stored password (#748). It also bypasses auth when the connection itself is unusable
// (h.dbConnError != "", #852) — login is impossible against a broken
// connection, so the admin needs a way back to Settings without one. A plain
// schema-version mismatch on an otherwise-working connection still requires
// login: that's the #748 protection, and login still works there.
func (h *Handler) RequireAuthOnceConnected(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.dbUnusable() {
			next.ServeHTTP(w, r)
			return
		}
		r2, u := h.withUser(w, r)
		if u == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r2)
	})
}

// canEditConnection reports whether r's caller may change the database connection.
// Admins always may. So may anyone during first-run setup or while the connection
// is unusable: there may be no admin account yet, and demanding one while the DB is
// unreachable would lock everyone out of the only screen that can fix it
// (#106, extending #748/#852).
//
// Both the gate (RequireAdminOnceConnected) and the view (settingsData's
// CanEditConnection) call this, so the page can never offer a form the server will
// reject, and the rule has one definition rather than two that must be kept in step.
func (h *Handler) canEditConnection(r *http.Request) bool {
	return h.dbUnusable() || h.isAdmin(r)
}

// RequireAdminOnceConnected gates the folder-picker (/api/browse-folder).
// It composes RequireAuthOnceConnected rather than repeating it, so the first-run
// and broken-connection escape hatches have a single implementation: the wrapped
// middleware either passes straight through (bypass, no user on context) or resolves
// a real user, and canEditConnection reads correctly in both cases (#106).
func (h *Handler) RequireAdminOnceConnected(next http.Handler) http.Handler {
	return h.RequireAuthOnceConnected(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.canEditConnection(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	}))
}

// signedOutConnection reports whether r is a signed-out caller on a usable
// connection — the case RequireAuthOnceConnected redirects to /login, and the one
// #401 opens up to a connection-only Settings page so a user who can't sign in
// (wrong credentials, wrong database) can still fix the connection.
func (h *Handler) signedOutConnection(r *http.Request) bool {
	return !h.dbUnusable() && h.currentUser(r) == nil
}

// AllowSignedOutConnection resolves the session user when there is one but, unlike
// RequireAuthOnceConnected, lets a signed-out caller through (#401). Only for
// GET/POST /settings: the handlers narrow what a signed-out caller sees and may
// save (passwords and Test Mode only, with a typed password; the connection target
// is pinned). Do not put it on /api/browse-folder.
func (h *Handler) AllowSignedOutConnection(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.dbUnusable() {
			r, _ = h.withUser(w, r)
		}
		next.ServeHTTP(w, r)
	})
}

// RequireConnectionEditor gates POST /settings: a signed-out caller passes (the
// handler restricts them, see AllowSignedOutConnection); a signed-in caller must
// be an admin, as before (#106).
func (h *Handler) RequireConnectionEditor(next http.Handler) http.Handler {
	return h.AllowSignedOutConnection(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.currentUser(r) != nil && !h.canEditConnection(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	}))
}

// RequireAdmin refuses non-admins with a plain-text 403. Must run after RequireAuth
// so the session user is on the context. Declared per route group in routes.go so the
// route table shows which endpoints are admin-only — user management in particular
// gates on it so a non-admin can't self-grant rights, reset passwords, or deactivate
// others (#750, #120).
func (h *Handler) RequireAdmin(next http.Handler) http.Handler {
	return h.requireAdmin(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	})(next)
}

// requireAdmin runs next for an admin and deny for anyone else (including no user).
func (h *Handler) requireAdmin(deny http.HandlerFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !h.isAdmin(r) {
				deny(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireAdminJSON is RequireAdmin for endpoints whose callers parse the response
// as JSON (the Settings page runs r.json() on every response), so the 403 carries
// a JSON error body instead of plain text (#103, #120).
func (h *Handler) RequireAdminJSON(next http.Handler) http.Handler {
	return h.requireAdmin(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(map[string]string{"error": "Only an admin can do this."})
	})(next)
}

// fileServingPrefixes are routes that only ever serve static assets or local
// files from disk — they never touch the DB, so profileRequest skips them
// entirely instead of logging a guaranteed "0 round trips" line every time.
var fileServingPrefixes = []string{
	"/static/", "/local/", "/local-dir/", "/supplier-local/", "/supplier-local-dir/", "/images/",
}

func isFileServingPath(path string) bool {
	for _, prefix := range fileServingPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// routeAccumulator sums round trips and timing across the requests that make up
// one logical page view (the page load plus the background fetch/XHR calls it
// fires). path is the top-level navigation that started it.
type routeAccumulator struct {
	path    string
	count   int
	queries int
	total   time.Duration
}

// logRouteSummary folds one request's stats into the calling session's current
// route accumulator and logs the running total. Modern browsers tag every
// request with Sec-Fetch-Dest: a real page navigation (typed URL, clicked link)
// is "document"; a fetch()/XHR call fired by the page's own JS is "empty". Only
// an explicit "empty" is folded into the current route — anything else,
// including a missing header (older browsers, non-browser clients), starts a
// fresh route. The Referer header can't make this distinction: navigating away
// from a page and that page's own background fetch both carry the same
// Referer, so matching on it alone never resets and the total grows forever.
// Skipped for sessions with no logged-in user yet.
func (h *Handler) logRouteSummary(r *http.Request, count, queries int, total time.Duration) {
	sess := h.session(r)
	uid, ok := sess.Values["user_id"].(int)
	if !ok {
		return
	}

	h.routeMu.Lock()
	defer h.routeMu.Unlock()
	acc := h.routeStats[uid]
	if acc == nil || r.Header.Get("Sec-Fetch-Dest") != "empty" {
		acc = &routeAccumulator{path: r.URL.Path}
		h.routeStats[uid] = acc
	}
	acc.count += count
	acc.queries += queries
	acc.total += total
	log.Printf("[PERF SUMMARY] %s | %d round trips (%d queries) | %s total",
		acc.path, acc.count, acc.queries, acc.total.Round(time.Millisecond))
}

// profileRequest logs per-request SQL round-trip count and DB/total timing when
// DebugMode is on, plus a running per-route summary. See sqlStats/recordRoundTrip.
func (h *Handler) profileRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.cfg().DebugMode || isFileServingPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		st := &sqlStats{}
		start := time.Now()
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxSQLStatsKey, st)))
		elapsed := time.Since(start)
		log.Printf("[PERF] %s %s | %d round trips (%d queries) | %s in DB | %s total",
			r.Method, r.URL.Path, st.count, st.queries, st.total.Round(time.Millisecond), elapsed.Round(time.Millisecond))
		h.logRouteSummary(r, st.count, st.queries, elapsed)
	})
}

// RequireLocalHost rejects requests whose Host header isn't this app's own
// loopback address. The listener is bound to 127.0.0.1, but DNS rebinding lets
// a remote web page reach it under its own hostname (#167).
func (h *Handler) RequireLocalHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Host {
		case "localhost:" + h.cfg().Port, "127.0.0.1:" + h.cfg().Port, "[::1]:" + h.cfg().Port:
			next.ServeHTTP(w, r)
		default:
			http.Error(w, "misdirected request", http.StatusMisdirectedRequest)
		}
	})
}

// RequireCsrfOnPost is middleware that rejects any POST whose csrf_token form
// value does not match the session token.
func (h *Handler) RequireCsrfOnPost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			// Parse the body explicitly (instead of leaving it to verifyCsrf's
			// r.FormValue call) so a body that exceeds the limitBody
			// MaxBytesReader cap surfaces as *http.MaxBytesError instead of
			// being silently swallowed and misreported as a bad CSRF token
			// (#88). 32<<20 matches net/http's own unexported defaultMaxMemory,
			// which is what FormValue passes to ParseMultipartForm internally
			// — this preserves today's in-memory/on-disk multipart threshold.
			if err := r.ParseMultipartForm(32 << 20); err != nil {
				var maxErr *http.MaxBytesError
				if errors.As(err, &maxErr) {
					http.Error(w, "Uploaded file is too large (max 100 MB)", http.StatusRequestEntityTooLarge)
					return
				}
			}
			if !h.verifyCsrf(r) {
				http.Error(w, "Invalid form submission", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
