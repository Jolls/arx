package parts

// The BOM cost engine (#523, B1#3): per-line leaf cost, the memoized cost rollup, and the
// qty-break-aware cost to build N. The tree walks are pure; the Service methods load the BOM
// tree (one query) and prices, then run them.

import (
	"cmp"
	"context"
	"slices"

	"github.com/shopspring/decimal"
)

// LeafCost picks the per-line unit cost and CostSource label for a BOM row,
// shared by the read-only BOM view and CSV export.
// Assembly rows use the stored rollup; leaf rows prefer the preferred-supplier
// price (0 = none), else current_cost — labelled "labor" for OPS lines whose current_cost
// is an hourly rate. Mirrors the leaf-cost rule in RollupCost.
func LeafCost(childHasBOM bool, lastRollupCost decimal.Decimal, preferredPrice decimal.Decimal, currentCost decimal.Decimal, category string) (decimal.Decimal, string) {
	if childHasBOM {
		if lastRollupCost.IsPositive() {
			return lastRollupCost, "rollup"
		}
		return decimal.Zero, "missing"
	}
	if preferredPrice.IsPositive() {
		return preferredPrice, "price"
	}
	if currentCost.IsPositive() {
		if category == "OPS" {
			return currentCost, "labor"
		}
		return currentCost, "current_cost"
	}
	return decimal.Zero, "missing"
}

// RollupResult is one part's rolled-up cost; Cycle reports a cycle below it.
type RollupResult struct {
	Cost  decimal.Decimal
	Cycle bool
}

// RollupCost computes the rolled-up cost for part pnid from the whole BOM tree,
// loaded in one query. visited is path-scoped for cycle detection; memo is global
// to the walk, and once a node is computed its result is reused.
func (s *Service) RollupCost(ctx context.Context, pnid int, visited map[int]bool, memo map[int]RollupResult) (RollupResult, error) {
	tree, err := s.ListBOMTree(ctx, pnid)
	if err != nil {
		return RollupResult{}, err
	}
	return rollupWalk(tree, pnid, visited, memo), nil
}

// rollupWalk is RollupCost's in-memory recursion over a ListBOMTree result.
// visited is path-scoped (defer-deleted on return) for cycle detection.
func rollupWalk(tree map[int][]BOMTreeEdge, pnid int, visited map[int]bool, memo map[int]RollupResult) RollupResult {
	if visited[pnid] {
		return RollupResult{Cycle: true}
	}
	if res, ok := memo[pnid]; ok {
		return res
	}
	visited[pnid] = true
	defer delete(visited, pnid)

	var total decimal.Decimal
	var hasCycle bool
	for _, e := range tree[pnid] {
		var unitCost decimal.Decimal
		if e.HasBOM {
			res := rollupWalk(tree, e.ComponentID, visited, memo)
			if res.Cycle {
				hasCycle = true
			}
			unitCost = res.Cost
		} else {
			unitCost, _ = LeafCost(false, decimal.Zero, e.PreferredPrice, e.CurrentCost, "")
		}
		total = total.Add(unitCost.Mul(e.Qty))
	}

	result := RollupResult{Cost: total, Cycle: hasCycle}
	memo[pnid] = result
	return result
}

// pickTier selects the tier with the largest PackSize <= qty. Returns ok=false
// if qty is below every tier's PackSize (or there are no tiers at all).
func pickTier(tiers []PriceTier, qty decimal.Decimal) (unitPrice, packSize decimal.Decimal, ok bool) {
	found := false
	for _, t := range tiers {
		if t.PackSize.LessThanOrEqual(qty) && (!found || t.PackSize.GreaterThan(packSize)) {
			unitPrice, packSize, found = t.PriceEA, t.PackSize, true
		}
	}
	return unitPrice, packSize, found
}

// BuildCostLine is one leaf part's line in a cost-to-build result.
type BuildCostLine struct {
	PNID        int
	PartNumber  string
	Description string
	QtyNeeded   decimal.Decimal
	PackSize    decimal.Decimal
	UnitPrice   decimal.Decimal
	ExtCost     decimal.Decimal
	Source      string // "price" | "missing"
}

// BuildCostResult is BuildCost's answer; Cycle means the BOM has a cycle and Lines is empty.
type BuildCostResult struct {
	Lines []BuildCostLine
	Total decimal.Decimal
	Cycle bool
}

// aggregateLeafQty walks the BOM tree from pnid, multiplying qty by parentQty at
// each level, and sums extended quantity into leaves (parts with no BOM) by pnid.
// The tree is loaded in one query; visited is path-scoped for cycle detection,
// matching RollupCost.
func (s *Service) aggregateLeafQty(ctx context.Context, pnid int, parentQty decimal.Decimal, visited map[int]bool, leaves map[int]decimal.Decimal) (bool, error) {
	tree, err := s.ListBOMTree(ctx, pnid)
	if err != nil {
		return false, err
	}
	return leafQtyWalk(tree, pnid, parentQty, visited, leaves), nil
}

// leafQtyWalk is aggregateLeafQty's in-memory recursion over a ListBOMTree result.
func leafQtyWalk(tree map[int][]BOMTreeEdge, pnid int, parentQty decimal.Decimal, visited map[int]bool, leaves map[int]decimal.Decimal) bool {
	if visited[pnid] {
		return true
	}
	visited[pnid] = true
	defer delete(visited, pnid)

	var hasCycle bool
	for _, e := range tree[pnid] {
		extQty := e.Qty.Mul(parentQty)
		if e.HasBOM {
			if leafQtyWalk(tree, e.ComponentID, extQty, visited, leaves) {
				// A cycle anywhere in the tree makes the whole walk's result
				// discardable (BuildCost returns Cycle:true without using
				// leaves), so skip the rest of this node's siblings.
				hasCycle = true
				break
			}
		} else {
			leaves[e.ComponentID] = leaves[e.ComponentID].Add(extQty)
		}
	}
	return hasCycle
}

// partSupplierKey identifies one part+supplier pairing, used to key batched
// price-tier lookups in BuildCost's Pass 2.
type partSupplierKey struct {
	PartID     int
	SupplierID int
}

// BuildCost computes the consolidated cost to build qty units of pnid: it
// aggregates each leaf part's total demand across every occurrence in the tree
// (Pass 1), then prices each leaf once at its aggregated qty using the largest
// qualifying pack_size tier for the part's default supplier (Pass 2). Leaves
// below every tier's pack_size are reported as "missing" — no current_cost
// fallback, no extrapolation. Pass 2 batches its part and price lookups, so
// pricing N leaves costs O(1) round trips instead of O(N).
func (s *Service) BuildCost(ctx context.Context, pnid int, qty decimal.Decimal) (BuildCostResult, error) {
	leaves := map[int]decimal.Decimal{}
	hasCycle, err := s.aggregateLeafQty(ctx, pnid, qty, map[int]bool{}, leaves)
	if err != nil {
		return BuildCostResult{}, err
	}
	if hasCycle {
		return BuildCostResult{Cycle: true}, nil
	}

	ids := make([]int, 0, len(leaves))
	for id := range leaves {
		ids = append(ids, id)
	}
	partInfo, err := s.BuildCostParts(ctx, ids)
	if err != nil {
		return BuildCostResult{}, err
	}
	tierRows, err := s.ActivePriceTiers(ctx, ids)
	if err != nil {
		return BuildCostResult{}, err
	}
	priceTiers := map[partSupplierKey][]PriceTier{}
	for _, t := range tierRows {
		key := partSupplierKey{PartID: t.PartID, SupplierID: t.SupplierID}
		priceTiers[key] = append(priceTiers[key], t)
	}

	var result BuildCostResult
	for childID, totalQty := range leaves {
		info := partInfo[childID]
		line := BuildCostLine{
			PNID: childID, PartNumber: info.PartNumber, Description: info.Description,
			QtyNeeded: totalQty, Source: "missing",
		}

		if info.DefaultSupplierID != nil {
			tiers := priceTiers[partSupplierKey{PartID: childID, SupplierID: *info.DefaultSupplierID}]
			if unitPrice, packSize, ok := pickTier(tiers, totalQty); ok {
				line.UnitPrice = unitPrice
				line.PackSize = packSize
				line.ExtCost = unitPrice.Mul(totalQty)
				line.Source = "price"
			}
		}

		result.Total = result.Total.Add(line.ExtCost)
		result.Lines = append(result.Lines, line)
	}
	slices.SortFunc(result.Lines, func(a, b BuildCostLine) int { return cmp.Compare(a.PartNumber, b.PartNumber) })
	return result, nil
}
