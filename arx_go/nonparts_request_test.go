package main

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	arxbase "arx/internal/config"
)

// Request helpers in the non-parts domains (#531).

func testModeTemplateHandler(t *testing.T) *Handler {
	t.Helper()
	h := New(nil, &arxbase.Config{TestMode: true, SessionSecret: "x"}, templatesFS, nil)
	if err := h.loadTemplates(); err != nil {
		t.Fatal(err)
	}
	return h
}

// render sets TestMode and CSRFToken itself, so page maps need not.
func TestRender_SetsTestModeAndCSRFToken(t *testing.T) {
	h := testModeTemplateHandler(t)
	for name, fn := range map[string]func(map[string]any){
		"render": func(m map[string]any) {
			h.render(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil), "shared/not_found.html", m)
		},
		"render records": func(m map[string]any) {
			h.render(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil), "records/index.html", m)
		},
	} {
		m := map[string]any{}
		fn(m)
		if m["TestMode"] != true {
			t.Errorf("%s: TestMode = %v, want true", name, m["TestMode"])
		}
		if tok, _ := m["CSRFToken"].(string); tok == "" {
			t.Errorf("%s: CSRFToken empty", name)
		}
	}
}

// renderLogin does not set TestMode, so its caller's map must keep the key.
func TestRenderLogin_KeepsTestModeFromHandler(t *testing.T) {
	h := testModeTemplateHandler(t)
	for _, tc := range []struct {
		data map[string]any
		want bool
	}{{map[string]any{}, false}, {map[string]any{"TestMode": true}, true}} {
		rec := httptest.NewRecorder()
		h.renderLogin(rec, httptest.NewRequest(http.MethodGet, "/login", nil), tc.data)
		if got := strings.Contains(rec.Body.String(), "TEST MODE"); got != tc.want {
			t.Errorf("data %v: TEST MODE shown = %v, want %v", tc.data, got, tc.want)
		}
	}
}

// A bad path id on a non-parts HTML endpoint renders the 404 page, before any DB access.
func TestNonPartsPages_BadID_Is404Page(t *testing.T) {
	h := templateHandler(t)
	bad := map[string]string{"id": "abc"}
	cases := []struct {
		name string
		fn   http.HandlerFunc
		vals map[string]string
	}{
		{"SettingsUsersResetPassword", h.SettingsUsersResetPassword, map[string]string{"userID": "abc"}},
		{"SettingsUsersToggleActive", h.SettingsUsersToggleActive, map[string]string{"userID": "abc"}},
		{"SettingsUsersToggleApprove", h.SettingsUsersToggleApprove, map[string]string{"userID": "abc"}},
		{"SettingsUsersToggleApproveRecords", h.SettingsUsersToggleApproveRecords, map[string]string{"userID": "abc"}},
		{"SettingsUsersToggleAdmin", h.SettingsUsersToggleAdmin, map[string]string{"userID": "abc"}},
		{"PopoutContact", h.PopoutContact, bad},
		{"PopoutSupplier", h.PopoutSupplier, bad},
		{"LockForm", h.LockForm, bad},
		{"UnlockForm", h.UnlockForm, bad},
		{"DuplicateForm", h.DuplicateForm, bad},
		{"CreateDuplicate", h.CreateDuplicate, bad},
		{"FormDef", h.FormDef, bad},
		{"EditFormDef", h.EditFormDef, bad},
		{"SaveFormDef", h.SaveFormDef, bad},
		{"ArchiveStep id", h.ArchiveStep, bad},
		{"ArchiveStep testID", h.ArchiveStep, map[string]string{"id": "1", "testID": "abc"}},
		{"RecordsFailureModes", h.RecordsFailureModes, bad},
		{"RecordsYieldSummary", h.RecordsYieldSummary, bad},
		{"LockRecord", h.LockRecord, bad},
		{"ApproveRecord", h.ApproveRecord, bad},
		{"UnlockRecord", h.UnlockRecord, bad},
		{"BulkLockRecords", h.BulkLockRecords, bad},
		{"RecordsList", h.RecordsList, bad},
		{"RecordDetail", h.RecordDetail, bad},
		{"RecordPrint", h.RecordPrint, bad},
		{"EditRecord", h.EditRecord, bad},
		{"NewRecord", h.NewRecord, bad},
		{"CreateRecord", h.CreateRecord, bad},
		{"DuplicateRecord", h.DuplicateRecord, bad},
		{"SaveResults", h.SaveResults, bad},
		{"ResyncRecord", h.ResyncRecord, bad},
		{"TestReport id", h.TestReport, bad},
		{"TestReport testID", h.TestReport, map[string]string{"id": "1", "testID": "abc"}},
		{"SupplierAttachmentDelete id", h.SupplierAttachmentDelete, map[string]string{"id": "abc", "attID": "1"}},
		{"SupplierAttachmentDelete attID", h.SupplierAttachmentDelete, map[string]string{"id": "1", "attID": "abc"}},
	}
	for _, c := range cases {
		rec := callJSON(c.fn, "/x", c.vals)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Page not found.") {
			t.Errorf("%s: status %d, want 404 and the not-found page (body %.80q)", c.name, rec.Code, rec.Body.String())
		}
	}
}

// #570: supplier and contact pages parse the path id once; a bad id is the 404 page, not a
// "not found" error page. The DB is closed, so a handler that reaches it fails the assertion
// instead of panicking.
func TestSupplierContactPages_BadID_Is404Page(t *testing.T) {
	db, err := sql.Open("nop-driver", "")
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	h := New(db, &arxbase.Config{SessionSecret: "x"}, templatesFS, nil)
	if err := h.loadTemplates(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]string{"id": "abc"}
	cases := []struct {
		name string
		fn   http.HandlerFunc
		vals map[string]string
	}{
		{"SupplierDetail", h.SupplierDetail, bad},
		{"SupplierEdit", h.SupplierEdit, bad},
		{"SupplierUpdate", h.SupplierUpdate, bad},
		{"SupplierParts", h.SupplierParts, bad},
		{"SupplierPOs", h.SupplierPOs, bad},
		{"SupplierPartsOrdered", h.SupplierPartsOrdered, bad},
		{"SupplierAttachments", h.SupplierAttachments, bad},
		{"SupplierAttachmentCreate", h.SupplierAttachmentCreate, bad},
		{"SupplierAttachmentUpdate id", h.SupplierAttachmentUpdate, map[string]string{"id": "abc", "attID": "1"}},
		{"SupplierAttachmentUpdate attID", h.SupplierAttachmentUpdate, map[string]string{"id": "1", "attID": "abc"}},
		{"SupplierSetPrimaryAttachment", h.SupplierSetPrimaryAttachment, bad},
		{"SupplierFolder", h.SupplierFolder, bad},
		{"SupplierFolderSub", h.SupplierFolderSub, bad},
		{"SupplierFolderUpload", h.SupplierFolderUpload, bad},
		{"SupplierFolderUploadSub", h.SupplierFolderUploadSub, bad},
		{"SupplierFile", h.SupplierFile, bad},
		{"ContactDetail", h.ContactDetail, bad},
		{"ContactEdit", h.ContactEdit, bad},
		{"ContactUpdate", h.ContactUpdate, bad},
	}
	for _, c := range cases {
		rec := callJSON(c.fn, "/x", c.vals)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Page not found.") {
			t.Errorf("%s: status %d, want 404 and the not-found page (body %.80q)", c.name, rec.Code, rec.Body.String())
		}
	}
}

// A bad path id on a non-parts JSON endpoint is a 404 {"error":"Not found"}, before any DB access.
func TestNonPartsJSON_BadID_Is404JSON(t *testing.T) {
	h := closedDBHandler()
	bad := map[string]string{"id": "abc"}
	cases := []struct {
		name   string
		fn     http.HandlerFunc
		target string
		vals   map[string]string
	}{
		{"RecordsRows", h.RecordsRows, "/x", bad},
		{"TestReportRows id", h.TestReportRows, "/x", bad},
		{"TestReportRows testID", h.TestReportRows, "/x", map[string]string{"id": "1", "testID": "abc"}},
		{"SupplierPOLineRows", h.SupplierPOLineRows, "/x", bad},
		{"FormDefHistory", h.FormDefHistory, "/x", bad},
		{"NewRecordUnits", h.NewRecordUnits, "/x?bom_pnid=1", bad},
		{"APIRecordPasteResultImage id", h.APIRecordPasteResultImage, "/x", map[string]string{"id": "abc", "tid": "1"}},
		{"APIRecordPasteResultImage tid", h.APIRecordPasteResultImage, "/x", map[string]string{"id": "1", "tid": "abc"}},
		{"APIRecordUploadResultFile id", h.APIRecordUploadResultFile, "/x", map[string]string{"id": "abc", "tid": "1"}},
		{"APIRecordUploadResultFile tid", h.APIRecordUploadResultFile, "/x", map[string]string{"id": "1", "tid": "abc"}},
	}
	for _, c := range cases {
		rec := callJSON(c.fn, c.target, c.vals)
		wantJSONError(t, c.name, rec, http.StatusNotFound)
		if !strings.Contains(rec.Body.String(), `"Not found"`) {
			t.Errorf("%s: body %q, want {\"error\":\"Not found\"}", c.name, rec.Body.String())
		}
	}
}

// NotFound must persist the page's CSRF token before it writes the 404 status, or a fresh session's
// cookie is dropped and the page's forms (e.g. logout) fail CSRF.
func TestNotFound_SavesCSRFCookie(t *testing.T) {
	h := testModeTemplateHandler(t)
	rec := httptest.NewRecorder()
	h.NotFound(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusNotFound || len(rec.Result().Cookies()) == 0 {
		t.Errorf("status %d, %d cookies; want 404 with the session cookie", rec.Code, len(rec.Result().Cookies()))
	}
}

// bom_pnid is a query param, not a path id: a bad one stays a plain 404, before any DB access.
func TestNewRecordUnits_BadPNID_StaysPlain404(t *testing.T) {
	rec := callJSON(closedDBHandler().NewRecordUnits, "/x?bom_pnid=abc", map[string]string{"id": "1"})
	if rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404 (body %q)", rec.Code, rec.Body.String())
	}
}
