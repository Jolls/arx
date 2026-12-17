-- S#1 phase A and the purchase_order.is_active backfill (#520). Additive; nothing is dropped.
--
-- 1. An index on every foreign key column that lacked one whose leading column matched it
--    (39 FKs). Partial indexes do not count: they cannot serve the FK checks on the other
--    rows. These back the correlated COUNT(*)/NOT EXISTS reads that replace the trigger-
--    maintained company.supplier_part_count/po_count and part.attachment_count/po_line_count
--    (the reads no longer use those columns; the columns, 4 functions and 12 triggers stay
--    until #526 because deployed exes still rely on them), and make a delete on a parent
--    table check its children by index instead of a sequential scan.
--    Plain CREATE INDEX: the runner wraps each file in one transaction, which rules out
--    CONCURRENTLY. Each build holds a SHARE lock on its table (blocks writes, not reads)
--    for the length of a scan of that table, which is milliseconds at shop scale.
--
-- 2. Backfill purchase_order.is_active from status, using the open-status list that
--    CreatePO/SetPOStatus derive it from (internal/purchasing/purchasing.sql; kept in step by
--    TestPOActiveStatusListsAgree). #538 only fixed new writes; this fixes rows written
--    earlier by older exes or by hand. The Utilities drift check (ListPOActiveDrift) stays
--    until #526, whose schema_version bump guarantees this backfill ran first.
--    NULL status reads as '' (not open), matching that check.
--
-- Idempotent. Applied by the migrate runner (arx_go/cmd/migrate, #91), one transaction per file.

-- +goose Up
-- +goose StatementBegin

CREATE INDEX IF NOT EXISTS IX_contact_company_id ON contact (company_id);  -- FK_contact_company
CREATE INDEX IF NOT EXISTS IX_company_default_contact ON company (default_contact);  -- FK_company_default_contact
CREATE INDEX IF NOT EXISTS IX_company_primary_attachment_id ON company (primary_attachment_id);  -- FK_company_primary_attachment
CREATE INDEX IF NOT EXISTS IX_part_category ON part (category);  -- FK_part_category
CREATE INDEX IF NOT EXISTS IX_part_default_supplier_id ON part (default_supplier_id);  -- FK_part_default_supplier
CREATE INDEX IF NOT EXISTS IX_part_uom_id ON part (uom_id);  -- FK_part_number_uom
CREATE INDEX IF NOT EXISTS IX_part_price_id ON part (price_id);  -- FK_part_price
CREATE INDEX IF NOT EXISTS IX_part_primary_attachment_id ON part (primary_attachment_id);  -- FK_part_primary_attachment
CREATE INDEX IF NOT EXISTS IX_mfg_part_mfg_id ON mfg_part (mfg_id);  -- FK_mfg_part_mfg
CREATE INDEX IF NOT EXISTS IX_mfg_part_part_id ON mfg_part (part_id);  -- FK_mfg_part_pn
CREATE INDEX IF NOT EXISTS IX_supplier_part_supplier_id ON supplier_part (supplier_id);  -- FK_supplier_part_company
CREATE INDEX IF NOT EXISTS IX_supplier_part_mfg_part_id ON supplier_part (mfg_part_id);  -- FK_supplier_part_mfg_part
CREATE INDEX IF NOT EXISTS IX_supplier_part_part_id ON supplier_part (part_id);  -- FK_supplier_part_pn
CREATE INDEX IF NOT EXISTS IX_supplier_part_uom_id ON supplier_part (uom_id);  -- FK_supplier_part_uom
CREATE INDEX IF NOT EXISTS IX_price_supplier_id ON price (supplier_id);  -- FK_price_company
CREATE INDEX IF NOT EXISTS IX_price_part_id ON price (part_id);  -- FK_price_PN
CREATE INDEX IF NOT EXISTS IX_bom_component_part_id ON bom (component_part_id);  -- FK_bom_PN_component
CREATE INDEX IF NOT EXISTS IX_bom_parent_part_id ON bom (parent_part_id);  -- FK_bom_PN_parent
CREATE INDEX IF NOT EXISTS IX_part_attachment_mfg_part_id ON part_attachment (mfg_part_id);  -- part_attachment_mfg_part_id_fkey
CREATE INDEX IF NOT EXISTS IX_part_attachment_part_id ON part_attachment (part_id);  -- part_attachment_part_id_fkey
CREATE INDEX IF NOT EXISTS IX_part_attachment_supplier_part_id ON part_attachment (supplier_part_id);  -- part_attachment_supplier_part_id_fkey
CREATE INDEX IF NOT EXISTS IX_purchase_order_supplier_id ON purchase_order (supplier_id);  -- FK_purchase_order_company
CREATE INDEX IF NOT EXISTS IX_purchase_order_receiver_id ON purchase_order (receiver_id);  -- FK_purchase_order_receiver
CREATE INDEX IF NOT EXISTS IX_purchase_order_receiver_contact_id ON purchase_order (receiver_contact_id);  -- FK_purchase_order_receiver_contact
CREATE INDEX IF NOT EXISTS IX_purchase_order_supplier_contact_id ON purchase_order (supplier_contact_id);  -- FK_purchase_order_supplier_contact
CREATE INDEX IF NOT EXISTS IX_po_line_part_id ON po_line (part_id);  -- FK_po_line_part
CREATE INDEX IF NOT EXISTS IX_po_line_po_id ON po_line (po_id);  -- FK_po_line_po
CREATE INDEX IF NOT EXISTS IX_inventory_transaction_build_id ON inventory_transaction (build_id);  -- FK_inv_txn_build
CREATE INDEX IF NOT EXISTS IX_inventory_transaction_lot_id ON inventory_transaction (lot_id);  -- FK_inv_txn_lot
CREATE INDEX IF NOT EXISTS IX_inventory_transaction_po_line_id ON inventory_transaction (po_line_id);  -- FK_inv_txn_po_line
CREATE INDEX IF NOT EXISTS IX_build_output_lot_id ON build (output_lot_id);  -- fk_build_output_lot
CREATE INDEX IF NOT EXISTS IX_lot_po_line_id ON lot (po_line_id);  -- FK_lot_po_line
CREATE INDEX IF NOT EXISTS IX_unit_build_id ON unit (build_id);  -- FK_unit_build
CREATE INDEX IF NOT EXISTS IX_unit_lot_id ON unit (lot_id);  -- FK_unit_lot
CREATE INDEX IF NOT EXISTS IX_form_part_number_id ON form (part_number_id);  -- FK_form_part
CREATE INDEX IF NOT EXISTS IX_form_record_part_id ON form_record (part_id);  -- FK_form_record_part
CREATE INDEX IF NOT EXISTS IX_form_events_form_id ON form_events (form_id);  -- form_events_form_id_fkey
CREATE INDEX IF NOT EXISTS IX_record_events_form_record_id ON record_events (form_record_id);  -- record_events_form_record_id_fkey
CREATE INDEX IF NOT EXISTS IX_record_event_results_event_id ON record_event_results (event_id);  -- record_event_results_event_id_fkey

UPDATE purchase_order
SET is_active = (COALESCE(status, '') IN ('rfq', 'draft', 'open', 'sent', 'partially_received'))
WHERE is_active IS DISTINCT FROM (COALESCE(status, '') IN ('rfq', 'draft', 'open', 'sent', 'partially_received'));

-- +goose StatementEnd
