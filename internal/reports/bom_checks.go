package reports

import (
	"cmp"
	"context"
	"slices"

	"arx/internal/db"
	"arx/internal/dbq"
)

// Rows of the BOM checks.
type (
	BOMNoQuantityLine = dbq.ListBOMLinesNoQuantityRow
	InactiveBOMPart   = dbq.ListInactiveBOMPartsRow
	RepeatedBOMPart   = dbq.ListRepeatedBOMPartsRow
)

// BOMLinesNoQuantity lists the lines of active assemblies with a quantity of zero or less.
func (s *Service) BOMLinesNoQuantity(ctx context.Context) ([]BOMNoQuantityLine, error) {
	return s.q.ListBOMLinesNoQuantity(ctx)
}

// InactiveBOMParts lists the lines of active assemblies whose part is inactive.
func (s *Service) InactiveBOMParts(ctx context.Context) ([]InactiveBOMPart, error) {
	return s.q.ListInactiveBOMParts(ctx)
}

// RepeatedBOMParts lists the parts that are on two or more lines of an active assembly.
func (s *Service) RepeatedBOMParts(ctx context.Context) ([]RepeatedBOMPart, error) {
	return s.q.ListRepeatedBOMParts(ctx)
}

// BOMEdge is one BOM line as the loop search sees it: an assembly and a component on it.
type BOMEdge struct {
	ParentPartID    int
	ParentNumber    string
	ComponentPartID int
	ComponentNumber string
}

// BOMLoopPart is one part of a BOM loop. A loop lists each of its parts once: the last one has the
// first on its BOM.
type BOMLoopPart struct {
	ID         int
	PartNumber string
}

// BOMLoops returns the loops FindBOMLoops finds that have an active part. They may pass through
// inactive assemblies, which costing and building follow too.
func (s *Service) BOMLoops(ctx context.Context) ([][]BOMLoopPart, error) {
	rows, err := s.q.ListAllBOMEdges(ctx)
	active := map[int]bool{}
	loops := FindBOMLoops(db.MapRows(rows, func(r dbq.ListAllBOMEdgesRow) BOMEdge {
		active[r.ParentPartID] = r.ParentActive // every part of a loop is a parent
		return BOMEdge{r.ParentPartID, r.ParentNumber, r.ComponentPartID, r.ComponentNumber}
	}))
	return slices.DeleteFunc(loops, func(loop []BOMLoopPart) bool {
		return !slices.ContainsFunc(loop, func(p BOMLoopPart) bool { return active[p.ID] })
	}), err
}

// BOMLoopThrough returns the shortest loop from partID back to itself, starting at partID, nil when
// the part isn't below itself. A loop further down that doesn't pass through partID is ignored.
func (s *Service) BOMLoopThrough(ctx context.Context, partID int) ([]BOMLoopPart, error) {
	rows, err := s.q.ListBOMSubtreeEdges(ctx, partID)
	if err != nil {
		return nil, err
	}
	g := newBOMGraph(db.MapRows(rows, func(r dbq.ListBOMSubtreeEdgesRow) BOMEdge { return BOMEdge(r) }))
	return g.parts(g.loopThrough(partID, func(int) bool { return true })), nil
}

// FindBOMLoops returns enough loops that every part that is in one is on a returned loop: for each
// group of parts that are all below each other, the parts on their own BOM, else the shortest loop,
// then the shortest loop through each part not covered yet. Listing every loop would be exponential.
// Each loop starts at its first part number, and the loops are in part number order.
func FindBOMLoops(edges []BOMEdge) [][]BOMLoopPart {
	g := newBOMGraph(edges)
	var loops [][]BOMLoopPart
	for _, group := range g.groups() {
		in := map[int]bool{}
		for _, id := range group {
			in[id] = true
		}
		inGroup := func(id int) bool { return in[id] }
		covered := map[int]bool{}
		report := func(loop []int) {
			for _, id := range loop {
				covered[id] = true
			}
			first := 0
			for i, id := range loop {
				if g.compare(id, loop[first]) < 0 {
					first = i
				}
			}
			loops = append(loops, g.parts(slices.Concat(loop[first:], loop[:first])))
		}
		for _, id := range group {
			if slices.Contains(g.children[id], id) {
				report([]int{id})
			}
		}
		if len(group) == 1 {
			continue
		}
		if len(covered) == 0 {
			var shortest []int
			for _, id := range group {
				if loop := g.loopThrough(id, inGroup); shortest == nil || len(loop) < len(shortest) {
					shortest = loop
				}
			}
			report(shortest)
		}
		for _, id := range group {
			if !covered[id] {
				report(g.loopThrough(id, inGroup))
			}
		}
	}
	slices.SortFunc(loops, func(a, b []BOMLoopPart) int {
		return slices.CompareFunc(a, b, func(x, y BOMLoopPart) int { return cmp.Compare(x.PartNumber, y.PartNumber) })
	})
	return loops
}

// bomGraph is BOM lines by part id, each part's components in part number order.
type bomGraph struct {
	number   map[int]string
	children map[int][]int
}

func newBOMGraph(edges []BOMEdge) bomGraph {
	g := bomGraph{number: map[int]string{}, children: map[int][]int{}}
	for _, e := range edges {
		g.number[e.ParentPartID], g.number[e.ComponentPartID] = e.ParentNumber, e.ComponentNumber
		g.children[e.ParentPartID] = append(g.children[e.ParentPartID], e.ComponentPartID)
	}
	for _, c := range g.children {
		slices.SortFunc(c, g.compare)
	}
	return g
}

// compare orders part ids by part number, which is unique.
func (g bomGraph) compare(a, b int) int { return cmp.Compare(g.number[a], g.number[b]) }

// parts is ids as loop parts, nil for none.
func (g bomGraph) parts(ids []int) []BOMLoopPart {
	var out []BOMLoopPart
	for _, id := range ids {
		out = append(out, BOMLoopPart{id, g.number[id]})
	}
	return out
}

// loopThrough is a breadth-first search for the shortest path from start back to itself over the
// parts within allows. It returns the path's parts from start, nil when there is none.
func (g bomGraph) loopThrough(start int, within func(int) bool) []int {
	from := map[int]int{start: start}
	queue := []int{start}
	for i := 0; i < len(queue); i++ {
		parent := queue[i]
		for _, child := range g.children[parent] {
			if child == start {
				path := []int{parent}
				for parent != start {
					parent = from[parent]
					path = append(path, parent)
				}
				slices.Reverse(path)
				return path
			}
			if _, seen := from[child]; !seen && within(child) {
				from[child] = parent
				queue = append(queue, child)
			}
		}
	}
	return nil
}

// groups splits the assemblies and components into the sets whose parts are all below each other
// (strongly connected components, Tarjan), each in part number order. A part in no loop is alone.
func (g bomGraph) groups() [][]int {
	var out [][]int
	var stack []int
	index, low := map[int]int{}, map[int]int{}
	done := map[int]bool{}
	var visit func(int)
	visit = func(id int) {
		index[id] = len(index)
		low[id] = index[id]
		stack = append(stack, id)
		for _, child := range g.children[id] {
			if _, seen := index[child]; !seen {
				visit(child)
				low[id] = min(low[id], low[child])
			} else if !done[child] {
				low[id] = min(low[id], index[child])
			}
		}
		if low[id] == index[id] {
			i := len(stack) - 1
			for stack[i] != id {
				i--
			}
			group := slices.Clone(stack[i:])
			stack = stack[:i]
			for _, member := range group {
				done[member] = true
			}
			slices.SortFunc(group, g.compare)
			out = append(out, group)
		}
	}
	for id := range g.children { // the order of the groups doesn't matter: the loops are sorted
		if _, seen := index[id]; !seen {
			visit(id)
		}
	}
	return out
}
