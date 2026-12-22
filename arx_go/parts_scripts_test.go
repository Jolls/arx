package main

import "testing"

// requireTemplate fails for each want missing from the template source at path.
func requireTemplate(t *testing.T, path string, want ...string) {
	t.Helper()
	requireContains(t, path, readTemplate(t, path), want...)
}

// TestPartsScriptHooks pins the ids, classes and attributes the parts page scripts read (#571).
func TestPartsScriptHooks(t *testing.T) {
	for path, want := range map[string][]string{
		"templates/parts/part_bom_edit.html": {`id="new-row-tpl"`, `id="bom-tbody"`, `id="bom-paste-box"`, `id="bom-paste-textarea"`,
			`id="bom-paste-preview"`, `id="bom-paste-error"`, `data-plid="{{.ID}}"`, `name="new_pl[IDX][PLItem]"`, `class="new-row"`},
		"templates/parts/part_bom_paste_preview.html": {`id="bom-paste-preview-tbody"`, `data-status="{{.Status}}"`, `data-part-number=`,
			`data-description=`, `data-qty=`, `data-pnid=`},
		"templates/parts/part_attachments.html": {`id="upload_file"`, `id="edit_upload_file"`, `id="FILFileName"`, `id="edit_FILFileName"`,
			`id="FILPNRev"`, `id="edit_FILPNRev"`, `id="category-row"`, `id="browse-preview"`, `id="edit_browse-preview"`, `id="browse-note"`,
			`id="browse-clear"`, `id="browse-multi-list"`, `id="paste-clipboard-btn"`, `id="edit_paste-clipboard-btn"`},
		"templates/parts/part_sourcing.html": {`id="add-supplier-form"`, `id="add_supplier_pn"`, `id="add_supplier_desc"`, `id="add_lead_time"`,
			`id="add_min_increment"`, `id="edit_supplier_pn"`, `id="digikey-fetch-btn"`, `id="edit-digikey-fetch-btn"`,
			`id="{{.Prefix}}status-row"`, `id="{{.Prefix}}mfg-choice"`, `id="{{.Prefix}}prices-json"`},
		"templates/parts/part_pricing.html":      {`id="add-price-form"`, `id="effective_date"`},
		"templates/parts/part_pricing_form.html": {`id="price-form"`, `id="effective_date"`, `id="price_ea"`, `id="price_pack"`},
		"templates/parts/part_build.html": {`id="build-qty"`, `id="build-components"`, `data-qty-per="{{.QtyPer}}"`,
			`data-on-hand="{{.StockOnHand}}"`, `build-required`, `build-onhand`},
		"templates/parts/part_build_cost.html": {`id="copy-build-cost"`, `id="build-cost-table"`, `data-source="{{.Source}}"`},
		"templates/parts/part_edit.html":       {`id="next-base-number-hint"`},
	} {
		requireTemplate(t, path, want...)
	}
}

// partsJSPrelude adds click and submit events to the paste scripts' fake browser.
const partsJSPrelude = pasteJSPrelude + `
function ev(target) { return {target: target, defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; }}; }
function click(sel, el) { var e = ev({closest: function (s) { return s === sel ? el : null; }}); fire('click', e); return e; }
`

// Export CSV buttons opt in by data-export-csv, handled in list.js (#571).
func TestExportCSVBinding(t *testing.T) {
	for _, page := range []string{"index", "all_lots", "all_units", "all_builds"} {
		requireTemplate(t, "templates/parts/"+page+".html", "data-export-csv>")
	}
	var got int
	runStaticJS(t, partsJSPrelude, []string{"static/shared/list.js"}, `
var calls = 0;
exportCSV = function () { calls++; };
click('[data-export-csv]', {});
click('[data-other]', {});
process.stdout.write(JSON.stringify(calls));`, &got)
	if got != 1 {
		t.Errorf("exportCSV calls = %d, want 1", got)
	}
}

// The parts list New Part button opts in by data-new-part (#571).
func TestNewPartBinding(t *testing.T) {
	requireTemplate(t, "templates/parts/index.html", "data-new-part>", `src="/static/parts/new_part.js?v={{.AppVersion}}"`)
	var got int
	runStaticJS(t, partsJSPrelude, []string{"static/parts/new_part.js"}, `
var calls = 0;
globalThis.openNewPartModal = function () { calls++; };
click('[data-new-part]', {});
click('[data-other]', {});
process.stdout.write(JSON.stringify(calls));`, &got)
	if got != 1 {
		t.Errorf("openNewPartModal calls = %d, want 1", got)
	}
}

// Forms that confirm before submitting opt in by data-confirm (#571).
func TestConfirmSubmit(t *testing.T) {
	for path, want := range map[string]string{
		"templates/parts/mfg_parts.html":     `data-confirm="Remove this manufacturer part?"`,
		"templates/parts/part_pricing.html":  `data-confirm="Permanently delete this price?"`,
		"templates/parts/part_sourcing.html": `data-confirm="Remove this supplier link?"`,
		"templates/shared/layout.html":       `src="/static/shared/confirm.js?v={{.AppVersion}}"`,
	} {
		requireTemplate(t, path, want)
	}
	var got struct {
		Asked             []string
		Refused, Accepted bool
		Plain             bool
	}
	runStaticJS(t, partsJSPrelude, []string{"static/shared/confirm.js"}, `
var asked = [], answer = false;
globalThis.confirm = function (m) { asked.push(m); return answer; };
function submit(dataset) { var e = ev({dataset: dataset}); fire('submit', e); return e.defaultPrevented; }
var refused = submit({confirm: 'Sure?'});
answer = true;
var accepted = submit({confirm: 'Sure?'});
var plain = submit({});
process.stdout.write(JSON.stringify({Asked: asked, Refused: refused, Accepted: accepted, Plain: plain}));`, &got)
	if len(got.Asked) != 2 || got.Asked[0] != "Sure?" || !got.Refused || got.Accepted || got.Plain {
		t.Errorf("confirm on submit: %+v", got)
	}
}

// Server-rendered tables opt in to column sort with data-table-sort (#571).
func TestTableSortBinding(t *testing.T) {
	for _, page := range []string{"part_bom", "part_lots"} {
		requireTemplate(t, "templates/parts/"+page+".html", `data-table-sort`, `<th`)
	}
	var got int
	runStaticJS(t, partsJSPrelude, []string{"static/table-sort.js"}, `
var sorted = [];
sortTable = function (th) { sorted.push(th); };
click('table[data-table-sort] th.sortable', {});
click('th.sortable', {});
process.stdout.write(JSON.stringify(sorted.length));`, &got)
	if got != 1 {
		t.Errorf("sortTable calls = %d, want 1", got)
	}
}

// Remove-line buttons opt in by data-remove-row (#571).
func TestRemoveRowBinding(t *testing.T) {
	for _, page := range []string{"part_create_rfqs", "part_bom_edit"} {
		requireTemplate(t, "templates/parts/"+page+".html", "data-remove-row", `src="/static/parts/remove_row.js?v={{.AppVersion}}"`)
	}
	var got int
	runStaticJS(t, partsJSPrelude, []string{"static/parts/remove_row.js"}, `
var removed = 0;
var row = {remove: function () { removed++; }};
click('[data-remove-row]', {closest: function (s) { return s === 'tr' ? row : null; }});
click('[data-other]', {});
process.stdout.write(JSON.stringify(removed));`, &got)
	if got != 1 {
		t.Errorf("rows removed = %d, want 1", got)
	}
}
