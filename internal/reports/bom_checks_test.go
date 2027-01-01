package reports

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// loopEdges builds edges from "A>B" pairs; a part's id is given by the first time it is seen.
func loopEdges(pairs ...string) []BOMEdge {
	ids := map[string]int{}
	id := func(n string) int {
		if ids[n] == 0 {
			ids[n] = len(ids) + 1
		}
		return ids[n]
	}
	var out []BOMEdge
	for _, p := range pairs {
		a, b, _ := strings.Cut(p, ">")
		out = append(out, BOMEdge{id(a), a, id(b), b})
	}
	return out
}

func loopNames(loops [][]BOMLoopPart) []string {
	var out []string
	for _, l := range loops {
		var names []string
		for _, p := range l {
			names = append(names, p.PartNumber)
		}
		out = append(out, strings.Join(names, " "))
	}
	return out
}

func TestFindBOMLoops(t *testing.T) {
	for _, c := range []struct {
		name  string
		edges []string
		want  []string
	}{
		{"no lines", nil, nil},
		{"shared sub-assembly", []string{"A>B", "A>C", "B>D", "C>D", "D>E"}, nil},
		{"part on its own BOM", []string{"A>A", "A>B"}, []string{"A"}},
		{"starts at the first part number", []string{"C>B", "B>A", "A>C", "Z>C"}, []string{"A C B"}},
		{"same line twice", []string{"A>B", "A>B", "B>A"}, []string{"A B"}},
		// B↔C is the shortest; A is only in the longer loop.
		{"shortest first, then parts not covered", []string{"A>B", "B>C", "C>A", "C>B"}, []string{"A B C", "B C"}},
		{"one loop covers all", []string{"A>B", "B>A", "B>B"}, []string{"A B", "B"}},
		{"two separate loops", []string{"M>N", "N>M", "B>C", "C>B", "B>M"}, []string{"B C", "M N"}},
	} {
		edges := loopEdges(c.edges...)
		for range 20 { // the result doesn't depend on the order of the lines
			if got := loopNames(FindBOMLoops(edges)); !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s: %q, want %q", c.name, got, c.want)
				break
			}
			rand.Shuffle(len(edges), func(i, j int) { edges[i], edges[j] = edges[j], edges[i] })
		}
	}
}

// Layers of shared sub-assemblies have exponentially many paths; the search must not walk them.
func TestFindBOMLoops_LargeSharedBOM(t *testing.T) {
	layers := func(n int) (pairs []string) {
		for i := range n - 1 {
			for _, a := range []string{"a", "b"} {
				for _, b := range []string{"a", "b"} {
					pairs = append(pairs, fmt.Sprintf("%s%04d>%s%04d", a, i, b, i+1))
				}
			}
		}
		return pairs
	}
	if got := FindBOMLoops(loopEdges(layers(5000)...)); got != nil {
		t.Errorf("no loop: got %d loops", len(got))
	}
	// Lines back to the top put every part in a loop, except b0000, which is on no BOM.
	const n = 100
	loops := FindBOMLoops(loopEdges(append(layers(n), fmt.Sprintf("a%04d>a0000", n-1), fmt.Sprintf("b%04d>a0000", n-1))...))
	in := map[string]bool{}
	for _, l := range loops {
		if !strings.HasPrefix(l[0].PartNumber, "a0000") {
			t.Fatalf("loop starts at %s, want a0000", l[0].PartNumber)
		}
		for _, p := range l {
			in[p.PartNumber] = true
		}
	}
	if len(in) != 2*n-1 {
		t.Errorf("%d parts covered, want %d", len(in), 2*n-1)
	}
	if names := loopNames(loops); len(slices.Compact(slices.Clone(names))) != len(names) {
		t.Error("a loop is reported twice")
	}
}
