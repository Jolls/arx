-- name: ListPartCategories :many
SELECT code, label, description, is_purchased, is_bom_visible, is_orders_visible, is_pricing_visible,
       is_mfg_parts_visible, is_suppliers_visible, is_inventory_visible
FROM part_category
ORDER BY sort_order, code;

-- name: CountPartsByCategory :many
SELECT COALESCE(category, '') AS category, COUNT(*) AS part_count
FROM part
WHERE category IS NOT NULL
GROUP BY category;

-- name: ListPartCategoryCodes :many
SELECT code FROM part_category;

-- name: UpsertPartCategory :exec
INSERT INTO part_category (code, label, description, is_purchased, is_bom_visible, is_orders_visible, is_pricing_visible,
                           is_mfg_parts_visible, is_suppliers_visible, is_inventory_visible, sort_order)
VALUES (sqlc.arg(code), sqlc.arg(label), sqlc.arg(description), sqlc.arg(is_purchased), sqlc.arg(is_bom_visible),
        sqlc.arg(is_orders_visible), sqlc.arg(is_pricing_visible), sqlc.arg(is_mfg_parts_visible),
        sqlc.arg(is_suppliers_visible), sqlc.arg(is_inventory_visible), sqlc.arg(sort_order))
ON CONFLICT (code) DO UPDATE SET label=EXCLUDED.label, description=EXCLUDED.description, is_purchased=EXCLUDED.is_purchased,
  is_bom_visible=EXCLUDED.is_bom_visible, is_orders_visible=EXCLUDED.is_orders_visible,
  is_pricing_visible=EXCLUDED.is_pricing_visible, is_mfg_parts_visible=EXCLUDED.is_mfg_parts_visible,
  is_suppliers_visible=EXCLUDED.is_suppliers_visible, is_inventory_visible=EXCLUDED.is_inventory_visible,
  sort_order=EXCLUDED.sort_order, updated_at=now();

-- name: DeletePartCategory :exec
DELETE FROM part_category WHERE code = $1;

-- name: ListMfgParts :many
SELECT mp.id, mp.part_id, mp.mfg_id, mp.mfg_part_number, COALESCE(mp.description, '') AS description,
       mp.is_active, c.name AS mfg_name
FROM mfg_part mp
JOIN company c ON mp.mfg_id = c.id
WHERE mp.part_id = $1 AND mp.is_active = TRUE
ORDER BY c.name, mp.mfg_part_number;

-- name: GetMfgPart :one
SELECT id, part_id, mfg_id, mfg_part_number, COALESCE(description, '') AS description
FROM mfg_part
WHERE id = sqlc.arg(id) AND part_id = sqlc.arg(part_id) AND is_active = TRUE;

-- name: CreateMfgPart :exec
INSERT INTO mfg_part (part_id, mfg_id, mfg_part_number, description, is_active)
VALUES (sqlc.arg(part_id), sqlc.arg(mfg_id), sqlc.arg(mfg_part_number), sqlc.arg(description)::text, TRUE);

-- name: UpdateMfgPart :exec
UPDATE mfg_part SET mfg_id = sqlc.arg(mfg_id), mfg_part_number = sqlc.arg(mfg_part_number),
  description = sqlc.arg(description)::text
WHERE id = sqlc.arg(id) AND part_id = sqlc.arg(part_id) AND is_active = TRUE;

-- name: DeleteMfgPart :exec
UPDATE mfg_part SET is_active = FALSE WHERE id = sqlc.arg(id) AND part_id = sqlc.arg(part_id);

-- name: ListManufacturers :many
SELECT id, name FROM company
WHERE is_manufacturer = TRUE AND is_active = TRUE
ORDER BY name;

-- name: ListSupplierParts :many
SELECT sp.id, sp.supplier_id, sp.part_id, COALESCE(sp.supplier_pn, '') AS supplier_pn,
       COALESCE(sp.supplier_desc, '') AS supplier_desc, COALESCE(sp.lead_time, '') AS lead_time,
       sp.min_increment, sp.uom_id, c.name AS supplier_name,
       COALESCE(pu.abbreviation, bu.abbreviation, '') AS purchase_unit_abbr,
       (sp.uom_id IS NOT NULL)::boolean AS purchase_unit_is_explicit,
       COALESCE(sp.supplier_id = p.default_supplier_id, FALSE)::boolean AS is_preferred
FROM supplier_part sp
JOIN company c  ON sp.supplier_id = c.id
LEFT JOIN uom pu ON sp.uom_id   = pu.uom_id
LEFT JOIN part p ON sp.part_id  = p.id
LEFT JOIN uom bu ON p.uom_id    = bu.uom_id
WHERE sp.part_id = $1
ORDER BY is_preferred DESC, c.name, sp.id;

-- name: GetSupplierPart :one
SELECT sp.id, sp.supplier_id, sp.part_id, COALESCE(sp.supplier_pn, '') AS supplier_pn,
       COALESCE(sp.supplier_desc, '') AS supplier_desc, COALESCE(sp.lead_time, '') AS lead_time,
       sp.min_increment, sp.uom_id, c.name AS supplier_name
FROM supplier_part sp
JOIN company c ON sp.supplier_id = c.id
WHERE sp.id = sqlc.arg(id) AND sp.part_id = sqlc.arg(part_id);

-- name: CreateSupplierPart :exec
INSERT INTO supplier_part (supplier_id, part_id, supplier_pn, supplier_desc, lead_time, min_increment, uom_id)
VALUES (sqlc.arg(supplier_id), sqlc.arg(part_id), sqlc.arg(supplier_pn)::text,
        sqlc.arg(supplier_desc)::text, sqlc.arg(lead_time)::text, sqlc.narg(min_increment), sqlc.narg(uom_id));

-- name: UpdateSupplierPart :exec
-- A link moved off the part's preferred supplier makes its new supplier the preferred one, unless that supplier
-- still has another link or an active price for the part.
WITH old AS (
  SELECT id, part_id, supplier_id FROM supplier_part WHERE supplier_part.id = sqlc.arg(id) AND supplier_part.part_id = sqlc.arg(part_id)
), changed AS (
  UPDATE supplier_part SET supplier_id = sqlc.arg(supplier_id)::int,
    supplier_pn = sqlc.arg(supplier_pn)::text, supplier_desc = sqlc.arg(supplier_desc)::text,
    lead_time = sqlc.arg(lead_time)::text, min_increment = sqlc.narg(min_increment), uom_id = sqlc.narg(uom_id)
  WHERE supplier_part.id = sqlc.arg(id) AND supplier_part.part_id = sqlc.arg(part_id)
)
UPDATE part p SET default_supplier_id = sqlc.arg(supplier_id)::int
FROM old
WHERE p.id = old.part_id AND p.default_supplier_id = old.supplier_id AND old.supplier_id <> sqlc.arg(supplier_id)::int
  AND NOT EXISTS (SELECT 1 FROM supplier_part sp WHERE sp.part_id = old.part_id AND sp.supplier_id = old.supplier_id AND sp.id <> old.id)
  AND NOT EXISTS (SELECT 1 FROM price pr WHERE pr.part_id = old.part_id AND pr.supplier_id = old.supplier_id AND pr.is_active);

-- name: DeleteSupplierPart :exec
-- Also clears the part's preferred supplier if it was this one and has no other link or active price.
WITH old AS (
  DELETE FROM supplier_part WHERE supplier_part.id = sqlc.arg(id) AND supplier_part.part_id = sqlc.arg(part_id)
  RETURNING id, part_id, supplier_id
)
UPDATE part p SET default_supplier_id = NULL
FROM old
WHERE p.id = old.part_id AND p.default_supplier_id = old.supplier_id
  AND NOT EXISTS (SELECT 1 FROM supplier_part sp WHERE sp.part_id = old.part_id AND sp.supplier_id = old.supplier_id AND sp.id <> old.id)
  AND NOT EXISTS (SELECT 1 FROM price pr WHERE pr.part_id = old.part_id AND pr.supplier_id = old.supplier_id AND pr.is_active);

-- name: ListActivePrices :many
SELECT supplier_id, price_ea, price_pack, pack_size, effective_date
FROM price
WHERE part_id = $1 AND is_active = TRUE
ORDER BY supplier_id, pack_size;

-- ImportPrice skips (0 rows) a pack size that already has an active price.
-- name: ImportPrice :execrows
INSERT INTO price (part_id, supplier_id, pack_size, price_ea, price_pack, effective_date, is_active)
VALUES (sqlc.arg(part_id), sqlc.arg(supplier_id), sqlc.arg(pack_size)::numeric, sqlc.arg(price_ea)::numeric,
        sqlc.arg(price_pack)::numeric, sqlc.arg(effective_date)::text::date, TRUE)
ON CONFLICT (part_id, supplier_id, pack_size) WHERE is_active DO NOTHING;

-- name: CreateImportedAttachment :exec
INSERT INTO part_attachment (part_id, file_name, part_revision, category, comment, hash)
VALUES (sqlc.arg(part_id), sqlc.arg(file_name)::text, '', sqlc.arg(category)::text, sqlc.arg(comment)::text, sqlc.arg(hash)::text);

-- CreateManufacturer returns no row when a company already has the name.
-- name: CreateManufacturer :one
INSERT INTO company (name, is_supplier, is_manufacturer) VALUES ($1, FALSE, TRUE)
ON CONFLICT (name) DO NOTHING
RETURNING id;

-- ImportMfgPart leaves an existing active (part, manufacturer, MPN) alone.
-- name: ImportMfgPart :exec
INSERT INTO mfg_part (part_id, mfg_id, mfg_part_number, is_active)
VALUES (sqlc.arg(part_id), sqlc.arg(mfg_id), sqlc.arg(mfg_part_number), TRUE)
ON CONFLICT (part_id, mfg_id, mfg_part_number) WHERE is_active DO NOTHING;

-- ListBOMGraph is every BOM line reachable from root_id, with each component's part data, whether
-- it has its own BOM and its default supplier's name (the RFQ planner, #99). UNION expands each
-- part once, so a cyclic BOM terminates; the planner reports the cycle.
-- name: ListBOMGraph :many
WITH RECURSIVE tree(part_id) AS (
    SELECT sqlc.arg(root_id)::int
    UNION
    SELECT b.component_part_id FROM bom b JOIN tree t ON b.parent_part_id = t.part_id
)
SELECT pl.parent_part_id, pn.id, pl.qty, pn.part_number, pn.description,
       pn.revision, COALESCE(pn.category, '') AS category,
       pn.stock_on_hand, pn.reorder_min, pn.default_supplier_id,
       COALESCE(dc.name, '') AS default_supplier_name,
       (SELECT sp.min_increment FROM supplier_part sp
        WHERE sp.part_id = pn.id AND sp.supplier_id = pn.default_supplier_id
        ORDER BY sp.id LIMIT 1) AS min_increment, -- same link as GetSupplierPartDefaults
       EXISTS(SELECT 1 FROM bom c WHERE c.parent_part_id = pn.id) AS has_bom
FROM bom pl
JOIN part pn ON pl.component_part_id = pn.id
LEFT JOIN company dc ON dc.id = pn.default_supplier_id
WHERE pl.parent_part_id IN (SELECT part_id FROM tree)
ORDER BY pl.parent_part_id, pl.line_number, pl.id;

-- name: ListPartNumbers :many
SELECT part_number FROM part;

-- name: ListParts :many
-- The /parts grid and CSV export. thumb_file is the part's generated PDF
-- thumbnail (#696); MIN() is an arbitrary tie-break since the app enforces
-- one active Thumbnail row per part.
SELECT p.id, p.part_number, p.revision,
       p.description, p.detail,
       p.requested_by, p.created_date,
       COALESCE(p.category, '') AS category, p.modified_date,
       COALESCE(p.is_active, TRUE) AS is_active,
       (SELECT COUNT(*) FROM part_attachment f WHERE f.part_id = p.id AND f.is_active)::int AS attachment_count,
       (SELECT COUNT(*) FROM po_line pol WHERE pol.part_id = p.id)::int AS po_line_count,
       (SELECT COUNT(DISTINCT b.parent_part_id) FROM bom b WHERE b.component_part_id = p.id)::int AS used_in_count,
       COALESCE(p.reorder_min IS NOT NULL AND p.stock_on_hand < p.reorder_min, FALSE)::bool AS below_min,
       COALESCE((SELECT MIN(a.file_name) FROM part_attachment a
                 WHERE a.part_id = p.id AND a.is_active = TRUE AND a.category = sqlc.arg(thumb_category)::text), '')::text AS thumb_file
FROM part p ORDER BY p.part_number;

-- name: ListPartsExport :many
-- ListParts' columns without the thumbnail/below-min/count extras the CSV export discards.
SELECT p.id, p.part_number, p.revision,
       p.description, p.detail,
       p.requested_by, p.created_date,
       COALESCE(p.category, '') AS category, p.modified_date,
       COALESCE(p.is_active, TRUE) AS is_active
FROM part p ORDER BY p.part_number;

-- name: GetPartBasic :one
-- The part header behind every part detail-tab page; thumb_file as in ListParts.
-- The primary attachment rides along (#514), with GetPartAttachment's semantics:
-- it must belong to the part, and a soft-deleted one still shows.
SELECT p.id, p.part_number, p.description, COALESCE(p.category, '') AS category,
       EXISTS(SELECT 1 FROM bom c WHERE c.parent_part_id = p.id) AS has_bom,
       p.primary_attachment_id, p.stock_on_hand, p.tracking_mode,
       COALESCE((SELECT MIN(a.file_name) FROM part_attachment a
                 WHERE a.part_id = p.id AND a.is_active = TRUE AND a.category = sqlc.arg(thumb_category)::text), '')::text AS thumb_file,
       pa.id AS primary_att_id, COALESCE(pa.file_name, '') AS primary_att_file_name,
       COALESCE(pa.category, '') AS primary_att_category, COALESCE(pa.part_revision, '') AS primary_att_part_revision
FROM part p
LEFT JOIN part_attachment pa ON pa.id = p.primary_attachment_id AND pa.part_id = p.id
WHERE p.id = sqlc.arg(id);

-- name: GetPart :one
SELECT p.id, p.part_number, p.revision, p.description,
       p.detail, COALESCE(p.category, '') AS category,
       EXISTS(SELECT 1 FROM bom c WHERE c.parent_part_id = p.id) AS has_bom,
       p.release_status, COALESCE(p.is_active, FALSE) AS is_active,
       p.requested_by, p.notes,
       p.created_date, p.modified_date, p.primary_attachment_id,
       COALESCE(p.current_cost, 0) AS current_cost, COALESCE(p.last_rollup_cost, 0) AS last_rollup_cost,
       p.last_rollup_at, (SELECT COUNT(*) FROM part_attachment f WHERE f.part_id = p.id AND f.is_active)::int AS attachment_count,
       (SELECT COUNT(*) FROM po_line pol WHERE pol.part_id = p.id)::int AS po_line_count,
       p.uom_id, COALESCE(u.abbreviation, '') AS unit_abbr, p.stock_on_hand, p.reorder_min, p.tracking_mode,
       p.default_supplier_id, COALESCE(dc.name, '') AS default_supplier_name,
       p.price_id, COALESCE(pr.price_ea, 0) AS price_ea, COALESCE(pc.name, '') AS price_supplier_name,
       p.user_field_1, p.user_field_2,
       p.user_field_3, p.user_field_4,
       p.user_field_5, p.user_field_6,
       p.user_field_7, p.user_field_8,
       p.user_field_9, p.user_field_10
FROM part p LEFT JOIN uom u ON u.uom_id = p.uom_id
LEFT JOIN company dc ON dc.id = p.default_supplier_id
LEFT JOIN price pr ON pr.id = p.price_id
LEFT JOIN company pc ON pc.id = pr.supplier_id
WHERE p.id = $1;

-- name: CreatePart :one
-- A blank category is stored as NULL (uncategorized).
INSERT INTO part (part_number, revision, description, detail, category,
                  release_status, is_active, requested_by, notes, created_date, modified_date,
                  uom_id, current_cost, reorder_min,
                  user_field_1, user_field_2, user_field_3, user_field_4, user_field_5,
                  user_field_6, user_field_7, user_field_8, user_field_9, user_field_10, tracking_mode)
VALUES (sqlc.arg(part_number), sqlc.arg(revision)::text, sqlc.arg(description)::text, sqlc.arg(detail)::text,
        NULLIF(sqlc.arg(category)::text, ''), sqlc.arg(release_status), sqlc.arg(is_active)::boolean,
        sqlc.arg(requested_by)::text, sqlc.arg(notes)::text, sqlc.arg(now)::date, sqlc.arg(now)::date,
        sqlc.narg(uom_id), sqlc.arg(current_cost)::numeric, sqlc.narg(reorder_min),
        sqlc.arg(user_field_1)::text, sqlc.arg(user_field_2)::text, sqlc.arg(user_field_3)::text,
        sqlc.arg(user_field_4)::text, sqlc.arg(user_field_5)::text, sqlc.arg(user_field_6)::text,
        sqlc.arg(user_field_7)::text, sqlc.arg(user_field_8)::text, sqlc.arg(user_field_9)::text,
        sqlc.arg(user_field_10)::text, sqlc.arg(tracking_mode))
RETURNING id;

-- name: UpdatePart :exec
UPDATE part SET
  part_number = sqlc.arg(part_number), revision = sqlc.arg(revision)::text, description = sqlc.arg(description)::text,
  detail = sqlc.arg(detail)::text, category = NULLIF(sqlc.arg(category)::text, ''),
  release_status = sqlc.arg(release_status), is_active = sqlc.arg(is_active)::boolean,
  requested_by = sqlc.arg(requested_by)::text, notes = sqlc.arg(notes)::text, modified_date = sqlc.arg(now)::date,
  uom_id = sqlc.narg(uom_id), current_cost = sqlc.arg(current_cost)::numeric, reorder_min = sqlc.narg(reorder_min),
  user_field_1 = sqlc.arg(user_field_1)::text, user_field_2 = sqlc.arg(user_field_2)::text,
  user_field_3 = sqlc.arg(user_field_3)::text, user_field_4 = sqlc.arg(user_field_4)::text,
  user_field_5 = sqlc.arg(user_field_5)::text, user_field_6 = sqlc.arg(user_field_6)::text,
  user_field_7 = sqlc.arg(user_field_7)::text, user_field_8 = sqlc.arg(user_field_8)::text,
  user_field_9 = sqlc.arg(user_field_9)::text, user_field_10 = sqlc.arg(user_field_10)::text,
  tracking_mode = sqlc.arg(tracking_mode)
WHERE id = sqlc.arg(id);

-- name: ListBOMLines :many
-- A parent's BOM lines in line order, with each component's part data and
-- cost inputs; preferred_price is its lowest active price from its default supplier.
SELECT pl.id, pl.line_number, pl.qty, pl.component_part_id,
       pn.part_number, pn.description,
       pn.revision, COALESCE(pn.category, '') AS category,
       COALESCE(pn.current_cost, 0) AS current_cost, COALESCE(pn.last_rollup_cost, 0) AS last_rollup_cost,
       COALESCE((SELECT MIN(p.price_ea) FROM price p
        WHERE p.part_id = pn.id AND p.is_active = TRUE AND p.supplier_id = pn.default_supplier_id), 0)::numeric AS preferred_price,
       EXISTS(SELECT 1 FROM bom c WHERE c.parent_part_id = pn.id) AS has_bom,
       (SELECT COUNT(*) FROM part_attachment f WHERE f.part_id = pn.id AND f.is_active)::int AS attachment_count,
       (SELECT COUNT(*) FROM po_line pol WHERE pol.part_id = pn.id)::int AS po_line_count
FROM bom pl
JOIN part pn ON pl.component_part_id = pn.id
WHERE pl.parent_part_id = $1
ORDER BY pl.line_number;

-- name: ListBOMEdges :many
-- A parent's BOM lines in line order with just the component's part number and
-- description (the BOM editor and paste preview); ListBOMLines adds the cost columns.
SELECT pl.id, pl.line_number, pl.qty, pl.component_part_id,
       pn.part_number, pn.description
FROM bom pl
JOIN part pn ON pl.component_part_id = pn.id
WHERE pl.parent_part_id = $1
ORDER BY pl.line_number;

-- name: ListBOMTree :many
-- Every BOM edge reachable from root_id, with each component's cost inputs, for the
-- in-memory cost walks. UNION (not UNION ALL) expands each part once and so also
-- terminates on a cyclic BOM; cycle detection stays with the caller.
WITH RECURSIVE tree(part_id) AS (
    SELECT sqlc.arg(root_id)::int
    UNION
    SELECT b.component_part_id FROM bom b JOIN tree t ON b.parent_part_id = t.part_id
)
SELECT pl.parent_part_id, pl.component_part_id, pl.qty,
       COALESCE(pn.current_cost, 0) AS current_cost,
       COALESCE((SELECT MIN(p.price_ea) FROM price p
        WHERE p.part_id = pn.id AND p.is_active = TRUE AND p.supplier_id = pn.default_supplier_id), 0)::numeric AS preferred_price,
       EXISTS(SELECT 1 FROM bom c WHERE c.parent_part_id = pn.id) AS has_bom
FROM bom pl
JOIN part pn ON pl.component_part_id = pn.id
WHERE pl.parent_part_id IN (SELECT part_id FROM tree)
ORDER BY pl.parent_part_id, pl.line_number, pl.id;

-- name: ListWhereUsed :many
-- The BOM lines that use a part, with each parent's part data, by parent part number.
SELECT pl.line_number, pl.qty, pl.parent_part_id,
       pn.part_number, pn.description,
       pn.revision, COALESCE(pn.category, '') AS category
FROM bom pl
JOIN part pn ON pl.parent_part_id = pn.id
WHERE pl.component_part_id = $1
ORDER BY pn.part_number;

-- name: GetPartRollup :one
SELECT COALESCE(last_rollup_cost, 0) AS last_rollup_cost, last_rollup_at FROM part WHERE id = $1;

-- name: GetPartByNumber :one
SELECT id, part_number, description FROM part WHERE part_number = $1;

-- name: ListPartsByNumber :many
-- part_numbers is a JSON array of strings.
SELECT id, part_number, description FROM part
WHERE part_number IN (SELECT jsonb_array_elements_text(sqlc.arg(part_numbers)::text::jsonb));

-- name: GetPartByConfigKey :one
-- The part whose id app_config holds under setting_key (#440).
SELECT p.id, p.part_number
FROM app_config ac
JOIN part p ON p.id::text = ac.setting_value
WHERE ac.setting_key = sqlc.arg(setting_key);

-- name: DeleteBOMLines :exec
-- ids is a JSON array of numbers.
DELETE FROM bom WHERE parent_part_id = sqlc.arg(parent_part_id)
  AND id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids)::text::jsonb)::int);

-- name: UpdateBOMLines :exec
UPDATE bom b SET line_number = u.line_number, qty = u.qty, component_part_id = u.component_part_id
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb) AS u(id int, line_number int, qty numeric, component_part_id int)
WHERE b.id = u.id AND b.parent_part_id = sqlc.arg(parent_part_id);

-- name: InsertBOMLines :exec
INSERT INTO bom (parent_part_id, component_part_id, line_number, qty)
SELECT sqlc.arg(parent_part_id)::int, u.component_part_id, u.line_number, u.qty
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb) AS u(ord int, line_number int, qty numeric, component_part_id int)
ORDER BY u.ord;

-- name: CopyBOM :exec
INSERT INTO bom (parent_part_id, component_part_id, line_number, qty)
SELECT sqlc.arg(dst_id)::int, s.component_part_id, s.line_number, s.qty FROM bom s WHERE s.parent_part_id = sqlc.arg(src_id);

-- name: ListPartPrices :many
-- Every price row of a part (active or not), by supplier name, newest first, then pack size.
SELECT p.id, p.price_ea, p.price_pack, p.pack_size, COALESCE(p.is_active, FALSE) AS is_active,
       p.effective_date, p.supplier_id, COALESCE(s.name, '') AS supplier_name
FROM price p
LEFT JOIN company s ON p.supplier_id = s.id
WHERE p.part_id = $1
ORDER BY s.name, p.effective_date DESC, p.pack_size;

-- name: GetPartPrice :one
SELECT p.id, p.price_ea, p.price_pack, p.pack_size, COALESCE(p.is_active, FALSE) AS is_active,
       p.effective_date, p.supplier_id, COALESCE(s.name, '') AS supplier_name
FROM price p
LEFT JOIN company s ON p.supplier_id = s.id
WHERE p.id = sqlc.arg(id) AND p.part_id = sqlc.arg(part_id);

-- name: GetDefaultSupplier :one
SELECT default_supplier_id FROM part WHERE id = $1;

-- name: SetDefaultSupplier :exec
UPDATE part SET default_supplier_id = sqlc.arg(supplier_id) WHERE id = sqlc.arg(id);

-- name: CreatePrice :exec
INSERT INTO price (part_id, supplier_id, pack_size, price_ea, price_pack, effective_date, is_active)
VALUES (sqlc.arg(part_id), sqlc.arg(supplier_id), sqlc.narg(pack_size), sqlc.narg(price_ea), sqlc.narg(price_pack),
        sqlc.arg(effective_date)::text::date, TRUE);

-- name: SetPriceActive :exec
UPDATE price SET is_active = sqlc.arg(is_active)::boolean WHERE id = sqlc.arg(id) AND part_id = sqlc.arg(part_id);

-- name: DeleteInactivePrice :exec
DELETE FROM price WHERE id = sqlc.arg(id) AND part_id = sqlc.arg(part_id) AND is_active = FALSE;

-- name: SetPartRollups :exec
-- Stores every rolled-up cost in one statement, so all parts share one last_rollup_at.
-- ids and costs are comma-separated, index-aligned (see ListBuildCostParts).
UPDATE part SET last_rollup_cost = u.cost, last_rollup_at = CURRENT_TIMESTAMP
FROM (SELECT unnest(string_to_array(sqlc.arg(ids)::text, ',')::int[]) AS id,
             unnest(string_to_array(sqlc.arg(costs)::text, ',')::numeric[]) AS cost) u
WHERE part.id = u.id;

-- ListBuildCostParts and ListActivePriceTiers take their ids comma-separated: sqlc's
-- database/sql output would pass an int[] param through lib/pq's pq.Array.
-- name: ListBuildCostParts :many
SELECT id, part_number, description, default_supplier_id
FROM part WHERE id = ANY(string_to_array(sqlc.arg(ids)::text, ',')::int[]);

-- name: ListActivePriceTiers :many
SELECT part_id, supplier_id, price_ea, pack_size
FROM price WHERE is_active = TRUE AND part_id = ANY(string_to_array(sqlc.arg(part_ids)::text, ',')::int[]);

-- name: ListPartOrders :many
-- Every PO line of a part with its PO header, newest order first (undated first); a NULL n means no limit.
SELECT po.number, COALESCE(po.supplier_name, '') AS supplier_name, po.supplier_id, po.date_ordered, po.date_closed,
       COALESCE(po.status, '') AS status, pol.line_number, pol.qty, pol.unit_cost,
       COALESCE(pol.description, '') AS description, COALESCE(pol.vendor_part_number, '') AS vendor_part_number
FROM po_line pol
JOIN purchase_order po ON pol.po_id = po.id
WHERE pol.part_id = sqlc.arg(part_id)::int
ORDER BY po.date_ordered DESC, po.id DESC, pol.line_number
LIMIT sqlc.narg(n)::int;

-- name: ListPartOpenPOLines :many
-- Open PO lines of a part with qty still to receive, soonest expected first (undated last); every
-- row carries the part's total on order (#386).
SELECT po.number, COALESCE(po.supplier_name, '') AS supplier_name, COALESCE(po.status, '') AS status,
       (pol.qty - pol.received_qty)::numeric AS remaining, po.date_ordered, po.date_requested, pol.lead_time_days,
       SUM(pol.qty - pol.received_qty) OVER ()::numeric AS on_order_total
FROM po_line pol
JOIN purchase_order po ON pol.po_id = po.id
WHERE pol.part_id = sqlc.arg(part_id)::int AND po.status IN ('open', 'sent', 'partially_received')
  AND pol.received_qty < pol.qty
ORDER BY COALESCE(po.date_requested, po.date_ordered + pol.lead_time_days) NULLS LAST, po.id, pol.line_number
LIMIT sqlc.arg(n)::int;

-- name: ListRecentPartTxns :many
SELECT txn_type, qty, txn_date
FROM inventory_transaction WHERE part_id = sqlc.arg(part_id) ORDER BY txn_date DESC, id DESC LIMIT sqlc.arg(n)::int;

-- name: GetPreferredSupplier :one
-- The part's preferred supplier and its first-added supplier_part row, if any. No row when
-- default_supplier_id is NULL.
SELECT c.id, COALESCE(c.name, '') AS name, sp.id AS supplier_part_id,
       COALESCE(sp.supplier_pn, '') AS supplier_pn, COALESCE(sp.supplier_desc, '') AS supplier_desc
FROM part p
JOIN company c ON c.id = p.default_supplier_id
LEFT JOIN supplier_part sp ON sp.part_id = p.id AND sp.supplier_id = c.id
WHERE p.id = $1
ORDER BY sp.id LIMIT 1;

-- name: ListPartPricePoints :many
-- PO lines, then active priced price-list rows, each oldest first ('po' sorts before 'price').
SELECT 'po'::text AS source, po.number AS po_number, COALESCE(po.supplier_name, '') AS supplier_name,
       po.date_ordered AS point_date, pol.unit_cost AS cost, NULL::numeric AS pack_size
FROM po_line pol
JOIN purchase_order po ON pol.po_id = po.id
WHERE pol.part_id = sqlc.arg(part_id)::int AND po.date_ordered IS NOT NULL
UNION ALL
SELECT 'price'::text, ''::text, COALESCE(c.name, ''), p.effective_date, p.price_ea, p.pack_size
FROM price p
LEFT JOIN company c ON p.supplier_id = c.id
WHERE p.part_id = sqlc.arg(part_id)::int AND p.is_active = TRUE AND p.effective_date IS NOT NULL AND p.price_ea IS NOT NULL
ORDER BY source, point_date;

-- name: PreferredSupplierMinPrice :one
-- The preferred supplier's cheapest active price (NULL prices sort last); no row when there is none.
SELECT price_ea FROM price WHERE part_id = sqlc.arg(part_id) AND is_active = TRUE
AND supplier_id = (SELECT default_supplier_id FROM part WHERE id = sqlc.arg(part_id))
ORDER BY price_ea LIMIT 1;

-- name: EnsureDefaultSupplier :exec
UPDATE part SET default_supplier_id = sqlc.arg(supplier_id)::int WHERE id = sqlc.arg(id) AND default_supplier_id IS NULL;

-- name: SearchParts :many
-- Autocomplete: part_number ILIKE pattern, or description/detail ILIKE pattern when by_desc.
-- The pattern is prepared by db.EscapeLike (ESCAPE '\').
SELECT id, part_number, revision,
       description, detail, COALESCE(category, '') AS category,
       EXISTS(SELECT 1 FROM bom b WHERE b.parent_part_id = part.id) AS has_bom
FROM part
WHERE CASE WHEN sqlc.arg(by_desc)::bool
           THEN description ILIKE sqlc.arg(pattern)::text ESCAPE '\' OR detail ILIKE sqlc.arg(pattern)::text ESCAPE '\'
           ELSE part_number ILIKE sqlc.arg(pattern)::text ESCAPE '\' END
ORDER BY part_number
LIMIT sqlc.arg(n)::int;

-- name: GetSupplierPartDefaults :one
-- The pair's first-added supplier_part row plus its smallest-pack active price_ea; no row when
-- there is no link.
SELECT COALESCE(sp.supplier_pn, '') AS supplier_pn, sp.min_increment,
       (SELECT pr.price_ea FROM price pr
        WHERE pr.part_id = sp.part_id AND pr.supplier_id = sp.supplier_id AND pr.is_active = TRUE
        ORDER BY pr.pack_size LIMIT 1) AS price_ea
FROM supplier_part sp
WHERE sp.part_id = sqlc.arg(part_id) AND sp.supplier_id = sqlc.arg(supplier_id)
ORDER BY sp.id
LIMIT 1;

-- name: LinkSupplierPN :exec
-- Links a supplier part number unless the pair already has it, ignoring capitals, spaces and dashes
-- (a number made only of those is compared exactly). A link of the pair without a part number (an
-- RFQ adds those) gets this one instead of a second link.
WITH existing AS (
  SELECT id, COALESCE(supplier_part.supplier_pn, '') AS pn FROM supplier_part
  WHERE part_id = sqlc.arg(part_id)::int AND supplier_id = sqlc.arg(supplier_id)::int
), matched AS (
  SELECT id FROM existing
  WHERE pn = sqlc.arg(supplier_pn)::text
     OR (lower(regexp_replace(pn, '[\s-]', '', 'g')) = lower(regexp_replace(sqlc.arg(supplier_pn)::text, '[\s-]', '', 'g'))
         AND lower(regexp_replace(sqlc.arg(supplier_pn)::text, '[\s-]', '', 'g')) <> '')
), filled AS (
  UPDATE supplier_part SET supplier_pn = sqlc.arg(supplier_pn)::text
  WHERE id = (SELECT MIN(id) FROM existing WHERE pn = '')
    AND NOT EXISTS (SELECT 1 FROM matched)
  RETURNING id
)
INSERT INTO supplier_part (part_id, supplier_id, supplier_pn)
SELECT sqlc.arg(part_id)::int, sqlc.arg(supplier_id)::int, sqlc.arg(supplier_pn)::text
WHERE NOT EXISTS (SELECT 1 FROM filled)
  AND NOT EXISTS (SELECT 1 FROM matched);

-- name: DeactivatePrices :exec
UPDATE price SET is_active = FALSE
WHERE part_id = sqlc.arg(part_id) AND supplier_id = sqlc.arg(supplier_id) AND pack_size = sqlc.arg(pack_size)::numeric AND is_active = TRUE;

-- name: ListUOMs :many
SELECT uom_id, abbreviation, display_name, unit_type FROM uom ORDER BY unit_type, abbreviation;
