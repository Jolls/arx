package main

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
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
	MinIncrement *decimal.Decimal // the preferred supplier's Min Order Qty
	HasBOM       bool
	NotStocked   bool // the category has Inventory off: Stock is 0 and ReorderMin nil (#700)
}

// rfqOptions are the Create RFQs checkboxes (#687).
type rfqOptions struct {
	Exclude bool // subtract stock from the need
	TopUp   bool // add a short part's reorder_min; only with Exclude
}

// rfqOptionsFrom reads the checkboxes. An unchecked box sends nothing, so the page pairs "exclude"
// with a hidden "0"; no "exclude" at all means not chosen yet, which is checked.
func rfqOptionsFrom(v url.Values) rfqOptions {
	o := rfqOptions{Exclude: !v.Has("exclude") || slices.Contains(v["exclude"], "1")}
	o.TopUp = o.Exclude && v.Get("topup") == "1"
	return o
}

type bomEdge struct {
	child int
	qty   decimal.Decimal
}

// rfqLine is one purchased part to order: total Need across the BOM, and the
// order Qty computed from it (see planRFQLines).
type rfqLine struct {
	Part rfqPart
	Need decimal.Decimal
	Qty  decimal.Decimal
	Base decimal.Decimal // Qty before raising it to the supplier's Min Order Qty
}

func (l rfqLine) Raised() bool { return l.Qty.GreaterThan(l.Base) }

// Covered: stock leaves nothing to order. The line is listed so it can still be given a quantity (#689).
func (l rfqLine) Covered() bool { return l.Qty.IsZero() }

type rfqSupplierGroup struct {
	SupplierID   int
	SupplierName string
	Lines        []rfqLine
}

type rfqPlan struct {
	Lines        []rfqLine // all of them; Groups and Unsupplied split them
	Groups       []rfqSupplierGroup
	Unsupplied   []rfqLine // need purchasing but have no preferred supplier
	CoveredSubs  []rfqPart // sub-assemblies left out because stock covers them
	HasPurchased bool      // some BOM part is in a Purchased category
}

// NothingToOrder: no part needs ordering; stock may still cover some of the Lines.
func (p rfqPlan) NothingToOrder() bool {
	return !slices.ContainsFunc(p.Lines, func(l rfqLine) bool { return !l.Covered() })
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
// need is final before it's netted. Without opts.Exclude every stock counts as 0. A short part's
// quantity then gets reorder_min added with opts.TopUp, and is raised to the preferred supplier's
// Min Order Qty. A part that stock covers has quantity 0, and coveredSubs are the sub-assemblies it covers
// (#689); both results are by part number. A BOM cycle is an error.
func planRFQLines(root int, n decimal.Decimal, opts rfqOptions, edges map[int][]bomEdge, byID map[int]rfqPart, purchased func(category string) bool) (lines []rfqLine, coveredSubs []rfqPart, err error) {
	order, err := bomPostOrder(root, edges, byID)
	if err != nil {
		return nil, nil, err
	}

	need := map[int]decimal.Decimal{root: n}
	for i := len(order) - 1; i >= 0; i-- {
		id := order[i]
		x := need[id]
		if id != root {
			p := byID[id]
			stock := p.Stock
			if !opts.Exclude {
				stock = decimal.Zero
			}
			if purchased(p.Category) {
				if x.IsPositive() && !x.GreaterThan(stock) {
					lines = append(lines, rfqLine{Part: p, Need: x})
				} else if x.GreaterThan(stock) {
					qty := x.Sub(stock)
					if opts.TopUp && p.ReorderMin != nil && p.ReorderMin.IsPositive() {
						qty = qty.Add(*p.ReorderMin)
					}
					base := qty
					if p.MinIncrement != nil && p.MinIncrement.GreaterThan(qty) {
						qty = *p.MinIncrement
					}
					lines = append(lines, rfqLine{Part: p, Need: x, Qty: qty, Base: base})
				}
				continue
			}
			if !p.HasBOM {
				continue
			}
			if x.IsPositive() && !x.GreaterThan(stock) {
				coveredSubs = append(coveredSubs, p)
			}
			x = decimal.Max(x.Sub(stock), decimal.Zero)
		}
		for _, e := range edges[id] {
			need[e.child] = need[e.child].Add(x.Mul(e.qty))
		}
	}
	slices.SortStableFunc(lines, func(a, b rfqLine) int { return cmp.Compare(a.Part.PartNumber, b.Part.PartNumber) })
	slices.SortFunc(coveredSubs, func(a, b rfqPart) int { return cmp.Compare(a.PartNumber, b.PartNumber) })
	return lines, coveredSubs, nil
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
// component. Purchased parts are leaves: their own BOMs are never followed. Receiving records stock
// whatever the category, but builds don't use it with Inventory off, so here it is dropped (#700).
func (h *Handler) loadRFQGraph(ctx context.Context, root int) (map[int][]bomEdge, map[int]rfqPart, error) {
	comps, err := h.parts().ListBOMGraph(ctx, root)
	if err != nil {
		return nil, nil, err
	}
	byID := map[int]rfqPart{}
	for _, c := range comps {
		p := rfqPart{ID: c.ID, PartNumber: c.PartNumber, Description: c.Description, Revision: c.Revision,
			Category: c.Category, Stock: c.Stock, ReorderMin: c.ReorderMin, SupplierID: c.SupplierID,
			SupplierName: c.SupplierName, MinIncrement: c.MinIncrement, HasBOM: c.HasBOM}
		if !parts.TabsForCategory(h.st().partCategories, c.Category).Inventory {
			p.NotStocked, p.Stock, p.ReorderMin = true, decimal.Zero, nil
		}
		byID[c.ID] = p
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
func (h *Handler) buildRFQPlan(ctx context.Context, root int, n decimal.Decimal, opts rfqOptions) (rfqPlan, error) {
	edges, byID, err := h.loadRFQGraph(ctx, root)
	if err != nil {
		return rfqPlan{}, err
	}
	lines, coveredSubs, err := planRFQLines(root, n, opts, edges, byID, h.isPurchasedCategory)
	if err != nil {
		return rfqPlan{}, err
	}
	plan := rfqPlan{Lines: lines, CoveredSubs: coveredSubs}
	for _, p := range byID {
		if h.isPurchasedCategory(p.Category) {
			plan.HasPurchased = true
			break
		}
	}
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
	opts := rfqOptionsFrom(r.URL.Query())
	data["Options"] = opts
	if nStr := fv(r, "n"); nStr != "" {
		n, err := parseDecimal(nStr)
		if err != nil || !n.IsPositive() {
			data["Error"] = "Enter a number of assemblies greater than zero."
		} else {
			var plan rfqPlan
			var open []purchasing.OpenRFQLine
			err := parallel(r.Context(),
				func(ctx context.Context) (err error) { plan, err = h.buildRFQPlan(ctx, p.ID, n, opts); return },
				func(ctx context.Context) (err error) {
					open, err = h.purchasing().ListOpenRFQLines(ctx, nil)
					return pageErr("Error loading open RFQs", err)
				},
			)
			if err != nil {
				data["Error"] = h.userText(orServerErr(err, "Error planning RFQs"))
			} else {
				rfqs := groupOpenRFQs(open)
				data["N"], data["Plan"], data["RFQs"], data["OnRFQ"] = nStr, plan, rfqs, onRFQQtys(rfqs, plan.Lines)
			}
		}
	}
	h.render(w, r, "parts/part_create_rfqs.html", data)
}

// rfqSection is one section of the preview: the suppliers to quote it, in quote order, its lines, and
// the existing RFQ they go to.
type rfqSection struct {
	Group     int    // 0 = a new RFQ
	Rev       string // the RFQ's openRFQ.Rev in the preview
	Suppliers []int
	Lines     []rfqLine
}

// rfqSections reads the preview's parallel pid/qty/sec fields and each section's sup_<sec> ids and
// rfq_<sec> choice, with that RFQ's rev_<group>. Only planned parts with a section and a positive qty are kept. Sections for the
// same existing RFQ are merged. Sections come in first-line order, lines by part number.
func rfqSections(form url.Values, planned map[int]rfqLine) ([]rfqSection, error) {
	pids, qtys, secs := form["pid"], form["qty"], form["sec"]
	if len(qtys) != len(pids) || len(secs) != len(pids) {
		return nil, badRequest("Incomplete RFQ form; preview again.")
	}
	var out []rfqSection
	index := map[string]int{} // sec -> position in out
	seen := map[int]bool{}
	for i, s := range pids {
		pid, _ := strconv.Atoi(s)
		if seen[pid] {
			return nil, badRequest("A part is listed twice; nothing was created.")
		}
		seen[pid] = true
		l, ok := planned[pid]
		q, _ := parseDecimal(qtys[i])
		if !ok || secs[i] == "" || !q.IsPositive() {
			continue
		}
		j, ok := index[secs[i]]
		if !ok {
			ids, err := rfqSupplierIDs(form["sup_"+secs[i]])
			if err != nil {
				return nil, err
			}
			group := 0
			if v := form.Get("rfq_" + secs[i]); v != "" {
				if group, err = strconv.Atoi(v); err != nil || group <= 0 {
					return nil, errUnknownRFQ
				}
			}
			j = slices.IndexFunc(out, func(s rfqSection) bool { return group != 0 && s.Group == group })
			if j < 0 {
				j = len(out)
				out = append(out, rfqSection{Group: group, Rev: form.Get(fmt.Sprintf("rev_%d", group))})
			}
			index[secs[i]] = j
			for _, id := range ids {
				if !slices.Contains(out[j].Suppliers, id) {
					out[j].Suppliers = append(out[j].Suppliers, id)
				}
			}
		}
		l.Qty = q
		out[j].Lines = append(out[j].Lines, l)
	}
	for _, s := range out {
		slices.SortStableFunc(s.Lines, func(a, b rfqLine) int { return cmp.Compare(a.Part.PartNumber, b.Part.PartNumber) })
	}
	return out, nil
}

// rfqSupplierIDs parses one section's supplier ids: at least one, none twice.
func rfqSupplierIDs(vals []string) ([]int, error) {
	if len(vals) == 0 {
		return nil, badRequest("A section has no supplier; nothing was created.")
	}
	var ids []int
	for _, v := range vals {
		id, err := strconv.Atoi(v)
		if err != nil || id <= 0 {
			return nil, badRequest("Unknown supplier; nothing was created.")
		}
		if slices.Contains(ids, id) {
			return nil, badRequest("A supplier is on a section twice; nothing was created.")
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// rfqSuppliers loads each company the sections ask for. An id that isn't a company, or is neither
// flagged as a supplier nor a planned part's preferred supplier, is refused.
func (h *Handler) rfqSuppliers(ctx context.Context, sections []rfqSection, preferred map[int]bool) (map[int]purchasing.SupplierBasic, error) {
	out := map[int]purchasing.SupplierBasic{}
	for _, s := range sections {
		for _, id := range s.Suppliers {
			if _, ok := out[id]; ok {
				continue
			}
			su, err := h.purchasing().GetSupplierBasic(ctx, id)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && !su.IsSupplier && !preferred[id]) {
				return nil, badRequest(fmt.Sprintf("Company id %d is not a supplier; nothing was created.", id))
			}
			if err != nil {
				return nil, serverErr("Error loading supplier", err)
			}
			out[id] = su
		}
	}
	return out, nil
}

// ── PartCreateRFQsConfirm — POST /part/{id}/create-rfqs ──────────────────────
// Creates one RFQ per previewed section, with one quote per supplier on it, or adds the section to the
// existing RFQ chosen for it (addToRFQ, #686). The plan is recomputed
// server-side, so only parts it produces can be ordered; which suppliers quote which of them comes
// from the form (see rfqSections).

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
	plan, err := h.buildRFQPlan(r.Context(), p.ID, n, rfqOptionsFrom(r.Form))
	if err != nil {
		h.renderError(w, r, h.userErr("Error planning RFQs", err))
		return
	}
	planned, preferred := map[int]rfqLine{}, map[int]bool{}
	for _, g := range plan.Groups {
		preferred[g.SupplierID] = true
	}
	for _, l := range plan.Lines {
		planned[l.Part.ID] = l
	}
	sections, err := rfqSections(r.Form, planned)
	if err != nil {
		h.failPage(w, r, err, "Error creating RFQs")
		return
	}
	if len(sections) == 0 {
		h.renderError(w, r, "No RFQs to create: no part has both a supplier and an order quantity.")
		return
	}
	suppliers, err := h.rfqSuppliers(r.Context(), sections, preferred)
	if err != nil {
		h.failPage(w, r, err, "Error creating RFQs")
		return
	}

	// #432: read before inTx — nothing this transaction writes affects the current
	// user's PO defaults or the receiver company's contacts.
	po := purchasing.PO{}
	if u := h.currentUser(r); u != nil {
		po.Orderer = u.DisplayName
	}
	h.applyPODefaults(r, &po)

	var made [][]createdQuote // one entry per new RFQ
	var added []addedRFQ
	var priced []pricedLine
	ordered := map[int]bool{}
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		// Every existing RFQ is locked first, in id order, so two of these can't deadlock.
		var groups []int
		for _, s := range sections {
			if s.Group != 0 {
				groups = append(groups, s.Group)
			}
		}
		slices.Sort(groups)
		for _, g := range groups {
			if err := purchasing.New(tx).LockRFQGroup(r.Context(), g); err != nil {
				return serverErr("Error locking RFQ group", err)
			}
		}
		for _, s := range sections {
			for _, l := range s.Lines {
				ordered[l.Part.ID] = true
			}
			if s.Group != 0 {
				a, err := h.addToRFQ(r, tx, s, suppliers, p, po)
				if err != nil {
					return err
				}
				added, priced = append(added, a), append(priced, a.Priced...)
				continue
			}
			// #432: tx-backed, so no second pool connection while the save is open.
			base, err := purchasing.New(tx).NextPONumber(r.Context())
			if err != nil {
				return serverErr("Error getting PO number", err)
			}
			var quotes []createdQuote
			var groupID *int // the first quote's id
			for i, sid := range s.Suppliers {
				su := suppliers[sid]
				number := fmt.Sprintf("%sR%d", base, i+1) // same form as NextQuoteNumber
				id, err := h.insertBOMRFQ(r, tx, number, groupID, sid, su, bomPOLines(s.Lines, 1), p, po)
				if err != nil {
					return serverErr("Error creating RFQ for "+su.Name, err)
				}
				if groupID == nil {
					groupID = &id
				}
				quotes = append(quotes, createdQuote{Number: number, SupplierName: su.Name})
			}
			made = append(made, quotes)
		}
		return nil
	}); err != nil {
		h.failPage(w, r, err, "Error creating RFQs")
		return
	}

	h.render(w, r, "parts/part_create_rfqs.html", map[string]any{
		"Part": p, "ActiveTab": "parts", "ActiveDetailTab": "bom",
		"Done": true, "Created": made, "Added": added, "Priced": priced,
		"Unsupplied": slices.DeleteFunc(plan.Unsupplied, func(l rfqLine) bool { return l.Covered() || ordered[l.Part.ID] }),
	})
}

// bomPOLines turns lines into unpriced quote lines, numbered from first.
func bomPOLines(lines []rfqLine, first int) []purchasing.POLine {
	out := make([]purchasing.POLine, len(lines))
	for i, l := range lines {
		out[i] = purchasing.POLine{LineNumber: first + i, PartNumberSnapshot: l.Part.PartNumber,
			RevisionSnapshot: l.Part.Revision, Description: l.Part.Description, Qty: l.Qty, PartID: &l.Part.ID}
	}
	return out
}

// insertBOMRFQ inserts quote number (status 'rfq') for supplier supplierID in RFQ group groupID
// (nil starts a group named after the quote's own id), links the supplier to the parts on it, and
// returns the quote's id.
func (h *Handler) insertBOMRFQ(r *http.Request, tx *txLogger, number string, groupID *int, supplierID int,
	su purchasing.SupplierBasic, lines []purchasing.POLine, root parts.Part, po purchasing.PO) (int, error) {
	ctx := r.Context()
	// #432: tx-backed so this read doesn't need a second pool connection while this
	// handler's own save transaction is open.
	contactsSvc := contacts.New(tx)

	var sc contacts.Contact
	if su.DefaultContact != nil {
		for _, c := range contactSummariesForSupplier(ctx, contactsSvc, supplierID) {
			if c.ID == *su.DefaultContact {
				sc = c
				break
			}
		}
	}

	now := h.userNow(r)
	zero := decimal.Zero
	rfq := purchasing.PO{Number: number, Status: "rfq", RfqGroupID: groupID, Orderer: po.Orderer,
		SupplierID: supplierID, SupplierName: su.Name, SupplierContact: sc.DisplayName, SupplierEmail: sc.Email,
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
	return purchasing.New(tx).CreatePOWithLines(ctx, rfq, lines, h.actorName(r))
}
