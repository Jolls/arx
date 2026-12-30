package parts

import (
	"testing"

	"github.com/shopspring/decimal"
)

func d(f float64) decimal.Decimal { return decimal.NewFromFloat(f) }

// noPref is the absence of a preferred-supplier price.
const noPref = 0.0

func TestBOMLeafCost(t *testing.T) {
	cases := []struct {
		name        string
		childHasBOM bool
		lastRollup  float64
		preferred   float64
		currentCost float64
		category    string
		wantCost    float64
		wantSource  string
	}{
		// Assemblies use the stored rollup result.
		{"assembly with rollup", true, 12.5, noPref, 0, "ASM", 12.5, "rollup"},
		{"assembly never rolled", true, 0, noPref, 99, "ASM", 0, "missing"},

		// Leaf with a preferred-supplier price uses it over current_cost.
		{"leaf preferred price", false, 0, 3.25, 9.99, "BUY", 3.25, "price"},

		// Labor (OPS) lines have no price row — the hourly rate is current_cost.
		{"OPS labor rate", false, 0, noPref, 85, "OPS", 85, "labor"},
		{"OPS with zero rate", false, 0, noPref, 0, "OPS", 0, "missing"},

		// Ordinary leaf without a preferred price falls back to current_cost.
		{"leaf current_cost fallback", false, 0, noPref, 4.5, "BUY", 4.5, "current_cost"},
		{"leaf no cost at all", false, 0, noPref, 0, "BUY", 0, "missing"},

		// A preferred row of 0 is treated as no price (fall back to current_cost).
		{"preferred zero falls back", false, 0, 0, 7, "BUY", 7, "current_cost"},
	}
	for _, c := range cases {
		gotCost, gotSrc := LeafCost(c.childHasBOM, d(c.lastRollup), d(c.preferred), d(c.currentCost), c.category)
		if !gotCost.Equal(d(c.wantCost)) || gotSrc != c.wantSource {
			t.Errorf("%s: LeafCost = (%s, %q), want (%.4f, %q)",
				c.name, gotCost, gotSrc, c.wantCost, c.wantSource)
		}
	}
}

func TestPickTier(t *testing.T) {
	tiers := []PriceTier{
		{PriceEA: d(0.10), PackSize: d(1)},
		{PriceEA: d(0.05), PackSize: d(100)},
		{PriceEA: d(0.03), PackSize: d(1000)},
	}
	cases := []struct {
		name      string
		tiers     []PriceTier
		qty       float64
		wantPrice float64
		wantPack  float64
		wantOK    bool
	}{
		{"below every tier", tiers, 0.5, 0, 0, false},
		{"exact match on smallest tier", tiers, 1, 0.10, 1, true},
		{"between tiers picks lower tier", tiers, 50, 0.10, 1, true},
		{"exact match on middle tier", tiers, 100, 0.05, 100, true},
		{"between middle and top picks middle", tiers, 500, 0.05, 100, true},
		{"exact match on top tier", tiers, 1000, 0.03, 1000, true},
		{"above every tier picks largest", tiers, 5000, 0.03, 1000, true},
		{"no tiers at all", nil, 100, 0, 0, false},
		{"unordered input still finds largest qualifying", []PriceTier{
			{PriceEA: d(0.03), PackSize: d(1000)},
			{PriceEA: d(0.10), PackSize: d(1)},
			{PriceEA: d(0.05), PackSize: d(100)},
		}, 500, 0.05, 100, true},
	}
	for _, c := range cases {
		gotPrice, gotPack, gotOK := pickTier(c.tiers, d(c.qty))
		if gotOK != c.wantOK || (gotOK && (!gotPrice.Equal(d(c.wantPrice)) || !gotPack.Equal(d(c.wantPack)))) {
			t.Errorf("%s: pickTier(qty=%v) = (%s, %s, %v), want (%.4f, %.4f, %v)",
				c.name, c.qty, gotPrice, gotPack, gotOK, c.wantPrice, c.wantPack, c.wantOK)
		}
	}
}

// walkTree is the repeated-sub-assembly BOM of the #278 integration tests: T -> S, M x2, S x5;
// M -> S x3; S -> L x4 (L priced 2.0).
var walkTree = map[int][]BOMTreeEdge{
	1: {{ComponentID: 3, Qty: d(1), HasBOM: true}, {ComponentID: 2, Qty: d(2), HasBOM: true}, {ComponentID: 3, Qty: d(5), HasBOM: true}},
	2: {{ComponentID: 3, Qty: d(3), HasBOM: true}},
	3: {{ComponentID: 4, Qty: d(4), PreferredPrice: d(2.0)}},
}

func TestRollupWalk_RepeatedSubAssembly(t *testing.T) {
	memo := map[int]RollupResult{}
	res := rollupWalk(walkTree, 1, map[int]bool{}, memo)
	if res.Cycle || !res.Cost.Equal(d(96)) {
		t.Errorf("rollupWalk(T) = %+v, want cost 96", res)
	}
	if len(memo) != 3 || !memo[3].Cost.Equal(d(8)) || !memo[2].Cost.Equal(d(24)) {
		t.Errorf("memo = %v, want T, M=24, S=8", memo)
	}
}

// A BOM line at quantity 0, such as a tool, adds no cost (#673).
func TestRollupWalk_ZeroQty(t *testing.T) {
	tree := map[int][]BOMTreeEdge{1: {{ComponentID: 2, Qty: d(2), CurrentCost: d(3)}, {ComponentID: 3, Qty: d(0), CurrentCost: d(1500)}}}
	if res := rollupWalk(tree, 1, map[int]bool{}, map[int]RollupResult{}); !res.Cost.Equal(d(6)) {
		t.Errorf("cost = %s, want 6", res.Cost)
	}
}

func TestRollupWalk_Cycle(t *testing.T) {
	for name, tree := range map[string]map[int][]BOMTreeEdge{
		"two node":   {1: {{ComponentID: 2, Qty: d(1), HasBOM: true}}, 2: {{ComponentID: 1, Qty: d(1), HasBOM: true}}},
		"three node": {1: {{ComponentID: 2, Qty: d(1), HasBOM: true}}, 2: {{ComponentID: 3, Qty: d(1), HasBOM: true}}, 3: {{ComponentID: 1, Qty: d(1), HasBOM: true}}},
		"self loop":  {1: {{ComponentID: 1, Qty: d(1), HasBOM: true}}},
		"below root": {1: {{ComponentID: 2, Qty: d(1), HasBOM: true}}, 2: {{ComponentID: 3, Qty: d(1), HasBOM: true}}, 3: {{ComponentID: 2, Qty: d(1), HasBOM: true}}},
	} {
		if res := rollupWalk(tree, 1, map[int]bool{}, map[int]RollupResult{}); !res.Cycle {
			t.Errorf("%s: rollupWalk cycle = false", name)
		}
		if !leafQtyWalk(tree, 1, d(1), map[int]bool{}, map[int]decimal.Decimal{}) {
			t.Errorf("%s: leafQtyWalk cycle = false", name)
		}
	}
}

func TestRollupWalk_MemoReusedAndEmptyRoot(t *testing.T) {
	if res := rollupWalk(walkTree, 1, map[int]bool{}, map[int]RollupResult{3: {Cost: d(100)}}); !res.Cost.Equal(d(100 * (1 + 3*2 + 5))) {
		t.Errorf("memoized S ignored: cost = %v", res.Cost)
	}
	memo := map[int]RollupResult{}
	if res := rollupWalk(walkTree, 99, map[int]bool{}, memo); !res.Cost.IsZero() || res.Cycle || len(memo) != 1 {
		t.Errorf("empty root = %+v memo=%v, want cost 0 memoized", res, memo)
	}
}

func TestLeafQtyWalk_RepeatedSubAssembly(t *testing.T) {
	leaves := map[int]decimal.Decimal{}
	if leafQtyWalk(walkTree, 1, d(1), map[int]bool{}, leaves) {
		t.Fatal("cycle = true")
	}
	if len(leaves) != 1 || !leaves[4].Equal(d(48)) {
		t.Errorf("leaves = %v, want {4: 48}", leaves)
	}
}
