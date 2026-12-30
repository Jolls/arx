package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"html/template"
	ioFS "io/fs"
	"log"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/sessions"

	"arx/internal/appconfig"
	arxbase "arx/internal/config"
	arxdb "arx/internal/db"
	"arx/internal/digikey"
	"arx/internal/parts"
)

// dbConn is an immutable snapshot of the active connection,
// swapped atomically so concurrent requests never see a torn pointer or use
// a handle mid-close (#757).
type dbConn struct {
	db *sql.DB
	// ro is a lazily-connecting read-only handle on the same server for
	// admin-authored named queries (arxdb.OpenReadOnly); nil falls back to db.
	ro *sql.DB
	// target identifies the server and database, to tie a session to them (#621).
	target string
}

// close closes both handles; safe on nil.
func (c *dbConn) close() {
	if c == nil {
		return
	}
	if c.db != nil {
		c.db.Close()
	}
	if c.ro != nil {
		c.ro.Close()
	}
}

// sameDatabase reports whether c and other point to the same server and database.
func (c *dbConn) sameDatabase(other *dbConn) bool {
	return c == other || c != nil && other != nil && c.target == other.target
}

// newDBConn pairs db with a read-only handle derived from dsn. A dsn that
// can't be parsed leaves ro nil (callers then use db). The error never
// contains the DSN (arxdb.ReadOnlyDSN strips it).
func newDBConn(db *sql.DB, dsn string) *dbConn {
	ro, err := arxdb.OpenReadOnly(dsn)
	if err != nil {
		log.Printf("arx: read-only handle unavailable: %v", err)
	}
	return &dbConn{db: db, ro: ro, target: dbTarget(dsn)}
}

// dbTarget identifies the server and database dsn points to. It is a hash because the session
// cookie, which the browser can read, carries it.
func dbTarget(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(u.Host + u.Path))
	return hex.EncodeToString(sum[:8])
}

// runtimeState is the immutable snapshot of everything SettingsSave and the
// startup loaders change at runtime (#196). Readers Load() it once and never see
// a half-applied save; writers go through Handler.update. Never mutate a
// snapshot obtained from st()/cfg() in production code.
type runtimeState struct {
	cfg            *arxbase.Config
	conn           *dbConn // nil => not connected
	schemaMismatch string
	dbConnError    string
	companyLogo    string
	partCategories []parts.Category
	// partCategoriesUnread: reading part_category failed, so partCategories holds the built-in defaults.
	partCategoriesUnread bool
}

type Handler struct {
	state        atomic.Pointer[runtimeState]
	stateMu      sync.Mutex // serializes update()'s copy-and-swap
	store        *sessions.CookieStore
	tmplFS       ioFS.FS
	tmpls        map[string]*template.Template // parsed once by loadTemplates
	releaseNotes string

	// connectDB opens a new DB connection; defaults to arxdb.Connect in New().
	// Overridable in tests so SettingsSave's failure path needs no real dial.
	connectDB func(dsn string) (*sql.DB, error)

	// lookupUser fetches a session user from the DB; defaults to h.userByID in
	// New(). Overridable in tests so the user-cache paths need no real DB.
	lookupUser func(ctx context.Context, id int) (*User, error)

	routeMu    sync.Mutex
	routeStats map[int]*routeAccumulator

	userMu    sync.RWMutex
	userCache map[int]*userCacheEntry
	userGen   uint64 // bumped by every invalidation, so a lookup already in flight isn't cached

	loginMu       sync.Mutex
	loginAttempts map[string]*loginAttempt

	dk digikey.Client
}

// st returns the current runtime snapshot. A zero-value Handler (tests) yields
// an empty, config-less snapshot rather than nil.
func (h *Handler) st() *runtimeState {
	if s := h.state.Load(); s != nil {
		return s
	}
	return &runtimeState{}
}

// cfg returns the current config snapshot; treat it as read-only (use update).
func (h *Handler) cfg() *arxbase.Config { return h.st().cfg }

// update applies fn to a private copy of the state (and of the config, so fn may
// assign cfg fields) and atomically publishes it.
func (h *Handler) update(fn func(s *runtimeState)) {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	next := *h.st()
	if next.cfg != nil {
		c := *next.cfg
		next.cfg = &c
	}
	fn(&next)
	h.state.Store(&next)
}

// database returns the live *sql.DB, or nil when not connected.
func (h *Handler) database() *sql.DB {
	if c := h.st().conn; c != nil {
		return c.db
	}
	return nil
}

// dbTarget returns the live connection's target, "" when not connected.
func (h *Handler) dbTarget() string {
	if c := h.st().conn; c != nil {
		return c.target
	}
	return ""
}

// dbUnusable reports whether there's no DB connection at all, or the
// connection exists but doesn't actually work (h.dbConnError, #852) — the
// shared condition every auth-bypass-to-/settings check gates on.
func (h *Handler) dbUnusable() bool {
	return h.database() == nil || h.st().dbConnError != ""
}

func New(db *sql.DB, cfg *arxbase.Config, tmplFS ioFS.FS, releaseNotes []byte) *Handler {
	store := sessions.NewCookieStore([]byte(cfg.SessionSecret))
	// Harden the session cookie: HttpOnly blocks JS access, SameSite=Lax
	// blunts cross-site POSTs (refuseCrossOrigin is the CSRF check). Secure is left off because the app is served over
	// plain HTTP on localhost. (#648)
	store.Options = &sessions.Options{
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   86400 * 30,
	}
	h := &Handler{
		store: store, tmplFS: tmplFS, releaseNotes: string(releaseNotes),
		routeStats:    make(map[int]*routeAccumulator),
		userCache:     make(map[int]*userCacheEntry),
		loginAttempts: make(map[string]*loginAttempt),
		connectDB:     arxdb.Connect,
	}
	h.lookupUser = h.userByID
	conn := &dbConn{db: db}
	if dsn := cfg.DSN(); db != nil && dsn != "" {
		conn = newDBConn(db, dsn)
	}
	h.state.Store(&runtimeState{cfg: cfg, conn: conn})
	arxdb.SetQueryObserver(h.observeSQL)
	return h
}

// userCacheTTL bounds staleness for cached session users not covered by an
// explicit invalidation call (e.g. a direct DB edit outside the toggle handlers).
const userCacheTTL = 60 * time.Second

// CheckSchemaVersion queries app_config for schema_version and stores a mismatch
// message if it doesn't match ExpectedSchemaVersion. Safe to call when db is nil.
func (h *Handler) CheckSchemaVersion(ctx context.Context) {
	if h.database() == nil {
		h.update(func(s *runtimeState) { s.schemaMismatch, s.dbConnError = "", "" })
		return
	}
	mismatch, err := arxbase.CheckSchemaVersion(ctx, appconfig.New(handlerDB{h}).Get)
	connErr := ""
	if err != nil {
		connErr = h.userErr("could not read schema_version", err)
	}
	h.updateFromDB(ctx, func(s *runtimeState) { s.schemaMismatch, s.dbConnError = mismatch, connErr })
}

// loadCompanyLogo caches the company logo data URI from app_config on the Handler
// so the hot render path stays DB-free. Safe to call when db is nil.
func (h *Handler) loadCompanyLogo(ctx context.Context) {
	logo := h.appConfigGetOr(ctx, companyLogoKey, "")
	h.updateFromDB(ctx, func(s *runtimeState) { s.companyLogo = logo })
}

// loadDigiKeyCredentials loads the shop's DigiKey API client ID/secret from
// app_config onto cfg (issue #60 — shared across every user, unlike a DB
// password). Safe to call when db is nil.
func (h *Handler) loadDigiKeyCredentials(ctx context.Context) {
	id := h.appConfigGetOr(ctx, digikeyClientIDKey, "")
	secret := h.appConfigGetOr(ctx, digikeyClientSecretKey, "")
	h.updateFromDB(ctx, func(s *runtimeState) {
		s.cfg.DigiKeyClientID = id
		s.cfg.DigiKeyClientSecret = secret
	})
}

// reloadDBState refreshes everything cached from the database after a connect or a
// connection change. The loaders write separate state fields through update
// (serialised by stateMu), so they run in one parallel group (#514).
func (h *Handler) reloadDBState(ctx context.Context) {
	_ = parallel(ctx,
		func(ctx context.Context) error { h.CheckSchemaVersion(ctx); return nil },
		func(ctx context.Context) error { h.loadCompanyLogo(ctx); return nil },
		func(ctx context.Context) error { h.loadPartCategories(ctx); return nil },
		func(ctx context.Context) error { h.loadDigiKeyCredentials(ctx); return nil },
	)
}

// companyLogoURL returns the cached company logo as a template.URL. html/template's
// URL-context filter defangs any src/href value whose scheme isn't http(s)/mailto,
// which would otherwise strip our data: URI; template.URL marks it as pre-vetted.
func (h *Handler) companyLogoURL() template.URL {
	return template.URL(h.st().companyLogo)
}

// appConfigGet reads a single key from app_config.
func (h *Handler) appConfigGet(ctx context.Context, key string) (string, error) {
	if h.database() == nil {
		return "", nil
	}
	return appconfig.New(handlerDB{h}).Get(ctx, key)
}

// appConfigGetOr reads a single key from app_config and returns def on any error or missing key.
func (h *Handler) appConfigGetOr(ctx context.Context, key, def string) string { //nolint:unparam // tests pass a sentinel def to tell a missing key from an empty one
	val, err := h.appConfigGet(ctx, key)
	if err != nil {
		return def
	}
	return val
}

// appConfigSet upserts a key/value pair in app_config.
func (h *Handler) appConfigSet(ctx context.Context, key, value string) error {
	return appconfig.New(handlerDB{h}).Set(ctx, key, value)
}

// DB returns the underlying *sql.DB. Used in integration tests.
func (h *Handler) DB() *sql.DB { return h.database() }

// CloseDB closes the underlying database connection if one is open.
func (h *Handler) CloseDB() {
	h.st().conn.close()
}
