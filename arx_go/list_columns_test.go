package main

import "testing"

// A column hidden from the Columns menu stays hidden when list.js draws new rows (#614).
func TestRenderRows_ReappliesHiddenColumns(t *testing.T) {
	got := runAppJS(t, func(src string) string {
		return `
const tbody = {innerHTML: '', querySelectorAll: () => []};
const document = {querySelector: () => null, querySelectorAll: () => [], getElementById: () => null, addEventListener() {}};
const drawn = [];
const window = {__trColState: {'parts-table': () => drawn.push(tbody.innerHTML)}};
const colOrder = null;
` + src + `
activeTable = {id: 'parts-table', dataset: {}, querySelector: () => tbody};
renderRows([{_html: '<tr>1</tr>'}]);
renderRows([{_html: '<tr>2</tr>'}]);
activeTable = {id: 'suppliers-table', dataset: {}, querySelector: () => tbody}; // no Columns menu
renderRows([{_html: '<tr>3</tr>'}]);
console.log(drawn.join('|'));
`
	})
	if want := "<tr>1</tr>|<tr>2</tr>"; got != want {
		t.Errorf("hidden columns re-applied after drawing %q, want %q", got, want)
	}
}
