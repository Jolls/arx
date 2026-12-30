package main

import (
	"context"
	"strings"
	"testing"

	arxbase "arx/internal/config"
	"arx/internal/parts"
)

func renderStatusBar(t *testing.T, p parts.Part) string {
	t.Helper()
	return renderToString(t, partialsOnly(t), "part_status_bar", map[string]any{"Part": p, "PrimaryAtt": nil})
}

func renderPartEdit(t *testing.T, p parts.Part, cats []parts.Category) string {
	t.Helper()
	return renderPageContent(t, "parts/part_edit.html", map[string]any{
		"Part": p, "IsNew": true, "ActiveDetailTab": "edit", "Categories": cats})
}

// The header bar shows the category code, or a dash for an uncategorized part.
func TestPartStatusBar_CategoryValue(t *testing.T) {
	requireContains(t, "categorized", renderStatusBar(t, parts.Part{Category: "BUY"}), `<div class="part-status-value">BUY</div>`)
	requireContains(t, "uncategorized", renderStatusBar(t, parts.Part{}), `<div class="part-status-value">—</div>`)
}

// The part form preselects the part's category, and BUY when it has none.
func TestPartEdit_CategorySelection(t *testing.T) {
	cats := parts.DefaultCategories()
	requireContains(t, "no category", renderPartEdit(t, parts.Part{}, cats), `<option value="BUY" selected`)
	requireContains(t, "RAW", renderPartEdit(t, parts.Part{Category: "RAW"}, cats), `<option value="RAW" selected`)
}

// The header bar's category value has a tooltip with the category's label and description (#671).
func TestPartHeaderCategoryTooltip(t *testing.T) {
	h := New(nil, &arxbase.Config{}, templatesFS, nil)
	h.loadPartCategories(context.Background())

	raw := parts.Part{Category: "RAW"}
	h.applyCategoryTabs(&raw)
	requireContains(t, "RAW", renderStatusBar(t, raw), `<span data-bs-toggle="tooltip" title="Raw Material — `+
		`Material bought in bulk, such as sheet, bar or wire, and used to make other parts. Includes supplies such as glue and solder.">RAW</span>`)

	unknown := parts.Part{Category: "ZZZ"}
	h.applyCategoryTabs(&unknown)
	requireContains(t, "unknown code", renderStatusBar(t, unknown), `<div class="part-status-value">ZZZ</div>`)
}

// The part form carries each category's description for category_help.js to show (#671).
func TestPartEdit_CategoryHelp(t *testing.T) {
	out := renderPartEdit(t, parts.Part{}, []parts.Category{
		{Code: "A", Label: "Alpha", Description: "Alpha text"}, {Code: "B", Label: "Beta"}})
	requireContains(t, "part form", out, `<option value="A" data-description="Alpha text">`, `<option value="B">`,
		`data-category-help="category-help"`, `<div id="category-help" class="form-text d-none"></div>`,
		`src="/static/parts/category_help.js?v=`)
	if n := strings.Count(out, "data-description="); n != 1 {
		t.Errorf("data-description count = %d, want 1 (none for a blank description)", n)
	}
}
