package config

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log"
	"os"

	"github.com/joho/godotenv"
)

// ExpectedSchemaVersion is the app_config schema_version this build requires.
// Bump this ONLY for non-backward-compatible schema changes — ones where the previous
// binary can no longer run against the migrated DB (dropped/renamed columns or tables,
// type changes, repurposed columns). Additive changes (new nullable or defaulted columns,
// new tables) are backward-compatible and must NOT bump this — the old binary ignores them.
const ExpectedSchemaVersion = "14"

// Config holds all configuration for the Arx application.
//
// The Test* connection fields form a second connection profile used while test
// mode is active. Each Test* field overrides its prod counterpart only when
// non-empty; a blank field inherits the prod value. This lets test mode point
// at an entirely separate server/credentials while keeping the historical
// same-server, name-only swap working when only TestDBName is set.
type Config struct {
	Version             string
	Port                string
	DBServer            string
	DBName              string
	DBUser              string
	DBPassword          string // from the per-user secrets store only — never stored in .env
	TestDBServer        string // test-mode override; inherits DBServer when blank
	TestDBName          string // database to use in test mode (default "ArxDev")
	TestDBUser          string // test-mode override; inherits DBUser when blank
	TestDBPassword      string // from the per-user secrets store only; inherits DBPassword when blank
	DBSSLMode           string // SSLModeRequire (also when blank) or SSLModeVerifyFull; see NormalizeSSLMode
	TestDBSSLMode       string // test-mode override; inherits DBSSLMode when blank
	SessionSecret       string
	DocControlRoot      string
	TestMode            bool
	DebugMode           bool
	POFolderRoot        string
	SupplierFilesRoot   string
	ImageRoot           string // used by Test Records; stored/displayed here so settings save round-trips it
	DigiKeyClientID     string // loaded from app_config after DB connect (#60); never in .env or config/local.json
	DigiKeyClientSecret string
	// Load errors for config/local.json and the per-user secrets file (#507). A missing
	// file is not an error. Shown on Settings; a Settings save that rewrites a file
	// clears its error.
	LocalLoadError   string
	SecretsLoadError string
}

// DigiKeyEnabled reports whether a client ID/secret pair has been configured.
func (c *Config) DigiKeyEnabled() bool {
	return c.DigiKeyClientID != "" && c.DigiKeyClientSecret != ""
}

// Load reads configuration from .env files, environment variables, and
// config/local.json. Later sources win over earlier ones.
// version is injected via -ldflags at build time (e.g. arx/arx_go.AppVersion).
func Load(version string) *Config {
	// Prefer a shared repo-root .env; fall back to an app-local one.
	if err := godotenv.Load("../.env"); err != nil {
		if err := godotenv.Load(); err != nil {
			log.Println("no .env file found, reading from environment")
		}
	}

	// LoadLocal fails only when local.json exists but is unreadable/corrupt (logged and
	// shown on Settings); a missing file yields an empty config.
	local, localErr := LoadLocal()
	if localErr != nil {
		log.Printf("warning: config file not loaded: %v", localErr)
		local = &LocalConfig{}
	}

	// A non-blank local.json value always wins over the environment.
	//
	// ExpandUserPath expands a %USERPROFILE% token in the four folder roots so a
	// shared config/local.json (e.g. Arx.exe on a shared OneDrive folder) resolves
	// under whichever user's profile is running it, instead of the path the
	// last user to save Settings happened to have (#731).
	cfg := &Config{
		Version:           version,
		Port:              cmp.Or(os.Getenv("PM_PORT"), os.Getenv("PORT"), "4568"),
		DBServer:          cmp.Or(local.DBServer, os.Getenv("DB_SERVER")),
		DBName:            cmp.Or(local.DBName, os.Getenv("DB_NAME")),
		DBUser:            cmp.Or(local.DBUser, os.Getenv("DB_USER")),
		DBSSLMode:         cmp.Or(local.DBSSLMode, os.Getenv("DB_SSLMODE")),
		TestDBServer:      cmp.Or(local.TestDBServer, os.Getenv("TEST_DB_SERVER")),
		TestDBName:        cmp.Or(local.TestDBName, os.Getenv("TEST_DB_NAME"), "ArxDev"),
		TestDBUser:        cmp.Or(local.TestDBUser, os.Getenv("TEST_DB_USER")),
		TestDBSSLMode:     cmp.Or(local.TestDBSSLMode, os.Getenv("TEST_DB_SSLMODE")),
		DocControlRoot:    ExpandUserPath(cmp.Or(local.DocControlRoot, os.Getenv("DOC_CONTROL_ROOT"))),
		POFolderRoot:      ExpandUserPath(cmp.Or(local.POFolderRoot, os.Getenv("PO_FOLDER_ROOT"))),
		SupplierFilesRoot: ExpandUserPath(cmp.Or(local.SupplierFilesRoot, os.Getenv("SUPPLIER_FILES_ROOT"))),
		ImageRoot:         ExpandUserPath(cmp.Or(local.ImageRoot, os.Getenv("IMAGE_ROOT"))),
		TestMode:          os.Getenv("TEST_MODE") == "true",
		DebugMode:         local.DebugMode || os.Getenv("DEBUG_MODE") == "true",
	}
	if local.TestMode != nil { // unlike debug_mode, an explicit false wins too
		cfg.TestMode = *local.TestMode
	}
	if localErr != nil {
		cfg.LocalLoadError = localErr.Error()
		// The saved choice is unknown, so don't fall back to connecting unverified (#683).
		cfg.DBSSLMode = cmp.Or(cfg.DBSSLMode, SSLModeVerifyFull)
	}

	// Secrets (DB passwords, session secret) live in a per-user store, not the
	// shared config/local.json, so a shared exe does not leak them (#732). A nil
	// return means the store is unavailable or the migration is pending — leave
	// passwords empty (re-prompt).
	secrets, err := LoadSecrets()
	if err != nil {
		log.Printf("warning: per-user secrets file not loaded: %v", err)
		cfg.SecretsLoadError = err.Error()
	}
	if secrets != nil {
		cfg.DBPassword = secrets.DBPassword
		cfg.TestDBPassword = secrets.TestDBPassword
	}

	// Resolve the session secret used to sign session cookies. Precedence:
	// explicit SESSION_SECRET env, then the persisted per-user secret, else
	// generate a strong random one and persist it. Never fall back to a shared
	// constant — a known key lets anyone forge a valid session cookie (#648;
	// regression of #352, lost in the two-app merge).
	cfg.SessionSecret = resolveSessionSecret(secrets)

	return cfg
}

const (
	minSessionSecretLen = 32
	// placeholderSessionSecret is the publicly known value the old .env.example shipped.
	placeholderSessionSecret = "change-me-to-something-long-and-random"
)

// resolveSessionSecret returns the session-signing key, generating and persisting
// a random one to the per-user secrets store when neither the environment nor the
// store supplies it. It only writes when the store was readable (secrets != nil),
// so an unavailable store is never clobbered — in that case an ephemeral
// per-process key is used.
func resolveSessionSecret(secrets *SecretsConfig) string {
	if env := os.Getenv("SESSION_SECRET"); env != "" {
		if len(env) >= minSessionSecretLen && env != placeholderSessionSecret {
			return env
		}
		log.Println("warning: ignoring SESSION_SECRET (placeholder or shorter than 32 bytes); using the generated per-user key")
	}
	if secrets != nil && secrets.SessionSecret != "" {
		return secrets.SessionSecret
	}

	secret := randomSecret()
	if secrets != nil {
		secrets.SessionSecret = secret
		if err := SaveSecrets(secrets); err != nil {
			log.Printf("warning: could not persist generated session secret: %v", err)
		}
	} else {
		log.Println("warning: secrets store unavailable; using an ephemeral session secret (sessions will not survive a restart)")
	}
	return secret
}

// randomSecret returns 32 bytes of crypto/rand entropy, base64url-encoded.
// A crypto/rand failure is unrecoverable for a secure default, so it panics
// (fail closed) rather than returning a weak or empty key.
func randomSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// CheckSchemaVersion queries app_config for schema_version. err is
// set when the query itself failed (DB unreachable/misconfigured —
// distinct from a working DB on an old schema). mismatch is non-empty when
// the query succeeded but returned an unexpected version. get reads one
// app_config value (the handler passes a service over its logging wrapper).
func CheckSchemaVersion(ctx context.Context,
	get func(ctx context.Context, key string) (string, error)) (mismatch string, err error) {
	val, err := get(ctx, "schema_version")
	if err != nil {
		return "", err
	}
	if val != ExpectedSchemaVersion {
		return fmt.Sprintf("DB schema v%s, app expects v%s", val, ExpectedSchemaVersion), nil
	}
	return "", nil
}
