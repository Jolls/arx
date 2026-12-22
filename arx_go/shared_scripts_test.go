package main

import (
	"strings"
	"testing"

	"arx/internal/parts"
)

// TestSharedScriptHooks pins the ids, attributes and text the shared page scripts read (#571).
func TestSharedScriptHooks(t *testing.T) {
	for path, want := range map[string][]string{
		"templates/shared/layout.html":    {`id="whats-new-banner"`},
		"templates/shared/local_dir.html": {`id="upload-form"`, `id="upload-input"`},
		"templates/shared/partials.html": {`id="newPartModal"`, `id="newPartNumber"`, `id="newPartDescription"`,
			`data-notes-sel="{{.InputID}}"`, `Remove this attachment?`},
	} {
		requireTemplate(t, path, want...)
	}
}

// The shared partials and layout declare the hooks and load the files that read them (#571).
func TestSharedPageHooks(t *testing.T) {
	for path, want := range map[string][]string{
		"templates/shared/layout.html": {`data-whats-new="{{.AppVersion}}"`, `data-whats-new-dismiss`,
			`src="/static/shared/popovers.js?v={{.AppVersion}}"`, `src="/static/shared/whats-new.js?v={{.AppVersion}}"`},
		"templates/shared/local_dir.html": {`data-upload-drop`, `src="/static/shared/upload-drop.js?v={{.AppVersion}}"`},
		"templates/shared/partials.html": {`data-generate-thumbnail="{{.ID}}"`, `data-confirm="Remove this attachment?"`,
			`data-new-part-continue>`, `data-new-part>`},
	} {
		requireTemplate(t, path, want...)
	}
	for _, name := range []string{"filter_help_btn", "search_help_btn"} {
		out := renderToString(t, newPartTemplate(t, "layout:parts/index.html"), name, nil)
		requireContains(t, name, out, `data-help-btn`)
	}
	out := renderToString(t, newPartTemplate(t, "layout:parts/part_units.html"), "part_detail_tabs",
		map[string]any{"AppVersion": "9.9.9", "Part": parts.Part{ID: 7}, "ActiveDetailTab": "units"})
	requireContains(t, "part_detail_tabs", out, `src="/static/parts/new_part.js?v=9.9.9"`)
}

// popoversDOM fakes two help buttons, a tooltip element and a popover element.
const popoversDOM = `
var btns = [1, 2].map(function () { return {handlers: {}, addEventListener: function (t, f) { this.handlers[t] = f; }}; });
document.querySelectorAll = function (s) {
  if (s === '[data-help-btn]') return btns;
  return s === '[data-bs-toggle="tooltip"]' || s === '[data-bs-toggle="popover"]' ? [{}] : [];
};
var tooltips = 0, popovers = 0;
globalThis.bootstrap = {Tooltip: function () { tooltips++; }, Popover: function () { popovers++; }};
`

// Help buttons stop their own click, so a sortable header never sees it (#571).
func TestPopoversScript(t *testing.T) {
	var got struct{ Stopped, Tooltips, Popovers int }
	runStaticJS(t, pasteJSPrelude+popoversDOM, []string{"static/shared/popovers.js"}, `
var stopped = 0;
btns.forEach(function (b) { if (b.handlers.click) b.handlers.click({stopPropagation: function () { stopped++; }}); });
fire('DOMContentLoaded', {});
process.stdout.write(JSON.stringify({Stopped: stopped, Tooltips: tooltips, Popovers: popovers}));`, &got)
	if got.Stopped != 2 || got.Tooltips != 1 || got.Popovers != 1 {
		t.Errorf("popovers: %+v", got)
	}
}

// The What's New banner shows until its version is dismissed (#571).
func TestWhatsNewScript(t *testing.T) {
	for _, c := range []struct{ version, seen, shown string }{
		{"1.2.3", "null", "flex important"},
		{"1.2.3", "'1.2.2'", "flex important"},
		{"1.2.3", "'1.2.3'", ""},
		{"", "null", ""},
	} {
		var got struct{ Shown, Stored, Hidden string }
		runStaticJS(t, pasteJSPrelude+`
var store = {whats_new_seen: `+c.seen+`};
globalThis.localStorage = {getItem: function (k) { return store[k]; }, setItem: function (k, v) { store[k] = v; }};
var display = '';
fakeEl('whats-new-banner', {dataset: {whatsNew: '`+c.version+`'},
  style: {setProperty: function (p, v, pr) { display = v + ' ' + pr; }}});
`, []string{"static/shared/whats-new.js"}, `
var shown = display;
fire('click', {target: {closest: function () { return null; }}});
fire('click', {target: {closest: function (s) { return s === '[data-whats-new-dismiss]' ? {} : null; }}});
process.stdout.write(JSON.stringify({Shown: shown, Stored: String(store.whats_new_seen), Hidden: display}));`, &got)
		if got.Shown != c.shown || got.Stored != c.version || got.Hidden != "none important" {
			t.Errorf("version %q seen %s: %+v", c.version, c.seen, got)
		}
	}
}

// Dragging a file onto the folder page's upload form submits it (#571).
func TestUploadDropScript(t *testing.T) {
	var got struct {
		Over, Left             string
		Prevented, Submits, Set int
	}
	runStaticJS(t, pasteJSPrelude+`
var handlers = {}, submits = 0;
var form = {style: {}, addEventListener: function (t, f) { (handlers[t] = handlers[t] || []).push(f); },
  submit: function () { submits++; }};
var input = fakeEl('upload-input', {files: []});
document.querySelector = function (s) { return s === '[data-upload-drop]' ? form : null; };
globalThis.DataTransfer = function () { var f = []; this.files = f; this.items = {add: function (x) { f.push(x); }}; };
`, []string{"static/shared/upload-drop.js"}, `
var prevented = 0;
function send(type, files) { (handlers[type] || []).forEach(function (f) {
  f({preventDefault: function () { prevented++; }, dataTransfer: {files: files || []}}); }); }
send('dragover');
var over = form.style.borderColor + '|' + form.style.background;
send('dragleave');
var left = form.style.borderColor + '|' + form.style.background;
send('drop', []);
var p = prevented;
send('drop', ['a', 'b']);
process.stdout.write(JSON.stringify({Over: over, Left: left, Prevented: p, Submits: submits, Set: input.files.length}));`, &got)
	if got.Over != "#0d6efd|var(--bs-primary-bg-subtle)" || got.Left != "transparent|" {
		t.Errorf("highlight: %+v", got)
	}
	if got.Prevented != 3 || got.Submits != 1 || got.Set != 1 {
		t.Errorf("drop: %+v", got)
	}
}

// category_select and the attachment kebab bind to the attachments script by data-* (#571).
func TestAttachmentsSharedPartials(t *testing.T) {
	var got []string
	runStaticJS(t, partsJSPrelude+attachmentsDOM, []string{"static/parts/attachments.js"}, `
var calls = [];
globalThis.notesSelChange = function (sel, id) { calls.push('notes ' + sel.value + ' ' + id); };
globalThis.generateThumbnail = function (btn, id) { calls.push('thumb ' + btn.name + ' ' + id); };
var sel = {value: 'Photo', dataset: {notesSel: 'edit_category'}};
fire('change', ev({closest: function (s) { return s === '[data-notes-sel]' ? sel : null; }}));
fire('change', ev({closest: function () { return null; }}));
click('[data-generate-thumbnail]', {name: 'b', dataset: {generateThumbnail: '42'}});
process.stdout.write(JSON.stringify(calls));`, &got)
	if strings.Join(got, ",") != "notes Photo edit_category,thumb b 42" {
		t.Errorf("calls = %q", got)
	}
}
