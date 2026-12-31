package main

import (
	"io/fs"
	"regexp"
	"testing"
)

// The part's reorder point and the supplier's minimum order quantity have one name each on every
// page (#698); the old ones, "Reorder Min" and "Min Incr.", were easily mixed up.
func TestStockNumberNames(t *testing.T) {
	const minOrderTip = `data-bs-toggle="tooltip" title="The smallest quantity this supplier will sell">Min Order Qty<`
	const lowStock = `title="Stock on hand is below the reorder point" data-popout-url="/popout/part/{{.Part.ID}}/below-min">Low Stock</span>`
	for path, want := range map[string][]string{
		"templates/parts/part_edit.html":          {`title="The part is flagged Low Stock when stock on hand drops below this. Leave blank for no reorder point.">Reorder Point</label>`},
		"templates/parts/part_details.html":       {"<strong>Reorder Point:</strong>"},
		"templates/parts/part_detail.html":        {"<strong>Reorder point:</strong>", lowStock},
		"templates/shared/partials.html":          {lowStock},
		"templates/parts/part_create_rfqs.html":   {">Reorder Point</th>", ">Top up to reorder point</label>", ">Raised to Min Order Qty</div>"},
		"templates/reports/dashboard.html":        {">Reorder point</th>"},
		"templates/parts/part_sourcing.html":      {minOrderTip + "/span></th>", minOrderTip + "/label>"},
		"templates/suppliers/supplier_parts.html": {minOrderTip + "/span></th>"},
	} {
		requireTemplate(t, path, want...)
	}

	old := regexp.MustCompile(`(?i)reorder min(imum)?\b|below[- ]min(imum)?\b[^"/]|min\.? incr`)
	for _, fsys := range []fs.FS{templatesFS, staticFS} {
		err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := fs.ReadFile(fsys, path)
			if m := old.Find(b); m != nil {
				t.Errorf("%s still says %q", path, m)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
