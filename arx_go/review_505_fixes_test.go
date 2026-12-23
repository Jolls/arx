package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"arx/internal/settings"
)

// Regression tests for the closing review of #505.

// confirm.js must be listening before the page can be clicked: from <head>, not after the CDN bundle.
func TestConfirmScriptLoadsInHead(t *testing.T) {
	layout := readTemplate(t, "templates/shared/layout.html")
	head, _, ok := strings.Cut(layout, "</head>")
	if !ok || !strings.Contains(head, "/static/shared/confirm.js") {
		t.Error("confirm.js is not loaded in <head>")
	}
	if n := strings.Count(layout, "/static/shared/confirm.js"); n != 1 {
		t.Errorf("confirm.js is loaded %d times, want 1 (twice would ask twice)", n)
	}
}

// User ids mean different people in another database, so a swap must drop the cached users.
func TestSettingsSave_SwapClearsUserCache(t *testing.T) {
	h := restrictedHandler(t)
	h.connectDB = func(string) (*sql.DB, error) { return sql.Open("failing-driver", "") }
	h.userCache[1] = &userCacheEntry{user: &User{ID: 1, SessionEpoch: 1}, expires: time.Now().Add(time.Minute)}

	rec := httptest.NewRecorder()
	h.SettingsSave(rec, postSettings(restrictedForm(url.Values{"test_mode": {"1"}, "test_db_password": {"pw"}})))

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d, want 303", rec.Code)
	}
	if len(h.userCache) != 0 {
		t.Errorf("userCache holds %d entries after a database swap, want 0", len(h.userCache))
	}
}

// A lookup that started before invalidateUserCache must not cache what it read (#619).
func TestCachedUserByID_SyncResultDroppedAfterInvalidation(t *testing.T) {
	h := testHandler()
	h.lookupUser = func(context.Context, int) (*User, error) {
		h.invalidateUserCache(1) // a password reset commits while this lookup is in flight
		return &User{ID: 1, Username: "pre-change"}, nil
	}
	if _, err := h.cachedUserByID(context.Background(), 1, false); err != nil {
		t.Fatal(err)
	}
	if got := cachedUsername(h, 1); got != "" {
		t.Errorf("cached user = %q, want none", got)
	}
}

// The DigiKey secret must not reach the debug log (#618).
func TestLogSQL_RedactsAppConfigSecret(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	buf := captureLog(t)
	h.observeSQL(context.Background(), "INSERT INTO app_config (setting_key, setting_value) VALUES ($1, $2)", []any{digikeyClientSecretKey, "dk-s3cret"})
	if want := "args=[" + settings.SecretKeyPrefix + "digikey_client [REDACTED]]"; strings.Contains(buf.String(), "dk-s3cret") || !strings.Contains(buf.String(), want) {
		t.Errorf("log = %q, want %q", buf.String(), want)
	}
}

// Login on a database without a column the exe needs says so; other errors stay a plain 500.
func TestLoginDBError(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		code int
	}{
		{"missing column", fmt.Errorf("lookup: %w", &pgconn.PgError{Code: "42703", Message: "column session_epoch does not exist"}), http.StatusSeeOther},
		{"other", errors.New("connection reset"), http.StatusInternalServerError},
	} {
		t.Run(c.name, func(t *testing.T) {
			buf := captureLog(t)
			rec := httptest.NewRecorder()
			loginDBError(rec, httptest.NewRequest(http.MethodPost, "/login", nil), c.err)
			if rec.Code != c.code {
				t.Errorf("status = %d, want %d", rec.Code, c.code)
			}
			if loc := rec.Header().Get("Location"); c.code == http.StatusSeeOther && !strings.Contains(loc, "migrat") {
				t.Errorf("Location = %q, want a message about migrating", loc)
			}
			if !strings.Contains(buf.String(), c.err.Error()) {
				t.Errorf("log = %q, want the driver error", buf.String())
			}
		})
	}
}

// Abandoned duplicate warnings must not grow the session cookie past securecookie's limit, which
// would stop the newest Cancel from working.
func TestPendingDiscard_NewestSurvivesManyWarnings(t *testing.T) {
	for _, c := range []struct {
		name string
		stem string
		n    int
		keep int // how many of the newest must still be cancellable
	}{
		{"short names", strings.Repeat("a", 40), 5, 5},
		{"long names", strings.Repeat("a", 200), 15, 1},
		{"long non-ASCII names", strings.Repeat("中", 240), 6, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := testHandler()
			cookies := sessionCookies(t, h, map[string]any{
				"user_id": 1, "session_epoch": 1, "last_activity": time.Now().Unix(), "csrf_token": strings.Repeat("x", 43),
				"db_target": dbTarget("postgres://u:p@h/d")})
			do := func(f func(w http.ResponseWriter, r *http.Request)) {
				req := httptest.NewRequest(http.MethodPost, "/", nil)
				for _, ck := range cookies {
					req.AddCookie(ck)
				}
				rec := httptest.NewRecorder()
				f(rec, req)
				if cs := rec.Result().Cookies(); len(cs) > 0 {
					cookies = cs
				}
			}
			link := func(i int) string { return fmt.Sprintf("LOCAL:%d-%s", i, c.stem) }
			for i := range c.n {
				do(func(w http.ResponseWriter, r *http.Request) { h.rememberPendingDiscard(w, r, "supplier", link(i)) })
			}
			for i := c.n - c.keep; i < c.n; i++ {
				do(func(w http.ResponseWriter, r *http.Request) {
					if !h.takePendingDiscard(w, r, "supplier", link(i)) {
						t.Errorf("warning %d of %d can no longer be cancelled", i+1, c.n)
					}
				})
			}
		})
	}
}
