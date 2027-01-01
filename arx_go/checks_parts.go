package main

import (
	"context"
	"strconv"
	"strings"

	"arx/internal/db"
	"arx/internal/reports"
)

// partChecks are the Data Quality → Parts checks.
func (h *Handler) partChecks() []dataCheck {
	return []dataCheck{
		{"no-attachments", "Parts with no attachments",
			"Active BUY, FAB, ASM, MFG, DWG and FIXT parts with no attachments.",
			partListHeaders,
			h.partList(h.reports().PartsNoAttachments, "attachments")},
		{"category-issues", "Part category issues",
			"Active parts that don't fit their category: they have data for a setting the category has off, have no BOM although the category is built from one, or have no category. Stock received on a PO is not counted.",
			[]string{"Part Number", "Problem"},
			labelProblem(h.checkCategoryIssues)},
	}
}

// checkCategoryIssues flags active parts that don't fit their category (#677).
func (h *Handler) checkCategoryIssues(ctx context.Context) ([]utilRow, error) {
	issues, err := h.reports().PartCategoryIssues(ctx)
	if err != nil {
		return nil, err
	}
	return db.MapRows(issues, func(p reports.PartCategoryIssue) utilRow {
		return utilRow{Label: p.PartNumber, Detail: categoryProblem(p), URL: "/part/" + strconv.Itoa(p.ID)}
	}), nil
}

// categoryProblem says everything about the part that doesn't fit its category.
func categoryProblem(p reports.PartCategoryIssue) string {
	if p.Category == "" {
		return "No category set"
	}
	var problems, has []string
	if p.MissingBom {
		problems = append(problems, p.Category+" parts are built from a BOM, but this one has no BOM lines")
	}
	// add notes data the part has for a setting that is off, under the setting's name in Settings.
	add := func(setting string, n int, noun string) {
		if n > 0 {
			has = append(has, setting+" ("+plural(n, noun)+")")
		}
	}
	add("BOM", p.BomLines, "line")
	add("Orders", p.PoLines, "PO line")
	add("Pricing", p.Prices, "active price")
	add("Mfg Parts", p.MfgParts, "part number")
	add("Suppliers", p.Suppliers, "supplier part")
	add("Inventory", p.StockMoves, "stock movement")
	if len(has) > 0 {
		problems = append(problems, p.Category+" has these settings off, but the part has data for them: "+strings.Join(has, ", "))
	}
	return strings.Join(problems, "; ")
}
