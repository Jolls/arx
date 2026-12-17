package main

import (
	"io/fs"
	"os/exec"
	"slices"
	"strings"
	"testing"


	"arx/internal/purchasing"
)

// Vendor page "Parts Ordered" detail tab (#496).

func renderSupplierTabs(t *testing.T) string {
	t.Helper()
	tmpls, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	return renderToString(t, tmpls["layout:suppliers/supplier_pos.html"], "supplier_detail_tabs", map[string]any{
		"ActiveDetailTab": "pos", "NavBackURL": "", "Supplier": purchasing.Supplier{ID: 7, Name: "V"},
	})
}

func wantOrder(t *testing.T, s string, wants ...string) {
	t.Helper()
	at := 0
	for _, w := range wants {
		i := strings.Index(s[at:], w)
		if i < 0 {
			t.Errorf("missing (or out of order) %q in: %s", w, s)
			return
		}
		at += i + len(w)
	}
}

func TestSupplierDetailTabs_ExistingLinks(t *testing.T) {
	out := renderSupplierTabs(t)
	wantOrder(t, out, `href="/supplier/7"`, `href="/supplier/7/parts"`, `href="/supplier/7/pos"`,
		`href="/supplier/7/attachments"`, `href="/supplier/7/folder"`, `href="/supplier/7/edit"`)
	if n := strings.Count(out, " active"); n != 1 {
		t.Errorf("active tabs = %d, want 1", n)
	}
	wantOrder(t, out, `href="/supplier/7/pos"`, `class="detail-tab active"`, "Order History")
}

func TestSupplierDetailTabs_PartsOrdered(t *testing.T) {
	wantOrder(t, renderSupplierTabs(t), "Order History", `href="/supplier/7/parts-ordered"`, "Parts Ordered",
		`href="/supplier/7/attachments"`)
}

// runAppJS evaluates script under node with app.js source available.
func runAppJS(t *testing.T, build func(src string) string) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH")
	}
	b, err := fs.ReadFile(staticFS, "static/shared/app.js")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node)
	cmd.Stdin = strings.NewReader(build(string(b)))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// renderRowsOutput runs renderRows and prints "<tbody>|<pagination info>".
func renderRowsOutput(t *testing.T, dataset, rows, toShow string) string {
	t.Helper()
	return runAppJS(t, func(src string) string {
		return `
const tbody = {innerHTML: 'x'}, info = {textContent: ''};
const document = {querySelector: s => s.includes('tbody') ? tbody : s.includes('pagination-info') ? info : null, querySelectorAll: () => []};
const window = {};
const colOrder = null, ROWS_PER_PAGE = 30;
let currentPage = 1;
const allRows = ` + rows + `;
const activeTable = {dataset: ` + dataset + `, querySelector: () => tbody, querySelectorAll: () => new Array(10)};
const applyTruncationTooltips = () => {};
const escHtml = s => String(s);
` + jsFunc(t, src, "renderRows") + `
renderRows(` + toShow + `);
console.log(tbody.innerHTML + '|' + info.textContent);
`
	})
}

func TestRenderRows_NoRowsWithoutEmptyMessage(t *testing.T) {
	if got := renderRowsOutput(t, `{}`, `[]`, `[]`); got != "|No results" {
		t.Errorf("got %q, want empty tbody and %q", got, "No results")
	}
}

func TestRenderRows_EmptyMessage(t *testing.T) {
	got := renderRowsOutput(t, `{emptyMessage: 'Nothing here.'}`, `[]`, `[]`)
	if !strings.Contains(got, "Nothing here.") || !strings.Contains(got, `colspan="10"`) {
		t.Errorf("empty message not rendered: %q", got)
	}
	// Filtered to nothing (rows exist) must not claim the vendor has no lines.
	if got := renderRowsOutput(t, `{emptyMessage: 'Nothing here.'}`, `[{_html: '<tr></tr>'}]`, `[]`); got != "|No results" {
		t.Errorf("filtered-out: got %q", got)
	}
}

func TestSupplierPartsOrderedRoutes(t *testing.T) {
	_, routes := buildRouter(testHandlerWithDB())
	var all []string
	for _, r := range routes {
		all = append(all, r.pattern)
	}
	for _, want := range []string{"/supplier/{id}/parts-ordered", "/api/supplier/{id}/po-lines/rows"} {
		if !slices.Contains(all, want) {
			t.Errorf("route %s not registered", want)
		}
	}
}

func TestSupplierPartsOrderedTemplate(t *testing.T) {
	tmpls, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	tm := tmpls["layout:suppliers/supplier_parts_ordered.html"]
	if tm == nil {
		t.Errorf("template not parsed")
		return
	}
	out := renderToString(t, tm, "layout", coreLayoutFakeData(map[string]any{"ActiveTab": "suppliers", "Supplier": purchasing.Supplier{ID: 7, Name: "V"}}))
	wantOrder(t, out, `data-rows-url="/api/supplier/7/po-lines/rows"`, "data-empty-message=",
		">PO #", ">Line #", ">Internal PN", ">Vendor PN", ">Description", ">Qty", ">Unit Cost", ">Date Ordered",
		">Date Closed", ">PO Status", `aria-label="Pagination"`)
}

func TestSupplierPOLineRowBuilder(t *testing.T) {
	got := runAppJS(t, func(src string) string {
		end := strings.Index(src, "\nfunction compileGlob(")
		if end < 0 {
			t.Fatal("compileGlob not found")
		}
		return `
const window = {}, document = {addEventListener(){}, querySelector: () => null, querySelectorAll: () => []};
` + src[:end] + `
const c = resolveRowConfig('/api/supplier/7/po-lines/rows');
if (!c) { console.log('NOCONFIG'); } else {
const linked = {po: '1001', status: 'draft', ordered: '', closed: '', line: 2, partId: 5, pn: 'PN-1', vendorPn: 'V-1', desc: 'D', qty: 5, cost: 1.25};
console.log(c.build(linked));
console.log('=====');
console.log(c.build({...linked, partId: null, status: 'cancelled'}));
console.log('=====');
console.log(JSON.stringify(c.cellText(linked)));
}
`
	})
	if got == "NOCONFIG" {
		t.Errorf("no row builder for the po-lines rows URL")
		return
	}
	parts := strings.Split(got, "=====")
	if len(parts) != 3 {
		t.Fatalf("unexpected output: %s", got)
	}
	for _, w := range []string{`href="/po/1001"`, `href="/part/5"`, "5.00", "$1.2500", "Draft", "—"} {
		if !strings.Contains(parts[0], w) {
			t.Errorf("linked row missing %q: %s", w, parts[0])
		}
	}
	if !strings.Contains(parts[1], "PN-1") || !strings.Contains(parts[1], "Cancelled") || strings.Contains(parts[1], `href="/part/`) {
		t.Errorf("non-catalog cancelled row wrong: %s", parts[1])
	}
	if want := `["1001","2","PN-1","V-1","D","5.00","1.2500","","","draft"]`; strings.TrimSpace(parts[2]) != want {
		t.Errorf("cellText = %s, want %s", parts[2], want)
	}
}
