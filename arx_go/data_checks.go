package main

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"arx/internal/db"
	"arx/internal/parts"
	"arx/internal/reports"
)

// dataCheck is one read-only check, shown on Reports → Data Quality or on the Settings →
// Utilities tab. run returns the offending rows, one cell per header; none means it passed.
type dataCheck struct {
	Key     string // last segment of its URL
	Title   string
	Desc    string
	Headers []string // column names, also the CSV header
	run     func(context.Context) ([][]checkCell, error)
}

type checkCell struct {
	Text string
	URL  string // "" = plain text
}

// checkGroup is one heading on the Data Quality page.
type checkGroup struct {
	Title  string
	Checks []dataCheck
}

// checkResults is the data of the check_results fragment.
type checkResults struct {
	Headers []string
	Rows    [][]checkCell
}

// dataQualityGroups lists the Data Quality checks in page order. A group with no checks isn't shown.
func (h *Handler) dataQualityGroups() []checkGroup {
	groups := []checkGroup{
		{"Parts", h.partChecks()},
		{"Suppliers and cost", h.supplierChecks()},
		{"BOMs", h.bomChecks()},
		{"Stock", h.stockChecks()},
		{"Companies", h.companyChecks()},
	}
	return slices.DeleteFunc(groups, func(g checkGroup) bool { return len(g.Checks) == 0 })
}

// dataQualityChecks is every Data Quality check, without its group.
func (h *Handler) dataQualityChecks() []dataCheck {
	var all []dataCheck
	for _, g := range h.dataQualityGroups() {
		all = append(all, g.Checks...)
	}
	return all
}

func findCheck(checks []dataCheck, key string) (dataCheck, bool) {
	i := slices.IndexFunc(checks, func(c dataCheck) bool { return c.Key == key })
	if i < 0 {
		return dataCheck{}, false
	}
	return checks[i], true
}

// serveCheck runs the check named by the {key} path value and returns its results as the
// HTML fragment its card loads.
func (h *Handler) serveCheck(w http.ResponseWriter, r *http.Request, page string, checks []dataCheck) {
	c, ok := findCheck(checks, r.PathValue("key"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	rows, err := c.run(r.Context())
	if err != nil {
		http.Error(w, h.userErr("Could not run this check", err), http.StatusInternalServerError)
		return
	}
	h.renderFragment(w, "layout:"+page, "check_results", checkResults{c.Headers, rows})
}

// utilRow is one flagged item: a clickable label and a human-readable problem.
type utilRow struct {
	Label  string // primary identifier (part number, PO number, company name)
	Detail string // what's wrong
	URL    string // link to the owning record's detail page ("" = no link)
}

// labelProblem is the run func of a check whose columns are the flagged item and its problem.
func labelProblem(run func(context.Context) ([]utilRow, error)) func(context.Context) ([][]checkCell, error) {
	return func(ctx context.Context) ([][]checkCell, error) {
		rows, err := run(ctx)
		return db.MapRows(rows, func(r utilRow) []checkCell {
			return []checkCell{{Text: r.Label, URL: r.URL}, {Text: r.Detail}}
		}), err
	}
}

// partListHeaders are the columns of a check that lists parts.
var partListHeaders = []string{"Part Number", "Description", "Category"}

// partCell is a part number linking to that detail tab of the part, or to the part's page when its
// category hides the tab.
func (h *Handler) partCell(id int, partNumber, category, detailTab string) checkCell {
	cell := checkCell{Text: partNumber, URL: "/part/" + strconv.Itoa(id)}
	if tabVisible(parts.Part{Tabs: parts.TabsForCategory(h.st().partCategories, category)}, detailTab) {
		cell.URL += "/" + detailTab
	}
	return cell
}

// partList is the run func of a check that lists parts, each part number linking to that
// detail tab of the part.
func (h *Handler) partList(list func(context.Context) ([]reports.DataQualityPart, error), tab string) func(context.Context) ([][]checkCell, error) {
	return func(ctx context.Context) ([][]checkCell, error) {
		found, err := list(ctx)
		return db.MapRows(found, func(p reports.DataQualityPart) []checkCell {
			return []checkCell{h.partCell(p.ID, p.PartNumber, p.Category, tab), {Text: p.Description}, {Text: p.Category}}
		}), err
	}
}
