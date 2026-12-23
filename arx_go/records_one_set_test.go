package main

import (
	"io/fs"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"arx/internal/records"
)

// One template set for record pages (#511).

// recordPageKey is the parsed-template key of a record page.
func recordPageKey(page string) string { return "layout:records/" + page }

// execRecordContent executes a record page's "content" block from the app's parsed
// template set and returns it whitespace-normalized.
func execRecordContent(t *testing.T, page string, data map[string]any) string {
	t.Helper()
	tm := templateHandler(t).tmpls[recordPageKey(page)]
	if tm == nil {
		t.Fatalf("template %s not parsed", recordPageKey(page))
	}
	var buf strings.Builder
	if err := tm.ExecuteTemplate(&buf, "content", data); err != nil {
		t.Fatalf("execute %s: %v", page, err)
	}
	return strings.Join(strings.Fields(buf.String()), " ")
}

// Characterization: record pages carry the records title, favicon and page script.
func TestRecordPages_HeadAndScript(t *testing.T) {
	h := templateHandler(t)
	for page, data := range map[string]map[string]any{
		"index.html":         {"ActiveTab": "records"},
		"records_index.html": {"ActiveTab": "records", "LockedCount": 0, "TypeOptions": []string{"Acceptance"}},
		"test_report.html":   {"ActiveTab": "records"},
	} {
		rec := httptest.NewRecorder()
		h.render(rec, httptest.NewRequest("GET", "/records", nil), "records/"+page, data)
		body := rec.Body.String()
		for _, want := range []string{
			"<title>Arx: Test Records</title>",
			`href="/static/shared/icons/records.svg"`,
			`type="image/svg&#43;xml"`,
			`<script src="/static/records/app.js?v=`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q (status %d)", page, want, rec.Code)
			}
		}
	}
}

// Characterization: the records date helpers' output (set and nil) on the record detail
// and edit pages, so renaming them can't change what renders.
func TestRecordPages_DateHelpers(t *testing.T) {
	d := time.Date(2026, 5, 28, 14, 30, 0, 0, time.UTC)
	show := func(at *time.Time) string {
		data := minimalRecordsShowData(records.ResultRow{
			Step:   &records.TestStep{ID: 1, StepCreatedAt: at, StepUpdatedAt: at},
			Result: &records.TestResult{Result: "1", UpdatedAt: at},
		})
		data["DebugMode"] = true
		data["Record"] = records.Record{ID: 1, SerialNumber: "SN", SubjectPartNumber: "PN-453", RecordDate: at}
		return execRecordContent(t, "records_show.html", data)
	}
	set, unset := show(&d), show(nil)
	for _, c := range []struct{ out, want string }{
		{set, `text-muted"> 2026-05-28 14:30 </td>`},
		{set, `created_at</th> <td>2026-05-28 14:30</td>`},
		{set, `updated_at</th> <td>2026-05-28 14:30</td>`},
		{set, `<td>2026-05-28 2:30 PM</td>`},
		{unset, `col-updated" class="text-nowrap small text-muted"> </td>`},
		{unset, `created_at</th> <td></td>`},
	} {
		if !strings.Contains(c.out, c.want) {
			t.Errorf("records_show: missing %q", c.want)
		}
	}

	edit := func(at *time.Time) string {
		return execRecordContent(t, "record_edit.html", map[string]any{
			"Form":   records.TestForm{PartNumber: "PN-453"},
			"Record": records.Record{ID: 1, RecordDate: at},
		})
	}
	if out := edit(&d); !strings.Contains(out, `name="record_date" value="2026-05-28T14:30"`) {
		t.Error("record_edit: datetime-local value for a set date changed")
	}
	if out := edit(nil); !strings.Contains(out, `name="record_date" value=""`) {
		t.Error("record_edit: value for a nil date changed")
	}
}

// Record pages parse into the core set as layout:records/<page>, with the shared partials
// and the audit log available; the print page is a core print page.
func TestRecordPages_InCoreSet(t *testing.T) {
	tmpls, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	pages, err := fs.Glob(templatesFS, "templates/records/*.html")
	if err != nil || len(pages) == 0 {
		t.Fatalf("no record pages (err %v)", err)
	}
	for _, p := range pages {
		page := path.Base(p)
		if page == "record_print.html" {
			continue
		}
		tm := tmpls["layout:records/"+page]
		if tm == nil {
			t.Errorf("layout:records/%s not parsed", page)
			continue
		}
		for _, name := range []string{"kebab_toggle", "audit_log"} {
			if tm.Lookup(name) == nil {
				t.Errorf("layout:records/%s: %q not available", page, name)
			}
		}
	}
	if tmpls["print:records/record_print.html"] == nil {
		t.Error("print:records/record_print.html not parsed")
	}
	for k := range tmpls {
		if strings.HasPrefix(k, "records:") || strings.HasPrefix(k, "recordsprint:") {
			t.Errorf("leftover separate records key %s", k)
		}
	}
}

// Only record pages get the records title and script. Lots, Units, Builds and Find share
// their main tab but are core pages (#505).
func TestRender_NonRecordsPages_NoRecordsScript(t *testing.T) {
	h := templateHandler(t)
	for page, tab := range map[string]string{
		"shared/not_found.html": "",
		"parts/all_lots.html":   "records",
		"parts/all_units.html":  "records",
		"parts/all_builds.html": "records",
		"parts/find.html":       "records",
	} {
		rec := httptest.NewRecorder()
		h.render(rec, httptest.NewRequest("GET", "/x", nil), page, map[string]any{"ActiveTab": tab})
		body := rec.Body.String()
		if !strings.Contains(body, "</html>") {
			t.Errorf("%s: did not render to the end (status %d)", page, rec.Code)
		}
		if !strings.Contains(body, "<title>Arx Parts Master</title>") || strings.Contains(body, "/static/records/app.js") {
			t.Errorf("%s: got the records title or script", page)
		}
	}
}

// The record print page renders through renderPrint.
func TestRecordPrint_ViaRenderPrint(t *testing.T) {
	rec := httptest.NewRecorder()
	templateHandler(t).renderPrint(rec, "records/record_print.html", minimalRecordsShowData(attachStepRow("x.png")))
	if body := rec.Body.String(); rec.Code != 200 || !strings.Contains(body, "<!DOCTYPE html>") || strings.Contains(body, "/static/records/app.js") {
		t.Errorf("record print via renderPrint: status %d, body %.200q", rec.Code, body)
	}
}

// The separate records renderers and FuncMap are gone.
func TestNoRecordsRenderers(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			for _, old := range []string{"renderRecords(", "renderPrintRecords(", "recordsTemplateFuncs("} {
				if strings.Contains(line, old) {
					t.Errorf("%s:%d: %s; use render/renderPrint and coreTemplateFuncs", f, i+1, old)
				}
			}
		}
	}
}
