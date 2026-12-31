package main

import (
	"cmp"
	"context"
	"fmt"
	"hash/fnv"
	"net/http"
	"strconv"

	"arx/internal/parts"
	"arx/internal/purchasing"

	"github.com/shopspring/decimal"
)

// ── Add an assembly's parts to an existing RFQ (#686) ────────────────────────

// openRFQ is an RFQ with at least one quote still in 'rfq'; Quotes are only those.
type openRFQ struct {
	Group  int
	Number string // the bare number, e.g. 1050 for quotes 1050R1, 1050R2
	Quotes []openQuote
}

// Rev identifies the RFQ's open quotes, their lines and quantities. The preview sends it back, so parts
// can't be added twice (a refreshed or repeated confirm) or to an RFQ that changed since.
func (g openRFQ) Rev() string {
	h := fnv.New64a()
	for _, q := range g.Quotes {
		fmt.Fprintf(h, "%d:", q.ID)
		for _, l := range q.Lines {
			fmt.Fprintf(h, "%d=%s,", *l.PolID, l.Qty)
		}
	}
	return strconv.FormatUint(h.Sum64(), 16)
}

type openQuote struct {
	ID           int
	Number       string
	SupplierID   int
	SupplierName string
	Lines        []purchasing.OpenRFQLine
}

// createdQuote is one quote on the result page.
type createdQuote struct {
	Number, SupplierName string
	New                  bool // added to an existing RFQ
}

// addedRFQ is an existing RFQ that got parts: its open quotes, then the new ones, and the priced lines
// whose quantity grew.
type addedRFQ struct {
	Group  int
	Number string
	Quotes []createdQuote
	Priced []pricedLine
}

// pricedLine is a line whose quantity grew after its supplier priced it.
type pricedLine struct{ Quote, SupplierName, PartNumber string }

// groupOpenRFQs folds rows (ordered by group and quote, as ListOpenRFQLines returns them) into RFQs.
func groupOpenRFQs(rows []purchasing.OpenRFQLine) []openRFQ {
	var out []openRFQ
	for _, l := range rows {
		if len(out) == 0 || out[len(out)-1].Group != l.GroupID {
			out = append(out, openRFQ{Group: l.GroupID, Number: purchasing.RFQBaseNumber(l.Number)})
		}
		g := &out[len(out)-1]
		if len(g.Quotes) == 0 || g.Quotes[len(g.Quotes)-1].ID != l.PoID {
			g.Quotes = append(g.Quotes, openQuote{ID: l.PoID, Number: l.Number, SupplierID: l.SupplierID, SupplierName: l.SupplierName})
		}
		if l.PolID != nil {
			q := &g.Quotes[len(g.Quotes)-1]
			q.Lines = append(q.Lines, l)
		}
	}
	return out
}

// isRFQLineOf reports whether l is a line for p: linked to it, or typed with its part number.
func isRFQLineOf(l purchasing.OpenRFQLine, p rfqPart) bool {
	if l.PartID != nil {
		return *l.PartID == p.ID
	}
	return l.PartNumber == p.PartNumber
}

// rfqLineOf returns the index of p's last line, the one the comparison page shows, or -1.
func rfqLineOf(lines []purchasing.OpenRFQLine, p rfqPart) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if isRFQLineOf(lines[i], p) {
			return i
		}
	}
	return -1
}

// onRFQQty is how much of a part an RFQ's open quotes have.
type onRFQQty struct {
	Low  decimal.Decimal         `json:"low"`
	High decimal.Decimal         `json:"high"`
	New  decimal.Decimal         `json:"new"` // what a new quote would copy (copyRFQLines)
	By   map[int]decimal.Decimal `json:"by"`  // per supplier with an open quote
}

func rfqQtyOf(lines []purchasing.OpenRFQLine, p rfqPart) (qty decimal.Decimal) {
	for _, l := range lines {
		if isRFQLineOf(l, p) {
			qty = qty.Add(l.Qty)
		}
	}
	return qty
}

// onRFQQtys gives the quantities per RFQ group and part id. A part on none of the quotes is left out.
func onRFQQtys(rfqs []openRFQ, lines []rfqLine) map[int]map[int]onRFQQty {
	out := map[int]map[int]onRFQQty{}
	for _, g := range rfqs {
		out[g.Group] = map[int]onRFQQty{}
		copied := copyRFQLines(g.Quotes)
		for _, l := range lines {
			on := onRFQQty{New: rfqQtyOf(copied, l.Part), By: map[int]decimal.Decimal{}}
			for i, q := range g.Quotes {
				qty := rfqQtyOf(q.Lines, l.Part)
				if i == 0 {
					on.Low = qty
				}
				on.Low, on.High = decimal.Min(on.Low, qty), decimal.Max(on.High, qty)
				if have, ok := on.By[q.SupplierID]; !ok || qty.LessThan(have) {
					on.By[q.SupplierID] = qty
				}
			}
			if on.High.IsPositive() {
				out[g.Group][l.Part.ID] = on
			}
		}
	}
	return out
}

// copyRFQLines lists everything on an RFQ, for a new quote on it: each quote's lines for the items
// no earlier quote has. An item is the same if it has the same part, which can have been renamed
// between quotes, or the same rfqItemKey.
func copyRFQLines(quotes []openQuote) []purchasing.OpenRFQLine {
	var out []purchasing.OpenRFQLine
	fromKey, fromPart := map[string]int{}, map[int]int{} // item -> the quote its lines come from
	for _, q := range quotes {
		for _, l := range q.Lines {
			key, part := rfqItemKey(l.PartNumber, l.Description), derefOr0(l.PartID)
			from := cmp.Or(fromPart[part], fromKey[key], q.ID)
			fromKey[key] = from
			if part != 0 {
				fromPart[part] = from
			}
			if from == q.ID {
				out = append(out, l)
			}
		}
	}
	return out
}

// noOpenQuote explains why RFQ group has no quote to add to.
func noOpenQuote(ctx context.Context, pur *purchasing.Service, group int) error {
	lines, err := pur.ListRFQGroupLines(ctx, group)
	if err != nil {
		return serverErr("Error loading RFQ", err)
	}
	if len(lines) == 0 {
		return errUnknownRFQ
	}
	return badRequest("RFQ " + purchasing.RFQBaseNumber(lines[0].Number) + " has no open quote left; nothing was created or changed. Preview again.")
}

var errUnknownRFQ = badRequest("Unknown RFQ; nothing was created or changed.")

// addToRFQ adds s's lines to every open quote of RFQ s.Group: a part already on a quote gets a larger
// quantity, any other a new line. Each of s's suppliers without an open quote gets a new one with
// everything on the RFQ. An RFQ that changed since the preview (s.Rev) is refused. The caller holds
// LockRFQGroup, so no quote is converted meanwhile.
func (h *Handler) addToRFQ(r *http.Request, tx *txLogger, s rfqSection, suppliers map[int]purchasing.SupplierBasic,
	root parts.Part, po purchasing.PO) (addedRFQ, error) {
	ctx, pur := r.Context(), purchasing.New(tx)
	rows, err := pur.ListOpenRFQLines(ctx, &s.Group)
	if err != nil {
		return addedRFQ{}, serverErr("Error loading RFQ", err)
	}
	if len(rows) == 0 {
		return addedRFQ{}, noOpenQuote(ctx, pur, s.Group)
	}
	rfq := groupOpenRFQs(rows)[0]
	if rfq.Rev() != s.Rev {
		return addedRFQ{}, badRequest("RFQ " + rfq.Number + " changed since the preview; nothing was created or changed. Preview again.")
	}
	added := addedRFQ{Group: rfq.Group, Number: rfq.Number}
	addErr := "Error adding to RFQ " + rfq.Number

	var raise []purchasing.POLineAdd
	has := map[int]bool{} // suppliers with an open quote
	for _, q := range rfq.Quotes {
		has[q.SupplierID] = true
		added.Quotes = append(added.Quotes, createdQuote{Number: q.Number, SupplierName: q.SupplierName})
		var missing []rfqLine
		for _, l := range s.Lines {
			i := rfqLineOf(q.Lines, l.Part)
			if i < 0 {
				missing = append(missing, l)
				continue
			}
			ql := q.Lines[i]
			raise = append(raise, purchasing.POLineAdd{ID: *ql.PolID, Qty: l.Qty, PartID: l.Part.ID})
			if ql.UnitCost.IsPositive() && !ql.Qty.Add(l.Qty).Round(2).Equal(ql.Qty) { // po_line.qty has 2 decimals
				added.Priced = append(added.Priced, pricedLine{q.Number, q.SupplierName, l.Part.PartNumber})
			}
		}
		last := 0
		if len(q.Lines) > 0 {
			last = q.Lines[len(q.Lines)-1].LineNumber
		}
		if err := pur.InsertPOLines(ctx, q.ID, bomPOLines(missing, last+1)); err != nil {
			return addedRFQ{}, serverErr(addErr, err)
		}
	}
	if err := pur.AddPOLineQtys(ctx, raise); err != nil {
		return addedRFQ{}, serverErr(addErr, err)
	}
	for _, q := range rfq.Quotes {
		if err := pur.LinkRFQParts(ctx, q.ID); err != nil {
			return addedRFQ{}, serverErr(addErr, err)
		}
	}

	lines := newQuoteLines(rfq.Quotes, s.Lines)
	for _, sid := range s.Suppliers {
		if has[sid] {
			continue
		}
		su := suppliers[sid]
		number, err := pur.NextQuoteNumber(ctx, s.Group)
		if err != nil {
			return addedRFQ{}, serverErr("Error getting quote number", err)
		}
		if _, err := h.insertBOMRFQ(r, tx, number, &s.Group, sid, su, lines, root, po); err != nil {
			return addedRFQ{}, serverErr("Error creating RFQ for "+su.Name, err)
		}
		added.Quotes = append(added.Quotes, createdQuote{number, su.Name, true})
	}
	if err := pur.RecomputeRFQTotals(ctx, s.Group); err != nil {
		return addedRFQ{}, serverErr(addErr, err)
	}
	return added, nil
}

// newQuoteLines is an unpriced quote for everything on the RFQ's quotes plus the lines in add.
func newQuoteLines(quotes []openQuote, add []rfqLine) []purchasing.POLine {
	all := copyRFQLines(quotes)
	var missing []rfqLine
	for _, l := range add {
		if i := rfqLineOf(all, l.Part); i >= 0 {
			all[i].Qty, all[i].PartID = all[i].Qty.Add(l.Qty), &l.Part.ID
			continue
		}
		missing = append(missing, l)
	}
	out := make([]purchasing.POLine, len(all))
	for i, l := range all {
		out[i] = purchasing.POLine{LineNumber: i + 1, PartNumberSnapshot: l.PartNumber, RevisionSnapshot: l.Revision,
			Description: l.Description, Qty: l.Qty, PartID: l.PartID}
	}
	return append(out, bomPOLines(missing, len(out)+1)...)
}
