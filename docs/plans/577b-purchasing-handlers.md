# #577 part B: purchasing, supplier and contact handlers (B3#5, B3#6, B3#9, B3#12, B3#17)

Behavior-preserving refactor. Files: `arx_go/pos.go`, `arx_go/suppliers.go`, `arx_go/contacts.go`, `internal/purchasing/purchasing.go`, `internal/purchasing/purchasing.sql`, generated `internal/dbq`, tests. Does not touch `sourcing.go`, `mfg_parts.go`, `parts.go`, `record_write.go`, `attachments.go`, `build.go`, `pdfthumb.go`. No schema, seed or migration change. No new seed rows.

Work from current code: `inTx`, `errTxAbort`, `pathID`, `purchasing.POLine = dbq.ListPOLinesRow` and `purchasing.RFQGroupLine = dbq.ListRFQGroupLinesRow` already exist. `PO.SupplierID` is a plain `int` and `PO.ReceiverID` is `*int`.

## Current behavior that must be preserved

### B3#5 PO line parsing (`pos.go` 98-178, 602-614, 709-742)
`extractPolRows(form, prefix)` today:
- Scans every form key starting with `prefix+"["`. `pol` does not match `new_pol[...]`.
- Key shape is `prefix[<key>][<field>]`: `rest` after the prefix is cut at the first `"]["`. A key with no `"]["` (e.g. `pol[1]`, `pol[1`) is skipped. `<field>` is the remainder with one trailing `"]"` removed, so `pol[1][POLQty][0]` gives field `POLQty][0`.
- Any key of that shape creates a map entry for `<key>`, even when the field is unknown (`pol[5][Foo]=x`) or the value is empty. Such an entry is all-empty.
- Value is the first form value, `strings.TrimSpace`d. An empty value slice reads as `""`.
- Recognized fields: `POLItem`, `POLPNPartNumber`, `POLRev`, `POLDesc`, `VendorPN`, `POLQty`, `POLCost`, `POLPNID`.
- Keys are arbitrary strings: po_line ids for `pol`, and `0`, `1`, `a`, `b`, `IDX`, `dup0`... for `new_pol`.
- Map iteration is random, so line insert/update order is random today. Display order is unaffected (`ListPOLines` orders by line number).

`polRowToArgs` / `polLine` conversion:
- `LineNumber` is `strconv.Atoi(Item)`, and any error gives 0 (`"3.5"` and `"bad"` give 0, `"+3"` gives 3).
- `Qty` and `UnitCost` are `parseDecimal`; any error (empty, `bad`, exponent beyond `maxDecimalExponent` = 15) gives `decimal.Zero`.
- `PartID` is non-nil only when `POLPNID` is non-empty, `Atoi` succeeds and the value is > 0. `"0"`, `"-3"` and `"bad"` give nil. `"007"` gives 7.
- `PartNumberSnapshot`, `Description` and `VendorPartNumber` are the trimmed text. `RevisionSnapshot` is whatever `resolvePolRev` returns.
- `resolvePolRev(r, svc, formRev, pnidStr)`: non-empty form rev wins. Otherwise empty pnid gives `""`. Otherwise `Atoi` failure gives `""`. Otherwise `parts.GetPartRevision(id)`, with any error (unknown part, NULL revision) giving `""`. It is called inside the tx with the tx-backed `parts.Service`. With the typed parse, "pnid parses and is > 0" is exactly `PartID != nil`; ids <= 0 never exist in `part`, so the lookup result is the same.
- #543 (clear-on-retype) is browser-only (`data-typeahead-clear-field="POLPNID"`, pinned by `typeahead_static_test.go`). The server just receives a blank `POLPNID`, which gives `PartID` nil and no revision lookup. No server change.

Blank rows:
- `polRow.isBlank()` is true when all eight trimmed strings are empty. Unknown-field values do not count.
- Only `new_pol` rows are skipped when blank (POCreate and POUpdate). Existing `pol` rows are never skipped, so an existing row posted all-empty is written as zeros/empty strings.
- `PNID == "0"` (or `"bad"`) alone is not blank. The row is inserted with `PartID` nil, qty 0, cost 0.
- Whitespace-only fields collapse to blank (#639, `TestIntegration_POUpdate_BlankNewLineNotSaved`).
- Do not detect blank with `l == purchasing.POLine{}`. `parseDecimal` failure returns `decimal.Zero`, which has a non-nil `*big.Int`, so struct equality is false for a zero-valued parsed line. Blank must be tracked from the raw strings during the parse.

POUpdate sequence (order matters, keep):
1. `LockPOState`.
2. For each `delete_pol[]` value in order: `Atoi`, then `DeletePOLine`. An `Atoi` or delete error gives `"Error deleting PO line: "+err`.
3. For each existing row whose raw key is not in the delete set (string compare, so `delete_pol[]=07` does not suppress key `7`): `Atoi(key)`; on success set `l.ID` and `UpdatePOLine(poID, l)`. Failure gives `"Error updating PO line: "+err`. A row whose line was deleted by id but whose key spelling differs updates 0 rows with no error.
4. For each non-blank `new_pol` row: `CreatePOLine`. Failure gives `"Error adding PO line: "+err`.
5. `SumPOLines`, then total = sum + tax1 + shipping + misc. The three amounts are parsed from the form with `parseDecimal(fv(...))`: blank or invalid reads as 0. `poFromForm` already parses the same fields with `nullableDecimal(fv(...))` (blank or invalid gives nil), so `Tax1`/`ShippingCost`/`MiscCost` nil is the same as 0 in the total.
6. `UpdatePOHeader(num, total, poFromForm(r))`, then approval reset.

POCreate: after `CreatePO`, status event and `SetRFQGroup`, each non-blank `new_pol` row is revision-resolved, written with `CreatePOLine`, and `lineTotal += Qty*UnitCost` in Go (not `SumPOLines`). Total = lineTotal + tax + ship + misc, then `SetPOTotal`.

### B3#6 `po_edit.html` render sites (`h.render` already adds `CSRFToken`/`TestMode`)
Every site sets `"PO"` and `"ActiveTab": "pos"`. Differences:

| Site | POItems | DuplicateItems | IsNew | IsRFQ | other flags | SupplierContacts | ReceiverContacts | SectionTab | other |
|---|---|---|---|---|---|---|---|---|---|
| PONew | nil | none | true | none | `NoDefaultReceiver` | none (supplier 0) | from `applyPODefaults` | pos | none |
| RFQNew | nil | none | true | true | `NoDefaultReceiver` | none | from `applyPODefaults` | rfqs | none |
| POEdit | items | none | false | none | none | `contactsForSupplier(po.SupplierID)` | `contactsForSupplier(recID)` | `poSectionTab(po)` | `ActiveDetailTab: "edit"`, `NavBackURL`, `NavBackLabel` after `setNavContext` |
| PODuplicate | nil | items | true | none | `IsDuplicate`, `DuplicateFrom: num` | by supplier | by `recID` | pos | none |
| POStartRFQ | nil | items | true | true | `StartRFQFrom: num` | by supplier | by `recID` | rfqs | none |
| RFQAddSupplier | nil | items (cost 0, vendor PN "", lead nil) | true | true | `RFQGroupID`, `RFQAddFrom: num` | none (supplier blanked) | by `recID` (read before blanking; `ReceiverID` is not changed) | rfqs | none |

`recID` is `*po.ReceiverID` or 0; `contactsForSupplier` returns nil with no query for id <= 0. PONew/RFQNew/RFQAddSupplier have `SupplierID` 0 so a computed `SupplierContacts` is nil with no query. Template treats nil and missing keys the same (`range`, `if`, `len` guarded by `if`). Route budgets in `route_budget_test.go` (PO new 2, RFQ new 2, RFQ add supplier 3, PO edit 4, PO duplicate 4, PO start RFQ 4) must not change.

Clone clearing, identical in PODuplicate and POStartRFQ: `Number=""`, `DateOrdered`, `DateRequested`, `DateClosed`, `TotalCost` nil, `IsActive=true`, and `Status` `"draft"` (duplicate) or `"rfq"` (start RFQ). POStartRFQ also rejects a non-draft source before this (keep that check and message). RFQAddSupplier's clearing is different (supplier fields, contact id, number, total only) and stays inline.

### B3#12 supplier and contact edit renders
Supplier (`suppliers.go`), all with `ActiveTab: "suppliers"`, `ActiveDetailTab: "edit"`:

| Site | Supplier | IsNew | Contacts | Error | extra |
|---|---|---|---|---|---|
| SuppliersNew | zero value | true | nil | none | none |
| SuppliersCreate, name empty | `supplierFromForm(r)` | true | not set | "Supplier name is required" | none |
| SuppliersCreate, bad folder stub | form | true | not set | `validateFolderStub` message | none |
| SuppliersCreate, `CreateSupplier` fails | form | true | nil | "Error creating supplier: "+err | none |
| SupplierEdit | fetched supplier | false | `contactsForSupplier(s.ID)` | none | `NavBackURL`/`NavBackLabel` after `setNavContext` |
| SupplierUpdate, 3 error cases | form | false | `cs` | "Supplier name is required" / stub message / "Error saving supplier: "+err | none |

`SupplierUpdate` loads `cs := h.contactsForSupplier(r, id)` before validating (also on success). Keep that unchanged.

Contact (`contacts.go`), all with `ActiveTab: "suppliers"`, `SectionTab: "contacts"`:

| Site | Contact | IsNew | Error | extra |
|---|---|---|---|---|
| ContactsNew | zero value | true | none | none |
| ContactsCreate, name empty | `contactFromForm(r)` | true | "Contact name is required" | none |
| ContactsCreate, `Create` fails | form | true | "Error creating contact: "+err | none |
| ContactEdit | fetched | false | none | `NavBackURL`/`NavBackLabel` |
| ContactUpdate, 2 error cases | form | false | "Contact name is required" / "Error saving contact: "+err | none |

Pre-existing bug, fixed here (Resolved decision 2): the update error re-render builds the model from the form, so `Supplier.ID`/`Contact.ID` is 0 and the page shows form action and Cancel link `/supplier/0` / `/contact/0`. Quirk kept:  `contactFromForm` has no `CompanyID`, so a Create/Update error re-render loses the selected company.

### B3#17 quote numbering (`pos.go` 530-562)
Today, only when `rfq=1` and `rfq_group_id` is non-empty: `Atoi(rfq_group_id)` (error gives `"Error loading RFQ group: "+err`), `GetPONumber(groupID)` (the PO whose `id` = groupID; `sql.ErrNoRows` gives `"Error loading RFQ group: sql: no rows in result set"`), `CountRFQQuotes(groupID)` (count of POs with `rfq_group_id` = groupID; error gives `"Error counting RFQ quotes: "+err`), then `newNumber = rfqBaseNumber(anchorNum) + "R" + (count+1)`. All three run on the pool before `inTx`, outside any transaction or lock, and stay that way. A concurrent add can pick the same number; the unique constraint on `purchase_order.number` rejects the second. The first-quote and plain-PO branch (`NextPONumber`, optionally `+"R1"`) is unchanged.

## Changes

### 1. `internal/purchasing/purchasing.sql` (B3#17)
Delete queries `GetPONumber` and `CountRFQQuotes` (their only callers are the lines being replaced). Add after `NextPONumber`:

```sql
-- name: NextQuoteNumber :one
-- RFQ group group_id's anchor quote number (the PO whose id is group_id) and how many quotes the
-- group has; no row when no PO has that id. One read, outside any transaction like NextPONumber.
SELECT a.number,
       (SELECT COUNT(*) FROM purchase_order q WHERE q.rfq_group_id = a.id)::int AS quote_count
FROM purchase_order a
WHERE a.id = sqlc.arg(group_id)::int;
```

Equivalence to the two reads:

| Case | Today | New |
|---|---|---|
| No PO with id = group | `GetPONumber` `sql.ErrNoRows` (count never runs) | no row, `sql.ErrNoRows` |
| Anchor exists, quotes R1..Rn all present | base + `R(n+1)` | same `n` |
| Anchor exists, group has 0 members (`rfq_group_id` not pointing at itself) | base + `R1` | `quote_count` 0, base + `R1` |
| Gap (R1, R3 exist after R2 deleted; count 2) | base + `R3`, which collides with the existing number, insert fails on `UQ_purchase_order_number` | identical (count based, not max based) |

Run `sqlc generate` from the repo root and commit `internal/dbq`.

### 2. `internal/purchasing/purchasing.go` (B3#17)
- Remove `GetPONumber` and `CountRFQQuotes` service methods.
- Move the regexp here: `var rfqSuffixRE = regexp.MustCompile(`R\d+$`)` and exported `func RFQBaseNumber(number string) string` (same doc comment: `"1050R2" -> "1050"`). Add `fmt` and `regexp` imports.
- Add next to `NextPONumber`:

```go
// NextQuoteNumber returns the number for RFQ group groupID's next quote: the base of the group's
// anchor quote (the PO whose id is groupID) + "R" + (quote count + 1); sql.ErrNoRows when no PO
// has id groupID. Call it outside the quote's transaction, like NextPONumber.
func (s *Service) NextQuoteNumber(ctx context.Context, groupID int) (string, error) {
	r, err := s.q.NextQuoteNumber(ctx, groupID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%sR%d", RFQBaseNumber(r.Number), r.QuoteCount+1), nil
}
```

### 3. `arx_go/pos.go`

**B3#17.** Replace lines 530-548 (the group branch) with: `Atoi(rfqGroup)` (error: `"Error loading RFQ group: "+err`), then `newNumber, err = h.purchasing().NextQuoteNumber(r.Context(), groupID)` (error: `"Error loading RFQ group: "+err`). Delete `rfqSuffixRE` and `rfqBaseNumber`; callers (`groupRFQQuotes` line 329, `RFQConvert` line 2028) call `purchasing.RFQBaseNumber`. Remove the `regexp` import if nothing else uses it (nothing else in the file does).

**B3#5.** Delete `polRow`, `isBlank`, `extractPolRows`, `polRowToArgs`, `polLine`. Add:

```go
// polFormLine is one line of the PO edit form. Key is the text between the first brackets: the
// po_line id for "pol", a client-chosen index for "new_pol". Blank is true when all eight
// fields were empty after trimming. POLine.RevisionSnapshot holds the form's rev, unresolved.
type polFormLine struct {
	Key   string
	Blank bool
	purchasing.POLine
}

func poLinesFromForm(form url.Values, prefix string) []polFormLine
```

`poLinesFromForm` rules (all from the section above):
- One pass over `form`, same key matching and field cut as `extractPolRows`, building `map[string]*polFormLine`. A new entry starts with `Qty` and `UnitCost` set to `decimal.Zero` (what `parseDecimal` returned for `""` before).
- Per recognized field: trimmed value `val`. If `val != ""` then `Blank = false` (entries start `Blank = true`). Assign `LineNumber` (`Atoi`, error 0), `PartNumberSnapshot`, `RevisionSnapshot`, `Description`, `VendorPartNumber`, `Qty`/`UnitCost` (`parseDecimal`, error `decimal.Zero`), `PartID` (`Atoi` ok and > 0 gives `&n`, else nil). Unknown fields only create the entry.
- Return the entries as a slice sorted by key: shorter key first, then lexically (`slices.SortFunc` with `cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))` on the keys). This gives numeric order for `0..10`, `dup0..dup10` and po_line ids.

Rev resolution: change `resolvePolRev` to `(r *http.Request, svc *parts.Service, formRev string, partID *int) string` (form rev wins; `partID == nil` gives `""`; else `GetPartRevision(*partID)`, error gives `""`). Update its two test callers (below).

`POCreate` (inside the tx, replacing the `newRows` block and the tax/ship/misc parse):
```go
var lineTotal decimal.Decimal
for _, l := range poLinesFromForm(r.Form, "new_pol") {
	if l.Blank { continue }
	l.RevisionSnapshot = h.resolvePolRev(r, partsSvc, l.RevisionSnapshot, l.PartID)
	if err := pur.CreatePOLine(r.Context(), newID, l.POLine); err != nil { ...same abort... }
	lineTotal = lineTotal.Add(l.Qty.Mul(l.UnitCost))
}
totalCost := poTotal(lineTotal, po) // po is the poFromForm value already in scope
```
`POUpdate` (inside the tx): `po := poFromForm(r)` once at the top of the tx body. Single `delete_pol[]` loop that also records `deleteSet[idStr] = true` after each successful delete (replaces the second loop). Existing rows: `for _, l := range poLinesFromForm(r.Form, "pol")`, skip when `deleteSet[l.Key]`, `Atoi(l.Key)`, on success set `l.ID`, resolve the revision, `UpdatePOLine(poID, l.POLine)`; error text unchanged. (The revision lookup now only runs for a numeric key; a non-numeric key aborted anyway.) New rows: `for _, l := range poLinesFromForm(r.Form, "new_pol")`, skip `Blank`, resolve revision, `CreatePOLine` (drop the `if len(newRows) > 0` wrapper). Total: `poTotal(lineSum, po)`; pass `po` to `UpdatePOHeader`.

Add:
```go
// poTotal is the PO total: the line sum plus tax, shipping and misc (nil reads as 0).
func poTotal(lineSum decimal.Decimal, po purchasing.PO) decimal.Decimal {
	for _, d := range []*decimal.Decimal{po.Tax1, po.ShippingCost, po.MiscCost} {
		if d != nil { lineSum = lineSum.Add(*d) }
	}
	return lineSum
}
```
`POCreate` keeps summing lines in Go (not `SumPOLines`), so create behavior is unchanged.

**B3#6.** Add:
```go
// renderPOForm renders po_edit.html. po supplies SupplierContacts (by po.SupplierID) and, unless
// extra has a "ReceiverContacts" key, ReceiverContacts (by po.ReceiverID). extra holds what
// differs per page and wins over the defaults. ActiveTab is always "pos".
func (h *Handler) renderPOForm(w http.ResponseWriter, r *http.Request, po purchasing.PO, extra map[string]any)

// blankForClone returns po with its number, dates and total cleared and the given status, active.
func blankForClone(po purchasing.PO, status string) purchasing.PO

// derefOr0 returns *p, or 0 for nil.
func derefOr0(p *int) int
```
The six handlers pass only their per-page `extra`, taken from the table above (`POItems` is passed only by POEdit; the `"POItems": nil` entries are dropped; PONew/RFQNew pass `ReceiverContacts` from `applyPODefaults` so no extra query). PODuplicate/POStartRFQ use `blankForClone(source, "draft"/"rfq")`. RFQAddSupplier keeps its own clearing. POEdit keeps `setNavContext`/`navBack` and passes `NavBackURL`/`NavBackLabel` in `extra`.

**B3#9.** Delete `rfqScanLine`. `buildRFQGrid(lines []purchasing.RFQGroupLine)` maps: `Number`, `SupplierName`, `SupplierID: &ln.SupplierID`, `Status`, `TotalCost` (was `Total`), `PolID != nil` (was `HasLine`), `*PolID` (was `POLID`), `PartNumber`, `Revision` (was `Rev`), `Description`, `Qty`, `UnitCost` (was `Cost`), `LeadTimeDays` (was `LeadDays`). In `RFQCompare` drop the conversion loop: `var lines []purchasing.RFQGroupLine`, and when `Atoi(group)` succeeds, `lines, err = h.purchasing().ListRFQGroupLines(...)` (error message unchanged).

### 4. `arx_go/suppliers.go` and `arx_go/contacts.go` (B3#12)
```go
func (h *Handler) renderSupplierEdit(w http.ResponseWriter, r *http.Request, s purchasing.Supplier, isNew bool, cs []contacts.Contact, msg string, extra map[string]any)
func validateSupplier(r *http.Request) error // "Supplier name is required", then validateFolderStub(fv(r, "supplier_code"))

func (h *Handler) renderContactEdit(w http.ResponseWriter, r *http.Request, c contacts.Contact, isNew bool, msg string, extra map[string]any)
func validateContact(r *http.Request) error // "Contact name is required"
```
- Page map: `Supplier`/`Contact`, `IsNew`, `Contacts` (supplier only), `ActiveTab`, `ActiveDetailTab` (supplier only) or `SectionTab: "contacts"` (contact), plus `Error` only when `msg != ""`, plus `extra`.
- `SuppliersNew`, `SupplierEdit` (`extra` = nav back keys), `SuppliersCreate` (validate, create, error), `SupplierUpdate` (keeps its `cs` load before validation), and the contact equivalents each become validate, write, redirect, using these. Error strings stay as in the tables above. `SuppliersCreate` passes `cs` nil; the error-on-create case previously set `Contacts: nil` explicitly, the others omitted it; rendered output is identical.
- `intPtrOrNil` and `atoiOrZero` stay in `suppliers.go`.
- `/0` fix: in `SupplierUpdate` and `ContactUpdate`, set the path id on the form-built model (`s.ID = id` / `c.ID = id`) before every error-path `renderSupplierEdit`/`renderContactEdit` call, so the form action and Cancel link read `/supplier/<id>` / `/contact/<id>`.

### 5. Test file edits forced by the refactor
- `arx_go/handlers_test.go`: remove `TestPolRowToArgs` and `TestExtractPolRows`; replaced by the unit test in section "Characterization tests" (A). Remove the `url` import only if nothing else in the file uses it (it is used at line 146 inside the test being removed; check the rest of the file).
- `arx_go/pos_test.go`: `TestRFQBaseNumber` moves to `internal/purchasing/lifecycle_test.go`'s package as a new `internal/purchasing/rfq_test.go` calling `RFQBaseNumber` (same cases). `TestBuildRFQGrid` fixtures become `purchasing.RFQGroupLine{... TotalCost, PolID: &n, PartNumber, UnitCost ...}`; a line without `PolID` replaces `HasLine: false`. Assertions unchanged. `TestBuildRFQGridEmpty` unchanged.
- Rename `rfqBaseNumber` to `purchasing.RFQBaseNumber` at `po_reads_integration_test.go:426`, `rfq_integration_test.go:593,683`, `tx_boundaries_integration_test.go:434,466`.
- `po_reads_integration_test.go` `TestIntegration_POReads_ResolvePolRev`: table column `pnid` becomes `*int` (nil for the `""` case, `&f.P1`, `&f.P2`, `&unknown`). The `"abc"` row is dropped because the parser now maps it to nil before this function (the `""` row covers nil). `slim_queries_integration_test.go:83`: pass `&f.P1`.
- `po_writes_integration_test.go:486` comment: replace `extractPolRows trims each field` with `poLinesFromForm trims each field`.
- `CHANGELOG.md`: add one `### Changed` line for #577 (internal refactor, no user-visible change) to the version entry that this PR's part A already uses.

## Test plan

### 1. Coverage audit (existing)
Run from repo root: unit `go test ./...`; integration against the local container per CLAUDE.md.

- Line parsing: `handlers_test.go` `TestPolRowToArgs`, `TestExtractPolRows` (basic cases only; removed with the old code). Integration: `po_writes_integration_test.go` `TestIntegration_POWrites_Create` (blank new line skipped, revision fallback, freeform line, total with tax/ship/misc), `TestIntegration_POWrites_Update` (update, delete, hijack of another PO's line by id, new line, blank new line, total, approval reset, `Error loading PO`, `Error deleting PO line`, rollback), `TestIntegration_POUpdate_BlankNewLineNotSaved` (#639), `tx_pool_during_tx_integration_test.go` `TestIntegration_PoolDuringTx_POCreate`/`_POUpdate` (revision fallback, one connection), `po_reads_integration_test.go` `TestIntegration_POReads_ResolvePolRev`, `slim_queries_integration_test.go` `TestIntegration_SlimQueries_ResolvePolRev`, `po_state_locks_integration_test.go` `TestIntegration_POUpdate_ApprovalRaceStillReset`, `typeahead_static_test.go` (the #543 clear-field wiring).
- PO edit pages: `route_budget_test.go` rows PO new, RFQ new, RFQ add supplier, PO edit, PO duplicate, PO start RFQ (status 200, query-count budget, a few substrings; PO start RFQ expects no substring), `rfq_integration_test.go` `TestIntegration_RFQNew_RendersRFQForm`, `TestIntegration_RFQAddSupplier_ClonesLinesBlanksSupplier`, `po_reads_integration_test.go` `TestIntegration_POReads_ApplyPODefaults`, `templates_parse_test.go` (po_edit render with fixed maps), `typeahead_static_test.go`, `filter_help_test.go`. Nothing asserts PODuplicate or POStartRFQ body content, or the contact lists, breadcrumbs or hidden fields of any of the six.
- Quote numbering: `po_writes_integration_test.go` `TestIntegration_POWrites_CreateRFQ` (first quote `<n>R1`, second `R2`, non-numeric group `Error loading RFQ group`). Not covered: unknown group id, third quote, gap.
- `buildRFQGrid`/`RFQCompare`: `pos_test.go` `TestBuildRFQGrid`, `TestBuildRFQGridEmpty`, `po_reads_integration_test.go` `TestIntegration_POReads_RFQCompare`, `rfq_integration_test.go` `TestIntegration_RFQCompare_BuildsGridWithBestMarkers`, `route_budget_test.go` RFQ compare.
- Supplier/contact: `suppliers_integration_test.go` `TestIntegration_SuppliersNew`, `_SupplierEdit`, `_SupplierUpdate`, `_SupplierUpdate_MissingName`, `_SupplierUpdate_InvalidFolderStub`; `contacts_integration_test.go` `TestIntegration_ContactsNew`, `_ContactEdit`, `_ContactUpdate`, `_ContactUpdate_MissingName`; `smoke_post_test.go` (SuppliersCreate, ContactsCreate success); `nonparts_request_test.go` (bad id pages). Not covered: SuppliersCreate/ContactsCreate validation and DB-error re-renders, SupplierUpdate/ContactUpdate DB-error re-renders, what the re-rendered page contains beyond the message.

### 2. Characterization tests (new; all must pass on unchanged code)

**A. `arx_go/pol_form_test.go` (new, unit, no build tag).** `TestPolLinesFromFormCharacterization`. Define a test-local adapter `parsePolLines(form url.Values, prefix string) map[string]struct{ Blank bool; Line purchasing.POLine }` built on the current chain (`extractPolRows` + `isBlank` + `polLine(row, row.Rev)`); in the refactor commit only the adapter body changes (to `poLinesFromForm`), the cases and assertions stay. Cases (compare `Qty`/`UnitCost` with `.Equal`):
1. All eight fields set, with `"  5  "` qty: typed values, trimmed.
2. All eight empty strings: `Blank`, line number 0, qty/cost zero, `PartID` nil.
3. All eight whitespace-only: `Blank`.
4. Only `POLPNID=0`: not blank, `PartID` nil.
5. `bad` in item, qty, cost, pnid: not blank, all zero/nil.
6. `POLPNID` of `-3` (nil), `007` (7), `+7` (7); `POLItem` `3.5` (0), `+3` (3); qty `1e2` (100), qty `1e20` (zero, exponent out of range).
7. Unknown field only (`pol[5][Foo]=x`): entry exists, blank, zero values. Quirk, kept (an existing row like this is written as zeros by POUpdate).
8. Keys `pol[1]`, `pol[1`, `polx[1][POLQty]`, `new_pol[1][POLQty]` (when parsing `pol`): no entry.
9. `pol[1][POLQty][0]=9`: entry `1` exists, blank, qty zero.
10. Two values for one key: first wins. Empty value slice: entry exists, blank.
11. Non-numeric keys (`dup0`, `a`) are separate entries; two keys do not bleed fields into each other.

**B. `arx_go/po_writes_integration_test.go` (integration, additions).**
- `TestIntegration_POUpdate_LineFormEdges` (throwaway PO from `seedThrowawayPO`, lines via `seedPOLine`): (a) an existing `pol[<id>]` row posted all-empty is not skipped, the line becomes qty 0, cost 0, description ""; (b) `delete_pol[]` of `"0<id>"` (leading zero) deletes the line while `pol[<id>]` is also posted and no error is shown (pins the string-key delete set); (c) `pol[abc][POLQty]=1` renders `Error updating PO line` and nothing changes; (d) new row with only `POLPNID=0` inserts one zero line with `part_id` NULL; (e) new row with `POLPNID=2147483000` (no such part) renders `Error adding PO line` and rolls back the other new rows; (f) `tax1=abc`, `shipping_cost= 2 ` gives total = line sum + 2 and header `tax1` NULL.
- `TestIntegration_POCreate_LineFormEdges`: new row with `POLCost=x` and `POLQty=2` (cost 0, total 0), `POLItem=3.5` (line number 0), tax `abc` ignored in the total.
- `TestIntegration_POWrites_CreateRFQ_QuoteNumbering`: three quotes in one group give `nR1`, `nR2`, `nR3` (third is new coverage); `rfq_group_id` of a nonexistent PO id (`2147483000`) renders `Error loading RFQ group` and creates no PO; with R1, R2, R3 present, delete R2 with `cleanupPO`, then add a quote to the group: the body contains `Error creating PO` (count 2 gives `R3`, already taken). **Knowingly locks in a bug** (count-based numbering collides after a gap); the refactor keeps it.

**C. `arx_go/po_edit_render_integration_test.go` (new, integration).** `TestIntegration_POEditPages_Render`, one subtest per handler, seed rows only (POs 5001 draft, 5002 open with supplier 1002/contact Bob Lee 2003 and receiver 1003/contact Pat Dock 2005, RFQ 5010R1 in group 5010). Request user via `ctxUserKey` as in `TestIntegration_POReads_ApplyPODefaults`. Per case assert status 200 and these markers (strings taken from `templates/pos/po_edit.html` and `shared/partials.html`; if one does not hold on unchanged code, adjust the test to what unchanged code renders, never the handler):
- PONew (user with `DefaultPOReceiverID` 1003, `DefaultPOContactID` 2005): breadcrumb `New PO` under `href="/pos">POs`; form `action="/pos"`; no `name="rfq"`; `value="Global Distribution"` in `receiver_name`; receiver select has `value="Pat Dock"` and `selected`; supplier select has no `data-cnid=`; `date_ordered` has a `YYYY-MM-DD` value; no "No default PO receiver set". Second subtest, user with no defaults: contains "No default PO receiver set".
- RFQNew: `href="/rfqs">RFQs`, `New RFQ`, `<input type="hidden" name="rfq" value="1">`, no `name="rfq_group_id"`, `Create RFQ`, `date_ordered` value empty.
- POEdit 5002: `PO #5002` active crumb, `action="/po/5002"`, `name="pol[5502][POLItem]"` and `pol[5503]`, supplier select `data-cnid="2003"`, receiver select `data-cnid="2005"`, detail tab link `href="/po/5002/edit"`, `Save Changes`, no `new_pol[dup`.
- PODuplicate 5002: crumbs `PO #5002` and `Copy`, `Duplicating from PO #5002`, `action="/pos"`, `new_pol[dup0]` and `new_pol[dup1]`, no `pol[5502]`, `date_ordered`/`date_requested`/`date_closed` values empty, supplier `value="1002"`, contact options as in POEdit, `Create PO`, cancel link `/po/5002`.
- POStartRFQ 5001: `href="/rfqs">RFQs`, `Start RFQ`, `Starting an RFQ from PO #5001`, `name="rfq" value="1"`, no `rfq_group_id`, `new_pol[dup0][POLPNPartNumber]` value `RAW-1001`, supplier `value="1001"`, `Create RFQ`. Also POStartRFQ on 5002 (open) renders `Only a draft PO can be used to start an RFQ.`
- RFQAddSupplier 5010R1: crumb `RFQ #5010R1` and `Add Supplier Quote`, `name="rfq_group_id" value="5010"`, `name="rfq" value="1"`, supplier_id input value empty, `new_pol[dup0][VendorPN]" value=""`, `new_pol[dup0][POLCost]" value="0"`, `new_pol[dup0][POLQty]" value="500"`, receiver select `data-cnid="2005"`, no supplier `data-cnid=`.

**D. Supplier and contact re-renders (integration, additions).** All assert status 200, the message, no redirect, and the markers below.
- `suppliers_integration_test.go`: `TestIntegration_SuppliersCreate_Errors`: name empty, folder stub `a/b`, and duplicate name `Acme Fasteners` (DB error, `Error creating supplier:`); each shows `action="/suppliers"`, `Create Vendor`, the posted name echoed. `TestIntegration_SupplierUpdate_DBError`: a throwaway supplier renamed to `Acme Fasteners` shows `Error saving supplier:`, `Save Changes`, the supplier's contacts list still rendered (`cs`), the DB row unchanged. The form-action assertion lives in the red test below, not here. Existing tests are not edited.
- `contacts_integration_test.go`: `TestIntegration_ContactsCreate_Errors`: name empty, and `CNSUID=999999999` (FK error, `Error creating contact:`), `action="/contacts"`, `Create Contact`, name echoed. `TestIntegration_ContactUpdate_DBError`: throwaway contact (`seedContact`) updated with `CNSUID=999999999` shows `Error saving contact:`, `Save Changes`, row unchanged. The form-action assertion lives in the red test below.

### 3. Red tests
- `suppliers_integration_test.go` `TestIntegration_SupplierUpdate_ErrorKeepsID`: for the missing-name, bad-folder-stub and DB-error cases of `SupplierUpdate` on a throwaway supplier, the re-rendered page contains `action="/supplier/<id>"` and the Cancel link `href="/supplier/<id>"`, and does not contain `/supplier/0`. Fails today because the form-built model has ID 0.
- `contacts_integration_test.go` `TestIntegration_ContactUpdate_ErrorKeepsID`: same for `ContactUpdate` (missing name, DB error): `action="/contact/<id>"`, Cancel `href="/contact/<id>"`, no `/contact/0`. Fails today for the same reason.

Everything else is behavior-preserving. `NextQuoteNumber`'s single query is not observable through behavior. The only new behavior-adjacent checks are the unit test for `RFQBaseNumber` (moved, same cases) and the `buildRFQGrid` fixtures conversion.

### 4. Manual-only
- Create a PO with several lines, edit it (change, delete, add lines), duplicate it, start an RFQ from a draft: each page opens and saves as before.
- RFQ: add a second and third supplier quote from an RFQ page; open the compare grid and check the lowest-price markers.
- New vendor and new contact forms: submit with a blank name, see the message and the entered values kept.

## Verification
1. `sqlc generate`, then `go build ./... && go vet ./... && go test ./...`.
2. Local container integration run per CLAUDE.md (`ARX_TEST_DSN` against the container, restart `db` between runs).
3. `rg "extractPolRows|polRowToArgs|polRow|rfqScanLine|rfqBaseNumber|GetPONumber|CountRFQQuotes" arx_go internal` returns nothing outside `internal/dbq` history.

## Resolved decisions
1. Line order: `poLinesFromForm` returns entries sorted by key length, then lexically (spec in section 3).
2. `/0` form action: fixed in this refactor. `SupplierUpdate`/`ContactUpdate` set the path id on the form-built model before error re-renders; red tests pin the corrected action (section 4 and Red tests). The CHANGELOG entry gets a `### Fixed` line for it.
3. Error messages: accepted. Both quote-number lookup failures read `"Error loading RFQ group: ..."`; `"Error counting RFQ quotes"` is removed.
4. `rfqBaseNumber` moves to `purchasing.RFQBaseNumber`; update the 7 call sites listed in section 5.
