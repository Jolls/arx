package main

import (
	"context"
	"strconv"
	"strings"

	"arx/internal/db"
	"arx/internal/reports"
)

// bomChecks are the Data Quality → BOMs checks.
func (h *Handler) bomChecks() []dataCheck {
	return []dataCheck{
		{"bom-loops", "BOM loops",
			"Parts that are inside their own BOM. Remove a line from each loop.",
			[]string{"Part Number", "Loop"},
			h.checkBOMLoops},
		{"bom-no-quantity", "BOM lines with no quantity",
			"Lines of active assemblies with a quantity of zero or less. Enter a quantity or remove the line.",
			[]string{"Assembly", "Line", "Part Number", "Quantity"},
			h.checkBOMNoQuantity},
		{"bom-inactive-parts", "Inactive parts on active BOMs",
			"Inactive parts on the BOMs of active assemblies. Replace them or make them active.",
			[]string{"Assembly", "Line", "Part Number"},
			h.checkBOMInactiveParts},
		{"bom-repeated-parts", "Same part on a BOM twice",
			"Parts on more than one line of an active assembly's BOM. Combine the lines if that isn't intended.",
			[]string{"Assembly", "Part Number", "Lines"},
			h.checkBOMRepeatedParts},
	}
}

// bomCell is a part number linking to the part's BOM tab.
func bomCell(partID int, partNumber string) checkCell {
	return checkCell{Text: partNumber, URL: "/part/" + strconv.Itoa(partID) + "/bom"}
}

// loopPath writes a BOM loop as "A → B → A".
func loopPath(loop []reports.BOMLoopPart) string {
	numbers := db.MapRows(loop, func(p reports.BOMLoopPart) string { return p.PartNumber })
	return strings.Join(append(numbers, loop[0].PartNumber), " → ")
}

func (h *Handler) checkBOMLoops(ctx context.Context) ([][]checkCell, error) {
	loops, err := h.reports().BOMLoops(ctx)
	return db.MapRows(loops, func(l []reports.BOMLoopPart) []checkCell {
		return []checkCell{bomCell(l[0].ID, l[0].PartNumber), {Text: loopPath(l)}}
	}), err
}

func (h *Handler) checkBOMNoQuantity(ctx context.Context) ([][]checkCell, error) {
	lines, err := h.reports().BOMLinesNoQuantity(ctx)
	return db.MapRows(lines, func(l reports.BOMNoQuantityLine) []checkCell {
		return []checkCell{bomCell(l.AssemblyID, l.Assembly), {Text: strconv.Itoa(l.LineNumber)}, {Text: l.PartNumber}, {Text: l.Qty.String()}}
	}), err
}

func (h *Handler) checkBOMInactiveParts(ctx context.Context) ([][]checkCell, error) {
	lines, err := h.reports().InactiveBOMParts(ctx)
	return db.MapRows(lines, func(l reports.InactiveBOMPart) []checkCell {
		return []checkCell{bomCell(l.AssemblyID, l.Assembly), {Text: strconv.Itoa(l.LineNumber)}, {Text: l.PartNumber}}
	}), err
}

func (h *Handler) checkBOMRepeatedParts(ctx context.Context) ([][]checkCell, error) {
	rows, err := h.reports().RepeatedBOMParts(ctx)
	return db.MapRows(rows, func(p reports.RepeatedBOMPart) []checkCell {
		return []checkCell{bomCell(p.AssemblyID, p.Assembly), {Text: p.PartNumber}, {Text: p.LineNumbers}}
	}), err
}
