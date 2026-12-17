//go:build integration

package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The seedBOM fixture (bom_integration_test.go) as a cost tree: P = 2×L1 + 0.5×L2 + 1×S + 3×L3, S = 4×L1.
// L1's only qualifying prices are supplier 1001's active 0.30@1 and 0.25@10 — its inactive 0.10 and
// supplier 1002's 0.05 must be ignored. L2 is labor (35, no supplier), L3 has every column NULL, and
// S's stored rollup (3.5) is stale.

// TestIntegration_RollupCost_Fixture: leaves cost their lowest default-supplier price, else current_cost,
// else 0; a sub-assembly is rolled up afresh, not read from its stored rollup.
func TestIntegration_RollupCost_Fixture(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	f, cleanupBOM := seedBOM(t, h)
	defer cleanupBOM()
	ctx := context.Background()

	resS, err := h.rollupCost(ctx, f.S, map[int]bool{}, map[int]rollupResult{})
	if err != nil {
		t.Fatalf("rollupCost(S): %v", err)
	}
	assertFloatEqual(t, "rollupCost(S)", resS.cost.InexactFloat64(), 1.0) // 4 × 0.25

	memo := map[int]rollupResult{}
	resP, err := h.rollupCost(ctx, f.P, map[int]bool{}, memo)
	if err != nil {
		t.Fatalf("rollupCost(P): %v", err)
	}
	if resP.cycle {
		t.Error("rollupCost(P): cycle = true, want false")
	}
	assertFloatEqual(t, "rollupCost(P)", resP.cost.InexactFloat64(), 19.0) // 2×0.25 + 0.5×35 + 1×1.0 + 3×0
	if len(memo) != 2 {
		t.Errorf("rollupCost(P) memo = %v, want exactly P and S", memo)
	}
}

// TestIntegration_BuildCost_Fixture: leaf demand is consolidated across the tree, priced at the default
// supplier's largest qualifying active tier; a leaf without a supplier or tiers is "missing".
func TestIntegration_BuildCost_Fixture(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	f, cleanupBOM := seedBOM(t, h)
	defer cleanupBOM()

	res, err := h.buildCost(context.Background(), f.P, d(10))
	if err != nil {
		t.Fatalf("buildCost(P, 10): %v", err)
	}
	want := buildCostResult{
		Lines: []buildCostLine{
			// 2×10 direct + 1×10×4 via S = 60 → the 10-pack tier.
			{PNID: f.L1, PartNumber: f.PN[f.L1], Description: "l1 desc", QtyNeeded: d(60), PackSize: d(10), UnitPrice: d(0.25), ExtCost: d(15), Source: "price"},
			{PNID: f.L2, PartNumber: f.PN[f.L2], Description: "labor desc", QtyNeeded: d(5), Source: "missing"},
			{PNID: f.L3, PartNumber: f.PN[f.L3], Description: "", QtyNeeded: d(30), Source: "missing"},
		},
		Total: d(15),
	}
	if !deepEqualDec(res, want) {
		t.Errorf("buildCost(P, 10):\n got %+v\nwant %+v", res, want)
	}
}

// TestIntegration_PartRollupCost_Fixture: the handler writes the fresh rollup to P and S with one
// timestamp and leaves the leaves untouched.
func TestIntegration_PartRollupCost_Fixture(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	f, cleanupBOM := seedBOM(t, h)
	defer cleanupBOM()
	ctx := context.Background()

	req := withID(httptest.NewRequest(http.MethodPost, fmt.Sprintf("/part/%d/rollup-cost", f.P), nil), f.P)
	rec := httptest.NewRecorder()
	h.PartRollupCost(rec, req)
	assertStatus(t, "PartRollupCost(P)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != fmt.Sprintf("/part/%d/bom", f.P) {
		t.Errorf("PartRollupCost(P): Location = %q", loc)
	}

	read := func(id int) (sql.NullFloat64, sql.NullTime) {
		var cost sql.NullFloat64
		var at sql.NullTime
		if err := h.queryRowContext(ctx,
			`SELECT last_rollup_cost, last_rollup_at FROM part WHERE id=$1`, id).Scan(&cost, &at); err != nil {
			t.Fatalf("read rollup of part %d: %v", id, err)
		}
		return cost, at
	}
	costP, atP := read(f.P)
	costS, atS := read(f.S)
	assertFloatEqual(t, "P last_rollup_cost", costP.Float64, 19.0)
	assertFloatEqual(t, "S last_rollup_cost", costS.Float64, 1.0)
	if !atP.Valid || !atS.Valid || !atP.Time.Equal(atS.Time) {
		t.Errorf("last_rollup_at: P=%v S=%v, want one shared timestamp", atP, atS)
	}
	if atS.Time.Equal(time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)) {
		t.Errorf("S last_rollup_at = %v, still the seeded value", atS.Time)
	}
	for _, id := range []int{f.L1, f.L2, f.L3} {
		if cost, at := read(id); cost.Valid || at.Valid {
			t.Errorf("leaf %d rollup = {%v %v}, want untouched NULL", id, cost, at)
		}
	}
}

// seedCyclePair inserts a throwaway two-part BOM cycle (A's BOM contains B, B's
// BOM contains A) — a scenario the static seed data deliberately doesn't have —
// and returns both part IDs plus a cleanup func that deletes the bom and part
// rows. Shared by tests that need to prove path-scoped cycle detection actually
// trips instead of recursing forever.
func seedCyclePair(t *testing.T, h *Handler, ctx context.Context) (idA, idB int, cleanup func()) {
	t.Helper()
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)

	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number) VALUES ($1) RETURNING id`,
		"ITEST-CYCLE-A-"+suffix).Scan(&idA); err != nil {
		t.Fatalf("seed part A: %v", err)
	}
	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number) VALUES ($1) RETURNING id`,
		"ITEST-CYCLE-B-"+suffix).Scan(&idB); err != nil {
		t.Fatalf("seed part B: %v", err)
	}
	cleanup = func() {
		_, _ = h.execContext(ctx, `DELETE FROM bom WHERE parent_part_id IN ($1,$2)`, idA, idB)
		_, _ = h.execContext(ctx, `DELETE FROM part WHERE id IN ($1,$2)`, idA, idB)
	}

	if _, err := h.execContext(ctx,
		`INSERT INTO bom (parent_part_id, component_part_id, qty) VALUES ($1,$2,1)`, idA, idB); err != nil {
		cleanup()
		t.Fatalf("seed bom A->B: %v", err)
	}
	if _, err := h.execContext(ctx,
		`INSERT INTO bom (parent_part_id, component_part_id, qty) VALUES ($1,$2,1)`, idB, idA); err != nil {
		cleanup()
		t.Fatalf("seed bom B->A: %v", err)
	}
	return idA, idB, cleanup
}

// TestIntegration_BuildCostConsolidation verifies the #466 qty-break build-cost
// calculation against the pinned seed BOM: part 3005 (Widget Assembly) uses screw
// 3002 directly (bom line 3901, qty 2) AND nests sub-assembly 3012 (bom line 3907,
// qty 1), which itself also directly uses screw 3002 (bom line 3908, qty 3). At a
// build qty of 300, the screw's two occurrences extend to 600 and 900 respectively
// — each individually below the 1000-pack tier (price rows 4203/4205) — but their
// consolidated demand of 1500 crosses into it. This is the entire point of
// aggregating before pricing: a per-occurrence rollup would never reach that tier.
// Read-only — buildCost does not write to the DB, so no cleanup.
func TestIntegration_BuildCostConsolidation(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	res, err := h.buildCost(ctx, 3005, d(300))
	if err != nil {
		t.Fatalf("buildCost(3005, 300): %v", err)
	}
	if res.Cycle {
		t.Fatal("buildCost(3005, 300): unexpected cycle")
	}

	byPN := map[string]buildCostLine{}
	for _, l := range res.Lines {
		byPN[l.PartNumber] = l
	}

	screw, ok := byPN["BUY-1001"]
	if !ok {
		t.Fatalf("buildCost(3005, 300): no consolidated line for BUY-1001 (ArxDev may need reseeding): %+v", res.Lines)
	}
	if !screw.QtyNeeded.Equal(d(1500)) {
		t.Errorf("BUY-1001 QtyNeeded = %v, want 1500 (600 direct + 900 via sub-assembly 3012)", screw.QtyNeeded)
	}
	if screw.Source != "price" || !screw.PackSize.Equal(d(1000)) || !screw.UnitPrice.Equal(d(0.03)) {
		t.Errorf("BUY-1001 tier = {Source:%q PackSize:%v UnitPrice:%v}, want {price 1000 0.03} — consolidated qty 1500 should cross into the 1000-pack tier",
			screw.Source, screw.PackSize, screw.UnitPrice)
	}
	if !screw.ExtCost.Equal(d(45)) {
		t.Errorf("BUY-1001 ExtCost = %v, want 45 (1500 * 0.03)", screw.ExtCost)
	}

	raw, ok := byPN["RAW-1001"]
	if !ok {
		t.Fatalf("buildCost(3005, 300): no consolidated line for RAW-1001: %+v", res.Lines)
	}
	if !raw.QtyNeeded.Equal(d(600)) || raw.Source != "price" || !raw.PackSize.Equal(d(10)) || !raw.UnitPrice.Equal(d(2.50)) {
		t.Errorf("RAW-1001 = {Qty:%v Source:%q Pack:%v Price:%v}, want {600 price 10 2.50}",
			raw.QtyNeeded, raw.Source, raw.PackSize, raw.UnitPrice)
	}

	// OPS labor (3006) has no default supplier, so it's always "missing" in this
	// mode — no current_cost fallback (decision 6b in the design plan).
	labor, ok := byPN["OPS-1001"]
	if !ok {
		t.Fatalf("buildCost(3005, 300): no consolidated line for OPS-1001: %+v", res.Lines)
	}
	if labor.Source != "missing" {
		t.Errorf("OPS-1001 Source = %q, want \"missing\" (no default supplier, no price fallback)", labor.Source)
	}
}

// TestIntegration_BuildCostBelowAllTiers exercises the "below every tier" fallback
// (decision #3 in the design plan) against the real seeded price rows, not just the
// pure pickTier unit test — proving aggregateLeafQty + buildCost actually wire the
// tier lookup correctly end to end. At a build qty of 0.001, screw 3002's
// consolidated demand (0.005) falls below its smallest tier (pack_size 1), and
// RAW-1001's demand (0.002) falls below its only tier (pack_size 10) — both must
// report "missing", not extrapolate or fall back to current_cost.
// Read-only — no cleanup.
func TestIntegration_BuildCostBelowAllTiers(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	res, err := h.buildCost(ctx, 3005, d(0.001))
	if err != nil {
		t.Fatalf("buildCost(3005, 0.001): %v", err)
	}
	if res.Cycle {
		t.Fatal("buildCost(3005, 0.001): unexpected cycle")
	}

	byPN := map[string]buildCostLine{}
	for _, l := range res.Lines {
		byPN[l.PartNumber] = l
	}

	for _, pn := range []string{"BUY-1001", "RAW-1001"} {
		line, ok := byPN[pn]
		if !ok {
			t.Fatalf("buildCost(3005, 0.001): no consolidated line for %s (ArxDev may need reseeding): %+v", pn, res.Lines)
		}
		if line.Source != "missing" {
			t.Errorf("%s Source = %q, want \"missing\" (aggregated qty %v is below every tier's pack_size)", pn, line.Source, line.QtyNeeded)
		}
		if !line.ExtCost.IsZero() {
			t.Errorf("%s ExtCost = %v, want 0 for a missing line", pn, line.ExtCost)
		}
	}
}

// TestIntegration_BuildCostCycleDetection creates a throwaway two-part cycle
// (A's BOM contains B, B's BOM contains A) — a scenario the static seed data
// deliberately doesn't have — and verifies aggregateLeafQty's path-scoped
// cycle detection actually trips instead of recursing forever.
func TestIntegration_BuildCostCycleDetection(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	idA, _, cyclesCleanup := seedCyclePair(t, h, ctx)
	defer cyclesCleanup()

	res, err := h.buildCost(ctx, idA, d(10))
	if err != nil {
		t.Fatalf("buildCost(cycle): %v", err)
	}
	if !res.Cycle {
		t.Error("buildCost(cycle): Cycle = false, want true for a self-referencing BOM")
	}
}

// TestIntegration_PartBuildCostHandler exercises the full HTTP handler (route
// param + query-string parsing + template render), not just the buildCost
// function directly — guarding against a wiring bug (e.g. wrong query key,
// template referencing a renamed field) that a function-level test can't catch.
// Uses the same pinned qty=300 scenario as TestIntegration_BuildCostConsolidation.
// Read-only — no cleanup.
func TestIntegration_PartBuildCostHandler(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	get := func(qty string) (int, string) {
		req := withID(httptest.NewRequest(http.MethodGet, "/part/3005/build-cost?qty="+qty, nil), 3005)
		rec := httptest.NewRecorder()
		h.PartBuildCost(rec, req)
		return rec.Code, rec.Body.String()
	}

	code, body := get("300")
	if code != http.StatusOK {
		t.Fatalf("PartBuildCost(qty=300): status %d, want 200", code)
	}
	for _, want := range []string{"BUY-1001", "1500", "0.0300", "45.0000", "RAW-1001", "600", "1545.0000", "Missing"} {
		if !strings.Contains(body, want) {
			t.Errorf("PartBuildCost(qty=300): body missing %q", want)
		}
	}

	for _, badQty := range []string{"0", "-5", "abc", ""} {
		_, body := get(badQty)
		if !strings.Contains(body, "Invalid build quantity") {
			t.Errorf("PartBuildCost(qty=%q): expected \"Invalid build quantity\" error, got body: %s", badQty, body)
		}
	}
}

// TestIntegration_BuildCostTierShiftsWithQty verifies a *different* qty picks a
// *different* tier for the same shared screw (3002): at qty=1, its consolidated
// demand is 2+3=5 (well below the 100 tier used at qty=300 in
// TestIntegration_BuildCostConsolidation), so it must price at the 1-unit tier
// (price row 4204, $0.10) instead. Guards against a tier rule that happens to
// work for one qty but is actually hardcoded or off-by-one.
// Read-only — no cleanup.
func TestIntegration_BuildCostTierShiftsWithQty(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	res, err := h.buildCost(ctx, 3005, d(1))
	if err != nil {
		t.Fatalf("buildCost(3005, 1): %v", err)
	}
	var screw *buildCostLine
	for i := range res.Lines {
		if res.Lines[i].PartNumber == "BUY-1001" {
			screw = &res.Lines[i]
		}
	}
	if screw == nil {
		t.Fatalf("buildCost(3005, 1): no consolidated line for BUY-1001 (ArxDev may need reseeding): %+v", res.Lines)
	}
	if !screw.QtyNeeded.Equal(d(5)) {
		t.Errorf("BUY-1001 QtyNeeded at qty=1 = %v, want 5 (2 direct + 3 via sub-assembly 3012)", screw.QtyNeeded)
	}
	if screw.Source != "price" || !screw.PackSize.Equal(d(1)) || !screw.UnitPrice.Equal(d(0.10)) {
		t.Errorf("BUY-1001 tier at qty=1 = {Source:%q PackSize:%v UnitPrice:%v}, want {price 1 0.10} — qty 5 should pick the 1-unit tier, not the 100 or 1000 tier used at higher build qtys",
			screw.Source, screw.PackSize, screw.UnitPrice)
	}
}

// TestIntegration_BuildCostDoesNotWriteRollup guards the read-only design decision
// (#7 in the design plan): running the qty-break build cost must never touch
// part.last_rollup_cost / last_rollup_at, since those columns feed the BOM tab,
// CSV export, and cost reporting under a qty=1 assumption. Runs buildCost at a
// qty (300) that would produce a very different number if it were mistakenly
// written back, then asserts the columns are byte-for-byte unchanged.
func TestIntegration_BuildCostDoesNotWriteRollup(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	readRollup := func(id int) (sql.NullFloat64, sql.NullTime) {
		var cost sql.NullFloat64
		var at sql.NullTime
		if err := h.queryRowContext(ctx,
			`SELECT last_rollup_cost, last_rollup_at FROM part WHERE id=$1`, id).Scan(&cost, &at); err != nil {
			t.Fatalf("read last_rollup_cost for part %d: %v", id, err)
		}
		return cost, at
	}

	// Check both the root (3005) and the nested sub-assembly (3012) it touches —
	// a naive "write back to every visited assembly" bug (copy-pasted from
	// rollupCost/PartRollupCost) would hit both.
	beforeCost5, beforeAt5 := readRollup(3005)
	beforeCost12, beforeAt12 := readRollup(3012)

	if _, err := h.buildCost(ctx, 3005, d(300)); err != nil {
		t.Fatalf("buildCost(3005, 300): %v", err)
	}

	afterCost5, afterAt5 := readRollup(3005)
	afterCost12, afterAt12 := readRollup(3012)

	if beforeCost5 != afterCost5 || beforeAt5 != afterAt5 {
		t.Errorf("part 3005 last_rollup_cost/at changed: before {%v %v}, after {%v %v} — buildCost must be read-only",
			beforeCost5, beforeAt5, afterCost5, afterAt5)
	}
	if beforeCost12 != afterCost12 || beforeAt12 != afterAt12 {
		t.Errorf("part 3012 last_rollup_cost/at changed: before {%v %v}, after {%v %v} — buildCost must be read-only",
			beforeCost12, beforeAt12, afterCost12, afterAt12)
	}
}

// TestIntegration_RollupCostNested covers both the flat-BOM case (3012, whose
// BOM has no sub-assemblies of its own) and the nested case (3005, which
// recurses into 3012) in one test against the static seed. Also exercises
// every leaf-cost fallback path: 3002's preferred_price is the MIN across all
// active price tiers for its default supplier (rollupCost's leaf-cost query is
// not qty-tier-aware, unlike buildCost — a legacy quirk, asserted here as
// documented behavior, not fixed), 3003/3007 fall back to current_cost (no
// price rows), and 3006 (labor, no default_supplier_id) also falls back to
// current_cost.
func TestIntegration_RollupCostNested(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	res12, err := h.rollupCost(ctx, 3012, map[int]bool{}, map[int]rollupResult{})
	if err != nil {
		t.Fatalf("rollupCost(3012): %v", err)
	}
	if res12.cycle {
		t.Error("rollupCost(3012): cycle = true, want false")
	}
	assertFloatEqual(t, "rollupCost(3012) cost", res12.cost.InexactFloat64(), 9.19)

	res5, err := h.rollupCost(ctx, 3005, map[int]bool{}, map[int]rollupResult{})
	if err != nil {
		t.Fatalf("rollupCost(3005): %v", err)
	}
	if res5.cycle {
		t.Error("rollupCost(3005): cycle = true, want false")
	}
	assertFloatEqual(t, "rollupCost(3005) cost", res5.cost.InexactFloat64(), 27.23)
}

// TestIntegration_RollupCostMemoization proves a shared memo map is reused
// rather than recomputed: pre-seeding memo[3012] with a sentinel value and
// rolling up 3005 (which references 3012 via line 3907) must return the
// sentinel unchanged instead of re-querying and recomputing 3012's real cost.
func TestIntegration_RollupCostMemoization(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	memo := map[int]rollupResult{3012: {cost: d(999), cycle: false}}
	res, err := h.rollupCost(ctx, 3005, map[int]bool{}, memo)
	if err != nil {
		t.Fatalf("rollupCost(3005) with poisoned memo: %v", err)
	}
	// 0.06 (screw) + 0.48 (o-ring) + 17.50 (labor) + 999 (poisoned 3012) = 1017.04
	assertFloatEqual(t, "rollupCost(3005) with poisoned memo[3012]=999 (memo entry must be reused, not recomputed)", res.cost.InexactFloat64(), 1017.04)
}

// TestIntegration_RollupCostCycleDetection mirrors
// TestIntegration_BuildCostCycleDetection but exercises rollupCost directly.
func TestIntegration_RollupCostCycleDetection(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	idA, _, cleanupCycle := seedCyclePair(t, h, ctx)
	defer cleanupCycle()

	res, err := h.rollupCost(ctx, idA, map[int]bool{}, map[int]rollupResult{})
	if err != nil {
		t.Fatalf("rollupCost(cycle): %v", err)
	}
	if !res.cycle {
		t.Error("rollupCost(cycle): cycle = false, want true for a self-referencing BOM")
	}
}

// TestIntegration_PartRollupCostHandler exercises the full HTTP handler
// (success path): computes the rollup for 3005 and asserts it writes
// last_rollup_cost/last_rollup_at back to every visited assembly (root 3005
// AND nested sub-assembly 3012) using one shared timestamp. Mutates static
// seed data — restores both parts' original values via defer.
func TestIntegration_PartRollupCostHandler(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	readRollup := func(id int) (sql.NullFloat64, sql.NullTime) {
		var cost sql.NullFloat64
		var at sql.NullTime
		if err := h.queryRowContext(ctx,
			`SELECT last_rollup_cost, last_rollup_at FROM part WHERE id=$1`, id).Scan(&cost, &at); err != nil {
			t.Fatalf("read last_rollup_cost for part %d: %v", id, err)
		}
		return cost, at
	}

	beforeCost5, beforeAt5 := readRollup(3005)
	beforeCost12, beforeAt12 := readRollup(3012)
	defer func() {
		if _, err := h.execContext(ctx,
			`UPDATE part SET last_rollup_cost=$1, last_rollup_at=$2 WHERE id=$3`,
			beforeCost5, beforeAt5, 3005); err != nil {
			t.Errorf("restore part 3005 last_rollup_cost/at: %v", err)
		}
		if _, err := h.execContext(ctx,
			`UPDATE part SET last_rollup_cost=$1, last_rollup_at=$2 WHERE id=$3`,
			beforeCost12, beforeAt12, 3012); err != nil {
			t.Errorf("restore part 3012 last_rollup_cost/at: %v", err)
		}
	}()

	req := withID(httptest.NewRequest(http.MethodPost, "/part/3005/rollup-cost", nil), 3005)
	rec := httptest.NewRecorder()
	h.PartRollupCost(rec, req)
	assertStatus(t, "PartRollupCost(3005)", rec, http.StatusSeeOther)

	afterCost5, afterAt5 := readRollup(3005)
	afterCost12, afterAt12 := readRollup(3012)

	if !afterCost5.Valid {
		t.Error("part 3005 last_rollup_cost after = NULL, want a value")
	} else {
		assertFloatEqual(t, "part 3005 last_rollup_cost after", afterCost5.Float64, 27.23)
	}
	if !afterCost12.Valid {
		t.Error("part 3012 last_rollup_cost after = NULL, want a value")
	} else {
		assertFloatEqual(t, "part 3012 last_rollup_cost after", afterCost12.Float64, 9.19)
	}
	if !afterAt5.Valid || !afterAt12.Valid {
		t.Fatalf("last_rollup_at not set: 3005=%v 3012=%v", afterAt5, afterAt12)
	}
	if afterAt5.Time != afterAt12.Time {
		t.Errorf("last_rollup_at differs between 3005 (%v) and 3012 (%v), want a single shared timestamp", afterAt5.Time, afterAt12.Time)
	}
	if afterAt5.Time.Equal(beforeAt5.Time) {
		t.Error("last_rollup_at for 3005 did not change")
	}
}

// TestIntegration_PartRollupCostHandlerCycleDoesNotWrite verifies the handler
// rejects a cyclic BOM without writing anything — the transaction must never
// commit when rollupCost reports a cycle.
func TestIntegration_PartRollupCostHandlerCycleDoesNotWrite(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	idA, idB, cleanupCycle := seedCyclePair(t, h, ctx)
	defer cleanupCycle()

	readRollup := func(id int) sql.NullFloat64 {
		var cost sql.NullFloat64
		if err := h.queryRowContext(ctx,
			`SELECT last_rollup_cost FROM part WHERE id=$1`, id).Scan(&cost); err != nil {
			t.Fatalf("read last_rollup_cost for part %d: %v", id, err)
		}
		return cost
	}

	req := withID(httptest.NewRequest(http.MethodPost, fmt.Sprintf("/part/%d/rollup-cost", idA), nil), idA)
	rec := httptest.NewRecorder()
	h.PartRollupCost(rec, req)

	if !strings.Contains(rec.Body.String(), "BOM contains a cycle") {
		t.Errorf("PartRollupCost(cycle): body = %q, want it to mention \"BOM contains a cycle\"", rec.Body.String())
	}

	if costA := readRollup(idA); costA.Valid {
		t.Errorf("part %d last_rollup_cost = %v after cycle rejection, want still NULL — transaction must not have committed", idA, costA)
	}
	if costB := readRollup(idB); costB.Valid {
		t.Errorf("part %d last_rollup_cost = %v after cycle rejection, want still NULL — transaction must not have committed", idB, costB)
	}
}

// TestIntegration_BuildCostNonAssemblyPart verifies calling build-cost on a part
// with no BOM (3004, MFG-1001, category MFG — BOM tab always applies for MFG but
// this part has zero BOM lines) returns zero consolidated lines rather than
// erroring — and that the handler renders the same "No BOM data found" message
// the BOM tab uses for the same case. (#675's category-tab gating blocks the BOM
// detail tab for BUY parts, so the part used here must be in a category where the
// BOM tab is always visible — see #689.)
func TestIntegration_BuildCostNonAssemblyPart(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	res, err := h.buildCost(ctx, 3004, d(10))
	if err != nil {
		t.Fatalf("buildCost(3004, 10): %v", err)
	}
	if len(res.Lines) != 0 {
		t.Errorf("buildCost(3004, 10): got %d lines, want 0 (3004 has no BOM)", len(res.Lines))
	}

	req := withID(httptest.NewRequest(http.MethodGet, "/part/3004/build-cost?qty=10", nil), 3004)
	rec := httptest.NewRecorder()
	h.PartBuildCost(rec, req)
	if !strings.Contains(rec.Body.String(), "No BOM data found") {
		t.Error("PartBuildCost(3004): expected \"No BOM data found\" message for a non-assembly part")
	}
}

// TestIntegration_BuildCostUIWiring is a lightweight content check on the two
// pieces of this feature a server-side Go test cannot otherwise observe: the
// spinner hookup and the clipboard-copy button. It doesn't prove the browser
// actually shows a spinner or writes to the OS clipboard (that needs a human /
// browser automation — see #514's resolution, which deliberately chose not to
// stand up browser automation for this project) — it only guards against the
// markup/script wiring silently breaking (e.g. a renamed function, a missing
// button id) between here and the next manual check.
func TestIntegration_BuildCostUIWiring(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	// BOM edit page: the qty form must call runBuildCost(this) on submit (spinner).
	editReq := withID(httptest.NewRequest(http.MethodGet, "/part/3005/bom/edit", nil), 3005)
	editRec := httptest.NewRecorder()
	h.PartBOMEdit(editRec, editReq)
	editBody := editRec.Body.String()
	for _, want := range []string{"Cost to Build", `onsubmit="runBuildCost(this)"`, "function runBuildCost"} {
		if !strings.Contains(editBody, want) {
			t.Errorf("PartBOMEdit: body missing %q", want)
		}
	}

	// BOM tab: Export CSV must live in the Expand/Collapse/Columns button row, not
	// the top back-button row (moved there because it exports this table).
	bomReq := withID(httptest.NewRequest(http.MethodGet, "/part/3005/bom", nil), 3005)
	bomRec := httptest.NewRecorder()
	h.PartBOM(bomRec, bomReq)
	bomBody := bomRec.Body.String()
	exportIdx := strings.Index(bomBody, "Export CSV")
	expandIdx := strings.Index(bomBody, "Expand All")
	backIdx := strings.Index(bomBody, "Back to")
	if exportIdx == -1 || expandIdx == -1 || backIdx == -1 {
		t.Fatalf("PartBOM: missing expected markers (export=%d expand=%d back=%d)", exportIdx, expandIdx, backIdx)
	}
	if !(backIdx < exportIdx && exportIdx < expandIdx) {
		t.Errorf("PartBOM: expected order Back(%d) < Export CSV(%d) < Expand All(%d) — Export CSV should sit in the table button row, after Back and before Expand All",
			backIdx, exportIdx, expandIdx)
	}

	// Build-cost results page: the copy button + TSV script must be present.
	costReq := withID(httptest.NewRequest(http.MethodGet, "/part/3005/build-cost?qty=300", nil), 3005)
	costRec := httptest.NewRecorder()
	h.PartBuildCost(costRec, costReq)
	costBody := costRec.Body.String()
	for _, want := range []string{`id="copy-build-cost"`, "Copy for Excel", "copyTableTSV("} {
		if !strings.Contains(costBody, want) {
			t.Errorf("PartBuildCost: body missing %q", want)
		}
	}
}
