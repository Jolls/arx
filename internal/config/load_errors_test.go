package config

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Corrupt or unreadable config files (#507): the error is recorded and logged without the
// file's contents, a corrupt local.json keeps the secrets migration pending, and a Settings
// save sets a corrupt file aside before rewriting it.

func secretsFile(t *testing.T) string {
	t.Helper()
	p, err := secretsPath()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func writeSecretsFile(t *testing.T, contents string) {
	t.Helper()
	p := secretsFile(t)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("%s exists (stat err %v), want missing", path, err)
	}
}

func TestLoadLocal_MissingFileIsEmpty(t *testing.T) {
	isolateStores(t)
	lc, err := LoadLocal()
	if err != nil || lc == nil {
		t.Fatalf("LoadLocal() = %v, %v; want non-nil, nil", lc, err)
	}
}

func TestLoadSecrets_NoFilesWritesNothing(t *testing.T) {
	isolateStores(t)
	sc, err := LoadSecrets()
	if err != nil || sc == nil || *sc != (SecretsConfig{}) {
		t.Fatalf("LoadSecrets() = %+v, %v; want empty, nil", sc, err)
	}
	mustNotExist(t, secretsFile(t))
}

func TestLoad_CorruptLocalRecorded(t *testing.T) {
	isolateStores(t)
	clearConfigEnv(t)
	writeLocalJSON(t, `{"db_password":"s3cret-marker" x}`)
	logs := captureLog(t)

	cfg := Load("v0")
	if !strings.Contains(cfg.LocalLoadError, "local.json") || !strings.Contains(cfg.LocalLoadError, "not valid JSON") {
		t.Errorf("LocalLoadError = %q, want the file and 'not valid JSON'", cfg.LocalLoadError)
	}
	if !strings.Contains(logs.String(), "local.json") {
		t.Errorf("log does not name local.json: %q", logs.String())
	}
	if strings.Contains(cfg.LocalLoadError+logs.String(), "s3cret-marker") {
		t.Error("file contents leaked into the error or log")
	}
}

func TestLoad_UnreadableLocalRecorded(t *testing.T) {
	isolateStores(t)
	clearConfigEnv(t)
	if err := os.MkdirAll("config/local.json", 0755); err != nil {
		t.Fatal(err)
	}
	cfg := Load("v0")
	if !strings.Contains(cfg.LocalLoadError, "local.json") || strings.Contains(cfg.LocalLoadError, "not valid JSON") {
		t.Errorf("LocalLoadError = %q, want a read error naming local.json", cfg.LocalLoadError)
	}
}

func TestLoad_CorruptSecretsRecorded(t *testing.T) {
	isolateStores(t)
	clearConfigEnv(t)
	writeLocalJSON(t, "{}")
	writeSecretsFile(t, "{bad")

	cfg := Load("v0")
	if !strings.Contains(cfg.SecretsLoadError, "local.json") || !strings.Contains(cfg.SecretsLoadError, "not valid JSON") {
		t.Errorf("SecretsLoadError = %q, want the file and 'not valid JSON'", cfg.SecretsLoadError)
	}
	if cfg.LocalLoadError != "" {
		t.Errorf("LocalLoadError = %q, want empty", cfg.LocalLoadError)
	}
}

func TestLoadSecrets_CorruptLocalKeepsMigrationPending(t *testing.T) {
	isolateStores(t)
	clearConfigEnv(t)
	writeLocalJSON(t, `{"db_password":"sekret",`)

	if sc, err := LoadSecrets(); sc != nil || err != nil {
		t.Fatalf("LoadSecrets() = %+v, %v; want nil, nil (migration pending)", sc, err)
	}
	Load("v0")
	mustNotExist(t, secretsFile(t))

	writeLocalJSON(t, `{"db_password":"sekret"}`)
	sc, err := LoadSecrets()
	if err != nil || sc == nil || sc.DBPassword != "sekret" {
		t.Fatalf("after repair LoadSecrets() = %+v, %v; want the migrated password", sc, err)
	}
}

func TestLoadSecrets_UnreadableLocalKeepsMigrationPending(t *testing.T) {
	isolateStores(t)
	clearConfigEnv(t)
	if err := os.MkdirAll("config/local.json", 0755); err != nil {
		t.Fatal(err)
	}
	if sc, err := LoadSecrets(); sc != nil || err != nil {
		t.Fatalf("LoadSecrets() = %+v, %v; want nil, nil (migration pending)", sc, err)
	}
	Load("v0")
	mustNotExist(t, secretsFile(t))
}

func TestLoadLocal_CorruptIsErrCorrupt(t *testing.T) {
	isolateStores(t)
	writeLocalJSON(t, "{bad")
	_, err := LoadLocal()
	if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "config/local.json") {
		t.Fatalf("LoadLocal() err = %v, want ErrCorrupt naming config/local.json", err)
	}
}

func TestSaveLocalAfterLoad_ReplacesOldBadFile(t *testing.T) {
	isolateStores(t)
	writeLocalJSON(t, "{bad")
	if err := os.WriteFile("config/local.bad.json", []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	_, loadErr := LoadLocal()
	if err := SaveLocalAfterLoad(&LocalConfig{DBServer: "new"}, loadErr); err != nil {
		t.Fatalf("SaveLocalAfterLoad: %v", err)
	}
	if b, _ := os.ReadFile("config/local.bad.json"); string(b) != "{bad" {
		t.Errorf("local.bad.json = %q, want the corrupt file", b)
	}
	if lc, err := LoadLocal(); err != nil || lc.DBServer != "new" {
		t.Errorf("LoadLocal() = %+v, %v; want DBServer new", lc, err)
	}
}

// A damaged local.json may have held verify-full, so the lost choice counts as verify, not as
// the blank that means require (#683).
func TestLoad_CorruptLocalVerifiesCertificate(t *testing.T) {
	for _, c := range []struct{ name, local, env, want string }{
		{"corrupt", "{", "", SSLModeVerifyFull},
		{"corrupt, set in env", "{", SSLModeRequire, SSLModeRequire},
		{"readable", "{}", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			isolateStores(t)
			clearConfigEnv(t)
			writeLocalJSON(t, c.local)
			t.Setenv("DB_SSLMODE", c.env)
			if got := Load("v0").DBSSLMode; got != c.want {
				t.Errorf("DBSSLMode = %q, want %q", got, c.want)
			}
		})
	}
}
