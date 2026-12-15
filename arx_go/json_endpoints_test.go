package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// JSON endpoints (#510): a short query answers [] without touching the DB; a DB error is a
// 500 {"error"} instead of an empty list; a bad path id is a 404 {"error"}.

// closedDBHandler returns a handler whose every query fails with "sql: database is closed".
func closedDBHandler() *Handler {
	h := testHandlerWithDB()
	h.CloseDB()
	return h
}

func callJSON(fn http.HandlerFunc, target string, pathVals map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range pathVals {
		req.SetPathValue(k, v)
	}
	rec := httptest.NewRecorder()
	fn(rec, req)
	return rec
}

func wantJSONError(t *testing.T, label string, rec *httptest.ResponseRecorder, code int) {
	t.Helper()
	if rec.Code != code {
		t.Errorf("%s: status %d, want %d (body %q)", label, rec.Code, code, rec.Body.String())
		return
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("%s: Content-Type %q, want application/json", label, ct)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" {
		t.Errorf("%s: body %q, want {\"error\": <non-empty>}", label, rec.Body.String())
	}
}

func TestAPISearchEndpoints_ShortQueryReturnsEmptyArray(t *testing.T) {
	h := closedDBHandler()
	for name, fn := range map[string]http.HandlerFunc{"APIPartSearch": h.APIPartSearch, "APISupplierSearch": h.APISupplierSearch} {
		rec := callJSON(fn, "/api/x/search?q=a", nil)
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
			t.Errorf("%s: status %d body %q, want 200 []", name, rec.Code, rec.Body.String())
		}
	}
}

func TestAPIPartSearch_DBError_Returns500JSON(t *testing.T) {
	wantJSONError(t, "APIPartSearch", callJSON(closedDBHandler().APIPartSearch, "/api/parts/search?q=ab", nil), http.StatusInternalServerError)
}

func TestAPISupplierSearch_DBError_Returns500JSON(t *testing.T) {
	wantJSONError(t, "APISupplierSearch", callJSON(closedDBHandler().APISupplierSearch, "/api/suppliers/search?q=ab", nil), http.StatusInternalServerError)
}

func TestAPIPartBOMChildren_DBError_Returns500JSON(t *testing.T) {
	wantJSONError(t, "APIPartBOMChildren", callJSON(closedDBHandler().APIPartBOMChildren, "/api/part/5/bom-children", map[string]string{"id": "5"}), http.StatusInternalServerError)
}

func TestAPIPartBOMChildren_BadID_Returns404JSON(t *testing.T) {
	wantJSONError(t, "APIPartBOMChildren", callJSON(closedDBHandler().APIPartBOMChildren, "/api/part/abc/bom-children", map[string]string{"id": "abc"}), http.StatusNotFound)
}

func TestAPISupplierContacts_DBError_Returns500JSON(t *testing.T) {
	wantJSONError(t, "APISupplierContacts", callJSON(closedDBHandler().APISupplierContacts, "/api/supplier/5/contacts", map[string]string{"id": "5"}), http.StatusInternalServerError)
}

func TestAPISupplierContacts_BadID_Returns404JSON(t *testing.T) {
	wantJSONError(t, "APISupplierContacts", callJSON(closedDBHandler().APISupplierContacts, "/api/supplier/abc/contacts", map[string]string{"id": "abc"}), http.StatusNotFound)
}
