package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"arx/internal/inventory"
	"arx/internal/parts"
	"arx/internal/records"
)

// recordDueStatus is the badge status of a record's own next-due date (#447): "" unless it is a
// locked unit record still current for its form and unit (a newer locked record supersedes it);
// records without a unit aren't tracked, matching the dashboard and unit page.
func recordDueStatus(rec records.Record) string {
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

// RecordsList — GET /forms/{id}/records
func (h *Handler) RecordsList(w http.ResponseWriter, r *http.Request) {
	formID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	// Load the form header.
	form, err := h.records().GetFormHeader(r.Context(), formID)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	lockedCount, _ := strconv.Atoi(r.URL.Query().Get("locked"))

	// Distinct Type (record_type) values for this form, to populate the filter datalist.
	typeOptions, terr := h.records().ListRecordTypes(r.Context(), records.ScopeForm, formID)
	if terr != nil {
		log.Printf("RecordsList: type filter error: %v", terr)
	}

	h.render(w, r, "records/records_index.html", map[string]any{
		"Form":        form,
		"TypeOptions": typeOptions,
		"LockedCount": lockedCount,
		"ActiveTab":   "records",
	})
}

// recordRow is one row of the form records table (RecordsRows); scopedRecordRow adds the form.
type recordRow struct {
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

// recordRowFrom is a listed record's records-table row.
func recordRowFrom(l records.Listed) recordRow {
	rec := recordRow{ID: l.ID, PartNumberID: l.PartID, SN: l.SerialNumber, SNPN: l.SubjectPartNumber,
		SNDesc: l.SubjectPnDescription, Type: l.RecordType, Status: recordStatus(l.IsLocked, l.IsApproved),
		FormRev: l.FormRevLabel()}
	if l.RecordDate != nil {
		rec.Date = l.RecordDate.Format("2006-01-02 15:04")
	}
	return rec
}

// RecordsRows — GET /api/forms/{id}/records/rows
// JSON rows for the shared client-side table (mirrors PartsRows/PORows/etc. in parts.go/pos.go).
// Filtering/sorting/pagination are done client-side; this returns every active record
// for the form in the same default order RecordsList used to apply server-side.
func (h *Handler) RecordsRows(w http.ResponseWriter, r *http.Request) {
	formID, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	start := time.Now()

	listed, err := h.records().ListFormRecords(r.Context(), formID)
	if err != nil {
		serverError(w, "database error", err)
		return
	}

	out := make([]recordRow, 0)
	for _, l := range listed {
		out = append(out, recordRowFrom(l))
	}
	log.Printf("[rows] records form=%d: %d rows in %v", formID, len(out), time.Since(start))
	writeJSON(w, out)
}

// scopedRecordRow is one row for the Part/Lot/Unit-scoped records tables
// (PartRecordsRows/LotRecordsRows/UnitRecordsRows, #875) — like RecordsRows'
// row but spans multiple forms, so it carries the Form (test template) too.
type scopedRecordRow struct {
	recordRow
	FormID    int    `json:"formId"`
	FormLabel string `json:"formLabel"` // "<form part number> — <form description>"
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
		rec := scopedRecordRow{recordRow: recordRowFrom(l), FormID: l.FormID}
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
func (h *Handler) loadRecordResults(ctx context.Context, svc *records.Service, recordID int) (map[int]*records.TestResult, error) {
	rows, err := svc.ListResults(ctx, recordID)
	if err != nil {
		return nil, err
	}
	return testResults(rows), nil
}

// testResults keys a record's result rows by form_row_id.
func testResults(rows []records.TestResult) map[int]*records.TestResult {
	results := map[int]*records.TestResult{}
	for _, r := range rows {
		results[r.FormRowID] = &r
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
func (h *Handler) loadFrozenRows(ctx context.Context, record *records.Record, form *records.TestForm, includeHidden bool) ([]records.ResultRow, *records.StepResolver, error) {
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
func frozenRows(results map[int]*records.TestResult, liveSteps map[int]*records.TestStep, record *records.Record, form *records.TestForm, includeHidden bool) ([]records.ResultRow, *records.StepResolver) {
	res := records.NewStepResolver(records.RecordStepSet(results, liveSteps), records.RecordStepCtx(results, record, form))

	ids := record.OrderedTestIDs()
	if len(ids) == 0 {
		ids = form.OrderedTestIDs()
	}

	var rows []records.ResultRow
	for _, tid := range ids {
		if r, ok := results[tid]; ok {
			// Frozen snapshot row — visibility from the frozen hide formula against own results.
			hidden := res.Step(tid).Hidden
			if hidden && !includeHidden {
				continue
			}
			rows = append(rows, records.ResultRow{Step: records.StepFromResult(tid, r), Result: r, Level: r.Type, Hidden: hidden})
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
		hidden := res.Step(tid).Hidden
		if hidden && !includeHidden {
			continue
		}
		if !stepAppliesToRecord(step.InstrumentTypes, record.InstrumentType) {
			continue
		}
		cp := *step // the row's own copy: resolveRows overwrites it, and the resolver reads liveSteps
		rows = append(rows, records.ResultRow{Step: &cp, Result: nil, Level: step.Type, Hidden: hidden})
	}
	return rows, res
}

// resolveRows writes each row's resolved definition onto it (headings included).
func resolveRows(rows []records.ResultRow, res *records.StepResolver) {
	for i := range rows {
		if rows[i].Step != nil {
			records.ApplyResolved(&rows[i], res.Step(rows[i].Step.ID))
		}
	}
}

// resolveReadOnlyRows resolves rows for the read-only view and print, which show only what was recorded:
// the frozen default is dropped and an unfilled row is presented as untouched.
func resolveReadOnlyRows(rows []records.ResultRow, res *records.StepResolver) {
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
	recordID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	record, err := h.records().GetRecord(r.Context(), recordID)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	// Independent reads (#426); record is read-only until parallel returns. Prev/next IDs are
	// 0 when the record isn't an active record of the form, same ordering as the records list.
	var (
		form           records.TestForm
		results        map[int]*records.TestResult
		liveSteps      map[int]*records.TestStep
		prevID, nextID int
		eventRows      []records.Event
		snapshots      map[int][]records.SnapshotDiffRow
		trace          *RecordTrace
	)
	err = parallel(r.Context(),
		func(ctx context.Context) (err error) {
			form, err = h.records().GetFormHeader(ctx, record.FormID)
			return
		},
		func(ctx context.Context) (err error) {
			results, err = h.loadRecordResults(ctx, h.records(), record.ID)
			return
		},
		func(ctx context.Context) (err error) {
			liveSteps, err = h.loadSteps(ctx, h.records(), record.FormID)
			return
		},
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

	// Build the frozen rows from the materialized snapshot (live def is only a legacy fallback).
	resultRows, res := frozenRows(results, liveSteps, &record, &form, false)
	resolveReadOnlyRows(resultRows, res)

	imageRows, fileRows := splitAttachRows(resultRows)

	var events []records.RecordEvent
	for _, e := range eventRows {
		events = append(events, records.RecordEvent{ID: e.ID, TestRecordID: e.FormRecordID, EventType: e.EventType,
			Username: e.Username, EventDate: &e.EventDate, Comments: e.Comments})
	}

	canApproveRecords := false
	if u := h.currentUser(r); u != nil {
		canApproveRecords = u.CanApproveRecords
	}

	h.render(w, r, "records/records_show.html", map[string]any{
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
		"ActiveTab":         "records",
		"DebugMode":         h.cfg().DebugMode,
	})
}

// RecordPrint — GET /records/{id}/print
func (h *Handler) RecordPrint(w http.ResponseWriter, r *http.Request) {
	recordID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	record, err := h.records().GetRecord(r.Context(), recordID)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	form, err := h.records().GetFormHeader(r.Context(), record.FormID)
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	// Build the frozen rows from the materialized snapshot (live def is only a legacy fallback).
	resultRows, res, err := h.loadFrozenRows(r.Context(), &record, &form, false)
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	resolveReadOnlyRows(resultRows, res)

	imageRows, fileRows := splitAttachRows(resultRows)

	h.renderPrint(w, "records/record_print.html", map[string]any{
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
func resultDef(s *records.TestStep) records.ResultDef {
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
	TracksSerials bool                    // the record's part is serial/lot_serial → tested records mint a unit (#745)
	Buildable     bool                    // the record's part has a BOM → offer "Build this unit"
	LinkedLot     *inventory.LotRow       // currently linked lot, nil if none
	LinkedBuild   *inventory.BuildOption  // currently linked build, nil if none
	SelectedLot   int                     // record.LotID (0 = none) — for the picker's selected option
	SelectedBuild int                     // record.BuildID (0 = none)
	Lots          []inventory.LotOption   // active lots to pick (editable view only)
	Builds        []inventory.BuildOption // builds to pick (editable view only)
	Components    []buildComponent        // BOM lines for the inline build-at-test-time panel (#747; editable + Buildable)
}

// loadRecordTrace builds the traceability view for a record's tested part (#677).
// Returns nil (no error) when the record has no resolved part. When editable, it also
// loads the pickable lot/build options for the edit form.
func (h *Handler) loadRecordTrace(ctx context.Context, record *records.Record, editable bool) (*RecordTrace, error) {
	if record.PartID == 0 {
		return nil, nil
	}
	t := &RecordTrace{PartID: record.PartID}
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
	tracking, err := h.records().GetPartTracking(ctx, record.PartID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.IsLotTracked = parts.TracksLots(tracking.TrackingMode)
	t.TracksSerials = parts.TracksSerials(tracking.TrackingMode)
	t.Buildable = tracking.BomCount > 0

	if lotID != nil {
		if lr, found, err := h.inventory().GetLot(ctx, *lotID); err != nil {
			return nil, err
		} else if found {
			t.LinkedLot = &lr
		}
	}
	if buildID != nil {
		b, err := h.inventory().GetBuildOption(ctx, *buildID)
		if err != nil {
			return nil, err
		}
		t.LinkedBuild = b
	}

	if editable {
		if t.IsLotTracked {
			lots, err := h.inventory().ListActiveLots(ctx, record.PartID)
			if err != nil {
				return nil, err
			}
			// The currently-linked lot may since have been deactivated; keep it in the
			// options (it's the selected one) so saving the form doesn't silently clear
			// a still-valid link the user never touched.
			if t.SelectedLot != 0 && t.LinkedLot != nil && !containsLotOption(lots, t.SelectedLot) {
				lots = append(lots, inventory.LotOption{ID: t.LinkedLot.ID, Label: t.LinkedLot.LotNumber + " (inactive)"})
			}
			t.Lots = lots
		}
		builds, err := h.inventory().ListBuildOptions(ctx, record.PartID)
		if err != nil {
			return nil, err
		}
		t.Builds = builds
		// #747: BOM components for the inline "build this unit" panel — only when the
		// part is actually buildable (has a BOM).
		if t.Buildable {
			comps, err := h.loadBuildComponents(ctx, record.PartID)
			if err != nil {
				return nil, err
			}
			t.Components = comps
		}
	}
	return t, nil
}

// containsLotOption reports whether lots already includes the lot with id lotID.
func containsLotOption(lots []inventory.LotOption, lotID int) bool {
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
			return nil, errors.New("invalid selection")
		}
		ok, e := owns(ctx, id, partID)
		if e != nil {
			return nil, e
		}
		if !ok {
			return nil, errors.New("selection does not belong to this record's part")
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
	recordID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	record, err := h.records().GetRecord(r.Context(), recordID)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	if record.IsLocked {
		http.Redirect(w, r, fmt.Sprintf("/records/%d", recordID), http.StatusSeeOther)
		return
	}

	// Independent reads (#647); record is read-only until parallel returns.
	var (
		form      records.TestForm
		results   map[int]*records.TestResult
		liveSteps map[int]*records.TestStep
		trace     *RecordTrace
	)
	namedQueryDescs := map[string]string{}
	err = parallel(r.Context(),
		func(ctx context.Context) (err error) {
			form, err = h.records().GetFormHeader(ctx, record.FormID)
			return
		},
		func(ctx context.Context) (err error) {
			results, err = h.loadRecordResults(ctx, h.records(), record.ID)
			return
		},
		func(ctx context.Context) (err error) {
			liveSteps, err = h.loadSteps(ctx, h.records(), record.FormID)
			return
		},
		func(ctx context.Context) error {
			if nqs, err := h.records().ListActiveNamedQueries(ctx); err == nil {
				for _, nq := range nqs {
					namedQueryDescs[nq.Name] = nq.Description
				}
			}
			return nil
		},
		func(ctx context.Context) (err error) { trace, err = h.loadRecordTrace(ctx, &record, true); return },
	)
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	// Build the frozen rows from the materialized snapshot (live def is only a legacy fallback).
	// Edit always works against the frozen spec; "Update to latest" is the only re-pull path (#487).
	// includeHidden=true: render conditionally-hidden steps (display:none) so JS can toggle them live (#257).
	resultRows, res := frozenRows(results, liveSteps, &record, &form, true)

	// The page re-resolves live through /api/steps/resolve (#469): it posts this context back with the
	// values being typed, so a keystroke needs no database read.
	pageCtx := stepPageCtx{Stored: map[int]records.StepEvals{},
		Record: stepRecordJSON{Type: record.RecordType, PN: record.SubjectPartNumber, SN: record.SerialNumber,
			PNDesc: record.SubjectPnDescription, Date: record.RecordDate},
		Form: stepFormJSON{ID: form.ID, PNID: form.PartNumberID, PN: form.PartNumber}}
	for _, s := range res.Steps() {
		pageCtx.Steps = append(pageCtx.Steps, stepDef(s))
	}
	for id, e := range res.Stored() {
		if e != (records.StepEvals{}) {
			pageCtx.Stored[id] = e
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

	h.render(w, r, "records/record_edit.html", map[string]any{
		"Form":                form,
		"Record":              record,
		"Rows":                resultRows,
		"Trace":               trace,
		"StepCtx":             pageCtx,
		"ActiveTab":           "records",
		"ImageRootConfigured": h.cfg().ImageRoot != "",
	})
}
