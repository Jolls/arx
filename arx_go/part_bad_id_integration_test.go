//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Non-numeric secondary path ids on part pages render the 404 page (#510).
func TestIntegration_PartPages_BadSecondaryID_Is404Page(t *testing.T) {
	h, done := liveHandler(t)
	defer done()
	// A seeded part whose category shows each tab.
	partFor := map[string]string{"lots": "3007", "units": "3013", "pricing": "3002", "mfg-parts": "3002", "suppliers": "3002"}
	rows := []partGateRow{
		{"PartAttachmentUpdate", func(h *Handler) http.HandlerFunc { return h.PartAttachmentUpdate }, "attachments", true, "attID"},
		{"PartAttachmentDelete", func(h *Handler) http.HandlerFunc { return h.PartAttachmentDelete }, "attachments", true, "attID"},
	}
	partFor["attachments"] = "3005"
	for _, row := range partGateRows {
		if row.second != "" {
			rows = append(rows, row)
		}
	}
	for _, row := range rows {
		rec := row.call(h, partFor[row.tab])
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Page not found.") {
			t.Errorf("%s: status %d, want 404 with %q", row.name, rec.Code, "Page not found.")
		}
	}
}

// Non-numeric path ids on part JSON endpoints return 404 {"error":"Not found"} (#510).
func TestIntegration_PartAPIs_BadID_Is404JSON(t *testing.T) {
	h, done := liveHandler(t)
	defer done()
	for _, c := range []struct {
		name   string
		fn     http.HandlerFunc
		method string
		vals   map[string]string
	}{
		{"PartRecordsRows", h.PartRecordsRows, http.MethodGet, map[string]string{"id": "abc"}},
		{"LotRecordsRows", h.LotRecordsRows, http.MethodGet, map[string]string{"id": "3007", "lotID": "abc"}},
		{"UnitRecordsRows", h.UnitRecordsRows, http.MethodGet, map[string]string{"id": "3013", "unitID": "abc"}},
		{"APILotSources", h.APILotSources, http.MethodGet, map[string]string{"id": "3007", "lotID": "abc"}},
		{"APIPartLocalAttachments", h.APIPartLocalAttachments, http.MethodGet, map[string]string{"id": "abc"}},
		{"APIPartAttachmentName", h.APIPartAttachmentName, http.MethodGet, map[string]string{"id": "abc"}},
		{"APIPartPasteAttachment", h.APIPartPasteAttachment, http.MethodPost, map[string]string{"id": "abc"}},
		{"APIPartPasteAttachmentReplace", h.APIPartPasteAttachmentReplace, http.MethodPost, map[string]string{"id": "3005", "attID": "abc"}},
		{"APIPartGenerateThumbnail", h.APIPartGenerateThumbnail, http.MethodPost, map[string]string{"id": "3005", "attID": "abc"}},
	} {
		req := httptest.NewRequest(c.method, "/api/x", strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range c.vals {
			req.SetPathValue(k, v)
		}
		rec := httptest.NewRecorder()
		c.fn(rec, req)
		var body struct{ Error string }
		if rec.Code != http.StatusNotFound || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Error != "Not found" {
			t.Errorf("%s: status %d body %s, want 404 {\"error\":\"Not found\"}", c.name, rec.Code, rec.Body.String())
		}
	}
}
