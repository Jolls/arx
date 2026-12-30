package parts

import (
	"fmt"

	"github.com/shopspring/decimal"
)

// CategoryTabs holds the optional-detail tab visibility for a part category.
// Universal tabs (Summary, Details, Where Used, Attachments, Edit) are always shown.
// BOM = true means the category authors a BOM, so the tab stays enabled even
// before any lines exist (see ShowBOM); the procurement flags gray their tabs
// out when false.
type CategoryTabs struct {
	BOM       bool `json:"bom"`
	Orders    bool `json:"orders"`
	Pricing   bool `json:"pricing"`
	MfgParts  bool `json:"mfgParts"`
	Suppliers bool `json:"suppliers"`
	Inventory bool `json:"inventory"`
}

// Category is a configurable part category: a code, a display label, and the
// detail tabs it exposes. Stored in the part_category table (#194); DefaultCategories
// is the fallback when no DB is connected.
type Category struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	// Description says what the category is for (#671); "" = none.
	Description string `json:"description"`
	// Purchased marks parts bought from a vendor: "Create RFQs" (#99) orders
	// them rather than exploding their BOM. Absent in older saved JSON = false.
	Purchased bool `json:"purchased"`
	CategoryTabs
}

// DefaultCategoryTabs is the permissive fallback for categories that aren't in
// the configured list (and empty/unknown codes): every procurement tab shown,
// BOM left data-driven. We only hide tabs for categories explicitly configured.
var DefaultCategoryTabs = CategoryTabs{Orders: true, Pricing: true, MfgParts: true, Suppliers: true, Inventory: true}

// DefaultCategories is the built-in list used when no DB is connected; it
// mirrors the part_category seed rows and reproduces the original hardcoded behavior.
func DefaultCategories() []Category {
	proc := DefaultCategoryTabs                                                                                     // purchased + stocked: procurement tabs + inventory, BOM data-driven
	built := CategoryTabs{BOM: true, Orders: true, Pricing: true, MfgParts: true, Suppliers: true, Inventory: true} // made + stocked
	svc := proc                                                                                                     // purchased but not stocked (service, tooling)
	svc.Inventory = false
	return []Category{
		{"CAT", "Catalog Item", "What a customer orders, such as a product or spare part. Its BOM holds the assembly and any packaging.", false, CategoryTabs{BOM: true, Inventory: true}},
		{"ASM", "Assembly", "Built in-house by putting together the parts on its BOM. Can be taken apart again.", false, built},
		{"BUY", "Purchased", "Off-the-shelf part bought from a vendor or manufacturer and kept in stock.", true, proc},
		{"FAB", "Custom Fabricated", "Part made to our drawing by an outside shop, such as a machine shop, from its own material, and bought finished.", true, proc},
		{"DWG", "Drawing", "Drawing tracked under its own part number, such as a wiring diagram. Not bought or stocked.", false, CategoryTabs{}},
		{"DOC", "Document", "Document or digital file, such as a procedure, specification or firmware, tracked under its own part number. Not bought or stocked.", false, CategoryTabs{}},
		{"FORM", "Test Form", "Test or inspection form used to create test records.", false, CategoryTabs{BOM: true}},
		{"MFG", "Manufactured", "Part made, modified or permanently joined (welded, glued) from our own material or parts, which are on its BOM. Includes work a vendor does on what we supply.", false, built},
		{"OPS", "Operation / Labor", "Labor or a process step added to a BOM so its cost is included. The part's cost is the hourly rate.", false, CategoryTabs{}},
		{"RAW", "Raw Material", "Material bought in bulk, such as sheet, bar or wire, and used to make other parts. Includes supplies such as glue and solder.", true, proc},
		{"SVC", "Service", "Outside work bought from a vendor, such as plating or calibration. Not stocked.", true, svc},
		{"TOOL", "Tooling", "Finished tool or fixture that is bought to make or test parts but does not go into them. Not stocked.", true, svc},
		{"FIXT", "Fixture", "Tool or fixture we build in-house to make or test parts. Its BOM lists what it is built from.", false, built},
	}
}

// TabsForCategory returns the tab visibility configured for code, or the
// permissive default when the code isn't in cats.
func TabsForCategory(cats []Category, code string) CategoryTabs {
	for _, c := range cats {
		if c.Code == code {
			return c.CategoryTabs
		}
	}
	return DefaultCategoryTabs
}

// CategoryTooltip is the header bar's text for code: "Label — Description", the label alone when the
// description is blank, "" when code isn't in cats.
func CategoryTooltip(cats []Category, code string) string {
	for _, c := range cats {
		if c.Code == code {
			if c.Label != "" && c.Description != "" {
				return c.Label + " — " + c.Description
			}
			return c.Label + c.Description
		}
	}
	return ""
}

// BaseNumberConfig configures how the next-available "base number" is
// suggested for a new part number. Stored as JSON in app_config (key
// part_numbering); when nothing is saved, DefaultBaseNumberConfig is used.
// It parses existing part_number values by splitting on Separator and
// reading the segment at SegmentIndex (0-based) as an integer.
type BaseNumberConfig struct {
	Separator    string `json:"separator"`
	SegmentIndex int    `json:"segmentIndex"`
	Width        int    `json:"width"`
	Mode         string `json:"mode"` // "max_plus_one" | "next_open_after"
	Floor        int    `json:"floor"`
}

// DefaultBaseNumberConfig reproduces this shop's current xxx-yyyyy-zz
// convention: the base number is the second dash-separated segment,
// zero-padded to 5 digits, suggested as max(existing)+1.
func DefaultBaseNumberConfig() BaseNumberConfig {
	return BaseNumberConfig{Separator: "-", SegmentIndex: 1, Width: 5, Mode: "max_plus_one"}
}

// ShowBOM reports whether the BOM detail tab applies: the part already has a BOM
// (data), OR its category authors BOMs and should allow entry even when empty
// (e.g. ASM). The OR keeps the tab live for an assembly before any lines exist.
func (p Part) ShowBOM() bool { return p.HasBOM || p.Tabs.BOM }

// ShowOrders, ShowPricing, ShowMfgParts, ShowSuppliers report whether the part's
// category makes each procurement detail tab applicable. Tabs is resolved by the
// handler (applyCategoryTabs) from the configured categories.
func (p Part) ShowOrders() bool    { return p.Tabs.Orders }
func (p Part) ShowPricing() bool   { return p.Tabs.Pricing }
func (p Part) ShowMfgParts() bool  { return p.Tabs.MfgParts }
func (p Part) ShowSuppliers() bool { return p.Tabs.Suppliers }
func (p Part) ShowInventory() bool { return p.Tabs.Inventory }

// ShowBuild reports whether the Build detail tab applies: the part has actual BOM
// lines to consume (#675) AND its category is inventory-tracked (building
// produces stock). This excludes FORM parts, whose BOM row is only the
// record-picker convention and whose category is not stocked.
func (p Part) ShowBuild() bool { return p.HasBOM && p.ShowInventory() }

// ShowLots reports whether the Lots detail tab applies: the part is lot/batch
// controlled (#676), so it has (or will have) lot rows to list and trace.
func (p Part) ShowLots() bool { return p.IsLotTracked() }

// IsLotTracked reports whether the part is lot/batch controlled (#745).
func (p Part) IsLotTracked() bool { return TracksLots(p.TrackingMode) }

// ShowUnits reports whether the Units detail tab applies: the part is serial-tracked
// (#736 slice 9), so it has (or will have) serialized unit rows to list and trace.
func (p Part) ShowUnits() bool { return TracksSerials(p.TrackingMode) }

// TracksLots reports whether a tracking_mode value implies lot/batch control:
// receipt/build create a lot row.
func TracksLots(mode string) bool { return mode == "lot" || mode == "lot_serial" }

// TracksSerials reports whether a tracking_mode value implies serialized units:
// a unit row is created lazily at test time (#745, Q5).
func TracksSerials(mode string) bool { return mode == "serial" || mode == "lot_serial" }

// BelowReorder reports whether on-hand stock has dropped below the part's reorder
// point (#273). False when no reorder point is set (ReorderMin == nil).
func (p Part) BelowReorder() bool {
	return p.ReorderMin != nil && p.StockOnHand.LessThan(*p.ReorderMin)
}

// UserFieldsForEdit returns all 10 PNUser fields for the edit form (including empty ones).
func (p Part) UserFieldsForEdit() []struct{ Name, Label, Value string } {
	out := make([]struct{ Name, Label, Value string }, len(p.UserFields))
	for i, v := range p.UserFields {
		out[i] = struct{ Name, Label, Value string }{fmt.Sprintf("user_field_%d", i+1), fmt.Sprintf("User %d", i+1), v}
	}
	return out
}

// FilledUserFields returns the non-empty user_field_1–10 values with their labels,
// ready for template iteration.
func (p Part) FilledUserFields() []struct{ Label, Value string } {
	var out []struct{ Label, Value string }
	for i, v := range p.UserFields {
		if v != "" {
			out = append(out, struct{ Label, Value string }{
				Label: fmt.Sprintf("User %d", i+1),
				Value: v,
			})
		}
	}
	return out
}

type BOMItem struct {
	ID              int
	LineNumber      int
	Qty             decimal.Decimal
	ComponentPartID int
	ParentPartID    int
	PartNumber      string
	Description     string
	Revision        string
	Category        string
	CurrentCost     decimal.Decimal
	AttachCount     int
	POLineCount     int
	// Rollup display fields — populated by PartBOM handler.
	LastRollupCost decimal.Decimal
	ChildHasBOM    bool
	LineUnitCost   decimal.Decimal
	LineExtCost    decimal.Decimal
	CostSource     string // "rollup" | "price" | "labor" | "current_cost" | "missing"
}

type Attachment struct {
	ID           int
	PartID       int
	FileName     string
	PartRevision string
	Category     string
	OrderID      *int
	Comment      string
	// Vendor scope (#56): "s:<supplier_part_id>" or "m:<mfg_part_id>", empty when the
	// attachment is part-level. VendorName is the joined supplier/manufacturer name.
	VendorScope string
	VendorName  string
}
