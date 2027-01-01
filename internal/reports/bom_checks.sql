-- Data Quality → BOMs checks, and the loop search a BOM save shares with them.

-- name: ListAllBOMEdges :many
-- Every BOM line, including those of inactive assemblies.
SELECT b.parent_part_id, a.part_number AS parent_number, b.component_part_id, c.part_number AS component_number,
       (a.is_active IS TRUE)::boolean AS parent_active
FROM bom b
JOIN part a ON a.id = b.parent_part_id
JOIN part c ON c.id = b.component_part_id;

-- name: ListBOMSubtreeEdges :many
-- Every BOM line reachable from root_id. UNION expands each part once, so a loop terminates.
WITH RECURSIVE tree(part_id) AS (
    SELECT sqlc.arg(root_id)::int
    UNION
    SELECT b.component_part_id FROM bom b JOIN tree t ON b.parent_part_id = t.part_id
)
SELECT b.parent_part_id, a.part_number AS parent_number, b.component_part_id, c.part_number AS component_number
FROM bom b
JOIN part a ON a.id = b.parent_part_id
JOIN part c ON c.id = b.component_part_id
WHERE b.parent_part_id IN (SELECT part_id FROM tree);

-- name: ListBOMLinesNoQuantity :many
SELECT a.id AS assembly_id, a.part_number AS assembly, b.line_number, c.part_number, b.qty
FROM bom b
JOIN part a ON a.id = b.parent_part_id
JOIN part c ON c.id = b.component_part_id
WHERE a.is_active = TRUE AND b.qty <= 0
ORDER BY a.part_number, b.line_number, b.id;

-- name: ListInactiveBOMParts :many
SELECT a.id AS assembly_id, a.part_number AS assembly, b.line_number, c.part_number
FROM bom b
JOIN part a ON a.id = b.parent_part_id
JOIN part c ON c.id = b.component_part_id
WHERE a.is_active = TRUE AND c.is_active IS NOT TRUE
ORDER BY a.part_number, b.line_number, b.id;

-- name: ListRepeatedBOMParts :many
SELECT a.id AS assembly_id, a.part_number AS assembly, c.part_number,
       string_agg(b.line_number::text, ', ' ORDER BY b.line_number)::text AS line_numbers
FROM bom b
JOIN part a ON a.id = b.parent_part_id
JOIN part c ON c.id = b.component_part_id
WHERE a.is_active = TRUE
GROUP BY a.id, a.part_number, c.id, c.part_number
HAVING COUNT(*) > 1
ORDER BY a.part_number, c.part_number;
