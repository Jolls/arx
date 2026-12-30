-- Part category descriptions and the built-in FAB / "Custom Fabricated" category (#671).
--   * part_category.description, '' = none.
--   * Adds FAB right after BUY (at the end when there is no BUY). An existing FAB row keeps its label,
--     settings and position.
--   * Fills the default text for built-in codes whose description is blank.
--
-- Not breaking (no schema_version bump): additive column with a default.
-- Close Arx everywhere before running this. A copy left open still has the old category list, and
-- saving Part Categories from it deletes FAB. Run it before anyone starts the new version, which
-- can't read the categories without the column and shows the built-in ones.
-- Idempotent. Applied by the migrate runner (arx_go/cmd/migrate, #91), one transaction per file.

-- +goose Up
-- +goose StatementBegin

ALTER TABLE part_category ADD COLUMN IF NOT EXISTS description VARCHAR(255) NOT NULL DEFAULT '';

-- Without a FAB row yet, renumber in display order (sort_order, code), leaving a gap after BUY.
WITH ordered AS (
  SELECT code, (ROW_NUMBER() OVER (ORDER BY sort_order, code) - 1)::int AS n FROM part_category
)
UPDATE part_category pc
SET sort_order = o.n + CASE WHEN o.n > (SELECT n FROM ordered WHERE code = 'BUY') THEN 1 ELSE 0 END,
    updated_at = now()
FROM ordered o
WHERE o.code = pc.code AND NOT EXISTS (SELECT 1 FROM part_category WHERE code = 'FAB');

INSERT INTO part_category (code, label, is_purchased, is_bom_visible, is_orders_visible, is_pricing_visible,
                           is_mfg_parts_visible, is_suppliers_visible, is_inventory_visible, sort_order)
SELECT 'FAB', 'Custom Fabricated', TRUE, FALSE, TRUE, TRUE, TRUE, TRUE, TRUE,
       COALESCE((SELECT sort_order + 1 FROM part_category WHERE code = 'BUY'),
                (SELECT COALESCE(MAX(sort_order), -1) + 1 FROM part_category))
WHERE NOT EXISTS (SELECT 1 FROM part_category WHERE code = 'FAB');

UPDATE part_category pc
SET description = d.description, updated_at = now()
FROM (VALUES
  ('ASM', 'Built in-house by putting together the parts on its BOM.'),
  ('BUY', 'Off-the-shelf part bought from a vendor''s or manufacturer''s catalog and kept in stock.'),
  ('FAB', 'Part made to our drawing by an outside shop, such as a machine shop, and bought finished.'),
  ('DWG', 'Drawing tracked under its own part number, such as a wiring diagram. Not bought or stocked.'),
  ('DOC', 'Document, such as a procedure or specification, tracked under its own part number. Not bought or stocked.'),
  ('FORM', 'Test or inspection form used to create test records.'),
  ('MFG', 'Part we make in-house from the material on its BOM.'),
  ('OPS', 'Labor or a process step added to a BOM so its cost is included. The part''s cost is the hourly rate.'),
  ('RAW', 'Material bought in bulk, such as sheet, bar or wire, and used to make other parts.'),
  ('SVC', 'Outside work bought from a vendor, such as plating or calibration. Not stocked.'),
  ('TOOL', 'Tool, fixture or mold that is bought to make parts but does not go into them. Not stocked.')
) d(code, description)
WHERE pc.code = d.code AND pc.description = '';

-- +goose StatementEnd
