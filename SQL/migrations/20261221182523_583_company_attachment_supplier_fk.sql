-- Foreign key on company_attachment.supplier_id (#583). It was the one reference to company with
-- no constraint, so a company deleted by hand, or an attachment posted to a missing supplier,
-- left orphan rows.
--
-- Stops and lists the attachment ids when orphan rows exist: fix or delete those rows, then run
-- it again.
--
-- Not breaking (no schema_version bump): no binary depends on the constraint.
--
-- Idempotent. Applied by the migrate runner (arx_go/cmd/migrate, #91), one transaction per file.

-- +goose Up
-- +goose StatementBegin

DO $$
DECLARE bad text;
BEGIN
  SELECT string_agg(a.supplier_attachment_id::text, ', ' ORDER BY a.supplier_attachment_id) INTO bad
  FROM company_attachment a
  LEFT JOIN company c ON c.id = a.supplier_id
  WHERE c.id IS NULL;
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'orphaned company_attachment.supplier_id rows (ids: %); fix them before adding the FK', bad;
  END IF;

  IF NOT EXISTS (SELECT 1 FROM pg_constraint
                 WHERE conname = 'fk_company_attachment_company' AND conrelid = 'company_attachment'::regclass) THEN
    ALTER TABLE company_attachment ADD CONSTRAINT FK_company_attachment_company
      FOREIGN KEY (supplier_id) REFERENCES company (id);
  END IF;
END $$;

CREATE INDEX IF NOT EXISTS IX_company_attachment_supplier_id ON company_attachment (supplier_id);  -- FK_company_attachment_company

-- +goose StatementEnd
