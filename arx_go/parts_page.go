package main

import (
	"context"
	"fmt"
	"net/http"

	"arx/arx_go/models"
)

// partTab loads the part named by the "id" path value for a GET detail tab, running fetch (when
// non-nil) concurrently with the part lookup (#431). It renders the 404 page for a bad id, the
// not-found / load-error page for a missing part, and the "does not apply" page when the tab is
// hidden for the part's category; fetch's error (already prefixed for display, via pageErr) is
// rendered only when the part loaded and the gate passed. fetch must use the ctx it is given and
// write only variables the caller's closure owns. data comes pre-filled with Part, ActiveTab,
// ActiveDetailTab and the nav back link.
func (h *Handler) partTab(w http.ResponseWriter, r *http.Request, detailTab string,
	fetch func(ctx context.Context, partID int) error) (data map[string]any, p models.Part, ok bool) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return nil, models.Part{}, false
	}
	var pErr, tabErr error
	if fetch == nil {
		p, pErr = h.fetchPartBasic(r.Context(), id)
	} else {
		_ = parallel(r.Context(),
			func(ctx context.Context) error { p, pErr = h.fetchPartBasic(ctx, id); return nil },
			func(ctx context.Context) error { tabErr = fetch(ctx, id); return nil },
		)
	}
	if pErr != nil {
		h.renderError(w, r, loadErr("part", pErr).Error())
		return nil, models.Part{}, false
	}
	h.applyCategoryTabs(r.Context(), &p)
	h.setNavContext(w, r, fmt.Sprintf("/part/%d", p.ID), p.PartNumber)
	if !h.tabGate(w, r, p, detailTab) {
		return nil, models.Part{}, false
	}
	if tabErr != nil {
		h.renderError(w, r, tabErr.Error())
		return nil, models.Part{}, false
	}
	backURL, backLabel := navBack(h.session(r))
	return map[string]any{
		"Part": p, "ActiveTab": "parts", "ActiveDetailTab": detailTab,
		"NavBackURL": backURL, "NavBackLabel": backLabel,
	}, p, true
}

// partForWrite loads the part named by the "id" path value for a POST (or a non-page GET such as
// a CSV export) and applies the same category gate as partTab, rendering the error page on
// failure. It sets no nav context.
func (h *Handler) partForWrite(w http.ResponseWriter, r *http.Request, detailTab string) (models.Part, bool) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return models.Part{}, false
	}
	p, err := h.fetchPartBasic(r.Context(), id)
	if err != nil {
		h.renderError(w, r, loadErr("part", err).Error())
		return models.Part{}, false
	}
	h.applyCategoryTabs(r.Context(), &p)
	if !h.tabGate(w, r, p, detailTab) {
		return models.Part{}, false
	}
	return p, true
}

// tabGate renders the "does not apply" page when detailTab is hidden for p's category.
func (h *Handler) tabGate(w http.ResponseWriter, r *http.Request, p models.Part, detailTab string) bool {
	if !tabVisible(p, detailTab) {
		h.renderError(w, r, "The "+detailTab+" section does not apply to "+p.Category+" parts.")
		return false
	}
	return true
}
