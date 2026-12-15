package main

import (
	"net/http"
	"strings"

	"github.com/gorilla/sessions"
)

// --- Nav context (breadcrumb back-link) ------------------------------------

var listPaths = map[string]bool{
	"/": true, "/pos": true, "/rfqs": true, "/suppliers": true, "/contacts": true,
	"/lots": true, "/units": true, "/builds": true,
}

func resourceBase(path string) string {
	path = strings.TrimRight(path, "/")
	parts := strings.SplitN(path, "/", 4)
	if len(parts) >= 3 {
		return strings.Join(parts[:3], "/")
	}
	return path
}

func (h *Handler) setNavContext(w http.ResponseWriter, r *http.Request, url, label string) {
	sess := h.session(r)

	if ref := r.Referer(); ref != "" {
		refPath, _, _ := strings.Cut(ref, "?")
		if idx := strings.Index(refPath, "://"); idx >= 0 {
			refPath = refPath[idx+3:]
			if sl := strings.Index(refPath, "/"); sl >= 0 {
				refPath = refPath[sl:]
			}
		}
		refPath = strings.TrimRight(refPath, "/")
		if refPath == "" {
			refPath = "/"
		}

		if resourceBase(refPath) != resourceBase(url) {
			if listPaths[refPath] {
				delete(sess.Values, "nav_back_url")
				delete(sess.Values, "nav_back_label")
			} else {
				sess.Values["nav_back_url"] = sess.Values["nav_current_url"]
				sess.Values["nav_back_label"] = sess.Values["nav_current_label"]
			}
		}
	}

	sess.Values["nav_current_url"] = url
	sess.Values["nav_current_label"] = label
	sess.Save(r, w)
}

func navBack(sess *sessions.Session) (url, label string) {
	if u, ok := sess.Values["nav_back_url"].(string); ok {
		url = u
	}
	if l, ok := sess.Values["nav_back_label"].(string); ok {
		label = l
	}
	return
}
