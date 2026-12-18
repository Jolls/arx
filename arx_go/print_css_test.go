package main

import (
	"io/fs"
	"strings"
	"testing"
)

// po_print and record_print share their print-page CSS through one static
// stylesheet and one set of .doc-* class names (#517, F2#4).
func TestPrintPages_SharedStylesheet(t *testing.T) {
	if _, err := fs.Stat(staticFS, "static/shared/print.css"); err != nil {
		t.Errorf("static/shared/print.css: %v", err)
	}
	for _, page := range []string{"templates/pos/po_print.html", "templates/records/record_print.html"} {
		src := readTemplate(t, page)
		if !strings.Contains(src, `<link rel="stylesheet" href="/static/shared/print.css">`) {
			t.Errorf("%s does not link print.css", page)
		}
		style := src[strings.Index(src, "<style>"):strings.Index(src, "</style>")]
		for _, shared := range []string{".print-btn {", ".doc-header {", ".meta-strip {", "table {", "body {"} {
			if strings.Contains(style, shared) {
				t.Errorf("%s still has the shared rule %q inline", page, shared)
			}
		}
	}
	po := readTemplate(t, "templates/pos/po_print.html")
	for _, old := range []string{"po-doc", "po-header", "po-meta"} {
		if strings.Contains(po, old) {
			t.Errorf("po_print.html still uses %q", old)
		}
	}
}
