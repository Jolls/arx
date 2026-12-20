package records

import (
	"testing"
)


// snap builds a snapshot row for tests.
func snap(testID int, result string, pf *bool, comment string) RecordResultSnapshot {
	return RecordResultSnapshot{FormRowID: testID, Result: result, PassFail: pf, Comment: comment}
}

func TestDiffSnapshot_NoPriorIsAllUnchanged(t *testing.T) {
	curr := []RecordResultSnapshot{snap(1, "5", new(true), ""), snap(2, "10", nil, "ok")}
	got := DiffSnapshot(curr, nil)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	for _, row := range got {
		if row.Status != "unchanged" {
			t.Errorf("test %d: status = %q, want unchanged (no prior to diff)", row.FormRowID, row.Status)
		}
	}
}

func TestDiffSnapshot_ChangedResultValue(t *testing.T) {
	prev := []RecordResultSnapshot{snap(1, "5", new(true), "")}
	curr := []RecordResultSnapshot{snap(1, "6", new(true), "")}
	got := DiffSnapshot(curr, prev)
	if got[0].Status != "changed" {
		t.Errorf("status = %q, want changed", got[0].Status)
	}
}

func TestDiffSnapshot_ChangedPassFail(t *testing.T) {
	prev := []RecordResultSnapshot{snap(1, "5", new(true), "")}
	curr := []RecordResultSnapshot{snap(1, "5", new(false), "")}
	if DiffSnapshot(curr, prev)[0].Status != "changed" {
		t.Errorf("pass_fail change not detected")
	}
}

func TestDiffSnapshot_ChangedComment(t *testing.T) {
	prev := []RecordResultSnapshot{snap(1, "5", nil, "old")}
	curr := []RecordResultSnapshot{snap(1, "5", nil, "new")}
	if DiffSnapshot(curr, prev)[0].Status != "changed" {
		t.Errorf("comment change not detected")
	}
}

func TestDiffSnapshot_AddedRow(t *testing.T) {
	prev := []RecordResultSnapshot{snap(1, "5", nil, "")}
	curr := []RecordResultSnapshot{snap(1, "5", nil, ""), snap(2, "9", nil, "")}
	got := DiffSnapshot(curr, prev)
	if got[0].Status != "unchanged" {
		t.Errorf("test 1 status = %q, want unchanged", got[0].Status)
	}
	if got[1].Status != "added" {
		t.Errorf("test 2 status = %q, want added", got[1].Status)
	}
}

func TestDiffSnapshot_ChangedSpecification(t *testing.T) {
	prev := RecordResultSnapshot{FormRowID: 1, Result: "5", Specification: "4-6"}
	curr := RecordResultSnapshot{FormRowID: 1, Result: "5", Specification: "4-6.5"}
	if DiffSnapshot([]RecordResultSnapshot{curr}, []RecordResultSnapshot{prev})[0].Status != "changed" {
		t.Errorf("specification change not detected")
	}
}

func TestDiffSnapshot_IdenticalIsUnchanged(t *testing.T) {
	prev := []RecordResultSnapshot{snap(1, "5", new(true), "note")}
	curr := []RecordResultSnapshot{snap(1, "5", new(true), "note")}
	if DiffSnapshot(curr, prev)[0].Status != "unchanged" {
		t.Errorf("identical row flagged as changed")
	}
}
