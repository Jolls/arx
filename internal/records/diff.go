package records

// DiffSnapshot annotates each row of a Complete-event result snapshot with how it changed
// vs. the previous Complete snapshot, matching on form_row_id. prev is nil for the earliest
// snapshot, in which case every row is "unchanged" (a plain baseline with nothing to diff).
func DiffSnapshot(curr, prev []RecordResultSnapshot) []SnapshotDiffRow {
	prevByTest := make(map[int]RecordResultSnapshot, len(prev))
	for _, p := range prev {
		prevByTest[p.FormRowID] = p
	}

	out := make([]SnapshotDiffRow, 0, len(curr))
	for _, row := range curr {
		status := "unchanged"
		if prev != nil {
			p, ok := prevByTest[row.FormRowID]
			switch {
			case !ok:
				status = "added"
			case row.Result != p.Result || row.Comment != p.Comment || !BoolPtrEqual(row.PassFail, p.PassFail) ||
				row.Specification != p.Specification || row.SpecUnits != p.SpecUnits || row.Parameter != p.Parameter:
				status = "changed"
			}
		}
		out = append(out, SnapshotDiffRow{RecordResultSnapshot: row, Status: status})
	}
	return out
}

// BoolPtrEqual reports whether two *bool hold the same value (both nil counts as equal).
func BoolPtrEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
