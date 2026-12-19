package main

import (
	"html/template"
	"io/fs"
	"strings"
	"testing"
	"time"

	"arx/internal/inventory"
)

// listPagerPages are the 15 list pages whose rows render client-side through
// shared/list.js renderRows, which finds the pager by class (#517, F2#6).
var listPagerPages = []string{
	"contacts/contacts.html",
	"parts/index.html", "parts/all_builds.html", "parts/all_lots.html", "parts/all_units.html",
	"parts/part_lot_trace.html", "parts/part_records.html", "parts/part_unit_trace.html",
	"pos/pos.html", "pos/rfqs.html",
	"records/index.html", "records/records_index.html", "records/test_report.html",
	"suppliers/suppliers.html", "suppliers/supplier_parts_ordered.html",
}

// renderListPagerPage renders a list page's content block with just enough
// data to execute.
func renderListPagerPage(t *testing.T, page string) string {
	t.Helper()
	tmpls, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := tmpls["layout:"+page]
	if tmpl == nil {
		t.Fatalf("no template for %s", page)
	}
	return renderToString(t, tmpl, "content", coreLayoutFakeData(map[string]any{
		"UserLoc":     time.UTC,
		"Lot":         inventory.LotRow{},
		"Unit":        inventory.UnitRow{},
		"LockedCount": 0,
	}))
}

func TestListPages_PagerHooks(t *testing.T) {
	for _, page := range listPagerPages {
		t.Run(page, func(t *testing.T) {
			out := renderListPagerPage(t, page)
			for _, w := range []string{
				`aria-label="Pagination"`,
				`class="pagination-info text-body-secondary"`,
				`page-link page-nav prev`,
				`page-link page-nav next`,
				`data-page-nav="prev"`,
				`data-page-nav="next"`,
				`Total matching:`,
				`<span class="record-count">0</span>`,
			} {
				if n := strings.Count(out, w); n != 1 {
					t.Errorf("%q appears %d times, want 1", w, n)
				}
			}
			wantOrder(t, out, `pagination-info`, `page-nav prev`, `page-nav next`, `record-count`)
		})
	}
}

// The shared partial renders the pager and footer with data-* bindings, no
// inline onclick and no inline style.
func TestListPager_Partial(t *testing.T) {
	tmpl := template.Must(template.New("").Funcs(coreTemplateFuncs()).ParseFS(templatesFS, "templates/shared/partials.html"))
	if tmpl.Lookup("list_pager") == nil {
		t.Fatal(`partials.html defines no "list_pager"`)
	}
	out := renderToString(t, tmpl, "list_pager", nil)
	for _, w := range []string{
		`data-page-nav="prev"`, `data-page-nav="next"`,
		`page-link page-nav prev`, `page-link page-nav next`,
		`class="pagination-info text-body-secondary"`,
		`<p class="text-body-secondary text-end mt-3">Total matching: <strong><span class="record-count">0</span></strong></p>`,
	} {
		if !strings.Contains(out, w) {
			t.Errorf("list_pager missing %q", w)
		}
	}
	for _, bad := range []string{"onclick=", "style="} {
		if strings.Contains(out, bad) {
			t.Errorf("list_pager contains %q", bad)
		}
	}
}

// No template other than partials.html keeps its own pager copy, and every
// list page calls the partial.
func TestListPager_NoPageKeepsOwnCopy(t *testing.T) {
	err := fs.WalkDir(templatesFS, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || p == "templates/shared/partials.html" {
			return err
		}
		src := readTemplate(t, p)
		for _, w := range []string{"pagination-info", "page-nav", "record-count"} {
			if strings.Contains(src, w) {
				t.Errorf("%s still contains %q", p, w)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range listPagerPages {
		if !strings.Contains(readTemplate(t, "templates/"+page), `{{template "list_pager"}}`) {
			t.Errorf("%s does not call list_pager", page)
		}
	}
}

// list.js binds the pager buttons through one delegated listener.
func TestListJS_PageNavDelegated(t *testing.T) {
	b, err := fs.ReadFile(staticFS, "static/shared/list.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `closest('[data-page-nav]')`) {
		t.Error("list.js has no delegated [data-page-nav] listener")
	}
}
