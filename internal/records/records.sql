-- Test-record domain (#190, #248, #249; grows with #223). sqlc generates internal/dbq/records.sql.go
-- from this file; the service is records.go.

-- name: GetRecordHeader :one
-- A record's serial, lock state and its form's part number (the paste-image guard reads this).
SELECT COALESCE(r.serial_number, '') AS serial_number, r.is_locked, pn.part_number
FROM form_record r
JOIN form f ON r.form_id = f.id
JOIN part pn ON f.part_number_id = pn.id
WHERE r.id = sqlc.arg(id);

-- ── Forms ────────────────────────────────────────────────────────────────────

-- name: ListActiveForms :many
-- The records index: every active form whose part is an active FORM-category part.
SELECT f.id, f.part_number_id, f.is_locked, f.revision, pn.part_number,
       pn.description
FROM form f
JOIN part pn ON f.part_number_id = pn.id
WHERE pn.category = 'FORM' AND pn.is_active = TRUE AND f.is_active = TRUE
ORDER BY pn.part_number ASC;

-- name: GetFormHeader :one
-- A form with its part's number/description; every page that shows a form header reads this.
SELECT f.id, f.part_number_id, f.is_locked, COALESCE(f.test_order, '') AS test_order, f.revision,
       pn.part_number, pn.description,
       COALESCE(f.record_types, '') AS record_types, COALESCE(f.instrument_types, '') AS instrument_types,
       f.serial_prefix, f.serial_pad, f.recurrence_days
FROM form f
JOIN part pn ON f.part_number_id = pn.id
WHERE f.id = sqlc.arg(id);

-- name: ListFormSteps :many
-- Every form_row of a form with all rendering fields (definition view, edit page, live fallback
-- for un-materialized record rows). Order comes from form.test_order, not from this query.
SELECT id, form_id, COALESCE(parameter, '') AS parameter, COALESCE(specification, '') AS specification,
       COALESCE(default_result, '') AS default_result, COALESCE(hide_formula, '') AS hide_formula,
       COALESCE(type, 0)::int AS type, COALESCE(spec_min, '') AS spec_min, COALESCE(spec_max, '') AS spec_max,
       COALESCE(pf_type, '') AS pf_type, archived, archive_id, revision,
       COALESCE(category, '') AS category, COALESCE(sheet_name, '') AS sheet_name,
       COALESCE(spec_units, '') AS spec_units, COALESCE(spec_nom, '') AS spec_nom,
       COALESCE(instrument_types, '') AS instrument_types, COALESCE(format, '') AS format,
       COALESCE(comment, '') AS comment, created_at, updated_at
FROM form_row
WHERE form_id = sqlc.arg(form_id);

-- name: ListFormTimeline :many
-- The definition page's timeline and audit-log sources, oldest first (#481, #487): each step history
-- entry (event_id 0, event_type '') and each lock/unlock from form_events (is_lock = it is a release,
-- form_row_id 0). Edit rows sort before events at the same instant; events keep id order.
SELECT changed_at AS at, form_row_id, ''::text AS username, FALSE AS is_lock,
       0::int AS event_id, ''::text AS event_type, ''::text AS comments
FROM form_row_history
WHERE form_row_id IN (SELECT fr.id FROM form_row fr WHERE fr.form_id = sqlc.arg(form_id))
UNION ALL
SELECT fe.event_date, 0, COALESCE(fe.username, ''), fe.event_type = 'locked',
       fe.id, fe.event_type, COALESCE(fe.comments, '')
FROM form_events fe
WHERE fe.form_id = sqlc.arg(form_id) AND fe.event_type IN ('locked', 'unlocked')
ORDER BY at, event_id;

-- name: ListFormStepsAt :many
-- A form's steps as they stood at day_end — the end of one day (#478) or a release instant (#481): each
-- step shows the pre-change values of its first history row at/after day_end (the last earlier save
-- wins), else its current ones. changed = the step has history in [day_start, day_end). archived follows
-- the same rule, with an unrecorded (NULL) history value falling back to the current one (#484). existed
-- = created before day_end, or created_at unknown, or history before day_end (a load-time created_at).
SELECT t.id,
       (CASE WHEN h.form_row_id IS NOT NULL THEN COALESCE(h.type, 0)            ELSE COALESCE(t.type, 0)            END)::int  AS type,
       (CASE WHEN h.form_row_id IS NOT NULL THEN COALESCE(h.parameter, '')      ELSE COALESCE(t.parameter, '')      END)::text AS parameter,
       (CASE WHEN h.form_row_id IS NOT NULL THEN COALESCE(h.spec_nom, '')       ELSE COALESCE(t.spec_nom, '')       END)::text AS spec_nom,
       (CASE WHEN h.form_row_id IS NOT NULL THEN COALESCE(h.spec_min, '')       ELSE COALESCE(t.spec_min, '')       END)::text AS spec_min,
       (CASE WHEN h.form_row_id IS NOT NULL THEN COALESCE(h.spec_max, '')       ELSE COALESCE(t.spec_max, '')       END)::text AS spec_max,
       (CASE WHEN h.form_row_id IS NOT NULL THEN COALESCE(h.spec_units, '')     ELSE COALESCE(t.spec_units, '')     END)::text AS spec_units,
       (CASE WHEN h.form_row_id IS NOT NULL THEN COALESCE(h.pf_type, '')        ELSE COALESCE(t.pf_type, '')        END)::text AS pf_type,
       (CASE WHEN h.form_row_id IS NOT NULL THEN COALESCE(h.default_result, '') ELSE COALESCE(t.default_result, '') END)::text AS default_result,
       (CASE WHEN h.form_row_id IS NOT NULL THEN COALESCE(h.hide_formula, '')   ELSE COALESCE(t.hide_formula, '')   END)::text AS hide_formula,
       EXISTS (SELECT 1 FROM form_row_history c
               WHERE c.form_row_id = t.id
                 AND c.changed_at >= sqlc.arg(day_start)::timestamptz
                 AND c.changed_at < sqlc.arg(day_end)::timestamptz)::bool AS changed,
       COALESCE(h.archived, t.archived)::bool AS archived,
       (t.created_at IS NULL
        OR t.created_at < sqlc.arg(day_end)::timestamptz
        OR EXISTS (SELECT 1 FROM form_row_history e
                   WHERE e.form_row_id = t.id AND e.changed_at < sqlc.arg(day_end)::timestamptz))::bool AS existed
FROM form_row t
LEFT JOIN LATERAL (
    SELECT form_row_id, type, parameter, spec_nom, spec_min, spec_max,
           spec_units, pf_type, default_result, hide_formula, archived
    FROM form_row_history
    WHERE form_row_id = t.id AND changed_at >= sqlc.arg(day_end)::timestamptz
    ORDER BY changed_at, id
    LIMIT 1
) h ON TRUE
WHERE t.form_id = sqlc.arg(form_id);

-- name: ListFormPartOptions :many
-- FORM-category parts that don't already have an active form (new / duplicate form PN picker).
SELECT id, part_number, description
FROM part
WHERE category = 'FORM' AND is_active = TRUE
  AND NOT EXISTS (SELECT 1 FROM form WHERE part_number_id = part.id AND is_active = TRUE)
ORDER BY part_number;

-- name: ListSourceForms :many
-- Active forms to copy steps from (new-form page).
SELECT f.id, pn.part_number, pn.description
FROM form f
JOIN part pn ON f.part_number_id = pn.id
WHERE f.is_active = TRUE
ORDER BY pn.part_number;

-- name: CountFormSteps :one
SELECT COUNT(*)::int FROM form_row WHERE form_id = sqlc.arg(form_id);

-- name: GetFormStep :one
-- One step's report header fields; the caller checks form_id belongs to the form in the URL.
SELECT id, form_id, COALESCE(parameter, '') AS parameter, COALESCE(specification, '') AS specification,
       COALESCE(spec_units, '') AS spec_units, COALESCE(format, '') AS format
FROM form_row
WHERE id = sqlc.arg(id);

-- name: GetFormStepFormat :one
-- A step's display format, scoped to its form (a step of another form is no row).
SELECT COALESCE(format, '')::text AS format
FROM form_row
WHERE id = sqlc.arg(id) AND form_id = sqlc.arg(form_id);

-- ── Records ──────────────────────────────────────────────────────────────────

-- name: GetRecord :one
SELECT id, form_id, COALESCE(part_id, 0)::int AS part_id, COALESCE(serial_number, '') AS serial_number,
       COALESCE(subject_part_number, '') AS subject_part_number,
       COALESCE(subject_pn_description, '') AS subject_pn_description,
       record_date, COALESCE(record_type, '') AS record_type, COALESCE(notes, '') AS notes,
       COALESCE(instrument_type, '') AS instrument_type, is_locked, is_approved, is_active,
       COALESCE(test_order, '') AS test_order, lot_id, build_id, unit_id, next_due_date,
       -- A newer locked record of the same form and unit exists, so this record's due date no longer counts (#447).
       (r.next_due_date IS NOT NULL AND r.unit_id IS NOT NULL
        AND EXISTS (SELECT 1 FROM form_record n
               WHERE n.form_id = r.form_id AND n.unit_id = r.unit_id AND n.is_locked AND n.is_active AND n.id <> r.id
                 AND (COALESCE(n.record_date, '-infinity'::timestamp), n.id)
                   > (COALESCE(r.record_date, '-infinity'::timestamp), r.id)))::bool AS next_due_superseded
FROM form_record r
WHERE r.id = sqlc.arg(id);

-- name: ListFormRecords :many
-- Active records of a form for the records table: numeric serials descending (a non-numeric
-- serial sorts first), newest date first within a serial.
SELECT id, COALESCE(part_id, 0)::int AS part_id, COALESCE(serial_number, '') AS serial_number,
       COALESCE(subject_part_number, '') AS subject_part_number,
       COALESCE(subject_pn_description, '') AS subject_pn_description,
       record_date, COALESCE(record_type, '') AS record_type, is_locked, is_approved, form_revision,
       form_id, ''::text AS form_part_number, ''::text AS form_description
FROM form_record
WHERE form_id = sqlc.arg(form_id) AND is_active = TRUE
ORDER BY (CASE WHEN serial_number ~ '^[0-9]+$' THEN CAST(serial_number AS INTEGER) END) DESC, record_date DESC;

-- name: ListScopedRecords :many
-- Active records across forms for the Part/Lot/Unit records tables: exactly one of the three ids is
-- non-NULL (the service picks it from a fixed scope), the others don't filter.
SELECT r.id, COALESCE(r.part_id, 0)::int AS part_id, COALESCE(r.serial_number, '') AS serial_number,
       COALESCE(r.subject_part_number, '') AS subject_part_number,
       COALESCE(r.subject_pn_description, '') AS subject_pn_description,
       r.record_date, COALESCE(r.record_type, '') AS record_type, r.is_locked, r.is_approved,
       r.form_revision, r.form_id, fp.part_number AS form_part_number,
       fp.description AS form_description
FROM form_record r
JOIN form f ON f.id = r.form_id
JOIN part fp ON fp.id = f.part_number_id
WHERE r.is_active = TRUE
  AND (sqlc.narg(part_id)::int IS NULL OR r.part_id = sqlc.narg(part_id)::int)
  AND (sqlc.narg(lot_id)::int IS NULL OR r.lot_id = sqlc.narg(lot_id)::int)
  AND (sqlc.narg(unit_id)::int IS NULL OR r.unit_id = sqlc.narg(unit_id)::int)
ORDER BY r.record_date DESC;

-- name: ListRecordTypes :many
-- Distinct non-empty record types of the active records in one scope (filter datalists); exactly
-- one of the four ids is non-NULL.
SELECT DISTINCT COALESCE(record_type, '')::text AS record_type
FROM form_record
WHERE is_active = TRUE AND record_type <> ''
  AND (sqlc.narg(form_id)::int IS NULL OR form_id = sqlc.narg(form_id)::int)
  AND (sqlc.narg(part_id)::int IS NULL OR part_id = sqlc.narg(part_id)::int)
  AND (sqlc.narg(lot_id)::int IS NULL OR lot_id = sqlc.narg(lot_id)::int)
  AND (sqlc.narg(unit_id)::int IS NULL OR unit_id = sqlc.narg(unit_id)::int)
ORDER BY 1;

-- name: NewestFormRecordID :one
-- The form's newest active record — the definition editor's default preview sample (#469).
SELECT id FROM form_record
WHERE form_id = sqlc.arg(form_id) AND is_active = TRUE
ORDER BY record_date DESC NULLS LAST, id DESC
LIMIT 1;

-- name: GetRecordNeighbors :one
-- Previous / next active record id (0 = none) in the records-table order; no row when the record
-- is not an active record of the form.
WITH ordered AS (
    SELECT id,
           LAG(id)  OVER (ORDER BY (CASE WHEN serial_number ~ '^[0-9]+$' THEN CAST(serial_number AS INTEGER) END) DESC, record_date DESC) AS prev_id,
           LEAD(id) OVER (ORDER BY (CASE WHEN serial_number ~ '^[0-9]+$' THEN CAST(serial_number AS INTEGER) END) DESC, record_date DESC) AS next_id
    FROM form_record
    WHERE form_id = sqlc.arg(form_id) AND is_active = TRUE
)
SELECT COALESCE(prev_id, 0)::int AS prev_id, COALESCE(next_id, 0)::int AS next_id
FROM ordered
WHERE id = sqlc.arg(record_id);

-- name: NextFormSerial :one
-- Suggested next serial number (#450): the largest sequence number + 1, or 1. A serial counts when it is
-- sqlc.arg(prefix) followed by 1-9 digits (an empty prefix = all-digit serials, as before; longer digit
-- runs would overflow the INTEGER cast and are ignored). Counted:
-- the form's records (any state), and - when part_id is given - that part's units, so an accepted
-- default never lands on an existing unit's serial.
WITH serials AS (
  SELECT serial_number FROM form_record WHERE form_id = sqlc.arg(form_id)
  UNION ALL
  SELECT serial_number FROM unit WHERE part_id = sqlc.narg(part_id)::int
)
SELECT COALESCE(MAX(CASE WHEN left(serial_number, length(sqlc.arg(prefix)::text)) = sqlc.arg(prefix)::text
                          AND substr(serial_number, length(sqlc.arg(prefix)::text) + 1) ~ '^[0-9]{1,9}$'
                         THEN CAST(substr(serial_number, length(sqlc.arg(prefix)::text) + 1) AS INTEGER) END) + 1, 1)::int AS next_serial
FROM serials;

-- name: ListRecordResults :many
-- A record's materialized result rows (the frozen snapshot of each step).
SELECT id, form_record_id, form_row_id,
       COALESCE(parameter, '') AS parameter, COALESCE(specification, '') AS specification,
       COALESCE(result, '') AS result, pass_fail, COALESCE(comment, '') AS comment,
       COALESCE(spec_min, '') AS spec_min, COALESCE(spec_nom, '') AS spec_nom, COALESCE(spec_max, '') AS spec_max,
       COALESCE(spec_units, '') AS spec_units, COALESCE(pf_type, '') AS pf_type, COALESCE(format, '') AS format,
       COALESCE(type, 0)::int AS type, COALESCE(hide_formula, '') AS hide_formula,
       COALESCE(default_result, '') AS default_result, updated_at,
       COALESCE(eval_min, '') AS eval_min, COALESCE(eval_nom, '') AS eval_nom, COALESCE(eval_max, '') AS eval_max
FROM result
WHERE form_record_id = sqlc.arg(record_id);

-- name: ListRecordEvents :many
-- Lifecycle audit trail (complete / approve / unlock), oldest first.
SELECT id, form_record_id, event_type, COALESCE(username, '') AS username, event_date,
       COALESCE(comments, '') AS comments
FROM record_events
WHERE form_record_id = sqlc.arg(record_id)
ORDER BY event_date ASC, id ASC;

-- name: ListRecordEventResults :many
-- The per-completion result snapshots of a record, in event order (the handler diffs them).
SELECT rer.event_id, rer.form_row_id, COALESCE(rer.parameter, '') AS parameter,
       COALESCE(rer.specification, '') AS specification, COALESCE(rer.spec_units, '') AS spec_units,
       COALESCE(rer.result, '') AS result, rer.pass_fail, COALESCE(rer.comment, '') AS comment
FROM record_event_results rer
JOIN record_events re ON re.id = rer.event_id
WHERE re.form_record_id = sqlc.arg(record_id)
ORDER BY re.event_date ASC, re.id ASC, rer.id ASC;

-- name: GetPartTracking :one
-- The tested part's tracking mode and how many BOM lines it has as a parent (buildable if > 0).
SELECT p.tracking_mode, (SELECT COUNT(*) FROM bom b WHERE b.parent_part_id = p.id)::int AS bom_count
FROM part p
WHERE p.id = sqlc.arg(id);

-- name: ListBOMParts :many
-- Components under a part in the BOM (the new-record subject picker).
SELECT pn.id, pn.part_number, pn.description
FROM bom pl
JOIN part pn ON pl.component_part_id = pn.id
WHERE pl.parent_part_id = sqlc.arg(parent_part_id)
ORDER BY pn.description;

-- name: ListStepReportRows :many
-- Every active record's recorded result for one step, in the records-table order.
SELECT trec.id, COALESCE(trec.serial_number, '') AS serial_number,
       COALESCE(trec.subject_part_number, '') AS subject_part_number,
       COALESCE(trec.part_id, 0)::int AS part_id, trec.record_date,
       COALESCE(res.result, '') AS result, res.pass_fail, COALESCE(res.comment, '') AS comment,
       res.updated_at
FROM result res
JOIN form_record trec ON res.form_record_id = trec.id
WHERE res.form_row_id = sqlc.arg(step_id) AND trec.form_id = sqlc.arg(form_id) AND trec.is_active = TRUE
ORDER BY (CASE WHEN trec.serial_number ~ '^[0-9]+$' THEN CAST(trec.serial_number AS INTEGER) END) DESC, trec.record_date DESC;

-- ── Record writes ────────────────────────────────────────────────────────────

-- name: LockSerialAllocation :exec
-- Serializes auto serial allocation for one form until the tx ends (#369, #33).
SELECT pg_advisory_xact_lock(sqlc.arg(namespace)::int, sqlc.arg(form_id)::int);

-- name: GetPartLabel :one
-- The part number / description denormalized onto a new record as its subject.
SELECT part_number, description
FROM part
WHERE id = sqlc.arg(id);

-- name: InsertRecord :one
INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description,
                         record_type, instrument_type, test_order, record_date, created_at, is_active, is_locked,
                         form_revision, next_due_date)
-- next_due_date = record date + the form's recurrence interval (#447); NULL when the form has none.
SELECT sqlc.arg(form_id)::int, sqlc.narg(part_id)::int, sqlc.arg(serial_number)::text, sqlc.arg(subject_part_number)::text,
       sqlc.arg(subject_pn_description)::text, sqlc.arg(record_type)::text, sqlc.arg(instrument_type)::text,
       sqlc.arg(test_order)::text, sqlc.arg(record_date)::timestamp, CURRENT_TIMESTAMP, TRUE, FALSE,
       sqlc.arg(form_revision)::int, sqlc.arg(record_date)::timestamp::date + f.recurrence_days
FROM form f
WHERE f.id = sqlc.arg(form_id)
RETURNING id;

-- name: DuplicateRecord :one
-- A fresh WIP re-test of a record: same form, part, serial, subject, type, instrument and step order, dated now,
-- stamped with the form's current revision (#260), unit carried over (#745), next due date recomputed from
-- the form's recurrence interval (#447). No row = no such record.
INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description,
                         record_type, instrument_type, test_order, record_date, created_at, is_active, is_locked,
                         is_approved, form_revision, unit_id, next_due_date)
SELECT s.form_id, s.part_id, s.serial_number, s.subject_part_number, s.subject_pn_description,
       s.record_type, COALESCE(s.instrument_type, ''), s.test_order, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, TRUE, FALSE,
       FALSE, f.revision, s.unit_id, CURRENT_DATE + f.recurrence_days
FROM form_record s
JOIN form f ON f.id = s.form_id
WHERE s.id = sqlc.arg(id)
RETURNING id;

-- name: CopyRecordResults :exec
-- Copies every result row (snapshot and recorded value) of one record onto another.
INSERT INTO result (form_record_id, form_row_id, type, parameter, specification, spec_min, spec_nom, spec_max,
                    spec_units, pf_type, format, hide_formula, default_result, result, comment, pass_fail,
                    eval_min, eval_nom, eval_max, updated_at)
SELECT sqlc.arg(to_record_id), s.form_row_id, s.type, s.parameter, s.specification, s.spec_min, s.spec_nom,
       s.spec_max, s.spec_units, s.pf_type, s.format, s.hide_formula, s.default_result, s.result, s.comment,
       s.pass_fail, s.eval_min, s.eval_nom, s.eval_max, CURRENT_TIMESTAMP
FROM result s
WHERE s.form_record_id = sqlc.arg(from_record_id);

-- The multi-row writes below take rows, a JSON array of objects named like the columns, and write them in
-- one statement (#646). ord numbers the rows whose ids must follow their order.

-- name: InsertResults :exec
-- Result rows materialized from (baked) step definitions; result / comment / pass_fail NULL for a fresh row.
INSERT INTO result (form_record_id, form_row_id, type, parameter, specification, spec_min, spec_nom, spec_max,
                    spec_units, pf_type, format, hide_formula, default_result, result, comment, pass_fail, updated_at)
SELECT sqlc.arg(record_id)::int, u.form_row_id, u.type, u.parameter, u.specification, u.spec_min, u.spec_nom,
       u.spec_max, u.spec_units, u.pf_type, u.format, u.hide_formula, u.default_result, u.result, u.comment,
       u.pass_fail, CURRENT_TIMESTAMP
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb)
  AS u(ord int, form_row_id int, type int, parameter text, specification text, spec_min text, spec_nom text,
       spec_max text, spec_units text, pf_type text, format text, hide_formula text, default_result text,
       result text, comment text, pass_fail boolean)
ORDER BY u.ord;

-- name: RefreshResults :exec
-- Re-pulls live step definitions into existing snapshot rows (resync) with re-evaluated bounds
-- (#468; '' = not evaluated) and a recomputed pass_fail.
UPDATE result r
SET type = u.type, parameter = u.parameter, specification = u.specification, spec_min = u.spec_min,
    spec_nom = u.spec_nom, spec_max = u.spec_max, spec_units = u.spec_units, pf_type = u.pf_type,
    format = u.format, hide_formula = u.hide_formula, default_result = u.default_result,
    eval_min = NULLIF(u.eval_min, ''), eval_nom = NULLIF(u.eval_nom, ''), eval_max = NULLIF(u.eval_max, ''),
    pass_fail = u.pass_fail, updated_at = CURRENT_TIMESTAMP
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb)
  AS u(id int, type int, parameter text, specification text, spec_min text, spec_nom text, spec_max text,
       spec_units text, pf_type text, format text, hide_formula text, default_result text, eval_min text,
       eval_nom text, eval_max text, pass_fail boolean)
WHERE r.id = u.id;

-- name: DeleteResults :exec
-- ids is a JSON array of numbers.
DELETE FROM result WHERE id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids)::text::jsonb)::int);

-- name: UpdateResultValues :exec
UPDATE result r
SET result = u.result, comment = u.comment, pass_fail = u.pass_fail, updated_at = CURRENT_TIMESTAMP
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb) AS u(id int, result text, comment text, pass_fail boolean)
WHERE r.id = u.id;

-- name: UpdateResultEvals :exec
-- Stores re-evaluated bounds and pass_fail for many result rows in one statement (#468). rows is a JSON
-- array of {"id", "eval_min", "eval_nom", "eval_max", "pass_fail"} ('' eval = not evaluated, null
-- pass_fail = not evaluated). updated_at is left alone: it is the value's Result Date in step reports,
-- and a re-evaluation is not a new value.
UPDATE result r
SET eval_min = NULLIF(u.eval_min, ''), eval_nom = NULLIF(u.eval_nom, ''), eval_max = NULLIF(u.eval_max, ''),
    pass_fail = u.pass_fail
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb) AS u(id int, eval_min text, eval_nom text, eval_max text, pass_fail boolean)
WHERE r.id = u.id;

-- name: ClaimRecord :execrows
-- Takes a WIP record's row lock for the rest of the tx (#191); 0 rows = locked or missing.
UPDATE form_record SET updated_at = CURRENT_TIMESTAMP WHERE id = sqlc.arg(id) AND is_locked = FALSE;

-- name: UpdateRecordAfterSave :exec
-- The record-level fields of a results save; a NULL record_date keeps the stored one.
UPDATE form_record
SET record_date = COALESCE(sqlc.narg(record_date)::timestamp, record_date), record_type = sqlc.arg(record_type)::text,
    notes = sqlc.narg(notes)::text, instrument_type = sqlc.arg(instrument_type)::text,
    lot_id = sqlc.narg(lot_id)::int, build_id = sqlc.narg(build_id)::int, unit_id = sqlc.narg(unit_id)::int,
    next_due_date = sqlc.narg(next_due_date)::date, updated_at = CURRENT_TIMESTAMP
WHERE id = sqlc.arg(id);

-- name: ResyncRecordHeader :exec
UPDATE form_record
SET test_order = sqlc.arg(test_order)::text, form_revision = sqlc.arg(form_revision)::int, updated_at = CURRENT_TIMESTAMP
WHERE id = sqlc.arg(id);

-- name: CompleteRecord :execrows
-- WIP → Complete; takes the record's row lock. A non-NULL form_id scopes a bulk complete to that form.
UPDATE form_record SET is_locked = TRUE, updated_at = CURRENT_TIMESTAMP
WHERE id = sqlc.arg(id) AND is_locked = FALSE
  AND (sqlc.narg(form_id)::int IS NULL OR form_id = sqlc.narg(form_id)::int);

-- name: ApproveRecord :execrows
UPDATE form_record SET is_approved = TRUE, updated_at = CURRENT_TIMESTAMP
WHERE id = sqlc.arg(id) AND is_locked = TRUE AND is_approved = FALSE;

-- name: UnlockRecord :execrows
-- Locked → WIP, clearing approval. An approved record unlocks only for a reviewer (#249); the check sits in
-- the WHERE so an approval that lands while the unlock waits on the row lock still wins.
UPDATE form_record SET is_locked = FALSE, is_approved = FALSE, updated_at = CURRENT_TIMESTAMP
WHERE id = sqlc.arg(id) AND is_locked = TRUE AND (is_approved = FALSE OR sqlc.arg(may_unlock_approved)::bool);

-- name: InsertRecordEvent :one
INSERT INTO record_events (form_record_id, event_type, username, event_date, comments)
VALUES (sqlc.arg(record_id), sqlc.arg(event_type), sqlc.arg(username)::text, CURRENT_TIMESTAMP, sqlc.narg(comments)::text)
RETURNING id;

-- name: InsertEventResults :exec
-- A completion snapshot, in display order: it is shown by id.
INSERT INTO record_event_results (event_id, form_row_id, parameter, specification, spec_units, result, pass_fail, comment)
SELECT sqlc.arg(event_id)::int, u.form_row_id, u.parameter, u.specification, u.spec_units, u.result, u.pass_fail, u.comment
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb)
  AS u(ord int, form_row_id int, parameter text, specification text, spec_units text, result text,
       pass_fail boolean, comment text)
ORDER BY u.ord;

-- ── Form writes ──────────────────────────────────────────────────────────────

-- name: SetAuditUser :exec
-- Transaction-local acting username that trg_form_row_history reads via current_setting('arx.username').
SELECT set_config('arx.username', sqlc.arg(username)::text, true);

-- name: LockForm :execrows
-- Release: lock and bump the revision (#260).
UPDATE form SET is_locked = TRUE, revision = revision + 1 WHERE id = sqlc.arg(id) AND is_locked = FALSE;

-- name: UnlockForm :execrows
UPDATE form SET is_locked = FALSE WHERE id = sqlc.arg(id) AND is_locked = TRUE;

-- name: InsertFormEvent :exec
INSERT INTO form_events (form_id, event_type, username, event_date, comments)
VALUES (sqlc.arg(form_id), sqlc.arg(event_type), sqlc.arg(username)::text, CURRENT_TIMESTAMP, sqlc.narg(comments)::text);

-- name: UpdateSteps :exec
-- Saves many steps of a form. Run LockSteps first: this statement doesn't lock in a fixed order.
UPDATE form_row f
SET type = u.type, parameter = u.parameter, specification = u.specification,
    spec_nom = NULLIF(u.spec_nom, ''), spec_min = NULLIF(u.spec_min, ''), spec_max = NULLIF(u.spec_max, ''),
    spec_units = NULLIF(u.spec_units, ''), pf_type = NULLIF(u.pf_type, ''),
    default_result = NULLIF(u.default_result, ''), hide_formula = NULLIF(u.hide_formula, ''),
    category = NULLIF(u.category, ''), sheet_name = NULLIF(u.sheet_name, ''),
    instrument_types = NULLIF(u.instrument_types, ''), format = NULLIF(u.format, ''),
    comment = NULLIF(u.comment, ''), updated_at = CURRENT_TIMESTAMP
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb)
  AS u(id int, type int, parameter text, specification text, spec_nom text, spec_min text, spec_max text,
       spec_units text, pf_type text, default_result text, hide_formula text, category text, sheet_name text,
       instrument_types text, format text, comment text)
WHERE f.id = u.id AND f.form_id = sqlc.arg(form_id);

-- name: LockSteps :exec
-- Locks steps in id order, so two form saves can't deadlock. ids is a JSON array of numbers.
SELECT id FROM form_row
WHERE form_id = sqlc.arg(form_id) AND id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids)::text::jsonb)::int)
ORDER BY id
FOR UPDATE;

-- name: InsertSteps :many
-- Adds steps to a form; their ids ascend in ord order.
INSERT INTO form_row (form_id, type, parameter, specification, spec_nom, spec_min, spec_max, spec_units, pf_type,
                      default_result, hide_formula, category, sheet_name, instrument_types, format, comment,
                      created_at, updated_at)
SELECT sqlc.arg(form_id)::int, u.type, u.parameter, NULLIF(u.specification, ''), NULLIF(u.spec_nom, ''),
       NULLIF(u.spec_min, ''), NULLIF(u.spec_max, ''), NULLIF(u.spec_units, ''), NULLIF(u.pf_type, ''),
       NULLIF(u.default_result, ''), NULLIF(u.hide_formula, ''), NULLIF(u.category, ''), NULLIF(u.sheet_name, ''),
       NULLIF(u.instrument_types, ''), NULLIF(u.format, ''), NULLIF(u.comment, ''), CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
FROM jsonb_to_recordset(sqlc.arg(rows)::text::jsonb)
  AS u(ord int, type int, parameter text, specification text, spec_nom text, spec_min text, spec_max text,
       spec_units text, pf_type text, default_result text, hide_formula text, category text, sheet_name text,
       instrument_types text, format text, comment text)
ORDER BY u.ord
RETURNING id;

-- name: CopySteps :exec
-- Copies steps of from_form_id into another form and sets that form's step order to the copies. step_ids is a
-- JSON array of numbers in step order; ids that aren't from_form_id's are skipped. archived is not copied (a
-- copy starts active); a NULL type / parameter / specification becomes 0 / ''.
WITH copied AS (
    INSERT INTO form_row (form_id, type, parameter, specification, spec_nom, spec_min, spec_max, spec_units, pf_type,
                          default_result, hide_formula, category, sheet_name, instrument_types, format, comment,
                          archive_id, revision)
    SELECT sqlc.arg(to_form_id)::int, COALESCE(s.type, 0), COALESCE(s.parameter, ''), COALESCE(s.specification, ''),
           s.spec_nom, s.spec_min, s.spec_max, s.spec_units, s.pf_type, s.default_result, s.hide_formula, s.category,
           s.sheet_name, s.instrument_types, s.format, s.comment, s.archive_id, s.revision
    FROM jsonb_array_elements_text(sqlc.arg(step_ids)::text::jsonb) WITH ORDINALITY AS o(step_id, ord)
    JOIN form_row s ON s.id = o.step_id::int AND s.form_id = sqlc.arg(from_form_id)
    ORDER BY o.ord
    RETURNING id
)
UPDATE form SET test_order = COALESCE((SELECT string_agg(copied.id::text, ',' ORDER BY copied.id) FROM copied), '')
WHERE form.id = sqlc.arg(to_form_id)::int;

-- name: SetStepArchived :exec
-- No-op when the flag already matches, so a repeat request writes no form_row_history row (#484).
UPDATE form_row SET archived = sqlc.arg(archived), updated_at = CURRENT_TIMESTAMP
WHERE id = sqlc.arg(id) AND form_id = sqlc.arg(form_id) AND archived <> sqlc.arg(archived);

-- name: SetFormTestOrder :exec
UPDATE form SET test_order = sqlc.arg(test_order)::text WHERE id = sqlc.arg(id);

-- name: SetFormTypes :exec
UPDATE form SET record_types = sqlc.narg(record_types)::text, instrument_types = sqlc.narg(instrument_types)::text
WHERE id = sqlc.arg(id);

-- name: SetFormSerialFormat :exec
UPDATE form SET serial_prefix = sqlc.arg(serial_prefix)::text, serial_pad = sqlc.arg(serial_pad)::int
WHERE id = sqlc.arg(id);

-- name: SetFormRecurrence :exec
-- NULL = not a recurring form (#447).
UPDATE form SET recurrence_days = sqlc.narg(recurrence_days)::int WHERE id = sqlc.arg(id);

-- name: IsFormPart :one
-- Whether a part may own a new form: an active FORM-category part.
SELECT EXISTS (SELECT 1 FROM part WHERE id = sqlc.arg(id) AND category = 'FORM' AND is_active = TRUE)::bool;

-- name: InsertForm :one
-- A new active, unlocked form with an empty step order. Record / instrument types and the serial format
-- come from the source form (NULL / the column defaults when there is none).
INSERT INTO form (part_number_id, is_active, is_locked, test_order, record_types, instrument_types, serial_prefix, serial_pad)
VALUES (sqlc.arg(part_number_id), TRUE, FALSE, '',
        (SELECT s.record_types FROM form s WHERE s.id = sqlc.arg(source_id)),
        (SELECT s.instrument_types FROM form s WHERE s.id = sqlc.arg(source_id)),
        COALESCE((SELECT s.serial_prefix FROM form s WHERE s.id = sqlc.arg(source_id)), ''),
        COALESCE((SELECT s.serial_pad FROM form s WHERE s.id = sqlc.arg(source_id)), 0))
RETURNING id;

-- ── Named queries (#250) ─────────────────────────────────────────────────────
-- The admin-authored SQL itself runs raw in arx_go's execQuery; only the named_queries table is here.

-- name: ListActiveNamedQueries :many
SELECT name, COALESCE(description, '') AS description, COALESCE(params, '') AS params, result_type
FROM named_queries
WHERE is_active = TRUE
ORDER BY name;

-- name: ListNamedQueries :many
SELECT id, name, COALESCE(description, '') AS description, sql, COALESCE(params, '') AS params, result_type,
       is_active, updated_at
FROM named_queries
ORDER BY name;

-- name: GetActiveNamedQuery :one
SELECT sql, result_type FROM named_queries WHERE name = sqlc.arg(name) AND is_active = TRUE;

-- name: InsertNamedQuery :one
INSERT INTO named_queries (name, description, sql, params, result_type, is_active)
VALUES (sqlc.arg(name), sqlc.arg(description)::text, sqlc.arg(sql), sqlc.arg(params)::text, sqlc.arg(result_type),
        sqlc.arg(is_active))
RETURNING id;

-- name: UpdateNamedQuery :execrows
UPDATE named_queries
SET name = sqlc.arg(name), description = sqlc.arg(description)::text, sql = sqlc.arg(sql),
    params = sqlc.arg(params)::text, result_type = sqlc.arg(result_type), is_active = sqlc.arg(is_active),
    updated_at = CURRENT_TIMESTAMP
WHERE id = sqlc.arg(id);

-- ── Reports ──────────────────────────────────────────────────────────────────

-- name: ListYieldRecords :many
-- One row per active record of the form in the date range: its date and whether any result failed.
-- from_date / to_date are optional; to_date is inclusive of the whole day.
SELECT trec.record_date, COALESCE(BOOL_OR(res.pass_fail = FALSE), FALSE)::bool AS any_fail
FROM form_record trec
LEFT JOIN result res ON res.form_record_id = trec.id
WHERE trec.form_id = sqlc.arg(form_id) AND trec.is_active = TRUE
  AND (sqlc.narg(from_date)::timestamp IS NULL OR trec.record_date >= sqlc.narg(from_date)::timestamp)
  AND (sqlc.narg(to_date)::date IS NULL OR trec.record_date < (sqlc.narg(to_date)::date + 1))
GROUP BY trec.id, trec.record_date;

-- name: ListFailureModes :many
-- Each step's failure count and tested count over the form's active records in the date range,
-- most failures first. The label comes from the step's live definition, returned raw with the step's
-- latest saved evaluated values for the caller to resolve (#473).
SELECT t.form_row_id, COALESCE(fr.parameter, '')::text AS parameter,
       COALESCE(fr.spec_nom, '')::text AS spec_nom, COALESCE(fr.spec_min, '')::text AS spec_min,
       COALESCE(fr.spec_max, '')::text AS spec_max, COALESCE(fr.spec_units, '')::text AS spec_units,
       COALESCE(last.eval_min, '')::text AS eval_min, COALESCE(last.eval_nom, '')::text AS eval_nom,
       COALESCE(last.eval_max, '')::text AS eval_max,
       t.failure_count, t.total_tested
FROM (SELECT res.form_row_id,
             COALESCE(SUM(CASE WHEN res.pass_fail = FALSE THEN 1 ELSE 0 END), 0)::int AS failure_count,
             COUNT(res.pass_fail)::int AS total_tested
      FROM result res
      JOIN form_record trec ON res.form_record_id = trec.id
      WHERE trec.form_id = sqlc.arg(form_id) AND trec.is_active = TRUE AND res.pass_fail IS NOT NULL
        AND (sqlc.narg(from_date)::timestamp IS NULL OR trec.record_date >= sqlc.narg(from_date)::timestamp)
        AND (sqlc.narg(to_date)::date IS NULL OR trec.record_date < (sqlc.narg(to_date)::date + 1))
      GROUP BY res.form_row_id) t
LEFT JOIN form_row fr ON fr.id = t.form_row_id
LEFT JOIN LATERAL (SELECT r2.eval_min, r2.eval_nom, r2.eval_max FROM result r2
                   WHERE r2.form_row_id = t.form_row_id AND r2.pass_fail IS NOT NULL
                   ORDER BY r2.id DESC LIMIT 1) last ON TRUE
ORDER BY t.failure_count DESC, fr.parameter ASC;

-- name: ListUnitRecordSummary :many
-- Popout (#387): a unit's active test records with data-row pass/fail tallies, newest first.
SELECT r.id, r.record_date, COALESCE(r.record_type, '') AS record_type,
       (COUNT(res.id) FILTER (WHERE res.pass_fail = TRUE))::int AS passed,
       (COUNT(res.id) FILTER (WHERE res.pass_fail = FALSE))::int AS failed
FROM form_record r
LEFT JOIN result res ON res.form_record_id = r.id AND res.type = 0
WHERE r.unit_id = sqlc.arg(unit_id)::int AND r.is_active = TRUE
GROUP BY r.id
ORDER BY r.record_date DESC NULLS LAST, r.id DESC;

-- name: ListDueUnits :many
-- Units whose latest locked record of an active form (#447) is overdue or due within soon_days of today,
-- soonest first. today comes from the caller (the user's local date), not CURRENT_DATE (the server's), so
-- the list and its badges agree. A latest record with no due date means untracked, so it never lists.
WITH latest AS (
  SELECT DISTINCT ON (r.form_id, r.unit_id) r.id, r.form_id, r.unit_id, r.next_due_date
  FROM form_record r
  JOIN unit u ON u.id = r.unit_id
  WHERE r.is_locked AND r.is_active AND u.is_active
  ORDER BY r.form_id, r.unit_id, r.record_date DESC NULLS LAST, r.id DESC
)
SELECT l.id AS record_id, l.unit_id::int AS unit_id, u.part_id, u.serial_number, p.part_number, l.form_id,
       fp.part_number AS form_part_number, l.next_due_date::date AS next_due_date
FROM latest l
JOIN unit u ON u.id = l.unit_id
JOIN part p ON p.id = u.part_id
JOIN form f ON f.id = l.form_id AND f.is_active
JOIN part fp ON fp.id = f.part_number_id
WHERE l.next_due_date IS NOT NULL AND l.next_due_date <= sqlc.arg(today)::date + sqlc.arg(soon_days)::int
ORDER BY l.next_due_date ASC, l.id ASC
LIMIT sqlc.arg(row_limit)::int;

-- name: ListUnitDue :many
-- One unit's tracked due dates (#447), one per active form whose latest locked record carries one.
WITH latest AS (
  SELECT DISTINCT ON (r.form_id) r.id, r.form_id, r.next_due_date
  FROM form_record r
  WHERE r.unit_id = sqlc.arg(unit_id)::int AND r.is_locked AND r.is_active
  ORDER BY r.form_id, r.record_date DESC NULLS LAST, r.id DESC
)
SELECT l.id AS record_id, l.form_id, fp.part_number AS form_part_number, l.next_due_date::date AS next_due_date
FROM latest l
JOIN form f ON f.id = l.form_id AND f.is_active
JOIN part fp ON fp.id = f.part_number_id
WHERE l.next_due_date IS NOT NULL
ORDER BY l.next_due_date ASC, l.id ASC;
