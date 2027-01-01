-- Data Quality → Stock checks, and the Utilities checks on stock and records.

-- name: ListNegativeStockParts :many
-- Stock only counts where the category has Inventory on, or the part has no category.
SELECT p.id, p.part_number, p.description, COALESCE(p.category, '') AS category, p.stock_on_hand AS qty
FROM part p LEFT JOIN part_category c ON c.code = p.category
WHERE p.is_active = TRUE AND p.stock_on_hand < 0 AND (p.category IS NULL OR c.is_inventory_visible)
ORDER BY p.part_number;

-- name: ListUnlottedStockParts :many
SELECT p.id, p.part_number, p.description, COALESCE(p.category, '') AS category, SUM(t.qty)::numeric AS qty
FROM part p JOIN inventory_transaction t ON t.part_id = p.id AND t.lot_id IS NULL
WHERE p.is_active = TRUE AND p.tracking_mode IN ('lot', 'lot_serial')
GROUP BY p.id
HAVING SUM(t.qty) <> 0
ORDER BY p.part_number;

-- name: ListStockMismatchParts :many
SELECT p.id, p.part_number, COALESCE(p.category, '') AS category, p.stock_on_hand, COALESCE(t.qty, 0)::numeric AS txn_total
FROM part p
LEFT JOIN (SELECT part_id, SUM(qty) AS qty FROM inventory_transaction GROUP BY part_id) t ON t.part_id = p.id
WHERE p.is_active = TRUE AND p.stock_on_hand <> COALESCE(t.qty, 0)
ORDER BY p.part_number;

-- name: ListLookAlikes :many
-- Part numbers, company names and one manufacturer's part numbers (scope) that differ only in capitals,
-- spaces or dashes. A group needs two spellings, so one manufacturer part number on two parts isn't listed.
SELECT g.record_type::text AS record_type, g.scope::int AS scope, g.key::text AS key, g.record_id::int AS record_id,
       g.value::text AS value, g.maker::text AS maker, g.part_number::text AS part_number,
       g.category::text AS category
FROM (
  SELECT k.*, MIN(k.value) OVER w AS first_value, MAX(k.value) OVER w AS last_value
  FROM (
    SELECT n.*, lower(regexp_replace(n.value, '[\s-]', '', 'g')) AS key
    FROM (
      SELECT 1 AS type_order, 'Part' AS record_type, 0 AS scope, id AS record_id, part_number::text AS value,
             '' AS maker, '' AS part_number, '' AS category
      FROM part WHERE is_active = TRUE
      UNION ALL
      SELECT 2, 'Company', 0, id, name::text, '', '', '' FROM company WHERE is_active = TRUE
      UNION ALL
      SELECT 3, 'Manufacturer part', m.mfg_id, p.id, m.mfg_part_number::text, c.name::text, p.part_number::text,
             COALESCE(p.category, '')
      FROM mfg_part m
      JOIN part p ON p.id = m.part_id AND p.is_active = TRUE
      JOIN company c ON c.id = m.mfg_id
      WHERE m.is_active = TRUE
    ) n
  ) k
  WHERE k.key <> ''
  WINDOW w AS (PARTITION BY k.type_order, k.scope, k.key)
) g
WHERE g.first_value <> g.last_value
ORDER BY g.type_order, g.key, g.scope, g.value, g.part_number;

-- name: ListPOLinesWrongPart :many
-- The line's part number belongs to another part than the linked one. A renumbered part isn't listed.
SELECT po.number, l.line_number, btrim(l.part_number_snapshot)::text AS line_part_number,
       p.id AS part_id, p.part_number
FROM po_line l
JOIN purchase_order po ON po.id = l.po_id
JOIN part p ON p.id = l.part_id
WHERE po.status IS DISTINCT FROM 'cancelled'
  AND lower(btrim(l.part_number_snapshot)) <> lower(p.part_number)
  AND EXISTS (SELECT 1 FROM part o WHERE o.id <> p.id AND lower(o.part_number) = lower(btrim(l.part_number_snapshot)))
ORDER BY po.number, l.line_number;
