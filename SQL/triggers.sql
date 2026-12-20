-- The form_row audit history (issue #670).
--   form_row_history       — snapshot of form_row rows on UPDATE
-- (The trigger-maintained counts on company and part were dropped in #526.)
--
-- Human-run reference DDL, like the rest of SQL. Run last, after all
-- table DDL exists. Re-runnable: CREATE OR REPLACE FUNCTION + DROP TRIGGER IF
-- EXISTS. The seed script assumes these already exist and lets them fire on its
-- INSERTs (bare table names in the Postgres ArxDev database).

-- form_row → form_row_history
-- Snapshot pre-update values into form_row_history on every UPDATE, using
-- the OLD TABLE transition table (set-based; handles bulk updates correctly).
-- changed_by comes from the session GUC arx.username set by the app
-- (setAuditUser); it is empty when unset.
CREATE OR REPLACE FUNCTION trg_form_row_history() RETURNS trigger AS $$
BEGIN
    INSERT INTO form_row_history
      (form_row_id, changed_at, changed_by,
       type, parameter, specification, spec_units,
       spec_min, spec_max, spec_nom, default_result,
       hide_formula, pf_type,
       instrument_types, format, comment, category, sheet_name, archived)
    SELECT
      id, CURRENT_TIMESTAMP,
      COALESCE(current_setting('arx.username', true), ''),
      type, parameter, specification, spec_units,
      spec_min, spec_max, spec_nom, default_result,
      hide_formula, pf_type,
      instrument_types, format, comment, category, sheet_name, archived
    FROM oldtab;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_form_row_history ON form_row;
CREATE TRIGGER trg_form_row_history
    AFTER UPDATE ON form_row
    REFERENCING OLD TABLE AS oldtab
    FOR EACH STATEMENT EXECUTE FUNCTION trg_form_row_history();
