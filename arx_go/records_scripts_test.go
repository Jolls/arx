package main

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"arx/internal/records"
)

// TestRecordScriptHooks pins the ids, names and classes the record page scripts read (#571).
func TestRecordScriptHooks(t *testing.T) {
	for path, want := range map[string][]string{
		"templates/records/form_def_edit.html": {`id="steps-table"`, `id="steps-form"`, `id="step_order"`, `id="new-row-tpl"`,
			`name="new_row[IDX][parameter]"`, `data-step-id="{{.ID}}"`, `data-step-id=""`, `drag-handle`, `Sortable.min.js`},
		"templates/records/records_index.html": {`id="records-table"`, `id="bulk-lock-form"`, `id="bulk-actions"`,
			`class="selected-count"`, `id="select-all"`, `{{template "filter_row" (filterRow "records_index" .TypeOptions)}}`},
		"templates/records/record_edit.html": {`id="edit-form"`, `id="draft-indicator"`, `id="build-panel-toggle"`,
			`id="build-panel"`, `id="build-panel-flag"`, `build-lot-pick`, `build-qty-input`, `name="record_date"`,
			`name="record_type"`, `name="instrument_type"`, `name="next_due_date"`, `name="notes"`, `name="lot_note"`},
		"templates/records/record_new.html": {`id="serial_number"`, `id="bom_pnid"`, `id="sn_existing_badge"`,
			`id="sn_pattern_badge"`, `name="suggested_serial_number"`},
		"templates/records/test_report.html": {`id="copy-report"`},
	} {
		requireTemplate(t, path, want...)
	}
}

// The record pages opt in to their scripts by data-* (#571).
func TestRecordPageHooks(t *testing.T) {
	requireTemplate(t, "templates/records/records_show.html",
		`data-confirm="Update this record to the latest form definition? This refreshes the spec/parameter snapshot and re-evaluates pass/fail against the current limits."`,
		`data-confirm="Approve this record? Once approved, only a TR reviewer can unlock it."`,
		`data-confirm="Create a duplicate of this record (same SN) for re-testing?"`)
	requireTemplate(t, "templates/records/records_index.html", `data-confirm="Mark selected records complete?"`,
		"data-record-select", `<script src="/static/records/bulk_lock.js?v={{.AppVersion}}"></script>`)
	requireTemplate(t, "templates/records/form_def_edit.html",
		`data-form-def-edit data-form-id="{{.Form.ID}}" data-csrf-token="{{.CSRFToken}}"`,
		`data-step-archive="{{.ID}}" data-archived="0"`, `data-step-archive="{{.ID}}" data-archived="1"`, "data-step-add",
		`<script src="/static/records/form_def_edit.js?v={{.AppVersion}}"></script>`)
	requireTemplate(t, "templates/records/record_new.html", `data-record-new data-form-id="{{.Form.ID}}"`,
		`<script src="/static/records/record_new.js?v={{.AppVersion}}"></script>`)
	requireTemplate(t, "templates/records/record_print.html", "data-print>", `<script src="/static/records/record_print.js"></script>`)
	requireTemplate(t, "templates/records/test_report.html", "data-report-copy",
		`<script src="/static/records/test_report.js?v={{.AppVersion}}"></script>`)

	// The edit page loads its script before the paste scripts, as the inline blocks did.
	src := readTemplate(t, "templates/records/record_edit.html")
	at := -1
	for _, w := range []string{`id="page-data"`, "/static/records/record_edit.js?v=", "/static/shared/clipboard_paste.js",
		"/static/records/paste_result_image.js"} {
		i := strings.Index(src, w)
		if i <= at {
			t.Errorf("record_edit.html: %s missing or out of order", w)
		}
		at = i
	}
	out := executeKeyed(t, "layout:records/record_edit.html", "layout", coreLayoutFakeData(map[string]any{"ActiveTab": "records",
		"Form": records.TestForm{}, "Record": records.Record{ID: 7001}, "CSRFToken": "tok", "StepCtx": stepPageCtx{}}))
	requireContains(t, "record edit", out, `data-record-edit data-record-id="7001" data-csrf-token="tok"`)
	m := regexp.MustCompile(`(?s)<script type="application/json" id="page-data">(.*?)</script>`).FindStringSubmatch(out)
	var data struct{ StepCtx map[string]any }
	if m == nil || json.Unmarshal([]byte(m[1]), &data) != nil || data.StepCtx == nil {
		t.Errorf("record edit page-data: %q", m)
	}
}

// recordsJSPrelude adds elements that take listeners.
const recordsJSPrelude = partsJSPrelude + `
function liveEl(id, props) {
  var e = fakeEl(id, props), on = {};
  e.addEventListener = function (t, f) { (on[t] = on[t] || []).push(f); };
  e.emit = function (t, v) { (on[t] || []).forEach(function (f) { f.call(e, v); }); };
  return e;
}
`

// The definition editor script: step order, archive confirm and add row (#571).
func TestFormDefEditScript(t *testing.T) {
	var got struct {
		Editor struct {
			FormID int    `json:"formId"`
			Csrf   string `json:"csrf"`
		}
		Handle, Order  string
		Asked, Posts   []string
		Names, StepIDs []string
		Focused        int
	}
	runStaticJS(t, recordsJSPrelude+`
var handle = '', asked = [], answer = false, posts = [], added = [], focused = 0;
globalThis.confirm = function (m) { asked.push(m); return answer; };
globalThis.Sortable = {create: function (b, o) { handle = o.handle; }};
var form = liveEl('steps-form', {dataset: {formId: '6001', csrfToken: 'tok'}});
var order = fakeEl('step_order');
var tbody = {querySelectorAll: function () { return [{dataset: {stepId: '6102'}}, {dataset: {stepId: '6101'}}]; },
  appendChild: function (c) { added.push(c); this.lastElementChild = {querySelector: function () { return {focus: function () { focused++; }}; }}; }};
document.querySelector = function (s) { return s === '[data-form-def-edit]' ? form : s === '#steps-table tbody' ? tbody : null; };
document.createElement = function () { return {submit: function () { posts.push(this.method + ' ' + this.action + ' ' + this.innerHTML); }}; };
document.body = {appendChild: function () {}};
fakeEl('new-row-tpl', {content: {cloneNode: function () {
  var tr = {dataset: {}, querySelector: function () { return {}; }}, input = {name: 'new_row[IDX][parameter]'};
  return {tr: tr, input: input, querySelector: function () { return tr; }, querySelectorAll: function () { return [input]; }};
}}});
`, []string{"static/records/form_def_edit.js"}, `
form.emit('submit', {});
click('[data-step-archive]', {dataset: {stepArchive: '6104', archived: '0'}});
answer = true;
click('[data-step-archive]', {dataset: {stepArchive: '6104', archived: '0'}});
click('[data-step-archive]', {dataset: {stepArchive: '6101', archived: '1'}});
click('[data-step-add]', {});
click('[data-step-add]', {});
process.stdout.write(JSON.stringify({Editor: globalThis.STEP_EDITOR || {}, Handle: handle, Order: order.value, Asked: asked, Posts: posts,
  Names: added.map(function (c) { return c.input.name; }), StepIDs: added.map(function (c) { return c.tr.dataset.stepId; }), Focused: focused}));`, &got)

	if got.Editor.FormID != 6001 || got.Editor.Csrf != "tok" || got.Handle != ".drag-handle" || got.Order != "6102,6101" {
		t.Errorf("load and submit: %+v", got)
	}
	const tail = " this step? Any unsaved edits on this page will be lost."
	if strings.Join(got.Asked, "|") != "Unarchive"+tail+"|Unarchive"+tail+"|Archive"+tail {
		t.Errorf("asked: %q", got.Asked)
	}
	post := func(id, archived string) string {
		return `POST /forms/6001/tests/` + id + `/archive <input type="hidden" name="csrf_token" value="tok">` +
			`<input type="hidden" name="archived" value="` + archived + `">`
	}
	if strings.Join(got.Posts, "|") != post("6104", "0")+"|"+post("6101", "1") {
		t.Errorf("posts: %q", got.Posts)
	}
	if strings.Join(got.Names, "|") != "new_row[0][parameter]|new_row[1][parameter]" ||
		strings.Join(got.StepIDs, "|") != "new_0|new_1" || got.Focused != 2 {
		t.Errorf("add row: %+v", got)
	}
}

// The records list script: select column, select-all over every filtered row and the posted ids (#571).
func TestBulkLockScript(t *testing.T) {
	var got struct {
		Shown, FormShown, BarHidden, BarShown, Hidden, Rechecked bool
		Count                                                    int
		IDs                                                      []string
	}
	runStaticJS(t, recordsJSPrelude+`
var rows = [{value: '7001', checked: false}], inputs = [];
var table = liveEl('records-table', {querySelectorAll: function () { return rows; }});
var status = liveEl('status-filter', {value: 'wip'});
var lock = liveEl('bulk-lock-form', {querySelectorAll: function () { return inputs.slice(); },
  appendChild: function (i) { i.remove = function () { inputs.splice(inputs.indexOf(i), 1); }; inputs.push(i); }});
var bar = fakeEl('bulk-actions'), all = fakeEl('select-all'), count = fakeEl(null);
globalThis.currentFilteredRows = [{id: 7001}, {id: 7010}];
document.querySelector = function (s) { return s === '[data-record-select]' ? table : null; };
document.querySelectorAll = function (s) { return s === '.selected-count' ? [count] : []; };
document.createElement = function () { return {}; };
`, []string{"static/records/bulk_lock.js"}, `
var out = {Shown: table.classList.contains('show-select'), FormShown: !lock.classList.contains('d-none'), BarHidden: bar.classList.contains('d-none')};
table.emit('change', {target: {id: 'select-all', checked: true, classList: {contains: function () { return false; }}}});
out.Count = Number(count.textContent); out.BarShown = !bar.classList.contains('d-none');
lock.emit('submit', {}); lock.emit('submit', {});
out.IDs = inputs.map(function (i) { return i.name + '=' + i.value; });
rows = [{value: '7010', checked: false}];
if (window.onRowsRendered) window.onRowsRendered();
out.Rechecked = rows[0].checked && all.checked;
status.value = ''; status.emit('change', {});
out.Hidden = !table.classList.contains('show-select') && bar.classList.contains('d-none') && count.textContent === 0;
process.stdout.write(JSON.stringify(out));`, &got)

	if !got.Shown || !got.FormShown || !got.BarHidden || got.Count != 2 || !got.BarShown || !got.Rechecked || !got.Hidden {
		t.Errorf("selection: %+v", got)
	}
	if strings.Join(got.IDs, "|") != "record_ids[]=7001|record_ids[]=7010" {
		t.Errorf("posted ids: %q", got.IDs)
	}
}

// loadInOrder is JS that runs static files one at a time, as a page's script tags do. runStaticJS joins its files
// into one script, which hoists a later file's functions above an earlier file's code.
func loadInOrder(t *testing.T, files ...string) string {
	t.Helper()
	var srcs []string
	for _, f := range files {
		srcs = append(srcs, readStatic(t, f))
	}
	b, err := json.Marshal(srcs)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + ".forEach(function (src) { require('vm').runInThisContext(src); });\n"
}

// Clicking the header's select-all box selects every filtered row and doesn't sort the table (#603). The click
// reaches the header's sort listener before the box's change event, as in a browser.
func TestSelectAllHeaderClick(t *testing.T) {
	var got struct {
		Checked, SortedByBox, SortedByName bool
		Count                              int
	}
	runStaticJS(t, recordsJSPrelude+`
globalThis.fetch = function () { return Promise.resolve({ok: true, json: function () { return Promise.resolve([{id: 7001, sn: 'a'}, {id: 7010, sn: 'b'}]); }}); };
globalThis.escHtml = String;
console.log = function () {}; // list.js logs timings to stdout
globalThis.location = {pathname: '/', search: '', hash: ''};
var boxes = [];
var tbody = {querySelectorAll: function () { return []; },
  set innerHTML(h) { boxes = (h.match(/value="\d+"/g) || []).map(function (v) { return {value: v.slice(7, -1), checked: false}; }); }};
var ths = [liveEl(null), liveEl(null)];
var table = liveEl('records-table', {dataset: {rowsUrl: '/api/forms/6001/records/rows'}, querySelector: function () { return tbody; },
  querySelectorAll: function (s) { return s === '.row-select' ? boxes : ths; }});
liveEl('status-filter', {value: 'wip'});
var all = fakeEl('select-all', {id: 'select-all', checked: false, closest: function (s) { return s === 'input' ? all : null; }}), count = fakeEl(null);
document.querySelector = function (s) {
  return s === '[data-record-select]' || s === 'table[data-rows-url]' ? table : s === 'tr.filter-row' ? {} : null;
};
document.querySelectorAll = function (s) { return s === '.selected-count' ? [count] : []; };
`, nil, loadInOrder(t, "static/records/bulk_lock.js", "static/shared/list.js", "static/shared/columns.js")+`
loadListRows(); await flush();
all.checked = true;
ths[0].emit('click', {target: all});
var out = {SortedByBox: sortCol !== null};
table.emit('change', {target: all});
out.Checked = all.checked && boxes.length === 2 && boxes.every(function (b) { return b.checked; });
out.Count = Number(count.textContent);
ths[1].emit('click', {target: {closest: function () { return null; }}});
out.SortedByName = sortCol === 1;
process.stdout.write(JSON.stringify(out));`, &got)

	if !got.Checked || got.Count != 2 || got.SortedByBox || !got.SortedByName {
		t.Errorf("select all: %+v", got)
	}
}

// recordEditDOM fakes the edit form, the build panel and localStorage holding a saved draft.
const recordEditDOM = `
var store = {'arx-record-draft-7001': '{"_saved":"2026-01-02T03:04:05Z","result_6101":"9"}'}, intervals = [], banner = null, removed = 0;
globalThis.localStorage = {getItem: function (k) { return store[k] || null; }, setItem: function (k, v) { store[k] = v; },
  removeItem: function (k) { delete store[k]; }};
globalThis.setInterval = function (fn, ms) { intervals.push({fn: fn, ms: ms}); };
var form = liveEl('edit-form', {dataset: {recordId: '7001', csrfToken: 'edit-tok'}, insertAdjacentElement: function (p, b) { banner = b; }});
fakeEl('page-data', {textContent: '{"stepCtx":{"form_id":6001}}'});
var indicator = fakeEl('draft-indicator'), restore = liveEl('draft-restore'), discard = liveEl('draft-discard');
var focused = '';
function field(name, value) { return {name: name, value: value, matches: function () { return true; },
  focus: function () { focused = name; }, dispatchEvent: function () {}}; }
var result = field('result_6101', '5'), comment = field('comment_6101', 'ok');
document.querySelector = function (s) {
  return s === '[data-record-edit]' ? form : s === '#edit-form [name="result_6101"]' ? result : null;
};
document.querySelectorAll = function (s) {
  return s.indexOf('form-control:not') > 0 ? [result, comment] : s.indexOf('name^=') > 0 ? [result, comment] : [];
};
document.createElement = function () { return {remove: function () { removed++; }}; };
var toggle = liveEl('build-panel-toggle'), pick = {disabled: true};
var panel = fakeEl('build-panel', {style: {display: 'none'}, querySelectorAll: function () { return [pick]; }});
var flag = fakeEl('build-panel-flag', {disabled: true});
`

// The record edit script: page globals, Enter focus, drafts and the build panel (#571).
func TestRecordEditScript(t *testing.T) {
	var got struct {
		Token, Banner, Focused, Restored, Saved    string
		FormID, Interval                           int
		Kept, Prevented, Opened, Closed, Discarded bool
		ClearedOnSubmit                            bool
	}
	runStaticJS(t, recordsJSPrelude+`globalThis.location = {search: ''};`+recordEditDOM, []string{"static/records/record_edit.js"}, `
var out = {Token: globalThis.PASTE_RESULT_CSRF_TOKEN, FormID: (globalThis.STEP_CTX || {}).form_id,
  Banner: banner ? banner.innerHTML : '', Kept: result.value === '5'};
var e = ev(result); e.key = 'Enter'; fire('keydown', e); out.Prevented = e.defaultPrevented; out.Focused = focused;
restore.emit('click', {}); out.Restored = result.value;
toggle.emit('click', {}); out.Opened = panel.style.display === '' && !flag.disabled && !pick.disabled;
toggle.emit('click', {}); out.Closed = panel.style.display === 'none' && flag.disabled && pick.disabled;
if (intervals[0]) { intervals[0].fn(); out.Interval = intervals[0].ms; }
out.Saved = store['arx-record-draft-7001'];
discard.emit('click', {}); out.Discarded = !store['arx-record-draft-7001'] && removed === 2;
store['arx-record-draft-7001'] = 'x'; form.emit('submit', {}); out.ClearedOnSubmit = !store['arx-record-draft-7001'];
process.stdout.write(JSON.stringify(out));`, &got)

	if got.Token != "edit-tok" || got.FormID != 6001 {
		t.Errorf("globals: %+v", got)
	}
	if !strings.Contains(got.Banner, "Unsaved draft from ") || !got.Kept || got.Restored != "9" || !got.Discarded {
		t.Errorf("draft banner: %+v", got)
	}
	if !got.Prevented || got.Focused != "comment_6101" || !got.Opened || !got.Closed {
		t.Errorf("enter and build panel: %+v", got)
	}
	if got.Interval != 30000 || !strings.Contains(got.Saved, `"comment_6101":"ok"`) || !got.ClearedOnSubmit {
		t.Errorf("autosave: %+v", got)
	}

	var auto struct {
		Value, Note string
		Banner      bool
	}
	runStaticJS(t, recordsJSPrelude+`globalThis.location = {search: '?built=1'};`+recordEditDOM, []string{"static/records/record_edit.js"}, `
fire('DOMContentLoaded');
process.stdout.write(JSON.stringify({Value: result.value, Note: indicator.textContent, Banner: !!banner}));`, &auto)
	if auto.Value != "9" || auto.Note != "Restored your in-progress results" || auto.Banner {
		t.Errorf("?built=1: %+v", auto)
	}
}

// attachStepDOM puts an attach step ahead of result_6101 in the saved draft (#604, #606).
const attachStepDOM = `
var preview = fakeEl(null, {addEventListener: function () {}, querySelector: function () { return null; }});
var pdfHref = {setAttribute: function () {}}, pdf = fakeEl(null, {querySelector: function () { return pdfHref; }});
preview.classList.add('d-none'); pdf.classList.add('d-none');
var cell = {dataset: {resultInput: 'result_6100', partNumber: 'PN'}, querySelector: function (s) {
  return s === '[data-attach-preview]' ? preview : s === '[data-attach-pdf-link]' ? pdf : null; }};
var attach = field('result_6100', '');
attach.parentElement = {querySelector: function () { return cell; }};
var picker = {dataset: {currentVal: ''}}, baseQuery = document.querySelector;
document.querySelector = function (s) {
  return s === '#edit-form [name="result_6100"]' ? attach : s === '[data-query-spec][data-input-name="result_6101"]' ? picker : baseQuery(s);
};
function setDraft(file) { store['arx-record-draft-7001'] = JSON.stringify({_saved: '2026-01-02T03:04:05Z', result_6100: file, result_6101: '9'}); }
`

// recordEditFiles are the edit page's scripts in page order; img-hover.js comes later, from the layout.
var recordEditFiles = []string{"static/records/record_edit.js", "static/shared/clipboard_paste.js",
	"static/records/paste_result_image.js", "static/shared/img-hover.js"}

// The ?built=1 restore fills the fields after an attach step and keeps the draft; only an unreadable draft is
// dropped (#604).
func TestRecordEditAutoRestoreWithAttachStep(t *testing.T) {
	pageScripts := loadInOrder(t, recordEditFiles...) + "fire('DOMContentLoaded');"
	var got struct {
		Attach, Result     string
		Picker             string // app.js builds a query step's picker from this
		Kept, PreviewShown bool
	}
	runStaticJS(t, recordsJSPrelude+`globalThis.location = {search: '?built=1'};`+recordEditDOM+attachStepDOM, nil, `
setDraft('a.png');
`+pageScripts+`
process.stdout.write(JSON.stringify({Attach: attach.value, Result: result.value, Picker: picker.dataset.currentVal, Kept: !!store['arx-record-draft-7001'], PreviewShown: visible(preview)}));`, &got)
	if got.Attach != "a.png" || got.Result != "9" || got.Picker != "9" || !got.Kept || !got.PreviewShown {
		t.Errorf("restore: %+v", got)
	}

	var dropped bool
	runStaticJS(t, recordsJSPrelude+`globalThis.location = {search: '?built=1'};`+recordEditDOM+attachStepDOM, nil, `
store['arx-record-draft-7001'] = '{bad';
`+pageScripts+`
process.stdout.write(JSON.stringify(!store['arx-record-draft-7001']));`, &dropped)
	if !dropped {
		t.Error("unreadable draft kept")
	}
}

// Autosave leaves the stored draft alone until Restore or Discard is clicked (#605).
func TestRecordEditAutosaveWaitsForBanner(t *testing.T) {
	var got struct {
		Waiting, After, Note string
	}
	runStaticJS(t, recordsJSPrelude+`globalThis.location = {search: ''};`+recordEditDOM+`
form.insertAdjacentElement = function (p, b) { els[b.id] = b; b.remove = function () { delete els[b.id]; }; };
`, []string{"static/records/record_edit.js"}, `
intervals[0].fn();
var out = {Waiting: JSON.parse(store['arx-record-draft-7001']).result_6101, Note: indicator.textContent};
discard.emit('click', {}); intervals[0].fn();
out.After = JSON.parse(store['arx-record-draft-7001']).result_6101;
process.stdout.write(JSON.stringify(out));`, &got)
	if got.Waiting != "9" || got.After != "5" || !strings.Contains(got.Note, "Autosave paused") {
		t.Errorf("autosave: %+v", got)
	}
}

// An attach step restored empty shows neither link; a file shows the one for its type (#606).
func TestRestoredAttachLinks(t *testing.T) {
	var got []string
	runStaticJS(t, recordsJSPrelude+recordEditDOM+attachStepDOM, recordEditFiles[1:], `
var out = ['', 'a.png', 'a.pdf', ''].map(function (f) {
  applyPastedResultImage(cell, f);
  return [visible(preview) && 'image', visible(pdf) && 'pdf'].filter(Boolean).join('+');
});
process.stdout.write(JSON.stringify(out));`, &got)
	if strings.Join(got, "|") != "|image|pdf|" {
		t.Errorf("links: %q", got)
	}
}

// The new record script: units for the part, suggested serial and badges (#571).
func TestRecordNewScript(t *testing.T) {
	var got struct {
		URL, Suggested, Kept              string
		Existing, BadPattern, GoodPattern bool
		Items                             []string
	}
	runStaticJS(t, recordsJSPrelude+`
var url = '', items = [];
globalThis.Typeahead = {setItems: function (el, u) { items = u; }};
globalThis.fetch = function (u) { url = u; return Promise.resolve({ok: true, json: function () { return Promise.resolve({serials: ['FT-0002'], next: 'FT-0005'}); }}); };
var form = {dataset: {formId: '6002'}};
var sn = liveEl('serial_number', {value: 'FT-0001', dataset: {prefix: 'FT-', pad: '4'}});
var uut = liveEl('bom_pnid', {value: '3005'});
var existing = fakeEl('sn_existing_badge'), pattern = fakeEl('sn_pattern_badge'), suggested = {value: 'FT-0001'};
document.querySelector = function (s) { return s === '[data-record-new]' ? form : s === 'input[name="suggested_serial_number"]' ? suggested : null; };
`, []string{"static/records/record_new.js"}, `
fire('DOMContentLoaded'); await flush();
var out = {URL: url, Suggested: sn.value, Items: items};
sn.value = 'FT-0002'; sn.emit('input'); out.Existing = !existing.classList.contains('d-none'); out.GoodPattern = pattern.classList.contains('d-none');
sn.value = 'abc'; sn.emit('typeahead:select'); out.BadPattern = !pattern.classList.contains('d-none');
uut.emit('change'); await flush(); out.Kept = sn.value;
process.stdout.write(JSON.stringify(out));`, &got)

	if got.URL != "/forms/6002/records/new/units?bom_pnid=3005" || got.Suggested != "FT-0005" || got.Kept != "abc" {
		t.Errorf("units: %+v", got)
	}
	if !got.Existing || !got.GoodPattern || !got.BadPattern || strings.Join(got.Items, ",") != "FT-0002" {
		t.Errorf("badges: %+v", got)
	}
}

// The record print button prints (#571).
func TestRecordPrintScript(t *testing.T) {
	var got int
	runStaticJS(t, partsJSPrelude, []string{"static/records/record_print.js"}, `
var printed = 0;
globalThis.print = function () { printed++; };
click('[data-print]', {});
click('[data-other]', {});
process.stdout.write(JSON.stringify(printed));`, &got)
	if got != 1 {
		t.Errorf("print calls = %d, want 1", got)
	}
}

// Copy for Excel takes every filtered row in the default column order (#571).
func TestTestReportScript(t *testing.T) {
	var got string
	runStaticJS(t, recordsJSPrelude+`
var copied = '';
globalThis.Copy = {copyText: function (s) { copied = s; }};
var btn = liveEl('copy-report');
globalThis.currentFilteredRows = [{sn: 'a', snPN: 'b', date: 'c', resultDate: 'd', result: 'e', pf: 'f', comment: 'g'}, {sn: 'h'}];
document.querySelector = function (s) { return s === '[data-report-copy]' ? btn : null; };
`, []string{"static/records/test_report.js"}, `
fire('DOMContentLoaded'); btn.emit('click', {});
process.stdout.write(JSON.stringify(copied));`, &got)
	want := "Serial Number\tPart Number\tRecord Date\tResult Date\tResult\tP/F\tComment\na\tb\tc\td\te\tf\tg\nh\t\t\t\t\t\t"
	if got != want {
		t.Errorf("copied %q, want %q", got, want)
	}
}

// A new step row offers the same pf_type values as an existing row (#607).
func TestFormDefEditNewRowPFTypes(t *testing.T) {
	out := executeKeyed(t, "layout:records/form_def_edit.html", "layout", coreLayoutFakeData(map[string]any{
		"ActiveTab": "records", "Form": records.TestForm{}, "Steps": []*records.TestStep{{ID: 11}}}))
	option := regexp.MustCompile(`<option value="([^"]*)"`)
	want := []string{"", "range", "filled", "comment", "attach"}
	for _, name := range []string{"pf_type_11", "new_row[IDX][pf_type]"} {
		sel := regexp.MustCompile(`(?s)<select[^>]*name="` + regexp.QuoteMeta(name) + `"[^>]*>(.*?)</select>`).FindStringSubmatch(out)
		if sel == nil {
			t.Fatalf("no select %s", name)
		}
		var got []string
		for _, m := range option.FindAllStringSubmatch(sel[1], -1) {
			got = append(got, m[1])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s options = %q, want %q", name, got, want)
		}
	}
}
