package main

import (
	"context"

	"arx/internal/db"
	"arx/internal/reports"
)

// stockChecks are the Data Quality → Stock checks.
func (h *Handler) stockChecks() []dataCheck {
	return []dataCheck{
		{"negative-stock", "Parts with negative stock",
			"Active stocked parts with less than zero on hand. Check the transactions and correct the count.",
			[]string{"Part Number", "Description", "On Hand"},
			h.stockList(h.reports().NegativeStockParts)},
		{"unlotted-stock", "Lot-tracked stock without a lot",
			"Active lot-tracked parts with stock that isn't assigned to a lot. Check the transactions.",
			[]string{"Part Number", "Description", "Quantity without a lot"},
			h.stockList(h.reports().UnlottedStockParts)},
	}
}

// stockList is the run func of a check that lists parts with one quantity each.
func (h *Handler) stockList(list func(context.Context) ([]reports.StockPart, error)) func(context.Context) ([][]checkCell, error) {
	return func(ctx context.Context) ([][]checkCell, error) {
		parts, err := list(ctx)
		return db.MapRows(parts, func(p reports.StockPart) []checkCell {
			return []checkCell{h.partCell(p.ID, p.PartNumber, p.Category, "transactions"), {Text: p.Description}, {Text: p.Qty.String()}}
		}), err
	}
}
