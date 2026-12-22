package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os/exec"
	"strings"
	"testing"
)

// copyJSPrelude stubs the browser globals the copy scripts touch: navigator.clipboard
// (records writes, fails when clipboardFails is set), a document holding fake elements and
// the delegated click listeners, and a setTimeout that queues instead of running.
const copyJSPrelude = `
globalThis.window = globalThis;
var written = [], timers = [], docClicks = [], els = {}, clipboardFails = false;
Object.defineProperty(globalThis, 'navigator', {configurable: true, writable: true, value: {clipboard: {
  writeText: function (s) { written.push(s); return clipboardFails ? Promise.reject(new Error('denied')) : Promise.resolve(); }}}});
globalThis.document = {
  readyState: 'complete',
  addEventListener: function (type, fn) { if (type === 'click') docClicks.push(fn); },
  getElementById: function (id) { return els['#' + id] || null; },
  querySelector: function (sel) { return els[sel] || null; },
};
globalThis.setTimeout = function (fn, ms) { timers.push({fn: fn, ms: ms}); return timers.length; };
globalThis.clearTimeout = function () {};
function fakeBtn(id, html, text, data) {
  var b = {innerHTML: html, textContent: text, dataset: data || {}, handlers: {},
    addEventListener: function (t, f) { this.handlers[t] = f; },
    closest: function (sel) { return sel === '[data-copy]' && 'copy' in this.dataset ? this : null; }};
  if (id) els['#' + id] = b;
  return b;
}
function fakeRow(cells, attrs, hidden) {
  return {style: {display: hidden ? 'none' : ''},
    querySelectorAll: function () { return cells.map(function (c) { return {textContent: ' ' + c + ' ', getAttribute: function () { return null; }}; }); },
    getAttribute: function (a) { return (attrs || {})[a] || null; }};
}
function fakeTable(id, rows) { els['#' + id + ' tbody'] = {querySelectorAll: function () { return rows; }}; }
function flush() { return new Promise(function (r) { setImmediate(r); }); }
function runTimers() { timers.splice(0).forEach(function (t) { t.fn(); }); }
`

// runCopyJS runs runStaticJS with the copy-script prelude.
func runCopyJS(t *testing.T, files []string, body string, out any) {
	t.Helper()
	runStaticJS(t, copyJSPrelude, files, body, out)
}

// runStaticJS runs prelude + the given static files (missing ones are skipped) + body in node
// and decodes the JSON the body writes to stdout into out. Skips when node isn't installed.
func runStaticJS(t *testing.T, prelude string, files []string, body string, out any) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH")
	}
	js := prelude
	for _, f := range files {
		if b, err := fs.ReadFile(staticFS, f); err == nil {
			js += string(b) + "\n;\n" // files run as separate scripts in the browser; keep ASI from joining them
		}
	}
	js += "(async function () {\n" + body + "\n})().catch(function (e) { console.error(e); process.exit(1); });"
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(node) // over stdin: large scripts exceed the Windows command-line limit
	cmd.Stdin = strings.NewReader(js)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node: %v\n%s", err, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), out); err != nil {
		t.Fatalf("bad node output %q: %v", stdout.String(), err)
	}
}

// copyTableTSV/copyBulkOrderList keep their output and button feedback (#517). copy.js is
// loaded when present so the same test runs before and after the shared helper exists.
func TestCopyHelpers_TableSortOutput(t *testing.T) {
	var got struct {
		Written                   []string
		Feedback, Delay, Restored any
	}
	runCopyJS(t, []string{"static/shared/copy.js", "static/table-sort.js"}, `
var btn = fakeBtn('tsv', '<i class="bi bi-clipboard"></i> Copy for Excel', ' Copy for Excel');
fakeTable('t', [fakeRow(['a1', 'b1', 'c1']), fakeRow(['x', 'y', 'z'], null, true), fakeRow(['a2', 'b2'])]);
copyTableTSV('t', 'tsv', ['A', 'B', 'C']);
btn.handlers.click();
await flush();
var feedback = btn.innerHTML, delay = timers.length ? timers[timers.length - 1].ms : null;
runTimers();
var restored = btn.innerHTML;
fakeBtn('tsv2', 'c', 'c');
copyTableTSV('t', 'tsv2', ['A', 'B'], function (tr, cells, i) { return i === 1 ? 'B!' : cells[i].textContent.trim(); });
els['#tsv2'].handlers.click();
['comma', 'tab', 'newline'].forEach(function (d) {
  fakeBtn('bulk-' + d, 'c', 'c');
  fakeTable('p-' + d, [fakeRow([], {'data-bulk-pn': 'PN-1', 'data-bulk-qty': '4'}), fakeRow([], {'data-bulk-pn': 'PN-2'}),
    fakeRow([], {'data-bulk-qty': '2'}), fakeRow([], {'data-bulk-pn': 'PN-3', 'data-bulk-qty': '2.5'})]);
  copyBulkOrderList('p-' + d, 'bulk-' + d, d);
  els['#bulk-' + d].handlers.click();
});
await flush();
process.stdout.write(JSON.stringify({Written: written, Feedback: feedback, Delay: delay, Restored: restored}));`, &got)

	want := []string{
		"A\tB\tC\na1\tb1\tc1\na2\tb2\t",
		"A\tB\na1\tB!\na2\tB!",
		"PN-1,4\nPN-3,2.5",
		"PN-1\t4\nPN-3\t2.5",
		"PN-1\n4\nPN-3\n2.5",
	}
	if strings.Join(got.Written, "|") != strings.Join(want, "|") {
		t.Errorf("written:\n got %q\nwant %q", got.Written, want)
	}
	if got.Feedback != `<i class="bi bi-check-lg"></i> Copied!` || got.Delay != float64(2000) {
		t.Errorf("feedback %v after %v ms, want Copied! after 2000", got.Feedback, got.Delay)
	}
	if got.Restored != `<i class="bi bi-clipboard"></i> Copy for Excel` {
		t.Errorf("label not restored: %v", got.Restored)
	}
}

// The pages wire their copy buttons by these ids/calls; pin them so the extraction can't drop one.
func TestCopySites_PagesKeepCallers(t *testing.T) {
	pages := map[string][]string{
		"static/parts/build_cost.js":           {`copyTableTSV('build-cost-table', 'copy-build-cost'`},
		"templates/pos/po_detail.html":         {`id="copy-bulk-order-btn"`, `copyBulkOrderList('po-line-items-table', 'copy-bulk-order-btn'`},
		"templates/records/test_report.html": {`id="copy-report"`, "window.currentFilteredRows",
			`['Serial Number', 'Part Number', 'Record Date', 'Result Date', 'Result', 'P/F', 'Comment']`,
			"[r.sn, r.snPN, r.date, r.resultDate, r.result, r.pf, r.comment]"},
		"templates/pos/po_print.html":     {`onclick="printPO(this)"`, `id="folder-hint"`, "Folder path copied", "window.print()"},
		"templates/shared/local_dir.html": {`id="dir-path"`, "Copy Path"},
	}
	for path, wants := range pages {
		src := readPageSource(t, path)
		for _, w := range wants {
			if !strings.Contains(src, w) {
				t.Errorf("%s: missing %s", path, w)
			}
		}
	}
}

func TestClipboardWriteTextOnlyInCopyJS(t *testing.T) {
	walkSources(t, func(path, src string) {
		if strings.Contains(src, "navigator.clipboard.writeText") && path != "static/shared/copy.js" {
			t.Errorf("%s writes the clipboard itself; use Copy.copyText or data-copy (static/shared/copy.js)", path)
		}
	})
	if !strings.Contains(readStaticOrEmpty(t, "static/shared/copy.js"), "navigator.clipboard.writeText") {
		t.Error("static/shared/copy.js does not write the clipboard")
	}
}

// Plain copy buttons bind through data-copy, with no inline handler (#516 convention).
func TestCopyButtonsBindByDataAttr(t *testing.T) {
	partials := readTemplate(t, "templates/shared/partials.html")
	abspath := partials[:strings.Index(partials, "{{end}}")]
	if !strings.Contains(abspath, `data-copy="{{.}}"`) || strings.Contains(abspath, "onclick") {
		t.Errorf("abspath_link should copy via data-copy with no onclick:\n%s", abspath)
	}
	local := readTemplate(t, "templates/shared/local_dir.html")
	if !strings.Contains(local, `data-copy data-copy-target="dir-path"`) || strings.Contains(local, "copyDirPath") {
		t.Error(`local_dir.html: Copy Path should use data-copy data-copy-target="dir-path" and no copyDirPath`)
	}
}

// Every page that copies loads copy.js before its callers, and the callers go through Copy.copyText.
func TestCopyJSLoadedAndUsed(t *testing.T) {
	layout := readTemplate(t, "templates/shared/layout.html")
	cp := strings.Index(layout, `<script src="/static/shared/copy.js?v={{.AppVersion}}"></script>`)
	if ts := strings.Index(layout, "/static/table-sort.js"); cp < 0 || cp > ts {
		t.Errorf("layout.html must load copy.js before table-sort.js (copy.js at %d, table-sort.js at %d)", cp, ts)
	}
	if !strings.Contains(readTemplate(t, "templates/pos/po_print.html"), `<script src="/static/shared/copy.js"></script>`) {
		t.Error("po_print.html (no layout) must load /static/shared/copy.js itself")
	}
	for path, src := range map[string]string{
		"static/table-sort.js":               readStatic(t, "static/table-sort.js"),
		"templates/records/test_report.html": readTemplate(t, "templates/records/test_report.html"),
		"templates/pos/po_print.html":        readTemplate(t, "templates/pos/po_print.html"),
	} {
		if !strings.Contains(src, "Copy.copyText(") {
			t.Errorf("%s does not call Copy.copyText", path)
		}
	}
}

// Copy.copyText's feedback, and the delegated data-copy click (buttons added after load work too).
func TestCopyText_Feedback(t *testing.T) {
	var got map[string]any
	runCopyJS(t, []string{"static/shared/copy.js"}, `
var out = {};
async function caseFor(name, html, text, fail) {
  clipboardFails = fail;
  var b = fakeBtn('', html, text);
  out[name + '.ok'] = await Copy.copyText('x', b);
  out[name + '.shown'] = b.innerHTML;
  out[name + '.delay'] = timers.length ? timers[timers.length - 1].ms : null;
  runTimers();
  out[name + '.restored'] = b.innerHTML;
}
await caseFor('label', '<i class="bi bi-clipboard"></i> Copy', ' Copy', false);
await caseFor('labelFail', 'Copy Path', 'Copy Path', true);
await caseFor('icon', '<i class="bi bi-clipboard"></i>', '  ', false);
await caseFor('iconFail', '<i class="bi bi-clipboard"></i>', '', true);
clipboardFails = false;
var b = fakeBtn('', 'Copy Path', 'Copy Path');
await Copy.copyText('1', b); await Copy.copyText('2', b);
runTimers();
out.doubleRestored = b.innerHTML;
out.noBtn = await Copy.copyText('y');
var nav = navigator; navigator = {};
out.noClipboard = await Copy.copyText('z', fakeBtn('', 'Copy', 'Copy'));
navigator = nav;
written = [];
els['#dir-path'] = {textContent: 'C:\\dir'};
var lit = fakeBtn('', '<i></i>', '', {copy: 'C:\\a.pdf'});
var tgt = fakeBtn('', 'Copy Path', 'Copy Path', {copy: '', copyTarget: 'dir-path'});
var plain = fakeBtn('', 'x', 'x');
[lit, tgt, plain].forEach(function (el) { docClicks.forEach(function (fn) { fn({target: el}); }); });
await flush();
out.delegated = written;
process.stdout.write(JSON.stringify(out));`, &got)

	check := `<i class="bi bi-check-lg"></i>`
	want := map[string]any{
		"label.ok": true, "label.shown": check + " Copied!", "label.delay": float64(2000), "label.restored": `<i class="bi bi-clipboard"></i> Copy`,
		"labelFail.ok": false, "labelFail.shown": "Copy failed", "labelFail.delay": float64(2000), "labelFail.restored": "Copy Path",
		"icon.ok": true, "icon.shown": check, "icon.delay": float64(2000), "icon.restored": `<i class="bi bi-clipboard"></i>`,
		"iconFail.ok": false, "iconFail.shown": `<i class="bi bi-x-lg"></i>`, "iconFail.delay": float64(2000), "iconFail.restored": `<i class="bi bi-clipboard"></i>`,
		"doubleRestored": "Copy Path", "noBtn": true, "noClipboard": false,
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %v, want %v", k, got[k], w)
		}
	}
	if d, _ := json.Marshal(got["delegated"]); string(d) != `["C:\\a.pdf","C:\\dir"]` {
		t.Errorf("delegated data-copy clicks wrote %s, want the literal then the target's text", d)
	}
}
