package parts

import (
	"slices"
	"testing"
)

func TestTabsForCategory(t *testing.T) {
	cats := DefaultCategories()

	cases := []struct {
		code string
		want CategoryTabs
	}{
		// Assemblies and manufactured parts author a BOM + full procurement + inventory.
		{"ASM", CategoryTabs{BOM: true, Orders: true, Pricing: true, MfgParts: true, Suppliers: true, Inventory: true}},
		{"MFG", CategoryTabs{BOM: true, Orders: true, Pricing: true, MfgParts: true, Suppliers: true, Inventory: true}},
		// Test Form authors a BOM but isn't procured.
		{"FORM", CategoryTabs{BOM: true}},
		// Purchased + stocked: procurement tabs + inventory, BOM left data-driven.
		{"BUY", CategoryTabs{Orders: true, Pricing: true, MfgParts: true, Suppliers: true, Inventory: true}},
		// Purchased but not stocked: procurement tabs, no inventory.
		{"SVC", CategoryTabs{Orders: true, Pricing: true, MfgParts: true, Suppliers: true}},
		{"TOOL", CategoryTabs{Orders: true, Pricing: true, MfgParts: true, Suppliers: true}},
		// Paperwork: nothing optional.
		{"DOC", CategoryTabs{}},
		// Unknown and empty codes fall back to the permissive default.
		{"ZZZ", DefaultCategoryTabs},
		{"", DefaultCategoryTabs},
	}
	for _, c := range cases {
		if got := TabsForCategory(cats, c.code); got != c.want {
			t.Errorf("TabsForCategory(%q) = %+v, want %+v", c.code, got, c.want)
		}
	}
}

func TestDefaultCategories(t *testing.T) {
	cats := DefaultCategories()
	if len(cats) == 0 {
		t.Fatal("DefaultCategories() is empty")
	}

	tabs := make(map[string]CategoryTabs, len(cats))
	for _, c := range cats {
		if c.Code == "" || c.Label == "" {
			t.Errorf("category has empty code or label: %+v", c)
		}
		tabs[c.Code] = c.CategoryTabs
	}

	if !tabs["ASM"].BOM {
		t.Error("ASM should author a BOM")
	}
	if (tabs["DOC"] != CategoryTabs{}) {
		t.Errorf("DOC should expose no optional tabs, got %+v", tabs["DOC"])
	}
}

// TestDefaultCategories_BuiltIns pins the built-in codes, their order and their descriptions, and
// the settings of FAB (like BUY, #671), FIXT (like ASM) and CAT (#673).
func TestDefaultCategories_BuiltIns(t *testing.T) {
	want := []struct{ code, description string }{
		{"CAT", "What a customer orders, such as a product or spare part. Its BOM holds the assembly and any packaging."},
		{"ASM", "Built in-house by putting together the parts on its BOM. Can be taken apart again."},
		{"BUY", "Off-the-shelf part bought from a vendor or manufacturer and kept in stock."},
		{"FAB", "Part made to our drawing by an outside shop, such as a machine shop, from its own material, and bought finished."},
		{"DWG", "Drawing tracked under its own part number, such as a wiring diagram. Not bought or stocked."},
		{"DOC", "Document or digital file, such as a procedure, specification or firmware, tracked under its own part number. Not bought or stocked."},
		{"FORM", "Test or inspection form used to create test records."},
		{"MFG", "Part made, modified or permanently joined (welded, glued) from our own material or parts, which are on its BOM. Includes work a vendor does on what we supply."},
		{"OPS", "Labor or a process step added to a BOM so its cost is included. The part's cost is the hourly rate."},
		{"RAW", "Material bought in bulk, such as sheet, bar or wire, and used to make other parts. Includes supplies such as glue and solder."},
		{"SVC", "Outside work bought from a vendor, such as plating or calibration. Not stocked."},
		{"TOOL", "Finished tool or fixture that is bought to make or test parts but does not go into them. Not stocked."},
		{"FIXT", "Tool or fixture we build in-house to make or test parts. Its BOM lists what it is built from."},
	}
	cats := DefaultCategories()
	byCode := map[string]Category{}
	var codes, wantCodes []string
	for _, c := range cats {
		codes = append(codes, c.Code)
		byCode[c.Code] = c
	}
	for _, w := range want {
		wantCodes = append(wantCodes, w.code)
		if got := byCode[w.code].Description; got != w.description {
			t.Errorf("%s description = %q, want %q", w.code, got, w.description)
		}
	}
	if !slices.Equal(codes, wantCodes) {
		t.Errorf("codes = %v, want %v", codes, wantCodes)
	}
	fab, buy := byCode["FAB"], byCode["BUY"]
	if fab.Label != "Custom Fabricated" || !fab.Purchased || fab.CategoryTabs != buy.CategoryTabs {
		t.Errorf("FAB = %+v, want Custom Fabricated with BUY's settings %+v", fab, buy)
	}
	fixt, asm := byCode["FIXT"], byCode["ASM"]
	if fixt.Label != "Fixture" || fixt.Purchased || fixt.CategoryTabs != asm.CategoryTabs {
		t.Errorf("FIXT = %+v, want Fixture with ASM's settings %+v", fixt, asm)
	}
	if cat := byCode["CAT"]; cat.Label != "Catalog Item" || cat.Purchased || (cat.CategoryTabs != CategoryTabs{BOM: true, Inventory: true}) {
		t.Errorf("CAT = %+v, want Catalog Item, not purchased, with only BOM and Inventory", cat)
	}
}

func TestCategoryTooltip(t *testing.T) {
	cats := []Category{{Code: "A", Label: "Alpha", Description: "First."}, {Code: "B", Label: "Beta"}}
	for code, want := range map[string]string{"A": "Alpha — First.", "B": "Beta", "ZZZ": "", "": ""} {
		if got := CategoryTooltip(cats, code); got != want {
			t.Errorf("CategoryTooltip(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestShowInventory(t *testing.T) {
	cats := DefaultCategories()
	stocked := []string{"BUY", "RAW", "MFG", "ASM"}
	notStocked := []string{"DOC", "DWG", "FORM", "SVC", "TOOL"}
	for _, code := range stocked {
		if !TabsForCategory(cats, code).Inventory {
			t.Errorf("%s should be stockable (Inventory=true)", code)
		}
	}
	for _, code := range notStocked {
		if TabsForCategory(cats, code).Inventory {
			t.Errorf("%s should not be stockable (Inventory=false)", code)
		}
	}
	// ShowInventory reads the resolved flag.
	if !(Part{Tabs: CategoryTabs{Inventory: true}}).ShowInventory() {
		t.Error("ShowInventory() = false when Tabs.Inventory is true")
	}
	if (Part{Tabs: CategoryTabs{}}).ShowInventory() {
		t.Error("ShowInventory() = true when Tabs.Inventory is false")
	}
}

func TestShowBOM(t *testing.T) {
	// Data-driven: a part with a BOM shows the tab even if its category doesn't author one.
	if p := (Part{HasBOM: true, Tabs: CategoryTabs{}}); !p.ShowBOM() {
		t.Error("ShowBOM() = false for a part that has a BOM")
	}
	// Category-driven: an empty assembly still shows the BOM tab so one can be entered.
	if p := (Part{HasBOM: false, Tabs: CategoryTabs{BOM: true}}); !p.ShowBOM() {
		t.Error("ShowBOM() = false for a BOM-authoring category with no BOM yet")
	}
	// Neither: grayed out.
	if p := (Part{HasBOM: false, Tabs: CategoryTabs{}}); p.ShowBOM() {
		t.Error("ShowBOM() = true with no BOM and a non-authoring category")
	}
}
