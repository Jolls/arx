package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	arxbase "arx/internal/config"
)

// Corrupt or unreadable config files on a Settings save (#507): a corrupt file is set aside
// as local.bad.json and rewritten; an unreadable one is left alone and the save says so.

func userSecretsFile(t *testing.T) string {
	t.Helper()
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "Arx", "local.json")
}

func writeFileT(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func readFileT(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func mustContain(t *testing.T, label, body string, wants ...string) {
	t.Helper()
	for _, s := range wants {
		if !strings.Contains(body, s) {
			t.Errorf("%s: body missing %q", label, s)
		}
	}
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// saveTestServer posts an anonymous Settings save that changes only test_db_server.
func saveTestServer(t *testing.T, h *Handler) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.SettingsSave(rec, postSettings(url.Values{"test_db_server": {"x"}}))
	if rec.Code != http.StatusOK {
		t.Fatalf("SettingsSave status %d, want 200", rec.Code)
	}
	return rec.Body.String()
}

func TestSettingsSave_ValidFilesNoBadFile(t *testing.T) {
	h := isolatedSettingsHandler(t, &arxbase.Config{})
	writeFileT(t, "config/local.json", `{"db_server":"keep"}`)
	writeFileT(t, userSecretsFile(t), `{"session_secret":"keep-secret"}`)

	saveTestServer(t, h)

	for _, p := range []string{"config/local.bad.json", filepath.Join(filepath.Dir(userSecretsFile(t)), "local.bad.json")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s exists after a clean save", p)
		}
	}
	if lc, err := arxbase.LoadLocal(); err != nil || lc.DBServer != "keep" {
		t.Errorf("LoadLocal() = %+v, %v; want DBServer keep", lc, err)
	}
	if sc, err := arxbase.LoadSecrets(); err != nil || sc.SessionSecret != "keep-secret" {
		t.Errorf("LoadSecrets() = %+v, %v; want SessionSecret kept", sc, err)
	}
}

func TestSettingsSave_CorruptLocalSetAside(t *testing.T) {
	h := isolatedSettingsHandler(t, &arxbase.Config{})
	writeFileT(t, "config/local.json", "{bad")

	saveTestServer(t, h)

	if got := readFileT(t, "config/local.bad.json"); got != "{bad" {
		t.Errorf("local.bad.json = %q, want the corrupt file", got)
	}
	if lc, err := arxbase.LoadLocal(); err != nil || lc.TestDBServer != "x" {
		t.Errorf("LoadLocal() = %+v, %v; want TestDBServer x", lc, err)
	}
}

func TestSettingsSave_UnreadableLocalNotWritten(t *testing.T) {
	h := isolatedSettingsHandler(t, &arxbase.Config{})
	if err := os.MkdirAll("config/local.json", 0755); err != nil {
		t.Fatal(err)
	}

	body := saveTestServer(t, h)

	mustContain(t, "unreadable local", body, "Could not save config/local.json")
	if !isDir("config/local.json") {
		t.Error("config/local.json is no longer the original directory")
	}
	if _, err := os.Stat(userSecretsFile(t)); err != nil {
		t.Errorf("secrets file not written: %v", err)
	}
}

func TestSettingsSave_LocalRenameFailsNotWritten(t *testing.T) {
	h := isolatedSettingsHandler(t, &arxbase.Config{})
	writeFileT(t, "config/local.json", "{bad")
	writeFileT(t, "config/local.bad.json/keep", "x") // non-empty dir: the rename fails

	body := saveTestServer(t, h)

	mustContain(t, "rename fails", body, "Could not save config/local.json")
	if got := readFileT(t, "config/local.json"); got != "{bad" {
		t.Errorf("local.json = %q, want it left unchanged", got)
	}
}

func TestSettingsSave_CorruptSecretsSetAside(t *testing.T) {
	h := isolatedSettingsHandler(t, &arxbase.Config{})
	sf := userSecretsFile(t)
	writeFileT(t, sf, "{bad")

	saveTestServer(t, h)

	if got := readFileT(t, filepath.Join(filepath.Dir(sf), "local.bad.json")); got != "{bad" {
		t.Errorf("secrets local.bad.json = %q, want the corrupt file", got)
	}
	if _, err := arxbase.LoadSecrets(); err != nil {
		t.Errorf("secrets file not valid after save: %v", err)
	}
}

func TestSettingsSave_UnreadableSecretsNotWritten(t *testing.T) {
	h := isolatedSettingsHandler(t, &arxbase.Config{})
	if err := os.MkdirAll(userSecretsFile(t), 0755); err != nil {
		t.Fatal(err)
	}

	body := saveTestServer(t, h)

	mustContain(t, "unreadable secrets", body, "Could not save the per-user secrets file")
	if lc, err := arxbase.LoadLocal(); err != nil || lc.TestDBServer != "x" {
		t.Errorf("LoadLocal() = %+v, %v; want TestDBServer x", lc, err)
	}
}

func TestSettingsSave_ClearsLoadWarningAfterRewrite(t *testing.T) {
	h := isolatedSettingsHandler(t, &arxbase.Config{LocalLoadError: "config/local.json: not valid JSON"})
	writeFileT(t, "config/local.json", "{bad")

	saveTestServer(t, h)

	if got := h.cfg().LocalLoadError; got != "" {
		t.Errorf("LocalLoadError = %q after a successful rewrite, want empty", got)
	}
}

func TestSettings_ShowsLoadWarnings(t *testing.T) {
	h := isolatedSettingsHandler(t, &arxbase.Config{
		LocalLoadError:   "config/local.json: not valid JSON",
		SecretsLoadError: "S: not valid JSON",
	})
	rec := httptest.NewRecorder()
	h.Settings(rec, httptest.NewRequest(http.MethodGet, "/settings", nil))
	body := rec.Body.String()
	mustContain(t, "settings", body, "config/local.json: not valid JSON", "S: not valid JSON", "alert-warning")
	if strings.Count(body, "not valid JSON") < 2 {
		t.Error("both load warnings should render")
	}
}
