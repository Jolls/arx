package main

import (
	"io/fs"
	"strings"
	"testing"

	"arx/internal/auth"
	"arx/internal/parts"
	"arx/internal/settings"
)

// settingsPageData is a connected admin's settings page with a little of everything.
func settingsPageData(extra map[string]any) map[string]any {
	data := map[string]any{
		"Connected":             true,
		"CanEditConnection":     true,
		"ActiveDBName":          "ArxDev",
		"DBServer":              "db.example.test",
		"DBName":                "ArxProd",
		"DBUser":                "arxuser",
		"DBSSLMode":             "verify-full",
		"TestDBSSLMode":         "",
		"TestDBName":            "ArxDev",
		"DocControlRoot":        `C:\DocControl`,
		"PODefaultReceiverID":   7,
		"PODefaultReceiverName": "Acme Receiving",
		"PODefaultContactID":    3,
		"POSuppliers":           []settings.Option{{ID: 7, Name: "Acme Receiving"}},
		"POContacts":            []settings.Option{{ID: 3, Name: "Pat Buyer"}},
		"AccentThemes":          accentThemes,
		"AccentColor":           "blue",
		"Timezones":             commonTimezones,
		"Timezone":              "",
		"LandingPresets":        landingPresets,
		"LandingRoute":          "/parts",
		"PartCategories": []parts.Category{
			{Code: "ASM", Label: "Assembly", Description: "Built here", CategoryTabs: parts.CategoryTabs{BOM: true}},
			{Code: "RES", Label: "Resistor", Purchased: true, CategoryTabs: parts.DefaultCategoryTabs},
		},
		"PartNumbering": parts.DefaultBaseNumberConfig(),
		"NamedQueries": []NamedQueryRow{
			{ID: 1, Name: "nq_alpha", SQL: "SELECT 1", ResultType: "single", Active: true, Updated: "2026-12-01"},
			{ID: 2, Name: "nq_beta", SQL: "SELECT 2", ResultType: "list"},
		},
		"Users": []map[string]any{
			{"ID": 2, "Username": "pat", "DisplayName": "Pat", "IsActive": true},
		},
		"ReleaseNotes": "Arx v0.8.0",
		"ActiveTab":    "settings",
		"CurrentUser":  &auth.User{ID: 1, Username: "admin", IsAdmin: true},
	}
	for k, v := range extra {
		data[k] = v
	}
	return coreLayoutFakeData(data)
}

func renderSettingsPage(t *testing.T, extra map[string]any) string {
	t.Helper()
	return executeKeyed(t, "layout:settings/settings.html", "layout", settingsPageData(extra))
}

// between returns the text from the first start to the next end after it.
func between(t *testing.T, s, start, end string) string {
	t.Helper()
	i := strings.Index(s, start)
	if i < 0 {
		t.Fatalf("missing %q", start)
	}
	j := strings.Index(s[i:], end)
	if j < 0 {
		t.Fatalf("missing %q after %q", end, start)
	}
	return s[i : i+j]
}

func TestSettingsPageRenders(t *testing.T) {
	out := renderSettingsPage(t, nil)
	var want []string
	for _, id := range []string{"connection", "configuration", "named-queries", "users", "preferences", "release-notes"} {
		want = append(want, `id="tab-`+id+`"`, `data-tab="`+id+`"`)
	}
	for _, n := range []string{"test_mode", "debug_mode", "db_server", "db_name", "db_user", "db_password",
		"test_db_server", "test_db_name", "test_db_user", "test_db_password",
		"doc_control_root", "po_folder_root", "supplier_files_root", "image_root",
		"attachment_categories", "digikey_client_id", "digikey_client_secret", "company_logo", "cat_count",
		"separator", "segment_index", "width", "mode", "floor", "numbering_doc_part_number",
		"username", "display_name", "password", "po_default_receiver_id", "po_default_contact_id",
		"accent_color", "timezone", "landing_choice", "custom_route"} {
		want = append(want, `name="`+n+`"`)
	}
	want = append(want, `value="db.example.test"`, `value="C:\DocControl"`, `value="ASM"`, `value="RES"`,
		`value="nq_alpha"`, `value="nq_beta"`, `id="cat-row-tmpl"`, `id="nq-row-tmpl"`, `id="nq-test-panel"`,
		`id="po_default_receiver_name"`, `data-typeahead="supplier"`, "Pat Buyer (3)", "Arx v0.8.0")
	requireContains(t, "settings page", out, want...)

	if n := strings.Count(out, `class="cat-row"`); n != 3 {
		t.Errorf("cat-row count = %d, want 3 (2 rows + template)", n)
	}
	if n := strings.Count(out, `class="nq-row"`); n != 3 {
		t.Errorf("nq-row count = %d, want 3 (2 rows + template)", n)
	}

	cats := between(t, out, `<tbody id="cat-rows">`, `</tbody>`)
	asm := between(t, cats, `value="ASM"`, `</tr>`)
	res := between(t, cats, `value="RES"`, `</tr>`)
	if !strings.Contains(asm, `data-f="bom" checked`) || strings.Contains(asm, `data-f="purchased" checked`) || strings.Contains(asm, `data-f="orders" checked`) {
		t.Errorf("ASM row checkbox states wrong:\n%s", asm)
	}
	for _, f := range []string{"purchased", "orders", "pricing", "mfgparts", "suppliers", "inventory"} {
		if !strings.Contains(res, `data-f="`+f+`" checked`) {
			t.Errorf("RES row: %s not checked", f)
		}
	}
	if strings.Contains(res, `data-f="bom" checked`) {
		t.Error("RES row: bom checked")
	}

	catTmpl := between(t, out, `id="cat-row-tmpl"`, `</template>`)
	if n := strings.Count(catTmpl, " checked"); n != 5 {
		t.Errorf("new category row: %d checked, want 5 (orders/pricing/mfgparts/suppliers/inventory)", n)
	}
	for _, f := range []string{"purchased", "bom"} {
		if strings.Contains(catTmpl, `data-f="`+f+`" checked`) {
			t.Errorf("new category row: %s checked", f)
		}
	}

	nqTmpl := between(t, out, `id="nq-row-tmpl"`, `</template>`)
	for _, w := range []string{"nq-discard", `value="list" selected`, `data-f="active" checked`} {
		if !strings.Contains(nqTmpl, w) {
			t.Errorf("new named-query row missing %q", w)
		}
	}
	nqRows := between(t, out, `<tbody id="nq-rows">`, `</tbody>`)
	if strings.Contains(nqRows, "nq-discard") {
		t.Error("saved named-query rows have a discard button")
	}
	alpha := between(t, nqRows, `value="nq_alpha"`, `</tr>`)
	beta := between(t, nqRows, `value="nq_beta"`, `</tr>`)
	if !strings.Contains(alpha, `value="single" selected`) || !strings.Contains(alpha, `data-f="active" checked`) || !strings.Contains(alpha, "2026-12-01") {
		t.Errorf("nq_alpha row wrong:\n%s", alpha)
	}
	if !strings.Contains(beta, `value="list" selected`) || strings.Contains(beta, `data-f="active" checked`) {
		t.Errorf("nq_beta row wrong:\n%s", beta)
	}
}

// Part Categories has a description per row and a tooltip on every settings column (#671).
func TestSettingsCategoryDescriptionsAndTooltips(t *testing.T) {
	out := renderSettingsPage(t, nil)
	cats := between(t, out, `<tbody id="cat-rows">`, `</tbody>`)
	requireContains(t, "ASM row", between(t, cats, `value="ASM"`, `</tr>`), `data-f="description" maxlength="255" value="Built here"`)
	for name, row := range map[string]string{
		"RES row":      between(t, cats, `value="RES"`, `</tr>`),
		"new-row tmpl": between(t, out, `id="cat-row-tmpl"`, `</template>`),
	} {
		if strings.Contains(between(t, row, `data-f="description"`, `>`), "value=") {
			t.Errorf("%s: description has a value", name)
		}
	}
	for col, tip := range map[string]string{
		"Purchased": "Bought from a vendor. Create RFQs orders the part itself. When off, it orders the parts on its BOM instead, and skips a part with no BOM.",
		"BOM":       "Turns on the BOM tab so you can add the first line. A part that already has a BOM always shows the tab.",
		"Orders":    "Turns on the Order History tab, which lists the part's purchase orders.",
		"Pricing":   "Turns on the Pricing and Price History tabs.",
		"Mfg Parts": "Turns on the Mfg Parts tab, which lists manufacturers and their part numbers.",
		"Suppliers": "Turns on the Suppliers tab, which lists who sells the part.",
		"Inventory": "Turns on the Transactions tab. Builds take these parts from stock, and skip them when this is off.",
	} {
		requireContains(t, "settings page", out, `<span data-bs-toggle="tooltip" title="`+tip+`">`+col+`</span>`)
	}
}

func TestSettingsPageConnectionOnly(t *testing.T) {
	out := renderSettingsPage(t, map[string]any{"Connected": false, "ConnectionOnly": true, "CurrentUser": nil})
	if !strings.Contains(between(t, out, `name="db_server"`, `>`), "readonly") {
		t.Error("db_server not readonly when signed out")
	}
	if strings.Contains(out, "File Paths") || strings.Contains(out, `name="doc_control_root"`) {
		t.Error("File Paths shown when signed out")
	}
	if strings.Contains(out, `name="debug_mode"`) {
		t.Error("Debug Mode shown when signed out")
	}
}

// settingsTemplateFiles returns settings.html plus its _-prefixed partials.
func settingsTemplateFiles(t *testing.T) map[string]string {
	t.Helper()
	files, err := fs.Glob(templatesFS, "templates/settings/_*.html")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range append(files, "templates/settings/settings.html") {
		out[f] = readTemplate(t, f)
	}
	return out
}

func TestSettingsScriptStatic(t *testing.T) {
	js := readStaticOrEmpty(t, "static/settings/settings.js")
	for _, w := range []string{"typeahead:select", "escHtml(", "d-none", "data-settings"} {
		if !strings.Contains(js, w) {
			t.Errorf("settings.js: missing %s", w)
		}
	}
	for _, bad := range []string{"nqEscape", "event.target", "style.display"} {
		if strings.Contains(js, bad) {
			t.Errorf("settings.js: still has %s", bad)
		}
	}
	if !strings.Contains(readTemplate(t, "templates/settings/settings.html"), `src="/static/settings/settings.js`) {
		t.Error("settings.html does not load settings.js")
	}
}

func TestSettingsPartialsNotPages(t *testing.T) {
	m, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	for k := range m {
		if strings.Contains(k, "/_") {
			t.Errorf("partial parsed as a page: %s", k)
		}
	}
	tm := m["layout:settings/settings.html"]
	for _, name := range []string{"settings_tab_connection", "settings_tab_configuration", "settings_tab_named_queries",
		"settings_tab_users", "settings_tab_preferences", "settings_tab_release_notes",
		"settings_input_row", "settings_cat_row", "settings_nq_row"} {
		if tm == nil || tm.Lookup(name) == nil {
			t.Errorf("settings page does not define %s", name)
		}
	}
}

func TestSettingsLandingPlaceholder(t *testing.T) {
	out := renderSettingsPage(t, nil)
	if !strings.Contains(out, "f.col-pn=") || strings.Contains(out, "f0=") {
		t.Error("landing placeholder still uses the retired f0= form")
	}
}
