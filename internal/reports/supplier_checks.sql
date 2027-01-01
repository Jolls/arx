-- Data Quality → Suppliers and cost checks, and the one under Companies.

-- name: ListDuplicateSupplierLinks :many
-- Every link of each part and supplier with two or more, grouped together, the link Arx uses (the
-- first added) first. supplier_pn is '' when blank; compare_pn ignores capitals, spaces and dashes.
SELECT p.id AS part_id, p.part_number, COALESCE(p.category, '') AS category, c.id AS supplier_id, c.name AS supplier_name,
       (CASE WHEN btrim(COALESCE(sp.supplier_pn, '')) = '' THEN '' ELSE sp.supplier_pn END)::text AS supplier_pn,
       lower(regexp_replace(COALESCE(sp.supplier_pn, ''), '[\s-]', '', 'g'))::text AS compare_pn
FROM supplier_part sp
JOIN part p ON p.id = sp.part_id
JOIN company c ON c.id = sp.supplier_id
WHERE p.is_active = TRUE
  AND (sp.part_id, sp.supplier_id) IN (SELECT part_id, supplier_id FROM supplier_part
                                       GROUP BY part_id, supplier_id HAVING COUNT(*) > 1)
ORDER BY p.part_number, p.id, c.name, c.id, sp.id;

-- name: ListPartsMissingDefaultSupplier :many
SELECT p.id, p.part_number, p.description, COALESCE(p.category, '') AS category
FROM part p
JOIN part_category pc ON pc.code = p.category
WHERE p.is_active = TRUE AND pc.is_purchased AND p.default_supplier_id IS NULL
ORDER BY p.part_number ASC;

-- name: ListInactivePreferredSuppliers :many
SELECT p.id, p.part_number, COALESCE(p.category, '') AS category, c.name AS supplier_name,
       (c.is_active IS NOT TRUE)::boolean AS inactive, (c.is_supplier IS NOT TRUE)::boolean AS not_supplier
FROM part p
JOIN company c ON c.id = p.default_supplier_id
WHERE p.is_active = TRUE AND (c.is_active IS NOT TRUE OR c.is_supplier IS NOT TRUE)
ORDER BY p.part_number;

-- name: ListBOMPartsNoCost :many
-- Purchased and OPS parts on an active part's BOM that LeafCost (internal/parts/cost.go) finds no
-- cost for: no BOM of their own, no positive preferred-supplier price and no positive unit cost.
SELECT p.id, p.part_number, p.description, COALESCE(p.category, '') AS category,
       COUNT(DISTINCT b.parent_part_id)::int AS bom_count
FROM part p
JOIN part_category pc ON pc.code = p.category
JOIN bom b ON b.component_part_id = p.id
JOIN part parent ON parent.id = b.parent_part_id AND parent.is_active = TRUE
WHERE p.is_active = TRUE AND (pc.is_purchased OR pc.code = 'OPS')
  AND NOT EXISTS (SELECT 1 FROM bom c WHERE c.parent_part_id = p.id)
  AND COALESCE((SELECT MIN(pr.price_ea) FROM price pr
       WHERE pr.part_id = p.id AND pr.is_active = TRUE AND pr.supplier_id = p.default_supplier_id), 0) <= 0
  AND COALESCE(p.current_cost, 0) <= 0
GROUP BY p.id
ORDER BY p.part_number;

-- name: ListBadDefaultContacts :many
-- Active companies whose default contact is inactive or isn't their own.
SELECT c.id, c.name, cn.display_name AS contact_name,
       (cn.is_active IS NOT TRUE)::boolean AS inactive,
       (cn.company_id IS NULL)::boolean AS no_company,
       (cn.company_id IS DISTINCT FROM c.id)::boolean AS not_own
FROM company c
JOIN contact cn ON cn.id = c.default_contact
WHERE c.is_active = TRUE AND (cn.is_active IS NOT TRUE OR cn.company_id IS DISTINCT FROM c.id)
ORDER BY c.name;

-- name: ListPartsStaleRollup :many
-- Never rolled up: NULL-only, no age threshold.
SELECT id, part_number, description, COALESCE(category, '') AS category
FROM part
WHERE is_active = TRUE AND (last_rollup_cost IS NULL OR last_rollup_at IS NULL)
ORDER BY part_number ASC;
