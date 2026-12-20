# #526 Schema contract: drop count columns, NOT NULL for DEFAULT '' columns (schema_version 14)

Breaking change, shipped with a new binary. One migration file does everything atomically.

## Resolved decisions
- One migration file for both halves plus the bump (atomic: the bump only lands if everything else did).
- Named queries: before any DROP, the migration raises if any `named_queries.sql` matches a dropped
  column name (`\m(supplier_part_count|po_count|attachment_count|po_line_count)\M`, case-insensitive),
  listing ids. A false positive on an alias is accepted: the admin renames it, then reruns.
- RELEASE_NOTES: not in this PR (separate release PR). CHANGELOG only, version `0.8.160`.
- Old-binary NULL writes: not checked; the bump locks old exes out.
- (From the high review.) The migration re-runs #520's `purchase_order.is_active` backfill before the
  bump. v13 exes from before #538 can still write drift after #520, and this PR removes the
  Utilities drift check.
- Integration fixtures that write NULL into the 15 columns can no longer exist: drop the NULL from
  the fixture (let the column default to `''`) and delete NULL-specific assertions.

## 0. Local container first (before editing any DDL)
`docker compose -f SQL/compose.yml up -d --wait db` on the unchanged tree. It's built from the current
DDL with the ledger baselined, so the new migration shows as pending. Use it in step 9.

## 1. Migration `SQL/migrations/<YYYYMMDDHHMMSS>_526_schema_contract.sql`
Timestamp = authoring time. Header comment: what it drops/alters, "Breaking: bumps
app_config.schema_version 13 -> 14 (older exes are refused by the version gate). Run when nobody is
using the app: ALTER TABLE takes an ACCESS EXCLUSIVE lock on part and purchase_order." Then:
```sql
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

UPDATE part SET revision = COALESCE(revision, ''), description = COALESCE(description, ''),
  detail = COALESCE(detail, ''), requested_by = COALESCE(requested_by, ''), notes = COALESCE(notes, ''),
  user_field_1 = COALESCE(user_field_1, ''), ... user_field_10 = COALESCE(user_field_10, '')
WHERE revision IS NULL OR description IS NULL OR detail IS NULL OR requested_by IS NULL OR notes IS NULL
   OR user_field_1 IS NULL OR ... OR user_field_10 IS NULL;
ALTER TABLE part ALTER COLUMN revision SET NOT NULL, ALTER COLUMN description SET NOT NULL, ... (all 15 part cols);
UPDATE purchase_order SET internal_notes = '' WHERE internal_notes IS NULL;
ALTER TABLE purchase_order ALTER COLUMN internal_notes SET NOT NULL;

UPDATE app_config SET setting_value = '14', updated_at = now() WHERE setting_key = 'schema_version' AND setting_value = '13';
-- +goose StatementEnd
```
(Write out all 10 user_field columns explicitly in both statements; `...` above is shorthand.)
`UPDATE` doesn't fire `modified_date` changes (no trigger on part), so this is fine.
Append `sha256sum --text` line to `SQL/migrations/checksums.txt`.

## 2. Reference DDL
- `SQL/triggers.sql`: delete the 4 count functions, their 12 DROP/CREATE TRIGGER blocks (lines 27–189),
  and the trailing "One-time recalibration" block (2 UPDATEs). Header: drop the 4 count bullet lines
  and the two paragraphs about count triggers / statement-level transition tables, and reword the
  first two lines to "form_row audit history (issue #670)". Keep the `trg_form_row_history` section and
  the "Human-run reference DDL…" paragraph.
- `SQL/part.sql`: remove the `attachment_count`/`po_line_count` lines and header lines 2–3; change the
  15 columns to `NOT NULL DEFAULT ''` (keep alignment/comments).
- `SQL/company.sql`: remove the two count columns and header line 2 (plus its continuation if any).
- `SQL/purchase_order.sql`: `internal_notes TEXT NOT NULL DEFAULT ''`; remove the header comment
  about `po_count` (line 5 + continuation).
- `SQL/part_attachment.sql:5`, `SQL/po_line.sql:3`, `SQL/supplier_part.sql:2`: remove the
  count-trigger header comment lines.
- `SQL/app_config.sql:12`: `'13'` → `'14'`.
- `SQL/seed_test_data.sql:136`: `'13'` → `'14'` (seed doesn't touch the count columns; no other change).

## 3. Docs
- `SQL/SCHEMA.md` Triggers section: drop the 4 count rows, the "These fire for all writers…" sentence,
  the "**The app no longer reads these four columns (#520).**…" paragraph, and the count-trigger
  sentence in the intro. Table reference: `part` row (remove the `attachment_count …`/`po_line_count`
  sentence), `company` (remove the count-columns sentence), `part_attachment`/`purchase_order`/
  `po_line`/`supplier_part` (remove "Writes fire trg_…"). `part` row: add "`revision`, `description`,
  `detail`, `requested_by`, `notes`, `user_field_1-10` are `NOT NULL DEFAULT ''` (#526)."
  `purchase_order` row: add "`internal_notes` is `NOT NULL DEFAULT ''` (#526)."
- `SQL/schema_diagram.md`: remove lines 28–29, 68–69 and the denormalized-columns bullet at 492–493.

## 4. Go: schema version
`internal/config/config.go:19` → `"14"`.

## 5. Go: drift check removal
- `arx_go/utilities.go`: delete `add(h.checkPOActiveDrift(ctx))` and the `checkPOActiveDrift` func.
  Remove the `fmt` import only if now unused.
- `internal/reports/reports.go`: delete `POActiveState` and `POActiveDrift`.
- `internal/reports/reports.sql`: delete `ListPOActiveDrift`.
- `arx_go/templates/settings/_tab_configuration.html:192`: text → "Read-only data-integrity
  diagnostics &mdash; find dead attachment links and primary attachments pointing at deleted
  attachments."
- `arx_go/helpers_test.go`: remove the `ListPOActiveDrift` entry from `TestPOActiveStatusListsAgree`;
  comment → "CreatePO and SetPOStatus each derive purchase_order.is_active from status in SQL with
  their own copy of the open-status list; they must agree."
- `arx_go/reports_integration_test.go`: delete `TestIntegration_UtilitiesPOActiveDrift` and
  `…NullStatus`; remove `h.checkPOActiveDrift` from `TestIntegration_UtilitiesChecksRun`.
- `arx_go/route_budget_test.go:114`: budget `5` → `4`.

## 6. COALESCE removal (part-table / purchase_order.internal_notes columns only)
Replace `COALESCE(x.col, '')` with `x.col` (keep any `::text` cast and `AS` alias) at exactly these lines:
- `internal/attachments/attachments.sql:158` p.description
- `internal/inventory/inventory.sql`: 78 p.description; 109, 118 p.description; 134, 143
  p.description; 157; 229; 264; 274; 334, 341, 347, 373, 378 (p.description, FindTraceRecords)
- `internal/parts/parts.sql`: 129–130 (desc, revision); 144–146; 158–160; 169 (desc); 181–182,
  185 (requested_by, notes), 193–197; 205 (`SELECT revision::text AS revision`); 243–244 (desc,
  revision); 260; 288–289 (desc, revision); 299; 367; 439–440
- `internal/purchasing/purchasing.sql`: 95; 108 (desc, revision); 175 `internal_notes` only (keep
  `COALESCE(notes, '')`)
- `internal/records/records.sql`: 17, 26, 100, 108, 168, 266, 292
- `internal/reports/reports.sql`: 82, 166, 173, 180, 186

Keep every other COALESCE: `category`, `part_number`, and all on other tables (company_attachment,
contact, lot, mfg_part, po_line, company, form_record, named_queries, purchase_order.notes) and
`reports.sql:107` (SpendByPart: part is LEFT JOINed).
Line numbers are pre-edit; delete `ListPOActiveDrift` (step 5) after this step, or re-locate by text.

Then run `sqlc generate`. Gate: `git diff internal/dbq` must change only SQL string text and remove
`ListPOActiveDrift`. Any Go field type that changes (e.g. string → sql.NullString/pgtype.Text) means
that site is nullable: restore its COALESCE.

## 7. Integration test fixture updates (NULL no longer allowed)
- `arx_go/api_part_integration_test.go` `seedAPIParts`: only put `description`/`detail` in the
  map when non-nil (nil → column default `''`). Comment: "(nil → default '')". Line 62 comment:
  "blank description/detail come back as ''".
- `arx_go/part_detail_integration_test.go` `bareCols`: remove `revision`, `description`, `detail`,
  `requested_by`, `notes` and the `user_field_N` nil entries (delete
  `bareCols[fmt.Sprintf("user_field_%d", i)] = nil`). Comments: line 44 "BARE (every nullable
  column NULL, text columns blank)"; line 119–120 "blank text reads blank".
- `arx_go/po_reads_integration_test.go:103`: `"revision": nil` → `"revision": ""`; comment line 30
  "P2: blank revision"; line 519 drop " or NULL".
- `arx_go/records_writes_integration_test.go:204–208`: remove the `UPDATE part SET description=NULL…`
  entry from the loop; comment → "A form whose test_order is NULL (…)". Simplify the `want` map
  only if the loop now has one entry. Leave it as-is otherwise.
- `arx_go/reports_integration_test.go:357–360, 382–384`: delete the `nullDescPN` part, its
  `addForm`, and its `has(nullDescPN)` assertion.
- `arx_go/parts_integration_test.go`:
  - `TestIntegration_PartLifecycle` steps 3 and 4: replace `SELECT attachment_count FROM part WHERE id=$1`
    with `SELECT COUNT(*) FROM part_attachment WHERE part_id=$1 AND is_active`. Rename the error text
    from "AttachmentCount" to "active attachments". Doc comment steps 3 and 4: "(1 active attachment)" and "(0 active)".
  - Any further NOT NULL violation surfaced by the suite: same rule (omit the column or use `''`).
    Found during implementation: `bom_integration_test.go` (L3), `parts_list_integration_test.go`
    (BARE), `po_reads_integration_test.go` (bare PO `internal_notes`), `rfq_bom_integration_test.go` (C).

## 8. CHANGELOG `## [0.8.160] - <today>`
- Removed: the `company.supplier_part_count`/`po_count` and `part.attachment_count`/`po_line_count`
  count columns, with their trigger functions and triggers. The migration refuses to run while a named
  query references them (#526).
- Removed: the Settings → Utilities "Purchase order is_active drift" check (#526).
- Changed: `part` text columns (revision, description, detail, requested_by, notes, user fields 1–10)
  and `purchase_order.internal_notes` are `NOT NULL DEFAULT ''`. **Breaking: `schema_version` 14.
  Every user must upgrade the exe once the migration runs.** (#526)

## 9. Verify the migration
On the step-0 container (its ledger predates the new file):
`ARX_MIGRATE_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go run ./arx_go/cmd/migrate status`, then `up`. Target must say ArxDev on 127.0.0.1:55432.
Then `pg_dump --schema-only` the migrated container. `docker compose … restart db` rebuilds it from the
new DDL; dump again. Diff the two: they must match, apart from ordering and the `schema_migrations` rows.

## Test plan
1. **Coverage audit**
   - `TestMigrationsGooseFormat`, `TestMigrationChecksums`: migration format and checksum.
   - `internal/config/schema_version_test.go`: gate uses `ExpectedSchemaVersion` (follows the const).
   - `TestPOActiveStatusListsAgree`: CreatePO/SetPOStatus status lists.
   - `TestIntegration_FetchPartFull_Fields`, `TestIntegration_POReads_ResolvePolRev`,
     api_part tests, `TestIntegration_UtilitiesChecksRun`, the route budget table, and
     the parts/PO/records/reports/inventory integration suites cover every read whose COALESCE is
     removed (all run against the container).
2. **Characterization tests:** none. The reads keep their Go types (gated by the sqlc diff in step 6),
   and the existing integration suites pin their output.
3. **Red tests:** extend `TestIntegration_DeadSchemaObjectsGone` (`arx_go/parts_integration_test.go`):
   - Move `supplier_part_count`, `po_count` from the "must exist" list to the "still present" (must be
     absent) list. Add a check that `part` has neither `attachment_count` nor `po_line_count`.
     Fails today: the columns exist.
   - Count `pg_trigger` rows (non-internal) whose `tgname` matches `^trg_(supplier_part_company|PO_company|FIL_part|POL_part)_count`
     case-insensitively, plus `pg_proc` rows named one of the 4 functions (lower-cased). Expect 0.
     Fails today: there are 12 and 4.
   - `SELECT lower(column_name) FROM information_schema.columns WHERE table_name IN ('part','purchase_order') AND is_nullable='YES'`
     must contain none of the 15 columns. Fails today: all 15 are nullable.
   Run red on the step-0 container before any DDL/migration edit.
4. **Manual-only**
   - Settings → Utilities renders with two checks and no drift section.
   - An old exe (v0.8.159) against the migrated DB shows the schema-mismatch banner.
   - Part edit and PO edit (internal notes) save and display blank fields normally.
