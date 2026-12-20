package main

import (
	"reflect"
	"testing"

	"arx/internal/records"
)

// ResyncRecord's pure phases (#524).

func TestResyncPlan(t *testing.T) {
	steps := map[int]*records.TestStep{
		1: {ID: 1},
		2: {ID: 2, Archived: true},
		3: {ID: 3, Archived: true},
		4: {ID: 4, InstrumentTypes: "Scope"},
		5: {ID: 5, Type: 1, InstrumentTypes: "Scope"},
		6: {ID: 6},
	}
	saved := []records.TestResult{
		{ID: 20, FormRowID: 2},
		{ID: 30, FormRowID: 3, Result: "x"},
		{ID: 70, FormRowID: 7, Comment: "c"},
	}
	cases := []struct {
		name          string
		order         []int
		instrument    string
		drop, refresh []int
	}{
		{"other instrument", []int{7, 1, 2, 3, 4, 5, 6, 99}, "Meter", []int{20}, []int{1, 5, 6}},
		{"no instrument", []int{7, 1, 2, 3, 4, 5, 6, 99}, "", []int{20}, []int{1, 4, 5, 6}},
		{"duplicate ids repeat", []int{2, 2}, "", []int{20, 20}, nil},
	}
	for _, c := range cases {
		drop, refresh := resyncPlan(c.order, steps, saved, c.instrument)
		if !reflect.DeepEqual(drop, c.drop) || !reflect.DeepEqual(refresh, c.refresh) {
			t.Errorf("%s: drop %v refresh %v, want %v %v", c.name, drop, refresh, c.drop, c.refresh)
		}
	}
}

func TestClearChangedEvals(t *testing.T) {
	results := map[int]*records.TestResult{
		1: {SpecMin: "a", SpecNom: "b", SpecMax: "c"},
		2: {SpecMin: "a", SpecNom: "b", SpecMax: "c"},
	}
	steps := map[int]*records.TestStep{
		1: {SpecMin: "a", SpecNom: "B", SpecMax: "c"},
		2: {SpecMin: "A", SpecNom: "b", SpecMax: "C"},
		3: {},
	}
	stored := map[int]records.StepEvals{1: {Min: "1", Nom: "2", Max: "3"}, 2: {Min: "1", Nom: "2", Max: "3"}}
	clearChangedEvals(stored, results, steps, []int{1, 2, 3})
	want := map[int]records.StepEvals{1: {Min: "1", Nom: "", Max: "3"}, 2: {Min: "", Nom: "2", Max: ""}}
	if !reflect.DeepEqual(stored, want) {
		t.Errorf("stored = %+v, want %+v", stored, want)
	}
}
