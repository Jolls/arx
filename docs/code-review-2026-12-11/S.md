# Lane S: Schema, triggers, SQL queries, migration tooling
Verdict: The DDL, sqlc config and migration runner are in good shape (runner is small and idiomatic; sqlc overrides are minimal and consistent). The weight is in two places. First, four display-only count columns are kept alive by 12 near-identical triggers (~190 lines of plpgsql). Second, nullable text/bool columns force about 350 `COALESCE(x, '')` wrappers across the query files. The biggest single opportunity is dropping the count triggers/columns in favour of correlated counts in the five queries that read them.

## Findings
| # | Location | Kind | Lev | Eff | Conf | Finding | Fix | ~Δ lines |
|---|---|---|---|---|---|---|---|---|
| 1 | SQL/triggers.sql:29-195, 223-231; SQL/part.sql:32,36; SQL/company.sql:15-16; internal/parts/parts.sql:149,182,243; internal/purchasing/purchasing.sql:4,15; internal/reports/reports.sql:162-165 | simplify | H | M | high | `company.supplier_part_count/po_count` and `part.attachment_count/po_line_count` are display-only (triggers.sql header says never used in WHERE) and are read in only 6 queries. They cost 4 functions x 3 triggers (INSERT/UPDATE/DELETE, because transition tables are per-op), a recalibration script, 4 columns, and SCHEMA.md trigger rows. Each function repeats the same 3-branch body. The reports "no attachments" check is the only filter, and `NOT EXISTS` replaces it. | Drop the columns, functions and triggers; read counts with `(SELECT count(*) FROM po_line WHERE part_id = p.id)` etc. in the 6 reading queries (FKs are indexed or add `IX_*` on `po_line(part_id)`, `supplier_part(supplier_id)`, `purchase_order(supplier_id)`). Migration + DDL + SCHEMA.md; seed has no explicit values (grep clean). Lower-risk variant if the columns stay: one row-level trigger per table (`AFTER INSERT OR UPDATE OR DELETE FOR EACH ROW`, recount `COALESCE(NEW.x,OLD.x)` and `OLD.x` when it changed) cuts 12 triggers to 4 and each function to ~6 lines. Integration test at arx_go/integration_test.go:301-419 asserts trigger behaviour and must change to assert the query value. List pages already load all rows, so one subquery per row is acceptable on a shop-sized DB. | -170 SQL, +12 in queries |
| 2 | SQL/part.sql:11-27, contact.sql, purchase_order.sql (30 nullable text cols), result.sql, form_row.sql, form_record.sql; ~350 `COALESCE` across internal/*/*.sql (parts 70, purchasing 75, records 83, inventory 65) | simplify | H | L | med | Many columns are `VARCHAR ... DEFAULT ''` but nullable, and booleans like `is_active BOOLEAN DEFAULT TRUE` (part, contact, company, price) are nullable, so every read wraps `COALESCE(col,'')` / `COALESCE(is_active,FALSE)` just to get a plain Go `string`/`bool` from sqlc. NULL never carries meaning for these. | One migration per table group: `UPDATE ... SET col='' WHERE col IS NULL`, then `ALTER COLUMN SET NOT NULL`, matching DDL edits. Then strip the COALESCEs (sqlc emits `string`). Only convert columns where Go never writes NULL: skip ones written via `nullText(...)` (e.g. lot.vendor_lot_number, lot.notes, inventory.go:239). Do it by domain (part first: 15 `DEFAULT ''` cols), not all at once. | -200 to -300 (query noise) |
| 3 | internal/inventory/inventory.sql:174-210, 304-312 (units), 73-108 (lots), 314-340 (builds); internal/inventory/inventory.go:195-260, 459-530, 681-700 | dup | M | S | high | Same projection and joins written 4x for units (ListPartUnits, ListLotUnits, ListAllUnits, GetUnit) plus ListRecentPartUnits with `COUNT(*) OVER()`; 3x for lots (ListLots, GetLot, ListRecentPartLots); 2x for builds (ListAllBuilds, ListRecentBuilds). Go then has a copy loop per variant (`UnitRow(r)`, hand-built `UnitRow{...}` in the Recent variants). ListLots already shows the right pattern (`sqlc.narg` filter + `narg n`). | One `ListUnits` with `sqlc.narg(id)`, `narg(part_id)`, `narg(lot_id)`, `narg(n)` and always `COUNT(*) OVER ()::int AS total_count`; one `ListLots` the same way (add `narg(id)`); `ListBuilds` with `narg(n)`. Go: one converter per type; GetX = list with id and take first. Row types become identical so `UnitRow(r)` conversions stay trivial. | -60 Go, -45 SQL |
| 4 | internal/reports/reports.sql:200-218 (+ internal/reports/reports.go:445-480, arx_go/utilities.go:147-149) | dead | M | S | high | `ListOrphanDefaultSuppliers/ListOrphanPrices/ListOrphanPrimaryAttachments` check FKs that are enforced (`FK_part_default_supplier`, `FK_part_price`, `FK_part_primary_attachment`, part.sql end). The query's own comment says they "return nothing on a healthy schema" (#735). Three queries, three service methods, three rows in the utilities table. | Delete the queries, service methods and utilities.go rows (utilities.go belongs to another lane; flag it). No schema change. | -50 |
| 5 | SQL/SCHEMA.md:61, 38-46, 246-279; SQL/triggers.sql:1,10; SQL/form_row_history.sql:13 | simplify | M | S | high | SCHEMA.md describes things no longer true: "Converted so far: contacts, part categories" (every domain is converted, #190); the "Db-table-rename effort - complete" section (history, not a convention); 13 mentions of `SQL/azure/migrations/...` "Run ... to migrate existing databases" in the table reference (those live only at the archive tag); `VARCHAR(MAX)`, SQL Server `CONTEXT_INFO`, `trg_Tests_history` dropped-trigger note, `PNFILLinks`/`SUNumOfLNKs` former names; the PO row explains `TRY_CAST` in the azure seed. triggers.sql header says "Postgres port of ... Like the SQL Server set"; form_row_history.sql:13 says "set by trigger when ported" though the trigger sets it. The 36-line `part` and 25-line `purchase_order` cells are changelog, not reference. | Prune these in one pass; keep column semantics, drop rename/azure/run-this-migration prose (git history and migrations hold it). | -60 |
| 6 | internal/purchasing/purchasing.sql:24-36, 261-269; internal/parts/parts.sql:156-165, 249-257 | dup | M | S | med | Near-duplicate query variants: GetSupplierCode / GetSupplierName / GetSupplierContactDefault / GetSupplierBulkOrder are four single-purpose reads of `company` next to GetSupplier; GetPOState and LockPOState differ only by `FOR UPDATE`; ListPartsExport is ListParts minus 4 columns; ListBOMEdges is ListBOMLines minus 5 columns. | Collapse where callers can ignore extra columns: one `GetSupplier` for the 4 getters (they run on non-hot POST paths); ListParts for the export (the export drops 3 cheap columns; the thumbnail subquery is the cost, so keep Export only if measured); ListBOMEdges -> ListBOMLines. Keep GetPOState/LockPOState (lock must stay explicit). Check each caller first. | -35 |
| 7 | internal/parts/parts.sql:132,168,177,242,272; :134-136,243-245 | dup | M | M | med | `EXISTS(SELECT 1 FROM bom c WHERE c.parent_part_id = pn.id) AS has_bom` appears 5x and the "lowest active price from default supplier" subquery 2x (ListBOMLines, ListBOMTree). Fixed attachment-thumbnail subquery 3x (parts.sql:151,170; purchasing.sql:111). | Add views `part_has_bom`-style is overkill; a single view `part_cost_input(part_id, preferred_price, has_bom)` used by the two BOM queries removes the duplicated subqueries, and sqlc then sees one table-like source. For the thumbnail, a `part_thumbnail(part_id, file_name)` view (active rows of category Thumbnail) replaces three copies of `MIN(file_name)` and the `thumb_category` arg. Needs migration + DDL + SCHEMA.md; the views belong in new files added to build_schema.sh and sqlc.yaml. | -20 |
| 8 | internal/purchasing/purchasing.sql:156-176, 280-326, 434-458; SQL/purchase_order.sql:18-46 | modularity | M | L | low | `purchase_order` carries 2 x 11 hand-copied address-snapshot columns (supplier_*, receiver_*). The column list is spelled out in GetPO, CreatePO, UpdatePOHeader and CopyPOForConversion (4 x ~25 lines) and again in Go structs. Any new snapshot field is a 4-query change. | Fold each address block into one `JSONB` (or a small `po_party` composite) column; one sqlc param per party, Go marshals once. Only worth it if PO print fields change often; low confidence because print templates and handlers read these fields by name. | -50 SQL, ±Go |
| 9 | SQL/company_attachment.sql:6, SQL/uom.sql:6, SQL/company.sql:16-17, purchase_order.sql:51, part.sql:23,30 | idiom | L | M | med | DDL vs SCHEMA.md rules: PK `supplier_attachment_id` and `uom_id` (rule: bare `id`); `company.default_contact` (rule: `{stem}_id`); `company.date_modified` / `purchase_order.date_modified` / `part.created_date,modified_date` vs `created_at/updated_at`; `company_attachment.supplier_id` has no FK (everything else does); CHECK/FK names mix `FK_part_number_uom` with `FK_part_default_supplier`. These leak into queries (`pu.uom_id = sp.uom_id`, `JOIN ... a.supplier_attachment_id`). | Rename in one migration each (needs `CREATE OR REPLACE` of the trigger functions and `named_queries` patch per CLAUDE.md); or just document `uom`/`company_attachment` as grandfathered exceptions in SCHEMA.md. Add the missing FK with the orphan-check pattern from CLAUDE.md. Do after #1 so fewer functions need replacing. | ~0 (consistency) |
| 10 | internal/migrate/migrate.go:101-105 | idiom | L | S | high | `go fix` modernizer: `var pe *goose.PartialError; if errors.As(err, &pe)` -> `errors.AsType`. `Run` (80 lines) also mixes arg parsing, DSN validation, confirmation and the status/up branches. | `if pe, ok := errors.AsType[*goose.PartialError](err); ok { res = pe.Applied }`. Optionally split `status`/`up` into two small funcs; not needed. | -1 |

### Sketches
**#1 (reads)**
```sql
-- before: COALESCE(p.attachment_count, 0) AS attachment_count, COALESCE(p.po_line_count, 0) AS po_line_count
-- after:
(SELECT count(*) FROM part_attachment a WHERE a.part_id = p.id AND a.is_active)::int AS attachment_count,
(SELECT count(*) FROM po_line pl WHERE pl.part_id = p.id)::int AS po_line_count
-- reports: AND NOT EXISTS (SELECT 1 FROM part_attachment a WHERE a.part_id = p.id AND a.is_active)
```
Lower-risk trigger variant (keep columns), one function body instead of 3 branches:
```sql
CREATE OR REPLACE FUNCTION trg_PO_company_count() RETURNS trigger AS $$
BEGIN
  UPDATE company c SET po_count = (SELECT count(*) FROM purchase_order p WHERE p.supplier_id = c.id)
  WHERE c.id IN (COALESCE(NEW.supplier_id, OLD.supplier_id), OLD.supplier_id);
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER trg_PO_company_count AFTER INSERT OR UPDATE OR DELETE ON purchase_order
  FOR EACH ROW EXECUTE FUNCTION trg_PO_company_count();
```
(Row-level fires per row on bulk writes; fine at this size. `NEW`/`OLD` are NULL on the wrong op; `IN` ignores a NULL.)

**#3**
```sql
-- name: ListUnits :many
SELECT u.id, ..., (COUNT(*) OVER ())::int AS total_count
FROM unit u JOIN part p ON p.id = u.part_id LEFT JOIN lot l ON l.id = u.lot_id
WHERE (sqlc.narg(id)::int IS NULL OR u.id = sqlc.narg(id)::int)
  AND (sqlc.narg(part_id)::int IS NULL OR u.part_id = sqlc.narg(part_id)::int)
  AND (sqlc.narg(lot_id)::int IS NULL OR u.lot_id = sqlc.narg(lot_id)::int)
ORDER BY u.created_at DESC, u.id DESC LIMIT sqlc.narg(n)::int;
```

## Cross-lane notes (<=5)
- The `COALESCE`-to-plain-Go-type habit (#2) shows up in every domain lane's SQL; the fix is schema-level, so it needs one owner, not ten.
- Trigger-count columns feed `arx_go/models/{part,supplier}.go` and `parts.go:220,678,742`, `suppliers.go:68,611`; dropping them (#1) touches the parts/suppliers handler lanes.
- `arx_go/utilities.go:147-149` data-integrity rows for FK-enforced columns go with #4.
- Many list queries are `SELECT ... ORDER BY` whole-table with client-side filtering (decided), so per-row correlated subqueries (#1) are on the same footing as the existing thumbnail subquery.
- Service-layer copy loops `out[i] = XRow(r)` (inventory.go and likely others) exist because sqlc generates a distinct row type per query; shared views or one query per shape (#3, #7) remove them.

## Incidental bugs (<=5)
- internal/reports/reports.sql:203-205: `p.default_supplier_id > 0` guards also hide orphans stored as 0; moot once #4 lands.
- SQL/form_row_history.sql:13: `DEFAULT CURRENT_USER` is the DB login, which would silently mislabel rows if a writer other than the trigger inserted; the trigger always supplies a value so no live impact.

## Tool triage
- S-gofix.txt has one hit: `errors.AsType` at internal/migrate/migrate.go:101 (#10); worth taking, mechanical.
- No golangci-lint hits in this lane (the lane is SQL plus one Go file).
- sqlc.yaml reviewed: overrides are minimal and consistent (int4->int, nullable int/timestamptz/date -> pointer, numeric -> decimal); nothing to cut. `sqlc.embed`/`sqlc.slice` would not help: queries are flat projections and there are no `IN (...)` list params; `sqlc.narg` is already used well and extends to #3.
- SQL/compose.yml, build_schema.sh: fine. build_schema.sh must list any new view file (#7) and `sqlc.yaml` the same.
