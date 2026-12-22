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

func readStatic(t *testing.T, path string) string {
	t.Helper()
	b, err := fs.ReadFile(staticFS, path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The shared typeahead (#516) binds by these ids/names; pin them so the extraction can't drop one.
func TestTypeaheadPages_KeepInputsAndIdFields(t *testing.T) {
	pages := map[string][]string{
		"templates/contacts/contact_edit.html":    {`id="supplier_name"`, `id="CNSUID" name="CNSUID"`},
		"templates/parts/part_pricing.html":       {`id="add_price_supplier_name"`, `id="add_price_supplier_id" name="supplier_id"`},
		"templates/parts/part_pricing_form.html":  {`id="supplier_name"`, `id="supplier_id" name="supplier_id"`},
		"templates/parts/part_sourcing.html":      {`id="edit_supplier_name"`, `id="edit_supplier_id"`, `id="add_supplier_name"`, `id="add_supplier_id"`},
		"templates/settings/_tab_preferences.html": {`id="po_default_receiver_name"`, `id="po_default_receiver_id"`},
		"templates/pos/po_edit.html": {`id="supplier_name"`, `id="supplier_id"`, `id="supplier_contact"`,
			`id="receiver_name"`, `id="receiver_id"`, `id="receiver_contact"`, `id="line-items-tbody"`,
			`[POLPNPartNumber]`, `[POLDesc]`, `[POLPNID]`, `[POLQty]`, `[POLCost]`, `[POLRev]`, `[VendorPN]`},
		"templates/parts/part_bom_edit.html": {`id="bom-tbody"`, `bom-pn-input`, `bom-desc-input`, `[PLPNID]`, `[PLQty]`},
		"templates/records/record_new.html": {`id="serial_number"`, `data-prefix=`, `data-pad=`, `name="suggested_serial_number"`,
			`id="sn_existing_badge"`, `id="sn_pattern_badge"`, `id="bom_pnid"`},
	}
	for path, wants := range pages {
		src := readTemplate(t, path)
		for _, w := range wants {
			if !strings.Contains(src, w) {
				t.Errorf("%s: missing %s", path, w)
			}
		}
	}
}

// escHtml in app.js is the one every page shares (#516): null-safe and quote-escaping.
func TestEscHtmlBehaviour_AppJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH")
	}
	js := jsFunc(t, readStatic(t, "static/shared/app.js"), "escHtml") +
		`process.stdout.write(JSON.stringify([escHtml(null), escHtml(undefined), escHtml(0), escHtml('<a href="x">&</a>')]));`
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(node, "-e", js)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node: %v\n%s", err, stderr.String())
	}
	var got []string
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("bad node output %q: %v", stdout.String(), err)
	}
	want := []string{"", "", "0", "&lt;a href=&quot;x&quot;&gt;&amp;&lt;/a&gt;"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("case %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

// typeaheadPageKinds is how many inputs of each typeahead kind each page declares (#516).
var typeaheadPageKinds = map[string]map[string]int{
	"templates/contacts/contact_edit.html":   {`data-typeahead="supplier"`: 1},
	"templates/parts/part_pricing.html":      {`data-typeahead="supplier"`: 1},
	"templates/parts/part_pricing_form.html": {`data-typeahead="supplier"`: 1},
	"templates/parts/part_sourcing.html":     {`data-typeahead="supplier"`: 2, `data-typeahead-supplier-only`: 2},
	"templates/settings/_tab_preferences.html": {`data-typeahead="supplier"`: 1},
	"templates/pos/po_edit.html":             {`data-typeahead="supplier"`: 2, `data-typeahead="part"`: 6, `data-typeahead-clear-field="POLPNID"`: 3},
	"templates/parts/part_bom_edit.html":     {`data-typeahead="part"`: 4, `data-typeahead-clear-field="PLPNID"`: 4},
	"templates/records/record_new.html":      {`data-typeahead="local"`: 1},
}

// walkSources calls fn for every .html/.js file in the embedded templates and static trees.
func walkSources(t *testing.T, fn func(path, src string)) {
	t.Helper()
	for _, fsys := range []fs.FS{templatesFS, staticFS} {
		err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !(strings.HasSuffix(path, ".html") || strings.HasSuffix(path, ".js")) {
				return err
			}
			b, err := fs.ReadFile(fsys, path)
			if err != nil {
				return err
			}
			fn(path, string(b))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func readStaticOrEmpty(t *testing.T, path string) string {
	t.Helper()
	b, err := fs.ReadFile(staticFS, path)
	if err != nil {
		t.Errorf("%s: %v", path, err)
	}
	return string(b)
}

func TestEscHtmlDefinedOnlyInAppJS(t *testing.T) {
	re := regexp.MustCompile(`function\s+escHtml\s*\(`)
	walkSources(t, func(path, src string) {
		if re.MatchString(src) && path != "static/shared/app.js" {
			t.Errorf("%s defines its own escHtml; use the one in static/shared/app.js", path)
		}
	})
}

func TestPriceHistoryUsesSharedEscHtml(t *testing.T) {
	src := readStatic(t, "static/parts/price_history.js")
	if strings.Contains(src, "function esc(") {
		t.Error("price_history.js defines its own esc; use escHtml from shared/app.js")
	}
	if !strings.Contains(src, "escHtml(") {
		t.Error("price_history.js does not call escHtml")
	}
}

func TestSupplierTypeaheadRemoved(t *testing.T) {
	if _, err := fs.Stat(staticFS, "static/shared/supplier-typeahead.js"); err == nil {
		t.Error("static/shared/supplier-typeahead.js still exists")
	}
	old := []string{"supplier-typeahead.js", "setupSupplierTypeahead", "setupPartAutocomplete", "setupPartTypeahead", "function makeDropdown"}
	walkSources(t, func(path, src string) {
		for _, o := range old {
			if strings.Contains(src, o) {
				t.Errorf("%s still contains %s", path, o)
			}
		}
	})
}

func TestSearchDropdownBuiltOnlyInTypeahead(t *testing.T) {
	walkSources(t, func(path, src string) {
		if strings.Contains(src, "search-dropdown") && path != "static/shared/typeahead.js" {
			t.Errorf("%s builds a search-dropdown; use static/shared/typeahead.js", path)
		}
	})
}

func TestTypeaheadJSLoadedByLayout(t *testing.T) {
	readStaticOrEmpty(t, "static/shared/typeahead.js")
	layout := readTemplate(t, "templates/shared/layout.html")
	app := strings.Index(layout, `/static/shared/app.js?v={{.AppVersion}}`)
	ta := strings.Index(layout, `<script src="/static/shared/typeahead.js?v={{.AppVersion}}"></script>`)
	if ta < 0 || ta < app {
		t.Errorf("layout.html must load /static/shared/typeahead.js after app.js (app.js at %d, typeahead.js at %d)", app, ta)
	}
}

func TestTypeaheadInputsDeclareDataTypeahead(t *testing.T) {
	for path, counts := range typeaheadPageKinds {
		src := readTemplate(t, path)
		for attr, want := range counts {
			if got := strings.Count(src, attr); got != want {
				t.Errorf("%s: %s appears %d times, want %d", path, attr, got, want)
			}
		}
	}
}

func TestTypeaheadJSContract(t *testing.T) {
	src := readStaticOrEmpty(t, "static/shared/typeahead.js")
	for _, w := range []string{"typeahead:select", "MutationObserver", "/api/suppliers/search", "/api/parts/search",
		"supplier_only=1", "search-dropdown-desc", "window.Typeahead"} {
		if !strings.Contains(src, w) {
			t.Errorf("typeahead.js: missing %s", w)
		}
	}
	if !regexp.MustCompile(`\b200\)`).MatchString(src) {
		t.Error("typeahead.js: blur-close delay is not 200 ms")
	}
	if regexp.MustCompile(`\b180\b`).MatchString(src) {
		t.Error("typeahead.js: still has a 180 ms delay")
	}
}

// readPageSource reads a template or a static script.
func readPageSource(t *testing.T, path string) string {
	if strings.HasPrefix(path, "static/") {
		return readStatic(t, path)
	}
	return readTemplate(t, path)
}

// Page-owned follow-ups after a selection stay on their page, hooked to the shared module.
func TestPageOwnedHooksPresent(t *testing.T) {
	hooks := map[string][]string{
		"static/pos/po_edit.js":              {"typeahead:select", "refreshContacts", "/api/supplier-part", "recalcTotal()"},
		"static/parts/bom_edit.js":           {"typeahead:select", `[name$="[PLQty]"]`},
		"static/records/record_new.js":       {"Typeahead.setItems", "typeahead:select"},
	}
	for path, wants := range hooks {
		src := readPageSource(t, path)
		for _, w := range wants {
			if !strings.Contains(src, w) {
				t.Errorf("%s: missing %s", path, w)
			}
		}
	}
}

func TestSearchDropdownCSSPresent(t *testing.T) {
	css := readStatic(t, "static/app.css")
	for _, sel := range []string{".search-dropdown {", ".search-dropdown-item {", ".search-dropdown-desc {"} {
		if !strings.Contains(css, sel) {
			t.Errorf("app.css: missing %s", sel)
		}
	}
}

// Retyping a PO line's part number unlinks it until a part is picked; rewording the description
// keeps the link (#543).
func TestPOEditClearsPartIDOnPartNumberOnly(t *testing.T) {
	src := readTemplate(t, "templates/pos/po_edit.html")
	const attr = `data-typeahead-clear-field="POLPNID"`
	pn, desc := 0, 0
	for _, tag := range regexp.MustCompile(`<input[^>]*>`).FindAllString(src, -1) {
		switch {
		case strings.Contains(tag, `[POLPNPartNumber]"`):
			pn++
			if !strings.Contains(tag, attr) {
				t.Errorf("part number input lacks %s: %s", attr, tag)
			}
		case strings.Contains(tag, `[POLDesc]"`):
			desc++
			if strings.Contains(tag, attr) {
				t.Errorf("description input must not clear POLPNID: %s", tag)
			}
		}
	}
	if pn != 3 || desc != 3 {
		t.Errorf("found %d part number and %d description inputs, want 3 each", pn, desc)
	}
}
