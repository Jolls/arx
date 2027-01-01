//go:build integration

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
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
	sub, _ := seed("SUB", "ASM", "sub", "A", nil, nil, 1)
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

	plan, err := h.buildRFQPlan(ctx, root, decimal.NewFromInt(2), rfqOptions{Exclude: true, TopUp: true})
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
	if len(g.Lines) != 2 || g.Lines[1].Part.ID != p || !g.Lines[1].Covered() {
		t.Fatalf("group lines = %+v, want B1 and P, covered by stock (D sits under a purchased part)", g.Lines)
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

// rfqBOM seeds throwaway parts, BOM lines and supplier links, removed when the test ends.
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
			smokeExec(ctx, h, `DELETE FROM supplier_part WHERE part_id=$1`, id)
			smokeExec(ctx, h, `DELETE FROM part WHERE id=$1`, id)
		}
	})
	return f
}

// part adds a part with no stock; category is nil or a code, supplierID nil or a company id.
func (f *rfqBOM) part(label string, category, supplierID any) (int, string) {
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

// supplierLink links part to supplier with a Min Order Qty (nil for none) and a preference.
func (f *rfqBOM) supplierLink(part, supplier int, minIncrement any, preference int) {
	f.t.Helper()
	if _, err := f.h.execContext(context.Background(),
		`INSERT INTO supplier_part (part_id, supplier_id, min_increment, preference) VALUES ($1,$2,$3,$4)`,
		part, supplier, minIncrement, preference); err != nil {
		f.t.Fatalf("seed supplier link %d->%d: %v", part, supplier, err)
	}
}

// stock sets part's on-hand stock and reorder point (nil for none).
func (f *rfqBOM) stock(part int, onHand float64, reorderMin any) {
	f.t.Helper()
	if _, err := f.h.execContext(context.Background(),
		`UPDATE part SET stock_on_hand=$2, reorder_min=$3 WHERE id=$1`, part, onHand, reorderMin); err != nil {
		f.t.Fatalf("set stock of %d: %v", part, err)
	}
}

// TestIntegration_BuildRFQPlan_Cycles pins which BOM cycles are reported, and with what text:
// the root is always exploded, and nothing under a purchased part is followed.
func TestIntegration_BuildRFQPlan_Cycles(t *testing.T) {
	h := liveHandler(t)
	one := decimal.NewFromInt(1)
	wantCycle := func(t *testing.T, root int, partNumber string) {
		t.Helper()
		_, err := h.buildRFQPlan(context.Background(), root, one, rfqOptions{Exclude: true})
		if want := "BOM cycle detected at part " + partNumber; err == nil || err.Error() != want {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
	wantOnly := func(t *testing.T, root, partID int) {
		t.Helper()
		plan, err := h.buildRFQPlan(context.Background(), root, one, rfqOptions{Exclude: true})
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

	plan, err := h.buildRFQPlan(ctx, root, decimal.NewFromInt(1), rfqOptions{Exclude: true})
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
		_, err := h.buildRFQPlan(context.WithValue(context.Background(), ctxSQLStatsKey, st), id, decimal.NewFromInt(1), rfqOptions{Exclude: true})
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

// confirmRFQs posts the preview form for root; the quotes it creates are removed when the test ends.
// Like the page, it sends the current state of each RFQ chosen in vals, unless vals has one.
func confirmRFQs(t *testing.T, f *rfqBOM, root int, rootPN string, vals url.Values) *httptest.ResponseRecorder {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		const mine = `(SELECT id FROM purchase_order WHERE internal_notes=$1)`
		notes := "Created from BOM of " + rootPN
		smokeExec(ctx, f.h, `DELETE FROM po_line WHERE po_id IN `+mine, notes)
		smokeExec(ctx, f.h, `DELETE FROM purchase_order_history WHERE po_id IN `+mine, notes)
		smokeExec(ctx, f.h, `DELETE FROM purchase_order WHERE internal_notes=$1`, notes)
	})
	open, err := f.h.purchasing().ListOpenRFQLines(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range groupOpenRFQs(open) {
		if key := fmt.Sprintf("rev_%d", g.Group); !vals.Has(key) {
			vals.Set(key, g.Rev())
		}
	}
	rec := httptest.NewRecorder()
	f.h.PartCreateRFQsConfirm(rec, withID(postForm("/part/x/create-rfqs", vals), root))
	return rec
}

// bomQuotes lists the quotes created from rootPN's BOM, oldest first, as "supplier:R<n>:<part ids>".
func bomQuotes(t *testing.T, h *Handler, rootPN string) string {
	t.Helper()
	return rfqStr(t, h, `SELECT COALESCE(string_agg(supplier_id || ':' || substring(number from 'R[0-9]+$') || ':' ||
		(SELECT string_agg(part_id::text, '+' ORDER BY line_number) FROM po_line WHERE po_id=po.id), ' ' ORDER BY id), '')
		FROM purchase_order po WHERE internal_notes=$1`, "Created from BOM of "+rootPN)
}

// partLinks lists part's supplier links as "supplier:preference", "∅" for no preference.
func partLinks(t *testing.T, h *Handler, part int) string {
	t.Helper()
	return rfqStr(t, h, `SELECT COALESCE(string_agg(supplier_id || ':' || COALESCE(preference::text,'∅'), ' ' ORDER BY supplier_id), '')
		FROM supplier_part WHERE part_id=$1`, part)
}

// TestIntegration_RFQ_BOMConfirm_LinksAndKeepsPreferred: an RFQ from a BOM links its supplier to the
// part without a preference, keeps the preferred supplier, and ignores a part that isn't in the plan.
func TestIntegration_RFQ_BOMConfirm_LinksAndKeepsPreferred(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, rootPN := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1001)
	stranger, _ := f.part("X", "BUY", 1001)
	f.link(root, a)

	rec := confirmRFQs(t, f, root, rootPN, url.Values{"n": {"1"}, "pid": {strconv.Itoa(a), strconv.Itoa(stranger)},
		"qty": {"1", "1"}, "sec": {"1001", "1001"}, "sup_1001": {"1001"}})
	assertStatus(t, "PartCreateRFQsConfirm", rec, 200)
	if got, want := bomQuotes(t, h, rootPN), fmt.Sprintf("1001:R1:%d", a); got != want {
		t.Errorf("quotes = %q, want %q", got, want)
	}
	if got := partLinks(t, h, a); got != "1001:∅" {
		t.Errorf("links = %q, want 1001 without a preference", got)
	}
	if got := defaultSupplier(t, h, a); got != 1001 {
		t.Errorf("preferred supplier = %d, want 1001", got)
	}
}

// TestIntegration_RFQ_BOMConfirm_RollsBack: a failure while creating the RFQs creates nothing.
func TestIntegration_RFQ_BOMConfirm_RollsBack(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, rootPN := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1001)
	f.link(root, a)

	restore := withFault(t, h, "LinkRFQParts")
	rec := confirmRFQs(t, f, root, rootPN, url.Values{"n": {"1"}, "pid": {strconv.Itoa(a)}, "qty": {"1"},
		"sec": {"1001"}, "sup_1001": {"1001"}})
	restore()
	if want := "Error creating RFQ for Acme Fasteners"; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("response lacks %q", want)
	}
	if got := bomQuotes(t, h, rootPN); got != "" {
		t.Errorf("quotes = %q, want none", got)
	}
}

// TestIntegration_RFQ_BOMConfirm_KeepsFormQty (#687): confirming orders the quantity in the form, even
// below the supplier's Min Order Qty.
func TestIntegration_RFQ_BOMConfirm_KeepsFormQty(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, rootPN := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1001)
	f.link(root, a)
	f.supplierLink(a, 1001, 8, 1)
	confirmRFQs(t, f, root, rootPN, url.Values{"n": {"1"}, "pid": {strconv.Itoa(a)}, "qty": {"3"}, "sec": {"1001"}, "sup_1001": {"1001"}})
	if got := orderedQty(t, h, rootPN); got != "3" {
		t.Errorf("ordered qty = %q, want 3", got)
	}
}

// TestIntegration_RFQ_BOMConfirm_Covered (#687, #689): a part that stock covers is ordered when it is
// given a quantity, with inventory ignored or not. Left at 0 it isn't, nor is it reported as unordered.
func TestIntegration_RFQ_BOMConfirm_Covered(t *testing.T) {
	h := liveHandler(t)
	for _, exclude := range []string{"0", "1"} {
		f := newRFQBOM(t, h)
		root, rootPN := f.part("ROOT", "ASM", nil)
		a, _ := f.part("A", "BUY", 1001)
		b, _ := f.part("B", "BUY", 1001)
		f.link(root, a, b)
		f.stock(a, 100, nil)
		f.stock(b, 100, nil)
		confirmRFQs(t, f, root, rootPN, url.Values{"n": {"3"}, "exclude": {exclude}, "pid": {strconv.Itoa(a), strconv.Itoa(b)},
			"qty": {"3", "0"}, "sec": {"1001", "1001"}, "sup_1001": {"1001"}})
		if got := orderedQty(t, h, rootPN); got != "3" {
			t.Errorf("exclude=%s: ordered qty = %q, want 3", exclude, got)
		}
	}

	f := newRFQBOM(t, h)
	root, rootPN := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1001)
	noSupplier, _ := f.part("C", "BUY", nil)
	f.link(root, a, noSupplier)
	f.stock(noSupplier, 100, nil)
	rec := confirmRFQs(t, f, root, rootPN, url.Values{"n": {"3"}, "pid": {strconv.Itoa(a), strconv.Itoa(noSupplier)},
		"qty": {"3", "0"}, "sec": {"1001", ""}, "sup_1001": {"1001"}})
	if body := rec.Body.String(); !strings.Contains(body, "Created 1 RFQ") || strings.Contains(body, "not ordered") {
		t.Error("the result doesn't say one RFQ was created, or reports a covered part as not ordered")
	}
}

// orderedQty lists the line quantities of the quotes created from rootPN's BOM.
func orderedQty(t *testing.T, h *Handler, rootPN string) string {
	t.Helper()
	return rfqStr(t, h, `SELECT COALESCE(string_agg(trim_scale(l.qty::numeric)::text, ' ' ORDER BY l.id), '')
		FROM po_line l JOIN purchase_order po ON po.id=l.po_id WHERE po.internal_notes=$1`, "Created from BOM of "+rootPN)
}

// previewRFQs renders the Create RFQs preview of one root assembly.
func previewRFQs(t *testing.T, h *Handler, root int) string {
	t.Helper()
	return getRFQs(t, h, root, "n=1")
}

// getRFQs renders root's Create RFQs page for a query string.
func getRFQs(t *testing.T, h *Handler, root int, query string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.PartCreateRFQs(rec, withID(httptest.NewRequest("GET", "/part/x/create-rfqs?"+query, nil), root))
	assertStatus(t, "PartCreateRFQs", rec, 200)
	return rec.Body.String()
}

// previewQty is the order quantity a preview shows for part, "" when the part isn't listed.
func previewQty(body string, part int) string {
	m := regexp.MustCompile(fmt.Sprintf(`name="pid" value="%d">\s*<input[^>]*>\s*<input[^>]* name="qty"[^>]* value="([^"]*)"`, part)).FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return m[1]
}

// TestIntegration_PartCreateRFQs_QuantityOptions (#687): the two checkboxes and the preferred
// supplier's Min Order Qty on one part: need 10, stock 4, reorder point 5, Min Order Qty 8.
func TestIntegration_PartCreateRFQs_QuantityOptions(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1001)
	f.link(root, a)
	f.stock(a, 4, 5)
	f.supplierLink(a, 1001, 8, 1)
	for query, want := range map[string]string{
		"n=10":                              "8",
		"n=10&exclude=0":                    "10",
		"n=10&exclude=0&topup=1":            "10",
		"n=10&exclude=0&exclude=1":          "8",
		"n=10&exclude=0&exclude=1&topup=1":  "11",
		"n=100&exclude=0&exclude=1":         "96",
		"n=100&exclude=0&exclude=1&topup=1": "101",
	} {
		if got := previewQty(getRFQs(t, h, root, query), a); got != want {
			t.Errorf("%s: qty = %q, want %q", query, got, want)
		}
	}
}

// TestIntegration_PartCreateRFQs_ExactQty (#687): the order quantity isn't rounded, which could take
// it below the supplier's Min Order Qty.
func TestIntegration_PartCreateRFQs_ExactQty(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1001)
	f.link(root, a)
	f.supplierLink(a, 1001, 1250.24, 1)
	for query, want := range map[string]string{"n=1": "1250.24", "n=123456": "123456"} {
		if got := previewQty(getRFQs(t, h, root, query), a); got != want {
			t.Errorf("%s: qty = %q, want %q", query, got, want)
		}
	}
}

// TestIntegration_PartCreateRFQs_IgnoreStock (#687): with inventory ignored, stocked parts and the
// parts of a stocked sub-assembly are listed at the full need; a part at BOM quantity 0 isn't.
func TestIntegration_PartCreateRFQs_IgnoreStock(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	stocked, _ := f.part("STOCKED", "BUY", 1001)
	sub, _ := f.part("SUB", "ASM", nil)
	child, _ := f.part("CHILD", "BUY", 1001)
	tool, _ := f.part("TOOL", "BUY", 1001)
	f.link(root, stocked, sub, tool)
	f.link(sub, child)
	f.stock(stocked, 100, nil)
	f.stock(sub, 100, nil)
	f.supplierLink(tool, 1001, 8, 1)
	if _, err := h.execContext(context.Background(), `UPDATE bom SET qty=0 WHERE component_part_id=$1`, tool); err != nil {
		t.Fatal(err)
	}
	body := getRFQs(t, h, root, "n=3&exclude=0")
	for _, c := range []struct {
		name string
		id   int
		want string
	}{{"stocked part", stocked, "3"}, {"part of a stocked sub-assembly", child, "3"}, {"part at quantity 0", tool, ""}} {
		if got := previewQty(body, c.id); got != c.want {
			t.Errorf("%s: qty = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestIntegration_PartCreateRFQs_DuplicateSupplierLinks (#687): two links to the preferred supplier
// give one line, with the Min Order Qty of the most preferred link.
func TestIntegration_PartCreateRFQs_DuplicateSupplierLinks(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1001)
	f.link(root, a)
	f.supplierLink(a, 1001, 50, 2)
	f.supplierLink(a, 1001, 8, 1)
	body := previewRFQs(t, h, root)
	if n := strings.Count(body, fmt.Sprintf(`name="pid" value="%d"`, a)); n != 1 {
		t.Errorf("part listed %d times, want 1", n)
	}
	if got := previewQty(body, a); got != "8" {
		t.Errorf("qty = %q, want 8", got)
	}
}

// TestIntegration_PartCreateRFQs_RaisedMark (#687): only a quantity raised to Min Order Qty is marked.
func TestIntegration_PartCreateRFQs_RaisedMark(t *testing.T) {
	h := liveHandler(t)
	const shown, hidden = `<div class="form-text" data-rfq-raised>`, `<div class="form-text d-none" data-rfq-raised>`
	for n, want := range map[string]string{"n=1": shown, "n=9": hidden} {
		f := newRFQBOM(t, h)
		root, _ := f.part("ROOT", "ASM", nil)
		a, _ := f.part("A", "BUY", 1001)
		f.link(root, a)
		f.supplierLink(a, 1001, 8, 1)
		if body := getRFQs(t, h, root, n); strings.Count(body, "data-rfq-raised>") != 1 || !strings.Contains(body, want) {
			t.Errorf("%s: preview lacks %q as its only mark", n, want)
		}
	}
}

// TestIntegration_PartCreateRFQs_Checkboxes (#687): inventory is excluded until the user says
// otherwise, and the choices survive the preview, Change quantity and an error.
func TestIntegration_PartCreateRFQs_Checkboxes(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1001)
	f.link(root, a)
	for _, c := range []struct {
		query      string
		want, lack []string
	}{
		{"", []string{"data-rfq-exclude checked>", "data-rfq-topup>"}, nil},
		{"exclude=0", []string{"data-rfq-exclude>", "data-rfq-topup disabled>"}, nil},
		{"exclude=1&topup=1", []string{"data-rfq-exclude checked>", "data-rfq-topup checked>"}, nil},
		{"n=0&exclude=0", []string{"greater than zero", "data-rfq-exclude>"}, nil},
		{"n=1&exclude=0&exclude=1&topup=1", []string{`name="exclude" value="1"`, `name="topup" value="1"`, `create-rfqs?exclude=1&amp;topup=1"`}, nil},
		{"n=1&exclude=0", []string{`name="exclude" value="0"`, `create-rfqs?exclude=0"`}, []string{`name="topup"`}},
	} {
		body := getRFQs(t, h, root, c.query)
		for _, want := range c.want {
			if !strings.Contains(body, want) {
				t.Errorf("%q: page lacks %q", c.query, want)
			}
		}
		for _, lack := range c.lack {
			if strings.Contains(body, lack) {
				t.Errorf("%q: page has %q", c.query, lack)
			}
		}
	}
}

// TestIntegration_PartCreateRFQs_NothingToOrderIgnoringStock (#687): stock isn't given as the reason
// when it was ignored.
func TestIntegration_PartCreateRFQs_NothingToOrderIgnoringStock(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", nil)
	f.link(root, a)
	if _, err := h.execContext(context.Background(), `UPDATE bom SET qty=0 WHERE component_part_id=$1`, a); err != nil {
		t.Fatal(err)
	}
	if want := "the BOM needs none of its purchased parts"; !strings.Contains(getRFQs(t, h, root, "n=1&exclude=0"), want) {
		t.Errorf("preview lacks %q", want)
	}
}

// TestIntegration_PartCreateRFQs_PreviewContent: the preview shows parts with and without a
// preferred supplier.
func TestIntegration_PartCreateRFQs_PreviewContent(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	a, aPN := f.part("A", "BUY", 1001)
	b, bPN := f.part("B", "BUY", nil)
	f.link(root, a, b)
	requireContains(t, "preview", previewRFQs(t, h, root), "Acme Fasteners", aPN, bPN)
}

// TestIntegration_RFQ_BOMConfirm_SeveralSuppliers (#667): each section becomes one RFQ with a quote
// per supplier, for parts with and without a preferred supplier; no preferred supplier changes, and
// only the part left unassigned is reported as not ordered.
func TestIntegration_RFQ_BOMConfirm_SeveralSuppliers(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, rootPN := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1001)
	b, bPN := f.part("B", "BUY", nil)
	c, cPN := f.part("C", "BUY", nil)
	d, dPN := f.part("D", "BUY", nil)
	f.link(root, a, b, c, d)

	rec := confirmRFQs(t, f, root, rootPN, url.Values{"n": {"1"},
		"pid": {strconv.Itoa(a), strconv.Itoa(b), strconv.Itoa(c), strconv.Itoa(d)}, "qty": {"1", "2", "3", "4"},
		"sec": {"1001", "1001", "", "1002"}, "sup_1001": {"1001", "1002"}, "sup_1002": {"1002"}})
	assertStatus(t, "PartCreateRFQsConfirm", rec, 200)

	if got, want := bomQuotes(t, h, rootPN), fmt.Sprintf("1001:R1:%d+%d 1002:R2:%d+%d 1002:R1:%d", a, b, a, b, d); got != want {
		t.Fatalf("quotes = %q, want %q", got, want)
	}
	// Per quote: whether it shares the first quote's group, and whether it shares its base number.
	got := rfqStr(t, h, `SELECT string_agg((rfq_group_id = first_id) || '/' || (base = first_base), ' ' ORDER BY id) FROM (
		SELECT id, rfq_group_id, substring(number from '^[0-9]+') AS base, first_value(id) OVER w AS first_id,
			first_value(substring(number from '^[0-9]+')) OVER w AS first_base
		FROM purchase_order WHERE internal_notes=$1 WINDOW w AS (ORDER BY id)) q`, "Created from BOM of "+rootPN)
	if want := "true/true true/true false/false"; got != want {
		t.Errorf("same group/base as the first quote = %q, want %q", got, want)
	}
	for _, p := range []struct {
		name            string
		id, preferred   int
		links, inReport string
	}{{"A", a, 1001, "1001:∅ 1002:∅", ""}, {"B", b, 0, "1001:∅ 1002:∅", bPN}, {"C", c, 0, "", cPN}, {"D", d, 0, "1002:∅", dPN}} {
		if got := partLinks(t, h, p.id); got != p.links {
			t.Errorf("%s links = %q, want %q", p.name, got, p.links)
		}
		if got := defaultSupplier(t, h, p.id); got != p.preferred {
			t.Errorf("%s preferred supplier = %d, want %d", p.name, got, p.preferred)
		}
		if p.inReport != "" && strings.Contains(rec.Body.String(), p.inReport) != (p.name == "C") {
			t.Errorf("%s reported as not ordered = %t, want %t", p.name, p.name != "C", p.name == "C")
		}
	}
}

// TestIntegration_RFQ_BOMConfirm_Refuses (#667): one bad section refuses the whole form.
func TestIntegration_RFQ_BOMConfirm_Refuses(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, rootPN := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1001)
	b, _ := f.part("B", "BUY", nil)
	f.link(root, a, b)
	sa, sb := strconv.Itoa(a), strconv.Itoa(b)

	for _, c := range []struct {
		name string
		edit func(url.Values)
		want string
	}{
		{"unknown company", func(v url.Values) { v["sup_x"] = []string{"2147483000"} }, "Company id 2147483000 is not a supplier"},
		{"not a supplier", func(v url.Values) { v["sup_x"] = []string{"1004"} }, "Company id 1004 is not a supplier"},
		{"not a number", func(v url.Values) { v["sup_x"] = []string{"abc"} }, "Unknown supplier"},
		{"supplier twice", func(v url.Values) { v["sup_x"] = []string{"1002", "1002"} }, "A supplier is on a section twice"},
		{"no supplier", func(v url.Values) { delete(v, "sup_x") }, "A section has no supplier"},
		{"part twice", func(v url.Values) {
			v["pid"], v["qty"], v["sec"] = append(v["pid"], sb), append(v["qty"], "1"), append(v["sec"], "1001")
		}, "A part is listed twice"},
		{"missing section field", func(v url.Values) { v["sec"] = v["sec"][:1] }, "Incomplete RFQ form"},
		{"nothing assigned", func(v url.Values) { v["sec"] = []string{"", ""} }, "No RFQs to create"},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := url.Values{"n": {"1"}, "pid": {sa, sb}, "qty": {"1", "1"}, "sec": {"1001", "x"}, "sup_1001": {"1001"}, "sup_x": {"1002"}}
			c.edit(v)
			rec := confirmRFQs(t, f, root, rootPN, v)
			if !strings.Contains(rec.Body.String(), c.want) {
				t.Errorf("response lacks %q", c.want)
			}
			if got := bomQuotes(t, h, rootPN); got != "" {
				t.Errorf("quotes = %q, want none", got)
			}
		})
	}
}

// TestIntegration_RFQ_BOMConfirm_UnflaggedPreferred (#667): a part's preferred supplier can be asked
// to quote even when its company isn't flagged as a supplier.
func TestIntegration_RFQ_BOMConfirm_UnflaggedPreferred(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, rootPN := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1004)
	f.link(root, a)
	confirmRFQs(t, f, root, rootPN, url.Values{"n": {"1"}, "pid": {strconv.Itoa(a)}, "qty": {"1"}, "sec": {"1004"}, "sup_1004": {"1004"}})
	if got, want := bomQuotes(t, h, rootPN), fmt.Sprintf("1004:R1:%d", a); got != want {
		t.Errorf("quotes = %q, want %q", got, want)
	}
}

// TestIntegration_PartCreateRFQs_NothingToOrderReason (#667): the preview says why nothing can be
// ordered, and doesn't claim so when parts only lack a preferred supplier.
func TestIntegration_PartCreateRFQs_NothingToOrderReason(t *testing.T) {
	h := liveHandler(t)
	const stock, category = "stock covers the need", "no BOM part is in a Purchased category"
	for _, c := range []struct {
		name, category string
		stock          float64
		want           string // "" = no such message
	}{{"in stock", "BUY", 100, stock}, {"not purchased", "OPS", 0, category}, {"no preferred supplier", "BUY", 0, ""}} {
		t.Run(c.name, func(t *testing.T) {
			f := newRFQBOM(t, h)
			root, _ := f.part("ROOT", "ASM", nil)
			a, _ := f.part("A", c.category, nil)
			f.link(root, a)
			if _, err := h.execContext(context.Background(), `UPDATE part SET stock_on_hand=$2 WHERE id=$1`, a, c.stock); err != nil {
				t.Fatal(err)
			}
			body := previewRFQs(t, h, root)
			if got := strings.Contains(body, "Nothing to order"); got != (c.want != "") {
				t.Errorf("says nothing to order = %t, want %t", got, c.want != "")
			}
			for _, reason := range []string{stock, category} {
				if got := strings.Contains(body, reason); got != (reason == c.want) {
					t.Errorf("says %q = %t, want %t", reason, got, reason == c.want)
				}
			}
		})
	}
}

// TestIntegration_PartCreateRFQs_Covered (#689): purchased parts that stock covers are listed at
// quantity 0, and a note names the covered sub-assemblies.
func TestIntegration_PartCreateRFQs_Covered(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", 1001)
	sub, subPN := f.part("SUB", "ASM", nil)
	b, bPN := f.part("B", "BUY", 1001)
	c, _ := f.part("C", "BUY", nil)
	f.link(root, a, sub, c)
	f.link(sub, b)
	f.stock(a, 5, nil)
	f.supplierLink(a, 1001, 1000, 1)
	f.stock(sub, 5, nil)
	const mark = ">Covered by stock<"
	check := func(name, body, wantA, wantC string, wantMarks int, wantNothing bool) {
		t.Helper()
		if gotA, gotC, marks := previewQty(body, a), previewQty(body, c), strings.Count(body, mark); gotA != wantA || gotC != wantC || marks != wantMarks {
			t.Errorf("%s: qty A %q, C %q, %d marks; want %q, %q, %d", name, gotA, gotC, marks, wantA, wantC, wantMarks)
		}
		if got := strings.Contains(body, "Nothing to order"); got != wantNothing {
			t.Errorf("%s: says nothing to order = %t, want %t", name, got, wantNothing)
		}
	}

	body := previewRFQs(t, h, root)
	check("A covered", body, "0", "1", 1, false)
	requireContains(t, "preview", body, fmt.Sprintf(`Not listed, covered by stock: <a href="/part/%d">%s</a></p>`, sub, subPN))
	if strings.Contains(body, bPN) {
		t.Error("preview names a part below a covered sub-assembly")
	}
	f.stock(c, 5, nil)
	body = previewRFQs(t, h, root)
	check("all covered", body, "0", "0", 2, true)
	requireContains(t, "all covered", body, ">Create RFQs</button>")
	body = getRFQs(t, h, root, "n=1&exclude=0")
	check("inventory ignored", body, "1000", "1", 0, false)
	if strings.Contains(body, "Not listed") {
		t.Error("note shown although inventory is ignored")
	}
}

// TestIntegration_PartCreateRFQs_NotStocked (#700): receiving records stock for a part whose
// category has Inventory off, but builds never use it, so the plan ignores it. A part with no
// category counts as stocked.
func TestIntegration_PartCreateRFQs_NotStocked(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	svc, svcPN := f.part("SVC", "SVC", 1001)
	sub, _ := f.part("SUB", "DWG", nil)
	a, _ := f.part("A", "BUY", 1001)
	plain, plainPN := f.part("PLAIN", nil, nil)
	b, _ := f.part("B", "BUY", 1001)
	f.link(root, svc, sub, plain)
	f.link(sub, a)
	f.link(plain, b)
	f.stock(svc, 0, 7)
	f.stock(sub, 50, nil)
	f.stock(plain, 50, nil)

	poID, number, cl := seedThrowawayPO(t, h, ctx)
	defer cl()
	lineID := seedPOLine(t, h, ctx, poID, svc, svcPN, 10, 2.50)
	setPOStatus(t, h, ctx, poID, "sent", "approved")
	defer smokeExec(ctx, h, `DELETE FROM inventory_transaction WHERE po_line_id=$1`, lineID)
	assert302(t, "receive", poReceive(h, number, url.Values{fmt.Sprintf("recv[%d]", lineID): {"10"}}))
	if got := rfqStr(t, h, `SELECT trim_scale(stock_on_hand::numeric)::text FROM part WHERE id=$1`, svc); got != "10" {
		t.Fatalf("stock after receiving = %q, want 10", got)
	}

	for _, query := range []string{"n=4", "n=4&topup=1", "n=4&exclude=0"} {
		body := getRFQs(t, h, root, query)
		if gotSVC, gotA := previewQty(body, svc), previewQty(body, a); gotSVC != "4" || gotA != "4" {
			t.Errorf("%s: qty SVC %q, A (below DWG) %q; want 4, 4", query, gotSVC, gotA)
		}
		if strings.Contains(body, ">Covered by stock<") {
			t.Errorf("%s: says covered by stock", query)
		}
		// Need, On Hand, Reorder Point
		if !regexp.MustCompile(svcPN + `</a></td>\s*<td></td>\s*<td class="text-end">4</td>\s*<td class="text-end"></td>\s*<td class="text-end"></td>`).MatchString(body) {
			t.Errorf("%s: SVC row shows an On Hand quantity or a reorder point", query)
		}
	}
	body := getRFQs(t, h, root, "n=4")
	if got := previewQty(body, b); got != "" {
		t.Errorf("B (below a stocked part with no category) has qty %q, want it left out", got)
	}
	requireContains(t, "preview", body, fmt.Sprintf(`Not listed, covered by stock: <a href="/part/%d">%s</a></p>`, plain, plainPN))
}

// TestIntegration_PartCreateRFQs_AssignControls (#667): a BOM whose parts all lack a preferred
// supplier can still be ordered from the preview.
func TestIntegration_PartCreateRFQs_AssignControls(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	root, _ := f.part("ROOT", "ASM", nil)
	a, _ := f.part("A", "BUY", nil)
	f.link(root, a)
	body := previewRFQs(t, h, root)
	for _, want := range []string{"data-rfq-assign-btn", fmt.Sprintf(`name="pid" value="%d"`, a), `name="sec" value=""`, ">Create RFQs</button>"} {
		if !strings.Contains(body, want) {
			t.Errorf("preview lacks %q", want)
		}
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

// TestIntegration_CreateRFQs_FixtureExample: the seeded fixture 3017 orders its FAB plate, not the
// tool its BOM lists at quantity 0 (#673).
func TestIntegration_CreateRFQs_FixtureExample(t *testing.T) {
	h := liveHandler(t)
	rec := httptest.NewRecorder()
	h.PartCreateRFQs(rec, withID(httptest.NewRequest("GET", "/part/3017/create-rfqs?n=1", nil), 3017))
	body := rec.Body.String()
	if !strings.Contains(body, ">FAB-1001</a>") || strings.Contains(body, "TOOL-1001") {
		t.Errorf("status %d: lists FAB-1001 = %v, TOOL-1001 = %v; want only FAB-1001", rec.Code,
			strings.Contains(body, ">FAB-1001</a>"), strings.Contains(body, "TOOL-1001"))
	}
}
