package main

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"strings"

	"arx/internal/docfiles"
	"arx/internal/reports"
	"arx/internal/urlutil"
)

// utilities lists the Settings → Utilities checks in page order.
func (h *Handler) utilities() []dataCheck {
	headers := []string{"Item", "Problem"}
	return append([]dataCheck{
		{"dead-links", "Dead attachment file links",
			"Active attachments whose LOCAL: file or folder no longer exists on disk. External http(s) links are not checked.",
			headers,
			labelProblem(h.checkDeadLinks)},
		{"deleted-primary", "Preferred attachment points at a deleted attachment",
			"Parts or companies whose preferred attachment references an attachment that has been soft-deleted (is_active = 0).",
			headers,
			labelProblem(h.checkSoftDeletedAttachmentPointers)},
	}, h.recordChecks()...)
}

// UtilitiesRedirect sends the old Utilities page to its Settings tab (GET /settings/utilities).
func (h *Handler) UtilitiesRedirect(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/settings#utilities", http.StatusSeeOther)
}

// UtilityRun runs one Utilities check (GET /settings/utilities/{key}).
func (h *Handler) UtilityRun(w http.ResponseWriter, r *http.Request) {
	h.serveCheck(w, r, "settings/settings.html", h.utilities())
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
