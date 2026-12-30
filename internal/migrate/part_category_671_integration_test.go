//go:build integration

package migrate

import (
	"os"
	"reflect"
	"testing"
	"testing/fstest"

	"arx/internal/parts"
)

const migration671 = "20261229120000_671_part_category_description_fab.sql"

// partCategoryPre671 is part_category as migration 20260926093727 created it.
const partCategoryPre671 = `CREATE TABLE part_category (
  code                 VARCHAR(10)  NOT NULL PRIMARY KEY,
  label                VARCHAR(255) NOT NULL DEFAULT '',
  is_purchased         BOOLEAN      NOT NULL DEFAULT FALSE,
  is_bom_visible       BOOLEAN      NOT NULL DEFAULT FALSE,
  is_orders_visible    BOOLEAN      NOT NULL DEFAULT FALSE,
  is_pricing_visible   BOOLEAN      NOT NULL DEFAULT FALSE,
  is_mfg_parts_visible BOOLEAN      NOT NULL DEFAULT FALSE,
  is_suppliers_visible BOOLEAN      NOT NULL DEFAULT FALSE,
  is_inventory_visible BOOLEAN      NOT NULL DEFAULT FALSE,
  sort_order           INTEGER      NOT NULL DEFAULT 0,
  created_at           TIMESTAMPTZ  NOT NULL DEFAULT now(),
  updated_at           TIMESTAMPTZ  NOT NULL DEFAULT now()
)`

// TestIntegration_PartCategoryDescriptionMigration runs the real #671 migration on categories
// as a shop may have left them.
func TestIntegration_PartCategoryDescriptionMigration(t *testing.T) {
	body, err := os.ReadFile("../../SQL/migrations/" + migration671)
	if err != nil {
		t.Fatal(err)
	}
	// migrated applies the migration to a part_category holding the rows of insert.
	migrated := func(t *testing.T, insert string) scratch {
		t.Helper()
		s := newScratch(t, ledgerDDL(t), baselineRow, partCategoryPre671, insert)
		if _, err := s.run(fstest.MapFS{migration671: {Data: body}}, "up", "--yes"); err != nil {
			t.Fatalf("up: %v", err)
		}
		return s
	}
	codes := func(t *testing.T, s scratch) []string {
		t.Helper()
		return queryAll[string](t, s.db, "SELECT code FROM part_category ORDER BY sort_order, code")
	}
	// one returns a single text value for code.
	one := func(t *testing.T, s scratch, expr, code string) string {
		t.Helper()
		var v string
		if err := s.db.QueryRow("SELECT ("+expr+")::text FROM part_category WHERE code = $1", code).Scan(&v); err != nil {
			t.Fatalf("%s of %s: %v", expr, code, err)
		}
		return v
	}
	defaultText := map[string]string{}
	for _, c := range parts.DefaultCategories() {
		defaultText[c.Code] = c.Description
	}

	t.Run("built-in categories end up equal to DefaultCategories", func(t *testing.T) {
		s := migrated(t, `INSERT INTO part_category (code, label, is_purchased, is_bom_visible, is_orders_visible, is_pricing_visible,
			is_mfg_parts_visible, is_suppliers_visible, is_inventory_visible, sort_order) VALUES
			('ASM', 'Assembly', FALSE,TRUE,TRUE,TRUE,TRUE,TRUE,TRUE, 0),
			('BUY', 'Purchased', TRUE,FALSE,TRUE,TRUE,TRUE,TRUE,TRUE, 1),
			('DWG', 'Drawing', FALSE,FALSE,FALSE,FALSE,FALSE,FALSE,FALSE, 2),
			('DOC', 'Document', FALSE,FALSE,FALSE,FALSE,FALSE,FALSE,FALSE, 3),
			('FORM', 'Test Form', FALSE,TRUE,FALSE,FALSE,FALSE,FALSE,FALSE, 4),
			('MFG', 'Manufactured', FALSE,TRUE,TRUE,TRUE,TRUE,TRUE,TRUE, 5),
			('OPS', 'Operation / Labor', FALSE,FALSE,FALSE,FALSE,FALSE,FALSE,FALSE, 6),
			('RAW', 'Raw Material', TRUE,FALSE,TRUE,TRUE,TRUE,TRUE,TRUE, 7),
			('SVC', 'Service', TRUE,FALSE,TRUE,TRUE,TRUE,TRUE,FALSE, 8),
			('TOOL', 'Tooling', TRUE,FALSE,TRUE,TRUE,TRUE,TRUE,FALSE, 9)`)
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
			if want := parts.DefaultCategories(); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: categories = %+v, want %+v", when, got, want)
			}
		}
		check("after up")
		mustExec(t, s.db, string(body))
		check("after a second run")
	})

	t.Run("a shop's order, labels and own codes are kept", func(t *testing.T) {
		s := migrated(t, `INSERT INTO part_category (code, label, sort_order) VALUES
			('RAW', 'Raw Material', 0), ('BUY', 'Bought', 1), ('ZZZ', 'Own', 1), ('ASM', 'Assembly', 5)`)
		assertEqual(t, "codes", codes(t, s), []string{"RAW", "BUY", "FAB", "ZZZ", "ASM"})
		assertEqual(t, "BUY label and ZZZ description", []string{one(t, s, "label", "BUY"), one(t, s, "description", "ZZZ")},
			[]string{"Bought", ""})
	})

	t.Run("an existing FAB keeps its label, settings and position", func(t *testing.T) {
		s := migrated(t, `INSERT INTO part_category (code, label, sort_order) VALUES
			('BUY', 'Purchased', 0), ('ASM', 'Assembly', 1), ('FAB', 'Fab Shop', 2)`)
		assertEqual(t, "codes", codes(t, s), []string{"BUY", "ASM", "FAB"})
		assertEqual(t, "FAB label, any setting on, sort_order, description", []string{
			one(t, s, "label", "FAB"),
			one(t, s, "is_purchased OR is_bom_visible OR is_orders_visible OR is_pricing_visible OR is_mfg_parts_visible OR is_suppliers_visible OR is_inventory_visible", "FAB"),
			one(t, s, "sort_order", "FAB"), one(t, s, "description", "FAB"),
		}, []string{"Fab Shop", "false", "2", defaultText["FAB"]})
	})

	t.Run("without BUY, FAB goes last", func(t *testing.T) {
		s := migrated(t, `INSERT INTO part_category (code, label, sort_order) VALUES ('ASM', 'Assembly', 0), ('RAW', 'Raw Material', 1)`)
		assertEqual(t, "codes", codes(t, s), []string{"ASM", "RAW", "FAB"})
	})
}
