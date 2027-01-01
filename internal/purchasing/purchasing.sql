-- name: ListSupplierRows :many
-- The /suppliers grid: every company with its default contact's name/country.
SELECT su.id, su.name, COALESCE(su.supplier_code, '') AS supplier_code,
       (SELECT COUNT(*) FROM supplier_part sp WHERE sp.supplier_id = su.id)::int AS supplier_part_count,
       (SELECT COUNT(*) FROM purchase_order po WHERE po.supplier_id = su.id)::int AS po_count,
       COALESCE(su.is_active, FALSE) AS is_active,
       COALESCE(cn.display_name, '') AS contact_name, COALESCE(cn.country, '') AS contact_country
FROM company su
LEFT JOIN contact cn ON su.default_contact = cn.id
ORDER BY su.name ASC;

-- name: GetSupplier :one
SELECT su.id, su.name, COALESCE(su.supplier_code, '') AS supplier_code, COALESCE(su.notes, '') AS notes,
       su.default_contact, COALESCE(su.is_active, FALSE) AS is_active,
       COALESCE(su.is_supplier, FALSE) AS is_supplier, COALESCE(su.is_manufacturer, FALSE) AS is_manufacturer,
       (SELECT COUNT(*) FROM supplier_part sp WHERE sp.supplier_id = su.id)::int AS supplier_part_count,
       (SELECT COUNT(*) FROM purchase_order po WHERE po.supplier_id = su.id)::int AS po_count,
       su.date_modified, su.primary_attachment_id,
       su.bulk_order_delimiter, su.bulk_order_pn_source,
       COALESCE(cn.display_name, '') AS contact_name, COALESCE(cn.phone_1, '') AS contact_phone,
       COALESCE(cn.email, '') AS contact_email, COALESCE(cn.city, '') AS contact_city
FROM company su
LEFT JOIN contact cn ON su.default_contact = cn.id
WHERE su.id = $1;

-- name: GetSupplierBasic :one
-- The one-row company fields behind PO and RFQ actions, without GetSupplier's join and counts (#264).
SELECT name, COALESCE(supplier_code, '') AS supplier_code, default_contact,
       bulk_order_delimiter, bulk_order_pn_source, COALESCE(is_supplier, FALSE)::boolean AS is_supplier
FROM company WHERE id = $1;

-- name: CreateSupplier :one
-- The bulk-order options keep their column defaults.
INSERT INTO company (name, supplier_code, default_contact, is_active, is_supplier, is_manufacturer, notes)
VALUES (sqlc.arg(name), sqlc.arg(supplier_code)::text, sqlc.narg(default_contact),
        sqlc.arg(is_active)::boolean, sqlc.arg(is_supplier)::boolean, sqlc.arg(is_manufacturer)::boolean,
        sqlc.arg(notes)::text)
RETURNING id;

-- name: UpdateSupplier :exec
UPDATE company SET name = sqlc.arg(name), supplier_code = sqlc.arg(supplier_code)::text,
       default_contact = sqlc.narg(default_contact),
       is_active = sqlc.arg(is_active)::boolean, is_supplier = sqlc.arg(is_supplier)::boolean,
       is_manufacturer = sqlc.arg(is_manufacturer)::boolean,
       notes = sqlc.arg(notes)::text, date_modified = CURRENT_TIMESTAMP,
       bulk_order_delimiter = sqlc.arg(bulk_order_delimiter), bulk_order_pn_source = sqlc.arg(bulk_order_pn_source)
WHERE id = sqlc.arg(id);

-- name: SearchSuppliers :many
-- Typeahead: active companies whose name is ILIKE pattern, with the default contact's city.
SELECT su.id, su.name, COALESCE(cn.city, '') AS city
FROM company su
LEFT JOIN contact cn ON su.default_contact = cn.id
WHERE su.name ILIKE sqlc.arg(pattern)::text ESCAPE '\' AND su.is_active = TRUE
  AND (NOT sqlc.arg(supplier_only)::boolean OR su.is_supplier = TRUE)
ORDER BY su.name
LIMIT sqlc.arg(n)::int;

-- name: ListSupplierPOs :many
-- A supplier's POs (RFQ quotes included), most recent first; a NULL n means no limit.
SELECT number, COALESCE(status, '') AS status, date_ordered, COALESCE(total_cost, 0)::numeric AS total
FROM purchase_order
WHERE supplier_id = sqlc.arg(supplier_id)::int
ORDER BY date_ordered DESC, id DESC
LIMIT sqlc.narg(n)::int;

-- name: ListSupplierPOLines :many
-- Every line of every PO for a supplier (RFQ quotes included), newest PO first (undated first),
-- then line number.
SELECT po.number, COALESCE(po.status, '') AS status, po.date_ordered, po.date_closed,
       pol.line_number, pol.part_id, COALESCE(pol.part_number_snapshot, '') AS part_number,
       COALESCE(pol.vendor_part_number, '') AS vendor_part_number,
       COALESCE(pol.description, '') AS description, pol.qty, pol.unit_cost
FROM po_line pol
JOIN purchase_order po ON pol.po_id = po.id
WHERE po.supplier_id = sqlc.arg(supplier_id)::int
ORDER BY po.date_ordered DESC, po.id DESC, pol.line_number;

-- name: GetSupplierPOSummary :one
-- Open PO count/value and last order date for the supplier popout (#386).
SELECT (COUNT(*) FILTER (WHERE status IN ('open', 'sent', 'partially_received')))::int AS open_count,
       COALESCE(SUM(total_cost) FILTER (WHERE status IN ('open', 'sent', 'partially_received')), 0)::numeric AS open_value,
       (COUNT(date_ordered) > 0)::bool AS has_ordered, COALESCE(MAX(date_ordered), DATE '1970-01-01')::date AS last_ordered
FROM purchase_order
WHERE supplier_id = sqlc.arg(supplier_id)::int;

-- name: ListTopSupplierParts :many
SELECT pn.id AS part_id, pn.part_number, pn.description
FROM supplier_part sp
JOIN part pn ON sp.part_id = pn.id
WHERE sp.supplier_id = sqlc.arg(supplier_id)::int
ORDER BY pn.part_number
LIMIT sqlc.arg(n)::int;

-- name: ListSupplierLinkedParts :many
-- The supplier's Parts tab. unit_abbr is the explicit purchase unit, else the part's base
-- unit; thumb_file as in parts.ListParts.
SELECT sp.id, sp.part_id, COALESCE(sp.supplier_pn, '') AS supplier_pn,
       COALESCE(sp.supplier_desc, '') AS supplier_desc, COALESCE(sp.lead_time, '') AS lead_time,
       sp.min_increment,
       pn.part_number, pn.description, pn.revision,
       COALESCE(pn.category, '') AS category,
       sp.uom_id AS unit_id,
       COALESCE(pu.abbreviation, bu.abbreviation, '')::text AS unit_abbr,
       (sp.uom_id IS NOT NULL)::boolean AS unit_is_explicit,
       COALESCE((SELECT MIN(file_name) FROM part_attachment a
                 WHERE a.part_id = pn.id AND a.is_active = TRUE AND a.category = sqlc.arg(thumb_category)::text), '')::text AS thumb_file
FROM supplier_part sp
JOIN part pn ON sp.part_id = pn.id
LEFT JOIN uom pu ON sp.uom_id = pu.uom_id
LEFT JOIN uom bu ON pn.uom_id = bu.uom_id
WHERE sp.supplier_id = sqlc.arg(supplier_id)::int
ORDER BY pn.part_number;

-- name: ListSupplierPOLinks :many
-- (part, PO number) pairs for a supplier's non-RFQ PO lines, PO number descending.
SELECT pol.part_id, po.number
FROM po_line pol
JOIN purchase_order po ON pol.po_id = po.id
WHERE po.supplier_id = sqlc.arg(supplier_id)::int AND po.rfq_group_id IS NULL
ORDER BY po.number DESC;

-- name: ListPORows :many
-- The /pos grid, number descending. RFQ quotes (rfq_group_id set) live on /rfqs (ListRFQQuotes).
SELECT number, COALESCE(status, '') AS status, supplier_id, COALESCE(supplier_name, '') AS supplier_name,
       date_ordered, date_closed, COALESCE(orderer, '') AS orderer, COALESCE(total_cost, 0) AS total
FROM purchase_order
WHERE rfq_group_id IS NULL
ORDER BY number DESC;

-- name: ListRFQQuotes :many
-- Every RFQ quote (a PO row in an RFQ group), newest group first, quotes in creation (R1, R2... R10) order;
-- the /rfqs page groups them.
SELECT number, COALESCE(status, '') AS status, supplier_id, rfq_group_id::int AS rfq_group_id, COALESCE(supplier_name, '') AS supplier_name,
       date_requested, COALESCE(total_cost, 0) AS total
FROM purchase_order
WHERE rfq_group_id IS NOT NULL
ORDER BY rfq_group_id DESC, id;

-- name: ListPOExportRows :many
-- One row per PO line (a PO without lines once, line columns NULL), for the CSV export.
SELECT p.number, COALESCE(p.status, '') AS status, COALESCE(p.supplier_name, '') AS supplier_name,
       p.date_ordered, p.date_closed, COALESCE(p.orderer, '') AS orderer, COALESCE(p.total_cost, 0) AS total,
       l.line_number, COALESCE(l.part_number_snapshot, '') AS part_number, COALESCE(l.description, '') AS description,
       COALESCE(l.qty, 0) AS qty, COALESCE(l.unit_cost, 0) AS unit_cost,
       COALESCE(l.vendor_part_number, '') AS vendor_part_number
FROM purchase_order p
LEFT JOIN po_line l ON l.po_id = p.id
ORDER BY p.number DESC, l.line_number;

-- name: GetPO :one
SELECT id, number, COALESCE(status, '') AS status, COALESCE(approval_status, '') AS approval_status,
       COALESCE(is_active, FALSE) AS is_active, COALESCE(orderer, '') AS orderer, COALESCE(account_id, '') AS account_id,
       date_ordered, date_requested, date_closed, date_printed, date_modified,
       supplier_id, COALESCE(supplier_name, '') AS supplier_name, COALESCE(supplier_contact, '') AS supplier_contact,
       supplier_contact_id, COALESCE(supplier_email, '') AS supplier_email,
       COALESCE(supplier_address, '') AS supplier_address, COALESCE(supplier_city, '') AS supplier_city,
       COALESCE(supplier_state, '') AS supplier_state, COALESCE(supplier_zipcode, '') AS supplier_zipcode,
       COALESCE(supplier_country, '') AS supplier_country, COALESCE(supplier_phone_number, '') AS supplier_phone_number,
       COALESCE(supplier_fax_number, '') AS supplier_fax_number,
       receiver_id, COALESCE(receiver_name, '') AS receiver_name, COALESCE(receiver_contact, '') AS receiver_contact,
       receiver_contact_id, COALESCE(receiver_email, '') AS receiver_email,
       COALESCE(receiver_address, '') AS receiver_address, COALESCE(receiver_city, '') AS receiver_city,
       COALESCE(receiver_state, '') AS receiver_state, COALESCE(receiver_zipcode, '') AS receiver_zipcode,
       COALESCE(receiver_country, '') AS receiver_country, COALESCE(receiver_phone, '') AS receiver_phone,
       COALESCE(receiver_fax, '') AS receiver_fax,
       tax1, shipping_cost, misc_cost, total_cost,
       COALESCE(notes, '') AS notes, internal_notes, rfq_group_id
FROM purchase_order
WHERE number = $1;

-- name: GetPOSupplierID :one
SELECT supplier_id FROM purchase_order WHERE number = $1;

-- name: ListPOLines :many
-- A PO's lines by line number, with the part's tracking mode, primary attachment, category and
-- whether it has a BOM and no preferred supplier.
SELECT pol.id, pol.line_number, COALESCE(pol.part_number_snapshot, '') AS part_number_snapshot,
       COALESCE(pol.revision_snapshot, '') AS revision_snapshot, COALESCE(pol.description, '') AS description,
       pol.qty, pol.unit_cost, COALESCE(pol.vendor_part_number, '') AS vendor_part_number, pol.part_id,
       pol.lead_time_days, pol.received_qty, pol.date_received,
       COALESCE(p.tracking_mode, '') AS tracking_mode,
       fil.id AS att_id, COALESCE(fil.file_name, '') AS att_file_name, COALESCE(fil.category, '') AS att_category,
       (p.id IS NOT NULL AND p.default_supplier_id IS NULL)::boolean AS needs_preferred,
       COALESCE(p.category, '') AS category, EXISTS(SELECT 1 FROM bom b WHERE b.parent_part_id = p.id) AS has_bom
FROM po_line pol
JOIN purchase_order po ON pol.po_id = po.id
LEFT JOIN part p ON pol.part_id = p.id
LEFT JOIN part_attachment fil ON p.primary_attachment_id = fil.id
WHERE po.number = $1
ORDER BY pol.line_number;

-- name: ListPOReceipts :many
-- The receipt ledger rows recorded against a PO's lines, newest first.
SELECT it.txn_date, pol.part_id, COALESCE(pol.part_number_snapshot, '') AS part_number, it.qty, it.username,
       it.lot_id, COALESCE(l.lot_number, '') AS lot_number
FROM inventory_transaction it
JOIN po_line pol ON it.po_line_id = pol.id
LEFT JOIN lot l ON l.id = it.lot_id
WHERE pol.po_id = $1 AND it.txn_type = 'receipt'
ORDER BY it.txn_date DESC, it.id DESC;

-- name: ListPOHistory :many
-- A PO's status + approval timeline, newest first.
SELECT event_type, COALESCE(from_status, '') AS from_status, COALESCE(to_status, '') AS to_status,
       COALESCE(action, '') AS action, COALESCE(note, '') AS note, changed_by, changed_at
FROM purchase_order_history
WHERE po_id = $1
ORDER BY changed_at DESC, id DESC;

-- name: ListSuggestedLinks :many
-- Catalog lines on a PO whose vendor part number has no supplier_part row for the PO's supplier,
-- ignoring capitals, spaces and dashes (a number made only of those is compared exactly).
SELECT pol.part_id::int AS part_id, COALESCE(pol.part_number_snapshot, '') AS part_number, pol.vendor_part_number::text AS vendor_part_number
FROM po_line pol
JOIN purchase_order po ON pol.po_id = po.id
WHERE po.number = $1
  AND pol.part_id IS NOT NULL
  AND pol.vendor_part_number IS NOT NULL AND pol.vendor_part_number <> ''
  AND po.supplier_id IS NOT NULL
  AND NOT EXISTS (
    SELECT 1 FROM supplier_part sp
    WHERE sp.part_id = pol.part_id
      AND sp.supplier_id = po.supplier_id
      AND (sp.supplier_pn = pol.vendor_part_number
        OR (lower(regexp_replace(sp.supplier_pn, '[\s-]', '', 'g')) = lower(regexp_replace(pol.vendor_part_number, '[\s-]', '', 'g'))
            AND lower(regexp_replace(pol.vendor_part_number, '[\s-]', '', 'g')) <> ''))
  );

-- name: ListSuggestedPrices :many
-- Distinct priced catalog lines on a PO whose cost no active price of the PO's supplier covers at
-- the same unit cost and a pack size at or below the line qty.
SELECT DISTINCT pol.part_id::int AS part_id, COALESCE(pol.part_number_snapshot, '') AS part_number, pol.unit_cost, pol.qty
FROM po_line pol
JOIN purchase_order po ON pol.po_id = po.id
WHERE po.number = $1
  AND pol.part_id IS NOT NULL
  AND pol.unit_cost > 0
  AND po.supplier_id IS NOT NULL
  AND NOT EXISTS (
    SELECT 1 FROM price pr
    WHERE pr.part_id = pol.part_id
      AND pr.supplier_id = po.supplier_id
      AND pr.is_active = TRUE
      AND pr.price_ea = pol.unit_cost
      AND pr.pack_size <= pol.qty
  );

-- name: ListRFQGroupLines :many
-- One row per (quote, line) in an RFQ group, quotes in id order; a quote without lines once,
-- with a NULL po_line id.
SELECT po.number, COALESCE(po.supplier_name, '') AS supplier_name, po.supplier_id, COALESCE(po.status, '') AS status,
       COALESCE(po.total_cost, 0) AS total_cost,
       pol.id AS pol_id, COALESCE(pol.part_number_snapshot, '') AS part_number,
       COALESCE(pol.revision_snapshot, '') AS revision, COALESCE(pol.description, '') AS description,
       COALESCE(pol.qty, 0) AS qty, COALESCE(pol.unit_cost, 0) AS unit_cost, pol.lead_time_days,
       (p.id IS NOT NULL AND p.default_supplier_id IS NULL)::boolean AS needs_preferred
FROM purchase_order po
LEFT JOIN po_line pol ON pol.po_id = po.id
LEFT JOIN part p ON p.id = pol.part_id
WHERE po.rfq_group_id = sqlc.arg(group_id)::int
ORDER BY po.id, pol.line_number;

-- name: GetPOState :one
SELECT id, COALESCE(status, '') AS status, COALESCE(approval_status, '') AS approval_status
FROM purchase_order WHERE number = $1;

-- name: LockPOState :one
-- #261: GetPOState that also locks the PO row for the rest of the transaction.
SELECT id, COALESCE(status, '') AS status, COALESCE(approval_status, '') AS approval_status
FROM purchase_order WHERE number = $1 FOR UPDATE;

-- name: NextPONumber :one
-- Outside any transaction: sequences never roll back, so a failed PO never reuses its number.
SELECT nextval('po_number_seq')::text;

-- name: NextQuoteNumber :one
-- RFQ group group_id's anchor quote number (the PO whose id is group_id) and how many quotes the
-- group has; no row when no PO has that id. One read; in a transaction that holds LockRFQGroup it counts
-- the quotes that transaction added too.
SELECT a.number,
       (SELECT COUNT(*) FROM purchase_order q WHERE q.rfq_group_id = a.id)::int AS quote_count
FROM purchase_order a
WHERE a.id = sqlc.arg(group_id)::int;

-- name: CreatePO :one
-- is_active is derived from status (the open/in-progress statuses; status is authoritative).
INSERT INTO purchase_order (number, status, is_active, orderer, account_id,
  supplier_id, supplier_name, supplier_contact, supplier_email,
  supplier_address, supplier_city, supplier_state, supplier_zipcode,
  supplier_country, supplier_phone_number, supplier_fax_number,
  receiver_id, receiver_name, receiver_contact, receiver_email,
  receiver_address, receiver_city, receiver_state, receiver_zipcode,
  receiver_country, receiver_phone, receiver_fax,
  tax1, shipping_cost, misc_cost, notes, internal_notes,
  date_ordered, date_requested, date_closed, total_cost,
  supplier_contact_id, receiver_contact_id)
VALUES (sqlc.arg(number), sqlc.arg(status)::text,
  sqlc.arg(status)::text IN ('rfq', 'draft', 'open', 'sent', 'partially_received'),
  sqlc.arg(orderer)::text, sqlc.arg(account_id)::text,
  NULLIF(sqlc.arg(supplier_id)::int, 0), sqlc.arg(supplier_name)::text, sqlc.arg(supplier_contact)::text, sqlc.arg(supplier_email)::text,
  sqlc.arg(supplier_address)::text, sqlc.arg(supplier_city)::text, sqlc.arg(supplier_state)::text, sqlc.arg(supplier_zipcode)::text,
  sqlc.arg(supplier_country)::text, sqlc.arg(supplier_phone_number)::text, sqlc.arg(supplier_fax_number)::text,
  sqlc.narg(receiver_id)::int, sqlc.arg(receiver_name)::text, sqlc.arg(receiver_contact)::text, sqlc.arg(receiver_email)::text,
  sqlc.arg(receiver_address)::text, sqlc.arg(receiver_city)::text, sqlc.arg(receiver_state)::text, sqlc.arg(receiver_zipcode)::text,
  sqlc.arg(receiver_country)::text, sqlc.arg(receiver_phone)::text, sqlc.arg(receiver_fax)::text,
  sqlc.narg(tax1), sqlc.narg(shipping_cost), sqlc.narg(misc_cost), sqlc.arg(notes)::text, sqlc.arg(internal_notes)::text,
  sqlc.narg(date_ordered), sqlc.narg(date_requested), sqlc.narg(date_closed), 0,
  sqlc.narg(supplier_contact_id)::int, sqlc.narg(receiver_contact_id)::int)
RETURNING id;

-- name: UpdatePOHeader :exec
-- status/is_active change only through status transitions; approval is reset separately.
UPDATE purchase_order SET
  orderer = sqlc.arg(orderer)::text, account_id = sqlc.arg(account_id)::text,
  supplier_id = NULLIF(sqlc.arg(supplier_id)::int, 0), supplier_name = sqlc.arg(supplier_name)::text,
  supplier_contact = sqlc.arg(supplier_contact)::text, supplier_email = sqlc.arg(supplier_email)::text,
  supplier_address = sqlc.arg(supplier_address)::text, supplier_city = sqlc.arg(supplier_city)::text,
  supplier_state = sqlc.arg(supplier_state)::text, supplier_zipcode = sqlc.arg(supplier_zipcode)::text,
  supplier_country = sqlc.arg(supplier_country)::text, supplier_phone_number = sqlc.arg(supplier_phone_number)::text,
  supplier_fax_number = sqlc.arg(supplier_fax_number)::text,
  receiver_id = sqlc.narg(receiver_id)::int, receiver_name = sqlc.arg(receiver_name)::text,
  receiver_contact = sqlc.arg(receiver_contact)::text, receiver_email = sqlc.arg(receiver_email)::text,
  receiver_address = sqlc.arg(receiver_address)::text, receiver_city = sqlc.arg(receiver_city)::text,
  receiver_state = sqlc.arg(receiver_state)::text, receiver_zipcode = sqlc.arg(receiver_zipcode)::text,
  receiver_country = sqlc.arg(receiver_country)::text, receiver_phone = sqlc.arg(receiver_phone)::text,
  receiver_fax = sqlc.arg(receiver_fax)::text,
  tax1 = sqlc.narg(tax1), shipping_cost = sqlc.narg(shipping_cost), misc_cost = sqlc.narg(misc_cost),
  notes = sqlc.arg(notes)::text, internal_notes = sqlc.arg(internal_notes)::text,
  date_ordered = sqlc.narg(date_ordered), date_requested = sqlc.narg(date_requested),
  date_closed = sqlc.narg(date_closed), date_printed = sqlc.narg(date_printed),
  date_modified = CURRENT_TIMESTAMP, total_cost = sqlc.arg(total_cost)::numeric,
  supplier_contact_id = sqlc.narg(supplier_contact_id)::int, receiver_contact_id = sqlc.narg(receiver_contact_id)::int
WHERE number = sqlc.arg(number);

-- name: SetPOTotal :exec
UPDATE purchase_order SET total_cost = sqlc.arg(total_cost)::numeric WHERE id = sqlc.arg(id);

-- name: SetRFQGroup :exec
UPDATE purchase_order SET rfq_group_id = sqlc.arg(group_id)::int WHERE id = sqlc.arg(id);

-- name: MarkPOPrinted :execrows
-- printed_on is a YYYY-MM-DD date string. Only RFQs and approved POs are stamped
-- (mirrors poApprovalAllowsSend in arx_go/pos.go); 0 rows affected = not printable.
UPDATE purchase_order SET date_printed = sqlc.arg(printed_on)::text::date
WHERE number = sqlc.arg(number) AND (status = 'rfq' OR approval_status = 'approved');

-- name: CreatePOStatusEvent :exec
-- from_status and note are NULL when the caller has none (a creation event, a plain transition).
INSERT INTO purchase_order_history (po_id, event_type, from_status, to_status, note, changed_by)
VALUES (sqlc.arg(po_id), 'status', sqlc.narg(from_status)::text, sqlc.arg(to_status)::text, sqlc.narg(note)::text, sqlc.arg(changed_by));

-- name: InsertPOLines :exec
-- A line without a revision gets its part's current one, so a save always captures the snapshot;
-- '' without a part. UpdatePOLines does the same.
INSERT INTO po_line (po_id, line_number, part_number_snapshot, revision_snapshot, description, qty, unit_cost, vendor_part_number, part_id)
SELECT sqlc.arg(po_id)::int, u.line_number, u.part_number, COALESCE(NULLIF(u.revision, ''), p.revision, ''),
       u.description, u.qty, u.unit_cost, u.vendor_part_number, u.part_id
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb)
  AS u(ord int, line_number int, part_number text, revision text, description text, qty numeric, unit_cost numeric,
       vendor_part_number text, part_id int)
LEFT JOIN part p ON p.id = u.part_id
ORDER BY u.ord;

-- name: LinkRFQParts :exec
-- Links the PO's supplier to each part on its lines that has no link to it yet, with the line's
-- vendor part number if it has one.
INSERT INTO supplier_part (part_id, supplier_id, supplier_pn)
SELECT DISTINCT ON (pol.part_id) pol.part_id, po.supplier_id, NULLIF(pol.vendor_part_number, '')
FROM po_line pol
JOIN purchase_order po ON po.id = pol.po_id
WHERE pol.po_id = sqlc.arg(po_id) AND pol.part_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM supplier_part sp WHERE sp.part_id = pol.part_id AND sp.supplier_id = po.supplier_id)
ORDER BY pol.part_id, NULLIF(pol.vendor_part_number, '') IS NULL, pol.line_number;

-- name: SetPreferredFromPO :exec
-- Makes PO po_id's supplier the preferred one of every part on its lines that has none (#667). The
-- parts are locked ascending by id, like LockParts, so it can't deadlock with a stock write.
WITH locked AS (
    SELECT p.id FROM part p
    WHERE p.default_supplier_id IS NULL
      AND p.id IN (SELECT pol.part_id FROM po_line pol WHERE pol.po_id = sqlc.arg(po_id)::int)
    ORDER BY p.id FOR NO KEY UPDATE
)
UPDATE part SET default_supplier_id = (SELECT po.supplier_id FROM purchase_order po WHERE po.id = sqlc.arg(po_id)::int)
WHERE part.id IN (SELECT locked.id FROM locked);

-- name: UpdatePOLines :exec
UPDATE po_line l SET line_number = u.line_number, part_number_snapshot = u.part_number,
  revision_snapshot = COALESCE(NULLIF(u.revision, ''), p.revision, ''), description = u.description,
  qty = u.qty, unit_cost = u.unit_cost, vendor_part_number = u.vendor_part_number, part_id = u.part_id
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb)
  AS u(id int, line_number int, part_number text, revision text, description text, qty numeric, unit_cost numeric,
       vendor_part_number text, part_id int)
LEFT JOIN part p ON p.id = u.part_id
WHERE l.id = u.id AND l.po_id = sqlc.arg(po_id);

-- name: DeletePOLines :exec
-- ids is a JSON array of numbers.
DELETE FROM po_line WHERE po_id = sqlc.arg(po_id)
  AND id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids)::text::jsonb)::int);

-- name: SumPOLines :one
SELECT COALESCE(SUM(qty * unit_cost), 0)::numeric FROM po_line WHERE po_id = $1;

-- name: SetPOStatus :exec
-- Also mirrors date_closed: set to today (the caller's local day, #265) when closing (if unset), cleared when reopening from closed.
-- is_active is derived from the new status (the open/in-progress statuses; status is authoritative).
UPDATE purchase_order SET status = sqlc.arg(to_status)::text,
  is_active = sqlc.arg(to_status)::text IN ('rfq', 'draft', 'open', 'sent', 'partially_received'),
  date_modified = CURRENT_TIMESTAMP,
  date_closed = CASE WHEN sqlc.arg(to_status)::text = 'closed' THEN COALESCE(date_closed, sqlc.arg(today)::date)
                     WHEN sqlc.arg(from_status)::text = 'closed' THEN NULL
                     ELSE date_closed END
WHERE id = sqlc.arg(id);

-- name: SetPOApproval :exec
UPDATE purchase_order SET approval_status = sqlc.arg(approval_status)::text WHERE id = sqlc.arg(id);

-- name: CreatePOApprovalEvent :exec
INSERT INTO purchase_order_history (po_id, event_type, action, note, changed_by)
VALUES (sqlc.arg(po_id), 'approval', sqlc.arg(action)::text, sqlc.narg(note)::text, sqlc.arg(changed_by));

-- name: ReceivePOLines :exec
UPDATE po_line l SET received_qty = l.received_qty + u.qty, date_received = sqlc.arg(date_received)
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb) AS u(id int, qty numeric)
WHERE l.id = u.id;

-- name: ListPOLineQtys :many
SELECT COALESCE(qty, 0) AS qty, COALESCE(received_qty, 0) AS received_qty FROM po_line WHERE po_id = $1;

-- name: ListOpenRFQLineIDs :many
-- Every line of every quote in RFQ group group_id that is still in 'rfq' (#262).
SELECT pol.id FROM po_line pol JOIN purchase_order po ON pol.po_id = po.id
WHERE po.rfq_group_id = sqlc.arg(group_id)::int AND po.status = 'rfq';

-- name: ListOpenRFQLines :many
-- One row per (quote, line) of every quote still in 'rfq' (#686), newest group first, quotes in id
-- order; a quote without lines once, with a NULL pol_id. A NULL group_id means every group.
SELECT po.id AS po_id, po.number, po.rfq_group_id::int AS group_id, po.supplier_id,
       COALESCE(po.supplier_name, '') AS supplier_name,
       pol.id AS pol_id, COALESCE(pol.line_number, 0)::int AS line_number, pol.part_id,
       COALESCE(pol.part_number_snapshot, '') AS part_number, COALESCE(pol.revision_snapshot, '') AS revision,
       COALESCE(pol.description, '') AS description,
       COALESCE(pol.qty, 0)::numeric AS qty, COALESCE(pol.unit_cost, 0)::numeric AS unit_cost
FROM purchase_order po
LEFT JOIN po_line pol ON pol.po_id = po.id
WHERE po.status = 'rfq' AND po.rfq_group_id IS NOT NULL
  AND (sqlc.narg(group_id)::int IS NULL OR po.rfq_group_id = sqlc.narg(group_id)::int)
ORDER BY po.rfq_group_id DESC, po.id, pol.line_number, pol.id;

-- name: AddPOLineQtys :exec
-- Raises each line's qty (#686); a line typed without a part is linked to part_id.
UPDATE po_line l SET qty = l.qty + u.qty, part_id = COALESCE(l.part_id, u.part_id)
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb) AS u(id int, qty numeric, part_id int)
WHERE l.id = u.id;

-- name: CountRFQGroupQuotes :one
-- #262: how many quotes the group has, and how many are still in 'rfq'.
SELECT COUNT(*)::int AS total, (COUNT(*) FILTER (WHERE status = 'rfq'))::int AS open
FROM purchase_order WHERE rfq_group_id = sqlc.arg(group_id)::int;

-- name: SetRFQLineQuote :exec
UPDATE po_line SET unit_cost = sqlc.arg(unit_cost)::numeric, lead_time_days = sqlc.narg(lead_time_days)::int
WHERE po_line.id = sqlc.arg(id) AND po_line.po_id IN (SELECT po.id FROM purchase_order po WHERE po.status = 'rfq');

-- name: RecomputeRFQTotals :exec
-- Each still-'rfq' quote's total: its line sum plus its own tax/shipping/misc.
UPDATE purchase_order
SET total_cost = COALESCE((SELECT SUM(pol.qty * pol.unit_cost) FROM po_line pol WHERE pol.po_id = purchase_order.id), 0)
    + COALESCE(tax1, 0) + COALESCE(shipping_cost, 0) + COALESCE(misc_cost, 0),
    date_modified = CURRENT_TIMESTAMP
WHERE rfq_group_id = sqlc.arg(group_id)::int AND status = 'rfq';

-- name: GetRFQQuote :one
SELECT id, COALESCE(status, '') AS status, rfq_group_id, supplier_id FROM purchase_order WHERE number = $1;

-- name: LockRFQGroup :many
-- #191: locks the group's quotes in id order, so two converts of one group queue instead of deadlocking.
SELECT id FROM purchase_order WHERE rfq_group_id = sqlc.arg(group_id)::int ORDER BY id FOR UPDATE;

-- name: AwardRFQQuote :execrows
-- #191: only a still-'rfq' quote can be awarded; closes it out and locks it for the rest of the tx.
UPDATE purchase_order SET status = 'closed', is_active = FALSE, date_modified = CURRENT_TIMESTAMP
WHERE id = $1 AND status = 'rfq';

-- name: DeclineRFQQuote :execrows
-- #191: only a still-'rfq' quote is declined; one changed meanwhile is left alone.
UPDATE purchase_order SET status = 'cancelled', is_active = FALSE, date_modified = CURRENT_TIMESTAMP
WHERE id = $1 AND status = 'rfq';

-- name: ListOpenRFQSiblings :many
-- The other quotes of group group_id still in 'rfq'.
SELECT id FROM purchase_order
WHERE rfq_group_id = sqlc.arg(group_id)::int AND status = 'rfq' AND id <> sqlc.arg(id)::int;

-- name: CopyPOForConversion :one
-- Duplicates PO source_id's header as a draft at number, outside any RFQ group, ordered today.
INSERT INTO purchase_order (number, status, is_active, approval_status, rfq_group_id,
  orderer, account_id,
  supplier_id, supplier_name, supplier_contact, supplier_email,
  supplier_address, supplier_city, supplier_state, supplier_zipcode,
  supplier_country, supplier_phone_number, supplier_fax_number,
  receiver_id, receiver_name, receiver_contact, receiver_email,
  receiver_address, receiver_city, receiver_state, receiver_zipcode,
  receiver_country, receiver_phone, receiver_fax,
  tax1, shipping_cost, misc_cost, total_cost, notes, internal_notes,
  date_ordered, date_requested, date_closed, date_printed, date_modified,
  supplier_contact_id, receiver_contact_id)
SELECT sqlc.arg(number)::text, 'draft', TRUE, 'not_submitted', NULL,
  orderer, account_id,
  supplier_id, supplier_name, supplier_contact, supplier_email,
  supplier_address, supplier_city, supplier_state, supplier_zipcode,
  supplier_country, supplier_phone_number, supplier_fax_number,
  receiver_id, receiver_name, receiver_contact, receiver_email,
  receiver_address, receiver_city, receiver_state, receiver_zipcode,
  receiver_country, receiver_phone, receiver_fax,
  tax1, shipping_cost, misc_cost, total_cost, notes, internal_notes,
  sqlc.arg(today)::date, date_requested, NULL, NULL, CURRENT_TIMESTAMP,
  supplier_contact_id, receiver_contact_id
FROM purchase_order WHERE id = sqlc.arg(source_id)::int
RETURNING id;

-- name: CopyPOLines :exec
-- Copies PO source_id's lines onto PO po_id (received quantities start at their defaults).
INSERT INTO po_line (po_id, line_number, part_number_snapshot, revision_snapshot,
  description, qty, unit_cost, vendor_part_number, part_id, lead_time_days)
SELECT sqlc.arg(po_id)::int, line_number, part_number_snapshot, revision_snapshot,
  description, qty, unit_cost, vendor_part_number, part_id, lead_time_days
FROM po_line WHERE po_id = sqlc.arg(source_id)::int;
