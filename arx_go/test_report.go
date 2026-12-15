package main

import (
	"database/sql"
	"log"
	"net/http"
	"strconv"
	"time"
)

// TestReport – GET /forms/{id}/tests/{testID}/report
// Shows all recorded results for a single test step across every active record of the form.
func (h *Handler) TestReport(w http.ResponseWriter, r *http.Request) {
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	testID, err := strconv.Atoi(r.PathValue("testID"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	hdr, err := h.records().GetFormHeader(r.Context(), formID)
	if err == sql.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	form := testForm(hdr)

	step, err := h.records().GetStep(r.Context(), testID)
	if err == sql.ErrNoRows || (err == nil && step.FormID != formID) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	h.renderRecords(w, r, "test_report.html", map[string]any{
		"Form":      form,
		"Step":      step,
		"ActiveTab": "records",
		"TestMode":  h.cfg().TestMode,
	})
}

// TestReportRows — GET /api/forms/{id}/tests/{testID}/report/rows
// JSON rows for the test report's shared client-side table: every active record's
// recorded result for one test step, in the default report order.
func (h *Handler) TestReportRows(w http.ResponseWriter, r *http.Request) {
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	testID, err := strconv.Atoi(r.PathValue("testID"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	start := time.Now()

	format, err := h.records().GetStepFormat(r.Context(), testID, formID)
	if err == sql.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	type row struct {
		ID           int    `json:"id"`
		SN           string `json:"sn"`
		SNPN         string `json:"snPN"`
		PartNumberID int    `json:"pnId"`
		Date         string `json:"date"`
		ResultDate   string `json:"resultDate"`
		Result       string `json:"result"`
		PassFail     string `json:"pf"`
		Comment      string `json:"comment"`
	}

	results, err := h.records().ListStepResults(r.Context(), formID, testID)
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	loc := h.userLocation(r)
	out := make([]row, 0)
	for _, res := range results {
		rec := row{ID: res.ID, SN: res.SerialNumber, SNPN: res.SubjectPartNumber, PartNumberID: res.PartID,
			Comment: res.Comment, Result: applyResultFormat(res.Result, format)}
		if res.RecordDate != nil {
			rec.Date = res.RecordDate.Format("2006-01-02 15:04")
		}
		if res.UpdatedAt != nil {
			// updated_at is a timestamptz scanned in time.Local; show it in the viewer's zone (#279).
			rec.ResultDate = res.UpdatedAt.In(loc).Format("2006-01-02 15:04")
		}
		switch {
		case res.PassFail == nil:
			rec.PassFail = "—"
		case *res.PassFail:
			rec.PassFail = "PASS"
		default:
			rec.PassFail = "FAIL"
		}
		out = append(out, rec)
	}
	log.Printf("[rows] report form=%d test=%d: %d rows in %v", formID, testID, len(out), time.Since(start))
	writeJSON(w, out)
}
