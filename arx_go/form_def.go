package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"arx/internal/records"
)

// FormDef — GET /forms/{id}/def
// Shows all test step definitions for a form without any result data.
// Used as a reference when creating a new test record.
func (h *Handler) FormDef(w http.ResponseWriter, r *http.Request) {
	formID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	form, err := h.records().GetFormHeader(r.Context(), formID)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	stepsMap, err := h.loadSteps(r.Context(), h.records(), formID)
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	// No record context: record tokens and {id} tokens in hide formulas stay unresolved (so an "="
	// comparison never matches → step shown); {id} elsewhere falls back to that step's nominal.
	// Named queries aren't run here, so a query-derived value keeps its query: text.
	res := records.NewStepResolver(stepsMap, records.StepCtx{Form: &form})
	ids := form.OrderedTestIDs()
	var steps []*records.TestStep
	var resolved []*records.ResolvedStep
	hasArchived := false
	for _, tid := range ids {
		step, ok := stepsMap[tid]
		if !ok {
			continue
		}
		rs := res.Step(tid)
		if rs.Hidden {
			continue
		}
		// Archived steps are still rendered here but hidden by default; the "Show archived"
		// toggle reveals them. Skipping them entirely would hide them from the definition view.
		if step.Archived {
			hasArchived = true
		}
		steps = append(steps, step)
		resolved = append(resolved, rs)
	}
	// Write back only after every step resolved: the resolver reads stepsMap lazily.
	for i, step := range steps {
		step.Parameter = resolved[i].Parameter
		if step.Type == 0 {
			step.SpecMin, step.SpecMax = resolved[i].SpecMin, resolved[i].SpecMax
		}
	}

	// Load history timestamps and lock/unlock events for the timeline and the audit log (#487) in one
	// round trip. changed_at/event_date are timestamptz assigned by the database (#192), so the calendar-day
	// bucketing happens in Go in the viewing user's timezone (#847) — SQL-side
	// AT TIME ZONE would need Windows zone names, not the IANA names we store.
	var histPoints []records.HistoryPoint
	var events []records.RecordEvent
	if rows, err := h.records().ListFormTimeline(r.Context(), formID); err == nil {
		histPoints = records.BuildTimeline(rows, h.userLocation(r), form.Revision)
		for _, row := range rows {
			if row.EventType != "" {
				events = append(events, records.RecordEvent{ID: row.EventID, EventType: row.EventType,
					Username: row.Username, EventDate: &row.At, Comments: row.Comments})
			}
		}
	}

	h.render(w, r, "records/form_def.html", map[string]any{
		"Form":        form,
		"Steps":       steps,
		"HasArchived": hasArchived,
		"HistPoints":  histPoints,
		"Events":      events,
		"ActiveTab":   "records",
	})
}

// FormDefHistory — GET /api/forms/{id}/def/history?at=<YYYY-MM-DD> | ?at=<RFC3339>&since=<RFC3339|"">
// Returns the form definition state as JSON. A day returns the state at the end of that day, changed =
// history within the day (#478): the day's last save wins. An instant (a release marker, #481) returns
// the state at that instant, changed = history in [since, at); empty since = from the start. Each step also
// carries its archived flag at that time and whether it existed yet (#484).
func (h *Handler) FormDefHistory(w http.ResponseWriter, r *http.Request) {
	formID, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	atStr := r.URL.Query().Get("at")
	var start, end time.Time
	if at, err := time.Parse(time.RFC3339Nano, atStr); err == nil {
		end = at
		if s := r.URL.Query().Get("since"); s != "" {
			if start, err = time.Parse(time.RFC3339Nano, s); err != nil {
				http.Error(w, "bad since param", http.StatusBadRequest)
				return
			}
		}
	} else {
		// A day `at` is a calendar day in the viewing user's timezone (#847); changed_at is a
		// timestamptz assigned by the database (#192), so resolve the day to a half-open UTC range in Go rather
		// than CAST(changed_at AS DATE), which would take the UTC day.
		dayStart, err := time.ParseInLocation("2006-01-02", atStr, h.userLocation(r))
		if err != nil {
			http.Error(w, "bad at param", http.StatusBadRequest)
			return
		}
		start, end = dayStart, dayStart.AddDate(0, 0, 1)
	}

	type stepState struct {
		ID            int    `json:"id"`
		Type          int    `json:"type"`
		Parameter     string `json:"parameter"`
		SpecNom       string `json:"spec_nom"`
		SpecMin       string `json:"spec_min"`
		SpecMax       string `json:"spec_max"`
		SpecUnits     string `json:"spec_units"`
		PFType        string `json:"pf_type"`
		DefaultResult string `json:"default_result"`
		HideFormula   string `json:"hide_formula"`
		Changed       bool   `json:"changed"`
		Archived      bool   `json:"archived"`
		Existed       bool   `json:"existed"`
	}

	rows, err := h.records().ListFormStepsAt(r.Context(), formID, start.UTC(), end.UTC())
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	var steps []stepState
	for _, s := range rows {
		steps = append(steps, stepState{ID: s.ID, Type: s.Type, Parameter: s.Parameter, SpecNom: s.SpecNom,
			SpecMin: s.SpecMin, SpecMax: s.SpecMax, SpecUnits: s.SpecUnits, PFType: s.PfType,
			DefaultResult: s.DefaultResult, HideFormula: s.HideFormula, Changed: s.Changed,
			Archived: s.Archived, Existed: s.Existed})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"steps": steps})
}

// EditFormDef — GET /forms/{id}/def/edit
func (h *Handler) EditFormDef(w http.ResponseWriter, r *http.Request) {
	formID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	form, err := h.records().GetFormHeader(r.Context(), formID)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	// Load raw step values — no substituteRefs, we want to edit the actual stored values.
	stepsMap, err := h.loadSteps(r.Context(), h.records(), formID)
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	ids := form.OrderedTestIDs()
	var steps []*records.TestStep
	hasArchived := false
	for _, tid := range ids {
		if s, ok := stepsMap[tid]; ok {
			if s.Archived {
				hasArchived = true
			}
			steps = append(steps, s)
		}
	}

	namedQueries, err := h.records().ListActiveNamedQueries(r.Context())
	if err != nil {
		log.Printf("warning: could not load named queries for def editor: %v", err)
	}

	h.render(w, r, "records/form_def_edit.html", map[string]any{
		"Form":         form,
		"Steps":        steps,
		"HasArchived":  hasArchived,
		"NamedQueries": namedQueries,
		"ActiveTab":    "records",
	})
}

// sortedRowIdxs returns m's keys in ascending numeric order (the editor's new-row index),
// so new steps are inserted in the order they were added. Non-numeric keys, which the
// editor never sends, follow in string order.
func sortedRowIdxs[V any](m map[string]V) []string {
	keys := slices.Collect(maps.Keys(m))
	slices.SortFunc(keys, func(a, b string) int {
		ai, aErr := strconv.Atoi(a)
		bi, bErr := strconv.Atoi(b)
		switch {
		case aErr == nil && bErr == nil:
			return cmp.Compare(ai, bi)
		case aErr == nil:
			return -1
		case bErr == nil:
			return 1
		}
		return strings.Compare(a, b)
	})
	return keys
}

// SaveFormDef — POST /forms/{id}/def/edit
func (h *Handler) SaveFormDef(w http.ResponseWriter, r *http.Request) {
	formID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}

	// Open a transaction so the transaction-local arx.username GUC is seen by the
	// trg_form_row_history trigger on every UPDATE in this batch.
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		ctx, svc := r.Context(), records.New(tx)
		if u := h.currentUser(r); u != nil {
			svc.SetAuditUser(ctx, u.Username) // best-effort, as before: a failure only leaves history unattributed
		}
		if err := saveChangedSteps(ctx, svc, r, formID); err != nil {
			return err
		}
		newIDs, err := insertNewSteps(ctx, svc, r.Form, formID)
		if err != nil {
			return err
		}
		if err := saveStepOrder(ctx, svc, formID, strings.TrimSpace(r.FormValue("step_order")), newIDs); err != nil {
			return err
		}
		return saveFormSettings(ctx, svc, r, formID)
	}); err != nil {
		fail(w, r, err, "could not save steps")
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/forms/%d/def", formID), http.StatusSeeOther)
}

// saveChangedSteps updates each existing step whose submitted fields differ from the original_* values the
// page loaded with, in step-id order. This handles concurrency: if person B changed a field A didn't touch,
// A's submitted value equals A's original, so the step is skipped and B's change is kept. No SELECT needed.
func saveChangedSteps(ctx context.Context, svc *records.Service, r *http.Request, formID int) error {
	stepIDs := map[int]bool{}
	for key := range r.Form {
		if after, ok := strings.CutPrefix(key, "original_parameter_"); ok {
			if id, err := strconv.Atoi(after); err == nil {
				stepIDs[id] = true
			}
		}
	}
	var changed []records.StepUpdate
	for _, id := range slices.Sorted(maps.Keys(stepIDs)) {
		d := stepDefFrom(func(f string) string {
			v := r.FormValue(fmt.Sprintf("%s_%d", f, id))
			if f == "hide" {
				v = strings.TrimSpace(v) // only the hide formula is trimmed on an existing step
			}
			return v
		})
		if d == stepDefFrom(func(f string) string { return r.FormValue(fmt.Sprintf("original_%s_%d", f, id)) }) {
			continue
		}
		changed = append(changed, records.StepUpdate{ID: id, StepDef: d})
	}
	if err := svc.UpdateSteps(ctx, formID, changed); err != nil {
		return serverErr("could not save step", err)
	}
	return nil
}

// stepDefFrom builds a step from its editor fields by name; get does any trimming. A non-numeric type is 0.
func stepDefFrom(get func(field string) string) records.StepDef {
	stepType := 0
	if t, err := strconv.Atoi(get("type")); err == nil {
		stepType = t
	}
	return records.StepDef{
		Type: stepType, Parameter: get("parameter"), Specification: get("specification"),
		SpecNom: get("spec_nom"), SpecMin: get("spec_min"), SpecMax: get("spec_max"),
		SpecUnits: get("spec_units"), PFType: get("pf_type"), DefaultResult: get("default_result"),
		HideFormula: get("hide"), Category: get("category"), SheetName: get("sheet_name"),
		InstrumentTypes: get("instrument_types"), Format: get("format"), Comment: get("comment"),
	}
}

// parseNewRows groups the editor's new_row[IDX][field] inputs by IDX, values trimmed.
func parseNewRows(form url.Values) map[string]map[string]string {
	rows := map[string]map[string]string{}
	for key, vals := range form {
		rest, ok := strings.CutPrefix(key, "new_row[")
		if !ok {
			continue
		}
		idx, after, ok := strings.Cut(rest, "][")
		if !ok {
			continue
		}
		val := ""
		if len(vals) > 0 {
			val = strings.TrimSpace(vals[0])
		}
		if rows[idx] == nil {
			rows[idx] = map[string]string{}
		}
		rows[idx][strings.TrimSuffix(after, "]")] = val
	}
	return rows
}

// insertNewSteps inserts each non-blank new row in row-index order and returns row index → new step id.
// Blank data rows are skipped; headings are kept even with no parameter.
func insertNewSteps(ctx context.Context, svc *records.Service, form url.Values, formID int) (map[string]int, error) {
	rows := parseNewRows(form)
	var kept []string
	var steps []records.StepDef
	for _, idx := range sortedRowIdxs(rows) {
		row := rows[idx]
		d := stepDefFrom(func(f string) string { return row[f] })
		if d.Type == 0 && d.Parameter == "" {
			continue
		}
		kept, steps = append(kept, idx), append(steps, d)
	}
	ids, err := svc.InsertSteps(ctx, formID, steps)
	if err != nil {
		return nil, serverErr("could not insert new step", err)
	}
	newIDs := map[string]int{}
	for i, id := range ids {
		newIDs[kept[i]] = id
	}
	return newIDs, nil
}

// saveStepOrder saves the editor's step order, with new_IDX tokens resolved, when one was posted or rows were
// added and it differs from the stored order. With no order posted, new rows append to the stored order.
// Same tx: new steps and the order that shows them commit together.
func saveStepOrder(ctx context.Context, svc *records.Service, formID int, order string, newIDs map[string]int) error {
	if order == "" && len(newIDs) == 0 {
		return nil
	}
	current, err := svc.GetFormHeader(ctx, formID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) { // a missing form reads as an empty order
		return serverErr("could not read step order", err)
	}
	if order == "" {
		order = current.TestOrder // no order posted: new rows append to the stored one
	}
	order = resolveStepOrder(order, newIDs)
	if order == normalizeOrder(current.TestOrder) {
		return nil
	}
	if err := svc.SetFormTestOrder(ctx, formID, order); err != nil {
		return serverErr("could not save step order", err)
	}
	return nil
}

// resolveStepOrder replaces each new_IDX token in order with the id that row was inserted as (dropping rows
// that were skipped), appends inserted ids order lacks in row-index order, and returns the normalized order.
func resolveStepOrder(order string, newIDs map[string]int) string {
	if order != "" {
		parts := strings.Split(order, ",")
		kept := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if idx, ok := strings.CutPrefix(p, "new_"); ok {
				if id, ok := newIDs[idx]; ok {
					kept = append(kept, strconv.Itoa(id))
				}
			} else if p != "" {
				kept = append(kept, p)
			}
		}
		order = strings.Join(kept, ",")
	}
	inOrder := map[string]bool{}
	for p := range strings.SplitSeq(order, ",") {
		inOrder[strings.TrimSpace(p)] = true
	}
	for _, idx := range sortedRowIdxs(newIDs) {
		if id := strconv.Itoa(newIDs[idx]); !inOrder[id] {
			if order != "" {
				order += ","
			}
			order += id
		}
	}
	return normalizeOrder(order)
}

// normalizeOrder trims each id in a comma-separated step order and drops empty entries.
func normalizeOrder(s string) string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, ",")
}

// saveFormSettings saves the form-level types, serial format (#450) and recurrence (#447), each only when it
// differs from the original_* value the page loaded with.
func saveFormSettings(ctx context.Context, svc *records.Service, r *http.Request, formID int) error {
	// Update form-level record_types and instrument_types if changed.
	newRecordTypes := strings.TrimSpace(r.FormValue("record_types"))
	newInstrTypes := strings.TrimSpace(r.FormValue("instrument_types"))
	if newRecordTypes != r.FormValue("original_record_types") ||
		newInstrTypes != r.FormValue("original_instrument_types") {
		if err := svc.SetFormTypes(ctx, formID, newRecordTypes, newInstrTypes); err != nil {
			return serverErr("could not save record types", err)
		}
	}

	// Update the form's serial-number format if posted and changed (#450).
	if r.Form.Has("serial_prefix") || r.Form.Has("serial_pad") {
		newSerialPrefix := strings.TrimSpace(r.FormValue("serial_prefix"))
		newSerialPad, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("serial_pad")))
		newSerialPad = min(max(newSerialPad, 0), 20)
		if len(newSerialPrefix) > 50 {
			return badRequest("serial prefix must be 50 characters or fewer")
		}
		if newSerialPrefix != r.FormValue("original_serial_prefix") ||
			strconv.Itoa(newSerialPad) != r.FormValue("original_serial_pad") {
			if err := svc.SetFormSerialFormat(ctx, formID, newSerialPrefix, newSerialPad); err != nil {
				return serverErr("could not save serial format", err)
			}
		}
	}

	// Update the form's default recurrence interval if changed (#447); blank = not recurring.
	newRecurrenceStr := strings.TrimSpace(r.FormValue("recurrence_days"))
	var newRecurrence *int
	if newRecurrenceStr != "" {
		n, convErr := strconv.Atoi(newRecurrenceStr)
		if convErr != nil || n < 1 {
			return badRequest("recurrence must be a whole number of days, 1 or more")
		}
		newRecurrence = &n
	}
	if newRecurrenceStr != r.FormValue("original_recurrence_days") {
		if err := svc.SetFormRecurrence(ctx, formID, newRecurrence); err != nil {
			return serverErr("could not save recurrence", err)
		}
	}
	return nil
}

// loadSteps loads all form_row rows for a form keyed by id, with every field used for
// rendering and token resolution. Used as the live-definition fallback for un-materialized rows.
// svc is h.records(), or a Service over the caller's tx when the read belongs to a write.
func (h *Handler) loadSteps(ctx context.Context, svc *records.Service, formID int) (map[int]*records.TestStep, error) {
	rows, err := svc.ListFormSteps(ctx, formID)
	if err != nil {
		return nil, err
	}
	steps := map[int]*records.TestStep{}
	for _, r := range rows {
		s := records.TestStep{
			ID: r.ID, FormID: r.FormID, Parameter: r.Parameter, Specification: r.Specification,
			DefaultResult: r.DefaultResult, HideFormula: r.HideFormula, Type: r.Type, Archived: r.Archived,
			SpecMin: r.SpecMin, SpecMax: r.SpecMax, PFType: r.PfType, Category: r.Category,
			SheetName: r.SheetName, SpecUnits: r.SpecUnits, SpecNom: r.SpecNom,
			InstrumentTypes: r.InstrumentTypes, Format: r.Format, StepComment: r.Comment,
			StepCreatedAt: r.CreatedAt, StepUpdatedAt: r.UpdatedAt,
		}
		steps[s.ID] = &s
	}
	return steps, nil
}

// ArchiveStep — POST /forms/{id}/tests/{testID}/archive
// Toggles form_row.archived for a single step. Form field "archived"=1 archives,
// anything else unarchives. No hard delete. Wrapped in a transaction so SetAuditUser
// attributes the history-trigger row to the current user (same pattern as SaveFormDef).
func (h *Handler) ArchiveStep(w http.ResponseWriter, r *http.Request) {
	formID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	testID, ok := h.pathID(w, r, "testID")
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}
	archived := r.FormValue("archived") == "1"

	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := records.New(tx)

		if u := h.currentUser(r); u != nil {
			svc.SetAuditUser(r.Context(), u.Username) // best-effort, as in SaveFormDef
		}

		if err := svc.SetStepArchived(r.Context(), formID, testID, archived); err != nil {
			return serverErr("archive error", err)
		}

		return nil
	}); err != nil {
		fail(w, r, err, "archive error")
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/forms/%d/def/edit", formID), http.StatusSeeOther)
}
