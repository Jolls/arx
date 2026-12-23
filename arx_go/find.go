package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"arx/internal/inventory"
)

// findRow is one pick-list row on the /find page (#416).
type findRow struct {
	Kind, Label, Number, PartNumber, PartDescription, Matched, URL string
}

// kindDetail is how the /find page treats one result kind.
type kindDetail struct {
	url     func(r inventory.FindResult) string
	matched string                              // name-match label
	kind    string                              // pick-list Kind column; "" = r.Kind with its first letter upper-cased
	label   func(r inventory.FindResult) string // nil = "<Kind> <ID>"
}

// poURL opens a PO: po.id isn't user-facing (the /po/{id} route keys on po.number, which is
// free text, not guaranteed to be URL-safe).
func poURL(r inventory.FindResult) string { return "/po/" + url.PathEscape(r.PoNumber) }

// poLabel labels a PO match with its number; a po_line match lands on its owning PO.
func poLabel(r inventory.FindResult) string { return "PO " + r.PoNumber }

// sourcingURL opens the owning part's Sourcing tab: MPN and supplier PN matches have no page of their own.
func sourcingURL(r inventory.FindResult) string { return fmt.Sprintf("/part/%d/suppliers", r.PartID) }

func ownerPartLabel(r inventory.FindResult) string { return fmt.Sprintf("Part %d", r.ID) }

var kindInfo = map[string]kindDetail{
	"unit":          {url: func(r inventory.FindResult) string { return fmt.Sprintf("/part/%d/units/%d", r.PartID, r.ID) }, matched: "Serial number"},
	"lot":           {url: func(r inventory.FindResult) string { return fmt.Sprintf("/part/%d/lots/%d", r.PartID, r.ID) }, matched: "Lot number"},
	"part":          {url: func(r inventory.FindResult) string { return fmt.Sprintf("/part/%d", r.ID) }, matched: "Part number"},
	"po":            {url: poURL, matched: "PO number", kind: "PO", label: poLabel},
	"po_line":       {url: poURL, matched: "PO vendor part number", kind: "PO vendor PN", label: poLabel},
	"company":       {url: func(r inventory.FindResult) string { return fmt.Sprintf("/supplier/%d", r.ID) }, matched: "Company name"},
	"contact":       {url: func(r inventory.FindResult) string { return fmt.Sprintf("/contact/%d", r.ID) }, matched: "Contact name"},
	"mfg_part":      {url: sourcingURL, matched: "Manufacturer part number", kind: "MPN", label: ownerPartLabel},
	"supplier_part": {url: sourcingURL, matched: "Supplier part number", kind: "Supplier PN", label: ownerPartLabel},
}

// defaultKind covers a build (and any unknown kind): its output lot's trace, else the part's
// Build tab, as the build links in the lists do.
var defaultKind = kindDetail{
	url: func(r inventory.FindResult) string {
		if r.OutputLotID != 0 {
			return fmt.Sprintf("/part/%d/lots/%d", r.PartID, r.OutputLotID)
		}
		return fmt.Sprintf("/part/%d/build", r.PartID)
	},
	matched: "Lot number",
}

func kindOf(r inventory.FindResult) kindDetail {
	if d, ok := kindInfo[r.Kind]; ok {
		return d
	}
	return defaultKind
}

// findURL is the page a find result opens.
func findURL(r inventory.FindResult) string { return kindOf(r).url(r) }

// matchedLabel names the fields a result matched on.
func matchedLabel(r inventory.FindResult) string {
	var fields []string
	if r.MatchedID {
		fields = append(fields, "ID")
	}
	if r.MatchedName {
		fields = append(fields, kindOf(r).matched)
	}
	return strings.Join(fields, ", ")
}

// Find — GET /find?q=. Exact (case-insensitive) lookup of a lot, unit, build, part, PO,
// company, contact, MPN, supplier PN or unlinked PO line by id, lot number, serial, part number,
// PO number, company name, contact name, MPN, supplier PN or vendor PN (#416, #2): one match
// redirects to it, several list a pick list, none shows a message.
func (h *Handler) Find(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	data := map[string]any{"ActiveTab": "records", "Q": q}
	if q != "" {
		res, err := h.inventory().FindRecords(r.Context(), q)
		if err != nil {
			h.renderError(w, r, h.userErr("Error searching", err))
			return
		}
		// Several matches can open the same page (e.g. two unlinked lines on one PO, or an MPN and
		// a supplier PN of one part); keep the first per page so a single target still redirects.
		seen := map[string]bool{}
		uniq := res[:0]
		for _, x := range res {
			if u := findURL(x); !seen[u] {
				seen[u] = true
				uniq = append(uniq, x)
			}
		}
		res = uniq
		switch len(res) {
		case 0:
			data["NotFound"] = true
		case 1:
			http.Redirect(w, r, findURL(res[0]), http.StatusFound)
			return
		default:
			data["Results"] = findRows(res)
		}
	}
	h.render(w, r, "parts/find.html", data)
}

// findRows builds the pick-list rows for several find results.
func findRows(res []inventory.FindResult) []findRow {
	rows := make([]findRow, len(res))
	for i, x := range res {
		d := kindOf(x)
		kind := d.kind
		if kind == "" {
			kind = strings.ToUpper(x.Kind[:1]) + x.Kind[1:]
		}
		label := fmt.Sprintf("%s %d", kind, x.ID)
		if d.label != nil {
			label = d.label(x)
		}
		rows[i] = findRow{Kind: kind, Label: label, Number: x.Name,
			PartNumber: x.PartNumber, PartDescription: x.PartDescription, Matched: matchedLabel(x), URL: findURL(x)}
	}
	return rows
}
