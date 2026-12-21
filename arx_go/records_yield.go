package main

import (
	"database/sql"
	"errors"
	"net/http"

	"arx/internal/records"
)

// RecordsYieldSummary — GET /forms/{id}/yield
// Shows total/passed/failed record counts and first-pass yield % for a form
// over a selectable date range, optionally broken down by month.
func (h *Handler) RecordsYieldSummary(w http.ResponseWriter, r *http.Request) {
	formID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	form, err := h.records().GetFormHeader(r.Context(), formID)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	filters := parseRecordFilters(r.URL.Query())
	grouped := r.URL.Query().Get("group") == "month"

	rows, err := h.records().ListYieldRecords(r.Context(), formID, filters.From, filters.To)
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	total, monthly := records.ComputeYieldBuckets(rows, grouped)

	h.render(w, r, "records/yield.html", map[string]any{
		"Form":      form,
		"Total":     total,
		"Monthly":   monthly,
		"Grouped":   grouped,
		"FromStr":   filters.FromStr,
		"ToStr":     filters.ToStr,
		"ActiveTab": "records",
	})
}
