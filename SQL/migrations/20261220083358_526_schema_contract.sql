-- Schema contract (#526, the contract half of R10 in #505).
--
--   1. Drops the trigger-maintained counts company.supplier_part_count/po_count and
--      part.attachment_count/po_line_count, with their 4 trigger functions and 12 triggers. The
--      app reads live COUNT(*)/NOT EXISTS over FK-indexed child tables instead (#520). Refuses to
--      run while an admin-authored named query mentions one of those names: rewrite it first.
--   2. Makes the DEFAULT '' text columns that were still nullable NOT NULL, backfilling NULL to
--      '' first: part.revision/description/detail/requested_by/notes/user_field_1-10 and
--      purchase_order.internal_notes.
--   3. Re-runs #520's purchase_order.is_active backfill from status: v13 exes from before #538
--      (or hand edits) can have written drift since #520 ran. With the version gate below, this is
--      the last point where such drift can appear, so the Utilities drift check is dropped here.
--
-- Breaking: bumps app_config.schema_version 13 -> 14 (older exes read the dropped columns and are
-- refused by the version gate). Run it when nobody is using the app: ALTER TABLE takes an ACCESS
-- EXCLUSIVE lock on company and part and purchase_order until it commits.
--
-- Idempotent. Applied by the migrate runner (arx_go/cmd/migrate, #91), one transaction per file.

-- +goose Up
-- +goose StatementBegin

DO $$
DECLARE bad text;
BEGIN
  SELECT string_agg(id::text, ', ' ORDER BY id) INTO bad FROM named_queries
  WHERE sql ~* '\m(supplier_part_count|po_count|attachment_count|po_line_count)\M';
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'named_queries rows (ids: %) reference a dropped count column; rewrite them as COUNT(*) subqueries first', bad;
  END IF;
END $$;

DROP TRIGGER IF EXISTS trg_supplier_part_company_count_ins ON supplier_part;
DROP TRIGGER IF EXISTS trg_supplier_part_company_count_upd ON supplier_part;
DROP TRIGGER IF EXISTS trg_supplier_part_company_count_del ON supplier_part;
DROP TRIGGER IF EXISTS trg_PO_company_count_ins ON purchase_order;
DROP TRIGGER IF EXISTS trg_PO_company_count_upd ON purchase_order;
DROP TRIGGER IF EXISTS trg_PO_company_count_del ON purchase_order;
DROP TRIGGER IF EXISTS trg_FIL_part_count_ins ON part_attachment;
DROP TRIGGER IF EXISTS trg_FIL_part_count_upd ON part_attachment;
DROP TRIGGER IF EXISTS trg_FIL_part_count_del ON part_attachment;
DROP TRIGGER IF EXISTS trg_POL_part_count_ins ON po_line;
DROP TRIGGER IF EXISTS trg_POL_part_count_upd ON po_line;
DROP TRIGGER IF EXISTS trg_POL_part_count_del ON po_line;

DROP FUNCTION IF EXISTS trg_supplier_part_company_count();
DROP FUNCTION IF EXISTS trg_PO_company_count();
DROP FUNCTION IF EXISTS trg_FIL_part_count();
DROP FUNCTION IF EXISTS trg_POL_part_count();

ALTER TABLE company DROP COLUMN IF EXISTS supplier_part_count, DROP COLUMN IF EXISTS po_count;
ALTER TABLE part DROP COLUMN IF EXISTS attachment_count, DROP COLUMN IF EXISTS po_line_count;

UPDATE part SET
  revision = COALESCE(revision, ''), description = COALESCE(description, ''),
  detail = COALESCE(detail, ''), requested_by = COALESCE(requested_by, ''), notes = COALESCE(notes, ''),
  user_field_1 = COALESCE(user_field_1, ''), user_field_2 = COALESCE(user_field_2, ''),
  user_field_3 = COALESCE(user_field_3, ''), user_field_4 = COALESCE(user_field_4, ''),
  user_field_5 = COALESCE(user_field_5, ''), user_field_6 = COALESCE(user_field_6, ''),
  user_field_7 = COALESCE(user_field_7, ''), user_field_8 = COALESCE(user_field_8, ''),
  user_field_9 = COALESCE(user_field_9, ''), user_field_10 = COALESCE(user_field_10, '')
WHERE revision IS NULL OR description IS NULL OR detail IS NULL OR requested_by IS NULL OR notes IS NULL
   OR user_field_1 IS NULL OR user_field_2 IS NULL OR user_field_3 IS NULL OR user_field_4 IS NULL
   OR user_field_5 IS NULL OR user_field_6 IS NULL OR user_field_7 IS NULL OR user_field_8 IS NULL
   OR user_field_9 IS NULL OR user_field_10 IS NULL;

ALTER TABLE part
  ALTER COLUMN revision SET NOT NULL, ALTER COLUMN description SET NOT NULL,
  ALTER COLUMN detail SET NOT NULL, ALTER COLUMN requested_by SET NOT NULL, ALTER COLUMN notes SET NOT NULL,
  ALTER COLUMN user_field_1 SET NOT NULL, ALTER COLUMN user_field_2 SET NOT NULL,
  ALTER COLUMN user_field_3 SET NOT NULL, ALTER COLUMN user_field_4 SET NOT NULL,
  ALTER COLUMN user_field_5 SET NOT NULL, ALTER COLUMN user_field_6 SET NOT NULL,
  ALTER COLUMN user_field_7 SET NOT NULL, ALTER COLUMN user_field_8 SET NOT NULL,
  ALTER COLUMN user_field_9 SET NOT NULL, ALTER COLUMN user_field_10 SET NOT NULL;

UPDATE purchase_order SET internal_notes = '' WHERE internal_notes IS NULL;
ALTER TABLE purchase_order ALTER COLUMN internal_notes SET NOT NULL;

UPDATE purchase_order
SET is_active = (COALESCE(status, '') IN ('rfq', 'draft', 'open', 'sent', 'partially_received'))
WHERE is_active IS DISTINCT FROM (COALESCE(status, '') IN ('rfq', 'draft', 'open', 'sent', 'partially_received'));

UPDATE app_config SET setting_value = '14', updated_at = now() WHERE setting_key = 'schema_version' AND setting_value = '13';

-- +goose StatementEnd
