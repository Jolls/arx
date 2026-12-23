package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	arxbase "arx/internal/config"
)

// A session belongs to the database it was signed in on: in another one the same id can be a
// different user (#621).
func TestSettingsSave_DatabaseChangeEndsSessions(t *testing.T) {
	const dsn = "postgres://arx:pw@old.example:5432/ArxDev?sslmode=require"
	for _, c := range []struct {
		name         string
		server, db   string
		connectFails bool
		location     string // "" = the Settings page is shown
		signedIn     bool
	}{
		{"other database", "old.example:5432", "ArxDev2", false, "/login", false},
		{"other server", "new.example:5432", "ArxDev", false, "/login", false},
		{"same database", "old.example:5432", "ArxDev", false, "/", true},
		{"connect fails, still on the old database", "new.example:5432", "ArxDev", true, "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := isolatedSettingsHandler(t, &arxbase.Config{DBServer: "old.example:5432", DBName: "ArxDev", DBUser: "arx", DBPassword: "pw"})
			open := func() *sql.DB {
				db, err := sql.Open("failing-driver", "")
				if err != nil {
					t.Fatal(err)
				}
				return db
			}
			h.update(func(s *runtimeState) { s.conn = newDBConn(open(), dsn) })
			h.connectDB = func(string) (*sql.DB, error) {
				if c.connectFails {
					return nil, sql.ErrConnDone
				}
				return open(), nil
			}
			admin := &User{ID: 1, Username: "alice", IsAdmin: true}
			cache := func() {
				h.userMu.Lock()
				h.userCache[1] = &userCacheEntry{user: admin, expires: time.Now().Add(time.Minute)}
				h.userMu.Unlock()
			}
			cache()
			signIn := func() []*http.Cookie {
				rec := httptest.NewRecorder()
				h.saveSessionUser(rec, httptest.NewRequest(http.MethodPost, "/login", nil), admin, h.dbTarget())
				return rec.Result().Cookies()
			}
			saving, other := signIn(), signIn()

			req := postSettings(url.Values{"db_server": {c.server}, "db_name": {c.db}, "db_user": {"arx"}})
			for _, ck := range saving {
				req.AddCookie(ck)
			}
			rec := httptest.NewRecorder()
			h.AllowSignedOutConnection(http.HandlerFunc(h.SettingsSave)).ServeHTTP(rec, req)

			if loc, _, _ := strings.Cut(rec.Header().Get("Location"), "?"); loc != c.location {
				t.Errorf("Location = %q, want %q", loc, c.location)
			}

			cache() // id 1 exists in the new database too
			for _, ck := range rec.Result().Cookies() {
				if ck.Name == arxbase.SessionCookieName {
					saving = []*http.Cookie{ck}
				}
			}
			for name, cookies := range map[string][]*http.Cookie{"saving browser": saving, "other browser": other} {
				get := httptest.NewRequest(http.MethodGet, "/parts", nil)
				for _, ck := range cookies {
					get.AddCookie(ck)
				}
				if _, u := h.withUser(httptest.NewRecorder(), get); (u != nil) != c.signedIn {
					t.Errorf("%s: user = %+v, want signed in = %v", name, u, c.signedIn)
				}
			}
		})
	}
}

// The user is read from the wrong database when Arx switches back to the session's own database
// during the lookup (#621).
func TestWithUser_SwitchBackDuringLookup(t *testing.T) {
	h := testHandler()
	setTarget := func(target string) { h.update(func(s *runtimeState) { s.conn = &dbConn{target: target} }) }
	setTarget("B")
	h.lookupUser = func(context.Context, int) (*User, error) {
		setTarget("A")
		return &User{ID: 7, Username: "b-user"}, nil
	}
	req := httptest.NewRequest(http.MethodPost, "/part/1", nil)
	for _, ck := range sessionCookies(t, h, map[string]any{"user_id": 7, "db_target": "A", "last_activity": time.Now().Unix()}) {
		req.AddCookie(ck)
	}
	if _, u := h.withUser(httptest.NewRecorder(), req); u != nil {
		t.Errorf("user = %+v, want nil", u)
	}
}
