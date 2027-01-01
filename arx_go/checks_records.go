package main

import (
	"context"
	"strconv"
	"strings"

	"arx/internal/db"
	"arx/internal/reports"
)

// recordChecks are this area's Utilities checks, listed after the ones in utilities.go.
func (h *Handler) recordChecks() []dataCheck {
	return []dataCheck{
		{"stock-mismatch", "Stock that doesn't match its transactions",
			"Active parts whose stock on hand differs from the total of their transactions. Difference is on hand minus the total.",
			[]string{"Part Number", "On Hand", "Transactions total", "Difference"},
			h.checkStockMismatch},
		{"look-alikes", "Look-alike names and part numbers",
			"Names and numbers that differ only in capitals, spaces or dashes. They may be the same thing entered twice.",
			[]string{"Type", "Record", "Looks like"},
			h.checkLookAlikes},
		{"po-line-wrong-part", "PO lines linked to the wrong part",
			"PO lines whose part number belongs to a different part than the linked one. Cancelled POs are left out.",
			[]string{"PO", "Line", "Part number on the line", "Linked part"},
			h.checkPOLinesWrongPart},
	}
}

func (h *Handler) checkStockMismatch(ctx context.Context) ([][]checkCell, error) {
	parts, err := h.reports().StockMismatchParts(ctx)
	return db.MapRows(parts, func(p reports.StockMismatch) []checkCell {
		return []checkCell{h.partCell(p.ID, p.PartNumber, p.Category, "transactions"), {Text: p.StockOnHand.String()},
			{Text: p.TxnTotal.String()}, {Text: p.StockOnHand.Sub(p.TxnTotal).String()}}
	}), err
}

func (h *Handler) checkLookAlikes(ctx context.Context) ([][]checkCell, error) {
	found, err := h.reports().LookAlikes(ctx)
	return db.MapRows(found, func(l reports.LookAlike) []checkCell {
		record := checkCell{Text: l.Value, URL: "/part/" + strconv.Itoa(l.ID)}
		switch l.Type {
		case "Company":
			record.URL = "/supplier/" + strconv.Itoa(l.ID)
		case "Manufacturer part":
			record = h.partCell(l.ID, l.Maker+": "+l.Value+" (part "+l.PartNumber+")", l.Category, "mfg-parts")
		}
		return []checkCell{{Text: l.Type}, record, {Text: strings.Join(l.Others, ", ")}}
	}), err
}

func (h *Handler) checkPOLinesWrongPart(ctx context.Context) ([][]checkCell, error) {
	lines, err := h.reports().POLinesWrongPart(ctx)
	return db.MapRows(lines, func(l reports.POLineWrongPart) []checkCell {
		return []checkCell{{Text: l.Number, URL: "/po/" + l.Number}, {Text: strconv.Itoa(l.LineNumber)},
			{Text: l.LinePartNumber}, {Text: l.PartNumber, URL: "/part/" + strconv.Itoa(l.PartID)}}
	}), err
}
