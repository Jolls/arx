package main

import (
	"context"
	"crypto/x509"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	arxbase "arx/internal/config"
)

// A save stores the server certificate choice and dials with it; a post without the field
// keeps the production choice (#683).
func TestSettingsSave_SSLMode(t *testing.T) {
	for _, c := range []struct {
		name               string
		cur                string
		form               url.Values
		wantLocal, wantDSN string
		wantTest           string
	}{
		{"verify", "", url.Values{"db_sslmode": {"verify-full"}}, "verify-full", "verify-full", ""},
		{"back to require", "verify-full", url.Values{"db_sslmode": {"require"}}, "require", "require", ""},
		{"missing keeps", "verify-full", nil, "verify-full", "verify-full", ""},
		{"test override", "verify-full", url.Values{"test_mode": {"1"}, "test_db_sslmode": {"require"}}, "verify-full", "require", "require"},
		{"test inherits", "verify-full", url.Values{"test_mode": {"1"}, "test_db_sslmode": {""}}, "verify-full", "verify-full", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := isolatedSettingsHandler(t, &arxbase.Config{TestDBName: "ArxDev", DBSSLMode: c.cur})
			if err := arxbase.SaveLocal(&arxbase.LocalConfig{DBSSLMode: c.cur}); err != nil {
				t.Fatal(err)
			}
			var dialed string
			h.connectDB = func(dsn string) (*sql.DB, error) { dialed = dsn; return nil, errors.New("x") }
			form := url.Values{"db_server": {"db1"}, "db_name": {"ArxProd"}, "db_user": {"u"}, "db_password": {"pw"}}
			for k, v := range c.form {
				form[k] = v
			}
			h.SettingsSave(httptest.NewRecorder(), postSettingsAsAdmin(form))

			if !strings.HasSuffix(dialed, "?sslmode="+c.wantDSN) {
				t.Errorf("dialed %q, want sslmode=%s", dialed, c.wantDSN)
			}
			local, err := arxbase.LoadLocal()
			if err != nil {
				t.Fatal(err)
			}
			if local.DBSSLMode != c.wantLocal || local.TestDBSSLMode != c.wantTest {
				t.Errorf("saved %q / test %q, want %q / %q", local.DBSSLMode, local.TestDBSSLMode, c.wantLocal, c.wantTest)
			}
		})
	}
}

func postSettingsAsAdmin(vals url.Values) *http.Request {
	req := postSettings(vals)
	return req.WithContext(context.WithValue(req.Context(), ctxUserKey, &User{ID: 7, Username: "admin", IsAdmin: true}))
}

// While the database is unusable anyone may save Settings, but turning the certificate check
// off takes a connect with a typed password: the next start would otherwise send the stored
// one to an unverified server (#683).
func TestSettingsSave_AnonymousCantTurnOffCertificateCheck(t *testing.T) {
	for _, c := range []struct {
		name               string
		curProd, curTest   string
		prod, test         string // posted
		password           string
		connects           bool
		wantProd, wantTest string
	}{
		{"no password", "verify-full", "", "require", "", "", false, "verify-full", ""},
		{"connect fails", "verify-full", "", "require", "", "pw", false, "verify-full", ""},
		{"test override", "verify-full", "", "verify-full", "require", "", false, "verify-full", ""},
		{"test check removed", "require", "verify-full", "require", "", "", false, "require", "verify-full"},
		{"connects", "verify-full", "", "require", "", "pw", true, "require", ""},
		{"turning on is allowed", "", "", "verify-full", "", "", false, "verify-full", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := isolatedSettingsHandler(t, &arxbase.Config{
				DBServer: "db1", DBName: "ArxProd", DBUser: "u", DBPassword: "stored", TestDBName: "ArxDev",
				DBSSLMode: c.curProd, TestDBSSLMode: c.curTest,
			})
			h.connectDB = func(string) (*sql.DB, error) {
				if c.connects {
					return sql.Open("failing-driver", "")
				}
				return nil, errors.New("x")
			}
			// local.json starts missing, as after a damaged one: the kept choice must be written.
			rec := httptest.NewRecorder()
			h.SettingsSave(rec, postSettings(url.Values{
				"db_server": {"db1"}, "db_name": {"ArxProd"}, "db_user": {"u"}, "db_password": {c.password},
				"db_sslmode": {c.prod}, "test_db_sslmode": {c.test},
			}))
			checkSSLModes(t, h, c.wantProd, c.wantTest)
			kept := c.wantProd != c.prod || c.wantTest != c.test
			if got := strings.Contains(rec.Body.String(), "Server Certificate was left unchanged"); got != kept {
				t.Errorf("says left unchanged = %v, want %v", got, kept)
			}
		})
	}
}

// Turning the check on for the working server it then fails must not be saved: the app would
// keep running and break at the next start (#683).
func TestSettingsSave_FailedCertificateCheckNotSaved(t *testing.T) {
	for _, c := range []struct {
		name, server string
		err          error
		want         string
	}{
		{"certificate refused", "db1", x509.UnknownAuthorityError{}, "require"},
		{"other failure", "db1", errors.New("x"), "verify-full"},
		{"new server", "db2", x509.UnknownAuthorityError{}, "verify-full"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := restrictedHandler(t) // live connection; the admin below makes the save unrestricted
			h.update(func(s *runtimeState) { s.cfg.DBSSLMode = "require" })
			h.connectDB = func(string) (*sql.DB, error) { return nil, c.err }
			rec := httptest.NewRecorder()
			h.SettingsSave(rec, postSettingsAsAdmin(restrictedForm(url.Values{
				"db_server": {c.server}, "db_password": {"pw"}, "db_sslmode": {"verify-full"}, "test_db_sslmode": {""},
			})))
			checkSSLModes(t, h, c.want, "")
			if got := strings.Contains(rec.Body.String(), "Server Certificate was left unchanged"); got != (c.want == "require") {
				t.Errorf("says left unchanged = %v, want %v", got, c.want == "require")
			}
		})
	}
}

// checkSSLModes compares both the live config and config/local.json.
func checkSSLModes(t *testing.T, h *Handler, prod, test string) {
	t.Helper()
	if c := h.cfg(); c.DBSSLMode != prod || c.TestDBSSLMode != test {
		t.Errorf("live = %q / %q, want %q / %q", c.DBSSLMode, c.TestDBSSLMode, prod, test)
	}
	local, err := arxbase.LoadLocal()
	if err != nil {
		t.Fatal(err)
	}
	if local.DBSSLMode != prod || local.TestDBSSLMode != test {
		t.Errorf("saved = %q / %q, want %q / %q", local.DBSSLMode, local.TestDBSSLMode, prod, test)
	}
}

// A signed-out save can't change the certificate check: a different value is refused, and
// leaving it out keeps the current one.
func TestSettingsSave_Restricted_SSLMode(t *testing.T) {
	for _, c := range []struct {
		name, prod, test string // current
		form             url.Values
		refused          bool
	}{
		{"prod weakened", "verify-full", "", url.Values{"db_sslmode": {"require"}}, true},
		{"test weakened", "verify-full", "", url.Values{"test_db_sslmode": {"require"}}, true},
		{"left out", "verify-full", "verify-full", nil, false},
		{"blank is require", "", "", url.Values{"db_sslmode": {"require"}}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := restrictedHandler(t)
			h.update(func(s *runtimeState) { s.cfg.DBSSLMode, s.cfg.TestDBSSLMode = c.prod, c.test })
			var dialed string
			h.connectDB = func(dsn string) (*sql.DB, error) { dialed = dsn; return nil, errors.New("x") }
			form := restrictedForm(url.Values{"test_mode": {"1"}, "db_password": {"pw"}})
			for k, v := range c.form {
				form[k] = v
			}
			rec := httptest.NewRecorder()
			h.SettingsSave(rec, postSettings(form))

			if refused := strings.Contains(rec.Body.String(), "sign in as an admin to change the server"); refused != c.refused {
				t.Errorf("refused = %v, want %v", refused, c.refused)
			}
			if c.refused && dialed != "" {
				t.Error("connectDB was called for a refused save")
			}
			if want := "?sslmode=" + arxbase.NormalizeSSLMode(c.prod); !c.refused && !strings.HasSuffix(dialed, want) {
				t.Errorf("dialed %q, want %s", dialed, want)
			}
			if cfg := h.cfg(); cfg.DBSSLMode != c.prod || cfg.TestDBSSLMode != c.test {
				t.Errorf("live modes = %q / %q, want %q / %q", cfg.DBSSLMode, cfg.TestDBSSLMode, c.prod, c.test)
			}
		})
	}
}

// Verify is preselected only when no server is configured yet; an existing install shows
// what it uses.
func TestSettingsPage_SSLModeDefault(t *testing.T) {
	for _, c := range []struct {
		name, server, testServer, mode, want string
	}{
		{"new install", "", "", "", "verify-full"},
		{"existing install", "db1", "", "", "require"},
		{"existing install, test profile only", "", "db2", "", "require"},
		{"verifying", "db1", "", "verify-full", "verify-full"},
	} {
		h := isolatedSettingsHandler(t, &arxbase.Config{DBServer: c.server, TestDBServer: c.testServer, DBSSLMode: c.mode})
		data := h.settingsData(httptest.NewRequest(http.MethodGet, "/settings", nil), nil)
		if got := data["DBSSLMode"]; got != c.want {
			t.Errorf("%s: DBSSLMode = %v, want %s", c.name, got, c.want)
		}
	}
}

func TestSettingsPage_SSLModeFields(t *testing.T) {
	out := renderSettingsPage(t, map[string]any{"DBSSLMode": "verify-full", "TestDBSSLMode": "require"})
	prod := between(t, out, `<select name="db_sslmode"`, "</select>")
	test := between(t, out, `<select name="test_db_sslmode"`, "</select>")
	requireContains(t, "production", prod, `value="verify-full" selected`)
	requireContains(t, "test", test, `value="require" selected`, `value=""`)
	if strings.Contains(prod+test, "disabled") {
		t.Error("disabled for an admin")
	}

	out = renderSettingsPage(t, map[string]any{"Connected": false, "ConnectionOnly": true, "CurrentUser": nil, "DBSSLMode": "verify-full", "TestDBSSLMode": ""})
	for _, n := range []string{"db_sslmode", "test_db_sslmode"} {
		if !strings.Contains(between(t, out, `<select name="`+n+`"`, ">"), "disabled") {
			t.Errorf("%s not disabled when signed out", n)
		}
	}
}
