package main

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"
)

// accentTheme is one preset accent color option offered in Settings (#537).
type accentTheme struct {
	Key   string // stored app_config value and the "theme-<key>" body class in app.css
	Label string // shown in the UI
}

// accentThemes are the preset accent color options offered in Settings, in
// display order.
var accentThemes = []accentTheme{
	{"blue", "Blue"},
	{"indigo", "Indigo"},
	{"teal", "Teal"},
	{"green", "Green"},
	{"slate", "Slate"},
}

func isValidAccentTheme(key string) bool {
	for _, t := range accentThemes {
		if t.Key == key {
			return true
		}
	}
	return false
}

// accentThemeClass returns the "theme-<name>" body class for the logged-in
// user's accent color preference (issue #537), falling back to "theme-blue"
// when logged out or the stored value is empty/unrecognized.
func (h *Handler) accentThemeClass(r *http.Request) string {
	u := h.currentUser(r)
	if u == nil || !isValidAccentTheme(u.AccentColor) {
		return "theme-blue"
	}
	return "theme-" + u.AccentColor
}

// defaultTimezone is the fallback IANA zone when a user is absent or carries an
// empty/unrecognized value (issue #847). Matches the migration's backfill.
const defaultTimezone = "America/Los_Angeles"

// timezoneOption is one preset timezone offered in Settings (#847).
type timezoneOption struct {
	Key   string // stored IANA identifier, e.g. "America/Los_Angeles"
	Label string // shown in the UI
}

// commonTimezones are the timezone choices offered in Settings, in display
// order. Deliberately a short curated list (US shop floors plus UTC), not the
// full IANA database — a closed list keeps validation trivial and the dropdown
// usable. Add entries here as needed.
var commonTimezones = []timezoneOption{
	{"America/Los_Angeles", "Pacific (Los Angeles)"},
	{"America/Denver", "Mountain (Denver)"},
	{"America/Phoenix", "Arizona (Phoenix, no DST)"},
	{"America/Chicago", "Central (Chicago)"},
	{"America/New_York", "Eastern (New York)"},
	{"America/Anchorage", "Alaska (Anchorage)"},
	{"Pacific/Honolulu", "Hawaii (Honolulu)"},
	{"UTC", "UTC"},
}

func isValidTimezone(key string) bool {
	for _, t := range commonTimezones {
		if t.Key == key {
			return true
		}
	}
	return false
}

// userLocation returns the *time.Location for the logged-in user's timezone
// preference (issue #847), falling back to defaultTimezone when logged out, unset,
// or unrecognized — and to time.UTC only if the tz database itself can't be loaded
// (should not happen: main.go blank-imports time/tzdata so the zone data is
// compiled into the binary).
func (h *Handler) userLocation(r *http.Request) *time.Location {
	return h.userLocationCtx(r.Context())
}

// userNow is the current time in the user's timezone. Date-only business columns take
// their calendar day from it (never the DB's CURRENT_DATE or the server's local zone) so
// every path agrees on "today" (#265).
func (h *Handler) userNow(r *http.Request) time.Time {
	return time.Now().In(h.userLocation(r))
}

// userLocationCtx is userLocation for code that only has the request context.
func (h *Handler) userLocationCtx(ctx context.Context) *time.Location {
	tz := defaultTimezone
	if u, _ := ctx.Value(ctxUserKey).(*User); u != nil && isValidTimezone(u.Timezone) {
		tz = u.Timezone
	}
	if loc, ok := tzCache.Load(tz); ok {
		return loc.(*time.Location)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		log.Printf("warning: could not load timezone %q: %v", tz, err)
		return time.UTC
	}
	tzCache.Store(tz, loc)
	return loc
}

// tzCache memoizes time.LoadLocation (uncached in the stdlib); every page render
// resolves the viewer's zone (#192).
var tzCache sync.Map
