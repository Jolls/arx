package main

import (
	"io/fs"
	"strings"
	"testing"
)

// treeSources is the shared JS plus tree.js (when present), so the builders are found before and
// after they move (#517).
func treeSources(t *testing.T) string {
	t.Helper()
	src := readAllSharedJS(t)
	if b, err := fs.ReadFile(staticFS, "static/shared/tree.js"); err == nil {
		src += "\n" + string(b)
	}
	return src
}

type treeRowSnap struct {
	Class, HTML string
	Data        map[string]string
}

// The sub-row builders keep their markup (minus inline onclick) through the move (#517).
func TestTreeRowBuilders(t *testing.T) {
	src := treeSources(t)
	var js string
	for _, f := range []string{"bomSourceBadge", "formatBOMQty", "formatBOMCost", "buildBOMSubRow", "buildLotSubRow", "buildRFQQuoteRow"} {
		js += jsFunc(t, src, f)
	}
	var got map[string]treeRowSnap
	runStaticJS(t, `
globalThis.document = {createElement: function () { return {className: '', dataset: {}, innerHTML: ''}; }};
function escHtml(s) { return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/"/g, '&quot;'); }
var BOM_SOURCE_BADGES = {po: '<b>po</b>'}, PO_STATUS_BADGES = {open: '<b>open</b>'};
`+js, nil, `
function snap(tr) { return {Class: tr.className, Data: tr.dataset, HTML: tr.innerHTML.replace(/ onclick="[^"]*"/g, '')}; }
var out = {
  bomParent: snap(buildBOMSubRow({ChildHasBOM: true, ComponentPartID: 55, PartNumber: 'P<1>', Description: 'D', Revision: 'B',
    Category: 'C', Qty: 2.5, LineUnitCost: 1.25, LineExtCost: 3.125, CostSource: 'po', AttachCount: 2, POLineCount: 3}, '1.2')),
  bomLeaf: snap(buildBOMSubRow({ChildHasBOM: false, ComponentPartID: 56, PartNumber: 'Q', Description: '', Revision: '',
    Category: '', Qty: 1234567, LineUnitCost: 0, LineExtCost: 0, CostSource: 'none', AttachCount: 0, POLineCount: 0}, '3.1.4')),
  lot: snap(buildLotSubRow({NodeType: 'lot', ID: 7, PartID: 5, Number: 'L-7', HasSources: true, IsVendorLot: true,
    VendorLot: 'V1', PartNumber: 'PN', PartDescription: 'desc', Qty: '4', Notes: 'n'}, '12')),
  lotCycle: snap(buildLotSubRow({NodeType: 'lot', ID: 12, PartID: 5, Number: 'L-12', HasSources: true, PartNumber: 'PN', Qty: '1'}, '12/7')),
  unit: snap(buildLotSubRow({NodeType: 'unit', ID: 9, PartID: 6, Number: 'SN9', HasSources: false, PartNumber: 'U', Qty: '1'}, '12')),
  rfqQuote: snap(buildRFQQuoteRow({num: 'PO 1', status: 'open', sid: 4, supplier: 'Acme', cost: 3}, '3')),
};
process.stdout.write(JSON.stringify(out));`, &got)

	want := map[string]treeRowSnap{
		"bomParent": {"bom-sub-row", `<td data-col="col-item" style="--bom-depth:1"><button type="button" class="bom-expand-toggle" data-part-id="55" data-item="1.2" aria-expanded="false">&#9656;</button> 1.2</td><td data-col="col-pn"><a href="/part/55" class="part-number-link" data-popout-url="/popout/part/55/bom-component">P&lt;1></a></td><td data-col="col-title">D</td><td data-col="col-rev">B</td><td data-col="col-cat">C</td><td data-col="col-qty" class="text-end">2.5</td><td data-col="col-unit-cost" class="text-end">$1.2500</td><td data-col="col-ext-cost" class="text-end">$3.1250</td><td data-col="col-source"><b>po</b></td><td data-col="col-attach" class="text-end">2</td><td data-col="col-polines" class="text-end">3</td>`, map[string]string{"item": "1.2"}},
		"bomLeaf":   {"bom-sub-row", `<td data-col="col-item" style="--bom-depth:2">3.1.4</td><td data-col="col-pn"><a href="/part/56" class="part-number-link" data-popout-url="/popout/part/56/bom-component">Q</a></td><td data-col="col-title"></td><td data-col="col-rev"></td><td data-col="col-cat"></td><td data-col="col-qty" class="text-end">1.2346e+6</td><td data-col="col-unit-cost" class="text-end"></td><td data-col="col-ext-cost" class="text-end"></td><td data-col="col-source"></td><td data-col="col-attach" class="text-end">0</td><td data-col="col-polines" class="text-end">0</td>`, map[string]string{"item": "3.1.4"}},
		"lot":       {"bom-sub-row", `<td style="--bom-depth:1"><button type="button" class="bom-expand-toggle" data-lot-id="7" aria-expanded="false" aria-label="Show source lots">&#9656;</button> <a href="/part/5/lots/7" class="part-number-link" data-popout-url="/popout/part/5/lots/7/consumers">L-7</a> <span class="badge bg-warning text-dark" title="Purchased raw/vendor lot">vendor</span></td><td>V1</td><td><a href="/part/5">PN</a> &mdash; desc <span class="text-muted">(qty 4)</span></td><td>n</td><td></td><td></td>`, map[string]string{"path": "12/7"}},
		"lotCycle":  {"bom-sub-row", `<td style="--bom-depth:2"><a href="/part/5/lots/12" class="part-number-link" data-popout-url="/popout/part/5/lots/12/consumers">L-12</a></td><td><span class="text-muted">&mdash;</span></td><td><a href="/part/5">PN</a> <span class="text-muted">(qty 1)</span></td><td></td><td></td><td></td>`, map[string]string{"path": "12/7/12"}},
		"unit":      {"bom-sub-row", `<td style="--bom-depth:1"><a href="/part/6/units/9" class="part-number-link" data-popout-url="/popout/unit/9">SN9</a> <span class="badge bg-info text-dark" title="Serialized unit">unit</span></td><td><span class="text-muted">&mdash;</span></td><td><a href="/part/6">U</a> <span class="text-muted">(qty 1)</span></td><td></td><td></td><td></td>`, map[string]string{"path": "12/u9"}},
		"rfqQuote":  {"bom-sub-row", `<td style="--bom-depth:1"><a href="/po/PO%201" class="part-number-link" data-popout-url="/popout/po/PO%201">PO 1</a></td><td><b>open</b></td><td></td><td><a href="/supplier/4" class="part-number-link">Acme</a></td><td></td><td style="text-align:right;">$3.00</td>`, map[string]string{"gid": "3"}},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d rows, want %d", len(got), len(want))
	}
	for name, w := range want {
		g := got[name]
		if g.Class != w.Class || g.HTML != w.HTML || !sameStrMap(g.Data, w.Data) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, g, w)
		}
	}
}

func sameStrMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// treeDOMPrelude is a fake DOM covering only the calls tree.js is allowed to make: closest,
// table.querySelectorAll('tbody tr' | '.bom-expand-toggle'), insertAdjacentElement('afterend'),
// remove, get/setAttribute, dataset, classList.contains and a tr innerHTML setter that turns
// the first <button ...> into a toggle element.
const treeDOMPrelude = `
globalThis.window = globalThis;
var byId = {}, clickFns = [], fetches = [], responses = {}, errors = [], colReapplied = 0;
console.error = function () { errors.push([].slice.call(arguments).join(' ')); };
function camel(k) { return k.replace(/-([a-z])/g, function (_, c) { return c.toUpperCase(); }); }
function matches(el, sel) {
  var m = sel.match(/^([a-z]*)(?:\.([\w-]+))?(?:\[([\w-]+)\])?$/);
  if (!m) { throw new Error('fake DOM: unsupported selector ' + sel); }
  return (!m[1] || el.tagName === m[1].toUpperCase()) && (!m[2] || el.classList.contains(m[2])) &&
    (!m[3] || el.getAttribute(m[3]) !== null);
}
function El(tag, attrs, parent) {
  this.tagName = tag.toUpperCase(); this.attrs = {}; this.dataset = {}; this.kids = []; this.parent = null; this.className = '';
  for (var k in attrs || {}) { this.setAttribute(k, attrs[k]); }
  if (parent) { this.parent = parent; parent.kids.push(this); }
  if (tag === 'tr') {
    var html = '';
    Object.defineProperty(this, 'innerHTML', {get: function () { return html; }, set: function (v) {
      html = v; this.kids = [];
      var m = v.match(/<button ([^>]*)>([^<]*)<\/button>/);
      if (m) {
        var attrs = {};
        m[1].replace(/([\w-]+)="([^"]*)"/g, function (_, k, val) { attrs[k] = val; });
        new El('button', attrs, this).innerHTML = m[2];
      }
    }});
  }
}
El.prototype.setAttribute = function (k, v) {
  v = String(v); this.attrs[k] = v;
  if (k.indexOf('data-') === 0) { this.dataset[camel(k.slice(5))] = v; }
  if (k === 'class') { this.className = v; }
  if (k === 'id') { this.id = v; byId[v] = this; }
};
El.prototype.getAttribute = function (k) {
  if (k === 'class') { return this.className; }
  if (k.indexOf('data-') === 0) { var d = this.dataset[camel(k.slice(5))]; return d === undefined ? null : d; }
  return k in this.attrs ? this.attrs[k] : null;
};
Object.defineProperty(El.prototype, 'classList', {get: function () {
  var self = this;
  return {contains: function (c) { return (' ' + self.className + ' ').indexOf(' ' + c + ' ') !== -1; }};
}});
El.prototype.closest = function (sel) { for (var e = this; e; e = e.parent) { if (matches(e, sel)) { return e; } } return null; };
El.prototype.insertAdjacentElement = function (pos, el) {
  if (pos !== 'afterend') { throw new Error('fake DOM: ' + pos); }
  var sib = this.parent.kids; sib.splice(sib.indexOf(this) + 1, 0, el); el.parent = this.parent;
};
El.prototype.remove = function () { var sib = this.parent.kids; sib.splice(sib.indexOf(this), 1); this.parent = null; };
El.prototype.querySelectorAll = function (sel) {
  var rows = this.tbody.kids.slice();
  if (sel === 'tbody tr') { return rows; }
  if (sel === '.bom-expand-toggle') {
    return [].concat.apply([], rows.map(function (r) { return r.kids.filter(function (k) { return k.classList.contains('bom-expand-toggle'); }); }));
  }
  throw new Error('fake DOM: unsupported querySelectorAll ' + sel);
};
globalThis.document = {
  addEventListener: function (type, fn) { if (type === 'click') { clickFns.push(fn); } },
  getElementById: function (id) { return byId[id] || null; },
  createElement: function (tag) { return new El(tag); },
};
function table(id, attrs) { var t = new El('table', Object.assign({id: id}, attrs)); t.tbody = new El('tbody', {}, t); return t; }
function row(t, attrs, btnAttrs) {
  var r = new El('tr', attrs, t.tbody);
  if (btnAttrs) { new El('button', Object.assign({'class': 'bom-expand-toggle', 'aria-expanded': 'false'}, btnAttrs), r).innerHTML = '&#9656;'; }
  return r;
}
function toggleOf(r) { return r.kids[0]; }
function click(el) { clickFns.forEach(function (f) { f({target: el}); }); }
async function settle() { for (var i = 0; i < 50; i++) { await new Promise(function (r) { setImmediate(r); }); } }
function fetchJSON(url) {
  fetches.push(url);
  var v = responses[url];
  return v instanceof Error ? Promise.reject(v) : Promise.resolve(JSON.parse(JSON.stringify(v || [])));
}
function escHtml(s) { return String(s); }
var BOM_SOURCE_BADGES = {}, PO_STATUS_BADGES = {};
var allRows = [];
window.__trColState = {'bom-table': function () { colReapplied++; }};
var fails = [];
function eq(name, got, want) {
  if (JSON.stringify(got) !== JSON.stringify(want)) { fails.push(name + ': got ' + JSON.stringify(got) + ', want ' + JSON.stringify(want)); }
}
`

// One engine drives the BOM, Lots and RFQ trees through data attributes (#517).
func TestTreeEngine(t *testing.T) {
	var got struct {
		Defined bool
		Fails   []string
	}
	runStaticJS(t, treeDOMPrelude, []string{"static/shared/tree.js"}, `
var out = {Defined: typeof Tree === 'object' && typeof Tree.expandAll === 'function' && typeof Tree.collapseAll === 'function'};
if (out.Defined) {
  function items(t) { return t.tbody.kids.map(function (r) { return r.dataset.item; }); }
  function paths(t) { return t.tbody.kids.map(function (r) { return r.dataset.path; }); }

  // BOM: click caret, click again, Expand All / Collapse All buttons.
  var bom = table('bom-table', {'data-tree': 'bom'});
  var b1 = row(bom, {'data-item': '1'}, {'data-part-id': '10', 'data-item': '1'}); row(bom, {'data-item': '2'});
  responses['/api/part/10/bom-children'] = [{ComponentPartID: 11, ChildHasBOM: true}, {ComponentPartID: 12}];
  responses['/api/part/11/bom-children'] = [{ComponentPartID: 13}];
  click(toggleOf(b1)); await settle();
  eq('bom expand rows', items(bom), ['1', '1.1', '1.2', '2']);
  eq('bom expand caret', [toggleOf(b1).getAttribute('aria-expanded'), toggleOf(b1).innerHTML], ['true', '&#9662;']);
  eq('bom col state re-applied', colReapplied, 1);
  click(toggleOf(b1)); await settle();
  eq('bom collapse rows', items(bom), ['1', '2']);
  eq('bom collapse caret', [toggleOf(b1).getAttribute('aria-expanded'), toggleOf(b1).innerHTML], ['false', '&#9656;']);
  var expandBtn = new El('button', {'data-tree-expand-all': 'bom-table'}), collapseBtn = new El('button', {'data-tree-collapse-all': 'bom-table'});
  click(expandBtn); await settle();
  eq('bom expand all', items(bom), ['1', '1.1', '1.1.1', '1.2', '2']);
  click(collapseBtn); await settle();
  eq('bom collapse all rows', items(bom), ['1', '2']);
  eq('bom collapse all carets', bom.querySelectorAll('.bom-expand-toggle').map(function (b) { return b.getAttribute('aria-expanded'); }), ['false']);

  // A failed fetch leaves the caret closed; Expand All stops after the first failure.
  responses['/api/part/10/bom-children'] = new Error('HTTP 500');
  fetches = [];
  click(toggleOf(b1)); await settle();
  eq('failed expand rows', items(bom), ['1', '2']);
  eq('failed expand caret', toggleOf(b1).getAttribute('aria-expanded'), 'false');
  fetches = [];
  await Tree.expandAll(bom);
  eq('expand all stops on failure', fetches.length, 1);

  // A circular BOM stops at 25 levels.
  responses['/api/part/10/bom-children'] = [{ComponentPartID: 10, ChildHasBOM: true}];
  await Tree.expandAll(bom);
  eq('circular BOM sub-rows', bom.tbody.kids.length - 2, 25);
  Tree.collapseAll(bom);

  // Lots: cycle row has no caret; collapse removes only descendants.
  var lots = table('lots-table', {'data-tree': 'lots', 'data-part-id': '5'});
  var l12 = row(lots, {'data-path': '12'}, {'data-lot-id': '12'}); row(lots, {'data-path': '13'});
  responses['/api/part/5/lots/12/sources'] = [{NodeType: 'lot', ID: 7, PartID: 5, HasSources: true}, {NodeType: 'lot', ID: 12, PartID: 5, HasSources: true}];
  responses['/api/part/5/lots/7/sources'] = [{NodeType: 'lot', ID: 3, PartID: 5}];
  click(toggleOf(l12)); await settle();
  eq('lots expand', paths(lots), ['12', '12/7', '12/12', '13']);
  eq('lot cycle row has no caret', lots.tbody.kids[2].kids.length, 0);
  click(toggleOf(lots.tbody.kids[1])); await settle();
  eq('lots nested', paths(lots), ['12', '12/7', '12/7/3', '12/12', '13']);
  click(toggleOf(lots.tbody.kids[1])); await settle();
  eq('lots collapse nested', paths(lots), ['12', '12/7', '12/12', '13']);
  click(toggleOf(l12)); await settle();
  eq('lots collapse', paths(lots), ['12', '13']);

  // RFQ: quotes come from allRows; an unloaded gid inserts nothing.
  allRows = [{gid: 3, quotes: [{num: 'A', status: 'open', sid: 1, supplier: 'S', cost: 1}, {num: 'B', status: 'open', sid: 2, supplier: 'T', cost: 2}]}];
  var rfq = table('rfqs-table', {'data-tree': 'rfq'});
  var r3 = row(rfq, {'data-gid': '3'}, {'data-gid': '3'}), r4 = row(rfq, {'data-gid': '4'}, {'data-gid': '4'});
  function rfqRows() { return rfq.tbody.kids.map(function (r) { return (r.classList.contains('bom-sub-row') ? 'q' : 'g') + r.dataset.gid; }); }
  click(toggleOf(r3)); await settle();
  eq('rfq expand', rfqRows(), ['g3', 'q3', 'q3', 'g4']);
  click(toggleOf(r4)); await settle();
  eq('rfq unknown gid', [rfqRows(), toggleOf(r4).getAttribute('aria-expanded')], [['g3', 'q3', 'q3', 'g4'], 'false']);
  click(toggleOf(r3)); await settle();
  eq('rfq collapse', rfqRows(), ['g3', 'g4']);
  out.Fails = fails;
}
process.stdout.write(JSON.stringify(out));`, &got)

	if !got.Defined {
		t.Fatal("static/shared/tree.js should define window.Tree with expandAll/collapseAll")
	}
	for _, f := range got.Fails {
		t.Error(f)
	}
}

// The trees bind through data attributes; the per-tree globals and inline handlers are gone (#517).
func TestTreeWiring(t *testing.T) {
	gone := []string{"toggleBOMRow", "toggleLotRow", "toggleRFQRow", "expandAllBOM", "collapseAllBOM",
		"expandAllLots", "collapseAllLots", "expandAllRFQs", "collapseAllRFQs"}
	walkSources(t, func(path, src string) {
		for _, g := range gone {
			if strings.Contains(src, g) {
				t.Errorf("%s still references %s", path, g)
			}
		}
	})
	pages := map[string][]string{
		"templates/parts/part_bom.html":  {`id="bom-table" data-tree="bom"`, `data-tree-expand-all="bom-table"`, `data-tree-collapse-all="bom-table"`},
		"templates/parts/part_lots.html": {`data-tree="lots"`, `data-tree-expand-all="lots-table"`, `data-tree-collapse-all="lots-table"`},
		"templates/pos/rfqs.html":        {`data-tree="rfq"`, `data-tree-expand-all="rfqs-table"`, `data-tree-collapse-all="rfqs-table"`},
	}
	for path, wants := range pages {
		src := readTemplate(t, path)
		for _, w := range wants {
			if !strings.Contains(src, w) {
				t.Errorf("%s: missing %s", path, w)
			}
		}
	}
	if strings.Contains(readAllSharedJS(t), "bom-sub-row") {
		t.Error("app.js should no longer hold tree code (bom-sub-row)")
	}
	layout := readTemplate(t, "templates/shared/layout.html")
	app, tree := strings.Index(layout, "/static/shared/app.js"), strings.Index(layout, "/static/shared/tree.js")
	if tree < 0 || tree < app {
		t.Error("layout.html should load shared/tree.js after shared/app.js")
	}
	if !strings.Contains(readStatic(t, "static/table-sort.js"), "Tree.collapseAll(") {
		t.Error("table-sort.js should collapse a tree table through Tree.collapseAll")
	}
}
