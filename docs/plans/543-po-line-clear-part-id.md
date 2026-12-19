# #543 PO edit: retyping a line's part number clears its Part ID

Branch: `feature/543-po-line-clear-part-id`, off `main`.

## Change
- `arx_go/templates/pos/po_edit.html`: add `data-typeahead-clear-field="POLPNID"` to the three `[POLPNPartNumber]` inputs (duplicated `new_pol[dup{{$i}}]` rows, existing `pol[{{.ID}}]` rows, and the `new_pol[IDX]` add-row template). Do **not** add it to the `[POLDesc]` inputs (resolved: rewording a description keeps the link). The shared typeahead (`static/shared/typeahead.js`) already clears the row's `[name$="[POLPNID]"]` on `input`, as the BOM editor uses it.
- Same file, comment above `onPartSelected`: replace "Typing in the part fields does not clear POLPNID (#543)." with "Typing in the part number clears POLPNID (data-typeahead-clear-field); typing in the description does not (#543)."
- `CHANGELOG.md`: new top entry `## [0.8.158] - 2026-12-18`, `### Fixed`, one line linking #543.

No Go change: `polRowToArgs` already maps a blank `POLPNID` to nil, so the line saves `part_id` NULL, and the receive path skips lots/transactions when `PartID` is nil.

## Test plan
1. **Coverage audit:** `handlers_test.go` TestPolRowToArgs (blank/0/bad PNID → nil); `typeahead_static_test.go` TestTypeaheadPages_* via `typeaheadPageKinds` (po_edit has 6 part inputs); `po_writes_integration_test.go` (POLPNID form round trip).
2. **Characterization:** none needed; the clear-on-input mechanism is already used by the BOM editor and the blank→NULL save is covered by TestPolRowToArgs.
3. **Red tests:**
   - `typeahead_static_test.go` `typeaheadPageKinds["templates/pos/po_edit.html"]`: add `data-typeahead-clear-field="POLPNID"`: 3. Fails today (0 occurrences).
   - New `TestPOEditClearsPartIDOnPartNumberOnly` (`typeahead_static_test.go`): every `<input>` tag in po_edit.html whose name ends in `[POLPNPartNumber]` carries the attribute, and none whose name ends in `[POLDesc]` does. Fails today on the part-number half.
4. **Manual-only:** on PO edit (existing line, new line via Add, and a duplicated PO), pick a part, then type over the part number: Part ID blanks; save and reopen: Part ID stays blank. Type over the description only: Part ID unchanged. Pick from either dropdown: Part ID set.
