package main

import (
	"context"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"arx/internal/db"
	"arx/internal/docfiles"
	"arx/internal/reports"
	"arx/internal/urlutil"
)

// utility is one read-only diagnostic on the Settings → Utilities page. run returns the
// offending rows; none means the check passed.
type utility struct {
	Key   string // last segment of its URL, /settings/utilities/{key}
	Title string
	Desc  string
	run   func(context.Context) ([]utilRow, error)
}

// utilRow is one flagged item: a clickable label and a human-readable problem.
type utilRow struct {
	Label  string // primary identifier (part number, PO number, company name)
	Detail string // what's wrong
	URL    string // link to the owning record's detail page ("" = no link)
}

// utilities lists the diagnostics in page order.
func (h *Handler) utilities() []utility {
	return []utility{
		{"category-issues", "Part category issues",
			"Active parts that don't fit their category: they have data for a setting the category has off, have no BOM although the category is built from one, or have no category. Stock received on a PO is not counted.",
			h.checkCategoryIssues},
		{"dead-links", "Dead attachment file links",
			"Active attachments whose LOCAL: file or folder no longer exists on disk. External http(s) links are not checked.",
			h.checkDeadLinks},
		{"deleted-primary", "Preferred attachment points at a deleted attachment",
			"Parts or companies whose preferred attachment references an attachment that has been soft-deleted (is_active = 0).",
			h.checkSoftDeletedAttachmentPointers},
	}
}

// UtilitiesReport lists the utilities (GET /settings/utilities). It runs none of them: each
// has a Run button that loads its results from UtilityRun (#677).
func (h *Handler) UtilitiesReport(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, "settings/utilities.html", map[string]any{
		"ActiveTab": "settings",
		"Utilities": h.utilities(),
	})
}

// UtilityRun runs one utility and returns its results as an HTML fragment for the Utilities
// page (GET /settings/utilities/{key}).
func (h *Handler) UtilityRun(w http.ResponseWriter, r *http.Request) {
	utils := h.utilities()
	i := slices.IndexFunc(utils, func(u utility) bool { return u.Key == r.PathValue("key") })
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	rows, err := utils[i].run(r.Context())
	if err != nil {
		http.Error(w, h.userErr("Could not run this utility", err), http.StatusInternalServerError)
		return
	}
	h.renderFragment(w, "layout:settings/utilities.html", "utility_results", rows)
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

// deadLocalTarget reports whether a LOCAL: attachment link points at a file or
// directory that is missing (or the wrong type) under root. It returns a reason
// and true when the target is dead. http links, absolute paths, and empty values
// are not checked (dead == false). A type mismatch (file link → folder, or vice
// versa) is flagged because it fails to serve at runtime the same way a missing
// file does (see serveRootFile / serveRootDir in files.go).
func deadLocalTarget(root, link string) (reason string, dead bool) {
	if root == "" || !urlutil.IsLocalFile(link) {
		return "", false
	}
	rel := strings.ReplaceAll(urlutil.StripLocalPrefix(link), "\\", "/")
	path, ok := docfiles.SafePath(root, rel)
	if !ok {
		return "unresolvable path: " + link, true
	}
	info, err := os.Stat(path)
	wantDir := urlutil.IsLocalDir(link)
	switch {
	case os.IsNotExist(err):
		return "missing on disk: " + link, true
	case err != nil:
		return "unreadable: " + link, true
	case wantDir && !info.IsDir():
		return "link is a folder but target is a file: " + link, true
	case !wantDir && info.IsDir():
		return "link is a file but target is a folder: " + link, true
	}
	return "", false
}

// checkDeadLinks flags active attachments whose LOCAL: file/folder is missing.
// Part attachments resolve against DOC_CONTROL_ROOT; company attachments against
// SUPPLIER_FILES_ROOT (falling back to DOC_CONTROL_ROOT), mirroring how the app
// serves each (see serveRootFile(localFiles) vs serveRootFile(supplierFiles)).
func (h *Handler) checkDeadLinks(ctx context.Context) ([]utilRow, error) {
	var found []utilRow

	// scan flags rows whose LOCAL: target is dead under root, linking each to urlPrefix+id.
	scan := func(links []reports.AttachmentLink, root, urlPrefix string) {
		for _, l := range links {
			if reason, dead := deadLocalTarget(root, l.Link); dead {
				found = append(found, utilRow{
					Label:  l.Label,
					Detail: reason,
					URL:    urlPrefix + strconv.Itoa(l.ID),
				})
			}
		}
	}

	// Part attachments resolve against DOC_CONTROL_ROOT.
	partLinks, err := h.reports().PartAttachmentLinks(ctx)
	if err != nil {
		return found, err
	}
	scan(partLinks, h.cfg().DocControlRoot, "/part/")

	// Company attachments resolve against SUPPLIER_FILES_ROOT (fallback DOC_CONTROL_ROOT).
	supplierRoot := h.companyAttachmentRoot()
	compLinks, err := h.reports().CompanyAttachmentLinks(ctx)
	if err != nil {
		return found, err
	}
	scan(compLinks, supplierRoot, "/supplier/")

	return found, nil
}

// checkSoftDeletedAttachmentPointers flags parts/companies whose primary
// attachment points at an attachment row that still exists but is soft-deleted
// (is_active = 0). The enforced FKs on the primary_attachment_id columns prevent a
// pointer to a row that is gone entirely, but not this one.
func (h *Handler) checkSoftDeletedAttachmentPointers(ctx context.Context) ([]utilRow, error) {
	var found []utilRow

	// flag flags every row, linking each to urlPrefix+id.
	flag := func(owners []reports.Labeled, urlPrefix string) {
		for _, o := range owners {
			found = append(found, utilRow{
				Label:  o.Label,
				Detail: "preferred attachment is soft-deleted",
				URL:    urlPrefix + strconv.Itoa(o.ID),
			})
		}
	}

	parts, err := h.reports().PartsWithDeletedPrimary(ctx)
	if err != nil {
		return found, err
	}
	flag(parts, "/part/")

	companies, err := h.reports().CompaniesWithDeletedPrimary(ctx)
	if err != nil {
		return found, err
	}
	flag(companies, "/supplier/")

	return found, nil
}
