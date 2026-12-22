//go:build integration

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// PartUpdate error paths (#506): when partTab has already rendered an error page,
// the handler must not render part_edit.html onto the same response.

func onePage(t *testing.T, label, body string) {
	t.Helper()
	if n := strings.Count(body, "</html>"); n != 1 {
		t.Errorf("%s: %d </html> in body, want 1", label, n)
	}
}

func TestIntegration_PartUpdate_EmptyPartNumber_ExistingPart(t *testing.T) {
	h := liveHandler(t)
	id, del := seedPart(t, h, context.Background(), "BUY")
	defer del()

	rec := httptest.NewRecorder()
	h.PartUpdate(rec, withID(postForm("/part/x", url.Values{"part_number": {""}}), id))
	assertStatus(t, "empty part number", rec, http.StatusOK)
	body := rec.Body.String()
	wantBody(t, "empty part number", body, "Part Number is required", `name="part_number"`)
	onePage(t, "empty part number", body)
}

// The error re-render keeps what the user submitted.
func TestIntegration_PartUpdate_EmptyPartNumber_KeepsSubmittedValues(t *testing.T) {
	h := liveHandler(t)
	id, del := seedPart(t, h, context.Background(), "BUY")
	defer del()

	rec := httptest.NewRecorder()
	h.PartUpdate(rec, withID(postForm("/part/x", url.Values{"part_number": {""}, "release_status": {"D"},
		"tracking_mode": {"serial"}, "user_field_1": {"uf-first"}, "user_field_10": {"uf-last"}}), id))
	wantBody(t, "submitted values", rec.Body.String(), `<option value="D" selected>`, `<option value="serial" selected>`,
		`value="uf-first"`, `value="uf-last"`)
}

// A zero-row UPDATE is not an error, so a missing id with a part number redirects to
// details (which then shows not-found). Pinned, not changed by #506.
func TestIntegration_PartUpdate_MissingPart_NonEmptyNumber_Redirects(t *testing.T) {
	h := liveHandler(t)

	rec := httptest.NewRecorder()
	h.PartUpdate(rec, withID(postForm("/part/x", url.Values{"part_number": {"X"}}), 999999999))
	assertStatus(t, "missing part", rec, http.StatusFound)
	if loc := rec.Header().Get("Location"); loc != "/part/999999999/details" {
		t.Errorf("Location = %q, want /part/999999999/details", loc)
	}
}

func TestIntegration_PartUpdate_MissingPart_RendersOnePage(t *testing.T) {
	h := liveHandler(t)

	rec := httptest.NewRecorder()
	h.PartUpdate(rec, withID(postForm("/part/x", url.Values{"part_number": {""}}), 999999999))
	body := rec.Body.String()
	wantBody(t, "missing part", body, "Part not found")
	wantNoBody(t, "missing part", body, `name="part_number"`, "Part Number is required")
	onePage(t, "missing part", body)
}

func TestIntegration_PartUpdate_InvalidID_RendersOnePage(t *testing.T) {
	h := liveHandler(t)

	req := postForm("/part/abc", url.Values{"part_number": {"X"}})
	req.SetPathValue("id", "abc")
	rec := httptest.NewRecorder()
	h.PartUpdate(rec, req)
	body := rec.Body.String()
	if rec.Code != http.StatusNotFound {
		t.Errorf("invalid id: status %d, want 404", rec.Code)
	}
	wantBody(t, "invalid id", body, "Page not found.")
	wantNoBody(t, "invalid id", body, `name="part_number"`)
	onePage(t, "invalid id", body)
}
