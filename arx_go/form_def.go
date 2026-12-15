package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"arx/arx_go/models"
	"arx/internal/records"
)

// FormDef — GET /forms/{id}/def
// Shows all test step definitions for a form without any result data.
// Used as a reference when creating a new test record.
func (h *Handler) FormDef(w http.ResponseWriter, r *http.Request) {
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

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

	stepsMap, err := h.loadSteps(r.Context(), h.records(), formID)
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	// No record context: record tokens and {id} tokens in hide formulas stay unresolved (so an "="
	// comparison never matches → step shown); {id} elsewhere falls back to that step's nominal.
	// Named queries aren't run here, so a query-derived value keeps its query: text.
	res := newStepResolver(stepsMap, stepCtx{form: &form})
	ids := form.OrderedTestIDs()
	var steps []*models.TestStep
	var resolved []*resolvedStep
	hasArchived := false
	for _, tid := range ids {
		step, ok := stepsMap[tid]
		if !ok {
			continue
		}
		rs := res.step(tid)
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
	var histPoints []historyPoint
	var events []models.RecordEvent
	if rows, err := h.records().ListFormTimeline(r.Context(), formID); err == nil {
		histPoints = buildTimeline(rows, h.userLocation(r), form.Revision)
		for _, row := range rows {
			if row.EventType != "" {
				events = append(events, models.RecordEvent{ID: row.EventID, EventType: row.EventType,
					Username: row.Username, EventDate: &row.At, Comments: row.Comments})
			}
		}
	}

	h.renderRecords(w, r, "form_def.html", map[string]any{
		"Form":        form,
		"Steps":       steps,
		"HasArchived": hasArchived,
		"HistPoints":  histPoints,
		"Events":      events,
		"CSRFToken":   h.csrfToken(w, r),
		"ActiveTab":   "records",
		"TestMode":    h.cfg().TestMode,
	})
}

// historyPoint is one timeline point (#478/#481): an edit day (At = local midnight) or a release
// (IsLock, At = the lock instant).
type historyPoint struct {
	At      time.Time
	IsLock  bool
	Query   string  // FormDefHistory query: at=<day>, or at=<lock instant>&since=<previous lock|"">
	Title   string  // tooltip, also the "Showing state after:" label
	PctLeft float64   // position along timeline bar (5–95%)
}

// buildTimeline turns ListFormTimeline rows (oldest first) into timeline points (#481). Edit rows are
// bucketed per calendar day in loc, counting distinct steps; a day that has a release gets no edit dot
// (its edits show through the release's changed highlight). Revisions count back from currentRev: a
// point's revision is currentRev minus the releases after it, so releases older than form_events still
// count. Non-release events (unlocks) are skipped: audit log only (#487). Positions come from timelinePositions.
func buildTimeline(rows []records.TimelineRow, loc *time.Location, currentRev int) []historyPoint {
	dayKey := func(t time.Time) string { return t.In(loc).Format("2006-01-02") }
	rev := currentRev // the revision in force at each point: start before every release, +1 per release
	lockDays := map[string]bool{}
	for _, row := range rows {
		if row.IsLock {
			lockDays[dayKey(row.At)] = true
			rev--
		}
	}
	var points []historyPoint
	prevLock := "" // the previous release's `at`, "" before the first
	curDay, steps := "", map[int]bool(nil) // rows arrive oldest first, so a day's edits are contiguous: its point is the last one
	for _, row := range rows {
		if row.EventType != "" && !row.IsLock {
			continue
		}
		if row.IsLock {
			rev++
			at := row.At.UTC().Format(time.RFC3339Nano)
			points = append(points, historyPoint{At: row.At, IsLock: true,
				Query: url.Values{"at": {at}, "since": {prevLock}}.Encode(),
				Title: fmt.Sprintf("Released Rev %d — %s — %s", rev, row.Username, row.At.In(loc).Format("2006-01-02 15:04"))})
			prevLock = at
			continue
		}
		key := dayKey(row.At)
		if lockDays[key] {
			continue
		}
		if key != curDay {
			l := row.At.In(loc)
			curDay, steps = key, map[int]bool{}
			points = append(points, historyPoint{At: time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc), Query: "at=" + key})
		}
		steps[row.FormRowID] = true
		plural, revLabel := "", "Draft"
		if len(steps) > 1 {
			plural = "s"
		}
		if rev > 0 {
			revLabel = fmt.Sprintf("Rev %d → draft of Rev %d", rev, rev+1)
		}
		points[len(points)-1].Title = fmt.Sprintf("%s — %d change%s — %s", key, len(steps), plural, revLabel)
	}
	times := make([]time.Time, len(points))
	for i, p := range points {
		times[i] = p.At
	}
	for i, pct := range timelinePositions(times, time.Now()) {
		points[i].PctLeft = pct
	}
	return points
}

// timelinePositions places the history dots (oldest first) along the timeline bar as percentages: the
// first at 5%, the Now dot (fixed at 95% in the template) after the last (#480). Each gap, including
// last→now, gets a fixed base share of the bar (so a burst of edits doesn't overlap) plus a share of the
// rest in proportion to its length capped at 20 days (so long quiet stretches don't swallow the bar).
// Too many gaps for the base share falls back to even spacing.
func timelinePositions(times []time.Time, now time.Time) []float64 {
	const barPct, basePct, maxGapDays = 90.0, 2.0, 20.0
	if len(times) == 0 {
		return nil
	}
	gap := func(a, b time.Time) float64 { return min(b.Sub(a).Hours()/24, maxGapDays) }
	cum := make([]float64, len(times))
	for i := 1; i < len(times); i++ {
		cum[i] = cum[i-1] + gap(times[i-1], times[i])
	}
	total := cum[len(times)-1] + gap(times[len(times)-1], now)
	base := min(basePct, barPct/float64(len(times))) // len(times) gaps, counting last→now
	scale := 0.0
	if total > 0 {
		scale = (barPct - base*float64(len(times))) / total
	}
	pcts := make([]float64, len(times))
	for i := range times {
		pcts[i] = 5 + base*float64(i) + scale*cum[i]
	}
	return pcts
}

// FormDefHistory — GET /api/forms/{id}/def/history?at=<YYYY-MM-DD> | ?at=<RFC3339>&since=<RFC3339|"">
// Returns the form definition state as JSON. A day returns the state at the end of that day, changed =
// history within the day (#478): the day's last save wins. An instant (a release marker, #481) returns
// the state at that instant, changed = history in [since, at); empty since = from the start. Each step also
// carries its archived flag at that time and whether it existed yet (#484).
func (h *Handler) FormDefHistory(w http.ResponseWriter, r *http.Request) {
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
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
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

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

	// Load raw step values — no substituteRefs, we want to edit the actual stored values.
	stepsMap, err := h.loadSteps(r.Context(), h.records(), formID)
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	ids := form.OrderedTestIDs()
	var steps []*models.TestStep
	hasArchived := false
	for _, tid := range ids {
		if s, ok := stepsMap[tid]; ok {
			if s.Archived {
				hasArchived = true
			}
			steps = append(steps, s)
		}
	}

	namedQueries, err := h.listNamedQueries(r.Context())
	if err != nil {
		log.Printf("warning: could not load named queries for def editor: %v", err)
	}

	h.renderRecords(w, r, "form_def_edit.html", map[string]any{
		"Form":         form,
		"Steps":        steps,
		"HasArchived":  hasArchived,
		"NamedQueries": namedQueries,
		"CSRFToken":    h.csrfToken(w, r),
		"ActiveTab":    "records",
		"TestMode":     h.cfg().TestMode,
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
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}

	// Change detection uses data-original values submitted by the form.
	// This correctly handles concurrency: if person B changed a field A didn't touch,
	// A's submitted value == A's original → skip → B's change is preserved.
	// No SELECT needed — eliminates a DB round trip.
	sid := func(id int, field string) string {
		return r.FormValue(fmt.Sprintf("%s_%d", field, id))
	}
	orig := func(id int, field string) string {
		return r.FormValue(fmt.Sprintf("original_%s_%d", field, id))
	}

	// Collect step IDs from submitted original_ fields.
	stepIDs := map[int]bool{}
	for key := range r.Form {
		if after, ok := strings.CutPrefix(key, "original_parameter_"); ok {
			if id, err := strconv.Atoi(after); err == nil {
				stepIDs[id] = true
			}
		}
	}

	// Open a transaction so the transaction-local arx.username GUC is seen by the
	// trg_form_row_history trigger on every UPDATE in this batch.
	var abort func()
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := records.New(tx)

		if u := h.currentUser(r); u != nil {
			svc.SetAuditUser(r.Context(), u.Username) // best-effort, as before: a failure only leaves history unattributed
		}

		for id := range stepIDs {
			stepType := 0
			if t, err := strconv.Atoi(sid(id, "type")); err == nil {
				stepType = t
			}
			origType := 0
			if t, err := strconv.Atoi(orig(id, "type")); err == nil {
				origType = t
			}
			hideFormula := strings.TrimSpace(r.FormValue(fmt.Sprintf("hide_%d", id)))

			// Skip if nothing changed relative to what the user saw when the page loaded.
			if stepType == origType &&
				sid(id, "parameter") == orig(id, "parameter") &&
				sid(id, "specification") == orig(id, "specification") &&
				sid(id, "spec_nom") == orig(id, "spec_nom") &&
				sid(id, "spec_min") == orig(id, "spec_min") &&
				sid(id, "spec_max") == orig(id, "spec_max") &&
				sid(id, "spec_units") == orig(id, "spec_units") &&
				sid(id, "pf_type") == orig(id, "pf_type") &&
				sid(id, "default_result") == orig(id, "default_result") &&
				hideFormula == orig(id, "hide") &&
				sid(id, "category") == orig(id, "category") &&
				sid(id, "sheet_name") == orig(id, "sheet_name") &&
				sid(id, "instrument_types") == orig(id, "instrument_types") &&
				sid(id, "format") == orig(id, "format") &&
				sid(id, "comment") == orig(id, "comment") {
				continue
			}

			if err := svc.UpdateStep(r.Context(), formID, id, records.StepDef{
				Type: stepType, Parameter: sid(id, "parameter"), Specification: sid(id, "specification"),
				SpecNom: sid(id, "spec_nom"), SpecMin: sid(id, "spec_min"), SpecMax: sid(id, "spec_max"),
				SpecUnits: sid(id, "spec_units"), PFType: sid(id, "pf_type"), DefaultResult: sid(id, "default_result"),
				HideFormula: hideFormula, Category: sid(id, "category"), SheetName: sid(id, "sheet_name"),
				InstrumentTypes: sid(id, "instrument_types"), Format: sid(id, "format"), Comment: sid(id, "comment"),
			}); err != nil {
				abort = func() { serverError(w, "could not save step", err) }
				return errTxAbort
			}
		}

		// Parse and INSERT new rows submitted via new_row[IDX][field] inputs.
		type newRowData struct {
			Type            string
			Parameter       string
			Specification   string
			SpecNom         string
			SpecMin         string
			SpecMax         string
			SpecUnits       string
			PFType          string
			DefaultResult   string
			Hide            string
			Category        string
			SheetName       string
			InstrumentTypes string
			Format          string
			Comment         string
		}
		parsedNewRows := map[string]newRowData{}
		for key, vals := range r.Form {
			if !strings.HasPrefix(key, "new_row[") {
				continue
			}
			rest := key[len("new_row["):]
			before, after, ok := strings.Cut(rest, "][")
			if !ok {
				continue
			}
			idx := before
			field := strings.TrimSuffix(after, "]")
			val := ""
			if len(vals) > 0 {
				val = strings.TrimSpace(vals[0])
			}
			row := parsedNewRows[idx]
			switch field {
			case "type":
				row.Type = val
			case "parameter":
				row.Parameter = val
			case "specification":
				row.Specification = val
			case "spec_nom":
				row.SpecNom = val
			case "spec_min":
				row.SpecMin = val
			case "spec_max":
				row.SpecMax = val
			case "spec_units":
				row.SpecUnits = val
			case "pf_type":
				row.PFType = val
			case "default_result":
				row.DefaultResult = val
			case "hide":
				row.Hide = val
			case "category":
				row.Category = val
			case "sheet_name":
				row.SheetName = val
			case "instrument_types":
				row.InstrumentTypes = val
			case "format":
				row.Format = val
			case "comment":
				row.Comment = val
			}
			parsedNewRows[idx] = row
		}

		// INSERT each non-blank new row in client row order; build map of client idx → real DB id.
		newIDMap := map[string]int{}
		newIdxs := sortedRowIdxs(parsedNewRows)
		for _, idx := range newIdxs {
			row := parsedNewRows[idx]
			stepType := 0
			if t, err2 := strconv.Atoi(row.Type); err2 == nil {
				stepType = t
			}
			// Skip blank data rows (headings are kept even with no parameter).
			if stepType == 0 && row.Parameter == "" {
				continue
			}
			newID, err2 := svc.InsertStep(r.Context(), formID, records.StepDef{
				Type: stepType, Parameter: row.Parameter, Specification: row.Specification,
				SpecNom: row.SpecNom, SpecMin: row.SpecMin, SpecMax: row.SpecMax, SpecUnits: row.SpecUnits,
				PFType: row.PFType, DefaultResult: row.DefaultResult, HideFormula: row.Hide, Category: row.Category,
				SheetName: row.SheetName, InstrumentTypes: row.InstrumentTypes, Format: row.Format, Comment: row.Comment,
			})
			if err2 != nil {
				abort = func() { http.Error(w, "could not insert new step: "+err2.Error(), http.StatusInternalServerError) }
				return errTxAbort
			}
			newIDMap[idx] = newID
		}

		// Update Forms.test_order if the order changed or new rows were added (same tx: new steps
		// and the order that shows them commit together).
		normalizeOrder := func(s string) string {
			parts := strings.Split(s, ",")
			out := make([]string, 0, len(parts))
			for _, p := range parts {
				if p = strings.TrimSpace(p); p != "" {
					out = append(out, p)
				}
			}
			return strings.Join(out, ",")
		}

		stepOrder := strings.TrimSpace(r.FormValue("step_order"))
		if stepOrder != "" || len(newIDMap) > 0 {
			// Substitute new_X tokens with real IDs; drop tokens for skipped (blank) rows.
			if stepOrder != "" {
				parts := strings.Split(stepOrder, ",")
				kept := make([]string, 0, len(parts))
				for _, p := range parts {
					p = strings.TrimSpace(p)
					if after, ok := strings.CutPrefix(p, "new_"); ok {
						idx := after
						if realID, ok := newIDMap[idx]; ok {
							kept = append(kept, strconv.Itoa(realID))
						}
						// else: blank row was skipped — omit from order
					} else if p != "" {
						kept = append(kept, p)
					}
				}
				stepOrder = strings.Join(kept, ",")
			}

			// Append any inserted rows whose new_X token wasn't in step_order.
			inOrder := map[string]bool{}
			for p := range strings.SplitSeq(stepOrder, ",") {
				inOrder[strings.TrimSpace(p)] = true
			}
			for _, idx := range newIdxs {
				realID, ok := newIDMap[idx]
				if !ok {
					continue // blank row, not inserted
				}
				if !inOrder[strconv.Itoa(realID)] {
					if stepOrder != "" {
						stepOrder += ","
					}
					stepOrder += strconv.Itoa(realID)
				}
			}

			current, err := svc.GetFormHeader(r.Context(), formID)
			if err != nil && err != sql.ErrNoRows { // a missing form reads as an empty order
				abort = func() { serverError(w, "could not read step order", err) }
				return errTxAbort
			}
			if normalizeOrder(stepOrder) != normalizeOrder(current.TestOrder) {
				if err := svc.SetFormTestOrder(r.Context(), formID, normalizeOrder(stepOrder)); err != nil {
					abort = func() { serverError(w, "could not save step order", err) }
					return errTxAbort
				}
			}
		}

		// Update form-level record_types and instrument_types if changed.
		newRecordTypes := strings.TrimSpace(r.FormValue("record_types"))
		newInstrTypes := strings.TrimSpace(r.FormValue("instrument_types"))
		if newRecordTypes != r.FormValue("original_record_types") ||
			newInstrTypes != r.FormValue("original_instrument_types") {
			if err := svc.SetFormTypes(r.Context(), formID, newRecordTypes, newInstrTypes); err != nil {
				abort = func() { serverError(w, "could not save record types", err) }
				return errTxAbort
			}
		}

		// Update the form's serial-number format if changed (#450).
		newSerialPrefix := strings.TrimSpace(r.FormValue("serial_prefix"))
		newSerialPad, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("serial_pad")))
		newSerialPad = min(max(newSerialPad, 0), 20)
		if len(newSerialPrefix) > 50 {
			abort = func() { http.Error(w, "serial prefix must be 50 characters or fewer", http.StatusBadRequest) }
			return errTxAbort
		}
		if newSerialPrefix != r.FormValue("original_serial_prefix") ||
			strconv.Itoa(newSerialPad) != r.FormValue("original_serial_pad") {
			if err := svc.SetFormSerialFormat(r.Context(), formID, newSerialPrefix, newSerialPad); err != nil {
				abort = func() { serverError(w, "could not save serial format", err) }
				return errTxAbort
			}
		}

		// Update the form's default recurrence interval if changed (#447); blank = not recurring.
		newRecurrenceStr := strings.TrimSpace(r.FormValue("recurrence_days"))
		var newRecurrence *int
		if newRecurrenceStr != "" {
			n, convErr := strconv.Atoi(newRecurrenceStr)
			if convErr != nil || n < 1 {
				abort = func() { http.Error(w, "recurrence must be a whole number of days, 1 or more", http.StatusBadRequest) }
				return errTxAbort
			}
			newRecurrence = &n
		}
		if newRecurrenceStr != r.FormValue("original_recurrence_days") {
			if err := svc.SetFormRecurrence(r.Context(), formID, newRecurrence); err != nil {
				abort = func() { serverError(w, "could not save recurrence", err) }
				return errTxAbort
			}
		}

		return nil
	}); err != nil {
		if abort != nil {
			abort()
		} else {
			serverError(w, "could not save steps", err)
		}
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/forms/%d/def", formID), http.StatusSeeOther)
}

// loadSteps loads all form_row rows for a form keyed by id, with every field used for
// rendering and token resolution. Used as the live-definition fallback for un-materialized rows.
// svc is h.records(), or a Service over the caller's tx when the read belongs to a write.
func (h *Handler) loadSteps(ctx context.Context, svc *records.Service, formID int) (map[int]*models.TestStep, error) {
	rows, err := svc.ListFormSteps(ctx, formID)
	if err != nil {
		return nil, err
	}
	steps := map[int]*models.TestStep{}
	for _, r := range rows {
		s := models.TestStep{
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
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	testID, err := strconv.Atoi(r.PathValue("testID"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}
	archived := r.FormValue("archived") == "1"

	var abort func()
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := records.New(tx)

		if u := h.currentUser(r); u != nil {
			svc.SetAuditUser(r.Context(), u.Username) // best-effort, as in SaveFormDef
		}

		if err := svc.SetStepArchived(r.Context(), formID, testID, archived); err != nil {
			abort = func() { serverError(w, "archive error", err) }
			return errTxAbort
		}

		return nil
	}); err != nil {
		if abort != nil {
			abort()
		} else {
			serverError(w, "archive error", err)
		}
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/forms/%d/def/edit", formID), http.StatusSeeOther)
}
