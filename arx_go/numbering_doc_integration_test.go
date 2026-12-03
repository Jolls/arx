//go:build integration

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// numberingHandler is liveHandler plus removal of the part numbering settings.
func numberingHandler(t *testing.T) (*Handler, func()) {
	t.Helper()
	h, done := liveHandler(t)
	clear := func() {
		smokeExec(context.Background(), h, `DELETE FROM app_config WHERE setting_key IN ('part_numbering', 'part_numbering_doc')`)
	}
	clear()
	return h, func() { clear(); done() }
}

func newPartBody(t *testing.T, h *Handler) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.PartsNew(rec, httptest.NewRequest(http.MethodGet, "/parts/new", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("PartsNew status %d", rec.Code)
	}
	return rec.Body.String()
}

func savePartNumbering(h *Handler, vals url.Values) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.SettingsPartNumberingSave(rec, postForm("/settings/part-numbering", vals))
	return rec
}

func TestIntegration_SettingsPartNumberingSave_PersistsConfig(t *testing.T) {
	h, done := numberingHandler(t)
	defer done()
	rec := savePartNumbering(h, url.Values{"separator": {"."}, "segment_index": {"0"}, "width": {"4"},
		"mode": {"next_open_after"}, "floor": {"10"}})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/settings" {
		t.Fatalf("status %d location %q", rec.Code, rec.Header().Get("Location"))
	}
	got := h.loadBaseNumberConfig(context.Background())
	if got.Separator != "." || got.SegmentIndex != 0 || got.Width != 4 || got.Mode != "next_open_after" || got.Floor != 10 {
		t.Errorf("config = %+v", got)
	}
}

func TestIntegration_PartsNew_NoNumberingDoc(t *testing.T) {
	h, done := numberingHandler(t)
	defer done()
	body := newPartBody(t, h)
	expectContains(t, "parts new", body, "next-base-number-hint")
	for _, bad := range []string{"Part numbering document:", `data-popout-url="/popout/part/`} {
		if strings.Contains(body, bad) {
			t.Errorf("unexpected %q", bad)
		}
	}
}

func numberingDocValue(h *Handler) string {
	return h.appConfigGetOr(context.Background(), "part_numbering_doc", "<unset>")
}

func setNumberingDoc(t *testing.T, h *Handler, v string) {
	t.Helper()
	if err := h.appConfigSet(context.Background(), "part_numbering_doc", v); err != nil {
		t.Fatal(err)
	}
}

func numberingForm(pn, sep string) url.Values {
	return url.Values{"separator": {sep}, "segment_index": {"1"}, "width": {"4"}, "mode": {"max_plus_one"},
		"numbering_doc_part_number": {pn}}
}

func TestIntegration_NumberingDoc_SaveAndClear(t *testing.T) {
	h, done := numberingHandler(t)
	defer done()
	for _, c := range []struct{ in, want string }{{" BUY-1001 ", "3002"}, {"BUY-1002", "3003"}, {"", ""}} {
		savePartNumbering(h, numberingForm(c.in, "-"))
		if got := numberingDocValue(h); got != c.want {
			t.Errorf("after %q: stored %q, want %q", c.in, got, c.want)
		}
	}
}

func TestIntegration_NumberingDoc_UnknownRejected(t *testing.T) {
	h, done := numberingHandler(t)
	defer done()
	setNumberingDoc(t, h, "3002")
	rec := savePartNumbering(h, numberingForm("NOPE-999", "."))
	if rec.Code != http.StatusOK {
		t.Errorf("status %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "does not exist") {
		t.Error("no error message")
	}
	if got := numberingDocValue(h); got != "3002" {
		t.Errorf("stored %q", got)
	}
	if got := h.loadBaseNumberConfig(context.Background()).Separator; got == "." {
		t.Error("base number config was saved")
	}
}

// getAsAdmin GETs path through the real router as the seed admin.
func getAsAdmin(t *testing.T, h *Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	router, _ := buildRouter(h)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, requestAs(t, h, http.MethodGet, path, &User{ID: 8001, Username: "admin", IsAdmin: true}))
	return rec
}

func TestIntegration_NumberingDoc_SettingsShowsCurrent(t *testing.T) {
	h, done := numberingHandler(t)
	defer done()
	setNumberingDoc(t, h, "3002")
	expectContains(t, "settings", getAsAdmin(t, h, "/settings").Body.String(),
		`name="numbering_doc_part_number"`, `value="BUY-1001"`)
}

func TestIntegration_NumberingDoc_NewForms(t *testing.T) {
	h, done := numberingHandler(t)
	defer done()
	setNumberingDoc(t, h, "3002")
	dup := httptest.NewRecorder()
	h.PartDuplicate(dup, withID(httptest.NewRequest(http.MethodGet, "/part/3005/duplicate", nil), 3005))
	create := httptest.NewRecorder()
	h.PartsCreate(create, postForm("/parts", url.Values{"part_number": {""}}))
	for name, body := range map[string]string{"new": newPartBody(t, h), "duplicate": dup.Body.String(), "create error": create.Body.String()} {
		for _, want := range []string{`href="/part/3002"`, `data-popout-url="/popout/part/3002/attachments"`, `>BUY-1001</a>`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q", name, want)
			}
		}
	}
}

func TestIntegration_NumberingDoc_PopoutRoute(t *testing.T) {
	h, done := numberingHandler(t)
	defer done()
	rec := getAsAdmin(t, h, "/popout/part/3002/attachments")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	expectContains(t, "popout", body, "Datasheet", "COA", "rev A")
	last := -1
	for _, f := range []string{"m3x8-shcs.pdf", "pmc-m3x8-lot7.pdf", "cx-4471.pdf"} {
		i := strings.Index(body, f)
		if i <= last {
			t.Errorf("%s missing or out of order\n%s", f, body)
		}
		last = i
	}
}

func TestIntegration_NumberingDoc_MissingPartNoLink(t *testing.T) {
	h, done := numberingHandler(t)
	defer done()
	setNumberingDoc(t, h, "999999999")
	if body := newPartBody(t, h); strings.Contains(body, "Part numbering document:") {
		t.Error("link rendered for a part that does not exist")
	}
}

func TestIntegration_NumberingDoc_PopoutTracksAttachments(t *testing.T) {
	h, done := numberingHandler(t)
	defer done()
	ctx := context.Background()
	var id int
	if err := h.queryRowContext(ctx, `INSERT INTO part (part_number) VALUES ($1) RETURNING id`, smokeUniq("ITEST-440")).Scan(&id); err != nil {
		t.Fatal(err)
	}
	defer func() {
		smokeExec(ctx, h, `DELETE FROM part_attachment WHERE part_id = $1`, id)
		smokeExec(ctx, h, `DELETE FROM part WHERE id = $1`, id)
	}()
	body := func() string {
		_, b := popoutBody(t, h.PopoutPartAttachments, strconv.Itoa(id))
		return b
	}
	smokeExec(ctx, h, `INSERT INTO part_attachment (part_id, file_name, category, part_revision) VALUES ($1, 'LOCAL:proc.pdf', 'Datasheet', 'A')`, id)
	expectContains(t, "added", body(), "proc.pdf", "rev A")
	smokeExec(ctx, h, `UPDATE part_attachment SET part_revision = 'B' WHERE part_id = $1`, id)
	expectContains(t, "edited", body(), "rev B")
	smokeExec(ctx, h, `UPDATE part_attachment SET is_active = FALSE WHERE part_id = $1`, id)
	expectContains(t, "deleted", body(), "No attachments.")
}

// A disabled field (the setting failed to load) is not submitted, and must not clear it.
func TestIntegration_NumberingDoc_AbsentFieldKeepsValue(t *testing.T) {
	h, done := numberingHandler(t)
	defer done()
	setNumberingDoc(t, h, "3002")
	form := numberingForm("", "-")
	form.Del("numbering_doc_part_number")
	savePartNumbering(h, form)
	if got := numberingDocValue(h); got != "3002" {
		t.Errorf("stored %q, want 3002", got)
	}
}
