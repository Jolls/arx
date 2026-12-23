package main

import (
	"html/template"
	"regexp"
	"strings"
	"testing"

	"arx/internal/parts"
)

// Characterization of the four detail-tab partials (#517, F2#9): every anchor
// they render, in order, with whitespace collapsed. The back-link/tab-link
// helpers must leave this output unchanged.

var (
	anchorRe = regexp.MustCompile(`(?s)<a\b.*?</a>`)
	spaceRe  = regexp.MustCompile(`\s+`)
)

func partialsOnly(t *testing.T) *template.Template {
	t.Helper()
	return template.Must(template.New("").Funcs(coreTemplateFuncs()).ParseFS(templatesFS, "templates/shared/partials.html"))
}

func renderedAnchors(t *testing.T, name string, data any) []string {
	t.Helper()
	out := renderToString(t, partialsOnly(t), name, data)
	var got []string
	for _, a := range anchorRe.FindAllString(out, -1) {
		got = append(got, spaceRe.ReplaceAllString(a, " "))
	}
	return got
}

// tab builds the expected anchor for a detail tab.
func tab(href, label string, active bool, extra string) string {
	class := "detail-tab"
	if extra != "" {
		class += " " + extra
	}
	if active {
		class += " active"
	}
	return `<a href="` + href + `" class="` + class + `">` + label + `</a>`
}

func backLink(href, label, extra string) string {
	return `<a href="` + href + `" class="btn btn-sm btn-secondary` + extra + `"><i class="bi bi-arrow-left"></i> Back to ` + label + `</a>`
}

func assertAnchors(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("got %d anchors, want %d:\n got: %q\nwant: %q", len(got), len(want), got, want)
		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("anchor %d:\n got: %s\nwant: %s", i, got[i], want[i])
		}
	}
}

func TestReportsDetailTabs_Characterization(t *testing.T) {
	tabs := [][2]string{
		{"/reports", "Dashboard"}, {"/reports/spend", "Spend Analysis"}, {"/reports/yield", "Yield Summary"},
		{"/reports/failure-modes", "Failure Modes"}, {"/reports/on-time", "On-Time Delivery"},
		{"/reports/cycle-time", "PO Cycle Time"}, {"/reports/data-quality", "Data Quality Gaps"},
	}
	keys := []string{"dashboard", "spend", "yield", "failure-modes", "on-time", "cycle-time", "data-quality"}
	for ai, active := range keys {
		var want []string
		for i, tb := range tabs {
			want = append(want, tab(tb[0], tb[1], i == ai, ""))
		}
		assertAnchors(t, renderedAnchors(t, "reports_detail_tabs", map[string]any{"ActiveDetailTab": active}), want)
	}
}

func TestSupplierDetailTabs_Characterization(t *testing.T) {
	type st struct{ path, label, key, extra string }
	tabs := []st{
		{"", "Details", "details", ""}, {"/parts", "Linked Parts", "parts", ""}, {"/pos", "Order History", "pos", ""},
		{"/parts-ordered", "Parts Ordered", "parts-ordered", ""}, {"/attachments", "Attachments", "attachments", ""},
		{"/folder", "Folder", "folder", ""}, {"/edit", "Edit", "edit", "detail-tab-edit"},
	}
	for _, c := range []struct {
		navURL, navLabel, wantHref, wantLabel, active string
	}{
		{"", "", "/suppliers", "Vendors List", "edit"},
		{"/po/1", "PO 1", "/po/1", "PO 1", "parts"},
	} {
		want := []string{backLink(c.wantHref, c.wantLabel, " mb-2")}
		for _, tb := range tabs {
			want = append(want, tab("/supplier/7"+tb.path, tb.label, tb.key == c.active, tb.extra))
		}
		assertAnchors(t, renderedAnchors(t, "supplier_detail_tabs", map[string]any{
			"Supplier": map[string]any{"ID": 7}, "ActiveDetailTab": c.active,
			"NavBackURL": c.navURL, "NavBackLabel": c.navLabel,
		}), want)
	}
}

func TestPODetailTabs_Characterization(t *testing.T) {
	tabs := [][3]string{{"", "Details", "details"}, {"/edit", "Edit", "edit"}, {"/print", "Print / PDF", "print"}, {"/folder", "Folder", "folder"}}
	for _, c := range []struct {
		status, navURL, navLabel, wantHref, wantLabel, active string
		buttons                                               []string
	}{
		{"draft", "", "", "/pos", "POs List", "details", []string{
			`<a href="/po/P1/duplicate" class="btn btn-sm btn-secondary">Duplicate PO</a>`,
			`<a href="/po/P1/start-rfq" class="btn btn-sm btn-secondary">Start RFQ</a>`}},
		{"rfq", "/part/3", "Part 3", "/part/3", "Part 3", "print", []string{
			`<a href="/rfq/P1/add-supplier" class="btn btn-sm btn-secondary">Add Supplier Quote</a>`}},
	} {
		want := []string{backLink(c.wantHref, c.wantLabel, " mb-2")}
		for _, tb := range tabs {
			want = append(want, tab("/po/P1"+tb[0], tb[1], tb[2] == c.active, ""))
		}
		want = append(want, c.buttons...)
		assertAnchors(t, renderedAnchors(t, "po_detail_tabs", map[string]any{
			"PO": map[string]any{"Number": "P1", "Status": c.status, "RfqGroupID": nil}, "ActiveDetailTab": c.active,
			"NavBackURL": c.navURL, "NavBackLabel": c.navLabel,
		}), want)
	}
}

func TestPartDetailTabs_Characterization(t *testing.T) {
	all := parts.Part{ID: 7, HasBOM: true, TrackingMode: "lot_serial", Category: "ASM",
		Tabs: parts.CategoryTabs{Orders: true, Pricing: true, MfgParts: true, Suppliers: true, Inventory: true}}
	none := parts.Part{ID: 7, Category: "DOC"}
	p := func(path, label, key, active string) string { return tab("/part/7"+path, label, key == active, "") }
	allWant := func(active string) []string {
		return []string{
			p("/summary", "Summary", "summary", active), p("/details", "Details", "details", active),
			p("/bom", "BOM", "bom", active), p("/build", "Build", "build", active),
			p("/where-used", "Where Used", "where-used", active), p("/orders", "Order History", "orders", active),
			p("/transactions", "Transactions", "transactions", active), p("/lots", "Lots", "lots", active),
			p("/units", "Units", "units", active), p("/attachments", "Attachments", "attachments", active),
			p("/records", "Records", "records", active), p("/pricing", "Pricing", "pricing", active),
			p("/price-history", "Price History", "price-history", active), p("/mfg-parts", "Mfg Parts", "mfg-parts", active),
			p("/suppliers", "Suppliers", "suppliers", active),
		}
	}
	for _, c := range []struct {
		name   string
		part   parts.Part
		active string
		nav    map[string]any
		want   []string
	}{
		{"all tabs, details", all, "details", nil, append(append([]string{backLink("/parts", "Parts List", "")}, allWant("details")...),
			`<a href="/part/7/duplicate" class="detail-tab detail-tab-edit">Duplicate</a>`,
			`<a href="/part/7/edit" class="detail-tab">Edit</a>`)},
		{"all tabs, bom, nav back", all, "bom", map[string]any{"NavBackURL": "/po/1", "NavBackLabel": "PO 1"},
			append(append([]string{backLink("/po/1", "PO 1", "")}, allWant("bom")...),
				`<a href="/part/7/bom/edit" class="detail-tab detail-tab-edit">Edit BOM</a>`)},
		{"no optional tabs", none, "attachments", nil, []string{backLink("/parts", "Parts List", ""),
			p("/summary", "Summary", "summary", "attachments"), p("/details", "Details", "details", "attachments"),
			p("/where-used", "Where Used", "where-used", "attachments"),
			p("/attachments", "Attachments", "attachments", "attachments"), p("/records", "Records", "records", "attachments")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := map[string]any{"Part": c.part, "ActiveDetailTab": c.active, "NavBackURL": "", "NavBackLabel": ""}
			for k, v := range c.nav {
				data[k] = v
			}
			assertAnchors(t, renderedAnchors(t, "part_detail_tabs", data), c.want)
			out := renderToString(t, partialsOnly(t), "part_detail_tabs", data)
			if c.part.HasBOM {
				return
			}
			for _, d := range []string{
				`<span class="detail-tab disabled" title="This part does not have a BOM">BOM</span>`,
				`<span class="detail-tab disabled" title="Add BOM lines before this part can be built">Build</span>`,
				`<span class="detail-tab disabled" title="Order history does not apply to DOC parts">Order History</span>`,
				`<span class="detail-tab disabled" title="Inventory does not apply to DOC parts">Transactions</span>`,
				`<span class="detail-tab disabled" title="Pricing does not apply to DOC parts">Pricing</span>`,
				`<span class="detail-tab disabled" title="Mfg parts do not apply to DOC parts">Mfg Parts</span>`,
				`<span class="detail-tab disabled" title="Suppliers do not apply to DOC parts">Suppliers</span>`,
			} {
				if !strings.Contains(out, d) {
					t.Errorf("missing disabled placeholder %s", d)
				}
			}
		})
	}
}

// definedBody returns the source of a {{define "name"}} block in partials.html,
// up to the next define.
func definedBody(t *testing.T, src, name string) string {
	t.Helper()
	start := strings.Index(src, `{{define "`+name+`"}}`)
	if start < 0 {
		t.Fatalf("partials.html defines no %q", name)
	}
	rest := src[start+1:]
	if end := strings.Index(rest, `{{define "`); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

// The tab partials use the shared helpers instead of hand-writing the
// active-class expression and the back-link block (#517, F2#9).
func TestDetailTabs_UseSharedHelpers(t *testing.T) {
	src := readTemplate(t, "templates/shared/partials.html")
	if !strings.Contains(src, `{{define "detail_back_link"}}`) || !strings.Contains(src, `{{define "detail_tab_link"}}`) {
		t.Error(`partials.html is missing the "detail_back_link"/"detail_tab_link" defines`)
	}
	for _, name := range []string{"reports_detail_tabs", "supplier_detail_tabs", "po_detail_tabs", "part_detail_tabs"} {
		body := definedBody(t, src, name)
		if strings.Contains(body, `class="detail-tab{{`) {
			t.Errorf("%s hand-writes the detail-tab active class", name)
		}
		if strings.Contains(body, "Back to {{.NavBackLabel}}") {
			t.Errorf("%s hand-writes the back link", name)
		}
	}
	if body := definedBody(t, src, "po_detail_tabs"); strings.Contains(body, "style=") {
		t.Error("po_detail_tabs still has an inline style")
	}
}
