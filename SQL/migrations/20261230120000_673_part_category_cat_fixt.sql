-- Built-in part categories CAT / "Catalog Item" and FIXT / "Fixture", and clearer descriptions (#673).
--   * Adds CAT first and FIXT right after TOOL (at the end when there is no TOOL). An existing CAT or
--     FIXT row keeps its label, description, settings and place in the list.
--   * Replaces the BUY, FAB, MFG, RAW, TOOL and DOC descriptions that still have the #671 text. Edited
--     and blank ones stay.
--
-- Not breaking (no schema_version bump): rows only.
-- Close Arx everywhere before running this. A copy left open still has the old category list, and
-- saving Part Categories from it deletes CAT and FIXT.
-- Idempotent. Applied by the migrate runner (arx_go/cmd/migrate, #91), one transaction per file.

-- +goose Up
-- +goose StatementBegin

-- Without a CAT or FIXT row yet, renumber from 1 in display order (sort_order, code), leaving a gap
-- after TOOL for a missing FIXT.
WITH ordered AS (
  SELECT code, ROW_NUMBER() OVER (ORDER BY sort_order, code)::int AS n FROM part_category
)
UPDATE part_category pc
SET sort_order = o.n + CASE WHEN o.n > (SELECT n FROM ordered WHERE code = 'TOOL')
                             AND NOT EXISTS (SELECT 1 FROM ordered WHERE code = 'FIXT') THEN 1 ELSE 0 END,
    updated_at = now()
FROM ordered o
WHERE o.code = pc.code AND (SELECT COUNT(*) FROM part_category WHERE code IN ('CAT', 'FIXT')) < 2;

INSERT INTO part_category (code, label, description, is_purchased, is_bom_visible, is_orders_visible, is_pricing_visible,
                           is_mfg_parts_visible, is_suppliers_visible, is_inventory_visible, sort_order)
SELECT 'CAT', 'Catalog Item', 'What a customer orders, such as a product or spare part. Its BOM holds the assembly and any packaging.',
       FALSE, TRUE, FALSE, FALSE, FALSE, FALSE, TRUE, 0
WHERE NOT EXISTS (SELECT 1 FROM part_category WHERE code = 'CAT');

INSERT INTO part_category (code, label, description, is_purchased, is_bom_visible, is_orders_visible, is_pricing_visible,
                           is_mfg_parts_visible, is_suppliers_visible, is_inventory_visible, sort_order)
SELECT 'FIXT', 'Fixture', 'Tool or fixture we build in-house to make or test parts. Its BOM lists what it is built from.',
       FALSE, TRUE, TRUE, TRUE, TRUE, TRUE, TRUE,
       COALESCE((SELECT sort_order + 1 FROM part_category WHERE code = 'TOOL'),
                (SELECT MAX(sort_order) + 1 FROM part_category))
WHERE NOT EXISTS (SELECT 1 FROM part_category WHERE code = 'FIXT');

UPDATE part_category pc
SET description = d.new_text, updated_at = now()
FROM (VALUES
  ('BUY', 'Off-the-shelf part bought from a vendor''s or manufacturer''s catalog and kept in stock.',
          'Off-the-shelf part bought from a vendor or manufacturer and kept in stock.'),
  ('FAB', 'Part made to our drawing by an outside shop, such as a machine shop, and bought finished.',
          'Part made to our drawing by an outside shop, such as a machine shop, from its own material, and bought finished.'),
  ('DOC', 'Document, such as a procedure or specification, tracked under its own part number. Not bought or stocked.',
          'Document or digital file, such as a procedure, specification or firmware, tracked under its own part number. Not bought or stocked.'),
  ('MFG', 'Part we make in-house from the material on its BOM.',
          'Part made or modified from our own material, which is on its BOM. Includes work a vendor does on material we supply.'),
  ('RAW', 'Material bought in bulk, such as sheet, bar or wire, and used to make other parts.',
          'Material bought in bulk, such as sheet, bar or wire, and used to make other parts. Includes supplies such as glue and solder.'),
  ('TOOL', 'Tool, fixture or mold that is bought to make parts but does not go into them. Not stocked.',
           'Finished tool or fixture that is bought to make or test parts but does not go into them. Not stocked.')
) d(code, old_text, new_text)
WHERE pc.code = d.code AND pc.description = d.old_text;

-- +goose StatementEnd
