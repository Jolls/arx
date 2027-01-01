package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// getAs serves GET path through the router, signed in as u.
func getAs(t *testing.T, h *Handler, path string, u *User) *httptest.ResponseRecorder {
	t.Helper()
	r, _ := buildRouter(h)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, requestAs(t, h, http.MethodGet, path, u))
	return rec
}

// checksHandler has a database that is never dialed, so a check that ran would fail the test.
func checksHandler(t *testing.T) *Handler {
	t.Helper()
	h := testHandlerWithDB()
	h.tmplFS = templatesFS
	if err := h.loadTemplates(); err != nil {
		t.Fatal(err)
	}
	return h
}

// The Data Quality page is for every signed-in user and lists one closed card per check, by
// group, without running any (#704).
func TestDataQualityPage_ListsWithoutRunning(t *testing.T) {
	h := checksHandler(t)
	rec := getAs(t, h, "/reports/data-quality", &User{ID: 7, Username: "tester"})
	assertStatusOK(t, rec)
	body := rec.Body.String()
	for _, key := range []string{"no-attachments", "category-issues", "no-preferred-supplier", "no-rollup"} {
		requireContains(t, key+" card", body,
			`data-check="/reports/data-quality/`+key+`"`,
			`href="/reports/data-quality/`+key+`/export"`,
			`data-bs-target="#dq-`+key+`" aria-expanded="false" aria-controls="dq-`+key+`"`,
			`<div class="collapse" id="dq-`+key+`">`)
	}
	requireContains(t, "data quality page", body, ">Parts</h", ">Suppliers and cost</h", "data-check-badge", "/static/shared/checks.js")
	// One heading per group, and no group without checks.
	groups := h.dataQualityGroups()
	for _, g := range groups {
		if len(g.Checks) == 0 {
			t.Errorf("group %q has no checks", g.Title)
		}
	}
	if n := strings.Count(body, "<h2 "); n != len(groups) {
		t.Errorf("%d headings, want %d", n, len(groups))
	}
	for _, absent := range []string{"No issues found", "Data Quality Gaps"} {
		if strings.Contains(body, absent) {
			t.Errorf("page has %q", absent)
		}
	}
}

// An unknown key is a 404, and a Utilities key isn't reachable through the routes every user has.
func TestDataChecks_UnknownKey(t *testing.T) {
	user := &User{ID: 7, Username: "tester"}
	admin := &User{ID: 8, Username: "admin", IsAdmin: true}
	for path, u := range map[string]*User{
		"/reports/data-quality/nope":              user,
		"/reports/data-quality/nope/export":       user,
		"/reports/data-quality/dead-links":        user,
		"/reports/data-quality/dead-links/export": user,
		"/settings/utilities/nope":                admin,
		"/settings/utilities/category-issues":     admin, // moved to Data Quality
	} {
		rec := getAs(t, checksHandler(t), path, u)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "404 page not found") {
			t.Errorf("%s: status %d, body %.80q; want the handler's 404", path, rec.Code, rec.Body.String())
		}
	}
}

// The old Utilities page is a Settings tab now.
func TestUtilitiesRedirectsToSettingsTab(t *testing.T) {
	rec := getAs(t, checksHandler(t), "/settings/utilities", &User{ID: 8, Username: "admin", IsAdmin: true})
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || loc != "/settings#utilities" {
		t.Errorf("status %d, Location %q; want 303 to /settings#utilities", rec.Code, loc)
	}
}

// The Utilities tab is for admins only; each card has its own Run button.
func TestSettingsUtilitiesTab(t *testing.T) {
	utils := testHandler().utilities()
	out := renderSettingsPage(t, map[string]any{"Utilities": utils})
	requireContains(t, "admin", out, `href="#utilities"`, `id="tab-utilities"`,
		`data-check="/settings/utilities/dead-links"`, `data-check="/settings/utilities/deleted-primary"`,
		`data-check-run aria-label="Run Dead attachment file links"`, "/static/shared/checks.js")
	if strings.Contains(out, `href="/settings/utilities"`) {
		t.Error("Configuration still links to the Utilities page")
	}

	out = renderSettingsPage(t, map[string]any{"Utilities": utils, "CurrentUser": &User{ID: 7, Username: "tester"}})
	for _, absent := range []string{`href="#utilities"`, `id="tab-utilities"`, `data-check="/settings/utilities/`} {
		if strings.Contains(out, absent) {
			t.Errorf("non-admin page has %q", absent)
		}
	}
}

// Both pages load the same results fragment.
func TestCheckResultsFragment(t *testing.T) {
	type cell struct{ Text, URL string }
	render := func(rows [][]cell) string {
		return executeKeyed(t, "layout:reports/data_quality.html", "check_results",
			map[string]any{"Headers": []string{"Part Number", "Problem"}, "Rows": rows})
	}
	requireContains(t, "no rows", render(nil), `data-check-count="0"`, "No issues found.")
	out := render([][]cell{{{Text: "BUY-1", URL: "/part/7"}, {Text: "a <problem>"}}})
	requireContains(t, "one row", out, `data-check-count="1"`, "1 issue found.",
		"<th>Part Number</th>", "<th>Problem</th>", `<a href="/part/7">BUY-1</a>`, "a &lt;problem&gt;")
	if strings.Contains(out, "<html") {
		t.Error("fragment includes the page layout")
	}
}

// The script loads the cards by itself, at most 4 at a time.
func TestChecksScriptStatic(t *testing.T) {
	js := readStaticOrEmpty(t, "static/shared/checks.js")
	for _, w := range []string{"[data-check]", "data-check-run", "dataset.checkCount", "i < 4", "r.redirected"} {
		if !strings.Contains(js, w) {
			t.Errorf("checks.js: missing %s", w)
		}
	}
}

func assertStatusOK(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %.300s", rec.Code, rec.Body.String())
	}
}
