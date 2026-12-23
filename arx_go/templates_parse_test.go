package main

import (
	"html/template"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"arx/internal/attachments"
	"arx/internal/contacts"
	"arx/internal/inventory"
	"arx/internal/parts"
	"arx/internal/purchasing"
	"arx/internal/records"
	"arx/internal/reports"
	"github.com/shopspring/decimal"
)

// TestParseTemplates checks parseTemplates succeeds and yields a template for
// every key the render functions look up.
func TestParseTemplates(t *testing.T) {
	m, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"login", "layout:shared/error.html", "layout:shared/not_found.html", "layout:shared/local_dir.html", "popouts"}
	for _, p := range corePrintPages {
		want = append(want, "print:"+p)
	}
	for _, dir := range coreTabDirs {
		pages, _ := fs.Glob(templatesFS, "templates/"+dir+"/*.html")
		for _, page := range pages {
			rel := strings.TrimPrefix(page, "templates/")
			if slices.Contains(corePrintPages, rel) || strings.HasPrefix(path.Base(rel), "_") {
				continue
			}
			want = append(want, "layout:"+rel)
		}
	}
	for _, k := range want {
		if m[k] == nil {
			t.Errorf("missing template key %q", k)
		}
	}
}

// TestCoreTemplatesParse parses every core page template together with the layout
// and partials, catching missing/renamed template definitions (e.g. shared
// partials referenced via {{template ...}}) before they fail at render time.
func TestCoreTemplatesParse(t *testing.T) {
	for _, dir := range coreTabDirs {
		pages, err := fs.Glob(templatesFS, "templates/"+dir+"/*.html")
		if err != nil {
			t.Fatalf("glob: %v", err)
		}
		for _, page := range pages {
			base := strings.TrimPrefix(page, "templates/")
			if strings.HasSuffix(base, "_print.html") || strings.HasPrefix(path.Base(base), "_") {
				continue
			}
			partials, _ := fs.Glob(templatesFS, "templates/"+dir+"/_*.html")
			files := append([]string{"templates/shared/layout.html", "templates/shared/partials.html", page}, partials...)
			if dir == "records" {
				files = append(files, "templates/shared/audit_log.html")
			}
			if _, err := template.New("").Funcs(coreTemplateFuncs()).ParseFS(templatesFS, files...); err != nil {
				t.Errorf("parse %s: %v", base, err)
			}
		}
	}
}

// TestCorePrintTemplatesParse parses standalone print templates the way renderPrint does.
func TestCorePrintTemplatesParse(t *testing.T) {
	for _, dir := range coreTabDirs {
		pages, err := fs.Glob(templatesFS, "templates/"+dir+"/*_print.html")
		if err != nil {
			t.Fatalf("glob: %v", err)
		}
		for _, page := range pages {
			base := strings.TrimPrefix(page, "templates/")
			if _, err := template.New("").Funcs(coreTemplateFuncs()).ParseFS(templatesFS, page); err != nil {
				t.Errorf("parse %s: %v", base, err)
			}
		}
	}
}

// TestSharedStandaloneTemplatesParse parses the templates/shared pages that are
// rendered on their own rather than as a tab under coreTabDirs: login.html via
// renderLogin's standalone ParseFS (no layout, no Funcs), and error.html/
// not_found.html/local_dir.html via render()'s usual layout+partials+
// coreTemplateFuncs call (files.go, render.go, pos.go, suppliers.go). Zero
// parse coverage here means a renamed {{define}} block would break these
// pages silently while TestCoreTemplatesParse stays
// green (#758).
// renderToString executes tmpl (by name) with data and returns the output,
// failing the test on any execution error.
func renderToString(t *testing.T, tmpl *template.Template, name string, data any) string {
	t.Helper()
	var buf strings.Builder
	if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		t.Fatalf("execute %s: %v", name, err)
	}
	return buf.String()
}

// coreLayoutFakeData returns the zero-value keys render() injects
// into every page (AppVersion, CurrentUser, CSRFToken, etc.) on top of extra,
// so layout.html can execute without a live Handler.
func coreLayoutFakeData(extra map[string]any) map[string]any {
	data := map[string]any{
		"AppVersion":       "",
		"SchemaMismatch":   "",
		"CurrentUser":      nil,
		"CSRFToken":        "",
		"CompanyLogo":      "",
		"AccentThemeClass": "",
		"Title":            "",
		"Favicon":          "",
		"FaviconType":      "",
	}
	maps.Copy(data, extra)
	applySectionBar(data) // the nav comes from MainTabs, which render() adds the same way
	return data
}

// TestContactDetailTemplateRenders renders templates/contacts/contact_detail.html
// (a representative core tab page) with fake data and asserts the bound value
// actually appears in the output, catching wrong data binding that parse-only
// checks miss (#825).
func TestContactDetailTemplateRenders(t *testing.T) {
	contact := contacts.Contact{ID: 1, DisplayName: "Acme Test Contact", Email: "acme@example.com", IsActive: true}
	tmpl, err := template.New("").Funcs(coreTemplateFuncs()).ParseFS(templatesFS,
		"templates/shared/layout.html",
		"templates/shared/partials.html",
		"templates/contacts/contact_detail.html",
	)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	data := coreLayoutFakeData(map[string]any{
		"Contact":    contact,
		"ActiveTab":  "suppliers",
		"SectionTab": "contacts",
		"TestMode":   false,
	})
	out := renderToString(t, tmpl, "layout", data)
	if !strings.Contains(out, "Acme Test Contact") {
		t.Errorf("contact_detail.html output missing bound contact name; got:\n%s", out)
	}
	// The nav comes from mainTabs: the Vendors tab is active and reads as the selected
	// section tab, and the section bars are laid out against the number of main tabs.
	for _, want := range []string{`--main-tabs:5`, `data-section="suppliers"`, `class="tab active"`, `>Contacts</a>`} {
		if !strings.Contains(out, want) {
			t.Errorf("layout nav missing %q", want)
		}
	}
}

// TestYieldTemplateRenders renders templates/records/yield.html (a representative
// records page) with fake data and asserts bound values appear in output (#825).
func TestYieldTemplateRenders(t *testing.T) {
	form := records.TestForm{ID: 7, PartNumber: "PN-TEST-YIELD", Description: "Widget"}
	total := records.YieldBucket{Label: "Total", Total: 10, Passed: 8, Failed: 2}
	tmpl, err := template.New("").Funcs(coreTemplateFuncs()).ParseFS(templatesFS,
		"templates/shared/layout.html",
		"templates/shared/partials.html",
		"templates/records/yield.html",
	)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	data := coreLayoutFakeData(map[string]any{
		"Form":      form,
		"Total":     total,
		"Monthly":   nil,
		"Grouped":   false,
		"FromStr":   "",
		"ToStr":     "",
		"ActiveTab": "records",
		"TestMode":  false,
	})
	out := renderToString(t, tmpl, "layout", data)
	if !strings.Contains(out, "PN-TEST-YIELD") {
		t.Errorf("yield.html output missing bound form part number; got:\n%s", out)
	}
	if !strings.Contains(out, `<span class="fs-3 fw-bold text-success">8</span>`) {
		t.Errorf("yield.html output missing bound Passed count in its card; got:\n%s", out)
	}
}

// TestPOPrintTemplateRenders renders templates/pos/po_print.html (the only core-tab
// print template) with fake data and asserts bound values appear in output (#825).
func TestPOPrintTemplateRenders(t *testing.T) {
	po := purchasing.PO{Number: "PO-TEST-100", Status: "open", SupplierName: "Acme Supply"}
	items := []purchasing.POLine{{LineNumber: 1, PartNumberSnapshot: "PN-100", Qty: d(2), UnitCost: d(5.00)}}
	tmpl, err := template.New("").Funcs(coreTemplateFuncs()).ParseFS(templatesFS, "templates/pos/po_print.html")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	data := map[string]any{
		"PO":           po,
		"POItems":      items,
		"LineTotal":    d(10.0),
		"SupplierCode": "",
		"TestMode":     false,
		"POFolderPath": "",
		"IsRFQ":        false,
	}
	out := renderToString(t, tmpl, "po_print.html", data)
	// Decimal money renders through the decimal-aware printf: unit cost to 4 places, extension to 2.
	for _, want := range []string{"$5.0000", "$10.00"} {
		if !strings.Contains(out, want) {
			t.Errorf("po_print.html output missing formatted money %q; got:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "PO-TEST-100") {
		t.Errorf("po_print.html output missing bound PO number; got:\n%s", out)
	}
	if !strings.Contains(out, "PN-100") {
		t.Errorf("po_print.html output missing bound line part number; got:\n%s", out)
	}
}

// TestLoginTemplateRenders renders templates/shared/login.html (a representative
// shared standalone page) with fake data and asserts bound values appear in
// output (#825).
func TestLoginTemplateRenders(t *testing.T) {
	tmpl, err := template.New("").ParseFS(templatesFS, "templates/shared/login.html")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	data := map[string]any{
		"DefaultUsername": "test.user",
		"Bootstrap":       false,
		"CSRFToken":       "tok123",
	}
	out := renderToString(t, tmpl, "login.html", data)
	if !strings.Contains(out, `value="test.user"`) {
		t.Errorf("login.html output missing bound default username; got:\n%s", out)
	}
}

func TestSharedStandaloneTemplatesParse(t *testing.T) {
	if _, err := template.New("").ParseFS(templatesFS, "templates/shared/login.html"); err != nil {
		t.Errorf("parse login.html: %v", err)
	}
	for _, page := range []string{"error.html", "not_found.html", "local_dir.html"} {
		if _, err := template.New("").Funcs(coreTemplateFuncs()).ParseFS(templatesFS,
			"templates/shared/layout.html",
			"templates/shared/partials.html",
			"templates/shared/"+page,
		); err != nil {
			t.Errorf("parse %s: %v", page, err)
		}
	}
}

// renderPartsList renders a parts/<page> list template with data under the shared layout.
func renderPartsList(t *testing.T, page string, data map[string]any) string {
	t.Helper()
	tmpl, err := template.New("").Funcs(coreTemplateFuncs()).ParseFS(templatesFS,
		"templates/shared/layout.html",
		"templates/shared/partials.html",
		"templates/parts/"+page,
	)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	data["UserLoc"] = time.UTC
	data["ActiveTab"] = "parts"
	return renderToString(t, tmpl, "layout", coreLayoutFakeData(data))
}

// The All Lots/Units/Builds pages render their rows client-side from /api/*/rows;
// the row mapping is covered by TestLotListRows_UserZone, TestUnitListRows and
// TestBuildListRows, and the cross-links by TestFilterTable_NewPagesHaveFilterRow.
func TestAllListPagesLinkEachOther(t *testing.T) {
	for page, want := range map[string][]string{
		"all_units.html":  {`href="/lots"`, `href="/builds"`},
		"all_builds.html": {`href="/lots"`, `href="/units"`},
	} {
		out := renderPartsList(t, page, map[string]any{})
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: missing %q", page, w)
			}
		}
	}
}

// TestPopoutPartWhereUsedThumb checks the "Used in" popout (#385) carries the part's
// thumbnail when it has one and omits the <img> otherwise.
func TestPopoutPartWhereUsedThumb(t *testing.T) {
	m, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	used := []parts.WhereUsed{{ParentPartID: 7, PartNumber: "ASM-1", Qty: decimal.NewFromInt(2)}}
	cases := []struct {
		name    string
		data    map[string]any
		wantImg bool
		want    string
	}{
		{"with thumb", map[string]any{"Thumb": "/local/t.png", "Used": used}, true, `href="/part/7"`},
		{"no thumb", map[string]any{"Thumb": "", "Used": used}, false, `href="/part/7"`},
		{"empty", map[string]any{"Thumb": "", "Used": []parts.WhereUsed(nil)}, false, "Not used in any assemblies."},
	}
	for _, c := range cases {
		var sb strings.Builder
		if err := m["popouts"].ExecuteTemplate(&sb, "popout_part_where_used", c.data); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		out := sb.String()
		if got := strings.Contains(out, `<img class="popout-thumb" src="/local/t.png"`); got != c.wantImg {
			t.Errorf("%s: img present = %v, want %v\n%s", c.name, got, c.wantImg, out)
		}
		if !strings.Contains(out, c.want) {
			t.Errorf("%s: missing %q\n%s", c.name, c.want, out)
		}
	}
}

// TestPopoutFragmentsExecute checks the stock/PO/supplier/contact popouts (#386) render their key output.
func TestPopoutFragmentsExecute(t *testing.T) {
	m, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	exp := time.Date(2026, 5, 21, 0, 0, 0, 0, time.UTC)
	price := decimal.RequireFromString("0.03")
	pid := 3002
	co := 1002
	cases := []struct {
		name, tmpl string
		data       map[string]any
		want       []string
		notWant    []string
	}{
		{"below min", "popout_part_below_min", map[string]any{"OnOrder": decimal.NewFromInt(30), "More": true,
			"Lines": []parts.OpenPOLine{{PONumber: "5003", SupplierName: "Acme", Remaining: decimal.NewFromInt(30), Expected: &exp}}},
			[]string{`href="/po/5003"`, "30 remaining", "2026-05-21", "and more"}, nil},
		{"below min empty", "popout_part_below_min", map[string]any{"OnOrder": decimal.Zero, "Lines": []parts.OpenPOLine(nil)},
			[]string{"Nothing on order."}, nil},
		{"stock", "popout_part_stock", map[string]any{"PartID": 3007, "Total": decimal.NewFromInt(16), "Unlotted": decimal.NewFromInt(-4),
			"Lots": []inventory.LotStock{{ID: 8301, LotNumber: "L-1", Qty: decimal.NewFromInt(20)}}},
			[]string{`href="/part/3007/lots/8301"`, "Not assigned to a lot"}, nil},
		{"stock no unlotted", "popout_part_stock", map[string]any{"PartID": 3007, "Total": decimal.NewFromInt(20), "Unlotted": decimal.Zero,
			"Lots": []inventory.LotStock{{ID: 8301, LotNumber: "L-1", Qty: decimal.NewFromInt(20)}}},
			[]string{"L-1"}, []string{"Not assigned to a lot"}},
		{"stock empty", "popout_part_stock", map[string]any{"PartID": 1, "Total": decimal.Zero, "Unlotted": decimal.Zero, "Lots": []inventory.LotStock(nil)},
			[]string{"No stock recorded."}, nil},
		{"bom component", "popout_part_bom_component", map[string]any{"Thumb": "", "Used": []parts.WhereUsed{{ParentPartID: 7, PartNumber: "ASM-1", Qty: decimal.NewFromInt(2)}},
			"Stock": decimal.NewFromInt(5), "Supplier": "Precision", "Price": &price},
			[]string{"Used in", "On hand: 5", "Precision", "$0.0300"}, nil},
		{"bom component no supplier", "popout_part_bom_component", map[string]any{"Thumb": "", "Used": []parts.WhereUsed(nil),
			"Stock": decimal.Zero, "Supplier": "", "Price": (*decimal.Decimal)(nil)},
			[]string{"No preferred supplier"}, nil},
		{"supplier", "popout_supplier", map[string]any{"ID": 1002, "Name": "Precision", "ContactName": "Bob Lee", "ContactPhone": "555-0201",
			"ContactEmail": "bob@x.test", "OpenCount": 1, "OpenValue": decimal.RequireFromString("72.8"), "LastOrdered": &exp},
			[]string{`href="/supplier/1002"`, "mailto:bob@x.test", "Open POs: 1", "72.80", "2026-05-21"}, nil},
		{"supplier no contact", "popout_supplier", map[string]any{"ID": 1, "Name": "X", "ContactName": "", "ContactPhone": "", "ContactEmail": "",
			"OpenCount": 0, "OpenValue": decimal.Zero, "LastOrdered": (*time.Time)(nil)},
			[]string{"No primary contact", "Last order: none"}, nil},
		{"po", "popout_po", map[string]any{"Number": "5002", "Label": "Open", "Total": decimal.RequireFromString("72.8"), "ReceivedLines": 1, "TotalLines": 2, "More": true,
			"Lines": []purchasing.POLine{{LineNumber: 1, PartNumberSnapshot: "RAW-1", PartID: &pid, Qty: decimal.NewFromInt(20)}}},
			[]string{"PO 5002", "Open", "72.80", "1 of 2 lines received", `href="/part/3002"`, "and more"}, nil},
		{"contact", "popout_contact", map[string]any{"ID": 2003, "DisplayName": "Bob Lee", "Employer": "Precision", "CompanyID": &co,
			"Phone": "555-0201", "Email": "bob@x.test", "OpenPOs": []contacts.PO{{Number: "5002", Role: "Supplier", Counterparty: "Precision"}}},
			[]string{`href="/supplier/1002"`, "mailto:bob@x.test", `href="/po/5002"`}, nil},
		{"contact no pos", "popout_contact", map[string]any{"ID": 1, "DisplayName": "A", "Employer": "", "CompanyID": (*int)(nil),
			"Phone": "", "Email": "", "OpenPOs": []contacts.PO(nil)},
			[]string{"No open POs."}, nil},
	}
	for _, c := range cases {
		var sb strings.Builder
		if err := m["popouts"].ExecuteTemplate(&sb, c.tmpl, c.data); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		out := sb.String()
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: missing %q\n%s", c.name, w, out)
			}
		}
		for _, w := range c.notWant {
			if strings.Contains(out, w) {
				t.Errorf("%s: unexpected %q", c.name, w)
			}
		}
	}
}

// executeKeyed executes the named template (a layout:<page> key, or a page's card fragment) with
// data and returns the output, failing on any execution error, so a renamed or aliased row field
// fails here rather than at render time (#518).
func executeKeyed(t *testing.T, key, name string, data any) string {
	t.Helper()
	m, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	tm := m[key]
	if tm == nil {
		t.Fatalf("template %s not parsed", key)
	}
	return renderToString(t, tm, name, data)
}

func requireContains(t *testing.T, label, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("%s: missing %q\n%s", label, w, out)
		}
	}
}

// TestReportsDashboardCardsRender executes every lazy-loaded dashboard card (#435) with the row
// types the handlers pass (reports/inventory rows, and the handler-side view items), so a field
// rename in any of them fails here.
func TestReportsDashboardCardsRender(t *testing.T) {
	lot, day := 8306, time.Date(2026, 5, 25, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name, key string
		items     any
		want      []string
	}{
		{"dashboard_card_top_failures", "TopFailureModes",
			[]reports.FailureMode{{FormID: 6001, PartNumberID: 3, PartNumber: "FORM-1001", Parameter: "Current Draw", FailureCount: 3}},
			[]string{`href="/forms/6001/failure-modes"`, "FORM-1001", "Current Draw", ">3<"}},
		{"dashboard_card_lowest_yield", "LowestYieldForms",
			[]reports.FormYield{{FormID: 6001, PartNumber: "FORM-1001", Total: 14, Passed: 10}},
			[]string{`href="/forms/6001/yield"`, "FORM-1001", "71.4%"}},
		{"dashboard_card_stale_wip", "StaleWIPRecords",
			[]dashboardStaleWIPItem{{RecordID: 7001, FormID: 6001, PartNumber: "FORM-1001", AgeDays: 20}},
			[]string{`href="/records/7001"`, "FORM-1001", "20d"}},
		{"dashboard_card_due_overdue", "DueItems",
			[]dashboardDueItem{{UnitID: 8501, PartID: 3005, Serial: "SN-1", PartNumber: "ASM-1", FormPartNumber: "FORM-1", Due: day, Status: "overdue", Days: 4}},
			[]string{`href="/part/3005/units/8501"`, "ASM-1 SN-1", "2026-05-25", "4d overdue"}},
		{"dashboard_card_pending_approval", "PendingApprovalPOs",
			[]dashboardPendingApprovalItem{{Number: "5009", AgeDays: 7}},
			[]string{`href="/po/5009"`, "PO 5009", "7d"}},
		{"dashboard_card_below_reorder", "BelowReorderParts",
			[]reports.BelowReorder{{PartID: 3007, PartNumber: "RAW-7", StockOnHand: decimal.NewFromInt(16), ReorderMin: decimal.NewFromInt(25)}},
			[]string{`href="/part/3007"`, "RAW-7", ">16<", ">25<"}},
		{"dashboard_card_recent_lots", "RecentLots",
			[]dashboardRecentLotItem{{ID: 8306, PartID: 3013, LotNumber: "L-6", PartNumber: "ASM-3", Created: "2026-05-24"}},
			[]string{`href="/part/3013/lots/8306"`, "L-6", "ASM-3", "2026-05-24"}},
		{"dashboard_card_recent_builds", "RecentBuilds",
			[]inventory.BuildListRow{
				{ID: 8203, PartID: 3013, PartNumber: "ASM-3", Qty: decimal.NewFromInt(2), BuildDate: day, OutputLotID: &lot, LotNumber: "L-6"},
				{ID: 8201, PartID: 3005, PartNumber: "ASM-1", Qty: decimal.NewFromInt(1), BuildDate: day},
			},
			[]string{`href="/part/3013/lots/8306"`, `data-popout-url="/popout/build/8203"`, "Build #8203", `href="/part/3005/build"`, "2026-05-25"}},
		{"dashboard_card_recent_activity", "RecentActivity",
			[]dashboardActivityItem{{Label: "PO 5002", URL: "/po/5002", Detail: "→ open", When: "2026-05-25"}},
			[]string{`href="/po/5002"`, "PO 5002", "→ open", "2026-05-25"}},
	}
	for _, c := range cases {
		out := executeKeyed(t, "layout:reports/dashboard.html", c.name, map[string]any{c.key: c.items})
		requireContains(t, c.name, out, c.want...)
		// The empty card (no database / no rows) must execute too.
		executeKeyed(t, "layout:reports/dashboard.html", c.name, map[string]any{})
	}
	requireContains(t, "card error", executeKeyed(t, "layout:reports/dashboard.html", "dashboard_card_error", map[string]any{"Error": "boom"}), "Failed to load")
}

// TestReportsPagesRender executes the report pages that take reports-domain rows: the three
// date-range pages (spend, on-time, cycle time), the data-quality gaps and the two form pickers.
func TestReportsPagesRender(t *testing.T) {
	rng := reportDateRange{Preset: "custom", FromStr: "2026-05-01", ToStr: "2026-05-31"}
	dq := func(pn string) []reports.DataQualityPart {
		return []reports.DataQualityPart{{PartNumber: pn, Description: pn + " desc", Category: "BUY"}}
	}
	forms := []reports.FormOption{{ID: 6001, PartNumber: "FORM-1001", Description: "Burn-in"}}
	cases := []struct {
		page string
		data map[string]any
		want []string
	}{
		{"spend.html", map[string]any{"ActiveDetailTab": "spend", "Range": rng, "DateRangeAction": "/reports/spend",
			"BySupplier": []reports.SupplierSpend{{SupplierName: "Acme Supply", TotalSpend: decimal.RequireFromString("72.8")}},
			"ByPart":     []reports.PartSpend{{PartNumber: "RAW-1001", Description: "Raw stock", TotalSpend: decimal.RequireFromString("25")}}},
			[]string{"Acme Supply", "72.80", "RAW-1001", "Raw stock", "25.00", "export-suppliers.csv?range=custom&amp;from=2026-05-01&amp;to=2026-05-31"}},
		{"on_time.html", map[string]any{"ActiveDetailTab": "on-time", "Range": rng, "DateRangeAction": "/reports/on-time",
			"Rows": []reports.OnTimeSupplier{{SupplierName: "Acme Supply", TotalLines: 4, OnTimeLines: 3, OnTimePct: 75, AvgDaysLate: 1.5}}},
			[]string{"Acme Supply", ">4<", ">3<", "75.0%", "text-danger"}},
		{"cycle_time.html", map[string]any{"ActiveDetailTab": "cycle-time", "Range": rng, "DateRangeAction": "/reports/cycle-time",
			"Rows": []reports.CycleStage{{Stage: "draft", PoCount: 2, AvgDays: 3}}},
			[]string{"draft", `<td class="text-end">2</td>`, "3.0"}},
		{"data_quality.html", map[string]any{"ActiveDetailTab": "data-quality",
			"NoAttachments": dq("NOATT-1"), "MissingDefaultSupplier": dq("NOSUP-1"), "StaleRollup": dq("STALE-1")},
			[]string{"NOATT-1 desc", "NOSUP-1", "STALE-1 desc", "BUY"}},
		{"yield_picker.html", map[string]any{"ActiveDetailTab": "yield", "Forms": forms},
			[]string{`href="/forms/6001/yield"`, "FORM-1001", "Burn-in"}},
		{"failure_modes_picker.html", map[string]any{"ActiveDetailTab": "failure-modes", "Forms": forms},
			[]string{`href="/forms/6001/failure-modes"`, "FORM-1001", "Burn-in"}},
	}
	for _, c := range cases {
		data := map[string]any{"ActiveTab": "reports", "TestMode": false}
		maps.Copy(data, c.data)
		requireContains(t, c.page, executeKeyed(t, "layout:reports/"+c.page, "layout", coreLayoutFakeData(data)), c.want...)
		// Each page also renders with no rows (and, for the range pages, with no database).
		empty := map[string]any{"ActiveTab": "reports", "ActiveDetailTab": c.data["ActiveDetailTab"], "Range": rng, "DateRangeAction": c.data["DateRangeAction"]}
		executeKeyed(t, "layout:reports/"+c.page, "layout", coreLayoutFakeData(empty))
	}
}

// TestInventoryRowTemplatesRender executes the pages that range over inventory row types
// directly (the lots list, lot and unit traces and edit forms, the part dashboard's Lots and
// Units cards), with the defined-type UnitRow's template methods and the alias LotRow.
func TestInventoryRowTemplatesRender(t *testing.T) {
	created := time.Date(2026, 5, 24, 12, 0, 0, 0, time.UTC)
	lotID, buildID := 8306, 8203
	lot := inventory.LotRow{ID: 8306, LotNumber: "L-6", VendorLot: "V-6", PartID: 3013, PartNumber: "ASM-3", PartDescription: "Assembly",
		LotDescription: "Build #8203", Notes: "first note", CreatedAt: created, IsActive: true, PoNumber: "5002", TotalCount: 1}
	unit := inventory.UnitRow{ID: 8501, SerialNumber: "SN-1", PartID: 3013, PartNumber: "ASM-3", PartDescription: "Assembly",
		LotID: &lotID, LotNumber: "L-6", BuildID: &buildID, IsActive: true, CreatedAt: created, Source: "manual"}
	trace := []inventory.TraceNode{
		{NodeType: "lot", ID: 8302, Number: "L-2", VendorLot: "V-2", Notes: "n", PartID: 3012, PartNumber: "RAW-2", PartDescription: "Raw", IsVendorLot: true, Qty: decimal.NewFromInt(4), Depth: 0},
		{NodeType: "unit", ID: 8503, Number: "SN-5", PartID: 3005, PartNumber: "ASM-5", Qty: decimal.NewFromInt(1), Depth: 1},
	}
	part := parts.Part{ID: 3013, PartNumber: "ASM-3", Description: "Assembly"}
	base := func(extra map[string]any) map[string]any {
		data := map[string]any{"ActiveTab": "parts", "ActiveDetailTab": "lots", "UserLoc": time.UTC, "Part": part,
			"TypeOptions": []string{"Acceptance"}, "TestMode": false}
		maps.Copy(data, extra)
		return coreLayoutFakeData(data)
	}
	cases := []struct {
		page string
		data map[string]any
		want []string
	}{
		{"part_lots.html", map[string]any{"Lots": []inventory.LotRow{lot}, "HasSources": map[int]bool{8306: true}},
			[]string{`href="/part/3013/lots/8306"`, "L-6", "V-6", "Build #8203", "first note", "2026-05-24", "Active", `data-lot-id="8306"`}},
		{"part_lot_trace.html", map[string]any{"Lot": lot, "Ancestors": trace, "Descendants": trace, "Units": []inventory.UnitRow{unit}},
			[]string{"Lot L-6", `href="/po/5002"`, "V-6", "ASM-3", "Assembly", `href="/part/3012/lots/8302"`, `href="/part/3005/units/8503"`, "SN-1", "Active"}},
		{"part_lot_edit.html", map[string]any{"Lot": lot},
			[]string{"L-6", "Build #8203", "V-6", "first note"}},
		{"part_units.html", map[string]any{"ActiveDetailTab": "units", "Units": []inventory.UnitRow{unit}},
			[]string{`href="/part/3013/units/8501"`, "SN-1", "L-6", "manual"}},
		{"part_unit_trace.html", map[string]any{"ActiveDetailTab": "units", "Unit": unit, "Ancestors": trace, "Descendants": trace},
			[]string{"SN-1", `href="/part/3013/lots/8306"`, "L-6", "2026-05-24", `href="/part/3012/lots/8302"`, "ASM-5"}},
		{"part_unit_form.html", map[string]any{"ActiveDetailTab": "units", "Unit": unit},
			[]string{"SN-1"}},
		{"part_unit_form.html", map[string]any{"ActiveDetailTab": "units", "IsNew": true, "Unit": inventory.UnitRow{},
			"Lots": []inventory.LotOption{{ID: 8306, Label: "L-6"}}, "Builds": []inventory.BuildOption{{ID: 8203, Label: "Build #8203"}}},
			[]string{"L-6", "Build #8203"}},
	}
	for _, c := range cases {
		requireContains(t, c.page, executeKeyed(t, "layout:parts/"+c.page, "layout", base(c.data)), c.want...)
	}

	// part_detail's Lots and Units cards range over RecentLots/RecentUnits.
	detailPart := part
	detailPart.TrackingMode = "lot_serial"
	out := executeKeyed(t, "layout:parts/part_detail.html", "layout", base(map[string]any{
		"ActiveDetailTab": "details", "Part": detailPart, "LotCount": 1, "UnitCount": 1,
		"RecentLots": []inventory.LotRow{lot}, "RecentUnits": []inventory.UnitRow{unit},
	}))
	requireContains(t, "part_detail.html", out, `href="/part/3013/lots/8306"`, "L-6", `href="/part/3013/units/8501"`, "SN-1", "2026-05-24")
}

// TestPurchasingPagesRender executes the PO, supplier and contact pages with the purchasing and
// contacts row types the handlers pass (aliases of the sqlc rows, #521), so a renamed row field
// fails here rather than at render time.
func TestPurchasingPagesRender(t *testing.T) {
	day := time.Date(2026, 5, 25, 0, 0, 0, 0, time.UTC)
	group, partID, attID, contactID, companyID := 5001, 3005, 9101, 4001, 1001
	po := purchasing.PO{ID: 5002, Number: "5002", Status: "sent", ApprovalStatus: "approved", IsActive: true,
		Orderer: "Pat", DateOrdered: &day, SupplierID: 1001, SupplierName: "Acme Supply", SupplierContact: "Sam Seller",
		SupplierPhoneNumber: "555-0100", ReceiverName: "Our Dock", ReceiverPhone: "555-0199", RfqGroupID: &group}
	rfq := po
	rfq.Status = "rfq"
	lines := []purchasing.POLine{
		{ID: 7101, LineNumber: 1, PartNumberSnapshot: "RAW-1", Description: "Raw stock", Qty: d(4), UnitCost: d(2.5),
			VendorPartNumber: "VPN-1", PartID: &partID, TrackingMode: "lot", AttID: &attID, AttFileName: "https://example.com/d.pdf", AttCategory: "Drawing"},
		{ID: 7102, LineNumber: 2, PartNumberSnapshot: "RAW-2", Qty: d(1), UnitCost: d(3), VendorPartNumber: "VPN-2", TrackingMode: "none"},
	}
	contact := contacts.Contact{ID: contactID, CompanyID: &companyID, DisplayName: "Sam Seller", Email: "sam@example.com",
		Phone1: "555-0100", City: "Kent", IsActive: true, SupplierName: "Acme Supply"}
	supplier := purchasing.Supplier{ID: 1001, Name: "Acme Supply", SupplierCode: "ACME", IsActive: true, IsSupplier: true,
		DefaultContact: &contactID, SupplierPartCount: 3, PoCount: 7, BulkOrderDelimiter: "tab", BulkOrderPnSource: "vendor",
		ContactName: "Sam Seller", ContactPhone: "555-0100", ContactEmail: "sam@example.com", ContactCity: "Kent"}
	other := contacts.Contact{ID: 4002, DisplayName: "Ola Other", Phone1: "555-0111", Email: "ola@example.com"}
	two := 2
	att := attachments.CompanyAttachment{ID: 9201, SupplierID: 1001, FilePath: "https://example.com/quote.pdf",
		Notes: "Quote", SortOrder: &two}
	cases := []struct {
		key  string
		data map[string]any
		want []string
	}{
		{"layout:pos/po_detail.html", map[string]any{"ActiveTab": "pos", "SectionTab": "rfqs", "ActiveDetailTab": "details",
			"PO": po, "POItems": lines, "LineTotal": d(13), "BulkOrderPNSource": "vendor", "BulkOrderDelimiter": "tab"},
			[]string{`href="/supplier/1001"`, `data-bulk-pn="VPN-1"`, `href="https://example.com/d.pdf"`,
				`name="vlot[7101]"`, `data-bulk-pn="VPN-2"`}},
		{"layout:pos/po_detail.html", map[string]any{"ActiveTab": "pos", "SectionTab": "rfqs", "ActiveDetailTab": "details",
			"PO": rfq, "POItems": lines},
			[]string{`href="/rfq/5001/compare"`}},
		{"layout:pos/po_edit.html", map[string]any{"ActiveTab": "pos", "SectionTab": "pos", "ActiveDetailTab": "edit",
			"PO": po, "POItems": lines, "SupplierContacts": []contacts.Contact{contact}, "ReceiverContacts": []contacts.Contact{other}},
			[]string{`name="supplier_id"`, `value="1001"`, `data-phone="555-0100"`, `data-phone="555-0111"`,
				`name="pol[7101][VendorPN]" value="VPN-1"`}},
		{"layout:pos/po_edit.html", map[string]any{"ActiveTab": "pos", "SectionTab": "pos", "IsNew": true, "IsDuplicate": true,
			"PO": purchasing.PO{Status: "draft"}, "DuplicateItems": lines},
			[]string{`name="new_pol[dup0][VendorPN]" value="VPN-1"`}},
		{"layout:pos/po_note.html", map[string]any{"ActiveTab": "pos", "SectionTab": "pos", "ActiveDetailTab": "note", "PO": po},
			[]string{"5002"}},
		{"layout:suppliers/supplier_detail.html", map[string]any{"ActiveTab": "suppliers", "ActiveDetailTab": "details",
			"Supplier":      supplier,
			"RecentPOs":     []purchasing.SupplierPO{{Number: "5002", Status: "sent", DateOrdered: &day, Total: d(13)}},
			"TopParts":      []purchasing.SupplierPartSummary{{PartID: 3005, PartNumber: "RAW-1", Description: "Raw stock"}},
			"OtherContacts": []contacts.Contact{other}},
			[]string{"Sam Seller", "555-0100", "sam@example.com", "Kent", ">7<", ">3<", `href="/po/5002"`, "13.00",
				`href="/part/3005"`, "Ola Other", "555-0111"}},
		{"layout:suppliers/supplier_edit.html", map[string]any{"ActiveTab": "suppliers", "ActiveDetailTab": "edit",
			"Supplier": supplier, "Contacts": []contacts.Contact{contact}},
			[]string{"ACME", `data-phone="555-0100"`, `data-city="Kent"`, `value="vendor"   selected`}},
		{"layout:suppliers/supplier_detail.html", map[string]any{"ActiveTab": "suppliers", "ActiveDetailTab": "details",
			"Supplier": supplier, "PrimaryAtt": &att},
			[]string{`href="https://example.com/quote.pdf"`}},
		{"layout:suppliers/supplier_attachments.html", map[string]any{"ActiveTab": "suppliers", "ActiveDetailTab": "attachments",
			"Supplier": supplier, "Attachments": []attachments.CompanyAttachment{att}, "EditingAtt": &att, "NextOrderID": 3},
			[]string{`name="attachment_id" value="9201"`, `href="/supplier/1001/attachments?edit=9201#edit-form"`,
				`action="/supplier/1001/attachments/9201/delete"`, `action="/supplier/1001/attachments/9201" enctype`}},
		{"layout:suppliers/supplier_parts.html", map[string]any{"ActiveTab": "suppliers", "ActiveDetailTab": "parts",
			"Supplier": supplier, "Links": []supplierPartLink{
				{LinkedPart: purchasing.LinkedPart{ID: 1, PartID: 3005, SupplierPn: "SPN-1", PartNumber: "RAW-1", UnitAbbr: "box", UnitIsExplicit: true}, POLinks: []string{"5002"}},
				{LinkedPart: purchasing.LinkedPart{ID: 2, PartID: 3006, PartNumber: "RAW-2", UnitAbbr: "ea"}},
			}},
			[]string{"SPN-1", "box", `title="Base unit (inherited from part)">ea<`, `href="/po/5002"`}},
		{"layout:contacts/contact_detail.html", map[string]any{"ActiveTab": "suppliers", "SectionTab": "contacts",
			"Contact": contact, "POs": []contacts.PO{{Number: "5002", Role: "Supplier", Counterparty: "Acme Supply", Status: "sent", DateOrdered: &day, Total: d(13)}}},
			[]string{"Sam Seller", `href="/po/5002"`, "Acme Supply", "13.00"}},
		{"layout:parts/part_orders.html", map[string]any{"ActiveTab": "parts", "ActiveDetailTab": "orders",
			"Part": parts.Part{ID: 3005, PartNumber: "RAW-1"}, "TypeOptions": []string{},
			"OrderItems": []parts.PartOrder{{PONumber: "5002", SupplierName: "Acme Supply", SupplierID: 1001, Status: "sent", Qty: d(4), UnitCost: d(2.5), VendorPN: "VPN-1"}}},
			[]string{`href="/po/5002"`, `href="/supplier/1001"`, "VPN-1"}},
	}
	for _, c := range cases {
		data := map[string]any{"TestMode": false, "UserLoc": time.UTC}
		maps.Copy(data, c.data)
		requireContains(t, c.key, executeKeyed(t, c.key, "layout", coreLayoutFakeData(data)), c.want...)
	}
}

// TestPartPagesRender executes the part pages with the internal/parts types the handlers pass
// (#523): the Part type and its template methods (Show*, IsLotTracked, *UserFields*), the
// embedded CategoryTabs, BOMItem, WhereUsed, PartPrice and Attachment, so a renamed field or a
// moved method fails here rather than at render time.
func TestPartPagesRender(t *testing.T) {
	day := time.Date(2026, 5, 25, 0, 0, 0, 0, time.UTC)
	sup, attID := 1001, 9101
	cats := parts.DefaultCategories()
	p := parts.Part{ID: 3005, PartNumber: "ASM-1001", Revision: "B", Description: "Drone", Category: "ASM", HasBOM: true,
		ReleaseStatus: "A", IsActive: true, TrackingMode: "lot_serial", UserFields: [10]string{"UF-ONE"}, ModifiedDate: &day,
		StockOnHand: d(3), Tabs: parts.TabsForCategory(cats, "ASM"),
		PrimaryAtt: &parts.Attachment{ID: attID, FileName: "https://example.com/d.pdf", Category: "Drawing"}}
	price := parts.PartPrice{ID: 7, SupplierID: sup, SupplierName: "Acme Supply", PriceEA: dp(2.5), PackSize: dp(10), IsActive: true, EffectiveDate: &day}
	cases := []struct {
		page string
		data map[string]any
		want []string
	}{
		{"part_detail.html", map[string]any{"ActiveDetailTab": "summary", "PrimaryAtt": p.PrimaryAtt,
			"TopAtts": []parts.Attachment{{ID: 9102, FileName: "https://example.com/spec.pdf", Category: "Spec"}}},
			[]string{"ASM-1001", `href="/part/3005/bom"`, `href="/part/3005/lots"`, `href="/part/3005/units"`, `href="/part/3005/pricing"`, "User 1:", "UF-ONE", "https://example.com/spec.pdf"}},
		{"part_details.html", map[string]any{"ActiveDetailTab": "details"},
			[]string{"Drone", "UF-ONE"}},
		{"part_edit.html", map[string]any{"ActiveDetailTab": "edit", "Categories": cats},
			[]string{`value="ASM-1001"`, `name="user_field_1"`, `value="UF-ONE"`, "Assembly"}},
		{"part_bom.html", map[string]any{"ActiveDetailTab": "bom", "BOMTotal": d(7.5), "BOMItems": []parts.BOMItem{
			{ID: 1, LineNumber: 1, Qty: d(3), ComponentPartID: 3007, PartNumber: "RAW-7", Description: "Raw", LineUnitCost: d(2.5), LineExtCost: d(7.5), CostSource: "price"}}},
			[]string{`href="/part/3007"`, "RAW-7", "7.50"}},
		{"part_where_used.html", map[string]any{"ActiveDetailTab": "where-used", "WhereUsedItems": []parts.WhereUsed{
			{LineNumber: 1, Qty: d(2), ParentPartID: 3013, PartNumber: "ASM-3", Description: "Top", Category: "ASM"}}},
			[]string{`href="/part/3013"`, "ASM-3", "Top"}},
		{"part_pricing.html", map[string]any{"ActiveDetailTab": "pricing", "PriceGroups": []SupplierPriceGroup{
			{SupplierID: sup, SupplierName: "Acme Supply", IsPreferred: true, Rows: []parts.PartPrice{price}}}},
			[]string{`href="/supplier/1001"`, "Acme Supply"}},
		{"part_pricing_form.html", map[string]any{"ActiveDetailTab": "pricing", "Price": price},
			[]string{`/part/3005/pricing/7`, `value="1001"`, "Acme Supply"}},
		{"part_pricing_form.html", map[string]any{"ActiveDetailTab": "pricing", "IsNew": true, "Price": parts.PartPrice{}},
			[]string{`action="/part/3005/pricing"`}},
		{"part_attachments.html", map[string]any{"ActiveDetailTab": "attachments", "AttachmentCategoriesJSON": template.JS("[]"),
			"Attachments": []parts.Attachment{{ID: attID, PartID: 3005, FileName: "https://example.com/d.pdf", Category: "Drawing", VendorScope: "s:1", VendorName: "Acme Supply"}}},
			[]string{"https://example.com/d.pdf", "Drawing", "Acme Supply"}},
	}
	for _, c := range cases {
		data := map[string]any{"ActiveTab": "parts", "Part": p, "TestMode": false, "UserLoc": time.UTC, "TypeOptions": []string{}}
		maps.Copy(data, c.data)
		requireContains(t, c.page, executeKeyed(t, "layout:parts/"+c.page, "layout", coreLayoutFakeData(data)), c.want...)
	}
}

// TestRecordPagesRender executes the record and form pages with populated records types (#524), so a
// renamed Record/TestForm/TestStep/ResultRow field or a moved template method fails here rather than at
// render time.
func TestRecordPagesRender(t *testing.T) {
	day := time.Date(2026, 5, 25, 9, 0, 0, 0, time.UTC)
	unit, pass := 8501, true
	form := records.TestForm{ID: 6001, PartNumberID: 3001, PartNumber: "FORM-1001", Description: "Drone ATP",
		RecordTypes: "New Release,Re-Test", InstrumentTypes: "ModelA,ModelB", Revision: 2}
	rec := records.Record{ID: 7001, FormID: 6001, PartID: 3005, SerialNumber: "SN-42", SubjectPartNumber: "ASM-1001",
		SubjectPnDescription: "Skyrunner Standard Drone", RecordType: "Re-Test", InstrumentType: "ModelA", Notes: "bench 2",
		UnitID: &unit, RecordDate: &day}
	step := &records.TestStep{ID: 11, FormID: 6001, Parameter: "Output Voltage", Specification: "1-10 V", SpecMin: "1",
		SpecMax: "10", SpecUnits: "V", PFType: "range", Category: "CAT-E", SheetName: "Sheet-1", StepComment: "cmt-11"}
	rows := []records.ResultRow{{Step: &records.TestStep{ID: 10, Type: 1, Parameter: "Heading A"}, Level: 1},
		{Step: step, Result: &records.TestResult{Result: "5", Comment: "ok-11"}}}
	locked := rec
	locked.IsLocked = true // the unlock modal (SN line) renders only on a locked record
	pns := []records.PartOption{{ID: 3020, PartNumber: "FORM-2001", Description: "Free form PN"}}
	cases := []struct {
		key  string
		data map[string]any
		want []string
	}{
		{"layout:records/records_show.html", map[string]any{"Form": form, "Record": locked, "Rows": rows, "DebugMode": true,
			"AuditResults": true,
			"Events":       []records.RecordEvent{{ID: 1, EventType: "completed", Username: "u1", EventDate: &day}},
			"Snapshots": map[int][]records.SnapshotDiffRow{1: {{RecordResultSnapshot: records.RecordResultSnapshot{
				Parameter: "Output Voltage", Result: "5", PassFail: &pass}, Status: "changed"}}}},
			[]string{`<a href="/part/3005">ASM-1001</a>`, `<a href="/part/3005/units/8501" class="font-monospace">SN-42</a>`,
				`<td>Skyrunner Standard Drone</td>`, `SN: SN-42 &mdash; ASM-1001`, `<td>cmt-11</td>`, `Heading A`, `<td>PASS</td>`}},
		{"layout:records/record_edit.html", map[string]any{"Form": form, "Record": rec, "Rows": rows, "StepCtx": stepPageCtx{}},
			[]string{`<a href="/part/3005">ASM-1001</a>`,
				`<a href="/part/3005/units/8501" target="_blank" class="font-monospace">SN-42</a>`, `<option value="ModelA"`, `Output Voltage`}},
		{"layout:records/record_new.html", map[string]any{"Form": form,
			"BOMParts": []records.BOMPart{{ID: 3005, PartNumber: "ASM-1001", Description: "Skyrunner"}},
			"NextSN":   "100", "Today": "2026-05-25T09:00"},
			[]string{`<option value="3005">ASM-1001 &mdash; Skyrunner</option>`, `<option value="ModelA">ModelA</option>`,
				`<option value="New Release" selected>New Release</option>`}},
		{"layout:records/form_new.html", map[string]any{"PNs": pns,
			"SourceForms": []records.SourceForm{{ID: 6001, PartNumber: "FORM-1001", Description: "Drone ATP"}}},
			[]string{`<option value="3020">FORM-2001 &mdash; Free form PN</option>`,
				`<option value="6001">FORM-1001 &mdash; Drone ATP</option>`}},
		{"layout:records/form_duplicate.html", map[string]any{"Form": form, "StepCount": 3, "PNs": pns},
			[]string{`<option value="3020">FORM-2001 &mdash; Free form PN</option>`}},
		{"layout:records/form_def.html", map[string]any{"Form": form, "Steps": []*records.TestStep{step},
			"Events": []records.RecordEvent{{ID: 2, EventType: "locked", Username: "admin", EventDate: &day, Comments: "Released revision 2"}}},
			[]string{`<td data-col="col-comment" class="small text-muted">cmt-11</td>`, `Released revision 2`}},
		{"layout:records/form_def_edit.html", map[string]any{"Form": form, "Steps": []*records.TestStep{step}},
			[]string{`name="comment_11" value="cmt-11" data-original="cmt-11"`}},
	}
	for _, c := range cases {
		data := map[string]any{"ActiveTab": "records", "TestMode": false, "UserLoc": time.UTC}
		maps.Copy(data, c.data)
		requireContains(t, c.key, executeKeyed(t, c.key, "layout", coreLayoutFakeData(data)), c.want...)
	}
	out := executeKeyed(t, "print:records/record_print.html", "record_print.html",
		map[string]any{"Form": form, "Record": rec, "Rows": rows, "TestMode": false, "UserLoc": time.UTC})
	requireContains(t, "record_print", out, `<title>SN SN-42 — ASM-1001</title>`,
		`<span style="font-size:9pt;">Skyrunner Standard Drone</span>`, `<label>Part Number</label><span>ASM-1001</span>`)
}
