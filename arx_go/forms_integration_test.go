//go:build integration

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"arx/internal/records"
)

// TestIntegration_TestDefinitionHistoryAudit exercises the audit path end to end:
// setting the arx.username session GUC lets the trg_form_row_history trigger
// read the acting user, so an UPDATE to a form_row row produces a snapshot
// attributed to that user. It drives the set_config + UPDATE through the tx
// wrapper (the same beginTx → setAuditUser → UPDATE order SaveFormDef/ArchiveStep
// use).
func TestIntegration_TestDefinitionHistoryAudit(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	// Seed a throwaway form + one step to mutate.
	// form.part_number_id FKs part.id (#744), so the throwaway form needs a real part.
	var partID int
	partNumber := "ITEST-TDHA-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number, revision, description, release_status, is_active) VALUES ($1, 'A', 'Integration Test Part', 'U', TRUE) RETURNING id`,
		partNumber,
	).Scan(&partID); err != nil {
		t.Fatalf("seed part: %v", err)
	}

	var formID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1, '', FALSE, TRUE) RETURNING id`, partID,
	).Scan(&formID); err != nil {
		t.Fatalf("seed form: %v", err)
	}
	var testID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_row (form_id, type, parameter) VALUES ($1, 0, 'Audit Seed') RETURNING id`,
		formID,
	).Scan(&testID); err != nil {
		t.Fatalf("seed form_row: %v", err)
	}
	defer func() {
		smokeExec(ctx, h, `DELETE FROM form_row_history WHERE form_row_id=$1`, testID)
		smokeExec(ctx, h, `DELETE FROM form_row WHERE id=$1`, testID)
		smokeExec(ctx, h, `DELETE FROM form WHERE id=$1`, formID)
		smokeExec(ctx, h, `DELETE FROM part WHERE id=$1`, partID)
	}()

	// Set the acting user, then UPDATE the step — both inside one tx, so the
	// trigger sees the user and fires. Mirrors SaveFormDef/ArchiveStep exactly.
	const actor = "itest-auditor"
	tx, err := h.beginTx(ctx)
	if err != nil {
		t.Fatalf("beginTx: %v", err)
	}
	if _, err := tx.ExecContext(ctx, "SELECT set_config('arx.username', $1, true)", actor); err != nil {
		tx.Rollback()
		t.Fatalf("SetAuditUser exec: %v", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE form_row SET parameter=$1 WHERE id=$2`, "Audit Changed", testID); err != nil {
		tx.Rollback()
		t.Fatalf("update step: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	// Exactly one snapshot row, holding the PRE-update value and attributed to actor.
	var count int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM form_row_history WHERE form_row_id=$1`, testID,
	).Scan(&count); err != nil {
		t.Fatalf("count history: %v", err)
	}
	if count != 1 {
		t.Fatalf("history rows for test %d = %d, want 1 (trigger should fire once per UPDATE)", testID, count)
	}

	var changedBy, snapParam string
	if err := h.queryRowContext(ctx,
		`SELECT changed_by, parameter FROM form_row_history WHERE form_row_id=$1`, testID,
	).Scan(&changedBy, &snapParam); err != nil {
		t.Fatalf("select history: %v", err)
	}
	if changedBy != actor {
		t.Errorf("history changed_by = %q, want %q (SetAuditUser → trigger attribution)", changedBy, actor)
	}
	if snapParam != "Audit Seed" {
		t.Errorf("history parameter = %q, want pre-update value %q", snapParam, "Audit Seed")
	}
}

// Read-only, uses seeded form 6001 (steps 6101-6108, step 6104 archived). No cleanup needed.
func TestIntegration_FormDef_RendersStepsAndArchivedToggle(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := httptest.NewRecorder()
	h.FormDef(rec, withID(httptest.NewRequest(http.MethodGet, "/forms/6001/def", nil), 6001))
	if rec.Code != http.StatusOK {
		t.Fatalf("FormDef(6001): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Show archived", "Insulation Resistance", "Output Voltage", "Current Draw"} {
		if !strings.Contains(body, want) {
			t.Errorf("FormDef(6001): body missing %q", want)
		}
	}
	// Step 6108's hide_formula is "{record.type}!=Re-Test"; with no record context the
	// {record.type} token stays unresolved, so the "!=" comparison (unresolved-token !=
	// "Re-Test") evaluates true and the step is hidden — unlike an "=" formula, where an
	// unresolved token can never match and the step stays shown. This asymmetry is
	// existing hide-formula behavior (see TestResolveStep_Hide), not something this test
	// should try to change.
	if strings.Contains(body, "Retest Voltage Check") {
		t.Errorf("FormDef(6001): body unexpectedly contains \"Retest Voltage Check\" (step 6108 should be hidden — unresolved \"!=\" token)")
	}
}

type defStepState struct {
	ID       int    `json:"id"`
	SpecMax  string `json:"spec_max"`
	Changed  bool   `json:"changed"`
	Archived bool   `json:"archived"`
	Existed  bool   `json:"existed"`
}

// defHistoryStep returns step stepID's state from FormDefHistory?<query> as a viewer in tz sees it,
// failing unless the step appears exactly once.
func defHistoryStep(t *testing.T, h *Handler, formID, stepID int, query, tz string) defStepState {
	t.Helper()
	rec := httptest.NewRecorder()
	h.FormDefHistory(rec, userCtxTZ(withID(httptest.NewRequest(http.MethodGet, "/x?"+query, nil), formID), tz))
	if rec.Code != http.StatusOK {
		t.Fatalf("FormDefHistory(%s): status %d, want 200", query, rec.Code)
	}
	var resp struct{ Steps []defStepState }
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	var got []defStepState
	for _, s := range resp.Steps {
		if s.ID == stepID {
			got = append(got, s)
		}
	}
	if len(got) != 1 {
		t.Fatalf("FormDefHistory(%s): step %d appears %d times, want once", query, stepID, len(got))
	}
	return got[0]
}

// A throwaway form's Ripple step saved twice today via raw UPDATEs (two form_row_history rows):
// FormDefHistory returns the end-of-day state (#478) — today shows the last save's value once (no
// duplicate rows), yesterday shows the value from before today's saves.
func TestIntegration_FormDefHistory_EndOfDayState(t *testing.T) {
	h, cleanup := liveHandler(t)
	t.Cleanup(cleanup)
	ctx := context.Background()
	f := recForm(t, h)

	// Two saves today (1 → 150 → 200), each in its own tx like separate SaveFormDef calls.
	// Each raw UPDATE triggers trg_form_row_history, snapshotting the OLD spec_max.
	// trg_form_row_history requires changed_by (NOT NULL), populated from arx.username —
	// a tx + setAuditUser is required, same as the production SaveFormDef/ArchiveStep path.
	for _, v := range []string{"150", "200"} {
		tx, err := h.beginTx(ctx)
		if err != nil {
			t.Fatalf("beginTx: %v", err)
		}
		records.New(tx).SetAuditUser(ctx, "itest")
		if _, err := tx.ExecContext(ctx,
			`UPDATE form_row SET spec_max=$1 WHERE id=$2`, v, f.s3); err != nil {
			tx.Rollback()
			t.Fatalf("update form_row: %v", err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatalf("commit form_row update: %v", err)
		}
	}

	// The trigger stamps changed_at with CURRENT_TIMESTAMP (a UTC instant). Ask for the day
	// that UTC "now" falls on *in the user's zone*, which is what a real user's browser
	// would request, and pin that zone on the request context (#847). Deriving the
	// expected day from time.Now().UTC() rather than the test host's local clock keeps
	// this deterministic no matter where the test runs.
	const testTZ = "America/Los_Angeles"
	loc, err := time.LoadLocation(testTZ)
	if err != nil {
		t.Fatalf("LoadLocation(%s): %v", testTZ, err)
	}
	today := time.Now().UTC().In(loc)
	if s := defHistoryStep(t, h, f.formID, f.s3, "at="+today.Format("2006-01-02"), testTZ); s.SpecMax != "200" || !s.Changed {
		t.Errorf("end of today: %+v, want spec_max 200 (last save wins) changed", s)
	}
	// No history yesterday (same zone), but today's saves came after it — end of yesterday is the
	// value from before today's first save, not the current one.
	if s := defHistoryStep(t, h, f.formID, f.s3, "at="+today.AddDate(0, 0, -1).Format("2006-01-02"), testTZ); s.SpecMax != "1" || s.Changed {
		t.Errorf("end of yesterday: %+v, want spec_max 1 (before today's saves) unchanged", s)
	}
}

// A throwaway form whose Ripple step was saved (1 → 150), released, then saved again (→ 200): FormDefHistory
// at the release instant (#481) returns the state as released, changed since `since`. History rows hold the
// pre-save values; the release instant carries microseconds like a real CURRENT_TIMESTAMP.
func TestIntegration_FormDefHistory_ReleaseState(t *testing.T) {
	h, cleanup := liveHandler(t)
	t.Cleanup(cleanup)
	f := recForm(t, h)
	repExec(t, h, `INSERT INTO form_row_history (form_row_id, changed_at, changed_by, spec_max)
		VALUES ($1,'2026-07-01 12:00+00','t','1'), ($1,'2026-07-03 12:00+00','t','150')`, f.s3)
	const lockStr = "2026-07-02T12:00:00.123456Z"
	repInsert(t, h, `INSERT INTO form_events (form_id, event_type, username, event_date) VALUES ($1,'locked','itest',$2::timestamptz) RETURNING id`,
		[]any{f.formID, lockStr}, `DELETE FROM form_events WHERE id=$1`)

	atRelease := func(since string) string { return url.Values{"at": {lockStr}, "since": {since}}.Encode() }
	if s := defHistoryStep(t, h, f.formID, f.s3, atRelease(""), "UTC"); s.SpecMax != "150" || !s.Changed {
		t.Errorf("at release, since start: %+v, want spec_max 150 changed", s)
	}
	if s := defHistoryStep(t, h, f.formID, f.s3, atRelease(lockStr), "UTC"); s.Changed {
		t.Errorf("at release, since release: %+v, want unchanged", s)
	}
}

// FormDefHistory never drops a step from the list: one created after the selected day, and one archived
// now with no history, are both returned with their current values (#484 adds flags, not filters).
func TestIntegration_FormDefHistory_ReturnsLaterAndArchivedSteps(t *testing.T) {
	h, cleanup := liveHandler(t)
	t.Cleanup(cleanup)
	f := recForm(t, h) // steps created now
	arch := repInsert(t, h, `INSERT INTO form_row (form_id, type, parameter, spec_max, archived) VALUES ($1,0,'Old','7',TRUE) RETURNING id`,
		[]any{f.formID}, `DELETE FROM form_row_history WHERE form_row_id=$1`, `DELETE FROM form_row WHERE id=$1`)
	if s := defHistoryStep(t, h, f.formID, f.s3, "at=2026-07-01", "UTC"); s.SpecMax != "1" || s.Changed {
		t.Errorf("later-created step: %+v, want spec_max 1 unchanged", s)
	}
	if s := defHistoryStep(t, h, f.formID, arch, "at=2026-07-01", "UTC"); s.SpecMax != "7" || s.Changed {
		t.Errorf("archived step: %+v, want spec_max 7 unchanged", s)
	}
}

// Each archive/unarchive writes one history row whose snapshot equals the unchanged definition — the
// property the #484 backfill uses to spot toggles.
func TestIntegration_ArchiveStep_WritesHistoryRowPerToggle(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	partID, formID, testID := seedThrowawayForm(t, h, ctx, "ITEST-AH")
	defer cleanupThrowawayForm(ctx, h, partID, formID, testID)

	for _, v := range []string{"1", "0"} {
		rec := httptest.NewRecorder()
		h.ArchiveStep(rec, adminCtx(withIDAndTestID(
			postForm(fmt.Sprintf("/forms/%d/tests/%d/archive", formID, testID), url.Values{"archived": {v}}),
			formID, testID)))
		assertStatus(t, "ArchiveStep "+v, rec, http.StatusSeeOther)
	}
	var n, same int
	if err := h.queryRowContext(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE parameter='Step' AND type=0 AND spec_max IS NULL)
		FROM form_row_history WHERE form_row_id=$1`, testID).Scan(&n, &same); err != nil {
		t.Fatalf("count history: %v", err)
	}
	if n != 2 || same != 2 {
		t.Errorf("history rows = %d (%d with unchanged snapshot), want 2 (2)", n, same)
	}
}

// Read-only on seeded form 6001: the DOM hooks the history JS relies on.
func TestIntegration_FormDef_ArchivedRowAndHistoryHooks(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	rec := httptest.NewRecorder()
	h.FormDef(rec, withID(httptest.NewRequest(http.MethodGet, "/forms/6001/def", nil), 6001))
	body := rec.Body.String()
	for _, want := range []string{`<tr data-step-id="6104" class="step-archived">`, `id="show-archived-toggle"`,
		`id="def-history-label"`, `def-timeline-now`} {
		if !strings.Contains(body, want) {
			t.Errorf("FormDef(6001): body missing %q", want)
		}
	}
}

// #484: the trigger records the pre-update archived flag — archive (was FALSE), unarchive (was TRUE),
// then a plain edit (was FALSE).
func TestIntegration_FormRowHistory_TriggerRecordsArchived(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	partID, formID, testID := seedThrowawayForm(t, h, ctx, "ITEST-HA")
	defer cleanupThrowawayForm(ctx, h, partID, formID, testID)

	for _, v := range []string{"1", "0", "0"} { // the repeat restore is a no-op: no history row
		rec := httptest.NewRecorder()
		h.ArchiveStep(rec, adminCtx(withIDAndTestID(
			postForm(fmt.Sprintf("/forms/%d/tests/%d/archive", formID, testID), url.Values{"archived": {v}}),
			formID, testID)))
		assertStatus(t, "ArchiveStep "+v, rec, http.StatusSeeOther)
	}
	tx, err := h.beginTx(ctx)
	if err != nil {
		t.Fatalf("beginTx: %v", err)
	}
	records.New(tx).SetAuditUser(ctx, "itest")
	if _, err := tx.ExecContext(ctx, `UPDATE form_row SET parameter='Step 2' WHERE id=$1`, testID); err != nil {
		tx.Rollback()
		t.Fatalf("update: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if got := historyArchived(t, handlerDB{h}, testID); fmt.Sprint(got) != "[false true false]" {
		t.Errorf("history archived = %v, want [false true false]", got)
	}
}

// historyArchived returns a step's form_row_history.archived values oldest first ("nil" for NULL).
func historyArchived(t *testing.T, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, stepID int) []string {
	t.Helper()
	rows, err := q.QueryContext(context.Background(),
		`SELECT archived FROM form_row_history WHERE form_row_id=$1 ORDER BY changed_at, id`, stepID)
	if err != nil {
		t.Fatalf("select history archived: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a sql.NullBool
		if err := rows.Scan(&a); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if a.Valid {
			out = append(out, strconv.FormatBool(a.Bool))
		} else {
			out = append(out, "nil")
		}
	}
	return out
}

// #484: FormDefHistory returns each step's archived state at the selected time (NULL history falls back to
// the live value) and whether it existed yet.
func TestIntegration_FormDefHistory_ArchivedAndExistedAtTime(t *testing.T) {
	h, cleanup := liveHandler(t)
	t.Cleanup(cleanup)
	f := recForm(t, h)
	step := func(archived bool, created any) int {
		return repInsert(t, h, `INSERT INTO form_row (form_id, type, parameter, spec_max, archived, created_at)
			VALUES ($1,0,'S','150',$2,$3::timestamptz) RETURNING id`, []any{f.formID, archived, created},
			`DELETE FROM form_row_history WHERE form_row_id=$1`, `DELETE FROM form_row WHERE id=$1`)
	}
	hist := func(id int, at string, archived any, specMax string) {
		repExec(t, h, `INSERT INTO form_row_history (form_row_id, changed_at, changed_by, spec_max, archived)
			VALUES ($1,$2::timestamptz,'t',$3,$4)`, id, at, specMax, archived)
	}
	at := func(id int, day string) defStepState { return defHistoryStep(t, h, f.formID, id, "at="+day, "UTC") }

	// E: edited 07-01 (spec_max 1 → 150), archived 07-03.
	e := step(true, "2026-06-01")
	hist(e, "2026-07-01 12:00+00", false, "1")
	hist(e, "2026-07-03 12:00+00", false, "150")
	for _, c := range []struct {
		day               string
		archived, changed bool
	}{{"2026-07-01", false, true}, {"2026-07-02", false, false}, {"2026-07-03", true, true}, {"2026-07-04", true, false}} {
		if s := at(e, c.day); s.Archived != c.archived || s.Changed != c.changed {
			t.Errorf("E at %s: %+v, want archived %v changed %v", c.day, s, c.archived, c.changed)
		}
	}
	// N: history written before the column existed (NULL) falls back to the live value.
	n := step(true, "2026-06-01")
	hist(n, "2026-07-03 12:00+00", nil, "150")
	if s := at(n, "2026-07-01"); !s.Archived {
		t.Errorf("N at 2026-07-01: %+v, want archived (live fallback)", s)
	}
	// X1: created 07-05, no history.
	x1 := step(false, "2026-07-05")
	if s := at(x1, "2026-07-01"); s.Existed {
		t.Errorf("X1 at 2026-07-01: %+v, want not existed", s)
	}
	if s := at(x1, "2026-07-06"); !s.Existed {
		t.Errorf("X1 at 2026-07-06: %+v, want existed", s)
	}
	// X2: NULL created_at counts as existing.
	if s := at(step(false, nil), "2026-07-01"); !s.Existed {
		t.Errorf("X2 (NULL created_at): %+v, want existed", s)
	}
	// X3: history before created_at (a load-time created_at) counts as existing.
	x3 := step(false, "2026-07-05")
	hist(x3, "2026-07-01 12:00+00", false, "150")
	if s := at(x3, "2026-07-02"); !s.Existed {
		t.Errorf("X3 (history before created_at): %+v, want existed", s)
	}
}

// migrationBody returns the goose body (between StatementBegin/End) of the migration whose name contains tag.
func migrationBody(t *testing.T, tag string) string {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(migrationDir, "*"+tag+"*.sql"))
	if len(matches) != 1 {
		t.Fatalf("migration *%s*.sql: found %d files, want 1", tag, len(matches))
	}
	b, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i, j := strings.Index(s, "-- +goose StatementBegin"), strings.LastIndex(s, "-- +goose StatementEnd")
	if i < 0 || j < i {
		t.Fatalf("%s: no goose statement block", matches[0])
	}
	return s[i+len("-- +goose StatementBegin") : j]
}

// #484: the migration's backfill infers archived on pre-existing (NULL) history rows by walking each step's
// archive toggles back from its live flag; steps whose walk ends archived keep NULL; set rows are untouched.
// Runs only the backfill statement (no DDL), in a transaction rolled back at the end, so the rest of the
// database's history is never written outside the migrate runner.
func TestIntegration_Migration484_BackfillArchived(t *testing.T) {
	h, cleanup := liveHandler(t)
	t.Cleanup(cleanup)
	ctx := context.Background()
	f := recForm(t, h)
	step := func(archived bool) int {
		return repInsert(t, h, `INSERT INTO form_row (form_id, parameter, archived) VALUES ($1,'B',$2) RETURNING id`,
			[]any{f.formID, archived}, `DELETE FROM form_row_history WHERE form_row_id=$1`, `DELETE FROM form_row WHERE id=$1`)
	}
	hist := func(id int, at, param string, archived any) {
		repExec(t, h, `INSERT INTO form_row_history (form_row_id, changed_at, changed_by, parameter, archived)
			VALUES ($1,$2::timestamptz,'t',$3,$4)`, id, at, param, archived)
	}
	// S1: edit A→B, archive, unarchive (all other columns NULL on both sides: NULL-safe compare).
	s1 := step(false)
	hist(s1, "2026-07-01 12:00+00", "A", nil)
	hist(s1, "2026-07-02 12:00+00", "B", nil)
	hist(s1, "2026-07-03 12:00+00", "B", nil)
	// S2: one toggle from a live FALSE — the walk starts the step archived, so it fails the self-check.
	s2 := step(false)
	hist(s2, "2026-07-01 12:00+00", "B", nil)
	// S3: a row already set keeps its value even where the walk disagrees.
	s3 := step(true)
	hist(s3, "2026-07-01 12:00+00", "B", true)
	// S4: unchanged snapshots from before archiving existed (#403) or from the VBA import aren't toggles.
	s4 := step(false)
	hist(s4, "2026-06-01 12:00+00", "B", nil)
	repExec(t, h, `INSERT INTO form_row_history (form_row_id, changed_at, changed_by, parameter)
		VALUES ($1,'2026-07-01 12:00+00','VBA_MIGRATION','B')`, s4)

	body := migrationBody(t, "_484_")
	i := strings.Index(body, "WITH s AS")
	if i < 0 {
		t.Fatal("migration 484: backfill statement not found")
	}
	tx, err := h.beginTx(ctx)
	if err != nil {
		t.Fatalf("beginTx: %v", err)
	}
	defer tx.Rollback()
	for run := 1; run <= 2; run++ {
		if _, err := tx.ExecContext(ctx, body[i:]); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		for _, c := range []struct {
			name string
			id   int
			want string
		}{{"S1", s1, "[false false true]"}, {"S2", s2, "[nil]"}, {"S3", s3, "[true]"}, {"S4", s4, "[false false]"}} {
			if got := historyArchived(t, tx, c.id); fmt.Sprint(got) != c.want {
				t.Errorf("run %d %s: archived = %v, want %s", run, c.name, got, c.want)
			}
		}
	}
	// The seed's one trigger-written history row (step 6103, never archived).
	if got := historyArchived(t, tx, 6103); fmt.Sprint(got) != "[false]" {
		t.Errorf("seed step 6103 history archived = %v, want [false]", got)
	}
}

// Read-only, uses seeded form 6001 (revision 1, one 'locked' form_events row by admin). No cleanup needed.
func TestIntegration_FormDef_ReleaseMarker(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := recGet(h.FormDef, "/forms/6001/def", 6001)
	if rec.Code != http.StatusOK {
		t.Fatalf("FormDef(6001): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"def-timeline-lock", "Released Rev 1 — admin — "} {
		if !strings.Contains(body, want) {
			t.Errorf("FormDef(6001): body missing %q", want)
		}
	}
}

// Read-only, uses seeded form 6001's 'locked' form_events row (6201). No cleanup needed. (#487)
func TestIntegration_FormDef_AuditLog(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := recGet(h.FormDef, "/forms/6001/def", 6001)
	if rec.Code != http.StatusOK {
		t.Fatalf("FormDef(6001): status %d, want 200", rec.Code)
	}
	log := auditLogSection(rec.Body.String())
	for _, want := range []string{"Audit log (1)", `badge bg-secondary">locked`, "<td>admin</td>", "Released revision 1"} {
		if !strings.Contains(log, want) {
			t.Errorf("FormDef(6001): audit log missing %q", want)
		}
	}
}

// auditLogSection returns the page from the audit-log collapse link on ("" when there is none), so
// assertions can't match markup elsewhere on the page.
func auditLogSection(body string) string {
	i := strings.Index(body, `href="#auditLog"`)
	if i < 0 {
		return ""
	}
	return body[i:]
}

// A throwaway form: no audit log until it has events; an unlock's comment shows there without adding a
// timeline point, and event types other than locked/unlocked stay out of the log. (#487)
func TestIntegration_FormDef_AuditLogUnlockComment(t *testing.T) {
	h, cleanup := liveHandler(t)
	t.Cleanup(cleanup)
	f := recForm(t, h)
	path := fmt.Sprintf("/forms/%d/def", f.formID)

	before := recGet(h.FormDef, path, f.formID).Body.String()
	if auditLogSection(before) != "" {
		t.Errorf("FormDef: audit log shown for a form with no form_events")
	}
	for _, typ := range []string{"unlocked", "archived"} {
		repInsert(t, h, `INSERT INTO form_events (form_id, event_type, username, event_date, comments) VALUES ($1,$2,'evuser',CURRENT_TIMESTAMP,'tolerance fix') RETURNING id`,
			[]any{f.formID, typ}, `DELETE FROM form_events WHERE id=$1`)
	}
	after := recGet(h.FormDef, path, f.formID).Body.String()
	log := auditLogSection(after)
	for _, want := range []string{"Audit log (1)", `badge bg-warning text-dark">unlocked`, "tolerance fix", "<td>evuser</td>"} {
		if !strings.Contains(log, want) {
			t.Errorf("FormDef: audit log missing %q", want)
		}
	}
	if strings.Contains(log, "archived</span>") {
		t.Errorf("FormDef: audit log lists an 'archived' event")
	}
	if b, a := strings.Count(before, "def-timeline-"), strings.Count(after, "def-timeline-"); a != b {
		t.Errorf("FormDef: def-timeline- count %d → %d after an unlock, want unchanged", b, a)
	}
}

// Read-only, uses seeded form 6001. No cleanup needed.
func TestIntegration_EditFormDef_ShowsRawUnsubstitutedValues(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := httptest.NewRecorder()
	h.EditFormDef(rec, withID(httptest.NewRequest(http.MethodGet, "/forms/6001/def/edit", nil), 6001))
	if rec.Code != http.StatusOK {
		t.Fatalf("EditFormDef(6001): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "query:recent_serial_numbers_for_form(@form_id={form.id})") {
		t.Errorf("EditFormDef(6001): body missing raw unresolved token for step 6107's spec_nom")
	}
	if !strings.Contains(body, "Show archived") {
		t.Errorf("EditFormDef(6001): body missing \"Show archived\"")
	}
}

// Seeds a throwaway part/form/two form_row steps; POSTs a change to stepA only (stepB's
// submitted values equal its original_* values, so it must be left untouched), plus a
// new row and a reordered step_order.
func TestIntegration_SaveFormDef_UpdatesStepSkipsUnchangedAndReordersWithNewRow(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	var partID int
	partNumber := "ITEST-SFD-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number, revision, description, release_status, is_active) VALUES ($1, 'A', 'Integration Test Part', 'U', TRUE) RETURNING id`,
		partNumber,
	).Scan(&partID); err != nil {
		t.Fatalf("seed part: %v", err)
	}

	var formID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1, '', FALSE, TRUE) RETURNING id`, partID,
	).Scan(&formID); err != nil {
		t.Fatalf("seed form: %v", err)
	}

	var stepAID, stepBID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_row (form_id, type, parameter) VALUES ($1, 0, 'Old A') RETURNING id`,
		formID,
	).Scan(&stepAID); err != nil {
		t.Fatalf("seed stepA: %v", err)
	}
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_row (form_id, type, parameter) VALUES ($1, 0, 'Keep B') RETURNING id`,
		formID,
	).Scan(&stepBID); err != nil {
		t.Fatalf("seed stepB: %v", err)
	}
	// Sentinel updated_at for stepB — must survive untouched (proves the skip branch).
	// trg_form_row_history requires changed_by (NOT NULL) from arx.username — set it via
	// a tx, same as the production SaveFormDef/ArchiveStep path.
	sentinelTx, err := h.beginTx(ctx)
	if err != nil {
		t.Fatalf("beginTx: %v", err)
	}
	records.New(sentinelTx).SetAuditUser(ctx, "itest")
	if _, err := sentinelTx.ExecContext(ctx,
		`UPDATE form_row SET updated_at='2020-01-01T00:00:00' WHERE id=$1`, stepBID); err != nil {
		sentinelTx.Rollback()
		t.Fatalf("set stepB sentinel updated_at: %v", err)
	}
	if err := sentinelTx.Commit(); err != nil {
		t.Fatalf("commit stepB sentinel update: %v", err)
	}
	if _, err := h.execContext(ctx,
		`UPDATE form SET test_order=$1 WHERE id=$2`,
		fmt.Sprintf("%d,%d", stepAID, stepBID), formID); err != nil {
		t.Fatalf("set form test_order: %v", err)
	}

	defer func() {
		smokeExec(ctx, h, `DELETE FROM form_row_history WHERE form_row_id IN (SELECT id FROM form_row WHERE form_id=$1)`, formID)
		smokeExec(ctx, h, `DELETE FROM form_row WHERE form_id=$1`, formID)
		smokeExec(ctx, h, `DELETE FROM form WHERE id=$1`, formID)
		smokeExec(ctx, h, `DELETE FROM part WHERE id=$1`, partID)
	}()

	vals := url.Values{
		fmt.Sprintf("original_parameter_%d", stepAID): {"anything-A-orig"},
		fmt.Sprintf("parameter_%d", stepAID):           {"Updated Parameter"},
		fmt.Sprintf("original_parameter_%d", stepBID):  {"same"},
		fmt.Sprintf("parameter_%d", stepBID):            {"same"},
		"step_order":               {fmt.Sprintf("%d,new_0,%d", stepBID, stepAID)},
		"new_row[0][type]":         {"0"},
		"new_row[0][parameter]":    {"New Step"},
	}
	rec := httptest.NewRecorder()
	h.SaveFormDef(rec, adminCtx(withID(postForm(fmt.Sprintf("/forms/%d/def/edit", formID), vals), formID)))
	assertStatus(t, "SaveFormDef", rec, http.StatusSeeOther)

	var gotParamA string
	if err := h.queryRowContext(ctx,
		`SELECT parameter FROM form_row WHERE id=$1`, stepAID,
	).Scan(&gotParamA); err != nil {
		t.Fatalf("select stepA: %v", err)
	}
	if gotParamA != "Updated Parameter" {
		t.Errorf("stepA.parameter = %q, want %q", gotParamA, "Updated Parameter")
	}

	var gotParamB, gotUpdatedAtB string
	if err := h.queryRowContext(ctx,
		`SELECT parameter, to_char(updated_at, 'YYYY-MM-DD HH24:MI:SS') FROM form_row WHERE id=$1`, stepBID,
	).Scan(&gotParamB, &gotUpdatedAtB); err != nil {
		t.Fatalf("select stepB: %v", err)
	}
	if gotParamB != "Keep B" {
		t.Errorf("stepB.parameter = %q, want unchanged %q", gotParamB, "Keep B")
	}
	if gotUpdatedAtB != "2020-01-01 00:00:00" {
		t.Errorf("stepB.updated_at = %q, want unchanged sentinel %q", gotUpdatedAtB, "2020-01-01 00:00:00")
	}

	var newStepID int
	if err := h.queryRowContext(ctx,
		`SELECT id FROM form_row WHERE form_id=$1 AND parameter='New Step'`, formID,
	).Scan(&newStepID); err != nil {
		t.Fatalf("select new step: %v", err)
	}

	var gotOrder string
	if err := h.queryRowContext(ctx,
		`SELECT test_order FROM form WHERE id=$1`, formID,
	).Scan(&gotOrder); err != nil {
		t.Fatalf("select form test_order: %v", err)
	}
	wantOrder := fmt.Sprintf("%d,%d,%d", stepBID, newStepID, stepAID)
	if gotOrder != wantOrder {
		t.Errorf("form.test_order = %q, want %q", gotOrder, wantOrder)
	}
}

// Seeds a throwaway part/form/form_row (archived=0), toggles archived on then off.
func TestIntegration_ArchiveStep_TogglesArchivedFlag(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	partID, formID, testID := seedThrowawayForm(t, h, ctx, "ITEST-AS")
	defer cleanupThrowawayForm(ctx, h, partID, formID, testID)

	rec := httptest.NewRecorder()
	h.ArchiveStep(rec, adminCtx(withIDAndTestID(
		postForm(fmt.Sprintf("/forms/%d/tests/%d/archive", formID, testID), url.Values{"archived": {"1"}}),
		formID, testID)))
	assertStatus(t, "ArchiveStep (archive)", rec, http.StatusSeeOther)
	if got := rec.Header().Get("Location"); got != fmt.Sprintf("/forms/%d/def/edit", formID) {
		t.Errorf("Location = %q, want %q", got, fmt.Sprintf("/forms/%d/def/edit", formID))
	}

	var archived bool
	if err := h.queryRowContext(ctx,
		`SELECT archived FROM form_row WHERE id=$1`, testID,
	).Scan(&archived); err != nil {
		t.Fatalf("select archived: %v", err)
	}
	if !archived {
		t.Errorf("archived = false after archive, want true")
	}

	rec2 := httptest.NewRecorder()
	h.ArchiveStep(rec2, adminCtx(withIDAndTestID(
		postForm(fmt.Sprintf("/forms/%d/tests/%d/archive", formID, testID), url.Values{"archived": {"0"}}),
		formID, testID)))
	assertStatus(t, "ArchiveStep (unarchive)", rec2, http.StatusSeeOther)

	if err := h.queryRowContext(ctx,
		`SELECT archived FROM form_row WHERE id=$1`, testID,
	).Scan(&archived); err != nil {
		t.Fatalf("select archived: %v", err)
	}
	if archived {
		t.Errorf("archived = true after unarchive, want false")
	}
}

// The key regression test #813 calls out: archiving a step must never alter a locked
// record's frozen test_order/form_revision snapshot.
func TestIntegration_ArchiveStep_DoesNotAlterLockedRecordSnapshot(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	partID, formID, testID := seedThrowawayForm(t, h, ctx, "ITEST-ASL")
	recordID := seedLockedFormRecord(t, h, ctx, formID, testID)
	defer func() {
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id=$1`, recordID)
		cleanupThrowawayForm(ctx, h, partID, formID, testID)
	}()

	var beforeOrder string
	var beforeRev sql.NullInt32
	if err := h.queryRowContext(ctx,
		`SELECT test_order, form_revision FROM form_record WHERE id=$1`, recordID,
	).Scan(&beforeOrder, &beforeRev); err != nil {
		t.Fatalf("select before: %v", err)
	}

	rec := httptest.NewRecorder()
	h.ArchiveStep(rec, adminCtx(withIDAndTestID(
		postForm(fmt.Sprintf("/forms/%d/tests/%d/archive", formID, testID), url.Values{"archived": {"1"}}),
		formID, testID)))
	assertStatus(t, "ArchiveStep", rec, http.StatusSeeOther)

	var afterOrder string
	var afterRev sql.NullInt32
	if err := h.queryRowContext(ctx,
		`SELECT test_order, form_revision FROM form_record WHERE id=$1`, recordID,
	).Scan(&afterOrder, &afterRev); err != nil {
		t.Fatalf("select after: %v", err)
	}
	if afterOrder != beforeOrder {
		t.Errorf("locked record test_order changed: before=%q after=%q", beforeOrder, afterOrder)
	}
	if afterRev != beforeRev {
		t.Errorf("locked record form_revision changed: before=%v after=%v", beforeRev, afterRev)
	}

	var archived bool
	if err := h.queryRowContext(ctx,
		`SELECT archived FROM form_row WHERE id=$1`, testID,
	).Scan(&archived); err != nil {
		t.Fatalf("select archived: %v", err)
	}
	if !archived {
		t.Errorf("archived = false, want true (sanity check the action ran)")
	}
}

// Same regression property as above, exercised via SaveFormDef instead of ArchiveStep.
func TestIntegration_SaveFormDef_DoesNotAlterLockedRecordSnapshot(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	partID, formID, testID := seedThrowawayForm(t, h, ctx, "ITEST-SFDL")
	recordID := seedLockedFormRecord(t, h, ctx, formID, testID)
	defer func() {
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id=$1`, recordID)
		cleanupThrowawayForm(ctx, h, partID, formID, testID)
	}()

	var beforeOrder string
	var beforeRev sql.NullInt32
	if err := h.queryRowContext(ctx,
		`SELECT test_order, form_revision FROM form_record WHERE id=$1`, recordID,
	).Scan(&beforeOrder, &beforeRev); err != nil {
		t.Fatalf("select before: %v", err)
	}

	vals := url.Values{
		fmt.Sprintf("original_parameter_%d", testID): {"anything-orig"},
		fmt.Sprintf("parameter_%d", testID):           {"Updated Parameter"},
	}
	rec := httptest.NewRecorder()
	h.SaveFormDef(rec, adminCtx(withID(postForm(fmt.Sprintf("/forms/%d/def/edit", formID), vals), formID)))
	assertStatus(t, "SaveFormDef", rec, http.StatusSeeOther)

	var gotParam string
	if err := h.queryRowContext(ctx,
		`SELECT parameter FROM form_row WHERE id=$1`, testID,
	).Scan(&gotParam); err != nil {
		t.Fatalf("select step: %v", err)
	}
	if gotParam != "Updated Parameter" {
		t.Errorf("step.parameter = %q, want %q (sanity check the save happened)", gotParam, "Updated Parameter")
	}

	var afterOrder string
	var afterRev sql.NullInt32
	if err := h.queryRowContext(ctx,
		`SELECT test_order, form_revision FROM form_record WHERE id=$1`, recordID,
	).Scan(&afterOrder, &afterRev); err != nil {
		t.Fatalf("select after: %v", err)
	}
	if afterOrder != beforeOrder {
		t.Errorf("locked record test_order changed: before=%q after=%q", beforeOrder, afterOrder)
	}
	if afterRev != beforeRev {
		t.Errorf("locked record form_revision changed: before=%v after=%v", beforeRev, afterRev)
	}
}

// seedLockedFormRecord inserts one locked form_record under formID with a frozen
// test_order/form_revision snapshot, returning the new record id.
func seedLockedFormRecord(t *testing.T, h *Handler, ctx context.Context, formID, testID int) int {
	t.Helper()
	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, record_date, serial_number, is_active, is_locked, test_order, form_revision) VALUES ($1, '2026-07-01', '1', TRUE, TRUE, $2, 1) RETURNING id`,
		formID, strconv.Itoa(testID),
	).Scan(&recordID); err != nil {
		t.Fatalf("seed locked form_record: %v", err)
	}
	return recordID
}
