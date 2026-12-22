package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// layoutLoadDriverJS runs the layout's shared scripts in order in one vm context (one global
// lexical scope, as in the browser), fires the recorded DOMContentLoaded listeners, and
// reports any throw plus which globals came out undefined.
const layoutLoadDriverJS = `
const vm = require('vm');
const input = JSON.parse(require('fs').readFileSync(0, 'utf8'));
const listeners = [];
const el = () => ({ addEventListener() {}, querySelector: () => null, querySelectorAll: () => [],
	classList: { add() {}, remove() {}, contains: () => false, toggle() {} }, dataset: {}, style: {},
	setAttribute() {}, getAttribute: () => null, closest: () => null, appendChild() {} });
const ctx = {
	document: {
		addEventListener: (type, fn) => listeners.push([type, fn]),
		querySelector: () => null, querySelectorAll: () => [], getElementById: () => null,
		createElement: el, body: el(), documentElement: el(),
	},
	matchMedia: () => ({ matches: false, addEventListener() {} }),
	location: { pathname: '/', search: '', hash: '', href: 'http://x/' },
	localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
	sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
	history: { replaceState() {} },
	ResizeObserver: class { observe() {} disconnect() {} },
	MutationObserver: class { observe() {} disconnect() {} },
	getComputedStyle: () => ({}),
	CSS: { escape: s => s },
	bootstrap: { Dropdown: { getOrCreateInstance: () => ({}) } },
	fetch: () => new Promise(() => {}),
	performance: { now: () => 0 },
	URL, URLSearchParams, console, setTimeout, clearTimeout,
	addEventListener() {},
};
ctx.window = ctx;
vm.createContext(ctx);
const out = { error: '', undef: [] };
try {
	for (const f of input.files) new vm.Script(f.src, { filename: f.path }).runInContext(ctx);
	for (const [type, fn] of listeners) if (type === 'DOMContentLoaded') fn();
	for (const name of input.globals)
		if (vm.runInContext('typeof ' + name, ctx) === 'undefined') out.undef.push(name);
} catch (e) { out.error = String(e && e.stack || e); }
process.stdout.write(JSON.stringify(out));
`

// layoutSharedScripts lists, in document order, the /static/shared/*.js files layout.html loads
// from app.js on.
func layoutSharedScripts(t *testing.T) []string {
	t.Helper()
	b, err := fs.ReadFile(templatesFS, "templates/shared/layout.html")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, m := range regexp.MustCompile(`<script src="/(static/shared/[\w-]+\.js)\?v=`).FindAllStringSubmatch(string(b), -1) {
		if m[1] == "static/shared/app.js" || len(paths) > 0 {
			paths = append(paths, m[1])
		}
	}
	if len(paths) == 0 {
		t.Fatal("layout.html: no static/shared/app.js script tag")
	}
	return paths
}

// TestLayoutScriptsLoadInOrder loads the layout's shared JS in order under node, so a global
// redeclared across files, or one used at load time before the file defining it, fails (#562).
func TestLayoutScriptsLoadInOrder(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH")
	}
	type file struct {
		Path string `json:"path"`
		Src  string `json:"src"`
	}
	var files []file
	for _, p := range layoutSharedScripts(t) {
		files = append(files, file{p, readStatic(t, p)})
	}
	globals := []string{"escHtml", "fetchJSON", "exportCSV", "loadListRows", "renderRows", "initColumnOrder",
		"syncColWidths", "markScrollingTables", "wireImgHoverPreview", "buildBOMSubRow"}
	in, _ := json.Marshal(map[string]any{"files": files, "globals": globals})
	cmd := exec.Command(node, "-e", layoutLoadDriverJS)
	cmd.Stdin = bytes.NewReader(in)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node: %v\n%s", err, stderr.String())
	}
	var out struct {
		Error string   `json:"error"`
		Undef []string `json:"undef"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", stdout.String(), err)
	}
	if out.Error != "" {
		t.Fatalf("loading %d layout scripts threw: %s", len(files), out.Error)
	}
	if len(out.Undef) > 0 {
		t.Errorf("undefined after load: %s", strings.Join(out.Undef, ", "))
	}
}

// TestAppJSSplit_FeatureFilesDefineEntryPoints: each feature split out of shared/app.js (#562)
// lives in its own file.
func TestAppJSSplit_FeatureFilesDefineEntryPoints(t *testing.T) {
	want := map[string][]string{
		"static/shared/list.js":           {"function loadListRows(", "function exportCSV(", "const ROW_BUILDERS", "function saveFilterStateToURL("},
		"static/shared/columns.js":        {"function initColumnOrder(", "function initColumnResize(", "data-col-table"},
		"static/shared/popout.js":         {"TTL_MS = 45000"},
		"static/shared/section-tabs.js":   {".section-popdown", "arx.section."},
		"static/shared/scroll-regions.js": {"function markScrollingTables("},
		"static/shared/detail-tabs.js":    {".detail-tabs .detail-tab.active"},
		"static/shared/img-hover.js":      {"function wireImgHoverPreview("},
		"static/reports/dashboard.js":     {"data-dashboard-card"},
	}
	for path, subs := range want {
		src := readStaticOrEmpty(t, path)
		for _, s := range subs {
			if !strings.Contains(src, s) {
				t.Errorf("%s: missing %q", path, s)
			}
		}
	}
}

// TestAppJSSplit_AppJSKeepsOnlyHelpers: app.js keeps the shared helpers and nothing feature-specific.
func TestAppJSSplit_AppJSKeepsOnlyHelpers(t *testing.T) {
	src := readStatic(t, "static/shared/app.js")
	for _, s := range []string{"function escHtml(", "function fetchJSON(", "function useFixedDropdownStrategy("} {
		if !strings.Contains(src, s) {
			t.Errorf("app.js: missing %q", s)
		}
	}
	for _, s := range []string{"ROW_BUILDERS", "function loadListRows", "initColumnOrder", "TTL_MS", "section-popdown",
		"markScrollingTables", "wireImgHoverPreview", "data-dashboard-card", "detail-tab"} {
		if strings.Contains(src, s) {
			t.Errorf("app.js still contains %q", s)
		}
	}
}

// TestAppJSSplit_DashboardLoaderOnlyOnDashboardPage: the single-tab dashboard loader is loaded by
// reports/dashboard.html alone, not the layout.
func TestAppJSSplit_DashboardLoaderOnlyOnDashboardPage(t *testing.T) {
	tag := `<script src="/static/reports/dashboard.js?v={{.AppVersion}}"></script>`
	b, err := fs.ReadFile(templatesFS, "templates/reports/dashboard.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), tag) {
		t.Errorf("reports/dashboard.html: missing %s", tag)
	}
	walkSources(t, func(path, src string) {
		if strings.HasSuffix(path, ".html") && path != "templates/reports/dashboard.html" && strings.Contains(src, "reports/dashboard.js") {
			t.Errorf("%s loads reports/dashboard.js; only reports/dashboard.html should", path)
		}
		if strings.HasSuffix(path, ".js") && path != "static/reports/dashboard.js" && strings.Contains(src, "dashboardCard") {
			t.Errorf("%s still has the dashboard card loader", path)
		}
	})
}

// TestAppJSSplit_LayoutScriptOrder pins the shared script order; list.js must precede columns.js
// because its DOMContentLoaded listener sets colTable before the column-visibility one reads it.
func TestAppJSSplit_LayoutScriptOrder(t *testing.T) {
	want := []string{"app", "list", "columns", "popout", "section-tabs", "scroll-regions", "detail-tabs", "img-hover", "tree", "typeahead", "confirm", "popovers", "whats-new"}
	var got []string
	for _, p := range layoutSharedScripts(t) {
		got = append(got, strings.TrimSuffix(strings.TrimPrefix(p, "static/shared/"), ".js"))
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("layout.html shared scripts = %v, want %v", got, want)
	}
}
