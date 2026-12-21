package main

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	arxbase "arx/internal/config"
)

// restrictedHandler is a Handler on a "live" connection with a signed-out caller, which
// is what makes SettingsSave restrict the save (#401): only the passwords and Test Mode
// may change.
func restrictedHandler(t *testing.T) *Handler {
	t.Helper()
	cfg := &arxbase.Config{
		DBServer: "db1", DBName: "ArxProd", DBUser: "u",
		TestDBName:     "ArxDev",
		DocControlRoot: "/orig/docs",
		DebugMode:      true,
	}
	h := isolatedSettingsHandler(t, cfg)
	db, err := sql.Open("failing-driver", "")
	if err != nil {
		t.Fatal(err)
	}
	h.update(func(s *runtimeState) { s.conn = &dbConn{db: db} })
	return h
}

func restrictedForm(extra url.Values) url.Values {
	v := url.Values{
		"db_server": {"db1"}, "db_name": {"ArxProd"}, "db_user": {"u"},
		"test_db_name":     {"ArxDev"},
		"doc_control_root": {"/hacked/docs"},
		// debug_mode left out: a restricted save must not turn it off.
	}
	for k, vs := range extra {
		v[k] = vs
	}
	return v
}

func localJSONExists() bool {
	_, err := os.Stat(filepath.Join("config", "local.json"))
	return err == nil
}

// A forged post that changes the connection target is refused and nothing is written.
// The refusal message is shown to the user as-is.
func TestSettingsForm_Restrict_Message(t *testing.T) {
	f := &settingsForm{restricted: true, dbServer: "other-server"}
	err := f.restrict(&arxbase.Config{DBServer: "server"})
	if want := "Nothing was saved: sign in as an admin to change the server, database or user."; err == nil || err.Error() != want {
		t.Errorf("restrict err = %v, want %q", err, want)
	}
}

func TestSettingsSave_Restricted_TargetChangeRefused(t *testing.T) {
	h := restrictedHandler(t)
	dialed := false
	h.connectDB = func(string) (*sql.DB, error) { dialed = true; return nil, errors.New("x") }

	rec := httptest.NewRecorder()
	h.SettingsSave(rec, postSettings(restrictedForm(url.Values{"db_server": {"evil"}, "db_password": {"pw"}})))

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "sign in as an admin to change the server") {
		t.Errorf("status %d, want 200 with the admin message. body: %s", rec.Code, rec.Body.String())
	}
	if dialed {
		t.Error("connectDB was called for a refused save")
	}
	if localJSONExists() {
		t.Error("config/local.json was written for a refused save")
	}
	if got := h.cfg().DBServer; got != "db1" {
		t.Errorf("cfg.DBServer = %q, want db1", got)
	}
}

// A restricted save whose connect fails persists and applies nothing.
func TestSettingsSave_Restricted_ConnectFailureChangesNothing(t *testing.T) {
	h := restrictedHandler(t)
	h.connectDB = func(string) (*sql.DB, error) { return nil, errors.New("connection refused") }

	rec := httptest.NewRecorder()
	h.SettingsSave(rec, postSettings(restrictedForm(url.Values{"test_mode": {"1"}, "test_db_password": {"tp"}})))

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Could not connect to the database") {
		t.Errorf("status %d, want 200 with the connect error. body: %s", rec.Code, rec.Body.String())
	}
	if localJSONExists() {
		t.Error("config/local.json was written although the connect failed")
	}
	if c := h.cfg(); c.TestMode || c.DocControlRoot != "/orig/docs" || !c.DebugMode {
		t.Errorf("live config changed after a failed restricted connect: %+v", c)
	}
}

// A restricted save that connects takes the passwords and Test Mode, pins the file
// paths and debug mode, saves only the active profile's password, and sends the user
// to /login.
func TestSettingsSave_Restricted_ConnectSwapsAndPins(t *testing.T) {
	h := restrictedHandler(t)
	h.connectDB = func(string) (*sql.DB, error) { return sql.Open("failing-driver", "") }

	// Test Mode on: the test password is the one that belongs to the active profile.
	rec := httptest.NewRecorder()
	h.SettingsSave(rec, postSettings(restrictedForm(url.Values{
		"test_mode": {"1"}, "db_password": {"prod-pw"}, "test_db_password": {"test-pw"},
	})))

	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login?notice=") {
		t.Fatalf("status %d Location %q, want 303 to /login?notice=", rec.Code, rec.Header().Get("Location"))
	}
	c := h.cfg()
	if !c.TestMode || c.DocControlRoot != "/orig/docs" || !c.DebugMode {
		t.Errorf("live config: TestMode=%v DocControlRoot=%q DebugMode=%v, want true, /orig/docs, true", c.TestMode, c.DocControlRoot, c.DebugMode)
	}
	local, err := arxbase.LoadLocal()
	if err != nil {
		t.Fatal(err)
	}
	if local.DocControlRoot != "" || local.DebugMode {
		t.Errorf("local.json took a pinned field: DocControlRoot=%q DebugMode=%v", local.DocControlRoot, local.DebugMode)
	}
	if local.TestMode == nil || !*local.TestMode {
		t.Errorf("local.TestMode = %v, want true", local.TestMode)
	}
	secrets, err := arxbase.LoadSecrets()
	if err != nil {
		t.Fatal(err)
	}
	if secrets.TestDBPassword != "test-pw" || secrets.DBPassword != "" {
		t.Errorf("secrets = %+v, want only the test password saved", secrets)
	}
}
