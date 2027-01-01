//go:build integration

package migrate

import (
	"os"
	"reflect"
	"testing"
	"testing/fstest"

	"arx/internal/parts"
)

const (
	migration673 = "20261230120000_673_part_category_cat_fixt.sql"
	migration676 = "20261230130000_676_part_category_joined.sql"
)

// TestIntegration_PartCategoryCatFixtMigration runs the real #673 and #676 migrations on categories that
// went through #671 and that a shop may have changed since.
func TestIntegration_PartCategoryCatFixtMigration(t *testing.T) {
	files := fstest.MapFS{}
	for _, name := range []string{migration671, migration673, migration676} {
		body, err := os.ReadFile("../../SQL/migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = &fstest.MapFile{Data: body}
	}
	// migrated runs #671 on the rows of insert, then change, then #673 and #676.
	migrated := func(t *testing.T, insert, change string) scratch {
		t.Helper()
		s := newScratch(t, ledgerDDL(t), baselineRow, partCategoryPre671, insert)
		if _, err := s.run(fstest.MapFS{migration671: files[migration671]}, "up", "--yes"); err != nil {
			t.Fatalf("up #671: %v", err)
		}
		mustExec(t, s.db, change)
		if _, err := s.run(files, "up", "--yes"); err != nil {
			t.Fatalf("up #673 and #676: %v", err)
		}
		return s
	}
	codes := func(t *testing.T, s scratch) []string {
		t.Helper()
		return queryAll[string](t, s.db, "SELECT code FROM part_category ORDER BY sort_order, code")
	}

	t.Run("built-in categories end up equal to DefaultCategories, except MFG not Purchased", func(t *testing.T) {
		s := migrated(t, builtInsPre671, "SELECT 1")
		check := func(when string) {
			rows, err := s.db.Query(`SELECT code, label, description, is_purchased, is_bom_visible, is_orders_visible,
				is_pricing_visible, is_mfg_parts_visible, is_suppliers_visible, is_inventory_visible
				FROM part_category ORDER BY sort_order, code`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var got []parts.Category
			for rows.Next() {
				var c parts.Category
				if err := rows.Scan(&c.Code, &c.Label, &c.Description, &c.Purchased, &c.BOM, &c.Orders,
					&c.Pricing, &c.MfgParts, &c.Suppliers, &c.Inventory); err != nil {
					t.Fatal(err)
				}
				got = append(got, c)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			want := parts.DefaultCategories()
			for i := range want {
				if want[i].Code == "MFG" { // Purchased by default only since #690; migrations leave it off
					want[i].Purchased = false
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: categories = %+v, want %+v", when, got, want)
			}
		}
		check("after up")
		mustExec(t, s.db, string(files[migration671].Data))
		mustExec(t, s.db, string(files[migration673].Data))
		mustExec(t, s.db, string(files[migration676].Data))
		check("after a second run")
	})

	t.Run("edited descriptions, order and own codes are kept", func(t *testing.T) {
		s := migrated(t, `INSERT INTO part_category (code, label, sort_order) VALUES
			('TOOL', 'Tooling', 0), ('BUY', 'Bought', 1), ('ZZZ', 'Own', 1), ('ASM', 'Assembly', 5)`,
			`UPDATE part_category SET description = 'Ours' WHERE code IN ('ASM', 'TOOL'); UPDATE part_category SET description = '' WHERE code = 'BUY'`)
		assertEqual(t, "codes", codes(t, s), []string{"CAT", "TOOL", "FIXT", "BUY", "FAB", "ZZZ", "ASM"})
		assertEqual(t, "ASM, BUY and TOOL descriptions",
			queryAll[string](t, s.db, "SELECT description FROM part_category WHERE code IN ('ASM', 'BUY', 'TOOL') ORDER BY code"), []string{"Ours", "", "Ours"})
	})

	t.Run("an existing CAT and FIXT are not touched", func(t *testing.T) {
		const row = `SELECT concat_ws('|', code, label, description, is_purchased, is_inventory_visible, sort_order) FROM part_category WHERE code IN ('CAT', 'FIXT') ORDER BY code`
		s := migrated(t, `INSERT INTO part_category (code, label, is_purchased, sort_order) VALUES
			('BUY', 'Purchased', TRUE, 0), ('FIXT', 'Jigs', TRUE, 1), ('FAB', 'Fab', TRUE, 2), ('CAT', 'Cables', TRUE, 3)`, "SELECT 1")
		assertEqual(t, "rows", queryAll[string](t, s.db, row), []string{"CAT|Cables||t|f|3", "FIXT|Jigs||t|f|1"})
	})

	t.Run("an existing CAT keeps its place when FIXT is added, last without TOOL", func(t *testing.T) {
		s := migrated(t, `INSERT INTO part_category (code, label, sort_order) VALUES ('FAB', 'Fab', 0), ('CAT', 'Cables', 1), ('RAW', 'Raw', 2)`, "SELECT 1")
		assertEqual(t, "codes", codes(t, s), []string{"FAB", "CAT", "RAW", "FIXT"})
	})
}
