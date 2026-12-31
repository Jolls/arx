package main

import (
	"regexp"
	"strings"
	"testing"

	"arx/internal/purchasing"
)

// TestPOScriptHooks pins the ids, names and attributes the PO page scripts read (#571).
func TestPOScriptHooks(t *testing.T) {
	for path, want := range map[string][]string{
		"templates/pos/po_edit.html": {`id="po-form"`, `id="new-line-tpl"`, `id="line-items-tbody"`, `id="total-cost-display"`,
			`id="tax1"`, `id="shipping_cost"`, `id="misc_cost"`, `id="supplier_contact_id"`, `id="receiver_contact_id"`,
			`id="supplier_phone_number"`, `id="receiver_phone"`, `data-cnid="{{.ID}}"`, `name="new_pol[IDX][POLItem]"`},
		"templates/pos/po_detail.html": {`id="suggest-banner"`, `id="importFileModal"`, `id="importPartID"`, `id="importModalPN"`,
			`id="importFileList"`, `id="importSubmitBtn"`, `id="copy-bulk-order-btn"`, `id="po-line-items-table"`, `name="note"`,
			`name="recv[{{.ID}}]"`, `data-qty="{{.Qty}}"`, `data-received="{{.ReceivedQty}}"`},
		"templates/pos/po_print.html": {`data-folder="{{.POFolderPath}}"`, `id="folder-hint"`},
	} {
		requireTemplate(t, path, want...)
	}
}

// The PO pages opt in to their scripts by data-* (#571).
func TestPOPageHooks(t *testing.T) {
	requireTemplate(t, "templates/pos/pos.html", "data-export-csv>")
	const convert = `data-confirm="Create a PO from this quote and close out the RFQ?"`
	requireTemplate(t, "templates/pos/rfq_compare.html", convert)
	requireTemplate(t, "templates/pos/po_detail.html", convert, `data-confirm="Decline this RFQ?"`,
		`{{if .Confirm}} data-confirm="Change PO status to {{.Label}}?"{{end}}`, `data-prompt-note="Reason for rejection (optional):"`,
		`data-bs-dismiss="alert"`, "data-receive-all", `data-import-part="{{derefInt .PartID}}" data-part-number="{{.PartNumberSnapshot}}"`,
		`src="/static/pos/po_detail.js?v={{.AppVersion}}"`)
	requireTemplate(t, "templates/pos/po_edit.html", `data-po-contact="supplier"`, `data-po-contact="receiver"`, "data-po-add-line",
		`data-po-remove-line="{{.ID}}"`, `src="/static/pos/po_edit.js?v={{.AppVersion}}"`)
	requireTemplate(t, "templates/pos/po_print.html", `data-print-po data-po-number="{{.PO.Number}}"`,
		`<script src="/static/pos/po_print.js"></script>`)

	lines := []purchasing.POLine{{ID: 7101, Qty: d(1), UnitCost: d(1)}, {ID: 7102, Qty: d(1), UnitCost: d(1)}}
	edit := func(data map[string]any) string {
		out := executeKeyed(t, "layout:pos/po_edit.html", "layout", coreLayoutFakeData(data))
		return regexp.MustCompile(`<form id="po-form"[^>]*>`).FindString(out)
	}
	po := edit(map[string]any{"ActiveTab": "pos", "SectionTab": "pos", "BuyNotes": map[int]string{}, "PO": purchasing.PO{Number: "5002"}, "POItems": lines})
	requireContains(t, "PO form", po, `data-po-edit data-next-index="2"`, "data-require-receiver")
	rfq := edit(map[string]any{"ActiveTab": "pos", "SectionTab": "rfqs", "IsNew": true, "IsRFQ": true, "PO": purchasing.PO{}})
	requireContains(t, "RFQ form", rfq, `data-po-edit data-next-index="0"`)
	if strings.Contains(rfq, "data-require-receiver") {
		t.Errorf("an RFQ must not require a receiver: %s", rfq)
	}
	detail := executeKeyed(t, "layout:pos/po_detail.html", "layout", coreLayoutFakeData(map[string]any{"ActiveTab": "pos",
		"SectionTab": "pos", "PO": purchasing.PO{Number: "5002", Status: "sent"}, "POItems": lines, "LineTotal": d(2), "BulkOrderDelimiter": "tab"}))
	requireContains(t, "PO detail", detail, `data-bulk-order-delimiter="tab"`)
}

// The PO detail script: reject note, Receive All, import modal and Copy for Ordering (#571).
func TestPODetailScript(t *testing.T) {
	var got struct {
		Asked                        []string
		Cancelled, Submitted, Plain  bool
		Note, Bulk, URL, PartID, PN  string
		Recv                         []string
		Sent                         int
		List                         string
		DisabledBefore, EnabledAfter bool
	}
	runStaticJS(t, partsJSPrelude+`
var bulk = '', url = '', asked = [], answer = null, sent = 0;
globalThis.escHtml = function (s) { return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/"/g, '&quot;'); };
globalThis.copyBulkOrderList = function (table, btn, sep) { bulk = table + '|' + btn + '|' + sep; };
globalThis.prompt = function (m) { asked.push(m); return answer; };
globalThis.bootstrap = {Modal: {getOrCreateInstance: function () { return {show: function () {}}; }}};
globalThis.fetch = function (u) { url = u; return Promise.resolve({json: function () { return Promise.resolve([{id: 9, base_name: 'a<b>.pdf'}]); }}); };
document.querySelector = function (s) { return s === '[data-bulk-order-delimiter]' ? {dataset: {bulkOrderDelimiter: 'tab'}} : null; };
var partID = fakeEl('importPartID'), pn = fakeEl('importModalPN'), submit = fakeEl('importSubmitBtn'), list = fakeEl('importFileList');
fakeEl('importFileModal');
`, []string{"static/pos/po_detail.js"}, `
fire('DOMContentLoaded');
var out = {Bulk: bulk};
var note = {value: ''};
function reject(dataset) { var e = ev({dataset: dataset, elements: {note: note}}); fire('submit', e); return e.defaultPrevented; }
out.Cancelled = reject({promptNote: 'Why?'});
answer = 'too dear';
out.Submitted = !reject({promptNote: 'Why?'}); out.Note = note.value;
out.Plain = !reject({}); out.Asked = asked;
var inputs = [{dataset: {qty: '4', received: '1.5'}}, {dataset: {qty: '2', received: '2'}}, {dataset: {qty: '1', received: '3'}}];
var form = {querySelectorAll: function () { return inputs; }, submit: function () { sent++; }};
click('[data-receive-all]', {closest: function () { return form; }});
out.Recv = inputs.map(function (i) { return String(i.value); }); out.Sent = sent;
click('[data-import-part]', {dataset: {importPart: '3005', partNumber: 'ASM-1'}});
await flush();
out.URL = url; out.PartID = partID.value; out.PN = pn.textContent; out.List = list.innerHTML; out.DisabledBefore = submit.disabled;
fire('change', ev({closest: function (s) { return s === '#importFileList' ? list : null; }}));
out.EnabledAfter = !submit.disabled;
process.stdout.write(JSON.stringify(out));`, &got)

	if got.Bulk != "po-line-items-table|copy-bulk-order-btn|tab" {
		t.Errorf("copy for ordering: %q", got.Bulk)
	}
	if !got.Cancelled || !got.Submitted || !got.Plain || got.Note != "too dear" || strings.Join(got.Asked, "|") != "Why?|Why?" {
		t.Errorf("reject note: %+v", got)
	}
	if strings.Join(got.Recv, "|") != "2.5||" || got.Sent != 1 {
		t.Errorf("receive all: %q, submitted %d times", got.Recv, got.Sent)
	}
	if got.URL != "/api/part/3005/local-attachments" || got.PartID != "3005" || got.PN != "ASM-1" {
		t.Errorf("import modal: %+v", got)
	}
	if !strings.Contains(got.List, `value="9"`) || !strings.Contains(got.List, "a&lt;b>.pdf") || strings.Contains(got.List, "onchange") {
		t.Errorf("import file list: %s", got.List)
	}
	if !got.DisabledBefore || !got.EnabledAfter {
		t.Errorf("import button: disabled %v, then enabled %v", got.DisabledBefore, got.EnabledAfter)
	}
}

// poEditDOM fakes the PO form, its line table and the supplier contact select.
const poEditDOM = `
var added = [], appended = [], warned = 0, onWin = {}, onForm = {};
globalThis.addEventListener = function (type, fn) { onWin[type] = fn; };
function cell() { return {value: '', focus: function () {}}; }
function line(qty, cost) { return {querySelector: function (s) { return {value: s.indexOf('POLQty') > 0 ? qty : cost}; }}; }
var form = fakeEl('po-form', {dataset: {nextIndex: '2', requireReceiver: ''}, firstChild: null,
  addEventListener: function (type, fn) { (onForm[type] = onForm[type] || []).push(fn); },
  appendChild: function (el) { appended.push(el); }, insertBefore: function (el) { els[el.id] = el; }});
document.querySelector = function (s) { return s === '[data-po-edit]' ? form : null; };
document.querySelectorAll = function (s) {
  return s.indexOf('POLItem') > 0 ? [{value: '2'}, {value: '7'}] : s.indexOf('#line-items-tbody') === 0 ? [line('4', '2.5'), line('1', '3')] : [];
};
document.createElement = function () { return {scrollIntoView: function () { warned++; }}; };
var onBody = {};
fakeEl('line-items-tbody', {addEventListener: function (type, fn) { (onBody[type] = onBody[type] || []).push(fn); }, appendChild: function (r) { added.push(r); this.lastElementChild = r; }});
fakeEl('new-line-tpl', {content: {cloneNode: function () {
  var names = [{name: 'new_pol[IDX][POLItem]'}], inputs = {};
  return {names: names, inputs: inputs, querySelectorAll: function () { return names; },
    querySelector: function (s) { return inputs[s] || (inputs[s] = cell()); }};
}}});
['tax1', 'shipping_cost', 'misc_cost'].forEach(function (id) { fakeEl(id, {value: '1', addEventListener: function () {}}); });
var total = fakeEl('total-cost-display');
['supplier_name', 'receiver_name'].forEach(function (id) { fakeEl(id, {addEventListener: function () {}}); });
var supplierID = fakeEl('supplier_id', {value: '1001'}), receiverID = fakeEl('receiver_id');
var contactID = fakeEl('supplier_contact_id'), phone = fakeEl('supplier_phone_number'), city = fakeEl('supplier_city');
function leaving() { var e = ev({}); onWin.beforeunload(e); return e.defaultPrevented; }
function submit() { var e = ev(form); onForm.submit.forEach(function (f) { f.call(form, e); }); return !e.defaultPrevented; }
`

// The PO form script: lines, total, contact fill, unsaved warning and required companies (#571).
func TestPOEditScript(t *testing.T) {
	var got struct {
		Total, Name, Item, Deleted, DeleteName, Contact, Phone, City, Banner string
		CleanAtLoad, DirtyAfterRemove, NewRemoved, RowMarked, Disabled       bool
		Blocked, Invalid, RFQSaved, Saved, CleanAfterSave                    bool
	}
	runStaticJS(t, partsJSPrelude+poEditDOM, []string{"static/pos/po_edit.js"}, `
fire('DOMContentLoaded');
var out = {Total: total.textContent, CleanAtLoad: !leaving()};
var removed = 0;
click('[data-po-remove-line]', {dataset: {poRemoveLine: ''}, closest: function () { return {remove: function () { removed++; }}; }});
out.NewRemoved = removed === 1 && !appended.length; out.DirtyAfterRemove = leaving();
click('[data-po-add-line]', {});
var n = added[0] || {names: [{}], inputs: {}};
out.Name = n.names[0].name; out.Item = String((n.inputs['[name$="[POLItem]"]'] || {}).value);
var row = fakeEl(null), del = {dataset: {poRemoveLine: '41'}, closest: function (s) { return s === 'tr' ? row : form; }};
click('[data-po-remove-line]', del);
out.Deleted = (appended[0] || {}).value; out.DeleteName = (appended[0] || {}).name;
out.RowMarked = row.classList.contains('line-removed'); out.Disabled = !!del.disabled;
var sel = {dataset: {poContact: 'supplier'}, selectedIndex: 0, options: [{value: 'Sam', dataset: {cnid: '4001', phone: '555', city: 'Kent'}}]};
fire('change', ev({closest: function (s) { return s === '[data-po-contact]' ? sel : null; }}));
out.Contact = contactID.value; out.Phone = phone.value; out.City = city.value;
out.Blocked = !submit(); out.Invalid = els.receiver_name.classList.contains('is-invalid');
out.Banner = (els['typeahead-error-banner'] || {}).textContent;
delete form.dataset.requireReceiver; out.RFQSaved = submit();
form.dataset.requireReceiver = ''; receiverID.value = '1002';
out.Saved = submit(); out.CleanAfterSave = !leaving();
process.stdout.write(JSON.stringify(out));`, &got)

	if got.Total != "$16.00" || !got.CleanAtLoad {
		t.Errorf("load: total %q, clean %v", got.Total, got.CleanAtLoad)
	}
	if got.Name != "new_pol[2][POLItem]" || got.Item != "8" {
		t.Errorf("add line: name %q item %q", got.Name, got.Item)
	}
	if !got.NewRemoved || !got.DirtyAfterRemove {
		t.Errorf("remove new line: %+v", got)
	}
	if got.Deleted != "41" || got.DeleteName != "delete_pol[]" || !got.RowMarked || !got.Disabled {
		t.Errorf("remove saved line: %+v", got)
	}
	if got.Contact != "4001" || got.Phone != "555" || got.City != "Kent" {
		t.Errorf("contact fill: %+v", got)
	}
	if !got.Blocked || !got.Invalid || !strings.HasPrefix(got.Banner, "Receiver: please select") {
		t.Errorf("missing receiver: %+v", got)
	}
	if !got.RFQSaved || !got.Saved || !got.CleanAfterSave {
		t.Errorf("submit: %+v", got)
	}
}

// Picking a part sets the line's note, or removes it; so does unlinking the part by typing (#691).
func TestPOEditBuyNote(t *testing.T) {
	requireTemplate(t, "templates/pos/po_edit.html", "data-po-buy-note>")
	var got []string
	runStaticJS(t, partsJSPrelude+poEditDOM, []string{"static/pos/po_edit.js"}, `
fire('DOMContentLoaded');
globalThis.fetch = function () { return new Promise(function () {}); };
var note = fakeEl(null), out = [], cells = {};
note.classList.add('d-none');
var row = {querySelector: function (s) { return s === '[data-po-buy-note]' ? note : cells[s] || (cells[s] = cell()); }};
function pick(text) { onBody['typeahead:select'].forEach(function (f) {
  f({target: {closest: function () { return row; }}, detail: {item: {pnid: 7, part_number: 'P', buy_note: text}}}); }); }
function type(name) { onBody.input.forEach(function (f) { f({target: {name: 'pol[1][' + name + ']', closest: function () { return row; }}}); }); }
function state() { out.push(note.classList.contains('d-none') ? '-' : note.textContent); }
pick('not bought'); state();
pick(''); state();
pick('not bought'); type('POLDesc'); type('POLQty'); state();
type('POLPNPartNumber'); state();
pick('not bought'); type('POLPNID'); state();
process.stdout.write(JSON.stringify(out));`, &got)
	if want := "not bought,-,not bought,-,-"; strings.Join(got, ",") != want {
		t.Errorf("notes %q, want %q", got, want)
	}
}

// The print button copies the folder path, marks the PO printed, opens its folder and prints (#571).
func TestPOPrintScript(t *testing.T) {
	var got struct {
		Copied, Hint string
		Posts        []string
		Printed      int
	}
	runStaticJS(t, partsJSPrelude+`
var copied = '', posts = [], printed = 0;
globalThis.Copy = {copyText: function (s) { copied = s; return Promise.resolve(true); }};
globalThis.print = function () { printed++; };
globalThis.fetch = function (u, o) { posts.push(u); return Promise.resolve({}); };
var hint = fakeEl('folder-hint');
`, []string{"static/pos/po_print.js"}, `
click('[data-print-po]', {dataset: {folder: 'P:/PO/5002', poNumber: '5002'}});
await flush();
process.stdout.write(JSON.stringify({Copied: copied, Hint: hint.innerHTML, Posts: posts, Printed: printed}));`, &got)
	if got.Copied != "P:/PO/5002" || !strings.Contains(got.Hint, "Folder path copied") || got.Printed != 1 {
		t.Errorf("print: %+v", got)
	}
	if strings.Join(got.Posts, " ") != "/po/5002/mark-printed /po/5002/open-folder" {
		t.Errorf("posts: %q", got.Posts)
	}
}
