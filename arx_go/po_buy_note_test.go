package main

import (
	"testing"

	"arx/internal/parts"
)

// A part whose category isn't Purchased gets a note on a PO line (#691).
func TestNotBoughtNote(t *testing.T) {
	h := testHandler()
	cats := append(parts.DefaultCategories(), parts.Category{Code: "OUT", Purchased: true, CategoryTabs: parts.CategoryTabs{BOM: true}})
	h.update(func(s *runtimeState) { s.partCategories = cats })
	for _, c := range []struct {
		category string
		hasBOM   bool
		want     string
	}{
		{"BUY", false, ""}, {"BUY", true, ""}, {"OUT", true, ""}, {"", true, ""}, {"GONE", true, ""},
		{"DWG", false, "DWG parts aren't normally bought."},
		{"ASM", true, "ASM parts aren't normally bought. This line doesn't order the material on its BOM."},
	} {
		if got := h.notBoughtNote(c.category, c.hasBOM); got != c.want {
			t.Errorf("%q, BOM %t: %q, want %q", c.category, c.hasBOM, got, c.want)
		}
	}
}
