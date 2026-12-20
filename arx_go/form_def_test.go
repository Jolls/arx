package main

import (
	"net/url"
	"testing"

	"arx/internal/records"
)

// SaveFormDef's parsing helpers (#524).

func TestResolveStepOrder(t *testing.T) {
	cases := []struct {
		order  string
		newIDs map[string]int
		want   string
	}{
		{"5, new_1 ,,7", map[string]int{"1": 10}, "5,10,7"},
		{"5,new_9", map[string]int{}, "5"},                   // a skipped row's token is dropped
		{"5", map[string]int{"10": 30, "2": 20}, "5,20,30"}, // missing ids append in row-index order
		{"", map[string]int{"0": 9}, "9"},
		{"9", map[string]int{"0": 9}, "9"}, // no duplicate
		{" 5 ,, 7 ", nil, "5,7"},
	}
	for _, c := range cases {
		if got := resolveStepOrder(c.order, c.newIDs); got != c.want {
			t.Errorf("resolveStepOrder(%q, %v) = %q, want %q", c.order, c.newIDs, got, c.want)
		}
	}
}

func TestStepDefFrom(t *testing.T) {
	vals := map[string]string{"type": "3", "parameter": " p ", "specification": "sp", "spec_nom": "no", "spec_min": "mn",
		"spec_max": "mx", "spec_units": "un", "pf_type": "pf", "default_result": "dr", "hide": "hi", "category": "ca",
		"sheet_name": "sh", "instrument_types": "it", "format": "fm", "comment": "co"}
	got := stepDefFrom(func(f string) string { return vals[f] })
	want := records.StepDef{Type: 3, Parameter: " p ", Specification: "sp", SpecNom: "no", SpecMin: "mn", SpecMax: "mx",
		SpecUnits: "un", PFType: "pf", DefaultResult: "dr", HideFormula: "hi", Category: "ca", SheetName: "sh",
		InstrumentTypes: "it", Format: "fm", Comment: "co"}
	if got != want {
		t.Errorf("stepDefFrom = %+v, want %+v", got, want)
	}
	for in, wantType := range map[string]int{"2": 2, "": 0, "abc": 0, "99999999999999999999": 0} {
		if got := stepDefFrom(func(f string) string {
			if f == "type" {
				return in
			}
			return ""
		}).Type; got != wantType {
			t.Errorf("type %q = %d, want %d", in, got, wantType)
		}
	}
}

func TestParseNewRows(t *testing.T) {
	rows := parseNewRows(url.Values{
		"new_row[0][parameter]": {" P "},
		"new_row[3]":            {"x"},
		"other":                 {"y"},
		"new_row[2][type]":      {},
		"new_row[4][bogus]":     {"z"},
	})
	if got := rows["0"]["parameter"]; got != "P" {
		t.Errorf(`rows["0"]["parameter"] = %q, want "P"`, got)
	}
	if _, ok := rows["3"]; ok || len(rows) != 3 {
		t.Errorf("rows = %v, want only 0, 2 and 4", rows)
	}
	if v, ok := rows["2"]["type"]; !ok || v != "" {
		t.Errorf(`rows["2"]["type"] = %q, %v; want "", present`, v, ok)
	}
	if _, ok := rows["4"]; !ok {
		t.Errorf(`rows["4"] missing`)
	}
}
