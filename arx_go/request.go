package main

import (
	"net/http"
	"strconv"
)

// pathID parses the named path value as an int; a bad id renders the 404 page.
func (h *Handler) pathID(w http.ResponseWriter, r *http.Request, name string) (int, bool) {
	id, err := strconv.Atoi(r.PathValue(name))
	if err != nil {
		h.NotFound(w, r)
		return 0, false
	}
	return id, true
}

// pathIDJSON is pathID for JSON endpoints: a bad id is a 404 {"error"}.
func pathIDJSON(w http.ResponseWriter, r *http.Request, name string) (int, bool) {
	id, err := strconv.Atoi(r.PathValue(name))
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Not found")
		return 0, false
	}
	return id, true
}
