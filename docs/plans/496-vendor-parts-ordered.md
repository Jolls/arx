# #496 Vendor page: Parts Ordered detail tab

Branch: `feature/496-vendor-parts-ordered`. No schema change, no migration, no seed change.

## Resolved decisions (confirmed by the user)

- RFQ quote lines are included.
- Newest PO first: `date_ordered DESC` (undated first), then `po.id DESC`.
- Internal PN is `po_line.part_number_snapshot`.
- Empty state: `data-empty-message` attribute handled by `renderRows`.

## Implementation

### 1. Query: `internal/purchasing/purchasing.sql`

Add after `ListSupplierPOs`:

```sql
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
```

Run `sqlc generate` from the repo root; commit `internal/dbq`.

### 2. Service: `internal/purchasing/purchasing.go`

Next to `ListSupplierPOs`, add a `SupplierPOLine` struct and `ListSupplierPOLines(ctx context.Context, supplierID int) ([]SupplierPOLine, error)`, mapping the generated rows one to one. Fields: `Number, Status string; DateOrdered, DateClosed *time.Time; LineNumber int; PartID *int; PartNumber, VendorPN, Description string; Qty, UnitCost decimal.Decimal`.

### 3. Handlers: `arx_go/suppliers.go`

Add after `SupplierPOs`:

- `SupplierPartsOrdered`: `fetchSupplier`, `setNavContext`, `navBack` as in `SupplierPOs`; no line query. Render `suppliers/supplier_parts_ordered.html` with `Supplier`, `ActiveTab: "suppliers"`, `ActiveDetailTab: "parts-ordered"`, `NavBackURL`, `NavBackLabel`, `TestMode`.
- `SupplierPOLineRows`: `strconv.Atoi(r.PathValue("id"))`, `http.NotFound` on error; call `h.purchasing().ListSupplierPOLines`; on error `serverError(w, "database error", err)`; `writeJSON` a slice made with `make([]row, len(lines))` (so no lines gives `[]`); log `[rows] supplier po lines: %d rows in %v`.

Row type, in this form (`isoDate` is in `pos.go`):

```go
type row struct {
	PO       string          `json:"po"`
	Status   string          `json:"status"`
	Ordered  string          `json:"ordered"`
	Closed   string          `json:"closed"`
	Line     int             `json:"line"`
	PartID   *int            `json:"partId"`
	PN       string          `json:"pn"`
	VendorPN string          `json:"vendorPn"`
	Desc     string          `json:"desc"`
	Qty      decimal.Decimal `json:"qty"`
	Cost     decimal.Decimal `json:"cost"`
}
```

Add the `github.com/shopspring/decimal` import.

### 4. Routes: `arx_go/main.go`

- After `/supplier/{id}/pos`: `b.handle(http.MethodGet, "/supplier/{id}/parts-ordered", withAuth, h.SupplierPartsOrdered)`
- After `/api/suppliers/rows`: `b.handle(http.MethodGet, "/api/supplier/{id}/po-lines/rows", withAuth, h.SupplierPOLineRows)`

### 5. `arx_go/static/shared/app.js`

Add to `ROW_BUILDER_PATTERNS`:

```js
{
    // /api/supplier/{id}/po-lines/rows (#496). qty/cost cell text has fixed decimals
    // so the numeric-collation sort orders decimals correctly.
    test: /\/api\/supplier\/\d+\/po-lines\/rows$/,
    build: r => `<tr>
        <td><a href="/po/${escHtml(r.po)}" class="part-number-link" data-popout-url="/popout/po/${encodeURIComponent(r.po)}">${escHtml(r.po)}</a></td>
        <td>${r.line}</td>
        <td>${r.partId ? `<a href="/part/${r.partId}" class="part-number-link" data-popout-url="/popout/part/${r.partId}/where-used">${escHtml(r.pn)}</a>` : escHtml(r.pn)}</td>
        <td>${escHtml(r.vendorPn)}</td>
        <td>${escHtml(r.desc)}</td>
        <td class="text-end">${r.qty.toFixed(2)}</td>
        <td class="text-end">$${r.cost.toFixed(4)}</td>
        <td>${r.ordered || '—'}</td>
        <td>${r.closed || '—'}</td>
        <td>${PO_STATUS_BADGES[r.status] || `<span class="badge bg-secondary">${escHtml(r.status)}</span>`}</td>
    </tr>`,
    cellText: r => [r.po, String(r.line), r.pn, r.vendorPn, r.desc, r.qty.toFixed(2), r.cost.toFixed(4), r.ordered, r.closed, r.status],
},
```

In `renderRows`, replace the `tbody.innerHTML = ...` line with:

```js
const emptyMessage = activeTable && activeTable.dataset.emptyMessage;
tbody.innerHTML = emptyMessage && allRows.length === 0
    ? `<tr><td colspan="${activeTable.querySelectorAll('thead tr:first-child th').length}" class="no-results">${escHtml(emptyMessage)}</td></tr>`
    : rowsToShow.slice(start, end).map(r => r._html).join('');
```

### 6. Filter row: `arx_go/filter_cols.go`

Add to `filterRows`:

```go
"supplier_parts_ordered": {ftext("col-po"), ftext("col-line"), ftext("col-pn"), ftext("col-vpn"), ftext("col-desc"),
	ftext("col-qty"), ftext("col-cost"), fdate("col-ordered"), fdate("col-closed"),
	fselect("col-status", fopts("", "All", "rfq", "RFQ", "draft", "Draft", "open", "Open", "sent", "Sent",
		"partially_received", "Partially Received", "closed", "Closed", "cancelled", "Cancelled")...)},
```

### 7. New template: `arx_go/templates/suppliers/supplier_parts_ordered.html`

Picked up automatically by `parseTemplates`. Structure:

- `{{define "content"}}`, breadcrumb and `{{template "supplier_detail_tabs" .}}` copied from `supplier_pos.html`.
- Table, pagination `<nav>` and "Total matching" paragraph copied from `templates/pos/pos.html`. No Export CSV button, no other toolbar.
- `<table class="table table-bordered table-hover table-sm" id="supplier-parts-ordered-table" data-rows-url="/api/supplier/{{.Supplier.ID}}/po-lines/rows" data-empty-message="No purchase order lines found for this vendor.">`
- `<colgroup>` with 10 `<col>`; header row `table-dark`; `{{template "filter_row" (filterRow "supplier_parts_ordered")}}`; Loading row with `colspan="10"`.

| data-col | Header | Extra |
|---|---|---|
| col-po | PO # | |
| col-line | Line # | |
| col-pn | Internal PN | |
| col-vpn | Vendor PN | |
| col-desc | Description | `{{template "filter_help_btn"}}` |
| col-qty | Qty | `class="text-end"` |
| col-cost | Unit Cost | `class="text-end"` |
| col-ordered | Date Ordered | |
| col-closed | Date Closed | |
| col-status | PO Status | |

### 8. Detail tab: `arx_go/templates/shared/partials.html`

In `supplier_detail_tabs`, directly after the Order History link:

```html
<a href="/supplier/{{.Supplier.ID}}/parts-ordered" class="detail-tab{{if eq .ActiveDetailTab "parts-ordered"}} active{{end}}">Parts Ordered</a>
```

`popouts.html` lists no vendor tabs; no change there.

### 9. `CHANGELOG.md`

New top entry (use the next patch number and the commit date):

```
## [0.8.123] - YYYY-MM-DD
### Added
- Vendor page has a Parts Ordered detail tab listing every PO line for the vendor, with column sorting, filtering and pagination ([#496](https://github.com/Jolls/arx/issues/496))
```

## Order of work

1. Add characterization tests; run on unchanged code; all pass.
2. Add handler stubs and red tests; run; each fails on an assertion.
3. Implement steps 1-8; verify: `go build ./...`, `go vet ./...`, `go test ./...`.
4. Run integration tests on the local container: `docker compose -f SQL/compose.yml up -d --wait db`, then `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration ./arx_go/...`, then `docker compose -f SQL/compose.yml down`.
5. Step 9, then the CLAUDE.md pre-commit sequence.

## Test plan

### 1. Coverage audit

| File | Test | Covers | Change needed |
|---|---|---|---|
| `suppliers_sqlc_integration_test.go` | `TestIntegration_SupplierSQLC_POs` | Order History unchanged: all POs, order, total | none |
| `route_budget_test.go` | `TestRouteBudgetsCoverAllGETRoutes`, `TestRouteBudgetTargetsMatchPatterns` | every GET route budgeted | add rows `row("supplier parts ordered", "/supplier/{id}/parts-ordered", h.SupplierPartsOrdered, "/supplier/1001/parts-ordered", "Acme Fasteners", 1)` and `row("supplier PO line rows", "/api/supplier/{id}/po-lines/rows", h.SupplierPOLineRows, "/api/supplier/1001/po-lines/rows", "ACME-AL6061", 1)` |
| `integration_test.go` | `TestIntegration_RouteRoundTrips` | budgets measured live | covered by the rows above |
| `filter_help_test.go` | `TestFilterHelp_EveryFilterRowHasHelpButton` | help button on every filter row | count 14 to 15 |
| `filter_table_char_test.go` | `TestFilterTable_ExistingTablesStructure` | table markup, pagination, record count | see red tests |
| `filter_row_test.go` | `TestFilterRow_NoDuplicatedMarkup` | filter markup only in layout | none |
| `templates_parse_test.go` | `TestParseTemplates`, `TestCoreTemplatesParse` | new template parses | none |
| `export_csv_test.go` | `TestExportCSV_*` | `exportCSV` unaffected | none |
| `filter_terms_test.go` | filter-term cases | filter matching | none |

### 2. Characterization tests (pass on unchanged code)

New file `arx_go/supplier_parts_ordered_test.go`:

- `TestSupplierDetailTabs_ExistingLinks`: render `layout:suppliers/supplier_pos.html` (data: `coreLayoutFakeData` with `ActiveTab: "suppliers"`, `ActiveDetailTab: "pos"`, `Supplier: models.Supplier{ID: 7, Name: "V"}`). Asserts the hrefs `/supplier/7`, `/parts`, `/pos`, `/attachments`, `/folder`, `/edit` appear in that order and only Order History has `active`.
- `TestRenderRows_NoRowsWithoutEmptyMessage`: node driver (skip if `node` missing, as `runExportCSV` does) using `jsFunc(t, src, "renderRows")`, with stubbed `document`, `window`, `colOrder = null`, `applyTruncationTooltips`, `ROWS_PER_PAGE`, `currentPage`, `allRows = []`, `escHtml`, and `activeTable` having an empty `dataset`. Asserts `tbody.innerHTML === ""` and pagination info is `No results`.

### 3. Red tests

Compile stubs (replaced in step 3 of implementation), in `suppliers.go`: `SupplierPartsOrdered` and `SupplierPOLineRows`, each `http.NotFound(w, r)`.

Unit, in `arx_go/supplier_parts_ordered_test.go`:

| Test | Asserts | Fails today because |
|---|---|---|
| `TestSupplierDetailTabs_PartsOrdered` | Parts Ordered link to `/supplier/7/parts-ordered` sits between Order History and Attachments | no link |
| `TestSupplierPartsOrderedRoutes` | `buildRouter(testHandlerWithDB())` routes include both new GET patterns | not registered |
| `TestSupplierPartsOrderedTemplate` | template key exists; output has `data-rows-url="/api/supplier/7/po-lines/rows"`, `data-empty-message`, the 10 headers in order, pagination nav | template key is nil |
| `TestSupplierPOLineRowBuilder` | node: evaluate `src[:strings.Index(src, "\nfunction compileGlob(")]`, call `resolveRowConfig`. Linked row: PO link, part link, `5.00`, `$1.2500`, Draft badge. `partId: null` row: PN text, no `/part/` href. Cancelled badge. Null-date dash. `cellText` has 10 entries with `qty` `5.00` and cost `1.2500` | `resolveRowConfig` returns null (assert non-null first) |
| `TestRenderRows_EmptyMessage` | same driver, `dataset.emptyMessage` set: tbody contains the message and `colspan="10"`; with non-empty `allRows` but empty `rowsToShow`, tbody is `""` | message never rendered |

In `filter_table_char_test.go`: add `{"supplier_parts_ordered", "layout:suppliers/supplier_parts_ordered.html", map[string]any{"ActiveTab": "suppliers", "Supplier": models.Supplier{ID: 7, Name: "V"}}}`. Fails today on the "not parsed" assertion. After step 7, create the golden with `UPDATE_GOLDEN=1 go test -run TestFilterTable_ExistingTablesStructure ./arx_go`; only `testdata/filter_table/supplier_parts_ordered.html` may be new, with no other golden diff.

Integration, new file `arx_go/supplier_parts_ordered_integration_test.go` (`//go:build integration`). The test creates its own fixtures with `smokeUniq`/`smokeExec` and cleans them up: two companies V and W, one part, and these POs:

| PO | Company | date_ordered | status | Lines |
|---|---|---|---|---|
| A | V | 2026-01-10, date_closed 2026-01-20 | closed | line 2 inserted first, then line 1; same part on both |
| B | V | 2026-02-01 | cancelled | one non-catalog line (`part_id` NULL) |
| C | V | NULL | draft | one line, NULL description and vendor PN |
| R | V | 2025-12-01 | rfq, `rfq_group_id` set | one line |
| E | V | 2026-03-01 | open | none |
| X | W | 2026-04-01 | open | one line |

| Test | Asserts | Fails today because |
|---|---|---|
| `TestIntegration_SupplierPOLineRows` | status 200 (`t.Errorf`, then return); rows exactly C/1, B/1, A/1, A/2, R/1; no E, no X; every JSON field including blank strings, null `partId`, ISO dates | stub returns 404 |
| `TestIntegration_SupplierPOLineRows_Empty` | a company with no POs returns body `[]` | stub returns 404 |
| `TestIntegration_SupplierPartsOrderedPage` | status 200; body has vendor name, active Parts Ordered tab, rows URL, empty-message attribute | stub returns 404 |

Use `t.Errorf` for the status check (not `assertStatus` message alone) so the failure is an assertion. Set path values with `withID`.

No new seed rows and no reseed: budget rows use existing vendor 1001 lines.

### 4. Manual only

- Open a vendor: Parts Ordered sits next to Order History; Order History looks as before.
- Click each column header: sorts across all pages; Qty and Unit Cost sort numerically.
- Filter text, both date ranges and PO Status: results and "Total matching" cover all pages.
- Vendor with more than 30 lines: Previous/Next and page info work.
- Draft and cancelled lines show badges; non-catalog line (vendor 1002, PO 5009 in seed data) has no part link.
- PO # and Internal PN links and hover popouts work.
- Vendor with no PO lines shows the empty-state message.
- Column resize and reorder persist across two vendors.
- Back button restores filters, sort and page.
