package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"arx/arx_go/models"
	"arx/internal/inventory"
	"arx/internal/records"
)

// testForm copies a form header into the model the templates render.
func testForm(f records.FormHeader) models.TestForm {
	return models.TestForm{
		ID: f.ID, PartNumberID: f.PartNumberID, IsLocked: f.IsLocked, TestOrder: f.TestOrder,
		PartNumber: f.PartNumber, Description: f.Description, RecordTypes: f.RecordTypes,
		InstrumentTypes: f.InstrumentTypes, Revision: f.Revision, SerialPrefix: f.SerialPrefix, SerialPad: f.SerialPad,
		RecurrenceDays: f.RecurrenceDays,
	}
}

// testRecord copies a record row into the model the templates render.
func testRecord(r records.Record) models.TestRecord {
	return models.TestRecord{
		ID: r.ID, FormID: r.FormID, PartNumberID: r.PartID, SerialNumber: r.SerialNumber,
		SerialNumberPN: r.SubjectPartNumber, SerialNumberDesc: r.SubjectPNDescription, RecordDate: r.RecordDate,
		RecordType: r.RecordType, Notes: r.Notes, InstrumentType: r.InstrumentType, IsLocked: r.IsLocked,
		IsApproved: r.IsApproved, IsActive: r.IsActive, TestOrder: r.TestOrder,
		LotID: r.LotID, BuildID: r.BuildID, UnitID: r.UnitID,
		NextDueDate: r.NextDueDate, NextDueSuperseded: r.NextDueSuperseded,
	}
}

// recordDueStatus is the badge status of a record's own next-due date (#447): "" unless it is a
// locked unit record still current for its form and unit (a newer locked record supersedes it);
// records without a unit aren't tracked, matching the dashboard and unit page.
func recordDueStatus(rec models.TestRecord) string {
	if rec.NextDueDate == nil || rec.UnitID == nil || !rec.IsLocked || rec.NextDueSuperseded {
		return ""
	}
	return records.DueStatus(*rec.NextDueDate, records.Today())
}

// recordStatus is the records-table status label of a listed record.
func recordStatus(locked, approved bool) string {
	switch {
	case approved:
		return "approved"
	case locked:
		return "complete"
	default:
		return "wip"
	}
}

// stepAppliesToRecord returns true if the step should be shown for the given instrument type.
// Empty instrument_types on the step means the step applies to all records.
// Empty instrument_type on the record means no filtering — show all steps.
func stepAppliesToRecord(instrumentTypes, recordType string) bool {
	if instrumentTypes == "" || recordType == "" {
		return true
	}
	for t := range strings.SplitSeq(instrumentTypes, ",") {
		if strings.EqualFold(strings.TrimSpace(t), strings.TrimSpace(recordType)) {
			return true
		}
	}
	return false
}

// stepVisibleOnRecord decides whether an archived step should appear on a record.
// Archived (retired) steps are kept off new records but stay visible on historical
// records that already recorded a result for them. Non-archived steps are unaffected.
func stepVisibleOnRecord(archived, hasResult bool) bool {
	return !archived || hasResult
}

// stepFromResult builds a render step from a materialized snapshot row (#487). A saved record
// renders entirely from these — the live form_row is never consulted for a materialized row.
func stepFromResult(tid int, res *models.TestResult) *models.TestStep {
	return &models.TestStep{
		ID:            tid,
		Type:          res.Type,
		Parameter:     res.Parameter,
		Specification: res.Specification,
		SpecMin:       res.SpecMin,
		SpecNom:       res.SpecNom,
		SpecMax:       res.SpecMax,
		SpecUnits:     res.SpecUnits,
		PFType:        res.PFType,
		Format:        res.Format,
		HideFormula:   res.HideFormula,
		DefaultResult: res.DefaultResult,
	}
}

// RecordsList — GET /forms/{id}/records
func (h *Handler) RecordsList(w http.ResponseWriter, r *http.Request) {
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	// Load the form header.
	hdr, err := h.records().GetFormHeader(r.Context(), formID)
	if err == sql.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	form := testForm(hdr)

	lockedCount, _ := strconv.Atoi(r.URL.Query().Get("locked"))

	// Distinct Type (record_type) values for this form, to populate the filter datalist.
	typeOptions, terr := h.records().ListRecordTypes(r.Context(), records.ScopeForm, formID)
	if terr != nil {
		log.Printf("RecordsList: type filter error: %v", terr)
	}

	h.renderRecords(w, r, "records_index.html", map[string]any{
		"Form":        form,
		"TypeOptions": typeOptions,
		"LockedCount": lockedCount,
		"CSRFToken":   h.csrfToken(w, r),
		"ActiveTab":   "records",
		"TestMode":    h.cfg().TestMode,
	})
}

// RecordsRows — GET /api/forms/{id}/records/rows
// JSON rows for the shared client-side table (mirrors PartsRows/PORows/etc. in parts.go/pos.go).
// Filtering/sorting/pagination are done client-side; this returns every active record
// for the form in the same default order RecordsList used to apply server-side.
func (h *Handler) RecordsRows(w http.ResponseWriter, r *http.Request) {
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	start := time.Now()

	type row struct {
		ID           int    `json:"id"`
		PartNumberID int    `json:"pnId"`
		SN           string `json:"sn"`
		SNPN         string `json:"snPN"`
		SNDesc       string `json:"snDesc"`
		Date         string `json:"date"`
		Type         string `json:"type"`
		Status       string `json:"status"`
		FormRev      string `json:"formRev"`
	}

	listed, err := h.records().ListFormRecords(r.Context(), formID)
	if err != nil {
		serverError(w, "database error", err)
		return
	}

	out := make([]row, 0)
	for _, l := range listed {
		rec := row{ID: l.ID, PartNumberID: l.PartID, SN: l.SerialNumber, SNPN: l.SubjectPartNumber,
			SNDesc: l.SubjectPNDescription, Type: l.RecordType, Status: recordStatus(l.IsLocked, l.IsApproved),
			FormRev: models.TestRecord{FormRevision: l.FormRevision}.FormRevLabel()}
		if l.RecordDate != nil {
			rec.Date = l.RecordDate.Format("2006-01-02 15:04")
		}
		out = append(out, rec)
	}
	log.Printf("[rows] records form=%d: %d rows in %v", formID, len(out), time.Since(start))
	writeJSON(w, out)
}

// scopedRecordRow is one row for the Part/Lot/Unit-scoped records tables
// (PartRecordsRows/LotRecordsRows/UnitRecordsRows, #875) — like RecordsRows'
// row but spans multiple forms, so it carries the Form (test template) too.
type scopedRecordRow struct {
	ID           int    `json:"id"`
	PartNumberID int    `json:"pnId"`
	SN           string `json:"sn"`
	SNPN         string `json:"snPN"`
	SNDesc       string `json:"snDesc"`
	Date         string `json:"date"`
	Type         string `json:"type"`
	Status       string `json:"status"`
	FormRev      string `json:"formRev"`
	FormID       int    `json:"formId"`
	FormLabel    string `json:"formLabel"` // "<form part number> — <form description>"
}

// scopedRecordsRows returns every active form_record of a part, lot or unit
// (records.ScopePart / ScopeLot / ScopeUnit), across all forms, for the
// Part/Lot/Unit records tables (#875).
func (h *Handler) scopedRecordsRows(ctx context.Context, scope records.Scope, id int) ([]scopedRecordRow, error) {
	listed, err := h.records().ListScopedRecords(ctx, scope, id)
	if err != nil {
		return nil, err
	}

	out := make([]scopedRecordRow, 0)
	for _, l := range listed {
		rec := scopedRecordRow{ID: l.ID, PartNumberID: l.PartID, SN: l.SerialNumber, SNPN: l.SubjectPartNumber,
			SNDesc: l.SubjectPNDescription, Type: l.RecordType, Status: recordStatus(l.IsLocked, l.IsApproved),
			FormRev: models.TestRecord{FormRevision: l.FormRevision}.FormRevLabel(), FormID: l.FormID}
		if l.RecordDate != nil {
			rec.Date = l.RecordDate.Format("2006-01-02 15:04")
		}
		rec.FormLabel = l.FormPartNumber
		if l.FormDescription != "" {
			rec.FormLabel += " — " + l.FormDescription
		}
		out = append(out, rec)
	}
	return out, nil
}

// scopedRecordTypeOptions returns distinct non-empty record_type (Type) values for
// the filter-row datalist, scoped the same way as scopedRecordsRows.
func (h *Handler) scopedRecordTypeOptions(ctx context.Context, scope records.Scope, id int) ([]string, error) {
	return h.records().ListRecordTypes(ctx, scope, id)
}

// loadRecordResults loads the materialized snapshot rows for a record, keyed by form_row_id (#487).
// svc is h.records(), or a Service over the caller's tx when the read belongs to a write.
func (h *Handler) loadRecordResults(ctx context.Context, svc *records.Service, recordID int) (map[int]*models.TestResult, error) {
	rows, err := svc.ListResults(ctx, recordID)
	if err != nil {
		return nil, err
	}
	return testResults(rows), nil
}

// testResults keys a record's result rows by form_row_id as render models.
func testResults(rows []records.ResultRow) map[int]*models.TestResult {
	results := map[int]*models.TestResult{}
	for _, r := range rows {
		res := models.TestResult{
			ID: r.ID, RecordID: r.FormRecordID, TestID: r.FormRowID, Parameter: r.Parameter,
			Specification: r.Specification, Result: r.Result, Comment: r.Comment,
			SpecMin: r.SpecMin, SpecNom: r.SpecNom, SpecMax: r.SpecMax, SpecUnits: r.SpecUnits,
			PFType: r.PfType, Format: r.Format, Type: r.Type, HideFormula: r.HideFormula,
			DefaultResult: r.DefaultResult, EvalMin: r.EvalMin, EvalNom: r.EvalNom, EvalMax: r.EvalMax,
			UpdatedAt: r.UpdatedAt,
		}
		if r.PassFail.Valid {
			res.PassFail = &r.PassFail.Bool
		}
		results[res.TestID] = &res
	}
	return results
}

// loadFrozenRows builds the ordered, frozen rows for a saved record and the resolver for them. Content
// comes from the materialized snapshot; steps with no snapshot row (headings/unrecorded rows on a pre-#487
// record) fall back to the live definition. Visibility (hide_formula, archived, instrument type) is
// applied. Rows carry their raw definition; the caller resolves them (resolveRows). The edit view also
// embeds the resolver's steps and stored values for live re-resolution (/api/steps/resolve).
// includeHidden=true keeps steps whose hide_formula currently evaluates to hidden, flagging them
// ResultRow.Hidden instead of dropping them. The edit view passes true so client-side JS can toggle
// visibility live as results change; the read-only/print views pass false.
func (h *Handler) loadFrozenRows(ctx context.Context, record *models.TestRecord, form *models.TestForm, includeHidden bool) ([]models.ResultRow, *stepResolver, error) {
	results, err := h.loadRecordResults(ctx, h.records(), record.ID)
	if err != nil {
		return nil, nil, err
	}
	liveSteps, err := h.loadSteps(ctx, h.records(), form.ID)
	if err != nil {
		return nil, nil, err
	}
	rows, res := frozenRows(results, liveSteps, record, form, includeHidden)
	return rows, res, nil
}

// frozenRows is loadFrozenRows' assembly over already-loaded results and live steps. It runs no queries:
// query-derived values come from what the last save stored.
func frozenRows(results map[int]*models.TestResult, liveSteps map[int]*models.TestStep, record *models.TestRecord, form *models.TestForm, includeHidden bool) ([]models.ResultRow, *stepResolver) {
	res := newStepResolver(recordStepSet(results, liveSteps), recordStepCtx(results, record, form))

	ids := record.OrderedTestIDs()
	if len(ids) == 0 {
		ids = form.OrderedTestIDs()
	}

	var rows []models.ResultRow
	for _, tid := range ids {
		if r, ok := results[tid]; ok {
			// Frozen snapshot row — visibility from the frozen hide formula against own results.
			hidden := res.step(tid).Hidden
			if hidden && !includeHidden {
				continue
			}
			rows = append(rows, models.ResultRow{Step: stepFromResult(tid, r), Result: r, Level: r.Type, Hidden: hidden})
			continue
		}
		// Legacy fallback: render from the live definition (un-materialized row on an old record).
		step, ok := liveSteps[tid]
		if !ok {
			continue
		}
		if !stepVisibleOnRecord(step.Archived, false) {
			continue
		}
		hidden := res.step(tid).Hidden
		if hidden && !includeHidden {
			continue
		}
		if !stepAppliesToRecord(step.InstrumentTypes, record.InstrumentType) {
			continue
		}
		cp := *step // the row's own copy: resolveRows overwrites it, and the resolver reads liveSteps
		rows = append(rows, models.ResultRow{Step: &cp, Result: nil, Level: step.Type, Hidden: hidden})
	}
	return rows, res
}

// resolveRows writes each row's resolved definition onto it (headings included).
func resolveRows(rows []models.ResultRow, res *stepResolver) {
	for i := range rows {
		if rows[i].Step != nil {
			applyResolved(&rows[i], res.step(rows[i].Step.ID))
		}
	}
}

// resolveReadOnlyRows resolves rows for the read-only view and print, which show only what was recorded:
// the frozen default is dropped and an unfilled row is presented as untouched.
func resolveReadOnlyRows(rows []models.ResultRow, res *stepResolver) {
	resolveRows(rows, res)
	for i := range rows {
		row := &rows[i]
		if row.Level > 0 || row.Step == nil {
			continue
		}
		row.Step.DefaultResult = ""
		if row.Result != nil && row.Result.Result == "" && row.Result.Comment == "" {
			row.Result = nil
		}
	}
}

// RecordDetail — GET /records/{id}
func (h *Handler) RecordDetail(w http.ResponseWriter, r *http.Request) {
	recordID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	rec, err := h.records().GetRecord(r.Context(), recordID)
	if err == sql.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	record := testRecord(rec)

	// Independent reads (#426); record is read-only until parallel returns. Prev/next IDs are
	// 0 when the record isn't an active record of the form, same ordering as the records list.
	var (
		hdr            records.FormHeader
		results        map[int]*models.TestResult
		liveSteps      map[int]*models.TestStep
		prevID, nextID int
		eventRows      []records.Event
		snapshots      map[int][]models.SnapshotDiffRow
		trace          *RecordTrace
	)
	err = parallel(r.Context(),
		func(ctx context.Context) (err error) { hdr, err = h.records().GetFormHeader(ctx, record.FormID); return },
		func(ctx context.Context) (err error) { results, err = h.loadRecordResults(ctx, h.records(), record.ID); return },
		func(ctx context.Context) (err error) { liveSteps, err = h.loadSteps(ctx, h.records(), record.FormID); return },
		func(ctx context.Context) error {
			prevID, nextID, _ = h.records().Neighbors(ctx, record.FormID, recordID)
			return nil
		},
		func(ctx context.Context) (err error) {
			// Lifecycle audit trail (#250) — complete/approve/unlock events, oldest first.
			if eventRows, err = h.records().ListEvents(ctx, recordID); err != nil {
				log.Printf("RecordDetail: audit trail query error: %v", err)
			}
			return nil
		},
		func(ctx context.Context) (err error) {
			// Per-lock result snapshots (#251), keyed by event_id and diffed against the prior snapshot.
			if snapshots, err = h.loadEventSnapshots(ctx, recordID); err != nil {
				log.Printf("RecordDetail: event snapshots error: %v", err)
			}
			return nil
		},
		func(ctx context.Context) (err error) { trace, err = h.loadRecordTrace(ctx, &record, false); return },
	)
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	form := testForm(hdr)

	// Build the frozen rows from the materialized snapshot (live def is only a legacy fallback).
	resultRows, res := frozenRows(results, liveSteps, &record, &form, false)
	resolveReadOnlyRows(resultRows, res)

	imageRows, fileRows := splitAttachRows(resultRows)

	var events []models.RecordEvent
	for _, e := range eventRows {
		events = append(events, models.RecordEvent{ID: e.ID, TestRecordID: e.FormRecordID, EventType: e.EventType,
			Username: e.Username, EventDate: &e.EventDate, Comments: e.Comments})
	}

	canApproveRecords := false
	if u := h.currentUser(r); u != nil {
		canApproveRecords = u.CanApproveRecords
	}

	h.renderRecords(w, r, "records_show.html", map[string]any{
		"Form":              form,
		"Record":            record,
		"DueStatus":         recordDueStatus(record),
		"Rows":              resultRows,
		"ImageRows":         imageRows,
		"FileRows":          fileRows,
		"Events":            events,
		"Snapshots":         snapshots,
		"AuditResults":      true,
		"Trace":             trace,
		"CanApproveRecords": canApproveRecords,
		"PrevID":            prevID,
		"NextID":            nextID,
		"CSRFToken":         h.csrfToken(w, r),
		"ActiveTab":         "records",
		"TestMode":          h.cfg().TestMode,
		"DebugMode":         h.cfg().DebugMode,
	})
}

// RecordPrint — GET /records/{id}/print
func (h *Handler) RecordPrint(w http.ResponseWriter, r *http.Request) {
	recordID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	rec, err := h.records().GetRecord(r.Context(), recordID)
	if err == sql.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	record := testRecord(rec)

	hdr, err := h.records().GetFormHeader(r.Context(), record.FormID)
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	form := testForm(hdr)

	// Build the frozen rows from the materialized snapshot (live def is only a legacy fallback).
	resultRows, res, err := h.loadFrozenRows(r.Context(), &record, &form, false)
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	resolveReadOnlyRows(resultRows, res)

	imageRows, fileRows := splitAttachRows(resultRows)

	h.renderPrintRecords(w, "record_print.html", map[string]any{
		"Form":      form,
		"Record":    record,
		"Rows":      resultRows,
		"ImageRows": imageRows,
		"FileRows":  fileRows,
		"ActiveTab": "records",
		"TestMode":  h.cfg().TestMode,
	})
}

// resultDef is the (baked) step definition a result row freezes.
func resultDef(s *models.TestStep) records.ResultDef {
	return records.ResultDef{Type: s.Type, Parameter: s.Parameter, Specification: s.Specification, SpecMin: s.SpecMin,
		SpecNom: s.SpecNom, SpecMax: s.SpecMax, SpecUnits: s.SpecUnits, PFType: s.PFType, Format: s.Format,
		HideFormula: s.HideFormula, DefaultResult: s.DefaultResult}
}

// RecordTrace is the lot/build linkage panel for a test record (#677): the currently
// linked lot/build, and — when editable — the pickable options plus whether the part
// can be built. Nil when the record has no resolved part.
type RecordTrace struct {
	PartID        int
	IsLotTracked  bool
	TracksSerials bool             // the record's part is serial/lot_serial → tested records mint a unit (#745)
	Buildable     bool             // the record's part has a BOM → offer "Build this unit"
	LinkedLot     *LotRow          // currently linked lot, nil if none
	LinkedBuild   *BuildOption     // currently linked build, nil if none
	SelectedLot   int              // record.LotID (0 = none) — for the picker's selected option
	SelectedBuild int              // record.BuildID (0 = none)
	Lots          []LotOption      // active lots to pick (editable view only)
	Builds        []BuildOption    // builds to pick (editable view only)
	Components    []buildComponent // BOM lines for the inline build-at-test-time panel (#747; editable + Buildable)
}

// loadRecordTrace builds the traceability view for a record's tested part (#677).
// Returns nil (no error) when the record has no resolved part. When editable, it also
// loads the pickable lot/build options for the edit form.
func (h *Handler) loadRecordTrace(ctx context.Context, record *models.TestRecord, editable bool) (*RecordTrace, error) {
	if record.PartNumberID == 0 {
		return nil, nil
	}
	t := &RecordTrace{PartID: record.PartNumberID}
	// A unit-level record carries its provenance on the unit, not the form_record
	// (#745, Q8): lot_id/build_id are left NULL and read through the unit. Resolve the
	// effective lot/build here so the picker shows them selected and re-submits them —
	// without this, re-saving a serial record would clear its unit link.
	lotID, buildID := record.LotID, record.BuildID
	if record.UnitID != nil {
		ulot, ubuild, err := h.inventory().UnitProvenance(ctx, *record.UnitID)
		if err != nil {
			return nil, err
		}
		if ulot != nil {
			lotID = ulot
		}
		if ubuild != nil {
			buildID = ubuild
		}
	}
	if lotID != nil {
		t.SelectedLot = *lotID
	}
	if buildID != nil {
		t.SelectedBuild = *buildID
	}

	// The tested part's lot-tracking + whether it has a BOM (is buildable).
	// part_id is a logical reference with no FK, so a stale id may not resolve —
	// treat that as simply having no trace rather than failing the whole page.
	tracking, err := h.records().GetPartTracking(ctx, record.PartNumberID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.IsLotTracked = models.TracksLots(tracking.TrackingMode)
	t.TracksSerials = models.TracksSerials(tracking.TrackingMode)
	t.Buildable = tracking.BomCount > 0

	if lotID != nil {
		if lr, found, err := h.fetchLotRow(ctx, *lotID); err != nil {
			return nil, err
		} else if found {
			t.LinkedLot = &lr
		}
	}
	if buildID != nil {
		b, err := h.fetchBuildOption(ctx, *buildID)
		if err != nil {
			return nil, err
		}
		t.LinkedBuild = b
	}

	if editable {
		if t.IsLotTracked {
			lots, err := h.activeLotsForPart(ctx, record.PartNumberID)
			if err != nil {
				return nil, err
			}
			// The currently-linked lot may since have been deactivated; keep it in the
			// options (it's the selected one) so saving the form doesn't silently clear
			// a still-valid link the user never touched.
			if t.SelectedLot != 0 && t.LinkedLot != nil && !containsLotOption(lots, t.SelectedLot) {
				lots = append(lots, LotOption{ID: t.LinkedLot.ID, Label: t.LinkedLot.LotNumber + " (inactive)"})
			}
			t.Lots = lots
		}
		builds, err := h.activeBuildsForPart(ctx, record.PartNumberID)
		if err != nil {
			return nil, err
		}
		t.Builds = builds
		// #747: BOM components for the inline "build this unit" panel — only when the
		// part is actually buildable (has a BOM).
		if t.Buildable {
			comps, err := h.loadBuildComponents(ctx, record.PartNumberID)
			if err != nil {
				return nil, err
			}
			t.Components = comps
		}
	}
	return t, nil
}

// containsLotOption reports whether lots already includes the lot with id lotID.
func containsLotOption(lots []LotOption, lotID int) bool {
	for _, o := range lots {
		if o.ID == lotID {
			return true
		}
	}
	return false
}

// recordLinkageArgs reads and validates the lot_id/build_id form fields for a record
// whose tested part is partID (#677), for saving alongside the record's other metadata.
// Each returned id is the chosen one, or nil to clear the link when the field is
// blank. A non-blank id that doesn't belong to the part yields an error (surfaced as a
// 400). Unlike the build's component-lot check, a lot need not be active here — a record
// may legitimately reference a since-retired lot. inv is caller-supplied (#432) so a
// caller already holding a transaction can pass a tx-backed service instead of reading
// through the pool mid-transaction.
func (h *Handler) recordLinkageArgs(r *http.Request, inv *inventory.Service, partID int) (lotArg, buildArg *int, err error) {
	ctx := r.Context()
	belongs := func(owns func(context.Context, int, int) (bool, error), v string) (*int, error) {
		id, convErr := strconv.Atoi(v)
		if convErr != nil || id <= 0 {
			return nil, fmt.Errorf("invalid selection")
		}
		ok, e := owns(ctx, id, partID)
		if e != nil {
			return nil, e
		}
		if !ok {
			return nil, fmt.Errorf("selection does not belong to this record's part")
		}
		return &id, nil
	}
	if v := fv(r, "lot_id"); v != "" {
		if lotArg, err = belongs(inv.PartHasLot, v); err != nil {
			return nil, nil, err
		}
	}
	if v := fv(r, "build_id"); v != "" {
		if buildArg, err = belongs(inv.PartHasBuild, v); err != nil {
			return nil, nil, err
		}
	}
	return lotArg, buildArg, nil
}

// EditRecord — GET /records/{id}/edit
func (h *Handler) EditRecord(w http.ResponseWriter, r *http.Request) {
	recordID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	rec, err := h.records().GetRecord(r.Context(), recordID)
	if err == sql.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	record := testRecord(rec)
	if record.IsLocked {
		http.Redirect(w, r, fmt.Sprintf("/records/%d", recordID), http.StatusSeeOther)
		return
	}

	hdr, err := h.records().GetFormHeader(r.Context(), record.FormID)
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	form := testForm(hdr)

	// Build the frozen rows from the materialized snapshot (live def is only a legacy fallback).
	// Edit always works against the frozen spec; "Update to latest" is the only re-pull path (#487).
	// includeHidden=true: render conditionally-hidden steps (display:none) so JS can toggle them live (#257).
	resultRows, res, err := h.loadFrozenRows(r.Context(), &record, &form, true)
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	namedQueryDescs := map[string]string{}
	if nqs, err := h.listNamedQueries(r.Context()); err == nil {
		for _, nq := range nqs {
			namedQueryDescs[nq.Name] = nq.Description
		}
	}

	// The page re-resolves live through /api/steps/resolve (#469): it posts this context back with the
	// values being typed, so a keystroke needs no database read.
	pageCtx := stepPageCtx{Stored: map[int]stepEvalJSON{},
		Record: stepRecordJSON{Type: record.RecordType, PN: record.SerialNumberPN, SN: record.SerialNumber,
			PNDesc: record.SerialNumberDesc, Date: record.RecordDate},
		Form: stepFormJSON{ID: form.ID, PNID: form.PartNumberID, PN: form.PartNumber}}
	for _, s := range res.steps {
		pageCtx.Steps = append(pageCtx.Steps, stepDef(s))
	}
	for id, e := range res.c.stored {
		if e != (stepEvals{}) {
			pageCtx.Stored[id] = stepEvalJSON{Min: e.Min, Nom: e.Nom, Max: e.Max}
		}
	}
	for i := range resultRows {
		row := &resultRows[i]
		pageCtx.Show = append(pageCtx.Show, row.Step.ID)
		if row.Level > 0 {
			continue
		}
		row.HasDefault = row.Step.DefaultResult != ""
		if strings.HasPrefix(strings.TrimSpace(row.Step.SpecNom), "query:") {
			name, _ := parseQuerySpec(row.Step.SpecNom)
			row.QueryDescription = namedQueryDescs[strings.TrimSpace(name)]
		}
	}
	resolveRows(resultRows, res)

	trace, err := h.loadRecordTrace(r.Context(), &record, true)
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	h.renderRecords(w, r, "record_edit.html", map[string]any{
		"Form":                form,
		"Record":              record,
		"Rows":                resultRows,
		"Trace":               trace,
		"StepCtx":             pageCtx,
		"CSRFToken":           h.csrfToken(w, r),
		"ActiveTab":           "records",
		"TestMode":            h.cfg().TestMode,
		"ImageRootConfigured": h.cfg().ImageRoot != "",
	})
}
