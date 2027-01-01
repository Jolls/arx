package main

import (
	"slices"
	"strings"
	"testing"
)

// linkWarningDOM is a page with an Add form, an Edit form on link 12 and the part's links: two for
// supplier 1001 (12 added after 11), one for 1002.
const linkWarningDOM = partsJSPrelude + `
fakeEl('page-data', {textContent: JSON.stringify({supplierLinks: [
  {id: 12, supplierId: 1001, supplierPn: 'B-2'}, {id: 11, supplierId: 1001, supplierPn: '<b>A</b>'},
  {id: 13, supplierId: 1002, supplierPn: ''}]})});
function form(prefix, supplier, linkId) {
  var id = fakeEl(prefix + 'id', {value: supplier});
  var warn = fakeEl(prefix + 'warn', {hidden: true});
  var data = {supplierLinkWarning: prefix + 'warn', typeaheadId: prefix + 'id'};
  if (linkId) { data.linkId = linkId; }
  return {id: id, warn: warn, input: {dataset: data, matches: function (s) { return s === '[data-supplier-link-warning]'; }}};
}
function state(f) { return f.warn.hidden ? '' : f.warn.textContent; }
`

// The second-link warning names the first-added other link of the chosen supplier (#705).
func TestSupplierLinkWarningScript(t *testing.T) {
	var got []string
	runStaticJS(t, linkWarningDOM+`
var add = form('add_', '', ''), edit = form('edit_', '1002', '13'), twin = form('twin_', '1001', '12');
document.querySelectorAll = function (s) { return s === '[data-supplier-link-warning]' ? [add.input, edit.input, twin.input] : []; };
`, []string{"static/parts/supplier_link_warning.js"}, `
var out = [state(add), state(edit), state(twin)];
function pick(f, type, id) { f.id.value = id; fire(type, {target: f.input}); out.push(state(f)); }
pick(add, 'typeahead:select', '1001');
pick(add, 'input', '');
pick(add, 'typeahead:select', '1002');
pick(add, 'typeahead:select', '1003');
pick(edit, 'typeahead:select', '1001');
pick(edit, 'typeahead:select', '1002');
fire('input', {target: {matches: function () { return false; }}});
process.stdout.write(JSON.stringify(out));`, &got)

	const first = "This part already has a link to this supplier (<b>A</b>). Arx uses the link that was added first."
	const blank = "This part already has a link to this supplier (no part number). Arx uses the link that was added first."
	want := []string{
		"",    // Add form, nothing chosen
		"",    // Edit form: its own link is the only one of supplier 1002
		first, // Edit form: there really is another link to its supplier
		first, // chosen
		"",    // cleared
		blank,
		"", // a supplier without a link
		first,
		"", // back to the link's own supplier
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings =\n%q\nwant\n%q", got, want)
	}
}

// Both supplier forms carry the second-link warning and its script, which sets text, never HTML.
func TestSupplierLinkWarningHooks(t *testing.T) {
	requireTemplate(t, "templates/parts/part_sourcing.html",
		`data-supplier-link-warning="add_supplier_link_warning"`, `data-supplier-link-warning="edit_supplier_link_warning"`,
		`data-link-id="{{.EditingLink.ID}}"`, `id="page-data"`,
		`src="/static/parts/supplier_link_warning.js?v={{.AppVersion}}"`)
	js := readStaticOrEmpty(t, "static/parts/supplier_link_warning.js")
	requireContains(t, "supplier_link_warning.js", js, "textContent")
	if strings.Contains(js, "innerHTML") {
		t.Error("supplier_link_warning.js builds HTML")
	}
}
