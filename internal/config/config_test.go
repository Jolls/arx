package config

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// clearConfigEnv unsets every env var Load() reads, so the developer's real
// shell environment never leaks into these tests. Uses os.Unsetenv (not
// t.Setenv("", "")) because godotenv.Load only fills vars that are genuinely
// absent from the process environment — a var set to "" still counts as
// present and blocks .env from supplying it.
func clearConfigEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"PM_PORT", "PORT", "DB_SERVER", "DB_NAME",
		"TEST_DB_SERVER", "TEST_DB_NAME", "TEST_DB_USER",
		"DB_SSLMODE", "TEST_DB_SSLMODE",
		"DB_USER", "DOC_CONTROL_ROOT", "TEST_MODE", "DEBUG_MODE",
		"PO_FOLDER_ROOT", "SUPPLIER_FILES_ROOT", "IMAGE_ROOT",
		"SESSION_SECRET",
	}
	orig := make(map[string]string, len(keys))
	origSet := make(map[string]bool, len(keys))
	for _, k := range keys {
		orig[k], origSet[k] = os.LookupEnv(k)
		os.Unsetenv(k)
	}
	t.Cleanup(func() {
		for _, k := range keys {
			if origSet[k] {
				os.Setenv(k, orig[k])
			}
		}
	})
}

// writeLocalJSON writes config/local.json in the current (isolated) cwd.
// Called after isolateStores(t) has already Chdir'd into a temp dir. Always
// write this file (even "{}") so LoadLocal reads the test's file, not a missing one.
func writeLocalJSON(t *testing.T, contents string) {
	t.Helper()
	if err := os.MkdirAll("config", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("config/local.json", []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

// TestLoad_Defaults confirms code defaults with every source isolated/empty.
func TestLoad_Defaults(t *testing.T) {
	isolateStores(t)
	clearConfigEnv(t)
	writeLocalJSON(t, "{}")

	cfg := Load("v0")

	if cfg.TestDBName != "ArxDev" {
		t.Errorf("TestDBName = %q, want %q (code default)", cfg.TestDBName, "ArxDev")
	}
	if cfg.TestMode != false {
		t.Errorf("TestMode = %v, want false", cfg.TestMode)
	}
	if cfg.DBServer != "" {
		t.Errorf("DBServer = %q, want empty", cfg.DBServer)
	}
	if cfg.DBName != "" {
		t.Errorf("DBName = %q, want empty", cfg.DBName)
	}
}

// TestLoad_EnvVarsApply confirms env vars alone reach the Config.
func TestLoad_EnvVarsApply(t *testing.T) {
	isolateStores(t)
	clearConfigEnv(t)
	writeLocalJSON(t, "{}")

	t.Setenv("DB_SERVER", "envserver")
	t.Setenv("DB_NAME", "envdb")
	t.Setenv("TEST_DB_NAME", "EnvTestDB")
	t.Setenv("TEST_MODE", "true")

	cfg := Load("v0")

	if cfg.DBServer != "envserver" {
		t.Errorf("DBServer = %q, want %q", cfg.DBServer, "envserver")
	}
	if cfg.DBName != "envdb" {
		t.Errorf("DBName = %q, want %q", cfg.DBName, "envdb")
	}
	if cfg.TestDBName != "EnvTestDB" {
		t.Errorf("TestDBName = %q, want %q (env overrides code default)", cfg.TestDBName, "EnvTestDB")
	}
	if cfg.TestMode != true {
		t.Errorf("TestMode = %v, want true", cfg.TestMode)
	}
}

// TestLoad_EnvVarWinsOverDotEnvFile verifies a real env var beats the same key
// supplied via .env, per the documented ".env -> env vars -> local.json" order
// (a set env var is left untouched by godotenv.Load, so os.Getenv reads the
// env var, not the .env value).
func TestLoad_EnvVarWinsOverDotEnvFile(t *testing.T) {
	isolateStores(t)
	clearConfigEnv(t)

	if err := os.WriteFile(".env", []byte("DB_SERVER=dotenvserver\nDB_NAME=dotenvdb\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DB_SERVER", "realenvserver")
	writeLocalJSON(t, "{}")

	cfg := Load("v0")

	if cfg.DBServer != "realenvserver" {
		t.Errorf("DBServer = %q, want %q (env var must beat .env for the same key)", cfg.DBServer, "realenvserver")
	}
	if cfg.DBName != "dotenvdb" {
		t.Errorf("DBName = %q, want %q (.env alone, no env var, must still apply)", cfg.DBName, "dotenvdb")
	}
}

// TestLoad_LocalJSONOverridesEnvAndDotEnv confirms local.json (highest
// precedence) overrides both env var and .env values, including the *bool
// nil-vs-explicit-false semantics for TestMode.
func TestLoad_LocalJSONOverridesEnvAndDotEnv(t *testing.T) {
	isolateStores(t)
	clearConfigEnv(t)

	if err := os.WriteFile(".env", []byte("DB_SERVER=dotenvserver\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DB_SERVER", "realenvserver")
	t.Setenv("DB_NAME", "envdb")
	t.Setenv("TEST_DB_NAME", "EnvTestDB")
	t.Setenv("TEST_MODE", "true")
	writeLocalJSON(t, `{"db_server":"localserver","db_name":"localdb","test_db_name":"LocalTestDB","test_mode":false}`)

	cfg := Load("v0")

	if cfg.DBServer != "localserver" {
		t.Errorf("DBServer = %q, want %q (local.json overrides env-supplied value)", cfg.DBServer, "localserver")
	}
	if cfg.DBName != "localdb" {
		t.Errorf("DBName = %q, want %q", cfg.DBName, "localdb")
	}
	if cfg.TestDBName != "LocalTestDB" {
		t.Errorf("TestDBName = %q, want %q", cfg.TestDBName, "LocalTestDB")
	}
	if cfg.TestMode != false {
		t.Errorf("TestMode = %v, want false (local.json's explicit false must override env's true)", cfg.TestMode)
	}
}

// TestLoad_LocalJSONAbsentFieldsDoNotOverride confirms fields absent from
// local.json don't clobber an env-supplied value with a zero value.
func TestLoad_LocalJSONAbsentFieldsDoNotOverride(t *testing.T) {
	isolateStores(t)
	clearConfigEnv(t)

	t.Setenv("DB_SERVER", "envserver")
	t.Setenv("TEST_MODE", "true")
	writeLocalJSON(t, `{"db_name":"localonlydb"}`)

	cfg := Load("v0")

	if cfg.DBServer != "envserver" {
		t.Errorf("DBServer = %q, want %q (local.json omitted this field, env value must survive)", cfg.DBServer, "envserver")
	}
	if cfg.DBName != "localonlydb" {
		t.Errorf("DBName = %q, want %q", cfg.DBName, "localonlydb")
	}
	if cfg.TestMode != true {
		t.Errorf("TestMode = %v, want true (local.json's TestMode is nil since the key is absent, env value must survive)", cfg.TestMode)
	}
}

// stringFields lists every string setting that both the environment and local.json can supply.
var stringFields = []struct {
	name, env, key, def string
	get                 func(*Config) string
}{
	{"DBServer", "DB_SERVER", "db_server", "", func(c *Config) string { return c.DBServer }},
	{"DBName", "DB_NAME", "db_name", "", func(c *Config) string { return c.DBName }},
	{"DBUser", "DB_USER", "db_user", "", func(c *Config) string { return c.DBUser }},
	{"DocControlRoot", "DOC_CONTROL_ROOT", "doc_control_root", "", func(c *Config) string { return c.DocControlRoot }},
	{"POFolderRoot", "PO_FOLDER_ROOT", "po_folder_root", "", func(c *Config) string { return c.POFolderRoot }},
	{"SupplierFilesRoot", "SUPPLIER_FILES_ROOT", "supplier_files_root", "", func(c *Config) string { return c.SupplierFilesRoot }},
	{"ImageRoot", "IMAGE_ROOT", "image_root", "", func(c *Config) string { return c.ImageRoot }},
	{"TestDBServer", "TEST_DB_SERVER", "test_db_server", "", func(c *Config) string { return c.TestDBServer }},
	{"TestDBName", "TEST_DB_NAME", "test_db_name", "ArxDev", func(c *Config) string { return c.TestDBName }},
	{"TestDBUser", "TEST_DB_USER", "test_db_user", "", func(c *Config) string { return c.TestDBUser }},
	{"DBSSLMode", "DB_SSLMODE", "db_sslmode", "", func(c *Config) string { return c.DBSSLMode }},
	{"TestDBSSLMode", "TEST_DB_SSLMODE", "test_db_sslmode", "", func(c *Config) string { return c.TestDBSSLMode }},
}

// localJSON returns a local.json document with the one key set.
func localJSON(t *testing.T, key string, val any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{key: val})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLoad_StringFieldPrecedence(t *testing.T) {
	for _, f := range stringFields {
		for _, c := range []struct {
			name, local, want string
			env, dotEnv       string // env "" with setEnv is set-but-empty
			setEnv            bool
		}{
			{name: "no source", local: "{}", want: f.def},
			{name: "env only", local: "{}", setEnv: true, env: "from-env", want: "from-env"},
			{name: "local over env", local: localJSON(t, f.key, "from-local"), setEnv: true, env: "from-env", want: "from-local"},
			{name: "blank local keeps env", local: localJSON(t, f.key, ""), setEnv: true, env: "from-env", want: "from-env"},
			{name: "empty env hides .env", local: "{}", setEnv: true, dotEnv: "from-dotenv", want: f.def},
			{name: ".env only", local: "{}", dotEnv: "from-dotenv", want: "from-dotenv"},
		} {
			t.Run(f.name+"/"+c.name, func(t *testing.T) {
				isolateStores(t)
				clearConfigEnv(t)
				writeLocalJSON(t, c.local)
				if c.dotEnv != "" {
					if err := os.WriteFile(".env", []byte(f.env+"="+c.dotEnv+"\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if c.setEnv {
					t.Setenv(f.env, c.env)
				}
				if got := f.get(Load("v0")); got != c.want {
					t.Errorf("%s = %q, want %q", f.name, got, c.want)
				}
			})
		}
	}
}

func TestLoad_Port(t *testing.T) {
	for _, c := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"default", nil, "4568"},
		{"PORT", map[string]string{"PORT": "5000"}, "5000"},
		{"PM_PORT over PORT", map[string]string{"PM_PORT": "6000", "PORT": "5000"}, "6000"},
		{"empty PM_PORT", map[string]string{"PM_PORT": "", "PORT": "5000"}, "5000"},
		{"both empty", map[string]string{"PM_PORT": "", "PORT": ""}, "4568"},
	} {
		t.Run(c.name, func(t *testing.T) {
			isolateStores(t)
			clearConfigEnv(t)
			writeLocalJSON(t, "{}")
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			if got := Load("v0").Port; got != c.want {
				t.Errorf("Port = %q, want %q", got, c.want)
			}
		})
	}
}

// debug_mode:false in local.json does not turn off an env "true"; test_mode:false does.
func TestLoad_BoolPrecedence(t *testing.T) {
	for _, c := range []struct {
		name, env, local    string
		wantDebug, wantTest bool
	}{
		{"unset", "", "{}", false, false},
		{"env true", "true", "{}", true, true},
		{"env other spelling", "TRUE", "{}", false, false},
		{"env 1", "1", "{}", false, false},
		{"local true", "", `{"debug_mode":true,"test_mode":true}`, true, true},
		{"local false over env true", "true", `{"debug_mode":false,"test_mode":false}`, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			isolateStores(t)
			clearConfigEnv(t)
			writeLocalJSON(t, c.local)
			if c.env != "" {
				t.Setenv("DEBUG_MODE", c.env)
				t.Setenv("TEST_MODE", c.env)
			}
			cfg := Load("v0")
			if cfg.DebugMode != c.wantDebug || cfg.TestMode != c.wantTest {
				t.Errorf("DebugMode = %v, TestMode = %v, want %v and %v", cfg.DebugMode, cfg.TestMode, c.wantDebug, c.wantTest)
			}
		})
	}
}

func TestLoad_CorruptLocalKeepsEnv(t *testing.T) {
	isolateStores(t)
	clearConfigEnv(t)
	captureLog(t)
	writeLocalJSON(t, `{"db_server":"from-local",`)
	t.Setenv("DB_SERVER", "from-env")
	t.Setenv("TEST_MODE", "true")

	cfg := Load("v0")
	if cfg.DBServer != "from-env" || cfg.TestDBName != "ArxDev" || !cfg.TestMode || cfg.Version != "v0" {
		t.Errorf("cfg = %+v, want the env values, defaults and version", cfg)
	}
	if cfg.LocalLoadError == "" {
		t.Error("LocalLoadError is empty")
	}
}

func TestLoad_ExpandsUserProfileInRoots(t *testing.T) {
	for _, f := range stringFields {
		if !strings.HasSuffix(f.name, "Root") {
			continue
		}
		for _, src := range []string{"env", "local"} {
			t.Run(f.name+"/"+src, func(t *testing.T) {
				isolateStores(t)
				clearConfigEnv(t)
				t.Setenv("USERPROFILE", `C:\Users\bob`)
				local := "{}"
				if src == "env" {
					t.Setenv(f.env, `%USERPROFILE%\Docs`)
				} else {
					local = localJSON(t, f.key, `%USERPROFILE%\Docs`)
				}
				writeLocalJSON(t, local)
				if got, want := f.get(Load("v0")), `C:\Users\bob\Docs`; got != want {
					t.Errorf("%s = %q, want %q", f.name, got, want)
				}
			})
		}
	}
}

// Passwords come only from the per-user file; a blank test password stays blank in the config
// and inherits the prod one when the DSN is built.
func TestLoad_PasswordsFromSecretsOnly(t *testing.T) {
	isolateStores(t)
	clearConfigEnv(t)
	t.Setenv("DB_PASSWORD", "from-env")
	t.Setenv("TEST_DB_PASSWORD", "from-env")
	writeLocalJSON(t, `{"db_server":"srv","db_user":"arx","test_mode":true}`)
	writeSecretsFile(t, `{"db_password":"prodpw","session_secret":"stored"}`)

	cfg := Load("v0")
	if cfg.DBPassword != "prodpw" || cfg.TestDBPassword != "" || cfg.SessionSecret != "stored" {
		t.Errorf("DBPassword = %q, TestDBPassword = %q, SessionSecret = %q, want prodpw, blank, stored",
			cfg.DBPassword, cfg.TestDBPassword, cfg.SessionSecret)
	}
	if dsn := cfg.DSN(); !strings.Contains(dsn, "arx:prodpw@srv/ArxDev") {
		t.Errorf("DSN = %q, want the prod password on ArxDev", dsn)
	}
}

// Load persists a generated session secret, so the tests' store must be the temp one on every OS.
func TestIsolateStores_CoversSecretsPath(t *testing.T) {
	real, err := secretsPath()
	if err != nil {
		t.Skip(err)
	}
	isolateStores(t)
	if got := secretsFile(t); got == real {
		t.Fatalf("secrets path is still the real one after isolateStores")
	}
}
