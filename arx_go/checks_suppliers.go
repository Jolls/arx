package main

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"arx/internal/db"
	"arx/internal/reports"
)

// supplierChecks are the Data Quality → Suppliers and cost checks.
func (h *Handler) supplierChecks() []dataCheck {
	return []dataCheck{
		{"duplicate-supplier-links", "Duplicate supplier links",
			"Active parts with two or more links to the same supplier. Arx uses the link added first, so check it and delete the others.",
			[]string{"Part Number", "Supplier", "Used by Arx", "Other links", "Problem"},
			h.checkDuplicateSupplierLinks},
		{"no-preferred-supplier", "Purchased parts with no preferred supplier",
			"Active parts in a Purchased category with no preferred supplier. Set one on the Suppliers tab.",
			partListHeaders,
			h.partList(h.reports().PartsMissingDefaultSupplier, "suppliers")},
		{"inactive-preferred-supplier", "Parts whose preferred supplier can't be used",
			"Active parts whose preferred supplier is inactive or not marked as a supplier. Choose another on the Suppliers tab.",
			[]string{"Part Number", "Preferred supplier", "Problem"},
			h.checkInactivePreferredSupplier},
		{"no-cost", "BOM parts with no cost",
			"Purchased and labor parts on a BOM with no preferred supplier price and no unit cost. Add one of them.",
			[]string{"Part Number", "Description", "Category", "On BOMs"},
			h.checkNoCost},
		{"no-rollup", "Parts with no cost rollup",
			"Active parts whose cost rollup was never computed.",
			partListHeaders,
			h.partList(h.reports().PartsStaleRollup, "bom")},
	}
}

// checkDuplicateSupplierLinks lists each part and supplier with two or more links once (#705).
func (h *Handler) checkDuplicateSupplierLinks(ctx context.Context) ([][]checkCell, error) {
	links, err := h.reports().DuplicateSupplierLinks(ctx)
	if err != nil {
		return nil, err
	}
	var rows [][]checkCell
	for len(links) > 0 {
		used := links[0]
		n := 1
		for n < len(links) && links[n].PartID == used.PartID && links[n].SupplierID == used.SupplierID {
			n++
		}
		var others, problems []string
		for _, other := range links[1:n] {
			others = append(others, shownPN(other.SupplierPn))
			if p := linkProblem(used, other); !slices.Contains(problems, p) {
				problems = append(problems, p)
			}
		}
		rows = append(rows, []checkCell{
			h.partCell(used.PartID, used.PartNumber, used.Category, "suppliers"),
			{Text: used.SupplierName},
			{Text: shownPN(used.SupplierPn)},
			{Text: strings.Join(others, ", ")},
			{Text: strings.Join(problems, "; ")},
		})
		links = links[n:]
	}
	return rows, nil
}

func shownPN(pn string) string {
	if pn == "" {
		return "(blank)"
	}
	return pn
}

// linkProblem says what is wrong with a second link, compared with the one Arx uses.
func linkProblem(used, other reports.SupplierLink) string {
	switch {
	case used.SupplierPn == "" || other.SupplierPn == "":
		return "Blank part number"
	case used.SupplierPn == other.SupplierPn:
		return "Same part number"
	case used.ComparePn != "" && used.ComparePn == other.ComparePn:
		return "Differs only in capitals, spaces or dashes"
	}
	return "Different part numbers: only the first is used"
}

func (h *Handler) checkInactivePreferredSupplier(ctx context.Context) ([][]checkCell, error) {
	found, err := h.reports().PartsInactivePreferredSupplier(ctx)
	return db.MapRows(found, func(p reports.InactivePreferred) []checkCell {
		problem := "Inactive"
		switch {
		case p.Inactive && p.NotSupplier:
			problem = "Inactive and not marked as a supplier"
		case p.NotSupplier:
			problem = "Not marked as a supplier"
		}
		return []checkCell{h.partCell(p.ID, p.PartNumber, p.Category, "suppliers"), {Text: p.SupplierName}, {Text: problem}}
	}), err
}

func (h *Handler) checkNoCost(ctx context.Context) ([][]checkCell, error) {
	found, err := h.reports().BOMPartsNoCost(ctx)
	return db.MapRows(found, func(p reports.NoCostPart) []checkCell {
		return []checkCell{h.partCell(p.ID, p.PartNumber, p.Category, "pricing"), {Text: p.Description}, {Text: p.Category},
			{Text: strconv.Itoa(p.BomCount)}}
	}), err
}
