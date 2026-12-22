//go:build integration

package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
)

// TestIntegration_BuildRFQPlan_Graph pins buildRFQPlan over a live BOM: needs sum
// across paths, sub-assemblies net stock before exploding, purchased parts are
// leaves, blank text columns read as blank, and lines group by default supplier.
func TestIntegration_BuildRFQPlan_Graph(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	var ids []int
	defer func() {
		for _, id := range ids {
			smokeExec(ctx, h, `DELETE FROM bom WHERE parent_part_id=$1 OR component_part_id=$1`, id)
		}
		for _, id := range ids {
			smokeExec(ctx, h, `DELETE FROM part WHERE id=$1`, id)
		}
	}()
	seed := func(label string, category, description, revision, reorderMin, supplierID any, stock float64) (int, string) {
		t.Helper()
		partNumber := smokeUniq("ITEST-RFQ-" + label)
		id := seedPartRow(t, h, ctx, partSeed{partNumber, map[string]any{"category": category, "description": description,
			"revision": revision, "stock_on_hand": stock, "reorder_min": reorderMin, "default_supplier_id": supplierID}})
		ids = append(ids, id)
		return id, partNumber
	}
	link := func(parent, child int, qty float64) {
		t.Helper()
		if _, err := h.execContext(ctx,
			`INSERT INTO bom (parent_part_id, component_part_id, qty) VALUES ($1,$2,$3)`, parent, child, qty); err != nil {
			t.Fatalf("seed bom %d->%d: %v", parent, child, err)
		}
	}

	root, _ := seed("ROOT", "ASM", "root", "A", nil, nil, 0)
	b1, b1PN := seed("B1", "BUY", "bought one", "B", 5.0, 1001, 1)
	sub, _ := seed("SUB", "MFG", "sub", "A", nil, nil, 1)
	c, cPN := seed("C", "RAW", "", "", nil, nil, 0)
	u, _ := seed("U", nil, "uncategorized", "A", nil, nil, 0)
	p, _ := seed("P", "BUY", "bought with bom", "A", nil, 1001, 100)
	d, _ := seed("D", "BUY", "under a bought part", "A", nil, 1001, 0)
	link(root, b1, 3)
	link(root, sub, 1)
	link(sub, b1, 2)
	link(sub, c, 4)
	link(root, u, 1)
	link(root, p, 1)
	link(p, d, 1)

	var acmeName string
	if err := h.queryRowContext(ctx, `SELECT name FROM company WHERE id = 1001`).Scan(&acmeName); err != nil {
		t.Fatalf("load supplier 1001 name: %v", err)
	}

	plan, err := h.buildRFQPlan(ctx, root, decimal.NewFromInt(2))
	if err != nil {
		t.Fatalf("buildRFQPlan: %v", err)
	}

	if len(plan.Groups) != 1 {
		t.Fatalf("groups = %+v, want one (supplier 1001)", plan.Groups)
	}
	g := plan.Groups[0]
	if g.SupplierID != 1001 || g.SupplierName != acmeName {
		t.Errorf("group = %d %q, want 1001 %q", g.SupplierID, g.SupplierName, acmeName)
	}
	if len(g.Lines) != 1 {
		t.Fatalf("group lines = %+v, want only B1 (D sits under a purchased part)", g.Lines)
	}
	l := g.Lines[0]
	// B1: 2×3 direct + (2−1 SUB stock)×2 = 8 needed; 8 − 1 stock + 5 reorder_min = 12.
	if l.Part.ID != b1 || l.Part.PartNumber != b1PN || !l.Need.Equal(decimal.NewFromInt(8)) || !l.Qty.Equal(decimal.NewFromInt(12)) {
		t.Errorf("B1 line = id %d %q need %v qty %v, want %d %q need 8 qty 12", l.Part.ID, l.Part.PartNumber, l.Need, l.Qty, b1, b1PN)
	}
	if l.Part.Description != "bought one" || l.Part.Revision != "B" || l.Part.Category != "BUY" || !l.Part.Stock.Equal(decimal.NewFromInt(1)) {
		t.Errorf("B1 fields = %+v", l.Part)
	}
	if l.Part.ReorderMin == nil || !l.Part.ReorderMin.Equal(decimal.NewFromInt(5)) || l.Part.SupplierID == nil || *l.Part.SupplierID != 1001 || l.Part.HasBOM {
		t.Errorf("B1 reorder/supplier/bom = %+v", l.Part)
	}

	if len(plan.Unsupplied) != 1 {
		t.Fatalf("unsupplied = %+v, want only C", plan.Unsupplied)
	}
	cl := plan.Unsupplied[0]
	if cl.Part.ID != c || cl.Part.PartNumber != cPN || !cl.Need.Equal(decimal.NewFromInt(4)) || !cl.Qty.Equal(decimal.NewFromInt(4)) {
		t.Errorf("C line = id %d %q need %v qty %v, want %d %q need 4 qty 4", cl.Part.ID, cl.Part.PartNumber, cl.Need, cl.Qty, c, cPN)
	}
	if cl.Part.Description != "" || cl.Part.Revision != "" || cl.Part.ReorderMin != nil || cl.Part.SupplierID != nil {
		t.Errorf("C fields = %+v, want blank text, no reorder_min, no supplier", cl.Part)
	}
}

// rfqBOM seeds throwaway parts and BOM lines, removed when the test ends.
type rfqBOM struct {
	t   *testing.T
	h   *Handler
	ids []int
}

func newRFQBOM(t *testing.T, h *Handler) *rfqBOM {
	f := &rfqBOM{t: t, h: h}
	t.Cleanup(func() {
		ctx := context.Background()
		for _, id := range f.ids {
			smokeExec(ctx, h, `DELETE FROM bom WHERE parent_part_id=$1 OR component_part_id=$1`, id)
		}
		for _, id := range f.ids {
			smokeExec(ctx, h, `DELETE FROM part WHERE id=$1`, id)
		}
	})
	return f
}

// part adds a part with no stock; supplierID is nil or a company id.
func (f *rfqBOM) part(label, category string, supplierID any) (int, string) {
	f.t.Helper()
	partNumber := smokeUniq("ITEST-RFQ-" + label)
	id := seedPartRow(f.t, f.h, context.Background(), partSeed{partNumber,
		map[string]any{"category": category, "default_supplier_id": supplierID}})
	f.ids = append(f.ids, id)
	return id, partNumber
}

// link adds one of each child under parent, in order.
func (f *rfqBOM) link(parent int, children ...int) {
	f.t.Helper()
	for i, child := range children {
		if _, err := f.h.execContext(context.Background(),
			`INSERT INTO bom (parent_part_id, component_part_id, line_number, qty) VALUES ($1,$2,$3,1)`, parent, child, i+1); err != nil {
			f.t.Fatalf("seed bom %d->%d: %v", parent, child, err)
		}
	}
}

// TestIntegration_BuildRFQPlan_Cycles pins which BOM cycles are reported, and with what text:
// the root is always exploded, and nothing under a purchased part is followed.
func TestIntegration_BuildRFQPlan_Cycles(t *testing.T) {
	h := liveHandler(t)
	one := decimal.NewFromInt(1)
	wantCycle := func(t *testing.T, root int, partNumber string) {
		t.Helper()
		_, err := h.buildRFQPlan(context.Background(), root, one)
		if want := "BOM cycle detected at part " + partNumber; err == nil || err.Error() != want {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
	wantOnly := func(t *testing.T, root, partID int) {
		t.Helper()
		plan, err := h.buildRFQPlan(context.Background(), root, one)
		if err != nil {
			t.Fatalf("buildRFQPlan: %v", err)
		}
		if len(plan.Groups) != 0 || len(plan.Unsupplied) != 1 || plan.Unsupplied[0].Part.ID != partID {
			t.Errorf("plan = %+v, want only part %d, unsupplied", plan, partID)
		}
	}

	t.Run("below the root", func(t *testing.T) {
		f := newRFQBOM(t, h)
		root, _ := f.part("ROOT", "ASM", nil)
		a, aPN := f.part("A", "ASM", nil)
		b, _ := f.part("B", "ASM", nil)
		f.link(root, a)
		f.link(a, b)
		f.link(b, a)
		wantCycle(t, root, aPN)
	})
	t.Run("through the root", func(t *testing.T) {
		f := newRFQBOM(t, h)
		root, rootPN := f.part("ROOT", "ASM", nil)
		a, _ := f.part("A", "ASM", nil)
		f.link(root, a)
		f.link(a, root)
		wantCycle(t, root, rootPN)
	})
	t.Run("under a purchased part is not followed", func(t *testing.T) {
		f := newRFQBOM(t, h)
		root, _ := f.part("ROOT", "ASM", nil)
		bought, _ := f.part("BOUGHT", "BUY", nil)
		a, _ := f.part("A", "ASM", nil)
		f.link(root, bought)
		f.link(bought, a)
		f.link(a, bought)
		wantOnly(t, root, bought)
	})
	t.Run("purchased root is exploded", func(t *testing.T) {
		f := newRFQBOM(t, h)
		root, _ := f.part("ROOT", "BUY", nil)
		leaf, _ := f.part("LEAF", "BUY", nil)
		f.link(root, leaf)
		wantOnly(t, root, leaf)
	})
}

// TestIntegration_BuildRFQPlan_SupplierGroups pins one group per default supplier, named and
// sorted by supplier name.
func TestIntegration_BuildRFQPlan_SupplierGroups(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1002)
	b, _ := f.part("B", "BUY", 1001)
	f.link(root, a, b)

	names := map[int]string{}
	for _, id := range []int{1001, 1002} {
		var name string
		if err := h.queryRowContext(ctx, `SELECT name FROM company WHERE id=$1`, id).Scan(&name); err != nil {
			t.Fatalf("load supplier %d: %v", id, err)
		}
		names[id] = name
	}
	wantIDs := []int{1001, 1002}
	if names[1002] < names[1001] {
		wantIDs = []int{1002, 1001}
	}

	plan, err := h.buildRFQPlan(ctx, root, decimal.NewFromInt(1))
	if err != nil {
		t.Fatalf("buildRFQPlan: %v", err)
	}
	if len(plan.Groups) != 2 {
		t.Fatalf("groups = %+v, want two", plan.Groups)
	}
	for i, g := range plan.Groups {
		if g.SupplierID != wantIDs[i] || g.SupplierName != names[wantIDs[i]] || len(g.Lines) != 1 {
			t.Errorf("group %d = %+v, want supplier %d %q with one line", i, g, wantIDs[i], names[wantIDs[i]])
		}
	}
}

// TestIntegration_BuildRFQPlan_FixedQueries: the planner reads the database once, whatever the
// BOM depth, the number of suppliers, or a cycle.
func TestIntegration_BuildRFQPlan_FixedQueries(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	s1, _ := f.part("S1", "ASM", nil)
	s2, _ := f.part("S2", "ASM", nil)
	s3, _ := f.part("S3", "ASM", nil)
	a, _ := f.part("A", "BUY", 1001)
	b, _ := f.part("B", "BUY", 1002)
	f.link(root, s1)
	f.link(s1, s2)
	f.link(s2, s3)
	f.link(s3, a, b)

	plan := func(id int) (int, error) {
		st := &sqlStats{}
		_, err := h.buildRFQPlan(context.WithValue(context.Background(), ctxSQLStatsKey, st), id, decimal.NewFromInt(1))
		return st.queries, err
	}
	for name, id := range map[string]int{"four levels": root, "one level": s3} {
		if n, err := plan(id); err != nil || n != 1 {
			t.Errorf("%s: %d queries, err %v; want 1, nil", name, n, err)
		}
	}
	f.link(s3, root)
	if n, err := plan(root); err == nil || n != 1 {
		t.Errorf("cycle: %d queries, err %v; want 1 and a cycle error", n, err)
	}
}

// TestIntegration_PartCreateRFQs_ShowsCycle pins the preview's message for a cyclic BOM.
func TestIntegration_PartCreateRFQs_ShowsCycle(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	a, aPN := f.part("A", "ASM", nil)
	f.link(root, a)
	f.link(a, a)

	rec := httptest.NewRecorder()
	h.PartCreateRFQs(rec, withID(httptest.NewRequest("GET", "/part/x/create-rfqs?n=1", nil), root))
	assertStatus(t, "PartCreateRFQs", rec, 200)
	if want := "BOM cycle detected at part " + aPN; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("preview lacks %q", want)
	}
}

// TestIntegration_NextBaseNumber_ScansAllParts pins that nextBaseNumber
// suggests from every part_number under the saved config, and that
// PartsNextNumber returns the same suggestion as JSON.
func TestIntegration_NextBaseNumber_ScansAllParts(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	_, _, cleanupPart := seedThrowawayPart(t, h, ctx, "NEXTNUM")
	defer cleanupPart()

	rows, err := h.queryContext(ctx, `SELECT part_number FROM part`)
	if err != nil {
		t.Fatalf("scan part numbers: %v", err)
	}
	var all []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		all = append(all, s)
	}
	rows.Close()
	want := suggestBaseNumber(h.loadBaseNumberConfig(ctx), all)

	got, err := h.nextBaseNumber(ctx)
	if err != nil {
		t.Fatalf("nextBaseNumber: %v", err)
	}
	if got != want {
		t.Errorf("nextBaseNumber = %q, want %q", got, want)
	}

	rec := httptest.NewRecorder()
	h.PartsNextNumber(rec, httptest.NewRequest("GET", "/api/parts/next-number", nil))
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode PartsNextNumber body %q: %v", rec.Body.String(), err)
	}
	if body["suggestion"] != want || body["error"] != "" {
		t.Errorf("PartsNextNumber = %v, want suggestion %q", body, want)
	}
}
