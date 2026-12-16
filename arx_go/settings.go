package main

import (
	"archive/zip"
	"context"
	"encoding/base64"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"arx/arx_go/models"
	"arx/internal/folderpick"
	"arx/internal/parts"
	arxbase "arx/internal/config"
	arxdb "arx/internal/db"
	"arx/internal/settings"
)

// landingPreset is one selectable landing-page option (issue #282): a major
// nav tab, offered in the Settings → My Preferences dropdown alongside a
// free-form "Custom link…" choice.
type landingPreset struct {
	Path  string
	Label string
}

var landingPresets = []landingPreset{
	{"/parts", "Parts"},
	{"/suppliers", "Vendors"},
	{"/pos", "POs"},
	{"/contacts", "Contacts"},
	{"/records", "Records"},
	{"/reports", "Reports"},
}

func isPresetLanding(path string) bool {
	for _, p := range landingPresets {
		if p.Path == path {
			return true
		}
	}
	return false
}

// sanitizeLandingRoute reduces a user-pasted link to a safe same-origin
// relative path (path + query, no scheme/host) so it can be used as a
// post-login redirect target without opening a redirect to another host.
// Returns false for empty input or anything that isn't a rooted path.
func sanitizeLandingRoute(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	ri := u.RequestURI() // drops scheme/host; e.g. "http://host/?f=1" -> "/?f=1"
	if !strings.HasPrefix(ri, "/") || strings.HasPrefix(ri, "//") {
		return "", false
	}
	return ri, true
}

// selectConnectPassword picks the password SettingsSave connects with: in test
// mode, a freshly-posted test password wins, falling back through the stored
// test password and the prod password/stored-prod-password (mirrors
// Base.activePassword); in prod mode, only the prod posted/stored pair applies.
// allowStored is false for an unauthenticated caller (see SettingsSave): the
// stored secrets are then ignored entirely, so only a freshly-typed password
// can produce a connect attempt.
func selectConnectPassword(testMode, allowStored bool, testPosted, storedTest, posted, storedDB string) string {
	if !allowStored {
		storedTest, storedDB = "", ""
	}
	if testMode {
		return firstNonEmpty(testPosted, storedTest, posted, storedDB)
	}
	return firstNonEmpty(posted, storedDB)
}

// connectionTargetChanged reports whether the posted prod/test server, name and
// user differ from cur. Blank prod fields and a blank test name mean "keep" in
// SettingsSave; test server/user are written verbatim.
func connectionTargetChanged(cur *arxbase.Config, dbServer, dbName, dbUser, testServer, testName, testUser string) bool {
	return (dbServer != "" && dbServer != cur.DBServer) ||
		(dbName != "" && dbName != cur.DBName) ||
		(dbUser != "" && dbUser != cur.DBUser) ||
		testServer != cur.TestDBServer ||
		(testName != "" && testName != cur.TestDBName) ||
		testUser != cur.TestDBUser
}

// firstNonEmpty returns the first non-empty string in vals, or "" if all are empty.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// fetchContactOptions returns active contacts for the Default Contact dropdown.
// When companyID > 0 it is scoped to that company's contacts (the configured
// default receiver); companyID == 0 returns all contacts as a fallback.
func (h *Handler) fetchContactOptions(ctx context.Context, companyID int) []settings.Option {
	opts, err := settings.New(handlerDB{h}).ContactOptions(ctx, companyID)
	if err != nil {
		return nil
	}
	return opts
}

func (h *Handler) fetchSupplierOptions(ctx context.Context) []settings.Option {
	opts, err := settings.New(handlerDB{h}).SupplierOptions(ctx)
	if err != nil {
		return nil
	}
	return opts
}

func (h *Handler) settingsData(w http.ResponseWriter, r *http.Request, extra map[string]any) map[string]any {
	var users []map[string]any
	var usersError string
	var namedQueries []NamedQueryRow
	var namedQueriesError string
	var partNumberingPreview string
	// Per-user PO defaults for the My Preferences tab (issue #463).
	var poContacts []settings.Option
	var poSuppliers []settings.Option
	var poReceiverName string
	var poContactID, poReceiverID int
	var attachmentCategories string
	partNumbering := models.DefaultBaseNumberConfig()
	var numberingDoc *parts.PartRef
	var numberingDocErr error
	// Signed out on a live connection (#401): the page renders only the connection
	// form, so skip the DB reads that feed the other tabs (they also cost round
	// trips and may error against a wrong database).
	connectionOnly := h.signedOutConnection(r)
	accentColor := "blue"
	landingRoutePref := "/"
	timezonePref := defaultTimezone
	if h.database() != nil && !connectionOnly {
		u := h.currentUser(r)
		if u != nil {
			poContactID = u.DefaultPOContactID
			poReceiverID = u.DefaultPOReceiverID
			if isValidAccentTheme(u.AccentColor) {
				accentColor = u.AccentColor
			}
			landingRoutePref = landingRoute(u)
			if isValidTimezone(u.Timezone) {
				timezonePref = u.Timezone
			}
		}
		// One parallel group (#514). No read is fatal to the page, so every branch
		// returns nil and a failure degrades only its own card.
		_ = parallel(r.Context(),
			func(ctx context.Context) error {
				attachmentCategories = strings.Join(h.loadAttachmentCategories(ctx), ",")
				return nil
			},
			func(ctx context.Context) error { partNumbering = h.loadBaseNumberConfig(ctx); return nil },
			func(ctx context.Context) error {
				if u != nil {
					poContacts = h.fetchContactOptions(ctx, poReceiverID)
				}
				return nil
			},
			func(ctx context.Context) error {
				if u != nil {
					poSuppliers = h.fetchSupplierOptions(ctx)
				}
				return nil
			},
			func(ctx context.Context) error {
				var err error
				if users, err = h.listUsers(ctx); err != nil {
					usersError = "could not load users: " + err.Error()
				}
				return nil
			},
			func(ctx context.Context) error {
				var err error
				if namedQueries, err = h.loadNamedQueriesFull(ctx); err != nil {
					namedQueriesError = "could not load named queries: " + err.Error()
				}
				return nil
			},
			func(ctx context.Context) error { partNumberingPreview, _ = h.nextBaseNumber(ctx); return nil },
			func(ctx context.Context) error { numberingDoc, numberingDocErr = h.numberingDoc(ctx); return nil },
		)
		for _, s := range poSuppliers {
			if s.ID == poReceiverID {
				poReceiverName = s.Name
				break
			}
		}
	}

	connected := h.database() != nil
	data := map[string]any{
		"Connected": connected,
		// PasswordOptional: true when a blank db_password field will reuse the
		// stored password (an authenticated caller, or a working connection
		// with no dbConnError). An unauthenticated caller during a #852
		// connection-error bypass, or a signed-out one (#401), must type the password
		// (see SettingsSave).
		"PasswordOptional":      connected && !connectionOnly && (h.st().dbConnError == "" || h.currentUser(r) != nil),
		// Same rule RequireConnectionEditor gates POST /settings with (admin, broken
		// connection, or signed out #401), so the Connection tab is only offered to
		// someone who can actually save it (#106).
		"CanEditConnection":      h.canEditConnection(r) || connectionOnly,
		// ConnectionOnly: signed-out on a live connection (#401). The template shows
		// just the connection fields — no file paths, debug toggle or release notes.
		"ConnectionOnly":        connectionOnly,
		"DBConnError":           h.st().dbConnError,
		"LocalLoadError":        h.cfg().LocalLoadError,
		"SecretsLoadError":      h.cfg().SecretsLoadError,
		"DBServer":              h.cfg().DBServer,
		"DBName":                h.cfg().DBName,
		"TestDBServer":          h.cfg().TestDBServer,
		"TestDBName":            h.cfg().TestDBName,
		"TestDBUser":            h.cfg().TestDBUser,
		"TestDBPasswordSet":     h.cfg().TestDBPassword != "",
		"ActiveDBName":          h.cfg().ActiveDBName(),
		"DBUser":                h.cfg().DBUser,
		"DocControlRoot":        h.cfg().DocControlRoot,
		"POFolderRoot":          h.cfg().POFolderRoot,
		"SupplierFilesRoot":     h.cfg().SupplierFilesRoot,
		"ImageRoot":             h.cfg().ImageRoot,
		"DebugMode":             h.cfg().DebugMode,
		"PODefaultContactID":    poContactID,
		"PODefaultReceiverID":   poReceiverID,
		"PODefaultReceiverName": poReceiverName,
		"POContacts":            poContacts,
		"POSuppliers":           poSuppliers,
		"AttachmentCategories":  attachmentCategories,
		"DigiKeyClientID":       h.cfg().DigiKeyClientID,
		"DigiKeyClientSecretSet": h.cfg().DigiKeyClientSecret != "",
		"CompanyLogo":           h.companyLogoURL(),
		"AccentColor":           accentColor,
		"AccentThemes":          accentThemes,
		"LandingRoute":          landingRoutePref,
		"LandingRouteIsCustom":  !isPresetLanding(landingRoutePref),
		"LandingPresets":        landingPresets,
		"Timezone":              timezonePref,
		"Timezones":             commonTimezones,
		"PartCategories":        h.st().partCategories,
		"PartNumbering":         partNumbering,
		"PartNumberingPreview":  partNumberingPreview,
		"NumberingDoc":          numberingDoc,
		"NumberingDocFailed":    numberingDocErr != nil,
		"NamedQueries":          namedQueries,
		"NamedQueriesError":     namedQueriesError,
		"Users":                 users,
		"UsersError":            usersError,
		"CurrentUser":           h.currentUser(r),
		"ReleaseNotes":          h.releaseNotes,
		"ActiveTab":             "settings",
		"CsrfToken":             h.csrfToken(w, r),
	}
	if connectionOnly {
		data["ReleaseNotes"] = ""
	}
	maps.Copy(data, extra)
	return data
}

func (h *Handler) WhatsNew(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, "settings/whats_new.html", map[string]any{
		"ReleaseNotes": h.releaseNotes,
		"ActiveTab":    "settings",
	})
}

func (h *Handler) Settings(w http.ResponseWriter, r *http.Request) {
	if h.database() != nil {
		r, _ = h.withUser(w, r)
	}
	h.render(w, r, "settings/settings.html", h.settingsData(w, r, nil))
}

// SettingsAttachmentCategoriesSave persists the attachment-category list to the
// attachment_category table (#194). It has its own endpoint so this partial form
// can't blank the path fields that SettingsSave writes from the main settings form.
func (h *Handler) SettingsAttachmentCategoriesSave(w http.ResponseWriter, r *http.Request) {
	if h.database() != nil {
		if err := h.saveAttachmentCategories(r.Context(), splitCSV(r.FormValue("attachment_categories"))); err != nil {
			log.Printf("warning: could not save attachment categories: %v", err)
		}
	}
	http.Redirect(w, r, "/settings", http.StatusFound)
}

// loadAttachmentCategories returns the attachment Category dropdown options in
// order; nil when no DB is connected or the read fails.
func (h *Handler) loadAttachmentCategories(ctx context.Context) []string {
	if h.database() == nil {
		return nil
	}
	cats, err := settings.New(handlerDB{h}).AttachmentCategories(ctx)
	if err != nil {
		log.Printf("warning: could not load attachment categories: %v", err)
		return nil
	}
	return cats
}

// saveAttachmentCategories replaces the attachment_category rows with cats, in
// order, keeping the first of any repeated name.
func (h *Handler) saveAttachmentCategories(ctx context.Context, cats []string) error {
	return h.inTx(ctx, func(tx *txLogger) error {
		return settings.New(tx).ReplaceAttachmentCategories(ctx, cats)
	})
}

// SettingsDigiKeySave persists the shop's DigiKey API client ID/secret to
// app_config (issue #60) — one shop-level app registration shared by every
// user, not per-user data. It has its own endpoint so this partial form can't
// blank the fields the main settings form writes. A blank secret field keeps
// the stored secret (matches the DB-password reuse convention); a blank
// client ID clears both, since a secret with no ID is unusable.
func (h *Handler) SettingsDigiKeySave(w http.ResponseWriter, r *http.Request) {
	clientID := strings.TrimSpace(r.FormValue("digikey_client_id"))
	clientSecret := strings.TrimSpace(r.FormValue("digikey_client_secret"))

	if clientID == "" {
		clientSecret = ""
	} else if clientSecret == "" {
		clientSecret = h.appConfigGetOr(r.Context(), digikeyClientSecretKey, "")
	}
	if err := h.appConfigSet(r.Context(), digikeyClientIDKey, clientID); err != nil {
		log.Printf("warning: could not save digikey_client_id: %v", err)
	}
	if err := h.appConfigSet(r.Context(), digikeyClientSecretKey, clientSecret); err != nil {
		log.Printf("warning: could not save digikey_client_secret: %v", err)
	}
	h.loadDigiKeyCredentials(r.Context())
	http.Redirect(w, r, "/settings#configuration", http.StatusFound)
}

// prefSetter writes one per-user preference for the user with the given id.
type prefSetter func(ctx context.Context, id int) error

// logPrefError is the savePref failure policy for preferences whose write error is
// only logged: the save carries on and the user lands back on Settings.
func logPrefError(field string) func(http.ResponseWriter, *http.Request, error) bool {
	return func(_ http.ResponseWriter, _ *http.Request, err error) bool {
		log.Printf("warning: could not save %s: %v", field, err)
		return false
	}
}

// savePref is the shared skeleton of the per-user preference saves: a signed-out
// caller goes to /login; parse reads the form and returns the setter, or nil for
// invalid input (back to Settings, nothing saved); onFail handles a setter error
// and returns true when it has already written the response; otherwise the user
// cache entry is dropped (rows are cached, see auth.go) and the user is redirected
// back to the My Preferences tab with status.
func (h *Handler) savePref(w http.ResponseWriter, r *http.Request, status int, onFail func(http.ResponseWriter, *http.Request, error) bool, parse func(*http.Request) prefSetter) {
	u := h.currentUser(r)
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	set := parse(r)
	if set == nil {
		http.Redirect(w, r, "/settings#preferences", http.StatusFound)
		return
	}
	if err := set(r.Context(), u.ID); err != nil && onFail(w, r, err) {
		return
	}
	h.invalidateUserCache(u.ID)
	http.Redirect(w, r, "/settings#preferences", status)
}

// SettingsAccentColorSave persists the logged-in user's accent color theme
// preference (Settings → My Preferences tab, issue #537). It has its own
// endpoint so this partial form can't blank the fields the main settings
// form writes.
func (h *Handler) SettingsAccentColorSave(w http.ResponseWriter, r *http.Request) {
	h.savePref(w, r, http.StatusFound, logPrefError("accent_color"), func(r *http.Request) prefSetter {
		color := r.FormValue("accent_color")
		if !isValidAccentTheme(color) {
			return nil
		}
		return func(ctx context.Context, id int) error { return h.users().SetAccentColor(ctx, id, color) }
	})
}

// SettingsTimezoneSave persists the logged-in user's timezone preference
// (Settings → My Preferences tab, issue #847). The zone determines which local
// calendar day a UTC audit timestamp falls on in the form-definition history
// view. It has its own endpoint so this partial form can't blank the fields the
// main settings form writes.
func (h *Handler) SettingsTimezoneSave(w http.ResponseWriter, r *http.Request) {
	h.savePref(w, r, http.StatusFound, logPrefError("timezone"), func(r *http.Request) prefSetter {
		tz := r.FormValue("timezone")
		if !isValidTimezone(tz) {
			return nil
		}
		return func(ctx context.Context, id int) error { return h.users().SetTimezone(ctx, id, tz) }
	})
}

// SettingsDefaultRouteSave persists the logged-in user's post-login landing
// page preference (Settings → My Preferences tab, issue #282). The choice is
// either a preset tab path or a sanitized custom relative path. It has its own
// endpoint so this partial form can't blank the fields the main settings
// form writes.
func (h *Handler) SettingsDefaultRouteSave(w http.ResponseWriter, r *http.Request) {
	h.savePref(w, r, http.StatusFound, logPrefError("default_route"), func(r *http.Request) prefSetter {
		var route string
		choice := r.FormValue("landing_choice")
		if choice == "custom" {
			s, ok := sanitizeLandingRoute(r.FormValue("custom_route"))
			if !ok {
				return nil
			}
			route = s
		} else if isPresetLanding(choice) {
			route = choice
		} else {
			return nil
		}
		return func(ctx context.Context, id int) error { return h.users().SetDefaultRoute(ctx, id, route) }
	})
}

// SettingsCompanyLogoSave stores an uploaded logo as a base64 data URI in
// app_config. It has its own endpoint so this partial form can't blank the
// path fields that SettingsSave writes from the main settings form.
func (h *Handler) SettingsCompanyLogoSave(w http.ResponseWriter, r *http.Request) {
	if h.database() == nil {
		http.Redirect(w, r, "/settings", http.StatusFound)
		return
	}
	settingsError := func(msg string) {
		h.render(w, r, "settings/settings.html", h.settingsData(w, r, map[string]any{"Error": msg}))
	}
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		settingsError("Logo upload failed: " + err.Error())
		return
	}
	file, _, err := r.FormFile("company_logo")
	if err != nil {
		settingsError("Logo upload failed: " + err.Error())
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		settingsError("Logo upload failed: " + err.Error())
		return
	}
	mime := http.DetectContentType(data)
	if _, ok := pasteImageExts[mime]; !ok {
		settingsError("Unsupported image type: " + mime)
		return
	}
	dataURI := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	if err := h.appConfigSet(r.Context(), companyLogoKey, dataURI); err != nil {
		log.Printf("warning: could not save company_logo: %v", err)
	}
	h.update(func(s *runtimeState) { s.companyLogo = dataURI })
	http.Redirect(w, r, "/settings", http.StatusFound)
}

// SettingsCompanyLogoRemove clears the stored company logo.
func (h *Handler) SettingsCompanyLogoRemove(w http.ResponseWriter, r *http.Request) {
	if h.database() != nil {
		if err := h.appConfigSet(r.Context(), companyLogoKey, ""); err != nil {
			log.Printf("warning: could not clear company_logo: %v", err)
		}
		h.update(func(s *runtimeState) { s.companyLogo = "" })
	}
	http.Redirect(w, r, "/settings", http.StatusFound)
}

// settingsForm is the main Settings form (connection, file paths, debug and test mode)
// after parsing. restricted is true for a signed-out caller on a live connection
// (#401): only the passwords and Test Mode can change. The connection target
// (server/name/user), file paths and debug mode are left as they are, and nothing is
// persisted or applied unless the connect succeeds. Repointing the app stays an
// admin / broken-connection action.
type settingsForm struct {
	restricted bool

	dbServer, dbName, dbUser, password string
	// Test-mode connection profile. Server/user are blank-clearable so a
	// test override can be removed; a blank field then inherits the prod value.
	testDBServer, testDBName, testDBUser, testPassword string

	docRoot, poRoot, supplierFilesRoot, imageRoot string

	debugMode, testMode bool
}

func parseSettingsForm(r *http.Request, restricted bool) *settingsForm {
	val := func(name string) string { return strings.TrimSpace(r.FormValue(name)) }
	return &settingsForm{
		restricted:        restricted,
		dbServer:          val("db_server"),
		dbName:            val("db_name"),
		dbUser:            val("db_user"),
		password:          val("db_password"),
		testDBServer:      val("test_db_server"),
		testDBName:        val("test_db_name"),
		testDBUser:        val("test_db_user"),
		testPassword:      val("test_db_password"),
		docRoot:           val("doc_control_root"),
		poRoot:            val("po_folder_root"),
		supplierFilesRoot: val("supplier_files_root"),
		imageRoot:         val("image_root"),
		debugMode:         r.FormValue("debug_mode") == "1",
		testMode:          r.FormValue("test_mode") == "1",
	}
}

// restrict pins everything a restricted caller may not change to cur's values. It
// returns an error (shown on the Settings page) when the post tries to change the
// connection target. No-op for an unrestricted caller.
func (f *settingsForm) restrict(cur *arxbase.Config) error {
	if !f.restricted {
		return nil
	}
	// The form shows the target read-only, so a mismatch means a stale or forged
	// post (e.g. an admin whose session expired). Say so instead of silently
	// discarding their edits and reporting success.
	if connectionTargetChanged(cur, f.dbServer, f.dbName, f.dbUser, f.testDBServer, f.testDBName, f.testDBUser) {
		return errors.New("Nothing was saved: sign in as an admin to change the server, database or user.")
	}
	// Blank prod fields and a blank test name mean "keep"; the test server/user
	// are written verbatim, so pin them to the current values.
	f.dbServer, f.dbName, f.dbUser, f.testDBName = "", "", "", ""
	f.testDBServer, f.testDBUser = cur.TestDBServer, cur.TestDBUser
	f.debugMode = cur.DebugMode
	return nil
}

// applyToLocal copies the form onto the config/local.json contents.
func (f *settingsForm) applyToLocal(local *arxbase.LocalConfig) {
	if f.dbServer != "" {
		local.DBServer = f.dbServer
	}
	if f.dbName != "" {
		local.DBName = f.dbName
	}
	if f.dbUser != "" {
		local.DBUser = f.dbUser
	}

	// Test-profile server/user are written verbatim (blank clears the
	// override). TestDBName keeps the "only if non-empty" guard so the ArxDev
	// default is never wiped by an empty submit.
	local.TestDBServer = f.testDBServer
	local.TestDBUser = f.testDBUser
	if f.testDBName != "" {
		local.TestDBName = f.testDBName
	}

	if !f.restricted {
		// Tokenize a leading %USERPROFILE% before persisting so a shared
		// config/local.json stays portable across users (#731); the live config keeps
		// the expanded, absolute path the handlers already expect.
		local.DocControlRoot = arxbase.TokenizeUserPath(f.docRoot)
		local.POFolderRoot = arxbase.TokenizeUserPath(f.poRoot)
		local.SupplierFilesRoot = arxbase.TokenizeUserPath(f.supplierFilesRoot)
		local.ImageRoot = arxbase.TokenizeUserPath(f.imageRoot)
		local.DebugMode = f.debugMode
	}
	local.TestMode = &f.testMode
}

// applyToConfig copies the form onto a live config snapshot.
func (f *settingsForm) applyToConfig(c *arxbase.Config) {
	if f.dbServer != "" {
		c.DBServer = f.dbServer
	}
	if f.dbName != "" {
		c.DBName = f.dbName
	}
	if f.dbUser != "" {
		c.DBUser = f.dbUser
	}
	c.TestDBServer = f.testDBServer
	c.TestDBUser = f.testDBUser
	if f.testDBName != "" {
		c.TestDBName = f.testDBName
	}
	if !f.restricted {
		c.DocControlRoot = f.docRoot
		c.POFolderRoot = f.poRoot
		c.SupplierFilesRoot = f.supplierFilesRoot
		c.ImageRoot = f.imageRoot
	}
	c.DebugMode = f.debugMode
	c.TestMode = f.testMode
}

// settingsFiles holds config/local.json and the per-user secrets file as loaded for
// one save. Load errors are kept per file: a corrupt file is set aside and rewritten
// on save, an unreadable one is left alone and reported (#507).
type settingsFiles struct {
	local      *arxbase.LocalConfig
	localErr   error
	secrets    *arxbase.SecretsConfig
	secretsErr error
}

func loadSettingsFiles() *settingsFiles {
	var s settingsFiles
	s.local, s.localErr = arxbase.LoadLocal()
	if s.local == nil {
		s.local = &arxbase.LocalConfig{}
	}
	s.secrets, s.secretsErr = arxbase.LoadSecrets()
	if s.secrets == nil {
		s.secrets = &arxbase.SecretsConfig{}
	}
	return &s
}

// settingsConnectResult is what the connect phase did. attempted is false when
// there was no password to connect with.
type settingsConnectResult struct {
	attempted bool
	connErr   *arxdb.ConnectErrorInfo
	swapped   bool
}

// connectAndSwap dials the database with the candidate config cfg and, on success,
// swaps the connection in together with the new live config and records the typed
// passwords in secrets.
//
// It connects with the active profile's password: prefer a freshly-entered value,
// then the stored one. This lets test-mode toggles take effect immediately
// without re-entering credentials. In test mode the test password wins and
// falls back to the prod password when unset (mirrors Base.activePassword).
//
// An unauthenticated caller reaches this handler when the DB is unusable — no
// connection at all, or h.dbConnError set (#852) — or, since #401, when signed
// out on a live connection (RequireConnectionEditor). Such a
// caller must not be able to point db_server at an arbitrary host and have
// the app dial it with the *stored* password: that hands the secret to the
// attacker's endpoint, which is exactly what #748 blocked. So the
// blank-means-reuse-stored-password convenience is limited to a logged-in
// admin; anonymous callers must type the password to trigger any connect.
//
// Signed out on a live connection (#401) must type the password too: a blank
// one would let anyone with local access reconnect or flip Test Mode — swapping
// the database under every signed-in session — using the stored secret.
func (h *Handler) connectAndSwap(ctx context.Context, f *settingsForm, cfg *arxbase.Config, secrets *arxbase.SecretsConfig, authenticated bool) settingsConnectResult {
	connectWith := selectConnectPassword(cfg.TestMode, authenticated, f.testPassword, cfg.TestDBPassword, f.password, cfg.DBPassword)
	if f.restricted {
		// Persist only the password that belongs to the profile this connect used, so
		// the unchecked one for the inactive profile can't be overwritten.
		if cfg.TestMode {
			f.password = ""
		} else {
			f.testPassword = ""
		}
	}
	res := settingsConnectResult{attempted: connectWith != ""}
	if !res.attempted {
		return res
	}
	dsn := cfg.BuildDSN(connectWith)
	newDB, err := h.connectDB(dsn)
	if err != nil {
		info := arxdb.ClassifyConnectError(err, cfg.ActiveUser(), connectWith, dsn)
		res.connErr = &info
		log.Printf("settings: database connection failed [%s]: %s", info.Code, info.Details)
		return res
	}
	var old *dbConn
	if f.password != "" {
		secrets.DBPassword = f.password
	}
	if f.testPassword != "" {
		secrets.TestDBPassword = f.testPassword
	}
	h.update(func(s *runtimeState) {
		old = s.conn
		f.applyToConfig(s.cfg)
		s.conn = newDBConn(newDB, dsn)
		if f.password != "" {
			s.cfg.DBPassword = f.password
		}
		if f.testPassword != "" {
			s.cfg.TestDBPassword = f.testPassword
		}
	})
	res.swapped = true
	h.reloadDBState(ctx)
	old.close()
	return res
}

// persistSettingsFiles writes config/local.json and the secrets file, clears the
// matching load warnings, and returns the failures joined for display ("" when both
// were written).
func (h *Handler) persistSettingsFiles(files *settingsFiles) string {
	var saveErrs []string
	localErr := arxbase.SaveLocalAfterLoad(files.local, files.localErr)
	if localErr != nil {
		log.Printf("warning: could not save local config: %v", localErr)
		saveErrs = append(saveErrs, "Could not save config/local.json: "+localErr.Error())
	}
	secretsErr := arxbase.SaveSecretsAfterLoad(files.secrets, files.secretsErr)
	if secretsErr != nil {
		log.Printf("warning: could not save secrets config: %v", secretsErr)
		saveErrs = append(saveErrs, "Could not save the per-user secrets file: "+secretsErr.Error())
	}
	h.update(func(s *runtimeState) {
		if localErr == nil {
			s.cfg.LocalLoadError = ""
		}
		if secretsErr == nil {
			s.cfg.SecretsLoadError = ""
		}
	})
	return strings.Join(saveErrs, "; ")
}

// settingsSaveOutcome is everything the final response of SettingsSave depends on.
type settingsSaveOutcome struct {
	restricted, authenticated, testModeChanged bool
	connect                                    settingsConnectResult
	saveErr                                    string
}

// respondSettingsSave renders or redirects once the connect and file writes are done.
func (h *Handler) respondSettingsSave(w http.ResponseWriter, r *http.Request, o settingsSaveOutcome) {
	if o.connect.connErr != nil {
		h.render(w, r, "settings/settings.html", h.settingsData(w, r, map[string]any{
			"Error":          o.connect.connErr.Message,
			"ConnErrCode":    o.connect.connErr.Code,
			"ConnErrDetails": o.connect.connErr.Details,
			"SaveError":      o.saveErr,
		}))
		return
	}

	if !o.authenticated && !o.connect.attempted {
		// No connect was attempted: the other fields are saved, but an
		// anonymous caller has to supply the password (see connectAndSwap).
		msg := "Settings saved, but not connected: enter your database password to connect."
		if o.restricted {
			msg = "Nothing was saved: enter your database password to change the connection."
		}
		h.render(w, r, "settings/settings.html", h.settingsData(w, r, map[string]any{"Error": msg, "SaveError": o.saveErr}))
		return
	}

	if o.restricted {
		msg := "Connection settings saved."
		if o.testModeChanged {
			msg = "Connection settings saved. Active database is now " + h.cfg().ActiveDBName() + "."
		}
		if o.saveErr != "" {
			msg += " " + o.saveErr
		}
		http.Redirect(w, r, "/login?notice="+url.QueryEscape(msg), http.StatusSeeOther)
		return
	}

	if o.testModeChanged && o.connect.swapped {
		// Auth is per-database: each DB has its own users table, so the
		// current session does not identify a real user in the database we
		// just switched to. Clear it and force a re-login so writes are
		// attributed to a valid user in the now-active DB (#631).
		sess := h.session(r)
		delete(sess.Values, "user_id")
		delete(sess.Values, "csrf_token")
		sess.Save(r, w)
		msg := "Test Mode switched the active database to " + h.cfg().ActiveDBName() + ". Please sign in again."
		if o.saveErr != "" {
			msg += " " + o.saveErr
		}
		http.Redirect(w, r, "/login?notice="+url.QueryEscape(msg), http.StatusSeeOther)
		return
	}

	// Reaching here means authenticated == true (the unauthenticated cases
	// already returned above), which is only possible
	// when h.database() != nil (RequireAuthOnceConnected only stashes a user
	// once the connection is usable) — so this is always a redirect home, unless a
	// config file could not be saved.
	if o.saveErr != "" {
		h.render(w, r, "settings/settings.html", h.settingsData(w, r, map[string]any{"SaveError": o.saveErr}))
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// SettingsSave saves the main Settings form in phases: parse, pin restricted fields,
// update the local config file contents, connect and swap, write the files, respond.
func (h *Handler) SettingsSave(w http.ResponseWriter, r *http.Request) {
	f := parseSettingsForm(r, h.signedOutConnection(r))
	if err := f.restrict(h.cfg()); err != nil {
		h.render(w, r, "settings/settings.html", h.settingsData(w, r, map[string]any{"Error": err.Error()}))
		return
	}

	files := loadSettingsFiles()
	f.applyToLocal(files.local)
	testModeChanged := f.testMode != h.cfg().TestMode

	// Dial with a candidate copy so the live snapshot only changes once, together
	// with the connection swap (or on its own if there's nothing to connect).
	cfg := *h.cfg()
	f.applyToConfig(&cfg)
	authenticated := h.currentUser(r) != nil
	connect := h.connectAndSwap(r.Context(), f, &cfg, files.secrets, authenticated)
	if !connect.swapped && !f.restricted {
		h.update(func(s *runtimeState) { f.applyToConfig(s.cfg) })
	}

	var saveErr string
	if connect.swapped || !f.restricted {
		saveErr = h.persistSettingsFiles(files)
	}

	h.respondSettingsSave(w, r, settingsSaveOutcome{
		restricted:      f.restricted,
		authenticated:   authenticated,
		testModeChanged: testModeChanged,
		connect:         connect,
		saveErr:         saveErr,
	})
}

// SettingsPreferencesSave persists the logged-in user's per-user PO defaults
// (Settings → My Preferences tab, issue #463). It has its own endpoint so this
// partial form can't blank the fields the main settings form writes.
func (h *Handler) SettingsPreferencesSave(w http.ResponseWriter, r *http.Request) {
	renderErr := func(w http.ResponseWriter, r *http.Request, err error) bool {
		h.render(w, r, "settings/settings.html", h.settingsData(w, r, map[string]any{
			"Error": "Could not save preferences: " + err.Error(),
		}))
		return true
	}
	h.savePref(w, r, http.StatusSeeOther, renderErr, func(r *http.Request) prefSetter {
		contactID, _ := strconv.Atoi(r.FormValue("po_default_contact_id"))
		receiverID, _ := strconv.Atoi(r.FormValue("po_default_receiver_id"))
		// The service stores 0 as NULL so an unset default leaves new POs' receiver/contact blank.
		return func(ctx context.Context, id int) error {
			return h.users().SetPODefaults(ctx, id, contactID, receiverID)
		}
	})
}

func (h *Handler) SettingsBackup(w http.ResponseWriter, r *http.Request) {
	date := h.userNow(r).Format("2006-01-02")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="arx-backup-`+date+`.zip"`)

	zw := zip.NewWriter(w)
	defer zw.Close()

	for _, tbl := range settings.BackupTables {
		if err := h.writeTableCSV(r, zw, tbl, nil); err != nil {
			log.Printf("backup: error exporting %s: %v", tbl, err)
		}
	}
	if err := h.writeTableCSV(r, zw, settings.BackupUsers, nil, "password_hash"); err != nil {
		log.Printf("backup: error exporting %s: %v", settings.BackupUsers, err)
	}
	// app_config is key/value, so its credential rows can't be dropped by column
	// exclusion the way users.password_hash is — they need a row filter (#104).
	if err := h.writeTableCSV(r, zw, settings.BackupAppConfig, skipAppConfigSecret); err != nil {
		log.Printf("backup: error exporting %s: %v", settings.BackupAppConfig, err)
	}
}

// appConfigSecretPrefix marks an app_config key as a shop-wide credential. Any key
// starting with it is excluded from the backup (#119); name new credential keys
// with it.
const appConfigSecretPrefix = "secret_"

// app_config keys written by the handlers in this file. digikeyClientSecretKey,
// partNumberingKey and numberingDocKey are declared next to the code that owns them.
const (
	companyLogoKey     = "company_logo"
	digikeyClientIDKey = "digikey_client_id"
)

// digikeyClientSecretKey is the app_config key the DigiKey OAuth client secret is
// stored under. Note this is the storage key, not the form field of the same name
// in SettingsDigiKeySave.
const digikeyClientSecretKey = appConfigSecretPrefix + "digikey_client"

// rowFilter reports whether a row should be omitted from the export. It receives
// the row's columns keyed by lowercased column name.
type rowFilter func(row map[string]string) bool

// skipAppConfigSecret drops app_config's credential rows from the backup, the same
// way writeTableCSV's excludeCols drops users.password_hash: a backup is a copy of
// shop data, not a credential store, and these values are re-enterable in Settings
// (#104). Named rather than inline so the exclusion is testable without a live DB.
//
// Matches by appConfigSecretPrefix, so a new shop-wide credential is excluded just
// by being named with it — no edit here needed (#119).
func skipAppConfigSecret(row map[string]string) bool {
	return strings.HasPrefix(strings.ToLower(row["setting_key"]), appConfigSecretPrefix)
}

// cellText renders a scanned column value for rowFilter matching. []byte is
// handled explicitly: a driver that returns a varchar as bytes would otherwise
// render via %v as "[100 105 ...]", skipAppConfigSecret would fail to match, and
// the backup would silently carry the credential it is meant to drop (#104).
func cellText(v any) string {
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return fmt.Sprintf("%v", v)
}

func (h *Handler) writeTableCSV(r *http.Request, zw *zip.Writer, table string, skipRow rowFilter, excludeCols ...string) error {
	rows, err := settings.New(handlerDB{h}).QueryTable(r.Context(), table)
	if err != nil {
		return err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return err
	}

	// Match exclusions case-insensitively: Postgres folds unquoted mixed-case
	// columns to lowercase, so rows.Columns() casing can differ from the exclude
	// keys (e.g. password_hash) by engine. Normalizing both keeps the exclusion
	// robust regardless of which engine's casing convention is in play.
	excluded := make(map[string]bool, len(excludeCols))
	for _, c := range excludeCols {
		excluded[strings.ToLower(c)] = true
	}

	// Build index map of columns to include.
	include := make([]int, 0, len(cols))
	filteredCols := make([]string, 0, len(cols))
	for i, c := range cols {
		if !excluded[strings.ToLower(c)] {
			include = append(include, i)
			filteredCols = append(filteredCols, c)
		}
	}

	fw, err := zw.Create(table + ".csv")
	if err != nil {
		return err
	}

	cw := csv.NewWriter(fw)
	if err := cw.Write(filteredCols); err != nil {
		return err
	}

	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}

	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		// Only pay for the keyed copy when a filter actually wants it — the
		// other tables in the backup pass nil.
		if skipRow != nil {
			keyed := make(map[string]string, len(cols))
			for i, c := range cols {
				if vals[i] != nil {
					keyed[strings.ToLower(c)] = cellText(vals[i])
				}
			}
			if skipRow(keyed) {
				continue
			}
		}
		row := make([]string, len(include))
		for j, i := range include {
			if vals[i] == nil {
				row[j] = ""
			} else {
				row[j] = cellText(vals[i])
			}
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}

	cw.Flush()
	return cw.Error()
}

// APIBrowseFolder opens a native Windows folder-picker dialog and returns
// the selected path as JSON. Used by the Settings page browse buttons.
func (h *Handler) APIBrowseFolder(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]string{"path": folderpick.BrowseFolderContext(r.Context())})
}
