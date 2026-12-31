package main

import (
	"strings"
	"testing"
	"time"

	"arx/internal/attachments"
	"arx/internal/parts"
	"arx/internal/purchasing"
)

func TestOrDash(t *testing.T) {
	n, zero := 7, 0
	day := time.Date(2026, 5, 25, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		in   any
		want string
	}{
		{"", "—"}, {"x", "x"}, {(*int)(nil), "—"}, {&n, "7"}, {&zero, "0"}, {(*time.Time)(nil), "—"}, {&day, "2026-05-25"},
	} {
		if got, err := orDash(c.in); err != nil || got != c.want {
			t.Errorf("orDash(%v) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	if _, err := orDash(1.5); err == nil {
		t.Error("orDash(float64): want an error for an unsupported type")
	}
}

func TestIntOrBlankAndPlural(t *testing.T) {
	zero := 0
	if got := intOrBlank(nil); got != "" {
		t.Errorf("intOrBlank(nil) = %q, want blank", got)
	}
	if got := intOrBlank(&zero); got != "0" {
		t.Errorf("intOrBlank(0) = %q, want 0 (only NULL is blank)", got)
	}
	for n, want := range map[int]string{0: "0 lots", 1: "1 lot", 2: "2 lots"} {
		if got := plural(n, "lot"); got != want {
			t.Errorf("plural(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestBreadcrumbPartial(t *testing.T) {
	m, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	render := func(partial string, args ...any) string {
		cs, err := crumbs(args...)
		if err != nil {
			t.Fatal(err)
		}
		return renderToString(t, m["popouts"], partial, cs)
	}
	requireAll(t, "block", render("breadcrumb", "Forms", "/records", "A<1>", "/forms/1/records", "Edit"), []string{
		`<nav aria-label="breadcrumb" class="mb-3">`, `<ol class="breadcrumb">`,
		`<li class="breadcrumb-item"><a href="/records">Forms</a></li>`,
		`<li class="breadcrumb-item"><a href="/forms/1/records">A&lt;1&gt;</a></li>`,
		`<li class="breadcrumb-item active">Edit</li>`}, nil)
	requireAll(t, "inline", render("breadcrumb_inline", "Forms", "/records", nil),
		[]string{`<nav aria-label="breadcrumb">`, `<ol class="breadcrumb mb-0">`, `<li class="breadcrumb-item active"></li>`}, nil)
	if _, err := crumbs("Forms", "/records"); err == nil {
		t.Error("crumbs without a current page: want an error")
	}
}

func TestReleaseStatusBadge(t *testing.T) {
	m, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	for code, want := range map[string]string{"U": `bg-info text-dark">Under Review`, "A": `bg-success">Active`, "D": `bg-danger">Deprecated`, "": "—"} {
		requireContains(t, "release_status_badge "+code, renderToString(t, m["popouts"], "release_status_badge", code), want)
	}
}

// TestAttachmentPagePartials covers duplicate_warning_alert and attachment_kebab (#582) on both
// pages: each posts to its own owner's URLs with the field names its handler reads.
func TestAttachmentPagePartials(t *testing.T) {
	primary := 9101
	warning := func(attID, imported string) map[string]string {
		return map[string]string{"AttID": attID, "Imported": imported, "DupURL": "/part/9/attachments", "DupLabel": "RAW-9",
			"FileName": "LOCAL:a.pdf", "Category": "Photo", "Rev": "B", "OrderID": "3", "Comment": "c1", "VendorScope": "s:1",
			"FilePath": "LOCAL:a.pdf", "Notes": "n1", "SortOrder": "2"}
	}
	partPage := func(w map[string]string) string {
		return executeKeyed(t, "layout:parts/part_attachments.html", "layout", coreLayoutFakeData(map[string]any{
			"ActiveTab": "parts", "ActiveDetailTab": "attachments", "TestMode": false, "UserLoc": time.UTC,
			"Part": parts.Part{ID: 3005, PartNumber: "ASM-1", PrimaryAttachmentID: &primary}, "DuplicateWarning": w,
			"Attachments": []parts.Attachment{{ID: 9101, FileName: "LOCAL:d.pdf"}, {ID: 9102, FileName: "https://example.com/x"}}}))
	}
	supplierPage := func(w map[string]string) string {
		return executeKeyed(t, "layout:suppliers/supplier_attachments.html", "layout", coreLayoutFakeData(map[string]any{
			"ActiveTab": "suppliers", "ActiveDetailTab": "attachments", "TestMode": false, "UserLoc": time.UTC,
			"Supplier": purchasing.Supplier{ID: 1001, Name: "Acme", PrimaryAttachmentID: &primary}, "DuplicateWarning": w,
			"Attachments": []attachments.CompanyAttachment{{ID: 9101, FilePath: "LOCAL:d.pdf"}, {ID: 9102, FilePath: "https://example.com/x"}}}))
	}

	out := partPage(warning("9102", "1"))
	requireAll(t, "part", out, []string{
		`action="/part/3005/attachments/9102" class="d-inline"`, `action="/part/3005/attachments" class="d-inline"`,
		`name="FILFileName" value="LOCAL:a.pdf"`, `name="category" value="Photo"`, `name="FILPNRev" value="B"`, `name="order_id" value="3"`,
		`name="comment" value="c1"`, `name="vendor_scope" value="s:1"`, `name="confirm_duplicate" value="1"`, `name="discard_import" value="LOCAL:a.pdf"`,
		`action="/part/3005/primary_attachment"`, `name="filid" value="9102"`, `href="/part/3005/attachments?edit=9101#edit-form"`,
		`action="/part/3005/attachments/9101/delete"`, "Generate thumbnail", "DOC_CONTROL_ROOT is not configured"},
		[]string{`name="filid" value="9101"`}) // already preferred, so no "Set preferred"
	if n := strings.Count(out, `data-generate-thumbnail="`); n != 1 {
		t.Errorf("thumbnail action on %d rows, want 1 (local PDFs only)", n)
	}

	supplierOut := supplierPage(warning("", ""))
	requireAll(t, "supplier", supplierOut, []string{
		`action="/supplier/1001/attachments" class="d-inline"`, `name="file_path" value="LOCAL:a.pdf"`, `name="notes" value="n1"`,
		`name="sort_order" value="2"`, `name="confirm_duplicate" value="1"`,
		`action="/supplier/1001/primary_attachment"`, `name="attachment_id" value="9102"`, `action="/supplier/1001/attachments/9102/delete"`},
		[]string{`name="discard_import"`, "data-generate-thumbnail"})

	// The preferred attachment (9101) has the badge, the other one the menu item (#692).
	for page, c := range map[string]struct{ out, tip string }{
		"part": {out, "Shown in the part's header"}, "supplier": {supplierOut, "Shown on the supplier's page"},
	} {
		badge := `<span class="badge bg-success me-1" data-bs-toggle="tooltip" title="` + c.tip + `">Preferred</span>`
		if n := strings.Count(c.out, badge); n != 1 {
			t.Errorf("%s: %d Preferred badges, want 1", page, n)
		}
		if n := strings.Count(c.out, ">Set preferred</button>"); n != 1 {
			t.Errorf("%s: %d \"Set preferred\" items, want 1", page, n)
		}
		if strings.Contains(c.out, "&#9733;") || strings.Contains(c.out, "Set as default") {
			t.Errorf("%s: still has the star or \"Set as default\"", page)
		}
	}
}

// The attachment that represents a part or supplier is called "preferred" wherever it is shown (#692).
func TestPreferredAttachmentWording(t *testing.T) {
	part, supplier := parts.Part{ID: 7}, purchasing.Supplier{ID: 7}
	att := &parts.Attachment{FileName: "LOCAL:a.pdf"}
	for _, c := range []struct {
		name, page string
		data       map[string]any
		want       []string
	}{
		{"part", "parts/part_detail.html", map[string]any{"Part": part, "PrimaryAtt": att},
			[]string{"Preferred Attachment</div>", "Preferred</strong>"}},
		{"part without one", "parts/part_detail.html", map[string]any{"Part": part}, []string{"No preferred attachment set."}},
		{"part details", "parts/part_details.html", map[string]any{"Part": part}, []string{"<strong>Preferred Attachment ID:</strong>"}},
		{"supplier", "suppliers/supplier_detail.html", map[string]any{"Supplier": supplier, "PrimaryAtt": map[string]any{"FilePath": "LOCAL:a.pdf", "Notes": ""}},
			[]string{"<strong>Preferred:</strong>"}},
		{"supplier without one", "suppliers/supplier_detail.html", map[string]any{"Supplier": supplier}, []string{"No preferred attachment set."}},
	} {
		requireAll(t, c.name, renderPageContent(t, c.page, c.data), c.want,
			[]string{"Primary Attachment", "Primary</strong>", "primary attachment", "<strong>Default:</strong>", "default attachment"})
	}
}
