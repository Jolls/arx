package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"arx/internal/reports"
)

func TestCategoryProblem(t *testing.T) {
	for _, c := range []struct {
		name string
		in   reports.PartCategoryIssue
		want string
	}{
		{"no category", reports.PartCategoryIssue{}, "No category set"},
		{"one setting", reports.PartCategoryIssue{Category: "BUY", BomLines: 3},
			"BUY has these settings off, but the part has data for them: BOM (3 lines)"},
		{"several settings", reports.PartCategoryIssue{Category: "DWG", Prices: 1, StockMoves: 2},
			"DWG has these settings off, but the part has data for them: Pricing (1 active price), Inventory (2 stock movements)"},
		{"missing BOM and a setting", reports.PartCategoryIssue{Category: "CAT", MissingBom: true, PoLines: 1},
			"CAT parts are built from a BOM, but this one has no BOM lines; CAT has these settings off, but the part has data for them: Orders (1 PO line)"},
	} {
		if got := categoryProblem(c.in); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// Opening the page lists the utilities and runs none of them (#677).
func TestUtilitiesPage_ListsWithoutRunning(t *testing.T) {
	h := testHandler() // no database: a check that ran would panic or fail
	h.tmplFS = templatesFS
	if err := h.loadTemplates(); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.UtilitiesReport(rec, httptest.NewRequest(http.MethodGet, "/settings/utilities", nil))
	body := rec.Body.String()
	requireContains(t, "utilities page", body,
		"Part category issues", `data-utility="/settings/utilities/category-issues"`,
		"Dead attachment file links", `data-utility="/settings/utilities/dead-links"`,
		"Preferred attachment points at a deleted attachment", `data-utility="/settings/utilities/deleted-primary"`,
		"/static/settings/utilities.js")
	if strings.Contains(body, "No issues found") {
		t.Error("the page shows results before anything is run")
	}
}

func TestUtilityRun_UnknownKey(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/settings/utilities/nope", nil)
	req.SetPathValue("key", "nope")
	rec := httptest.NewRecorder()
	testHandler().UtilityRun(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestUtilityResultsFragment(t *testing.T) {
	render := func(rows []utilRow) string {
		return executeKeyed(t, "layout:settings/utilities.html", "utility_results", rows)
	}
	requireContains(t, "no rows", render(nil), "No issues found")
	out := render([]utilRow{{Label: "BUY-1", Detail: "a <problem>", URL: "/part/7"}})
	requireContains(t, "one row", out, `<a href="/part/7">BUY-1</a>`, "a &lt;problem&gt;", "1 issue found")
	if strings.Contains(out, "<html") {
		t.Error("fragment includes the page layout")
	}
}
