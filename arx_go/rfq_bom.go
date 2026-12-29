package main

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"arx/internal/contacts"
	"arx/internal/parts"
	"arx/internal/purchasing"

	"github.com/shopspring/decimal"
)

// ── Create RFQs from an assembly's BOM (#99) ─────────────────────────────────

// rfqPart is the per-part data the RFQ planner needs.
type rfqPart struct {
	ID           int
	PartNumber   string
	Description  string
	Revision     string
	Category     string
	Stock        decimal.Decimal
	ReorderMin   *decimal.Decimal
	SupplierID   *int
	SupplierName string
	HasBOM       bool
}

type bomEdge struct {
	child int
	qty   decimal.Decimal
}

// rfqLine is one purchased part to order: total Need across the BOM, and the
// computed order Qty after netting stock and reorder_min.
type rfqLine struct {
	Part rfqPart
	Need decimal.Decimal
	Qty  decimal.Decimal
}

type rfqSupplierGroup struct {
	SupplierID   int
	SupplierName string
	Lines        []rfqLine
}

type rfqPlan struct {
	Groups     []rfqSupplierGroup
	Unsupplied []rfqLine // need purchasing but have no default supplier
}

// bomPostOrder returns the parts reachable from root, each after all of its
// components (DFS post-order). A BOM cycle is an error.
func bomPostOrder(root int, edges map[int][]bomEdge, byID map[int]rfqPart) ([]int, error) {
	const (
		visiting = 1
		done     = 2
	)
	state := map[int]int{}
	var order []int
	var visit func(id int) error
	visit = func(id int) error {
		switch state[id] {
		case visiting:
			if pn := byID[id].PartNumber; pn != "" {
				return badRequest("BOM cycle detected at part " + pn)
			}
			return badRequest(fmt.Sprintf("BOM cycle detected at part id %d", id))
		case done:
			return nil
		}
		state[id] = visiting
		for _, e := range edges[id] {
			if err := visit(e.child); err != nil {
				return err
			}
		}
		state[id] = done
		order = append(order, id)
		return nil
	}
	if err := visit(root); err != nil {
		return nil, err
	}
	return order, nil
}

// planRFQLines flattens the BOM below root for n assemblies. Needs are summed
// across every path before netting, so a part used in several places is netted
// against stock once; non-purchased sub-assemblies are netted before exploding.
// Parts are visited parents-first (reverse DFS post-order) so each part's total
// need is final before it's netted. A BOM cycle is an error.
func planRFQLines(root int, n decimal.Decimal, edges map[int][]bomEdge, byID map[int]rfqPart, purchased func(category string) bool) ([]rfqLine, error) {
	order, err := bomPostOrder(root, edges, byID)
	if err != nil {
		return nil, err
	}

	need := map[int]decimal.Decimal{root: n}
	var lines []rfqLine
	for i := len(order) - 1; i >= 0; i-- {
		id := order[i]
		x := need[id]
		if id != root {
			p := byID[id]
			if purchased(p.Category) {
				if x.GreaterThan(p.Stock) {
					qty := x.Sub(p.Stock)
					if p.ReorderMin != nil && p.ReorderMin.IsPositive() {
						qty = qty.Add(*p.ReorderMin)
					}
					lines = append(lines, rfqLine{Part: p, Need: x, Qty: qty})
				}
				continue
			}
			if !p.HasBOM {
				continue
			}
			x = decimal.Max(x.Sub(p.Stock), decimal.Zero)
		}
		for _, e := range edges[id] {
			need[e.child] = need[e.child].Add(x.Mul(e.qty))
		}
	}
	slices.SortStableFunc(lines, func(a, b rfqLine) int { return cmp.Compare(a.Part.PartNumber, b.Part.PartNumber) })
	return lines, nil
}

func (h *Handler) isPurchasedCategory(code string) bool {
	for _, c := range h.st().partCategories {
		if c.Code == code {
			return c.Purchased
		}
	}
	return false
}

// loadRFQGraph loads the BOM edges below root and the part data of every
// component. Purchased parts are leaves: their own BOMs are never followed.
func (h *Handler) loadRFQGraph(ctx context.Context, root int) (map[int][]bomEdge, map[int]rfqPart, error) {
	comps, err := h.parts().ListBOMGraph(ctx, root)
	if err != nil {
		return nil, nil, err
	}
	byID := map[int]rfqPart{}
	for _, c := range comps {
		byID[c.ID] = rfqPart{ID: c.ID, PartNumber: c.PartNumber, Description: c.Description, Revision: c.Revision,
			Category: c.Category, Stock: c.Stock, ReorderMin: c.ReorderMin, SupplierID: c.SupplierID,
			SupplierName: c.SupplierName, HasBOM: c.HasBOM}
	}
	edges := map[int][]bomEdge{}
	for _, c := range comps {
		if c.ParentID != root && h.isPurchasedCategory(byID[c.ParentID].Category) {
			continue
		}
		edges[c.ParentID] = append(edges[c.ParentID], bomEdge{child: c.ID, qty: c.Qty})
	}
	return edges, byID, nil
}

// buildRFQPlan computes the purchase lines for n assemblies of root and groups
// them by default supplier.
func (h *Handler) buildRFQPlan(ctx context.Context, root int, n decimal.Decimal) (rfqPlan, error) {
	edges, byID, err := h.loadRFQGraph(ctx, root)
	if err != nil {
		return rfqPlan{}, err
	}
	lines, err := planRFQLines(root, n, edges, byID, h.isPurchasedCategory)
	if err != nil {
		return rfqPlan{}, err
	}
	var plan rfqPlan
	bySupplier := map[int]*rfqSupplierGroup{}
	for _, l := range lines {
		if l.Part.SupplierID == nil {
			plan.Unsupplied = append(plan.Unsupplied, l)
			continue
		}
		sid := *l.Part.SupplierID
		g := bySupplier[sid]
		if g == nil {
			g = &rfqSupplierGroup{SupplierID: sid, SupplierName: l.Part.SupplierName}
			bySupplier[sid] = g
		}
		g.Lines = append(g.Lines, l)
	}
	for _, g := range bySupplier {
		plan.Groups = append(plan.Groups, *g)
	}
	slices.SortFunc(plan.Groups, func(a, b rfqSupplierGroup) int { return cmp.Compare(a.SupplierName, b.SupplierName) })
	return plan, nil
}

// ── PartCreateRFQs — GET /part/{id}/create-rfqs ──────────────────────────────
// Without ?n= shows the assembly-count prompt; with it, the editable preview.

func (h *Handler) PartCreateRFQs(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "bom", nil)
	if !ok {
		return
	}
	if nStr := fv(r, "n"); nStr != "" {
		n, err := parseDecimal(nStr)
		if err != nil || !n.IsPositive() {
			data["Error"] = "Enter a number of assemblies greater than zero."
		} else if plan, err := h.buildRFQPlan(r.Context(), p.ID, n); err != nil {
			data["Error"] = h.userText(orServerErr(err, "Error planning RFQs"))
		} else {
			data["N"], data["Plan"] = nStr, plan
		}
	}
	h.render(w, r, "parts/part_create_rfqs.html", data)
}

// ── PartCreateRFQsConfirm — POST /part/{id}/create-rfqs ──────────────────────
// Creates one RFQ per supplier from the previewed lines (parallel pid/qty
// fields; removed lines are simply absent). The plan is recomputed server-side,
// so only parts it produces can be ordered.

func (h *Handler) PartCreateRFQsConfirm(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "bom")
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		h.renderError(w, r, h.userErr("Error parsing form", err))
		return
	}
	n, err := parseDecimal(fv(r, "n"))
	if err != nil || !n.IsPositive() {
		h.renderError(w, r, "Invalid number of assemblies")
		return
	}
	plan, err := h.buildRFQPlan(r.Context(), p.ID, n)
	if err != nil {
		h.renderError(w, r, h.userErr("Error planning RFQs", err))
		return
	}
	qtys := map[int]decimal.Decimal{}
	for i, pid := range r.Form["pid"] {
		pidN, _ := strconv.Atoi(pid)
		if i < len(r.Form["qty"]) {
			if q, _ := parseDecimal(r.Form["qty"][i]); q.IsPositive() {
				qtys[pidN] = q
			}
		}
	}

	// #432: read before inTx — nothing this transaction writes affects the current
	// user's PO defaults or the receiver company's contacts.
	po := purchasing.PO{}
	if u := h.currentUser(r); u != nil {
		po.Orderer = u.DisplayName
	}
	h.applyPODefaults(r, &po)

	type created struct{ Number, SupplierName string }
	var made []created
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		for _, g := range plan.Groups {
			var lines []rfqLine
			for _, l := range g.Lines {
				if q, ok := qtys[l.Part.ID]; ok {
					l.Qty = q
					lines = append(lines, l)
				}
			}
			if len(lines) == 0 {
				continue
			}
			number, err := h.insertBOMRFQ(r, tx, g, lines, p, po)
			if err != nil {
				return serverErr("Error creating RFQ for "+g.SupplierName, err)
			}
			made = append(made, created{number, g.SupplierName})
		}
		return nil
	}); err != nil {
		h.failPage(w, r, err, "Error creating RFQs")
		return
	}

	h.render(w, r, "parts/part_create_rfqs.html", map[string]any{
		"Part": p, "ActiveTab": "parts", "ActiveDetailTab": "bom",
		"Created": made, "Unsupplied": plan.Unsupplied,
	})
}

// insertBOMRFQ inserts one RFQ (status 'rfq', its own sequence number, group =
// itself) for supplier group g, with its lines and status-history row, and links
// the supplier to the parts on it.
func (h *Handler) insertBOMRFQ(r *http.Request, tx *txLogger, g rfqSupplierGroup, lines []rfqLine, root parts.Part, po purchasing.PO) (string, error) {
	ctx := r.Context()
	// #432: pur/contactsSvc are tx-backed so these reads don't need a second pool
	// connection while this handler's own save transaction is open.
	pur := purchasing.New(tx)
	contactsSvc := contacts.New(tx)
	base, err := pur.NextPONumber(ctx)
	if err != nil {
		return "", err
	}
	number := base + "R1"

	su, _ := pur.GetSupplierBasic(ctx, g.SupplierID)
	var sc contacts.Contact
	if su.DefaultContact != nil {
		for _, c := range contactSummariesForSupplier(ctx, contactsSvc, g.SupplierID) {
			if c.ID == *su.DefaultContact {
				sc = c
				break
			}
		}
	}

	now := h.userNow(r)
	zero := decimal.Zero
	rfq := purchasing.PO{Number: number, Status: "rfq", Orderer: po.Orderer,
		SupplierID: g.SupplierID, SupplierName: g.SupplierName, SupplierContact: sc.DisplayName, SupplierEmail: sc.Email,
		SupplierAddress: sc.Address, SupplierCity: sc.City, SupplierState: sc.State, SupplierZipcode: sc.Zipcode,
		SupplierCountry: sc.Country, SupplierPhoneNumber: sc.Phone1, SupplierFaxNumber: sc.Fax,
		ReceiverID: po.ReceiverID, ReceiverName: po.ReceiverName, ReceiverContact: po.ReceiverContact,
		ReceiverEmail: po.ReceiverEmail, ReceiverAddress: po.ReceiverAddress, ReceiverCity: po.ReceiverCity,
		ReceiverState: po.ReceiverState, ReceiverZipcode: po.ReceiverZipcode, ReceiverCountry: po.ReceiverCountry,
		ReceiverPhone: po.ReceiverPhone, ReceiverFax: po.ReceiverFax,
		Tax1: &zero, ShippingCost: &zero, MiscCost: &zero, InternalNotes: "Created from BOM of " + root.PartNumber,
		DateRequested: &now}
	if sc.ID > 0 {
		rfq.SupplierContactID = &sc.ID
	}
	poID, err := pur.CreatePO(ctx, rfq)
	if err != nil {
		return "", err
	}
	if err := pur.SetRFQGroup(ctx, poID, poID); err != nil {
		return "", err
	}
	if err := pur.CreatePOStatusEvent(ctx, poID, nil, "rfq", h.actorName(r)); err != nil {
		return "", err
	}
	poLines := make([]purchasing.POLine, len(lines))
	for i, l := range lines {
		poLines[i] = purchasing.POLine{LineNumber: i + 1, PartNumberSnapshot: l.Part.PartNumber,
			RevisionSnapshot: l.Part.Revision, Description: l.Part.Description, Qty: l.Qty, PartID: &l.Part.ID}
	}
	if err := pur.InsertPOLines(ctx, poID, poLines); err != nil {
		return "", err
	}
	return number, pur.LinkRFQParts(ctx, poID)
}
