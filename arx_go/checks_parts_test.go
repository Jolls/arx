package main

import (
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
