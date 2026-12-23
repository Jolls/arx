package main

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"strconv"

	"arx/internal/inventory"
	"arx/internal/parts"
	"github.com/shopspring/decimal"
)

// BuildView is one past-build row for the Build tab's history table.
type BuildView struct {
	ID          int
	Qty         decimal.Decimal
	Date        string
	Username    string
	Note        string
	TestedCount int // # of serialized units created for this build so far (#745, Q6 completeness numerator; denominator is Qty)
}

// buildComponent is one inventory-tracked BOM line of the output part, shown on the
// Build tab so the user sees what a build will consume before running it: quantity
// per assembly, current on-hand, and (for lot-tracked components, when the output is
// itself lot-tracked) a picker of active lots to consume.
type buildComponent struct {
	PartID       int
	PartNumber   string
	Description  string
	Category     string
	QtyPer       decimal.Decimal
	StockOnHand  decimal.Decimal
	IsLotTracked bool
	Lots         []inventory.LotOption // active lots to choose from; only populated when a lot pick is needed
}

// loadBuildComponents returns the output part's inventory-tracked BOM lines for the
// Build tab. Non-stocked categories (OPS labor, DOC, …) are skipped — they never
// draw stock, mirroring the build handler's own filter. Each lot-tracked component's
// active lots are loaded for the picker, since consuming a lot-tracked component
// always draws from a specific lot regardless of whether the output is lot-tracked.
func (h *Handler) loadBuildComponents(ctx context.Context, outputPartID int) ([]buildComponent, error) {
	rows, err := h.inventory().ListBuildComponents(ctx, outputPartID)
	if err != nil {
		return nil, err
	}
	var comps []buildComponent
	for _, row := range rows {
		if !parts.TabsForCategory(h.st().partCategories, row.Category).Inventory {
			continue // non-stocked line (labor/doc/…) — not consumed from stock.
		}
		comps = append(comps, buildComponent{
			PartID: row.ComponentPartID, PartNumber: row.PartNumber, Description: row.Description,
			Category: row.Category, QtyPer: row.Qty, StockOnHand: row.StockOnHand,
			IsLotTracked: parts.TracksLots(row.TrackingMode),
		})
	}
	// Load each lot-tracked component's active lots for the picker.
	for i := range comps {
		if !comps[i].IsLotTracked {
			continue
		}
		lots, err := h.inventory().ListActiveLots(ctx, comps[i].PartID)
		if err != nil {
			return nil, err
		}
		comps[i].Lots = lots
	}
	return comps, nil
}

// ── PartBuild — GET /part/{id}/build ─────────────────────────────────────────
//
// Build consumes the part's BOM component lines (inventory_transaction issues)
// and produces the output part (a receipt) in one transaction (#675). When the
// output part is lot-tracked (#676) the form also picks a lot per lot-tracked
// component so the build can record lot genealogy.

func (h *Handler) PartBuild(w http.ResponseWriter, r *http.Request) {
	// tested_count is the # of serialized units created for each build so far —
	// the Q6 completeness numerator (#745); the denominator is the build qty. Manual
	// units (#799: back-filled, no test record) are excluded — they were never tested.
	//
	// The BOM lines this build will consume, with current on-hand and a lot picker per
	// lot-tracked component, load in the same closure.
	var history []inventory.BuildHistoryRow
	var comps []buildComponent
	data, _, ok := h.partTab(w, r, "build", func(ctx context.Context, pid int) (err error) {
		if history, err = h.inventory().ListBuildHistory(ctx, pid); err != nil {
			return pageErr("Error retrieving builds", err)
		}
		comps, err = h.loadBuildComponents(ctx, pid)
		return pageErr("Error retrieving BOM", err)
	})
	if !ok {
		return
	}
	var builds []BuildView
	for _, b := range history {
		builds = append(builds, BuildView{
			ID: b.ID, Qty: b.Qty, Date: b.BuildDate.Format("2006-01-02"), Username: b.Username,
			Note: b.Note, TestedCount: b.TestedCount,
		})
	}

	// The lot column shows whenever any consumed component is lot-tracked (independent of
	// whether the output part is), since those components are always drawn from a specific lot.
	showLotColumn := false
	for _, c := range comps {
		if c.IsLotTracked {
			showLotColumn = true
			break
		}
	}

	maps.Copy(data, map[string]any{
		"Builds": builds, "Components": comps, "ShowLotColumn": showLotColumn,
		"Today":        h.userNow(r).Format("2006-01-02"),
		"BuiltQty":     r.URL.Query().Get("built"),
		"ReturnRecord": r.URL.Query().Get("return_record"), // #677: link build back to the test record that launched it
	})
	h.render(w, r, "parts/part_build.html", data)
}

// buildIssues turns the output part's BOM lines into the components a build consumes, in the same
// order. Non-stocked lines (OPS/TOOL/SVC/DOC) draw no stock and are dropped. A lot-tracked
// component needs the lot picked in form field lot[<component part id>]; the first one missing is
// a user-facing error. PerformBuild checks that each lot belongs to its part. Shared by the Build
// tab and the build-at-test-time inline panel (#747).
func (h *Handler) buildIssues(r *http.Request, lines []inventory.BuildLine) ([]inventory.BuildIssue, error) {
	var issues []inventory.BuildIssue
	for _, l := range lines {
		if !parts.TabsForCategory(h.st().partCategories, l.Category).Inventory {
			continue
		}
		issue := inventory.BuildIssue{PartID: l.ComponentPartID, PartNumber: l.PartNumber, QtyPer: l.Qty}
		if parts.TracksLots(l.TrackingMode) {
			lotID, err := strconv.Atoi(fv(r, fmt.Sprintf("lot[%d]", l.ComponentPartID)))
			if err != nil || lotID <= 0 {
				return nil, badRequest(fmt.Sprintf("Select a lot to consume for lot-controlled component %s.", l.PartNumber))
			}
			issue.LotID = &lotID
		}
		issues = append(issues, issue)
	}
	return issues, nil
}

// parseBuildQty parses and validates a positive build quantity from the request's "qty"
// field, shared by the standalone Build tab and the inline build-at-test-time panel (#867).
func parseBuildQty(r *http.Request) (decimal.Decimal, error) {
	qty, err := parseDecimal(fv(r, "qty"))
	if err != nil || !qty.IsPositive() {
		return decimal.Zero, badRequest("Enter a positive build quantity.")
	}
	return qty, nil
}

// ── PartBuildCreate — POST /part/{id}/build ──────────────────────────────────

func (h *Handler) PartBuildCreate(w http.ResponseWriter, r *http.Request) {
	// Guard mirroring the Build tab's visibility: only inventory-tracked parts
	// with actual BOM lines can be built (blocks a direct POST to a FORM/other
	// non-stocked part).
	p, ok := h.partForWrite(w, r, "build")
	if !ok {
		return
	}
	partID := p.ID
	outputLotTracked := p.IsLotTracked()
	if err := r.ParseForm(); err != nil {
		h.renderError(w, r, h.userErr("Error parsing form", err))
		return
	}
	qty, err := parseBuildQty(r)
	if err != nil {
		h.renderError(w, r, h.userText(err))
		return
	}
	note := fv(r, "note")
	buildDate := parseFormDate(fv(r, "build_date"))
	if buildDate == nil {
		now := h.userNow(r)
		buildDate = &now
	}

	lines, err := h.inventory().ListBuildLines(r.Context(), partID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving BOM", err))
		return
	}
	if len(lines) == 0 {
		h.renderError(w, r, "This part has no BOM, so there is nothing to build.")
		return
	}
	issues, err := h.buildIssues(r, lines)
	if err != nil {
		h.renderError(w, r, h.userText(err))
		return
	}

	recID, convErr := strconv.Atoi(fv(r, "return_record"))
	hasRec := convErr == nil
	var linkedRecord int
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		inv := inventory.New(tx)

		// #191: lock the return record before PerformBuild locks part rows — the same
		// order SaveResults uses (record, then parts), so the two can't deadlock.
		if hasRec {
			if err := inv.LockRecord(r.Context(), recID); err != nil {
				return serverErr("Error locking test record", err)
			}
		}

		buildID, outputLotID, err := inv.PerformBuild(r.Context(), inventory.BuildInput{
			PartID: partID, LotTracked: outputLotTracked, Qty: qty, Date: *buildDate,
			Username: h.actorName(r), Note: note, Issues: issues,
		})
		if err != nil {
			return serverErr("Error recording build", err)
		}

		// #677: when this build was launched from a test record ("Build this unit"),
		// link the record to the build (and its output lot, if any) in the same tx so
		// the tested unit traces back to what it consumed. A stale/forged/locked
		// return_record (or one whose part doesn't match) is skipped silently — it must
		// never block a build.
		if hasRec {
			var lotArg *int
			if outputLotTracked {
				lotArg = &outputLotID
			}
			// #191: one conditional write, so a lock landing mid-build is honored.
			linked, err := inv.LinkRecordToBuild(r.Context(), recID, partID, lotArg, buildID)
			if err != nil {
				return serverErr("Error linking build to test record", err)
			}
			if linked {
				linkedRecord = recID
			}
		}

		return nil
	}); err != nil {
		h.failPage(w, r, err, "Error recording build")
		return
	}
	if linkedRecord != 0 {
		// ?built=1 tells the record editor this is the return leg of "Build this unit"
		// so it can auto-restore the in-progress draft instead of prompting (#677).
		http.Redirect(w, r, fmt.Sprintf("/records/%d/edit?built=1", linkedRecord), http.StatusFound)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/build?built=%s", partID, qty), http.StatusFound)
}

// PopoutBuild renders the build hover-popout fragment (#387): what the build consumed and the
// units it produced.
func (h *Handler) PopoutBuild(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	b, found, err := h.inventory().GetBuildDetail(ctx, id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	cons, err := h.inventory().ListBuildConsumed(ctx, id, popoutRows+1)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	cons, consMore := capPopoutRows(cons)
	units, err := h.inventory().ListBuildUnits(ctx, id, popoutRows+1)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	units, unitsMore := capPopoutRows(units)
	h.renderPopout(w, "popout_build", map[string]any{
		"ID": b.ID, "PartID": b.PartID, "PartNumber": b.PartNumber, "Qty": b.Qty, "Date": b.BuildDate, "Username": b.Username,
		"OutputLotID": b.OutputLotID, "OutputLot": b.LotNumber,
		"Consumed": cons, "ConsMore": consMore, "Units": units, "UnitsMore": unitsMore,
	})
}
