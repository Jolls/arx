package main

import (
	"context"
	"fmt"
	"log"
	"maps"
	"net/http"
	"strings"
	"time"

	"arx/arx_go/models"
	"arx/internal/inventory"
	"arx/internal/records"
)

// Unit — Tier-3 serialized instance of a part (#740, traceability epic #736). A unit
// is created lazily at test time (#745, Q5); this file adds the read-only Units detail tab
// list and the per-serial genealogy trace — the "birth certificate" (#746 slice 9).

// UnitRow is one serialized unit for the Units detail tab list and the header of a unit's
// genealogy trace. LotNumber is joined for display and is "" when LotID is nil.
type UnitRow = inventory.UnitRow

// unitsForPart returns every unit of a part, newest first, for the Units detail tab list.
func (h *Handler) unitsForPart(ctx context.Context, partID int) ([]UnitRow, error) {
	return h.inventory().ListPartUnits(ctx, partID)
}

// recentPartUnits returns the most recent units for a part, newest first, capped
// at limit, and the part's total unit count, for the Part dashboard "Units" card (#798).
func (h *Handler) recentPartUnits(ctx context.Context, partID int, limit int) ([]UnitRow, int, error) {
	return h.inventory().ListRecentPartUnits(ctx, partID, limit)
}

// fetchUnitRow loads a single unit for the trace header. ok=false (nil error) when
// the unit does not exist.
func (h *Handler) fetchUnitRow(ctx context.Context, unitID int) (UnitRow, bool, error) {
	return h.inventory().GetUnit(ctx, unitID)
}

// PartUnits — GET /part/{id}/units. Lists a serial/lot_serial-tracked part's units,
// each linking to its genealogy trace (#746).
func (h *Handler) PartUnits(w http.ResponseWriter, r *http.Request) {
	var units []UnitRow
	data, _, ok := h.partTab(w, r, "units", func(ctx context.Context, pid int) (err error) {
		units, err = h.unitsForPart(ctx, pid)
		return pageErr("Error retrieving units", err)
	})
	if !ok {
		return
	}
	data["Units"] = units
	h.render(w, r, "parts/part_units.html", data)
}

// PartUnitTrace — GET /part/{id}/units/{unitID}. Shows one unit's full genealogy —
// its ancestors (recursed to raw vendor lots and serialized parent units) and
// descendants — the per-serial "birth certificate" (#746).
func (h *Handler) PartUnitTrace(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "units", nil)
	if !ok {
		return
	}
	unitID, ok := h.pathID(w, r, "unitID")
	if !ok {
		return
	}
	unit, found, err := h.fetchUnitRow(r.Context(), unitID)
	if err != nil {
		h.renderError(w, r, "Error retrieving unit: "+err.Error())
		return
	}
	if !found || unit.PartID != p.ID {
		h.renderError(w, r, "Unit not found for this part")
		return
	}
	// A lot_serial unit belongs to its lot, and its as-built components ARE that lot's
	// (#746, finding 1). Seed the walk from both the unit (direct unit-endpoint edges)
	// and its lot (which carries the consumed-component genealogy written at build time),
	// sharing one visited set so nothing is double-expanded.
	roots := []traceRoot{{unitID, "unit"}}
	if unit.LotID != nil {
		roots = append(roots, traceRoot{*unit.LotID, "lot"})
	}
	var build *BuildOption
	var ancestors, descendants []TraceNode
	var typeOptions []string
	var dueRows []records.UnitDue
	if err := parallel(r.Context(),
		func(ctx context.Context) (err error) {
			if !unit.IsActive {
				return nil
			}
			dueRows, err = h.records().ListUnitDue(ctx, unitID)
			return pageErr("Error retrieving due dates", err)
		},
		func(ctx context.Context) (err error) {
			if unit.BuildID == nil {
				return nil
			}
			build, err = h.fetchBuildOption(ctx, *unit.BuildID)
			return pageErr("Error retrieving build", err)
		},
		func(ctx context.Context) (err error) {
			ancestors, err = h.genealogyTraceRoots(ctx, roots, true)
			return pageErr("Error tracing unit ancestry", err)
		},
		func(ctx context.Context) (err error) {
			descendants, err = h.genealogyTraceRoots(ctx, roots, false)
			return pageErr("Error tracing unit descendants", err)
		},
		func(ctx context.Context) (err error) {
			typeOptions, err = h.scopedRecordTypeOptions(ctx, records.ScopeUnit, unitID)
			return pageErr("Error retrieving record types", err)
		},
	); err != nil {
		h.renderError(w, r, err.Error())
		return
	}
	maps.Copy(data, map[string]any{
		"Unit": unit, "Build": build, "Ancestors": ancestors, "Descendants": descendants,
		"TypeOptions": typeOptions, "Due": unitDueViews(dueRows),
	})
	h.render(w, r, "parts/part_unit_trace.html", data)
}

// unitDueView is one tracked due date on the unit page (#447): the recurring form, its due date
// and the badge status ("overdue", "soon" or "").
type unitDueView struct {
	FormID         int
	FormPartNumber string
	Due            time.Time
	Status         string
}

func unitDueViews(rows []records.UnitDue) []unitDueView {
	today := records.Today()
	out := make([]unitDueView, len(rows))
	for i, d := range rows {
		out[i] = unitDueView{d.FormID, d.FormPartNumber, d.NextDueDate, records.DueStatus(d.NextDueDate, today)}
	}
	return out
}

// UnitRecordsRows — GET /api/part/{id}/units/{unitID}/records/rows. JSON rows
// for the records table on the unit trace page (#875).
func (h *Handler) UnitRecordsRows(w http.ResponseWriter, r *http.Request) {
	unitID, ok := pathIDJSON(w, r, "unitID")
	if !ok {
		return
	}
	out, err := h.scopedRecordsRows(r.Context(), records.ScopeUnit, unitID)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	writeJSON(w, out)
}

// unitSerialLocked reports whether a unit's serial is frozen — true once any locked
// form_record points at it (#736 §6 Q5: "editable until the unit's first locked
// form_record"). Scrap (is_active) stays editable regardless.
func (h *Handler) unitSerialLocked(ctx context.Context, unitID int) (bool, error) {
	return h.inventory().UnitSerialLocked(ctx, unitID)
}

// UnitNew — GET /part/{id}/units/new. Form to add a serial for a serial/lot_serial
// part with no test record involved (#799: a pre-existing unit that predates Arx's
// traceability data). Optionally links a lot and/or build for provenance.
func (h *Handler) UnitNew(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "units", nil)
	if !ok {
		return
	}
	var lots []LotOption
	var err error
	if models.TracksLots(p.TrackingMode) {
		lots, err = h.activeLotsForPart(r.Context(), p.ID)
		if err != nil {
			h.renderError(w, r, "Error retrieving lots: "+err.Error())
			return
		}
	}
	builds, err := h.activeBuildsForPart(r.Context(), p.ID)
	if err != nil {
		h.renderError(w, r, "Error retrieving builds: "+err.Error())
		return
	}
	maps.Copy(data, map[string]any{"Unit": UnitRow{}, "IsNew": true, "Lots": lots, "Builds": builds})
	h.render(w, r, "parts/part_unit_form.html", data)
}

// UnitCreate — POST /part/{id}/units. Manually mints a unit with source='manual',
// no test record involved (#799). lot_id/build_id are optional and, unlike a
// test-minted unit, may both be blank — the provenance CHECK dropped in migrate_799
// no longer requires either.
func (h *Handler) UnitCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "units")
	if !ok {
		return
	}
	serial := fv(r, "serial_number")
	if serial == "" {
		h.renderError(w, r, "Serial # is required.")
		return
	}
	lotArg, buildArg, err := h.recordLinkageArgs(r, h.inventory(), p.ID)
	if err != nil {
		log.Printf("invalid lot/build selection: %v", err)
		http.Error(w, "invalid lot or build selection", http.StatusBadRequest)
		return
	}
	unitID, err := h.inventory().CreateManualUnit(r.Context(), p.ID, serial, lotArg, buildArg)
	if err != nil {
		h.renderUnitSaveErr(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/units/%d", p.ID, unitID), http.StatusSeeOther)
}

// renderUnitSaveErr renders a friendly message for a duplicate serial
// (UQ_unit_serial), or the raw error otherwise — shared by UnitCreate and
// UnitUpdate, the two unit-writing handlers (#799). Matched case-insensitively:
// Postgres folds the unquoted constraint name to lowercase (uq_unit_serial).
func (h *Handler) renderUnitSaveErr(w http.ResponseWriter, r *http.Request, err error) {
	if strings.Contains(strings.ToLower(err.Error()), "uq_unit_serial") {
		h.renderError(w, r, "A unit with this serial already exists for this part.")
		return
	}
	h.renderError(w, r, "Error saving unit: "+err.Error())
}

// UnitEdit — GET /part/{id}/units/{unitID}/edit. Form to fix a typo'd serial or
// toggle scrap (#799). Serial is read-only once the unit's serial is locked (see
// unitSerialLocked).
func (h *Handler) UnitEdit(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "units", nil)
	if !ok {
		return
	}
	unitID, ok := h.pathID(w, r, "unitID")
	if !ok {
		return
	}
	unit, found, err := h.fetchUnitRow(r.Context(), unitID)
	if err != nil {
		h.renderError(w, r, "Error retrieving unit: "+err.Error())
		return
	}
	if !found || unit.PartID != p.ID {
		h.renderError(w, r, "Unit not found for this part")
		return
	}
	locked, err := h.unitSerialLocked(r.Context(), unitID)
	if err != nil {
		h.renderError(w, r, "Error checking unit lock state: "+err.Error())
		return
	}
	maps.Copy(data, map[string]any{"Unit": unit, "IsNew": false, "SerialLocked": locked})
	h.render(w, r, "parts/part_unit_form.html", data)
}

// UnitUpdate — POST /part/{id}/units/{unitID}. Saves the scrap toggle always, and
// the serial only when not locked (server-side re-check — never trust a disabled
// input alone) (#799).
func (h *Handler) UnitUpdate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "units")
	if !ok {
		return
	}
	unitID, ok := h.pathID(w, r, "unitID")
	if !ok {
		return
	}
	unit, found, err := h.fetchUnitRow(r.Context(), unitID)
	if err != nil {
		h.renderError(w, r, "Error retrieving unit: "+err.Error())
		return
	}
	if !found || unit.PartID != p.ID {
		h.renderError(w, r, "Unit not found for this part")
		return
	}
	isActive := fv(r, "is_active") != ""
	locked, err := h.unitSerialLocked(r.Context(), unitID)
	if err != nil {
		h.renderError(w, r, "Error checking unit lock state: "+err.Error())
		return
	}
	if locked {
		err = h.inventory().SetUnitActive(r.Context(), unitID, p.ID, isActive)
	} else {
		serial := fv(r, "serial_number")
		if serial == "" {
			h.renderError(w, r, "Serial # is required.")
			return
		}
		err = h.inventory().UpdateUnit(r.Context(), unitID, p.ID, serial, isActive)
	}
	if err != nil {
		h.renderUnitSaveErr(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/units/%d", p.ID, unitID), http.StatusSeeOther)
}

// PopoutUnit renders the unit hover-popout fragment (#387): lot, build, test-record pass/fail
// summary and what the unit was consumed into.
func (h *Handler) PopoutUnit(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	u, found, err := h.inventory().GetUnit(ctx, id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	buildLabel := ""
	if u.BuildID != nil {
		b, err := h.fetchBuildOption(ctx, *u.BuildID)
		if err != nil {
			serverError(w, "database error", err)
			return
		}
		if b != nil {
			buildLabel = b.Label
		}
	}
	recs, err := h.records().UnitRecordSummary(ctx, id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	var pass, fail int
	for _, rec := range recs {
		switch rec.State() {
		case "Pass":
			pass++
		case "Fail":
			fail++
		}
	}
	total := len(recs)
	recs, recMore := capPopoutRows(recs)
	cons, err := h.inventory().UnitConsumers(ctx, id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	cons, consMore := capPopoutRows(cons)
	h.renderPopout(w, "popout_unit", map[string]any{
		"ID": u.ID, "Serial": u.SerialNumber, "PartID": u.PartID, "PartNumber": u.PartNumber, "IsActive": u.IsActive,
		"LotID": u.LotID, "LotNumber": u.LotNumber, "BuildLabel": buildLabel,
		"RecTotal": total, "RecPass": pass, "RecFail": fail, "Records": recs, "RecMore": recMore,
		"Consumers": cons, "ConsMore": consMore,
	})
}
