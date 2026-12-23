# Finding ledger: code review 2026-12-11

The final status of every lane finding of the [#505 epic](https://github.com/Jolls/arx/issues/505), as of
`main` at 7e49ac4 (2026-12-22). The recommendation-level status (R1–R10) is in the epic's closing
comments; this ledger works at the level of single findings. `ARCH.md` has no findings of its own; its
recommendations became R1–R10.

**How it was built.** A finding is **Done** when a closed issue covers it and its PR didn't report
skipping it. The findings still open on 2026-12-20 went to follow-up issues, and were checked against
the code again when those closed.

## Summary
| Status | Count | Meaning |
|---|---|---|
| Done | 152 | Fixed by the epic or its follow-up issues |
| Declined | 2 | S#7, S#8: looked at in [#583](https://github.com/Jolls/arx/issues/583) and not worth doing |
| Rejected | 2 | B2#16, B6#13, per the report |
| Ongoing | 1 | F2#5: inline styles go when a file is touched (R8 convention) |

## Follow-up issues
The 49 findings that no child issue covered, filed as one issue per group. All are closed.

| Group | Issue | PRs | Findings |
|---|---|---|---|
| <a id="g1"></a>G1 Purchasing and sourcing form handlers | [#577](https://github.com/Jolls/arx/issues/577) | [#589](https://github.com/Jolls/arx/issues/589) | B1#5, B1#7, B3#5, B3#6, B3#9, B3#12, B3#17 |
| <a id="g2"></a>G2 Attachment and file handlers | [#578](https://github.com/Jolls/arx/issues/578) | [#589](https://github.com/Jolls/arx/issues/589) | B2#4, B2#5, B2#15, B2#18, B2#20 |
| <a id="g3"></a>G3 Remaining domain moves | [#579](https://github.com/Jolls/arx/issues/579) | [#591](https://github.com/Jolls/arx/issues/591), [#592](https://github.com/Jolls/arx/issues/592) | B1#10, B2#6, B2#11, B2#12, B5#6 |
| <a id="g4"></a>G4 Go idioms | [#580](https://github.com/Jolls/arx/issues/580) | [#585](https://github.com/Jolls/arx/issues/585) | B1#13, B1#15, B2#17, B5#7, B5#9, B5#10, B5#11, B5#12, B5#14, B6#15, B6#19, S#10 |
| <a id="g5"></a>G5 Config and infrastructure | [#581](https://github.com/Jolls/arx/issues/581) | [#591](https://github.com/Jolls/arx/issues/591), [#593](https://github.com/Jolls/arx/issues/593) | B1#9, B1#14, B6#5, B6#8, B6#14, B6#18 |
| <a id="g6"></a>G6 Template partials and CSS | [#582](https://github.com/Jolls/arx/issues/582) | [#587](https://github.com/Jolls/arx/issues/587), [#608](https://github.com/Jolls/arx/issues/608), [#610](https://github.com/Jolls/arx/issues/610) | F1#7, F1#8, F1#11, F1#13, F1#17, F2#8, F2#10, F2#12, F2#13, F2#15 |
| <a id="g7"></a>G7 SQL queries and DDL | [#583](https://github.com/Jolls/arx/issues/583) | [#594](https://github.com/Jolls/arx/issues/594) | S#6, S#7, S#8, S#9 |

## Findings
### B1
| # | Lev | Finding | Status | Where |
|---|---|---|---|---|
| [B1#1](B1.md) | H | Three parallel struct layers: sqlc row … | Done | [#523](https://github.com/Jolls/arx/issues/523) ([#546](https://github.com/Jolls/arx/issues/546), [#547](https://github.com/Jolls/arx/issues/547), [#548](https://github.com/Jolls/arx/issues/548)) |
| [B1#2](B1.md) | H | 11 detail-tab GET handlers share one skeleton and repeat it by hand: `id := r.PathValue` … | Done | [#510](https://github.com/Jolls/arx/issues/510) ([#534](https://github.com/Jolls/arx/issues/534), [#535](https://github.com/Jolls/arx/issues/535)) |
| [B1#3](B1.md) | H | About 330 lines of pure business logic live in the handler file: `bomLeafCost`, the `fetchBOMItems` … | Done | [#523](https://github.com/Jolls/arx/issues/523) ([#546](https://github.com/Jolls/arx/issues/546), [#547](https://github.com/Jolls/arx/issues/547), [#548](https://github.com/Jolls/arx/issues/548)) |
| [B1#4](B1.md) | M | The `committed := false; defer func(){ if !committed {tx.Rollback()} }()` ritual is repeated: 2 in … | Done | [#509](https://github.com/Jolls/arx/issues/509) ([#530](https://github.com/Jolls/arx/issues/530)) |
| [B1#5](B1.md) | M | `SupplierPartCreate` and `SupplierPartUpdate` are near-copies (about 45 lines) … | Done | [#577](https://github.com/Jolls/arx/issues/577) ([#589](https://github.com/Jolls/arx/issues/589)) |
| [B1#6](B1.md) | M | `applyDigiKeyImportExtras` (gocognit 34, nestif 9) is domain logic: loop `ImportPrice` … | Done | [#523](https://github.com/Jolls/arx/issues/523) ([#546](https://github.com/Jolls/arx/issues/546), [#547](https://github.com/Jolls/arx/issues/547), [#548](https://github.com/Jolls/arx/issues/548)) |
| [B1#7](B1.md) | M | The sourcing page's render map is built 3 times (PartSourcing, SupplierPartEdit … | Done | [#577](https://github.com/Jolls/arx/issues/577) ([#589](https://github.com/Jolls/arx/issues/589)) |
| [B1#8](B1.md) | M | Part id is carried as a `string` through helpers that immediately `Atoi` it again, and they take … | Done | [#510](https://github.com/Jolls/arx/issues/510) ([#534](https://github.com/Jolls/arx/issues/534), [#535](https://github.com/Jolls/arx/issues/535)) for parts; [#570](https://github.com/Jolls/arx/issues/570) ([#585](https://github.com/Jolls/arx/issues/585)) for suppliers and contacts |
| [B1#9](B1.md) | M | `UserField1..10` are spelled out as 10 fields in 7 places (`models.Part`, `parts.Part` … | Done | [#581](https://github.com/Jolls/arx/issues/581) ([#591](https://github.com/Jolls/arx/issues/591)) |
| [B1#10](B1.md) | M | Form normalisation and domain defaults live in the handler: `releaseStatusOrUnderReview` (applied … | Done | [#579](https://github.com/Jolls/arx/issues/579) ([#591](https://github.com/Jolls/arx/issues/591)) |
| [B1#11](B1.md) | M | `PartBOM` issues a second, sequential query after the parallel load (`partPrimaryAttachment` → … | Done | [#514](https://github.com/Jolls/arx/issues/514) ([#536](https://github.com/Jolls/arx/issues/536)) |
| [B1#12](B1.md) | L | Wrappers that add nothing: `applyCategoryTabs` ignores its ctx (lint unparam) and has 9 manual call … | Done | [#512](https://github.com/Jolls/arx/issues/512) ([#536](https://github.com/Jolls/arx/issues/536)) |
| [B1#13](B1.md) | L | `suggestBaseNumber` branches on mode three times (map allocated conditionally, shadows builtin … | Done | [#580](https://github.com/Jolls/arx/issues/580) ([#585](https://github.com/Jolls/arx/issues/585)) |
| [B1#14](B1.md) | L | `fetchDigiKeyToken` and `fetchDigiKeyProduct` both build a request, `Do`, `defer Close` … | Done | [#581](https://github.com/Jolls/arx/issues/581) ([#593](https://github.com/Jolls/arx/issues/593)) |
| [B1#15](B1.md) | L | `err == sql.ErrNoRows` instead of `errors.Is` (39 sites; partnumber.go already uses `errors.Is`) … | Done | [#580](https://github.com/Jolls/arx/issues/580) ([#585](https://github.com/Jolls/arx/issues/585)) |

### B2
| # | Lev | Finding | Status | Where |
|---|---|---|---|---|
| [B2#1](B2.md) | H | Six handlers differ only by root, env name and URL prefix: `ServeLocalFile`/`ServeSupplierFile` … | Done | [#519](https://github.com/Jolls/arx/issues/519) ([#553](https://github.com/Jolls/arx/issues/553)) |
| [B2#2](B2.md) | M | About 17 `Handler` methods only forward to `h.inventory()`: `createLot`, `activeLotsForPart` … | Done | [#512](https://github.com/Jolls/arx/issues/512) ([#536](https://github.com/Jolls/arx/issues/536)) |
| [B2#3](B2.md) | H | Three byte/reader twin pairs: `writeIntoDocControl`/`copyReaderIntoDocControl` … | Done | [#519](https://github.com/Jolls/arx/issues/519) ([#553](https://github.com/Jolls/arx/issues/553)): `docfiles.WriteIntoUnique` |
| [B2#4](B2.md) | M | `APIPartPasteAttachment` and `APIPartPasteAttachmentReplace` repeat a 25-line prelude: root check … | Done | [#578](https://github.com/Jolls/arx/issues/578) ([#589](https://github.com/Jolls/arx/issues/589)) |
| [B2#5](B2.md) | M | `APIRecordUploadResultFile` and `APIRecordPasteResultImage` share path parsing, the IMAGE_ROOT … | Done | [#578](https://github.com/Jolls/arx/issues/578) ([#589](https://github.com/Jolls/arx/issues/589)) |
| [B2#6](B2.md) | M | `performBuild` (build consumption, lot-ownership check, genealogy, receipt) is domain logic in the … | Done | [#579](https://github.com/Jolls/arx/issues/579) ([#591](https://github.com/Jolls/arx/issues/591)) |
| [B2#7](B2.md) | M | `committed := false; defer func(){ if !committed { tx.Rollback() } }()` is hand-rolled 15 times. | Done | [#509](https://github.com/Jolls/arx/issues/509) ([#530](https://github.com/Jolls/arx/issues/530)) |
| [B2#8](B2.md) | M | Six handlers (`PartLotTrace`, `LotEdit`, `LotUpdate`, `PartUnitTrace`, `UnitEdit`, `UnitUpdate`) … | Done | [#510](https://github.com/Jolls/arx/issues/510) ([#534](https://github.com/Jolls/arx/issues/534), [#535](https://github.com/Jolls/arx/issues/535)) |
| [B2#9](B2.md) | M | Unit queries are 5 copies of one 9-column SELECT, and `ListAllBuilds`/`ListRecentBuilds` are … | Done | [#520](https://github.com/Jolls/arx/issues/520) ([#538](https://github.com/Jolls/arx/issues/538), [#540](https://github.com/Jolls/arx/issues/540)) |
| [B2#10](B2.md) | M | 14 copies of `out := make([]X, len(rows)); for i, r := range rows { out[i] = f(r) }`. | Done | [#518](https://github.com/Jolls/arx/issues/518) ([#541](https://github.com/Jolls/arx/issues/541)) |
| [B2#11](B2.md) | M | `loadRFQGraph` runs one `ListBOMComponents` query per sub-assembly (about 80 ms each on the GET preview). | Done | [#579](https://github.com/Jolls/arx/issues/579) ([#592](https://github.com/Jolls/arx/issues/592)) |
| [B2#12](B2.md) | L | `planRFQLines` (gocognit 32) does two jobs: a DFS post-order with cycle detection, then need … | Done | [#579](https://github.com/Jolls/arx/issues/579) ([#592](https://github.com/Jolls/arx/issues/592)) |
| [B2#13](B2.md) | M | The per-part `map[string]*sync.Mutex` is never pruned. | Done | [#510](https://github.com/Jolls/arx/issues/510) ([#534](https://github.com/Jolls/arx/issues/534), [#535](https://github.com/Jolls/arx/issues/535)) |
| [B2#14](B2.md) | M | `id, err := strconv.Atoi(r.PathValue("id")); if err != nil { http.NotFound(w, r); return }` is … | Done | [#510](https://github.com/Jolls/arx/issues/510) ([#534](https://github.com/Jolls/arx/issues/534), [#535](https://github.com/Jolls/arx/issues/535)) |
| [B2#15](B2.md) | L | `return_record` is parsed twice (lines 345 and 364) with nested ifs (nestif). | Done | [#578](https://github.com/Jolls/arx/issues/578) ([#589](https://github.com/Jolls/arx/issues/589)) |
| [B2#16](B2.md) | L | `PartHasLot` and `PartHasBuild` have no callers, in production code or tests, and neither do their … | Rejected | False positive: used as method values (report) |
| [B2#17](B2.md) | L | `err == sql.ErrNoRows` is used where `errors.Is` is needed (wrapped errors, and `txLogger` or … | Done | [#580](https://github.com/Jolls/arx/issues/580) ([#585](https://github.com/Jolls/arx/issues/585)) |
| [B2#18](B2.md) | L | `resizeLongEdge` assigns `nw, nh := w, h` and then overwrites both on every path (ineffassign), and … | Done | [#578](https://github.com/Jolls/arx/issues/578) ([#589](https://github.com/Jolls/arx/issues/589)) |
| [B2#19](B2.md) | M | About 300 lines of HTTP-free filesystem logic (`safePath`, `resolvedInside`, `docControlTarget` … | Done | [#519](https://github.com/Jolls/arx/issues/519) ([#553](https://github.com/Jolls/arx/issues/553)) |
| [B2#20](B2.md) | L | The batch import is one recursive function that threads 12 parameters through every call … | Done | [#578](https://github.com/Jolls/arx/issues/578) ([#589](https://github.com/Jolls/arx/issues/589)) |

### B3
| # | Lev | Finding | Status | Where |
|---|---|---|---|---|
| [B3#1](B3.md) | H | `models.PurchaseOrder` is field-for-field identical to `purchasing.PO` (the code comment says so) … | Done | [#521](https://github.com/Jolls/arx/issues/521) ([#544](https://github.com/Jolls/arx/issues/544)) |
| [B3#2](B3.md) | H | `fetchSupplier` copies `purchasing.Supplier` into `models.Supplier` (only rename … | Done | [#521](https://github.com/Jolls/arx/issues/521) ([#544](https://github.com/Jolls/arx/issues/544)) |
| [B3#3](B3.md) | H | Every PO write handler repeats … | Done | [#509](https://github.com/Jolls/arx/issues/509) ([#530](https://github.com/Jolls/arx/issues/530)) |
| [B3#4](B3.md) | M | Lifecycle rules sit in the handler file. | Done | [#522](https://github.com/Jolls/arx/issues/522) ([#545](https://github.com/Jolls/arx/issues/545)) |
| [B3#5](B3.md) | M | Line-form parsing takes four hops: `extractPolRows` -> `map[string]polRow` (all strings) -> … | Done | [#577](https://github.com/Jolls/arx/issues/577) ([#589](https://github.com/Jolls/arx/issues/589)) |
| [B3#6](B3.md) | M | Five edit-page renderers (`PONew`, `POEdit`, `PODuplicate`, `POStartRFQ`, `RFQAddSupplier` … | Done | [#577](https://github.com/Jolls/arx/issues/577) ([#589](https://github.com/Jolls/arx/issues/589)) |
| [B3#7](B3.md) | M | About 20 service methods exist only to copy a dbq row into a same-shaped domain struct, field by … | Done | [#521](https://github.com/Jolls/arx/issues/521) ([#544](https://github.com/Jolls/arx/issues/544)) |
| [B3#8](B3.md) | M | `RFQConvert` is 130 lines of business sequence in a handler (gocognit 33): award, copy header, copy … | Done | [#522](https://github.com/Jolls/arx/issues/522) ([#545](https://github.com/Jolls/arx/issues/545)) |
| [B3#9](B3.md) | L-M | `rfqScanLine` is a third copy of `purchasing.RFQGroupLine`, built by a 12-line loop whose only job … | Done | [#577](https://github.com/Jolls/arx/issues/577) ([#589](https://github.com/Jolls/arx/issues/589)) |
| [B3#10](B3.md) | M | Lint is right: `applyPODefaults` never sets `supplierContacts` (a new PO has no supplier), so both … | Done | [#506](https://github.com/Jolls/arx/issues/506) ([#528](https://github.com/Jolls/arx/issues/528)): `applyPODefaults` nil result removed |
| [B3#11](B3.md) | M | The "split URL splat into safe sub-parts" loop (`filepath.Base`, skip `""`/`.`/`..`) is written 5 times. | Done | [#519](https://github.com/Jolls/arx/issues/519) ([#553](https://github.com/Jolls/arx/issues/553)) |
| [B3#12](B3.md) | M | Create and Update each render the edit page with an error five times (6 supplier, 4 contact) … | Done | [#577](https://github.com/Jolls/arx/issues/577) ([#589](https://github.com/Jolls/arx/issues/589)) |
| [B3#13](B3.md) | L-M | `ContactSummary` is `contacts.Contact` with `Phone1` renamed `Phone` and fewer fields, with a … | Done | [#521](https://github.com/Jolls/arx/issues/521) ([#544](https://github.com/Jolls/arx/issues/544)) |
| [B3#14](B3.md) | L | `contactFromForm` has an `if v := fv(r,"CNSUID"); v != "" { _ = v }` no-op block. | Done | [#512](https://github.com/Jolls/arx/issues/512) ([#536](https://github.com/Jolls/arx/issues/536)) |
| [B3#15](B3.md) | L | `derivePOReceiptStatus` takes `[]models.PurchaseOrderLine`, so `POReceive:1640-1643` builds a … | Done | [#521](https://github.com/Jolls/arx/issues/521) ([#544](https://github.com/Jolls/arx/issues/544)): takes `[]purchasing.POLine` |
| [B3#16](B3.md) | M | `is_active` is derived from `status` (`statusIsActive`) in Go at 3 write sites, passed through … | Done | [#520](https://github.com/Jolls/arx/issues/520) ([#538](https://github.com/Jolls/arx/issues/538), [#540](https://github.com/Jolls/arx/issues/540)): derived in SQL; generated column rejected (report); drift check removed in [#526](https://github.com/Jolls/arx/issues/526) |
| [B3#17](B3.md) | L | Number allocation (two reads for RFQ-group quote, `fmt.Sprintf("%sR%d")`) and `rfqBaseNumber` … | Done | [#577](https://github.com/Jolls/arx/issues/577) ([#589](https://github.com/Jolls/arx/issues/589)) |

### B4
| # | Lev | Finding | Status | Where |
|---|---|---|---|---|
| [B4#1](B4.md) | H | One 295-line handler does four jobs. | Done | [#524](https://github.com/Jolls/arx/issues/524) ([#567](https://github.com/Jolls/arx/issues/567)) |
| [B4#2](B4.md) | H | A 350-line handler with at least 25 early-return error blocks. | Done | [#524](https://github.com/Jolls/arx/issues/524) ([#567](https://github.com/Jolls/arx/issues/567)) |
| [B4#3](B4.md) | H | The preamble is repeated 14 times: `Atoi(r.PathValue("id"))` and 404, then `GetFormHeader` or … | Done | [#510](https://github.com/Jolls/arx/issues/510) ([#534](https://github.com/Jolls/arx/issues/534), [#535](https://github.com/Jolls/arx/issues/535)) |
| [B4#4](B4.md) | M | `recordsTx` (27-37) exists and 4 handlers use it. | Done | [#509](https://github.com/Jolls/arx/issues/509) ([#530](https://github.com/Jolls/arx/issues/530)) |
| [B4#5](B4.md) | H | About 1,100 lines of pure, HTTP-free logic live in `package main` or `models`, so the engine cannot … | Done | [#524](https://github.com/Jolls/arx/issues/524) ([#567](https://github.com/Jolls/arx/issues/567)) |
| [B4#6](B4.md) | M | A 147-line recursive-descent parser, with `expression` and `term` as copy-pasted loops (128-168). | Done | [#524](https://github.com/Jolls/arx/issues/524) ([#567](https://github.com/Jolls/arx/issues/567)): safe variant; `go/parser` rejected (report) |
| [B4#7](B4.md) | M | See the trmodels triage below. `FormEvent` (206-213), `EventSnapshot` (260-263), `IsUnitLevel` … | Done | [#506](https://github.com/Jolls/arx/issues/506) ([#528](https://github.com/Jolls/arx/issues/528)) |
| [B4#8](B4.md) | M | Several row-to-view-struct copies exist only to rename fields. | Done | [#524](https://github.com/Jolls/arx/issues/524) ([#567](https://github.com/Jolls/arx/issues/567)) |
| [B4#9](B4.md) | M | `nullTime`, `nullBool`, `optBool` and `sql.NullBool`/`.PassFail.Valid` unwrapping exist because … | Done | [#520](https://github.com/Jolls/arx/issues/520) ([#538](https://github.com/Jolls/arx/issues/538), [#540](https://github.com/Jolls/arx/issues/540)) |
| [B4#10](B4.md) | M | (a) `stepFieldValue` (18-line switch) mirrors the `stepFieldRules` table. | Done | [#524](https://github.com/Jolls/arx/issues/524) ([#567](https://github.com/Jolls/arx/issues/567)) |
| [B4#11](B4.md) | M | `renderRecords` copies `render()`'s 10 context keys line for line. | Done | [#511](https://github.com/Jolls/arx/issues/511) ([#536](https://github.com/Jolls/arx/issues/536)) |
| [B4#12](B4.md) | L | `isImageRow` and `isFileRow` are unused in production (lint is right; only `render_records_test.go` … | Done | [#506](https://github.com/Jolls/arx/issues/506) ([#528](https://github.com/Jolls/arx/issues/528)) |
| [B4#13](B4.md) | M | One 2.8k-line file mixes 7 concerns, and the file names mislead: `records_history.go` is completion … | Done | [#508](https://github.com/Jolls/arx/issues/508) ([#529](https://github.com/Jolls/arx/issues/529)) |

### B5
| # | Lev | Finding | Status | Where |
|---|---|---|---|---|
| [B5#1](B5.md) | H | Nine `ReportsDashboard*` card handlers are the same 12 lines: nil-DB check, load, error card, render. | Done | [#518](https://github.com/Jolls/arx/issues/518) ([#541](https://github.com/Jolls/arx/issues/541)) |
| [B5#2](B5.md) | H | `SettingsSave` is 240 lines with 8 `if restricted` checks. | Done | [#525](https://github.com/Jolls/arx/issues/525) ([#537](https://github.com/Jolls/arx/issues/537)) |
| [B5#3](B5.md) | H | Each list method is `rows,err := q.X(); make; for i,r := range rows { out[i] = T(r) }`. | Done | [#518](https://github.com/Jolls/arx/issues/518) ([#541](https://github.com/Jolls/arx/issues/541)) |
| [B5#4](B5.md) | M | About 15 one-line pass-throughs to `h.reports().X` (`dashboardOpenPOCount` … | Done | [#512](https://github.com/Jolls/arx/issues/512) ([#536](https://github.com/Jolls/arx/issues/536)) |
| [B5#5](B5.md) | M | Four per-user preference saves (`AccentColor`, `Timezone`, `DefaultRoute`, `Preferences`) share … | Done | [#525](https://github.com/Jolls/arx/issues/525) ([#537](https://github.com/Jolls/arx/issues/537)) |
| [B5#6](B5.md) | M | `writeTableCSV` (gocognit 32), `rowFilter`, `cellText`, `skipAppConfigSecret` and the zip loop are … | Done | [#579](https://github.com/Jolls/arx/issues/579) ([#592](https://github.com/Jolls/arx/issues/592)) |
| [B5#7](B5.md) | M | `rowJSON` and the response struct are declared twice and copied row by row. | Done | [#580](https://github.com/Jolls/arx/issues/580) ([#585](https://github.com/Jolls/arx/issues/585)) |
| [B5#8](B5.md) | M | `settingsData` makes about 6 serial DB reads on GET (attachment categories, base-number config … | Done | [#514](https://github.com/Jolls/arx/issues/514) ([#536](https://github.com/Jolls/arx/issues/536)) |
| [B5#9](B5.md) | M | `Kind` is switched on three times (`findURL`, `matchedLabel`, and the label/kind block in `Find`). | Done | [#580](https://github.com/Jolls/arx/issues/580) ([#585](https://github.com/Jolls/arx/issues/585)) |
| [B5#10](B5.md) | L | Hand-rolled stdlib. `firstNonEmpty` is `cmp.Or`. | Done | [#580](https://github.com/Jolls/arx/issues/580) ([#585](https://github.com/Jolls/arx/issues/585)) |
| [B5#11](B5.md) | L | `parseQuerySpec` uses `strings.Index` plus slicing (twice), and `Trim(s[i:], "()")`. | Done | [#580](https://github.com/Jolls/arx/issues/580) ([#585](https://github.com/Jolls/arx/issues/585)) |
| [B5#12](B5.md) | L | The scan loop builds `label`, then `lbl`, with 3 branches for what is "label = col2 if present and … | Done | [#580](https://github.com/Jolls/arx/issues/580) ([#585](https://github.com/Jolls/arx/issues/585)) |
| [B5#13](B5.md) | L | Each check ends with `check.Count = len(check.Rows)`, and `Count` always equals `len .Rows`. | Done | [#520](https://github.com/Jolls/arx/issues/520) ([#538](https://github.com/Jolls/arx/issues/538), [#540](https://github.com/Jolls/arx/issues/540)) |
| [B5#14](B5.md) | L | `sort.Slice` (3 sites in the lane) where `slices.SortFunc` + `cmp.Compare`/`cmp.Or` is shorter, e.g. | Done | [#580](https://github.com/Jolls/arx/issues/580) ([#585](https://github.com/Jolls/arx/issues/585)) |
| [B5#15](B5.md) | M | The three date-range report pages (spend, on-time, cycle-time) repeat the same shape: resolve the … | Done | [#518](https://github.com/Jolls/arx/issues/518) ([#541](https://github.com/Jolls/arx/issues/541)) |
| [B5#16](B5.md) | L | `app_config` keys (`"company_logo"` x4, `"digikey_client_id"` x3) are string literals, while the … | Done | [#525](https://github.com/Jolls/arx/issues/525) ([#537](https://github.com/Jolls/arx/issues/537)) |

### B6
| # | Lev | Finding | Status | Where |
|---|---|---|---|---|
| [B6#1](B6.md) | H | Finished one-off for #71 (hash column, 2026-09-17), ported to Postgres at the cutover (2280d95). | Done | Removed in [#615](https://github.com/Jolls/arx/issues/615), once every ArxProd attachment had a hash |
| [B6#2](B6.md) | H | `buildRouter` is ~270 `b.handle(http.MethodGet, "/x", withAuth, h.X)` lines. | Done | [#508](https://github.com/Jolls/arx/issues/508) ([#529](https://github.com/Jolls/arx/issues/529)) |
| [B6#3](B6.md) | M | One file mixes: runtime state + `Handler` + `New` (39-180); SQL logging/stats/`parallel` (182-312) … | Done | [#508](https://github.com/Jolls/arx/issues/508) ([#529](https://github.com/Jolls/arx/issues/529)) |
| [B6#4](B6.md) | M | The `postgres-integration` job hand-rolls what `SQL/compose.yml` already does: the same … | Done | [#506](https://github.com/Jolls/arx/issues/506) ([#528](https://github.com/Jolls/arx/issues/528)) |
| [B6#5](B6.md) | M | `Load` is 110 lines. The `if local.X != "" { cfg.X = local.X }` block (85-120, 11 fields) is the … | Done | [#581](https://github.com/Jolls/arx/issues/581) ([#593](https://github.com/Jolls/arx/issues/593)) |
| [B6#6](B6.md) | M | `migrateLegacy` folds `config/local.pm.json` + `local.tr.json` (the pre-#422 two-app layout) into … | Done | [#506](https://github.com/Jolls/arx/issues/506) ([#528](https://github.com/Jolls/arx/issues/528)) |
| [B6#7](B6.md) | L | `DATABASE_DSN` back-compat reads `u.Query().Get("database")`, which is the SQL Server DSN shape … | Done | [#506](https://github.com/Jolls/arx/issues/506) ([#528](https://github.com/Jolls/arx/issues/528)) |
| [B6#8](B6.md) | M | Three layers wrap the same Exec/Query/QueryRow with log + `timeQuery` … | Done | [#581](https://github.com/Jolls/arx/issues/581) ([#593](https://github.com/Jolls/arx/issues/593)) |
| [B6#9](B6.md) | M | `[opus-verify]` Four near-identical handlers (`ToggleActive`, `ToggleApprove` … | Done | [#512](https://github.com/Jolls/arx/issues/512) ([#536](https://github.com/Jolls/arx/issues/536)) |
| [B6#10](B6.md) | M | `[opus-verify]` Every other domain has an `h.<svc>()` accessor (`h.parts()`, `h.contacts()`, …). | Done | [#512](https://github.com/Jolls/arx/issues/512) ([#536](https://github.com/Jolls/arx/issues/536)); [#513](https://github.com/Jolls/arx/issues/513) ([#539](https://github.com/Jolls/arx/issues/539)) |
| [B6#11](B6.md) | M | Template-func hygiene. `fmtFloat` has zero uses in any template or Go file. | Done | [#506](https://github.com/Jolls/arx/issues/506) ([#528](https://github.com/Jolls/arx/issues/528)) |
| [B6#12](B6.md) | M | The same four-call reload (`CheckSchemaVersion`, `loadCompanyLogo`, `loadPartCategories` … | Done | [#514](https://github.com/Jolls/arx/issues/514) ([#536](https://github.com/Jolls/arx/issues/536)) |
| [B6#13](B6.md) | M | `withNotFound` plus `responseProbe` (~60 lines with comments) exist only to render the custom 404 … | Rejected | `withNotFound` returns correct 405s, pinned by a test (report) |
| [B6#14](B6.md) | L | `pmTabFavicons` repeats `/static/shared/icons/<icon>.svg` for the same 5 keys that `mainTabs` … | Done | [#581](https://github.com/Jolls/arx/issues/581) ([#593](https://github.com/Jolls/arx/issues/593)) |
| [B6#15](B6.md) | L | `setNavContext` hand-parses the Referer with `strings.Index("://")` / `Index("/")` / `Cut("?")` … | Done | [#580](https://github.com/Jolls/arx/issues/580) ([#585](https://github.com/Jolls/arx/issues/585)) |
| [B6#16](B6.md) | L | `[opus-verify]` Answer to "can the ~10 middleware variants collapse?": mostly no. | Done | [#512](https://github.com/Jolls/arx/issues/512) ([#536](https://github.com/Jolls/arx/issues/536)): only `RequireAdmin`/`RequireAdminJSON` merged, per the report |
| [B6#17](B6.md) | L | Dead leftovers, grouped. `go.work.sum` is tracked, but `go.work` was removed (b463dd8, #195), there … | Done | [#506](https://github.com/Jolls/arx/issues/506) ([#528](https://github.com/Jolls/arx/issues/528)) |
| [B6#18](B6.md) | L | `Base`/`Config` is a leftover of the two-app merge (a shared `Base` library type embedded by each app). | Done | [#581](https://github.com/Jolls/arx/issues/581) ([#593](https://github.com/Jolls/arx/issues/593)) |
| [B6#19](B6.md) | L | `scanNamedParams` is the highest-complexity function in the lane (gocognit 42): one `switch` where … | Done | [#580](https://github.com/Jolls/arx/issues/580) ([#585](https://github.com/Jolls/arx/issues/585)) |

### F1
| # | Lev | Finding | Status | Where |
|---|---|---|---|---|
| [F1#1](F1.md) | H | Five or six style strings account for ~100 of the 159 inline styles and all have a Bootstrap or … | Done | [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556), [#557](https://github.com/Jolls/arx/issues/557), [#558](https://github.com/Jolls/arx/issues/558), [#559](https://github.com/Jolls/arx/issues/559), [#560](https://github.com/Jolls/arx/issues/560), [#561](https://github.com/Jolls/arx/issues/561), [#563](https://github.com/Jolls/arx/issues/563), [#564](https://github.com/Jolls/arx/issues/564)) |
| [F1#2](F1.md) | H | A whole named-queries editor, tab switcher, category-row editor and folder browser live inline; not … | Done | [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556), [#557](https://github.com/Jolls/arx/issues/557), [#558](https://github.com/Jolls/arx/issues/558), [#559](https://github.com/Jolls/arx/issues/559), [#560](https://github.com/Jolls/arx/issues/560), [#561](https://github.com/Jolls/arx/issues/561), [#563](https://github.com/Jolls/arx/issues/563), [#564](https://github.com/Jolls/arx/issues/564)) |
| [F1#3](F1.md) | H | 12 connection/path rows are the same … | Done | [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556), [#557](https://github.com/Jolls/arx/issues/557), [#558](https://github.com/Jolls/arx/issues/558), [#559](https://github.com/Jolls/arx/issues/559), [#560](https://github.com/Jolls/arx/issues/560), [#561](https://github.com/Jolls/arx/issues/561), [#563](https://github.com/Jolls/arx/issues/563), [#564](https://github.com/Jolls/arx/issues/564)) |
| [F1#4](F1.md) | M | The "client-side pagination for server-rendered list tables" IIFE keys on `table[data-paginate]`. | Done | [#506](https://github.com/Jolls/arx/issues/506) ([#528](https://github.com/Jolls/arx/issues/528)) |
| [F1#5](F1.md) | M | Three copies of the same tree: `build*Row` + `expand*Row` (fetch or read, insert after, flip caret) … | Done | [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556), [#557](https://github.com/Jolls/arx/issues/557), [#558](https://github.com/Jolls/arx/issues/558), [#559](https://github.com/Jolls/arx/issues/559), [#560](https://github.com/Jolls/arx/issues/560), [#561](https://github.com/Jolls/arx/issues/561), [#563](https://github.com/Jolls/arx/issues/563), [#564](https://github.com/Jolls/arx/issues/564)) |
| [F1#6](F1.md) | M | The lazy-load-on-hover image preview is implemented twice (records/app.js and paste_attachment.js) … | Done | [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556), [#557](https://github.com/Jolls/arx/issues/557), [#558](https://github.com/Jolls/arx/issues/558), [#559](https://github.com/Jolls/arx/issues/559), [#560](https://github.com/Jolls/arx/issues/560), [#561](https://github.com/Jolls/arx/issues/561), [#563](https://github.com/Jolls/arx/issues/563), [#564](https://github.com/Jolls/arx/issues/564)) |
| [F1#7](F1.md) | M | The "consumed into" `<li>` (unit-badge vs lot link + `PartNumber — desc (qty)`) is written three … | Done | [#582](https://github.com/Jolls/arx/issues/582) ([#587](https://github.com/Jolls/arx/issues/587)) |
| [F1#8](F1.md) | M | Per-endpoint behaviour is spread over four parallel tables keyed by URL: `ROW_BUILDERS` … | Done | [#582](https://github.com/Jolls/arx/issues/582) ([#610](https://github.com/Jolls/arx/issues/610)): `LIST_VIEWS` |
| [F1#9](F1.md) | M | "writeText, flash Copied!, restore label after 2s" appears six times with three label styles. | Done | [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556)): `Copy.copyText` |
| [F1#10](F1.md) | M | `escHtml` is redefined as a global in two templates (shadowing app.js's), plus `esc` (DOM based) … | Done | [#516](https://github.com/Jolls/arx/issues/516) ([#549](https://github.com/Jolls/arx/issues/549)) |
| [F1#11](F1.md) | M | Small duplicates of Bootstrap or of itself: `.font-mono` (26 uses) = `.font-monospace` … | Done | [#582](https://github.com/Jolls/arx/issues/582) ([#608](https://github.com/Jolls/arx/issues/608)) |
| [F1#12](F1.md) | M | The New Part quick-add modal ships a 16-line inline script (open: clear fields; continue: build a … | Done | [#571](https://github.com/Jolls/arx/issues/571) ([#600](https://github.com/Jolls/arx/issues/600)): `static/parts/new_part.js` |
| [F1#13](F1.md) | L | Sign-out button and user-name link carry hand-written inline styles; the what's-new banner hides … | Done | [#582](https://github.com/Jolls/arx/issues/582) ([#608](https://github.com/Jolls/arx/issues/608)) |
| [F1#14](F1.md) | M | View state is persisted twice: sessionStorage (#390) and the URL (#513), with `_applyState` kept as … | Done | [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556), [#557](https://github.com/Jolls/arx/issues/557), [#558](https://github.com/Jolls/arx/issues/558), [#559](https://github.com/Jolls/arx/issues/559), [#560](https://github.com/Jolls/arx/issues/560), [#561](https://github.com/Jolls/arx/issues/561), [#563](https://github.com/Jolls/arx/issues/563), [#564](https://github.com/Jolls/arx/issues/564)) |
| [F1#15](F1.md) | M | `shared/app.js` is eight features in one 1.6k-line file (list engine, column … | Done | [#562](https://github.com/Jolls/arx/issues/562) ([#565](https://github.com/Jolls/arx/issues/565)) |
| [F1#16](F1.md) | L | Answering the brief: the three paste scripts already share … | Done | [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556), [#557](https://github.com/Jolls/arx/issues/557), [#558](https://github.com/Jolls/arx/issues/558), [#559](https://github.com/Jolls/arx/issues/559), [#560](https://github.com/Jolls/arx/issues/560), [#561](https://github.com/Jolls/arx/issues/561), [#563](https://github.com/Jolls/arx/issues/563), [#564](https://github.com/Jolls/arx/issues/564)) |
| [F1#17](F1.md) | L | The `filter_row` partial has two text-input variants: the Bootstrap one (`Aria` set, 7 `fbs` cols) … | Done | [#582](https://github.com/Jolls/arx/issues/582) ([#608](https://github.com/Jolls/arx/issues/608)) |

### F2
| # | Lev | Finding | Status | Where |
|---|---|---|---|---|
| [F2#1](F2.md) | H | The attachment-link ladder (http / local dir / local file with pdf-vs-download / abs path / plain) … | Done | [#511](https://github.com/Jolls/arx/issues/511) ([#536](https://github.com/Jolls/arx/issues/536)); [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556), [#557](https://github.com/Jolls/arx/issues/557), [#558](https://github.com/Jolls/arx/issues/558), [#559](https://github.com/Jolls/arx/issues/559), [#560](https://github.com/Jolls/arx/issues/560), [#561](https://github.com/Jolls/arx/issues/561), [#563](https://github.com/Jolls/arx/issues/563), [#564](https://github.com/Jolls/arx/issues/564)) |
| [F2#2](F2.md) | H | About 1,000 lines of inline JS in 24 templates. | Done | [#571](https://github.com/Jolls/arx/issues/571) ([#595](https://github.com/Jolls/arx/issues/595), [#597](https://github.com/Jolls/arx/issues/597), [#598](https://github.com/Jolls/arx/issues/598), [#599](https://github.com/Jolls/arx/issues/599), [#600](https://github.com/Jolls/arx/issues/600)) |
| [F2#3](F2.md) | H | The `.search-dropdown` builder (create div, position under input rect, items … | Done | [#516](https://github.com/Jolls/arx/issues/516) ([#549](https://github.com/Jolls/arx/issues/549)) |
| [F2#4](F2.md) | M | Two standalone print pages carry about 30 identical CSS lines (reset, body, `.print-btn`, header … | Done | [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556), [#557](https://github.com/Jolls/arx/issues/557), [#558](https://github.com/Jolls/arx/issues/558), [#559](https://github.com/Jolls/arx/issues/559), [#560](https://github.com/Jolls/arx/issues/560), [#561](https://github.com/Jolls/arx/issues/561), [#563](https://github.com/Jolls/arx/issues/563), [#564](https://github.com/Jolls/arx/issues/564)) |
| [F2#5](F2.md) | M | Pattern counts: fixed `width:Npx` on `<th>`/inputs 215 (about 20 distinct values: 120px x21, 60px … | Ongoing | Convention: convert inline styles when a file is touched (R8) |
| [F2#6](F2.md) | M | The pagination `<nav>` (prev/next buttons, `pagination-info`) plus "Total matching: record-count" … | Done | [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556), [#557](https://github.com/Jolls/arx/issues/557), [#558](https://github.com/Jolls/arx/issues/558), [#559](https://github.com/Jolls/arx/issues/559), [#560](https://github.com/Jolls/arx/issues/560), [#561](https://github.com/Jolls/arx/issues/561), [#563](https://github.com/Jolls/arx/issues/563), [#564](https://github.com/Jolls/arx/issues/564)) |
| [F2#7](F2.md) | M | Both scripts do the same three things: `setupSupplierTypeahead`, set `effective_date` to today with … | Done | [#571](https://github.com/Jolls/arx/issues/571) ([#595](https://github.com/Jolls/arx/issues/595)): `static/parts/price_form.js` |
| [F2#8](F2.md) | M | Part and supplier attachment pages share the same table skeleton: Order / File column / kebab with … | Done | [#582](https://github.com/Jolls/arx/issues/582) ([#587](https://github.com/Jolls/arx/issues/587)) |
| [F2#9](F2.md) | M | All three open with the same … | Done | [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556), [#557](https://github.com/Jolls/arx/issues/557), [#558](https://github.com/Jolls/arx/issues/558), [#559](https://github.com/Jolls/arx/issues/559), [#560](https://github.com/Jolls/arx/issues/560), [#561](https://github.com/Jolls/arx/issues/561), [#563](https://github.com/Jolls/arx/issues/563), [#564](https://github.com/Jolls/arx/issues/564)) |
| [F2#10](F2.md) | M | Only parts have a `part_breadcrumb` partial. | Done | [#582](https://github.com/Jolls/arx/issues/582) ([#587](https://github.com/Jolls/arx/issues/587)): PO, folder and part-edit breadcrumbs stay hand-written on purpose |
| [F2#11](F2.md) | L | `records/not_found.html` is parsed (templates.go:68 globs `templates/records/*.html`) but no … | Done | [#506](https://github.com/Jolls/arx/issues/506) ([#528](https://github.com/Jolls/arx/issues/528)) |
| [F2#12](F2.md) | L | Same two idioms across the lane; the pluralisation is hand-rolled each time. | Done | [#582](https://github.com/Jolls/arx/issues/582) ([#587](https://github.com/Jolls/arx/issues/587)) |
| [F2#13](F2.md) | L | Null-or-dash rendered by hand 18+19 times; `derefInt` null guard 16 times. | Done | [#582](https://github.com/Jolls/arx/issues/582) ([#587](https://github.com/Jolls/arx/issues/587)) |
| [F2#14](F2.md) | L | `test_report.html` re-implements clipboard-copy with its own button-label reset, while … | Done | [#517](https://github.com/Jolls/arx/issues/517) ([#556](https://github.com/Jolls/arx/issues/556), [#557](https://github.com/Jolls/arx/issues/557), [#558](https://github.com/Jolls/arx/issues/558), [#559](https://github.com/Jolls/arx/issues/559), [#560](https://github.com/Jolls/arx/issues/560), [#561](https://github.com/Jolls/arx/issues/561), [#563](https://github.com/Jolls/arx/issues/563), [#564](https://github.com/Jolls/arx/issues/564)) |
| [F2#15](F2.md) | L | Status badge for release status (U/A/D) is an inline 3-branch if/else in `part_status_bar`; the … | Done | [#582](https://github.com/Jolls/arx/issues/582) ([#587](https://github.com/Jolls/arx/issues/587)) |

### S
| # | Lev | Finding | Status | Where |
|---|---|---|---|---|
| [S#1](S.md) | H | `company.supplier_part_count/po_count` and `part.attachment_count/po_line_count` are display-only … | Done | [#520](https://github.com/Jolls/arx/issues/520) ([#538](https://github.com/Jolls/arx/issues/538), [#540](https://github.com/Jolls/arx/issues/540)); [#526](https://github.com/Jolls/arx/issues/526) ([#568](https://github.com/Jolls/arx/issues/568)) |
| [S#2](S.md) | H | Many columns are `VARCHAR ... DEFAULT ''` but nullable, and booleans like … | Done | [#526](https://github.com/Jolls/arx/issues/526) ([#568](https://github.com/Jolls/arx/issues/568)) |
| [S#3](S.md) | M | Same projection and joins written 4x for units (ListPartUnits, ListLotUnits, ListAllUnits, GetUnit) … | Done | [#520](https://github.com/Jolls/arx/issues/520) ([#538](https://github.com/Jolls/arx/issues/538), [#540](https://github.com/Jolls/arx/issues/540)) |
| [S#4](S.md) | M | `ListOrphanDefaultSuppliers/ListOrphanPrices/ListOrphanPrimaryAttachments` check FKs that are … | Done | [#520](https://github.com/Jolls/arx/issues/520) ([#538](https://github.com/Jolls/arx/issues/538), [#540](https://github.com/Jolls/arx/issues/540)) |
| [S#5](S.md) | M | SCHEMA.md describes things no longer true: "Converted so far: contacts, part categories" (every … | Done | [#506](https://github.com/Jolls/arx/issues/506) ([#528](https://github.com/Jolls/arx/issues/528)) |
| [S#6](S.md) | M | Near-duplicate query variants: GetSupplierCode / GetSupplierName / GetSupplierContactDefault / … | Done | [#583](https://github.com/Jolls/arx/issues/583) ([#594](https://github.com/Jolls/arx/issues/594)): `GetSupplierBasic`; `ListBOMEdges` and `ListPartsExport` kept on purpose ([#264](https://github.com/Jolls/arx/issues/264)) |
| [S#7](S.md) | M | `EXISTS(SELECT 1 FROM bom c WHERE c.parent_part_id = pn.id) AS has_bom` appears 5x and the "lowest … | Declined | [#583](https://github.com/Jolls/arx/issues/583) ([#594](https://github.com/Jolls/arx/issues/594)): no shared views; reasons in the issue |
| [S#8](S.md) | M | `purchase_order` carries 2 x 11 hand-copied address-snapshot columns (supplier_*, receiver_*). | Declined | [#583](https://github.com/Jolls/arx/issues/583) ([#594](https://github.com/Jolls/arx/issues/594)): address snapshots stay as columns; reasons in the issue |
| [S#9](S.md) | L | DDL vs SCHEMA.md rules: PK `supplier_attachment_id` and `uom_id` (rule: bare `id`) … | Done | [#583](https://github.com/Jolls/arx/issues/583) ([#594](https://github.com/Jolls/arx/issues/594)): foreign key added; the odd column names are documented exceptions in `SQL/SCHEMA.md` |
| [S#10](S.md) | L | `go fix` modernizer: `var pe *goose.PartialError; if errors.As(err, &pe)` -> `errors.AsType`. | Done | [#580](https://github.com/Jolls/arx/issues/580) ([#585](https://github.com/Jolls/arx/issues/585)) |

### T
| # | Lev | Finding | Status | Where |
|---|---|---|---|---|
| [T#1](T.md) | H | One file mixes TestMain, liveHandler, about 25 helpers and about 137 tests across auth, settings … | Done | [#515](https://github.com/Jolls/arx/issues/515) ([#542](https://github.com/Jolls/arx/issues/542)) |
| [T#2](T.md) | H | Throwaway part creation is re-implemented per file with slightly different columns. | Done | [#515](https://github.com/Jolls/arx/issues/515) ([#542](https://github.com/Jolls/arx/issues/542)) |
| [T#3](T.md) | M | Five SettingsUsers tests repeat create-user, lookup-id, defer-delete, POST toggle, assert 303, read … | Done | [#515](https://github.com/Jolls/arx/issues/515) ([#542](https://github.com/Jolls/arx/issues/542)) |
| [T#4](T.md) | M | Two near-copy pairs. I did not read them; dupl says the bodies match for 20-27 lines. | Done | [#515](https://github.com/Jolls/arx/issues/515) ([#542](https://github.com/Jolls/arx/issues/542)) |
| [T#5](T.md) | M | Three `TestRequireAuth_*` tests (schema mismatch, conn error, ...) differ only in the state … | Done | [#515](https://github.com/Jolls/arx/issues/515) ([#542](https://github.com/Jolls/arx/issues/542)) |
| [T#6](T.md) | M | `TestRenderPOFolder_SortOrderAndListing` and `TestRenderSupplierFolder_SortOrderAndListing` are … | Done | [#519](https://github.com/Jolls/arx/issues/519) ([#553](https://github.com/Jolls/arx/issues/553)) |
| [T#7](T.md) | L | `ServeLocalFile` and `ServeSupplierFile` dot-dot tests are the same apart from config field, URL … | Done | [#519](https://github.com/Jolls/arx/issues/519) ([#553](https://github.com/Jolls/arx/issues/553)) |
| [T#8](T.md) | L | Limit-26-parts test shape repeated for two endpoints. | Done | [#515](https://github.com/Jolls/arx/issues/515) ([#542](https://github.com/Jolls/arx/issues/542)) |
| [T#9](T.md) | L | Adjacent test pairs reported as 19-line copies. | Done | [#515](https://github.com/Jolls/arx/issues/515) ([#542](https://github.com/Jolls/arx/issues/542)); the `models` half went with `arx_go/models` |
| [T#10](T.md) | L | `boolPtr` and `floatPtr` are unused. | Done | [#506](https://github.com/Jolls/arx/issues/506) ([#528](https://github.com/Jolls/arx/issues/528)) |
| [T#11](T.md) | M | Eight near-identical `SetPathValue` wrappers, one per param name. | Done | [#515](https://github.com/Jolls/arx/issues/515) ([#542](https://github.com/Jolls/arx/issues/542)) |
| [T#12](T.md) | L | Three context builders all construct `&User{ID: 8001, ...}`. | Done | [#515](https://github.com/Jolls/arx/issues/515) ([#542](https://github.com/Jolls/arx/issues/542)) |
| [T#13](T.md) | M | Every test opens its own pool, checks the sentinel and loads templates, and registers cleanup by hand. | Done | [#515](https://github.com/Jolls/arx/issues/515) ([#542](https://github.com/Jolls/arx/issues/542)) |
| [T#14](T.md) | M | Redirect assertion is hand-written (status plus Location) in many tests, as in #3 and #5. | Done | [#515](https://github.com/Jolls/arx/issues/515) ([#542](https://github.com/Jolls/arx/issues/542)) |
| [T#15](T.md) | M | Two seeding styles coexist: through the handler (smoke) and direct SQL (integration_test.go). | Done | [#515](https://github.com/Jolls/arx/issues/515) ([#542](https://github.com/Jolls/arx/issues/542)) |
