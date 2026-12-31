package main

import (
	"net/http"
	"net/url"
	"path"
	"strings"
)

// renderPrint executes a pre-parsed standalone template (no layout wrapper).
// Used for print views that ship their own full HTML document.
func (h *Handler) renderPrint(w http.ResponseWriter, page string, data any) {
	tmpl := h.tmpl(w, "print:"+page)
	if tmpl == nil {
		return
	}
	if err := tmpl.ExecuteTemplate(w, path.Base(page), data); err != nil {
		serverError(w, "template execute error", err)
	}
}

// renderPopout executes one named fragment from templates/shared/popouts.html (no layout),
// for the hover-popout component (#365).
func (h *Handler) renderPopout(w http.ResponseWriter, name string, data any) {
	h.renderFragment(w, "popouts", name, data)
}

// renderFragment executes one named template from the pre-parsed set key (see parseTemplates),
// without the layout, for HTML that a page script loads.
func (h *Handler) renderFragment(w http.ResponseWriter, key, name string, data any) {
	tmpl := h.tmpl(w, key)
	if tmpl == nil {
		return
	}
	if err := tmpl.ExecuteTemplate(w, name, data); err != nil {
		serverError(w, "template execute error", err)
	}
}

// render executes "layout" from the pre-parsed layout + partials + page template.
func (h *Handler) render(w http.ResponseWriter, r *http.Request, page string, data map[string]any) {
	s := h.st()
	data["AppVersion"] = s.cfg.Version
	data["SchemaMismatch"] = s.schemaMismatch
	data["DBConnError"] = s.dbConnError
	data["TestMode"] = s.cfg.TestMode
	data["CurrentUser"] = h.currentUser(r)
	data["UserLoc"] = h.userLocation(r)
	data["PageSession"] = h.pageSession(w, r)
	data["CompanyLogo"] = h.companyLogoURL()
	data["AccentThemeClass"] = h.accentThemeClass(r)
	data["Title"] = "Arx Parts Master"
	data["Favicon"] = "/static/shared/favicon.png"
	data["FaviconType"] = "image/png"
	applySectionBar(data)
	if strings.HasPrefix(page, "records/") {
		data["Title"] = "Arx: Test Records"
		data["ExtraScript"] = "/static/records/app.js"
	}
	tmpl := h.tmpl(w, "layout:"+page)
	if tmpl == nil {
		return
	}
	if err := tmpl.ExecuteTemplate(w, "layout", data); err != nil {
		serverError(w, "template execute error", err)
	}
}

func (h *Handler) NotFound(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNotFound)
	h.render(w, r, "shared/not_found.html", map[string]any{})
}

// sameOriginRefererPath returns the path+query of the request's Referer if it
// points back at this same host, or "" otherwise (guards against an
// open-redirect-style "Back" link from a spoofed/external Referer header).
func sameOriginRefererPath(r *http.Request) string {
	ref, err := url.Parse(r.Referer())
	if err != nil || ref.Host != r.Host {
		return ""
	}
	return ref.RequestURI()
}

func (h *Handler) renderError(w http.ResponseWriter, r *http.Request, msg string) {
	h.render(w, r, "shared/error.html", map[string]any{
		"Error":   msg,
		"BackURL": sameOriginRefererPath(r),
	})
}

// popoutRows caps the list rows shown in a popout; handlers fetch one extra to know whether to say "and more".
const popoutRows = 5

// capPopoutRows trims rows to popoutRows and reports whether any were dropped.
func capPopoutRows[T any](rows []T) ([]T, bool) {
	if len(rows) > popoutRows {
		return rows[:popoutRows], true
	}
	return rows, false
}
