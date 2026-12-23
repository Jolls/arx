package main

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"time"

	"arx/internal/inventory"
	"arx/internal/records"
)

// Lot control (#676, part of the #568 lot epic). A lot is one batch instance of a
// lot-tracked part (part.tracking_mode lot/lot_serial). Purchased lots are created at goods
// receipt (po_line_id set); manufactured lots are created by a build that produces
// a lot-tracked output part. Auto-issued lot_number defaults to the lot's own id
// (#687); lot_description carries the human-readable provenance. The genealogy
// table records which parent (component) lots were consumed into a child (output) lot.

// ── Lots view (#676) ─────────────────────────────────────────────────────────

// traceRoot is one starting node (a lot or a unit) for a genealogy walk.
type traceRoot struct {
	id       int
	nodeType string // "lot" | "unit"
}

// genealogyTrace walks the genealogy table from a single root — see genealogyTraceRoots.
func (h *Handler) genealogyTrace(ctx context.Context, rootID int, rootType string, ancestors bool) ([]inventory.TraceNode, error) {
	return h.genealogyTraceRoots(ctx, []traceRoot{{rootID, rootType}}, ancestors)
}

// genealogyTraceRoots walks the genealogy table from one or more roots and returns the
// reachable lot/unit nodes flattened depth-first (ancestors=parents down to raw vendor
// lots / root units, or descendants=children). A single visited set is shared across
// all roots so a node reachable from several roots is expanded once. It is keyed by
// (NodeType, ID): lot and unit id spaces are independent, so a bare int key would
// falsely conflate a lot and a unit that share the same id. Multiple roots let a unit
// be traced together with its lot (#746): a lot_serial unit's as-built components are
// its lot's, so its birth certificate seeds from both the unit and the lot it belongs to.
func (h *Handler) genealogyTraceRoots(ctx context.Context, roots []traceRoot, ancestors bool) ([]inventory.TraceNode, error) {
	rs := make([]inventory.TraceRoot, len(roots))
	for i, rt := range roots {
		rs[i] = inventory.TraceRoot{ID: rt.id, NodeType: rt.nodeType}
	}
	return h.inventory().Trace(ctx, rs, ancestors)
}

// PartLots — GET /part/{id}/lots. Lists a lot-controlled part's lots, each linking
// to its genealogy trace.
func (h *Handler) PartLots(w http.ResponseWriter, r *http.Request) {
	var lots []inventory.LotRow
	var hasSources map[int]bool
	data, _, ok := h.partTab(w, r, "lots", func(ctx context.Context, pid int) (err error) {
		if lots, err = h.inventory().ListPartLots(ctx, pid); err != nil {
			return pageErr("Error retrieving lots", err)
		}
		lotIDs := make([]int, len(lots))
		for i, l := range lots {
			lotIDs[i] = l.ID
		}
		hasSources, err = h.inventory().LotsWithSources(ctx, lotIDs)
		return pageErr("Error retrieving lot sources", err)
	})
	if !ok {
		return
	}
	data["Lots"] = lots
	data["HasSources"] = hasSources
	h.render(w, r, "parts/part_lots.html", data)
}

// PartLotTrace — GET /part/{id}/lots/{lotID}. Shows one lot's genealogy: its
// ancestors (recursed to raw vendor lots) and descendants.
func (h *Handler) PartLotTrace(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "lots", nil)
	if !ok {
		return
	}
	lotID, ok := h.pathID(w, r, "lotID")
	if !ok {
		return
	}
	lot, found, err := h.inventory().GetLot(r.Context(), lotID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving lot", err))
		return
	}
	if !found || lot.PartID != p.ID {
		h.renderError(w, r, "Lot not found for this part")
		return
	}
	var ancestors, descendants []inventory.TraceNode
	var typeOptions []string
	var units []inventory.UnitRow
	if err := parallel(r.Context(),
		func(ctx context.Context) (err error) {
			ancestors, err = h.genealogyTrace(ctx, lotID, "lot", true)
			return pageErr("Error tracing lot ancestry", err)
		},
		func(ctx context.Context) (err error) {
			descendants, err = h.genealogyTrace(ctx, lotID, "lot", false)
			return pageErr("Error tracing lot descendants", err)
		},
		func(ctx context.Context) (err error) {
			typeOptions, err = h.scopedRecordTypeOptions(ctx, records.ScopeLot, lotID)
			return pageErr("Error retrieving record types", err)
		},
		func(ctx context.Context) (err error) {
			units, err = h.inventory().ListLotUnits(ctx, lotID)
			return pageErr("Error retrieving lot units", err)
		},
	); err != nil {
		h.renderError(w, r, h.userText(err))
		return
	}
	maps.Copy(data, map[string]any{
		"Lot": lot, "Ancestors": ancestors, "Descendants": descendants, "Units": units,
		"TypeOptions": typeOptions,
	})
	h.render(w, r, "parts/part_lot_trace.html", data)
}

// LotRecordsRows — GET /api/part/{id}/lots/{lotID}/records/rows. JSON rows for
// the records table on the lot trace page (#875).
func (h *Handler) LotRecordsRows(w http.ResponseWriter, r *http.Request) {
	lotID, ok := pathIDJSON(w, r, "lotID")
	if !ok {
		return
	}
	out, err := h.scopedRecordsRows(r.Context(), records.ScopeLot, lotID)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	writeJSON(w, out)
}

// LotEdit — GET /part/{id}/lots/{lotID}/edit. Form to edit a lot's Lot
// Description and Vendor Lot (#701) — the only two free-text fields set at
// creation that are safe to revise after the fact.
func (h *Handler) LotEdit(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "lots", nil)
	if !ok {
		return
	}
	lotID, ok := h.pathID(w, r, "lotID")
	if !ok {
		return
	}
	lot, found, err := h.inventory().GetLot(r.Context(), lotID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving lot", err))
		return
	}
	if !found || lot.PartID != p.ID {
		h.renderError(w, r, "Lot not found for this part")
		return
	}
	data["Lot"] = lot
	h.render(w, r, "parts/part_lot_edit.html", data)
}

// LotUpdate — POST /part/{id}/lots/{lotID}. Saves Lot Description and Vendor
// Lot; every other lot field is read-only (#701).
func (h *Handler) LotUpdate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "lots")
	if !ok {
		return
	}
	lotID, ok := h.pathID(w, r, "lotID")
	if !ok {
		return
	}
	lot, found, err := h.inventory().GetLot(r.Context(), lotID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving lot", err))
		return
	}
	if !found || lot.PartID != p.ID {
		h.renderError(w, r, "Lot not found for this part")
		return
	}
	description := fv(r, "lot_description")
	vendorLot := fv(r, "vendor_lot")
	notes := fv(r, "notes")
	err = h.inventory().UpdateLot(r.Context(), lotID, p.ID, description, vendorLot, notes)
	if err != nil {
		h.renderError(w, r, h.userErr("Error saving lot", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/lots/%d", p.ID, lotID), http.StatusFound)
}

// appendLotNote appends one entry to a lot's notes (#872). The concatenation happens
// server-side, from just the new text, rather than the caller posting back a whole
// rewritten field: a test record's edit page stays open for a whole session, so a
// full-field write would silently drop anything another tester appended in the
// meantime. Entries carry a [username date] prefix — a multi-author free-text field
// is unreadable without attribution. Takes the caller's tx so an append made while saving
// a record rolls back with the record if that save fails.
func (h *Handler) appendLotNote(ctx context.Context, tx *txLogger, lotID int, text, username string) error {
	return inventory.New(tx).AppendLotNote(ctx, lotID, text, username, time.Now().In(h.userLocationCtx(ctx)))
}

// ── All lots (#701) ──────────────────────────────────────────────────────────

// AllLots — GET /lots. Cross-part list of every lot, newest first, for
// browsing without drilling into a specific part first.
func (h *Handler) AllLots(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, "parts/all_lots.html", map[string]any{
		"ActiveTab": "records", "SectionTab": "lots",
	})
}

// AllLotsRows — GET /api/lots/rows. JSON rows for the All Lots table (#411).
func (h *Handler) AllLotsRows(w http.ResponseWriter, r *http.Request) {
	lots, err := h.inventory().ListAllLots(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	writeJSON(w, lotListRows(lots, h.userLocation(r)))
}

// lotListRow is one row of /api/lots/rows (#411); dates arrive pre-formatted in the user's zone.
type lotListRow struct {
	ID       int    `json:"id"`
	PartID   int    `json:"partId"`
	Lot      string `json:"lot"`
	Vendor   string `json:"vendorLot"`
	LotDesc  string `json:"lotDesc"`
	PN       string `json:"pn"`
	PartDesc string `json:"partDesc"`
	Notes    string `json:"notes"`
	Created  string `json:"created"`
	Active   bool   `json:"active"`
}

func lotListRows(lots []inventory.LotRow, loc *time.Location) []lotListRow {
	out := make([]lotListRow, len(lots))
	for i, l := range lots {
		out[i] = lotListRow{ID: l.ID, PartID: l.PartID, Lot: l.LotNumber, Vendor: l.VendorLot, LotDesc: l.LotDescription,
			PN: l.PartNumber, PartDesc: l.PartDescription, Notes: l.Notes, Created: localTime(loc, l.CreatedAt).Format("2006-01-02"), Active: l.IsActive}
	}
	return out
}

// unitListRow is one row of /api/units/rows (#411); LotID is 0 when the unit has no lot.
type unitListRow struct {
	ID       int    `json:"id"`
	PartID   int    `json:"partId"`
	SN       string `json:"sn"`
	PN       string `json:"pn"`
	PartDesc string `json:"partDesc"`
	LotID    int    `json:"lotId"`
	Lot      string `json:"lot"`
	Created  string `json:"created"`
	Active   bool   `json:"active"`
}

func unitListRows(units []inventory.UnitRow, loc *time.Location) []unitListRow {
	out := make([]unitListRow, len(units))
	for i, u := range units {
		out[i] = unitListRow{ID: u.ID, PartID: u.PartID, SN: u.SerialNumber, PN: u.PartNumber, PartDesc: u.PartDescription,
			LotID: u.LotIDVal(), Lot: u.LotNumber, Created: localTime(loc, u.CreatedAt).Format("2006-01-02"), Active: u.IsActive}
	}
	return out
}

// buildListRow is one row of /api/builds/rows (#411); OutLotID is 0 when the build made no lot.
type buildListRow struct {
	ID       int    `json:"id"`
	PartID   int    `json:"partId"`
	PN       string `json:"pn"`
	PartDesc string `json:"partDesc"`
	Qty      string `json:"qty"`
	Date     string `json:"date"`
	OutLotID int    `json:"outLotId"`
	Lot      string `json:"lot"`
	Note     string `json:"note"`
}

func buildListRows(builds []inventory.BuildListRow) []buildListRow {
	out := make([]buildListRow, len(builds))
	for i, b := range builds {
		out[i] = buildListRow{ID: b.ID, PartID: b.PartID, PN: b.PartNumber, PartDesc: b.PartDescription, Qty: b.Qty.String(),
			Date: b.BuildDate.Format("2006-01-02"), OutLotID: b.OutputLotIDVal(), Lot: b.LotNumber, Note: b.Note}
	}
	return out
}

// ── All units / all builds (#362) ────────────────────────────────────────────

// AllUnits — GET /units. Cross-part list of every serialized unit, newest first.
func (h *Handler) AllUnits(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, "parts/all_units.html", map[string]any{
		"ActiveTab": "records", "SectionTab": "units",
	})
}

// AllUnitsRows — GET /api/units/rows. JSON rows for the All Units table (#411).
func (h *Handler) AllUnitsRows(w http.ResponseWriter, r *http.Request) {
	units, err := h.inventory().ListAllUnits(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	writeJSON(w, unitListRows(units, h.userLocation(r)))
}

// AllBuilds — GET /builds. Cross-part list of every build, newest first.
func (h *Handler) AllBuilds(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, "parts/all_builds.html", map[string]any{
		"ActiveTab": "records", "SectionTab": "builds",
	})
}

// AllBuildsRows — GET /api/builds/rows. JSON rows for the All Builds table (#411).
func (h *Handler) AllBuildsRows(w http.ResponseWriter, r *http.Request) {
	builds, err := h.inventory().ListAllBuilds(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	writeJSON(w, buildListRows(builds))
}

// APILotSources returns a lot's immediate source lots/units as JSON, used to
// lazily expand a row in the part's Lots list.
func (h *Handler) APILotSources(w http.ResponseWriter, r *http.Request) {
	lotID, ok := pathIDJSON(w, r, "lotID")
	if !ok {
		return
	}
	nodes, err := h.inventory().Sources(r.Context(), lotID)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	writeJSON(w, nodes)
}

// PopoutLotConsumers renders the "Consumed into" hover-popout fragment for a lot.
func (h *Handler) PopoutLotConsumers(w http.ResponseWriter, r *http.Request) {
	lotID, ok := h.pathID(w, r, "lotID")
	if !ok {
		return
	}
	nodes, err := h.inventory().Consumers(r.Context(), lotID)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	h.renderPopout(w, "popout_lot_consumers", nodes)
}
