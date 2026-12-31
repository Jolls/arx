package main

import (
	"net/url"
	"slices"
	"testing"

	"arx/internal/purchasing"
)

func TestPlanRFQLines(t *testing.T) {
	buy := func(c string) bool { return c == "BUY" }
	p := func(id int, pn, cat string, stock float64, hasBOM bool) rfqPart {
		return rfqPart{ID: id, PartNumber: pn, Category: cat, Stock: d(stock), HasBOM: hasBOM}
	}
	qtyOf := func(t *testing.T, lines []rfqLine, id int) (float64, bool) {
		t.Helper()
		for _, l := range lines {
			if l.Part.ID == id {
				return l.Qty.InexactFloat64(), true
			}
		}
		return 0, false
	}
	edge := func(child int, qty float64) bomEdge { return bomEdge{child, d(qty)} }
	netStock := rfqOptions{Exclude: true}

	t.Run("stock covers need, quantity 0 even below reorder_min and Min Order Qty", func(t *testing.T) {
		a := p(2, "A", "BUY", 100, false)
		a.ReorderMin, a.MinIncrement = dp(120), dp(1000)
		lines, _, err := planRFQLines(1, d(5), rfqOptions{Exclude: true, TopUp: true}, map[int][]bomEdge{1: {edge(2, 1)}}, map[int]rfqPart{2: a}, buy)
		if err != nil || len(lines) != 1 || !lines[0].Covered() || lines[0].Raised() || !lines[0].Need.Equal(d(5)) {
			t.Fatalf("got %v, %v; want one covered line, need 5, qty 0", lines, err)
		}
	})

	// The README tells users to list a tool at quantity 0 so it is shown but not ordered (#673).
	t.Run("a purchased part at quantity 0 is not ordered", func(t *testing.T) {
		byID := map[int]rfqPart{2: p(2, "PLATE", "BUY", 0, false), 3: p(3, "TOOL", "BUY", 0, false)}
		lines, _, err := planRFQLines(1, d(5), netStock, map[int][]bomEdge{1: {edge(2, 1), edge(3, 0)}}, byID, buy)
		if err != nil || len(lines) != 1 || lines[0].Part.ID != 2 {
			t.Fatalf("got %v, %v; want only PLATE", lines, err)
		}
	})

	t.Run("top-up adds reorder_min to a short part", func(t *testing.T) {
		a := p(2, "A", "BUY", 10, false)
		a.ReorderMin = dp(30)
		lines, _, _ := planRFQLines(1, d(50), rfqOptions{Exclude: true, TopUp: true}, map[int][]bomEdge{1: {edge(2, 1)}}, map[int]rfqPart{2: a}, buy)
		if q, ok := qtyOf(t, lines, 2); !ok || q != 70 {
			t.Fatalf("qty = %v (found %v), want 70", q, ok)
		}
	})

	t.Run("options and Min Order Qty (#687)", func(t *testing.T) {
		for _, c := range []struct {
			name             string
			opts             rfqOptions
			need, stock, min float64
			want             float64
			raised           bool
		}{
			{"inventory ignored", rfqOptions{}, 10, 4, 8, 10, false},
			{"stock subtracted, raised to the minimum", netStock, 10, 4, 8, 8, true},
			{"topped up past the minimum", rfqOptions{Exclude: true, TopUp: true}, 10, 4, 8, 11, false},
			{"a minimum, not a multiple", netStock, 7, 0, 5, 7, false},
			{"equal to the minimum", netStock, 8, 0, 8, 8, false},
			{"stock covers the need", netStock, 4, 4, 8, 0, false},
			{"quantity 0, inventory ignored", rfqOptions{}, 0, 0, 8, 0, false},
		} {
			a := p(2, "A", "BUY", c.stock, false)
			a.ReorderMin, a.MinIncrement = dp(5), dp(c.min)
			lines, _, err := planRFQLines(1, d(1), c.opts, map[int][]bomEdge{1: {edge(2, c.need)}}, map[int]rfqPart{2: a}, buy)
			if err != nil {
				t.Fatal(err)
			}
			if q, ok := qtyOf(t, lines, 2); q != c.want || ok != (c.need != 0) || ok && lines[0].Raised() != c.raised {
				t.Errorf("%s: lines = %+v, want qty %v, raised %v", c.name, lines, c.want, c.raised)
			}
		}
	})

	t.Run("sub-assembly stock nets before exploding; shared part netted once", func(t *testing.T) {
		// root -> 2x SUB(stock 3) -> 1x C ; root -> 1x C. N=5.
		// SUB need 10, explode 7 -> C 7 + direct 5 = 12, stock 2 -> qty 10.
		edges := map[int][]bomEdge{1: {edge(2, 2), edge(3, 1)}, 2: {edge(3, 1)}}
		parts := map[int]rfqPart{2: p(2, "SUB", "ASM", 3, true), 3: p(3, "C", "BUY", 2, false)}
		lines, _, err := planRFQLines(1, d(5), netStock, edges, parts, buy)
		if err != nil {
			t.Fatal(err)
		}
		if q, ok := qtyOf(t, lines, 3); !ok || q != 10 || len(lines) != 1 {
			t.Fatalf("lines = %v, want single line qty 10", lines)
		}
	})

	t.Run("purchased part with BOM is not exploded; non-purchased no-BOM ignored", func(t *testing.T) {
		edges := map[int][]bomEdge{1: {edge(2, 1), edge(3, 1)}, 2: {edge(4, 1)}}
		parts := map[int]rfqPart{2: p(2, "B", "BUY", 0, true), 3: p(3, "LABOR", "OPS", 0, false), 4: p(4, "D", "BUY", 0, false)}
		lines, _, _ := planRFQLines(1, d(1), netStock, edges, parts, buy)
		if len(lines) != 1 || lines[0].Part.ID != 2 {
			t.Fatalf("lines = %v, want only part 2", lines)
		}
	})

	t.Run("lines sorted by part number; ties keep plan order", func(t *testing.T) {
		// Plan order is reverse post-order: 5, 4, 3, 2. Parts 4 and 5 share a part number.
		edges := map[int][]bomEdge{1: {edge(2, 1), edge(3, 1), edge(4, 1), edge(5, 1)}}
		parts := map[int]rfqPart{2: p(2, "C", "BUY", 0, false), 3: p(3, "B", "BUY", 0, false),
			4: p(4, "A", "BUY", 0, false), 5: p(5, "A", "BUY", 0, false)}
		lines, _, _ := planRFQLines(1, d(1), netStock, edges, parts, buy)
		var ids []int
		for _, l := range lines {
			ids = append(ids, l.Part.ID)
		}
		if !slices.Equal(ids, []int{5, 4, 3, 2}) {
			t.Fatalf("line part ids = %v, want [5 4 3 2]", ids)
		}
	})

	t.Run("cycle is an error naming the part", func(t *testing.T) {
		edges := map[int][]bomEdge{1: {edge(2, 1)}, 2: {edge(1, 1)}}
		for want, parts := range map[string]map[int]rfqPart{
			"BOM cycle detected at part ROOT": {2: p(2, "X", "ASM", 0, true), 1: p(1, "ROOT", "ASM", 0, true)},
			"BOM cycle detected at part id 1": {2: p(2, "X", "ASM", 0, true)},
		} {
			_, _, err := planRFQLines(1, d(1), netStock, edges, parts, buy)
			if err == nil || err.Error() != want {
				t.Fatalf("err = %v, want %q", err, want)
			}
		}
	})
}

// Purchased parts that stock covers are lines with quantity 0; a covered sub-assembly is named instead of its parts (#689).
func TestPlanRFQLines_Covered(t *testing.T) {
	buy := func(c string) bool { return c == "BUY" }
	p := func(id int, pn, cat string, stock float64, hasBOM bool) rfqPart {
		return rfqPart{ID: id, PartNumber: pn, Category: cat, Stock: d(stock), HasBOM: hasBOM}
	}
	edges := map[int][]bomEdge{
		1: {{2, d(1)}, {3, d(1)}, {4, d(1)}, {5, d(0)}, {6, d(1)}, {8, d(1)}, {9, d(1)}},
		6: {{7, d(1)}},
		9: {{10, d(1)}},
	}
	byID := map[int]rfqPart{
		2: p(2, "Z-COVERED", "BUY", 5, false), 3: p(3, "PARTLY", "BUY", 4, false), 4: p(4, "NONE", "BUY", 0, false),
		5: p(5, "ZERO-QTY", "BUY", 9, false), 6: p(6, "SUB", "ASM", 9, true), 7: p(7, "IN-SUB", "BUY", 9, false),
		8: p(8, "NOT-BOUGHT", "OPS", 9, false), 9: p(9, "SUB-PARTLY", "ASM", 2, true), 10: p(10, "A-IN-PARTLY", "BUY", 3, false),
	}
	for name, c := range map[string]struct {
		opts      rfqOptions
		want      []string
		wantLines string
	}{"stock excluded": {rfqOptions{Exclude: true}, []string{"SUB"}, "A-IN-PARTLY=0 NONE=5 PARTLY=1 Z-COVERED=0 "},
		"stock ignored": {rfqOptions{}, nil, "A-IN-PARTLY=5 IN-SUB=5 NONE=5 PARTLY=5 Z-COVERED=5 "}} {
		lines, covered, err := planRFQLines(1, d(5), c.opts, edges, byID, buy)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, x := range covered {
			got = append(got, x.PartNumber)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: covered = %q, want %q", name, got, c.want)
		}
		gotLines := ""
		for _, l := range lines {
			gotLines += l.Part.PartNumber + "=" + l.Qty.String() + " "
		}
		if gotLines != c.wantLines {
			t.Errorf("%s: lines = %q, want %q", name, gotLines, c.wantLines)
		}
	}
}

// A new supplier's quote asks for each part once, even when two quotes recorded it under different
// part numbers (renamed between them) or one has it only as typed text (#686).
func TestCopyRFQLines(t *testing.T) {
	part := 7
	line := func(pol int, id *int, pn string) purchasing.OpenRFQLine {
		return purchasing.OpenRFQLine{PolID: &pol, PartID: id, PartNumber: pn, Qty: d(1)}
	}
	got := copyRFQLines([]openQuote{
		{ID: 1, Lines: []purchasing.OpenRFQLine{line(1, &part, "OLD"), line(2, &part, "OLD"), line(3, nil, "TYPED")}},
		{ID: 2, Lines: []purchasing.OpenRFQLine{line(4, &part, "NEW"), line(5, nil, "OLD"), line(6, nil, "TYPED"), line(7, nil, "MORE")}},
	})
	var ids []int
	for _, l := range got {
		ids = append(ids, *l.PolID)
	}
	if want := []int{1, 2, 3, 7}; !slices.Equal(ids, want) {
		t.Errorf("copied lines %v, want %v", ids, want)
	}
}

func TestRFQOptionsFrom(t *testing.T) {
	for query, want := range map[string]rfqOptions{
		"":                            {Exclude: true},
		"topup=1":                     {Exclude: true, TopUp: true},
		"exclude=0":                   {},
		"exclude=0&topup=1":           {},
		"exclude=0&exclude=1":         {Exclude: true},
		"exclude=0&exclude=1&topup=1": {Exclude: true, TopUp: true},
	} {
		v, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		if got := rfqOptionsFrom(v); got != want {
			t.Errorf("%q: %+v, want %+v", query, got, want)
		}
	}
}
