package main

import (
	"encoding/json"
	"html/template"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"arx/internal/parts"
)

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

// TestRFQAssignScriptHooks pins what rfq_assign.js reads from the Create RFQs preview (#667).
func TestRFQAssignScriptHooks(t *testing.T) {
	requireTemplate(t, "templates/parts/part_create_rfqs.html", " data-rfq-assign>", "data-rfq-sections", "data-rfq-unassigned-rows",
		"data-rfq-add-supplier", `autocomplete="off" data-rfq-assign`, `name="qty"`, "data-rfq-raised", "data-rfq-target",
		" data-rfq-on>", "data-rfq-base=", "data-rfq-min=", `id="page-data"`, `id="rfq-section-tpl"`, `id="rfq-supplier-tpl"`, `src="/static/parts/rfq_assign.js?v={{.AppVersion}}"`)
}

// partsJSPrelude adds click and submit events to the paste scripts' fake browser.
const partsJSPrelude = pasteJSPrelude + `
function ev(target) { return {target: target, defaultPrevented: false, preventDefault: function () { this.defaultPrevented = true; }}; }
function click(sel, el) { var e = ev({closest: function (s) { return s === sel ? el : null; }}); fire('click', e); return e; }
`

// rfqAssignDOM is a Create RFQs preview with one unassigned part (id 7, qty 6) and a section for
// supplier 1001. fetchJSON calls are recorded in calls and answered through replies. The part is on
// the open RFQs 5010 (3), 5011 (40 on 1001's quote, 1000 on another), 5012 (1000), 5013 (1000 on 1001's
// quote, none on another) and 5014 (none on one quote, 8 on another; 1001 has no quote).
const rfqAssignDOM = `
var onShow = [];
globalThis.addEventListener = function (type, fn) { if (type === 'pageshow') { onShow.push(fn); } };
fakeEl('page-data', {textContent: JSON.stringify({onRFQ: {
  5010: {7: {low: 3, high: 3, new: 3, by: {1001: 3}}}, 5011: {7: {low: 40, high: 1000, new: 40, by: {1001: 40, 1002: 1000}}},
  5012: {7: {low: 1000, high: 1000, new: 1000, by: {1001: 1000}}}, 5013: {7: {low: 0, high: 1000, new: 1000, by: {1001: 1000, 1002: 0}}},
  5014: {7: {low: 0, high: 8, new: 8, by: {1002: 0, 1004: 8}}}}})});
var calls = [], replies = [];
globalThis.fetchJSON = function (u) { calls.push(u); return new Promise(function (ok, fail) { replies.push({ok: ok, fail: fail}); }); };
var attrs = {}, row;
var pid = {value: '7'};
var qty = {value: '6', defaultValue: '6', dataset: {rfqBase: '6'}, matches: function () { return true; }, closest: function () { return row; }};
var box = fakeEl(null, {checked: true}), pickCell = fakeEl(null), undoBtn = fakeEl(null), mark = fakeEl(null), on = fakeEl(null);
mark.classList.add('d-none');
on.classList.add('d-none');
row = {parent: 'pool', setAttribute: function (n) { attrs[n] = 1; }, removeAttribute: function (n) { delete attrs[n]; },
  closest: function (s) { return s === '[data-rfq-section]' && row.parent === 'section' ? section : null; },
  querySelector: function (s) { return {'[name="pid"]': pid, '[data-rfq-on]': on, '[name="qty"]': qty, '[data-rfq-pick]': box,
    '[data-rfq-pick-cell]': pickCell, '[data-rfq-undo]': undoBtn, '[data-rfq-raised]': mark}[s]; }};
function body(name) { return {appendChild: function (r) { r.parent = name; }}; }
function sectionRows() { return row.parent === 'section' ? [row] : []; }
var target = {value: '', matches: function (s) { return s === '[data-rfq-target]'; },
  closest: function (s) { return s === '[data-rfq-section]' ? section : form; }};
var section = {querySelector: function (s) { return {'[data-rfq-target]': target, '[data-rfq-primary]': {value: '1001'}}[s] || body('section'); },
  querySelectorAll: sectionRows}, poolBody = body('pool');
var sid = fakeEl('rfq-assign-supplier-id');
var supplier = fakeEl(null, {dataset: {typeaheadId: 'rfq-assign-supplier-id'}});
var submit = fakeEl(null), assignBtn = fakeEl(null), selectAll = fakeEl(null);
var pool = fakeEl(null, {
  querySelectorAll: function (s) { return row.parent !== 'pool' || (s.indexOf(':checked') > 0 && !box.checked) ? [] : [box]; },
  querySelector: function (s) { return s === '[data-rfq-assign-btn]' ? assignBtn : selectAll; }});
var form = {
  querySelector: function (s) {
    if (s === '[data-rfq-pending]') return attrs['data-rfq-pending'] !== undefined ? row : null;
    if (s === '[data-rfq-section] tbody tr') return row.parent === 'section' ? row : null;
    return {'[data-rfq-assign-supplier]': supplier, '[data-rfq-section="1001"]': section, '[data-rfq-unassigned]': pool,
      '[data-rfq-unassigned-rows]': poolBody, '[data-rfq-submit]': submit}[s] || null;
  },
  querySelectorAll: function (s) {
    if (s === '[data-rfq-section] tbody tr') return sectionRows();
    return s === '[data-rfq-unassigned] [data-rfq-pick]:checked' && box.checked ? [{closest: function () { return row; }}] : [];
  }};
document.querySelector = function (s) { return s === '[data-rfq-assign]' ? form : null; };
function press(sel, el) { fire('click', {target: {closest: function (s) { return s === 'button' || s === sel ? el : null; }}}); }
function assign() { box.checked = true; sid.value = '1001'; press('[data-rfq-assign-btn]', {}); }
function undo() { press('[data-rfq-undo]', {closest: function () { return row; }}); }
function type(v) { qty.value = v; fire('input', {target: qty}); }
function choose(rfq) { target.value = rfq; fire('change', {target: target}); }
function show(persisted) { onShow.forEach(function (f) { f({persisted: persisted}); }); }
function note() { return visible(on) ? on.textContent : '-'; }
function state() { return row.parent + '|' + qty.value + '|' + (visible(mark) ? 'raised' : '-') + '|' + (submit.disabled ? 'blocked' : 'ready'); }
async function reply(i, d) { if (replies[i]) { replies[i].ok(d); } await flush(); }
`

// runRFQAssign runs body against rfq_assign.js and compares the states it collects in out.
func runRFQAssign(t *testing.T, body string, want ...string) {
	t.Helper()
	var got []string
	runStaticJS(t, partsJSPrelude+rfqAssignDOM, []string{"static/parts/rfq_assign.js"},
		"var out = [];\n"+body+"\nprocess.stdout.write(JSON.stringify(out));", &got)
	if !slices.Equal(got, want) {
		t.Errorf("states:\n got %q\nwant %q", got, want)
	}
}

// Assigning moves a part into its supplier's section, so it can be ordered; Undo takes it back.
func TestRFQAssignMoveAndUndo(t *testing.T) {
	runRFQAssign(t, `
assign(); await reply(0, {});
out.push(state());
undo();
out.push(state());`, "section|6|-|ready", "pool|6|-|blocked")
}

// A part that stock covers starts at 0. A Min Order Qty doesn't raise it, and it can only be ordered once
// it has a quantity (#689).
func TestRFQAssignCovered(t *testing.T) {
	runRFQAssign(t, `
qty.value = qty.defaultValue = qty.dataset.rfqBase = '0';
assign(); await reply(0, {min_increment: 1000});
out.push(state());
choose('5010'); out.push(state());
type('4'); out.push(state());
type('0'); out.push(state());`, "section|0|-|blocked", "section|0|-|blocked", "section|4|-|ready", "section|0|-|blocked")
}

// Assigning raises the quantity to the supplier's Min Order Qty (#687); ordering waits for the answer.
func TestRFQAssignAppliesSupplierMin(t *testing.T) {
	t.Run("below the minimum", func(t *testing.T) {
		runRFQAssign(t, `
assign(); out.push(calls[0] || 'no request', state());
await reply(0, {min_increment: 8}); out.push(state());
undo(); out.push(state());`,
			"/api/supplier-part?part_id=7&supplier_id=1001", "section|6|-|blocked", "section|8|raised|ready", "pool|6|-|blocked")
	})
	t.Run("already above it", func(t *testing.T) {
		runRFQAssign(t, `
assign(); out.push(state());
await reply(0, {min_increment: 2}); out.push(state());`, "section|6|-|blocked", "section|6|-|ready")
	})
	t.Run("request fails", func(t *testing.T) {
		runRFQAssign(t, `
assign(); out.push(state());
if (replies[0]) { replies[0].fail(new Error('down')); }
await flush(); out.push(state());`, "section|6|-|blocked", "section|6|-|ready")
	})
}

// A quantity the user typed is never replaced by a Min Order Qty (#687).
func TestRFQAssignKeepsEditedQty(t *testing.T) {
	runRFQAssign(t, `
assign(); type('7');
await reply(0, {min_increment: 8}); out.push(state());
undo(); out.push(state());
assign(); out.push(state());
await reply(1, {min_increment: 8}); out.push(state());`,
		"section|7|-|ready", "pool|7|-|blocked", "section|7|-|blocked", "section|7|-|ready")
}

// Typing over a raised quantity drops its mark (#687).
func TestRFQAssignEditClearsRaisedMark(t *testing.T) {
	runRFQAssign(t, `
assign(); await reply(0, {min_increment: 8}); out.push(state());
type('5'); out.push(state());`, "section|8|raised|ready", "section|5|-|ready")
}

// A late answer for a part that was since undone or assigned again changes nothing (#687).
func TestRFQAssignIgnoresStaleReply(t *testing.T) {
	runRFQAssign(t, `
assign(); undo();
await reply(0, {min_increment: 8}); out.push(state());
assign(); undo(); assign(); out.push(state());
await reply(2, {}); await reply(1, {min_increment: 8}); out.push(state());`,
		"pool|6|-|blocked", "section|6|-|blocked", "section|6|-|ready")
}

// Choosing an open RFQ for a section counts what is already on it towards the Min Order Qty, and says so (#686).
func TestRFQAssignChooseRFQ(t *testing.T) {
	runRFQAssign(t, `
assign(); await reply(0, {min_increment: 10}); out.push(state(), note());
choose('5010'); out.push(state(), note());
choose('5011'); out.push(state(), note());
choose('5012'); out.push(state(), note());
choose(''); out.push(state(), note());`,
		"section|10|raised|ready", "-",
		"section|7|raised|ready", "On RFQ: 3. Stock may have been counted for both.",
		"section|6|-|ready", "On RFQ: 40 to 1000. Stock may have been counted for both.",
		"section|6|-|ready", "On RFQ: 1000. Stock may have been counted for both.",
		"section|10|raised|ready", "-")
}

// Choosing an RFQ never replaces a typed quantity (#686).
func TestRFQAssignChooseKeepsEditedQty(t *testing.T) {
	runRFQAssign(t, `
assign(); await reply(0, {min_increment: 10}); type('2');
choose('5010'); out.push(state(), note());
choose(''); out.push(state(), note());`,
		"section|2|-|ready", "On RFQ: 3. Stock may have been counted for both.", "section|2|-|ready", "-")
}

// A part assigned into a section that already has an RFQ chosen follows that RFQ (#686).
func TestRFQAssignIntoChosenSection(t *testing.T) {
	runRFQAssign(t, `
choose('5010');
assign(); out.push(state(), note());
await reply(0, {min_increment: 12}); out.push(state());
undo(); out.push(state(), note());`,
		"section|6|-|blocked", "On RFQ: 3. Stock may have been counted for both.", "section|9|raised|ready", "pool|6|-|blocked", "-")
}

// The Min Order Qty that arrives after an RFQ was chosen counts what is on it (#686).
func TestRFQAssignReplyAfterSwitch(t *testing.T) {
	runRFQAssign(t, `
assign(); choose('5010');
await reply(0, {min_increment: 12}); out.push(state());`, "section|9|raised|ready")
}

// The quantity still needed for the minimum has no floating-point tail (#686).
func TestRFQAssignMinRounding(t *testing.T) {
	runRFQAssign(t, `
assign(); choose('5012');
await reply(0, {min_increment: 1250.24}); out.push(state());`, "section|250.24|raised|ready")
}

// A choice the browser restored on Back, without a change event, is applied (#686).
func TestRFQAssignPageShowRecalculates(t *testing.T) {
	runRFQAssign(t, `
assign(); await reply(0, {min_increment: 10});
target.value = '5010'; show(true); out.push(state(), note());`,
		"section|7|raised|ready", "On RFQ: 3. Stock may have been counted for both.")
}

// The Min Order Qty is the section supplier's, so only that supplier's quote counts towards it, or what a
// new quote for them would copy (#686).
func TestRFQAssignMinCountsOwnQuote(t *testing.T) {
	runRFQAssign(t, `
assign(); await reply(0, {min_increment: 1000});
choose('5013'); out.push(state(), note());
choose('5014'); out.push(state(), note());`,
		"section|6|-|ready", "On RFQ: 0 to 1000. Stock may have been counted for both.",
		"section|992|raised|ready", "On RFQ: 0 to 8. Stock may have been counted for both.")
}

// A typed quantity the browser restored into a reloaded page is kept (#686).
func TestRFQAssignPageShowKeepsRestoredQty(t *testing.T) {
	runRFQAssign(t, `
row.parent = 'section'; show(false); out.push(state());
qty.value = '2'; show(false); out.push(state());
choose('5010'); out.push(state());`, "section|6|-|ready", "section|2|-|ready", "section|2|-|ready")
}

// "Top up to reorder point" can only be ticked with "Exclude items already in inventory" (#687).
func TestRFQOptionsScript(t *testing.T) {
	requireTemplate(t, "templates/parts/part_create_rfqs.html", " data-rfq-options>", "data-rfq-exclude", "data-rfq-topup",
		`src="/static/parts/rfq_options.js?v={{.AppVersion}}"`)
	var got []bool
	runStaticJS(t, partsJSPrelude+`
var onShow = [];
globalThis.addEventListener = function (type, fn) { if (type === 'pageshow') { onShow.push(fn); } };
var topup = fakeEl(null), form;
var exclude = {checked: true, matches: function (s) { return s === '[data-rfq-exclude]'; }, closest: function () { return form; }};
form = {querySelector: function (s) { return s === '[data-rfq-exclude]' ? exclude : topup; }};
document.querySelector = function () { return form; };
`, []string{"static/parts/rfq_options.js"}, `
var out = [];
function set(on) { exclude.checked = on; fire('change', {target: exclude}); out.push(topup.disabled); }
set(false); set(true);
exclude.checked = false; onShow.forEach(function (f) { f(); }); out.push(topup.disabled);
process.stdout.write(JSON.stringify(out));`, &got)
	if !slices.Equal(got, []bool{true, false, true}) {
		t.Errorf("top-up disabled after untick, tick, page restore = %v, want [true false true]", got)
	}
}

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

// New Part buttons opt in by data-new-part; the modal's script lives in new_part.js (#571).
func TestNewPartBinding(t *testing.T) {
	requireTemplate(t, "templates/parts/index.html", "data-new-part>", `{{template "new_part_modal" .}}`)
	requireTemplate(t, "templates/shared/partials.html", `src="/static/parts/new_part.js?v={{.AppVersion}}"`)
	var got struct {
		Cleared, Full, Empty string
		Shown                int
	}
	runStaticJS(t, partsJSPrelude, []string{"static/parts/new_part.js"}, `
var shown = 0;
globalThis.bootstrap = {Modal: {getOrCreateInstance: function () { return {show: function () { shown++; }}; }}};
globalThis.window = {location: {href: ''}};
var pn = fakeEl('newPartNumber', {value: 'old'}), desc = fakeEl('newPartDescription', {value: 'old'});
fakeEl('newPartModal');
click('[data-new-part]', {});
click('[data-other]', {});
var cleared = pn.value + '|' + desc.value;
pn.value = ' A&1 '; desc.value = ' x y#? ';
click('[data-new-part-continue]', {});
var full = window.location.href;
pn.value = '  '; desc.value = '';
click('[data-new-part-continue]', {});
process.stdout.write(JSON.stringify({Cleared: cleared, Shown: shown, Full: full, Empty: window.location.href}));`, &got)
	if got.Shown != 1 || got.Cleared != "|" {
		t.Errorf("open: %+v", got)
	}
	if got.Full != "/parts/new?part_number=A%261&description=x%20y%23%3F" || got.Empty != "/parts/new" {
		t.Errorf("continue: %+v", got)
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

// The part form's category help follows the selected option (#671).
func TestCategoryHelpScript(t *testing.T) {
	var got struct{ Loaded, Changed, Other, Blank string }
	runStaticJS(t, partsJSPrelude+`
globalThis.addEventListener = function (type, fn) { document.addEventListener(type, fn); };
`, []string{"static/parts/category_help.js"}, `
var help = fakeEl('category-help');
help.classList.add('d-none');
var sel = {dataset: {categoryHelp: 'category-help'}, selectedIndex: 0,
  options: [{dataset: {description: 'First'}}, {dataset: {description: 'Second'}}, {dataset: {}}],
  matches: function (s) { return s === '[data-category-help]'; }};
document.querySelectorAll = function (s) { return s === '[data-category-help]' ? [sel] : []; };
function state() { return help.textContent + '|' + visible(help); }
var out = {};
fire('pageshow', {}); out.Loaded = state();
sel.selectedIndex = 1; fire('change', ev(sel)); out.Changed = state();
fire('change', ev({matches: function () { return false; }})); out.Other = state();
sel.selectedIndex = 2; fire('change', ev(sel)); out.Blank = state();
process.stdout.write(JSON.stringify(out));`, &got)
	if got.Loaded != "First|true" || got.Changed != "Second|true" || got.Other != "Second|true" || got.Blank != "|false" {
		t.Errorf("category help = %+v", got)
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

// bomEditDOM fakes the BOM editor's table, form, paste box and row template.
const bomEditDOM = `
var added = [], appended = [];
function cell() { return {value: '', focus: function () {}}; }
var tbody = fakeEl('bom-tbody', {
  querySelectorAll: function () { return [{value: '2'}, {value: '7'}]; },
  appendChild: function (row) { added.push(row); this.lastElementChild = row; },
});
fakeEl('new-row-tpl', {content: {cloneNode: function () {
  var names = [{name: 'new_pl[IDX][PLItem]'}], inputs = {};
  return {names: names, inputs: inputs, querySelectorAll: function () { return names; },
    querySelector: function (s) { return inputs[s] || (inputs[s] = cell()); }};
}}});
var root = fakeEl(null, {dataset: {partId: '9', nextIndex: '2'}});
document.querySelector = function (s) { return s === '[data-bom-edit]' ? root : null; };
var row = fakeEl(null), form = {appendChild: function (el) { appended.push(el); }};
document.createElement = function () { return {}; };
function button(dataset) {
  return fakeEl(null, {dataset: dataset, closest: function (s) { return s === 'tr' ? row : s === 'form' ? form : null; }});
}
`

// The BOM editor script reads its values from data-* attributes (#571).
func TestBOMEditScript(t *testing.T) {
	requireTemplate(t, "templates/parts/part_bom_edit.html", `data-bom-edit data-part-id="{{.Part.ID}}" data-next-index="{{len .BOMRows}}"`,
		`data-bom-add-row`, `data-bom-delete="{{.ID}}"`, `data-bom-paste="toggle"`, `data-bom-paste="preview"`, `data-bom-paste="cancel"`,
		`data-bom-spinner="Running…"`, `data-bom-spinner="Calculating…"`, `src="/static/parts/bom_edit.js?v={{.AppVersion}}"`)
	requireTemplate(t, "templates/parts/part_bom_paste_preview.html", `data-bom-paste="confirm"`, `data-bom-paste="cancel"`)
	var got struct {
		Name, Item, Deleted, DeleteName, Box, Text, Spinner string
		Removed, Disabled                                   bool
	}
	runStaticJS(t, partsJSPrelude+bomEditDOM, []string{"static/parts/bom_edit.js"}, `
click('[data-bom-add-row]', button({}));
var del = button({bomDelete: '41'});
click('[data-bom-delete]', del);
var box = fakeEl('bom-paste-box'), text = fakeEl('bom-paste-textarea', {value: 'PN\t1'});
fakeEl('bom-paste-preview'); fakeEl('bom-paste-error');
click('[data-bom-paste]', button({bomPaste: 'toggle'}));
click('[data-bom-paste]', button({bomPaste: 'cancel'}));
var btn = {};
var f = ev({dataset: {bomSpinner: 'Running…'}, querySelector: function () { return btn; }});
fire('submit', f);
var n = added[0] || {names: [{}], inputs: {}};
process.stdout.write(JSON.stringify({Name: n.names[0].name, Item: String((n.inputs['[name$="[PLItem]"]'] || {}).value),
  Deleted: (appended[0] || {}).value, DeleteName: (appended[0] || {}).name, Removed: row.classList.contains('line-removed'),
  Disabled: del.disabled, Box: box.style.display, Text: text.value, Spinner: btn.innerHTML}));`, &got)

	if got.Name != "new_pl[2][PLItem]" || got.Item != "8" {
		t.Errorf("add row: name %q item %q", got.Name, got.Item)
	}
	if got.Deleted != "41" || got.DeleteName != "delete_pl[]" || !got.Removed || !got.Disabled {
		t.Errorf("delete row: %+v", got)
	}
	if got.Box != "none" || got.Text != "" {
		t.Errorf("paste cancel: box %q text %q", got.Box, got.Text)
	}
	if !strings.Contains(got.Spinner, "spinner-border") || !strings.Contains(got.Spinner, "Running…") {
		t.Errorf("spinner: %q", got.Spinner)
	}
}

// pageData returns the decoded <script type="application/json" id="page-data"> block of out.
func pageData(t *testing.T, out string) map[string]any {
	t.Helper()
	m := regexp.MustCompile(`(?s)<script type="application/json" id="page-data">(.*?)</script>`).FindAllStringSubmatch(out, -1)
	if len(m) != 1 {
		t.Fatalf("page-data blocks = %d, want 1", len(m))
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(m[0][1]), &v); err != nil {
		t.Fatalf("page-data %q: %v", m[0][1], err)
	}
	return v
}

// attachmentsDOM fakes the attachments page's root, page-data and Add form.
const attachmentsDOM = `
var root = fakeEl(null, {dataset: {partId: '9'}});
document.querySelector = function (s) { return s === '[data-part-attachments]' ? root : null; };
fakeEl('page-data', {textContent: '{"categories":["Photo","A \\"<&\\" B"]}'});
function node(tag) { return {tag: tag, style: {}, kids: [], appendChild: function (c) { this.kids.push(c); }}; }
document.createElement = node;
var upload = fakeEl('upload_file', {files: [{name: 'a.png'}, {name: 'b.png'}], dataset: {attBrowse: 'add'}});
var list = fakeEl('browse-multi-list', node('div'));
var file = fakeEl('FILFileName'), note = fakeEl('browse-note'), clear = fakeEl('browse-clear'), row = fakeEl('category-row');
var cat = fakeEl('add_category', {value: 'Photo'}), btn = fakeEl('paste-clipboard-btn', {disabled: true});
`

// The attachments script takes the part id from data-*, categories from page-data (#571).
func TestAttachmentsScript(t *testing.T) {
	var got struct {
		PartID, FileName, Row, Cleared string
		PasteEnabled, Prevented        bool
		Selects                        int
		Options                        []string
	}
	runStaticJS(t, partsJSPrelude+attachmentsDOM, []string{"static/parts/attachments.js"}, `
updatePasteButtonState('add');
fire('change', ev({closest: function (s) { return s === '[data-att-browse]' ? upload : null; }}));
var rows = list.kids.slice(1);
var out = {PartID: String(globalThis.PASTE_ATTACHMENT_PART_ID),
  PasteEnabled: !btn.disabled, Selects: rows.length, FileName: file.value, Row: row.style.display,
  Options: rows.length ? rows[0].kids[1].kids.map(function (o) { return o.value; }) : []};
var e = click('[data-att-clear]', {dataset: {attClear: 'add'}});
out.Prevented = e.defaultPrevented; out.Cleared = file.value + '|' + row.style.display;
process.stdout.write(JSON.stringify(out));`, &got)

	if got.PartID != "9" || !got.PasteEnabled {
		t.Errorf("globals/paste button: %+v", got)
	}
	if got.Selects != 2 || got.FileName != "2 files selected" || got.Row != "none" ||
		strings.Join(got.Options, "|") != `|Photo|A "<&" B` {
		t.Errorf("multi-file selection: %+v", got)
	}
	if !got.Prevented || got.Cleared != "|" {
		t.Errorf("clear: %+v", got)
	}
}

// The attachments page declares its hooks and valid page-data, with and without categories (#571).
func TestAttachmentsPageHooks(t *testing.T) {
	for name, cats := range map[string]template.JS{"categories": `["Photo","A \u003c\u0026\" B"]`, "none": `null`} {
		out := executeKeyed(t, "layout:parts/part_attachments.html", "layout", coreLayoutFakeData(map[string]any{
			"ActiveTab": "parts", "ActiveDetailTab": "attachments", "Part": parts.Part{ID: 3005},
			"AttachmentCategoriesJSON": cats, "UserLoc": time.UTC, "TypeOptions": []string{}}))
		requireContains(t, name, out, `data-part-attachments data-part-id="3005"`, `data-att-browse="add"`,
			`data-att-clear="add"`, `src="/static/parts/attachments.js?v=`)
		if _, ok := pageData(t, out)["categories"]; !ok {
			t.Errorf("%s: page-data has no categories", name)
		}
		if strings.Index(out, "parts/attachments.js") > strings.Index(out, "parts/paste_attachment.js") {
			t.Errorf("%s: attachments.js must load before paste_attachment.js", name)
		}
	}
	requireTemplate(t, "templates/parts/part_attachments.html", `data-att-browse="edit"`, `data-att-clear="edit"`)
}

// Forms with a required supplier typeahead opt in by data-require-supplier (#571).
func TestRequireSupplier(t *testing.T) {
	var got struct {
		Empty, Filled, Plain, Invalid, Focused bool
	}
	runStaticJS(t, partsJSPrelude, []string{"static/parts/require_supplier.js"}, `
var id = fakeEl('sid'), name = fakeEl(null, {dataset: {typeaheadId: 'sid'}, focused: false, focus: function () { this.focused = true; }});
function submit(input) {
  var e = ev({dataset: {}, querySelector: function (s) { return s === '[data-require-supplier]' ? input : null; }});
  fire('submit', e); return e.defaultPrevented;
}
var out = {Empty: submit(name), Invalid: name.classList.contains('is-invalid'), Focused: name.focused};
id.value = '1001'; out.Filled = submit(name); out.Plain = submit(null);
process.stdout.write(JSON.stringify(out));`, &got)
	if !got.Empty || !got.Invalid || !got.Focused || got.Filled || got.Plain {
		t.Errorf("require supplier: %+v", got)
	}
}

// The sourcing page loads its DigiKey script and requires a supplier on both forms (#571).
func TestSourcingPageHooks(t *testing.T) {
	src := readTemplate(t, "templates/parts/part_sourcing.html")
	if n := strings.Count(src, "data-require-supplier"); n != 2 {
		t.Errorf("data-require-supplier count = %d, want 2", n)
	}
	requireContains(t, "part_sourcing.html", src, `src="/static/parts/require_supplier.js?v={{.AppVersion}}"`,
		`src="/static/parts/sourcing.js?v={{.AppVersion}}"`)
	requireContains(t, "sourcing.js", readStaticOrEmpty(t, "static/parts/sourcing.js"), "/api/digikey/lookup", "'edit-digikey-'")
}

// The price forms default the date and clear the other price through data-* hooks (#571).
func TestPriceFormScript(t *testing.T) {
	for _, page := range []string{"part_pricing", "part_pricing_form"} {
		requireTemplate(t, "templates/parts/"+page+".html", "data-default-today", "data-require-supplier",
			`src="/static/parts/require_supplier.js?v={{.AppVersion}}"`, `src="/static/parts/price_form.js?v={{.AppVersion}}"`)
	}
	requireTemplate(t, "templates/parts/part_pricing_form.html", `data-price-exclusive="price_pack"`, `data-price-exclusive="price_ea"`)
	var got struct {
		Empty, Kept, Pack string
	}
	runStaticJS(t, partsJSPrelude+`
var empty = {value: ''}, kept = {value: '2020-01-02'};
document.querySelectorAll = function (s) { return s === '[data-default-today]' ? [empty, kept] : []; };
`, []string{"static/parts/price_form.js"}, `
fire('DOMContentLoaded');
var pack = fakeEl('price_pack', {value: '5'});
var ea = {dataset: {priceExclusive: 'price_pack'}};
fire('input', ev({closest: function (s) { return s === '[data-price-exclusive]' ? ea : null; }}));
process.stdout.write(JSON.stringify({Empty: empty.value, Kept: kept.value, Pack: pack.value}));`, &got)
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`).MatchString(got.Empty) || got.Kept != "2020-01-02" || got.Pack != "" {
		t.Errorf("price form: %+v", got)
	}
}

// The build page script marks short components from the build quantity (#571).
func TestBuildScript(t *testing.T) {
	requireTemplate(t, "templates/parts/part_build.html", "data-build-form", `src="/static/parts/build.js?v={{.AppVersion}}"`)
	var got struct {
		Required, Cleared string
		Short, After      bool
	}
	runStaticJS(t, partsJSPrelude+`
var req = {textContent: ''}, onHand = fakeEl(null), input;
var tr = {getAttribute: function (a) { return a === 'data-qty-per' ? '2' : '5'; },
  querySelector: function (s) { return s === '.build-required' ? req : onHand; }};
var qty = fakeEl('build-qty', {value: '3', addEventListener: function (type, fn) { input = fn; }});
document.querySelectorAll = function (s) { return s === '#build-components tbody tr' ? [tr] : []; };
`, []string{"static/parts/build.js"}, `
fire('DOMContentLoaded');
if (input) input();
var out = {Required: req.textContent, Short: onHand.classList.contains('text-danger')};
qty.value = ''; if (input) input();
out.Cleared = req.textContent; out.After = onHand.classList.contains('text-danger');
process.stdout.write(JSON.stringify(out));`, &got)
	if got.Required != "6.00" || !got.Short || got.Cleared != "—" || got.After {
		t.Errorf("build: %+v", got)
	}
}

// Build Cost copy and the New Part number hint load from static files (#571).
func TestBuildCostAndNextNumberScripts(t *testing.T) {
	requireTemplate(t, "templates/parts/part_build_cost.html", "data-build-cost-copy", `src="/static/parts/build_cost.js?v={{.AppVersion}}"`)
	requireTemplate(t, "templates/parts/part_edit.html", "data-next-number", `src="/static/parts/next_number.js?v={{.AppVersion}}"`)
	var got struct {
		Args, Hint, URL string
	}
	runStaticJS(t, partsJSPrelude+`
var args = '', url = '', hint = {textContent: ''};
globalThis.copyTableTSV = function (table, btn, header) { args = table + '|' + btn + '|' + header.length; };
document.querySelector = function (s) { return s === '[data-build-cost-copy]' ? {id: 'copy-build-cost'} : s === '[data-next-number]' ? hint : null; };
globalThis.fetch = function (u) { url = u; return Promise.resolve({json: function () { return Promise.resolve({suggestion: '1234'}); }}); };
`, []string{"static/parts/build_cost.js", "static/parts/next_number.js"}, `
fire('DOMContentLoaded');
await flush();
process.stdout.write(JSON.stringify({Args: args, Hint: hint.textContent, URL: url}));`, &got)
	if got.Args != "build-cost-table|copy-build-cost|7" || got.URL != "/api/parts/next-number" || got.Hint != "Next available base number: 1234" {
		t.Errorf("got %+v", got)
	}
}

// The price history chart reads its points from page-data (#571).
func TestPriceHistoryReadsPageData(t *testing.T) {
	for _, page := range []string{"part_price_history", "part_detail"} {
		requireTemplate(t, "templates/parts/"+page+".html", `<script type="application/json" id="page-data">{"priceHistory": {{.PriceDataJSON}}}</script>`,
			"data-price-history", `src="/static/parts/price_history.js?v={{.AppVersion}}"`)
	}
	data := coreLayoutFakeData(map[string]any{"ActiveTab": "parts", "ActiveDetailTab": "price-history", "Part": parts.Part{ID: 3005},
		"HasData": true, "PriceDataJSON": template.JS(`[{"date":"2026-01-02","supplier":"A \u003c\u0026\" B","cost":1}]`)})
	got := pageData(t, executeKeyed(t, "layout:parts/part_price_history.html", "layout", data))
	if pts, _ := got["priceHistory"].([]any); len(pts) != 1 || pts[0].(map[string]any)["supplier"] != `A <&" B` {
		t.Errorf("priceHistory = %v", got["priceHistory"])
	}

	var drawn []string
	runStaticJS(t, partsJSPrelude+`
var chart = {innerHTML: 'old'};
document.querySelectorAll = function (s) { return s === '[data-price-history]' ? [chart] : []; };
fakeEl('page-data', {textContent: '{"priceHistory":[]}'});
`, []string{"static/parts/price_history.js"}, `
fire('DOMContentLoaded');
process.stdout.write(JSON.stringify([chart.innerHTML]));`, &drawn)
	if len(drawn) != 1 || drawn[0] != "" {
		t.Errorf("chart not rendered from page-data: %q", drawn)
	}
}
