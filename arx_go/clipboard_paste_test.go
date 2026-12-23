package main

import (
	"io/fs"
	"strings"
	"testing"
)

// pasteJSPrelude stubs the browser globals the clipboard-paste scripts touch: a document that
// records listeners by type, fake elements with style/classList, and paste events.
const pasteJSPrelude = `
globalThis.window = globalThis;
var listeners = {}, els = {};
Object.defineProperty(globalThis, 'navigator', {configurable: true, writable: true, value: {}});
globalThis.document = {
  readyState: 'complete', activeElement: null,
  addEventListener: function (type, fn) { (listeners[type] = listeners[type] || []).push(fn); },
  getElementById: function (id) { return els[id] || null; },
  querySelectorAll: function () { return []; },
};
function fakeEl(id, props) {
  var cls = {};
  var el = {textContent: '', value: '', disabled: false, style: {display: ''}, dataset: {},
    classList: {add: function (c) { cls[c] = 1; }, remove: function (c) { delete cls[c]; },
      contains: function (c) { return !!cls[c]; },
      toggle: function (c, on) { if (on === undefined) { on = !cls[c]; } if (on) { cls[c] = 1; } else { delete cls[c]; } }}};
  Object.assign(el, props || {});
  if (id) { els[id] = el; }
  return el;
}
function visible(el) { return el.style.display !== 'none' && !el.classList.contains('d-none'); }
function fire(type, ev) { (listeners[type] || []).forEach(function (f) { f(ev); }); }
function pasteEvent(types) {
  var ev = {prevented: false, preventDefault: function () { this.prevented = true; }};
  if (types) {
    ev.clipboardData = {items: types.map(function (t) { return {type: t, getAsFile: function () { return {type: t}; }}; })};
  }
  return ev;
}
function flush() { return new Promise(function (r) { setImmediate(r); }); }
globalThis.PASTE_ATTACHMENT_PART_ID = 7;
globalThis.PASTE_ATTACHMENT_CSRF_TOKEN = 'tok';
globalThis.PASTE_RESULT_CSRF_TOKEN = 'tok';
globalThis.attId = function (mode, name) {
  if (mode === 'edit') { return 'edit_' + name; }
  if (name === 'category') { return 'add_category'; }
  if (name === 'comment') { return 'add_comment'; }
  return name;
};
`

// Both paths, so the characterization tests run before and after the move to static/shared.
var pasteHelperFiles = []string{"static/clipboard_paste.js", "static/shared/clipboard_paste.js"}

func pasteFiles(script string) []string {
	return append(append([]string{}, pasteHelperFiles...), script)
}

// Parts Ctrl+V uploads the first image, only while the Add form's category is Photo (#517).
func TestPasteCtrlV_Parts(t *testing.T) {
	var got []struct {
		Uploaded  any
		Prevented bool
	}
	runStaticJS(t, pasteJSPrelude, pasteFiles("static/parts/paste_attachment.js"), `
var uploads = [];
uploadPastedImage = function (f) { uploads.push(f.type); };
var cat = fakeEl('add_category', {value: 'Photo'});
var out = [];
function run(category, types) {
  cat.value = category; uploads = [];
  var ev = pasteEvent(types); fire('paste', ev);
  out.push({Uploaded: uploads.length ? uploads : null, Prevented: ev.prevented});
}
run('Photo', ['text/plain', 'image/png']);
run('Drawing', ['image/png']);
run('Photo', ['application/pdf']);
run('Photo', null);
process.stdout.write(JSON.stringify(out));`, &got)

	if len(got) != 4 {
		t.Fatalf("got %d cases", len(got))
	}
	if u, _ := got[0].Uploaded.([]any); len(u) != 1 || u[0] != "image/png" || !got[0].Prevented {
		t.Errorf("Photo + image: %+v, want one image/png upload and preventDefault", got[0])
	}
	for i, name := range []string{"", "non-Photo category", "PDF only", "no clipboardData"} {
		if i > 0 && (got[i].Uploaded != nil || got[i].Prevented) {
			t.Errorf("%s: %+v, want no upload and no preventDefault", name, got[i])
		}
	}
}

// Records Ctrl+V uploads an image or PDF into the focused attach cell only (#517).
func TestPasteCtrlV_Records(t *testing.T) {
	var got []struct {
		Uploaded  any
		Prevented bool
	}
	runStaticJS(t, pasteJSPrelude, pasteFiles("static/records/paste_result_image.js"), `
var uploads = [];
uploadPastedResultImage = function (cell, f) { uploads.push(cell.name + ':' + f.type); };
var cell = {name: 'cell'};
var inCell = {closest: function () { return cell; }}, outside = {closest: function () { return null; }};
var out = [];
function run(active, types) {
  document.activeElement = active; uploads = [];
  var ev = pasteEvent(types); fire('paste', ev);
  out.push({Uploaded: uploads.length ? uploads : null, Prevented: ev.prevented});
}
run(inCell, ['text/plain', 'application/pdf']);
run(inCell, ['image/jpeg']);
run(inCell, ['text/plain']);
run(outside, ['image/png']);
process.stdout.write(JSON.stringify(out));`, &got)

	if len(got) != 4 {
		t.Fatalf("got %d cases", len(got))
	}
	for i, want := range []string{"cell:application/pdf", "cell:image/jpeg"} {
		if u, _ := got[i].Uploaded.([]any); len(u) != 1 || u[0] != want || !got[i].Prevented {
			t.Errorf("case %d: %+v, want upload %s and preventDefault", i, got[i], want)
		}
	}
	for i, name := range map[int]string{2: "text only", 3: "focus outside a cell"} {
		if got[i].Uploaded != nil || got[i].Prevented {
			t.Errorf("%s: %+v, want no upload and no preventDefault", name, got[i])
		}
	}
}

type pasteErrCase struct {
	URL, Body       any
	HiddenAtPost    bool
	Shown           bool
	Text            string
	BtnEnabledAfter bool
}

// The paste/browse flows hit the same endpoints, clear a stale error before posting, and show
// the failure message (#517).
func TestPasteErrors_ShowClear(t *testing.T) {
	var got map[string]pasteErrCase
	runStaticJS(t, pasteJSPrelude, append(pasteFiles("static/parts/paste_attachment.js"), "static/records/paste_result_image.js"), `
var errEl, call;
function post(url, body, fail) { call = {url: url, body: body, hidden: !visible(errEl)}; fail('boom'); }
postImageDataURL = function (url, blob, build, ok, fail) { post(url, build('data:x'), fail); };
postRequestJSON = function (url, init, ok, fail) { post(url, null, fail); };
var out = {};
function check(name, el, btn, fn) {
  errEl = el; call = {};
  el.textContent = 'old'; el.style.display = ''; el.classList.remove('d-none');
  if (btn) { btn.disabled = false; }
  fn();
  out[name] = {URL: call.url || null, Body: call.body || null, HiddenAtPost: !!call.hidden,
    Shown: visible(el), Text: el.textContent, BtnEnabledAfter: btn ? !btn.disabled : true};
}
fakeEl('FILPNRev', {value: 'B'}); fakeEl('order_id', {value: '3'}); fakeEl('add_comment', {value: 'note'});
var addErr = fakeEl('paste-error'), addBtn = fakeEl('paste-clipboard-btn');
var editErr = fakeEl('edit_paste-error'), editBtn = fakeEl('edit_paste-clipboard-btn');
var rErr = fakeEl(null), rBtn = fakeEl(null);
var cell = {dataset: {recordId: '5', testId: '9'},
  querySelector: function (s) { return s === '[data-attach-btn]' ? rBtn : s === '[data-attach-error]' ? rErr : null; },
  closest: function () { return cell; }};
check('partsAdd', addErr, addBtn, function () { uploadPastedImage({type: 'image/png'}); });
check('partsEdit', editErr, editBtn, function () { uploadPastedImage({type: 'image/png'}, 'edit', 42); });
check('recordPaste', rErr, rBtn, function () { uploadPastedResultImage(cell, {type: 'image/png'}); });
check('recordBrowse', rErr, null, function () { uploadBrowsedResultFile(cell, {type: 'application/pdf'}); });
check('partsNoClipboard', addErr, null, function () { pasteAttachmentFromClipboard(addBtn); });
check('recordNoClipboard', rErr, null, function () { pasteResultImageFromClipboard({closest: function () { return cell; }}); });
process.stdout.write(JSON.stringify(out));`, &got)

	wantURL := map[string]string{
		"partsAdd":     "/api/part/7/paste-attachment?csrf_token=tok",
		"partsEdit":    "/api/part/7/attachments/42/paste-attachment?csrf_token=tok",
		"recordPaste":  "/api/record/5/step/9/paste-image?csrf_token=tok",
		"recordBrowse": "/api/record/5/step/9/upload-result-file?csrf_token=tok",
	}
	for name, url := range wantURL {
		c := got[name]
		if c.URL != url {
			t.Errorf("%s: url %v, want %s", name, c.URL, url)
		}
		if !c.HiddenAtPost || !c.Shown || c.Text != "boom" || !c.BtnEnabledAfter {
			t.Errorf("%s: %+v, want the stale error hidden before posting, then 'boom' shown and the button re-enabled", name, c)
		}
	}
	if b, _ := got["partsAdd"].Body.(map[string]any); b["rev"] != "B" || b["order_id"] != "3" || b["comment"] != "note" || b["image_data"] != "data:x" {
		t.Errorf("parts add body: %v", got["partsAdd"].Body)
	}
	for _, name := range []string{"partsNoClipboard", "recordNoClipboard"} {
		c := got[name]
		if !c.Shown || c.Text != "Clipboard access is not available; use Ctrl+V instead." {
			t.Errorf("%s: %+v, want the no-clipboard message shown", name, c)
		}
	}
}

// firstClipboardFile/showError are the shared paste helpers (#517).
func TestClipboardPasteHelpers(t *testing.T) {
	var got struct {
		Defined                             bool
		Image, PDF, NoMatch, NoData         any
		Prevented                           bool
		ShownText                           string
		Shown, ClearedHidden, NullTolerated bool
	}
	runStaticJS(t, pasteJSPrelude, []string{"static/shared/clipboard_paste.js"}, `
var out = {Defined: typeof firstClipboardFile === 'function' && typeof showError === 'function'};
if (out.Defined) {
  var ev = pasteEvent(['text/plain', 'application/pdf', 'image/png']);
  out.Image = (firstClipboardFile(ev, ['image/']) || {}).type || null;
  out.PDF = (firstClipboardFile(ev, ['image/', 'application/pdf']) || {}).type || null;
  out.NoMatch = firstClipboardFile(pasteEvent(['text/plain']), ['image/']);
  out.NoData = firstClipboardFile(pasteEvent(null), ['image/']);
  out.Prevented = ev.prevented;
  var el = fakeEl(null); el.classList.add('d-none');
  showError(el, 'bad'); out.ShownText = el.textContent; out.Shown = visible(el);
  showError(el, ''); out.ClearedHidden = !visible(el) && el.textContent === '';
  try { showError(null, 'x'); out.NullTolerated = true; } catch (e) { out.NullTolerated = false; }
}
process.stdout.write(JSON.stringify(out));`, &got)

	if !got.Defined {
		t.Fatal("static/shared/clipboard_paste.js should define firstClipboardFile and showError")
	}
	if got.Image != "image/png" || got.PDF != "application/pdf" || got.NoMatch != nil || got.NoData != nil {
		t.Errorf("firstClipboardFile: image=%v pdf=%v noMatch=%v noData=%v", got.Image, got.PDF, got.NoMatch, got.NoData)
	}
	if got.Prevented {
		t.Error("firstClipboardFile should leave preventDefault to the caller")
	}
	if got.ShownText != "bad" || !got.Shown || !got.ClearedHidden || !got.NullTolerated {
		t.Errorf("showError: %+v", got)
	}
}

// The parts paste buttons bind by data-paste-attachment, not an inline onclick (#517).
func TestPasteAttachment_ButtonBinding(t *testing.T) {
	var got struct {
		Mode, AttID any
		SameBtn     bool
	}
	runStaticJS(t, pasteJSPrelude, pasteFiles("static/parts/paste_attachment.js"), `
var seen = null;
pasteAttachmentFromClipboard = function (btn, mode, attID) { seen = {btn: btn, mode: mode, attID: attID}; };
var btn = fakeEl(null, {dataset: {pasteAttachment: 'edit', attId: '42'}});
fire('click', {target: {closest: function (s) { return s === '[data-paste-attachment]' ? btn : null; }}});
fire('click', {target: {closest: function () { return null; }}});
process.stdout.write(JSON.stringify(seen ? {Mode: seen.mode, AttID: seen.attID, SameBtn: seen.btn === btn} : {}));`, &got)

	if got.Mode != "edit" || got.AttID != "42" || !got.SameBtn {
		t.Errorf("click on a data-paste-attachment button: %+v, want pasteAttachmentFromClipboard(btn, 'edit', '42')", got)
	}
}

// clipboard_paste.js is used by two main tabs, so it lives in static/shared (#516 convention).
func TestClipboardPaste_SharedLocation(t *testing.T) {
	if _, err := fs.Stat(staticFS, "static/shared/clipboard_paste.js"); err != nil {
		t.Error("static/shared/clipboard_paste.js missing")
	}
	if _, err := fs.Stat(staticFS, "static/clipboard_paste.js"); err == nil {
		t.Error("static/clipboard_paste.js should have moved to static/shared")
	}
	for _, page := range []string{"templates/parts/part_attachments.html", "templates/records/record_edit.html"} {
		src := readTemplate(t, page)
		if !strings.Contains(src, `src="/static/shared/clipboard_paste.js`) || strings.Contains(src, "/static/clipboard_paste.js") {
			t.Errorf("%s should load /static/shared/clipboard_paste.js only", page)
		}
	}
}

// The paste scripts scan the clipboard and show errors only through the shared helpers (#517).
func TestPasteScriptsUseHelpers(t *testing.T) {
	walkSources(t, func(path, src string) {
		if strings.Contains(src, "clipboardData") && path != "static/shared/clipboard_paste.js" {
			t.Errorf("%s scans clipboardData; use firstClipboardFile", path)
		}
	})
	for _, p := range []string{"static/parts/paste_attachment.js", "static/records/paste_result_image.js"} {
		src := readStatic(t, p)
		for _, w := range []string{"showError(", "firstClipboardFile("} {
			if !strings.Contains(src, w) {
				t.Errorf("%s should call %s", p, w)
			}
		}
		if strings.Contains(src, "errEl.style") || strings.Contains(src, "errEl.classList") || strings.Contains(src, "errEl.textContent") {
			t.Errorf("%s should show/hide its error through showError", p)
		}
	}
}

// part_attachments.html: paste buttons opt in by data attribute; error divs start hidden by d-none (#517).
func TestPartAttachmentsPasteMarkup(t *testing.T) {
	src := readTemplate(t, "templates/parts/part_attachments.html")
	if strings.Contains(src, "pasteAttachmentFromClipboard(") {
		t.Error("part_attachments.html should not call pasteAttachmentFromClipboard inline")
	}
	for _, w := range []string{`data-paste-attachment="add"`, `data-paste-attachment="edit" data-att-id="{{.EditingAtt.ID}}"`,
		`id="paste-error" class="form-text text-danger d-none"`, `id="edit_paste-error" class="form-text text-danger d-none"`} {
		if !strings.Contains(src, w) {
			t.Errorf("part_attachments.html missing %s", w)
		}
	}
	for _, line := range strings.Split(src, "\n") {
		if strings.Contains(line, "paste-error\"") && strings.Contains(line, "display:none") {
			t.Errorf("paste-error div still uses display:none: %s", strings.TrimSpace(line))
		}
	}
}
