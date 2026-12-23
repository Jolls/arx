// Package records is the test-record domain (#190, #223, #249): typed access to forms, steps, records,
// results, the audit trail and the named_queries table via the sqlc-generated queries in records.sql.
// Every method runs on the DBTX the Service was built over: handlers that own a transaction build the
// Service over it (records.New(tx)), so statement order, row locks and rollback stay the handler's.
package records

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"arx/internal/db"
	"arx/internal/dbq"
)

var errBadScope = errors.New("records: unsupported scope")

type Service struct{ q *dbq.Queries }

func New(db dbq.DBTX) *Service { return &Service{q: dbq.New(db)} }

// Header is a record's serial, lock state and its form's part number.
type Header struct {
	Serial     string
	Locked     bool
	PartNumber string
}

// GetHeader reads the record's header; a missing record yields sql.ErrNoRows.
func (s *Service) GetHeader(ctx context.Context, id int) (Header, error) {
	r, err := s.q.GetRecordHeader(ctx, id)
	if err != nil {
		return Header{}, err
	}
	return Header{Serial: r.SerialNumber, Locked: r.IsLocked, PartNumber: r.PartNumber}, nil
}

// Row types that map one-to-one onto a query's columns.
type (
	FormListRow  = dbq.ListActiveFormsRow
	FormStep     = dbq.ListFormStepsRow
	FormStepAt   = dbq.ListFormStepsAtRow
	TimelineRow  = dbq.ListFormTimelineRow
	PartOption   = dbq.ListFormPartOptionsRow
	SourceForm   = dbq.ListSourceFormsRow
	StepInfo     = dbq.GetFormStepRow
	BOMPart      = dbq.ListBOMPartsRow
	PartTracking = dbq.GetPartTrackingRow
	TestResult   = dbq.ListRecordResultsRow // snapshot columns freeze the step definition at record time (#487)
	Event        = dbq.ListRecordEventsRow
	FailureMode  = dbq.ListFailureModesRow
)

// Scope picks which column the per-scope record reads filter on. Exactly one id is ever bound, so a
// caller can't ask for "all records" by accident.
type Scope int

const (
	ScopeForm Scope = iota
	ScopePart
	ScopeLot
	ScopeUnit
)

// Record is one form_record with NULL text flattened to "".
type Record dbq.GetRecordRow

// Listed is one row of a records table. FormPartNumber / FormDescription are only set for the
// cross-form (Part/Lot/Unit) tables.
type Listed dbq.ListScopedRecordsRow

// StepResult is one active record's recorded result for a step.
type StepResult struct {
	ID                int
	SerialNumber      string
	SubjectPartNumber string
	PartID            int
	RecordDate        *time.Time
	Result            string
	PassFail          *bool
	Comment           string
	UpdatedAt         *time.Time
}

// YieldRecord is an active record's date and whether any of its results failed.
type YieldRecord struct {
	RecordDate *time.Time
	AnyFail    bool
}

// optDate is a filter bound: the zero time means "no bound".
func optDate(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// nullText stores "" as NULL.
func nullText(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

// ── Forms ────────────────────────────────────────────────────────────────────

func (s *Service) ListForms(ctx context.Context) ([]FormListRow, error) {
	return s.q.ListActiveForms(ctx)
}

// GetFormHeader yields sql.ErrNoRows for a missing form.
func (s *Service) GetFormHeader(ctx context.Context, id int) (TestForm, error) {
	r, err := s.q.GetFormHeader(ctx, id)
	return TestForm(r), err
}

func (s *Service) ListFormSteps(ctx context.Context, formID int) ([]FormStep, error) {
	return s.q.ListFormSteps(ctx, formID)
}

func (s *Service) ListFormTimeline(ctx context.Context, formID int) ([]TimelineRow, error) {
	return s.q.ListFormTimeline(ctx, formID)
}

// ListFormStepsAt returns the form's steps as they stood at end, flagging those changed in [start, end).
func (s *Service) ListFormStepsAt(ctx context.Context, formID int, start, end time.Time) ([]FormStepAt, error) {
	return s.q.ListFormStepsAt(ctx, dbq.ListFormStepsAtParams{FormID: formID, DayStart: start, DayEnd: end})
}

func (s *Service) ListFormPartOptions(ctx context.Context) ([]PartOption, error) {
	return s.q.ListFormPartOptions(ctx)
}

func (s *Service) ListSourceForms(ctx context.Context) ([]SourceForm, error) {
	return s.q.ListSourceForms(ctx)
}

func (s *Service) CountFormSteps(ctx context.Context, formID int) (int, error) {
	return s.q.CountFormSteps(ctx, formID)
}

// GetStep yields sql.ErrNoRows for a missing step; the caller checks it belongs to the form.
func (s *Service) GetStep(ctx context.Context, id int) (StepInfo, error) {
	return s.q.GetFormStep(ctx, id)
}

// GetStepFormat yields sql.ErrNoRows when the step isn't one of the form's.
func (s *Service) GetStepFormat(ctx context.Context, stepID, formID int) (string, error) {
	return s.q.GetFormStepFormat(ctx, dbq.GetFormStepFormatParams{ID: stepID, FormID: formID})
}

// ── Records ──────────────────────────────────────────────────────────────────

// GetRecord yields sql.ErrNoRows for a missing record.
func (s *Service) GetRecord(ctx context.Context, id int) (Record, error) {
	r, err := s.q.GetRecord(ctx, id)
	if err != nil {
		return Record{}, err
	}
	return Record(r), nil
}

// ListFormRecords returns a form's active records in the records-table order.
func (s *Service) ListFormRecords(ctx context.Context, formID int) ([]Listed, error) {
	rows, err := s.q.ListFormRecords(ctx, formID)
	if err != nil {
		return nil, err
	}
	return listedFrom(rows), nil
}

// ListScopedRecords returns the active records of a part, lot or unit across all forms, newest first.
func (s *Service) ListScopedRecords(ctx context.Context, scope Scope, id int) ([]Listed, error) {
	p := dbq.ListScopedRecordsParams{}
	switch scope {
	case ScopePart:
		p.PartID = &id
	case ScopeLot:
		p.LotID = &id
	case ScopeUnit:
		p.UnitID = &id
	default:
		return nil, errBadScope
	}
	rows, err := s.q.ListScopedRecords(ctx, p)
	if err != nil {
		return nil, err
	}
	return listedFrom(rows), nil
}

// listedFrom converts either records-table query's rows (same columns) to Listed.
func listedFrom[R dbq.ListFormRecordsRow | dbq.ListScopedRecordsRow](rows []R) []Listed {
	out := make([]Listed, len(rows))
	for i, r := range rows {
		out[i] = Listed(r)
	}
	return out
}

// ListRecordTypes returns the distinct non-empty types of the active records in a scope.
func (s *Service) ListRecordTypes(ctx context.Context, scope Scope, id int) ([]string, error) {
	p := dbq.ListRecordTypesParams{}
	switch scope {
	case ScopeForm:
		p.FormID = &id
	case ScopePart:
		p.PartID = &id
	case ScopeLot:
		p.LotID = &id
	case ScopeUnit:
		p.UnitID = &id
	default:
		return nil, errBadScope
	}
	return s.q.ListRecordTypes(ctx, p)
}

// NewestFormRecordID is the form's newest active record; sql.ErrNoRows when it has none.
func (s *Service) NewestFormRecordID(ctx context.Context, formID int) (int, error) {
	return s.q.NewestFormRecordID(ctx, formID)
}

// Neighbors returns the previous / next active record ids (0 = none) of recordID within its form's
// list order; sql.ErrNoRows when recordID isn't an active record of the form.
func (s *Service) Neighbors(ctx context.Context, formID, recordID int) (prev, next int, err error) {
	r, err := s.q.GetRecordNeighbors(ctx, dbq.GetRecordNeighborsParams{FormID: formID, RecordID: recordID})
	return r.PrevID, r.NextID, err
}

// NextSerial is the suggested next serial for a form (#450): prefix + the next sequence number
// (largest existing prefix-matching numeric suffix + 1, or 1) zero-padded to at least pad digits.
// partID, when set, also counts that part's units so the suggestion never lands on an existing unit.
func (s *Service) NextSerial(ctx context.Context, formID int, prefix string, pad int, partID *int) (string, error) {
	n, err := s.q.NextFormSerial(ctx, dbq.NextFormSerialParams{Prefix: prefix, FormID: formID, PartID: partID})
	if err != nil {
		return "", err
	}
	return FormatSerial(prefix, pad, n), nil
}

// FormatSerial renders prefix + n zero-padded to at least pad digits (pad is a minimum width, not a cap).
func FormatSerial(prefix string, pad, n int) string {
	return fmt.Sprintf("%s%0*d", prefix, pad, n)
}

func (s *Service) ListResults(ctx context.Context, recordID int) ([]TestResult, error) {
	return s.q.ListRecordResults(ctx, recordID)
}

func (s *Service) ListEvents(ctx context.Context, recordID int) ([]Event, error) {
	return s.q.ListRecordEvents(ctx, recordID)
}

// ListEventResults returns the completion snapshots' result rows of a record in event order.
func (s *Service) ListEventResults(ctx context.Context, recordID int) ([]RecordResultSnapshot, error) {
	rows, err := s.q.ListRecordEventResults(ctx, recordID)
	if err != nil {
		return nil, err
	}
	out := make([]RecordResultSnapshot, len(rows))
	for i, r := range rows {
		out[i] = RecordResultSnapshot(r)
	}
	return out, nil
}

// GetPartTracking yields sql.ErrNoRows when the id isn't a part.
func (s *Service) GetPartTracking(ctx context.Context, partID int) (PartTracking, error) {
	return s.q.GetPartTracking(ctx, partID)
}

func (s *Service) ListBOMParts(ctx context.Context, parentPartID int) ([]BOMPart, error) {
	return s.q.ListBOMParts(ctx, parentPartID)
}

// ListStepResults returns every active record's result for one step of the form, in list order.
func (s *Service) ListStepResults(ctx context.Context, formID, stepID int) ([]StepResult, error) {
	rows, err := s.q.ListStepReportRows(ctx, dbq.ListStepReportRowsParams{FormID: formID, StepID: stepID})
	if err != nil {
		return nil, err
	}
	out := make([]StepResult, len(rows))
	for i, r := range rows {
		out[i] = StepResult{
			ID: r.ID, SerialNumber: r.SerialNumber, SubjectPartNumber: r.SubjectPartNumber, PartID: r.PartID,
			RecordDate: r.RecordDate, Result: r.Result, PassFail: r.PassFail,
			Comment: r.Comment, UpdatedAt: r.UpdatedAt,
		}
	}
	return out, nil
}

// ── Record writes ────────────────────────────────────────────────────────────

// NewRecord is a record to create; PartID nil = no subject part.
type NewRecord = dbq.InsertRecordParams

// LockSerialAllocation takes the (namespace, formID) advisory lock that serializes auto serial allocation;
// it is held until the surrounding tx ends.
func (s *Service) LockSerialAllocation(ctx context.Context, namespace, formID int) error {
	return s.q.LockSerialAllocation(ctx, dbq.LockSerialAllocationParams{Namespace: namespace, FormID: formID})
}

// GetPartLabel returns a part's number and description; sql.ErrNoRows when it isn't a part.
func (s *Service) GetPartLabel(ctx context.Context, id int) (partNumber, description string, err error) {
	r, err := s.q.GetPartLabel(ctx, id)
	return r.PartNumber, r.Description, err
}

func (s *Service) InsertRecord(ctx context.Context, r NewRecord) (int, error) {
	return s.q.InsertRecord(ctx, r)
}

// DuplicateRecord creates a fresh WIP re-test of record id (see the query) and returns its id; sql.ErrNoRows
// when there is no such record. Results are copied separately (CopyResults).
func (s *Service) DuplicateRecord(ctx context.Context, id int) (int, error) {
	return s.q.DuplicateRecord(ctx, id)
}

// CopyResults copies every result row of one record onto another.
func (s *Service) CopyResults(ctx context.Context, fromRecordID, toRecordID int) error {
	return s.q.CopyRecordResults(ctx, dbq.CopyRecordResultsParams{FromRecordID: fromRecordID, ToRecordID: toRecordID})
}

// ResultDef is a step definition as frozen onto a result row (tokens already baked).
type ResultDef struct {
	Type          int    `json:"type"`
	Parameter     string `json:"parameter"`
	Specification string `json:"specification"`
	SpecMin       string `json:"spec_min"`
	SpecNom       string `json:"spec_nom"`
	SpecMax       string `json:"spec_max"`
	SpecUnits     string `json:"spec_units"`
	PFType        string `json:"pf_type"`
	Format        string `json:"format"`
	HideFormula   string `json:"hide_formula"`
	DefaultResult string `json:"default_result"`
}

// NewResult is a step to materialize onto a record. Result / Comment / PassFail nil = NULL (a fresh row).
type NewResult struct {
	Ord    int `json:"ord"` // set by InsertResults
	StepID int `json:"form_row_id"`
	ResultDef
	Result   *string `json:"result"`
	Comment  *string `json:"comment"`
	PassFail *bool   `json:"pass_fail"`
}

// InsertResults materializes steps onto a record, in order. Like the other multi-row writes it is one
// statement (#646), and a no-op for an empty list.
func (s *Service) InsertResults(ctx context.Context, recordID int, rows []NewResult) error {
	if len(rows) == 0 {
		return nil
	}
	for i := range rows {
		rows[i].Ord = i
	}
	arg, err := db.JSONRows(rows)
	if err != nil {
		return err
	}
	return s.q.InsertResults(ctx, dbq.InsertResultsParams{RecordID: recordID, Rows: arg})
}

// ResultEvals are a result row's evaluated spec_min/nom/max (#468); "" = not evaluated.
type ResultEvals struct {
	Min string `json:"eval_min"`
	Nom string `json:"eval_nom"`
	Max string `json:"eval_max"`
}

// ResultRefresh is an existing result row's definition and re-evaluation for RefreshResults.
type ResultRefresh struct {
	ID int `json:"id"`
	ResultDef
	ResultEvals
	PassFail *bool `json:"pass_fail"`
}

// RefreshResults re-pulls definitions into existing result rows with re-evaluated bounds and a recomputed
// pass/fail.
func (s *Service) RefreshResults(ctx context.Context, rows []ResultRefresh) error {
	if len(rows) == 0 {
		return nil
	}
	arg, err := db.JSONRows(rows)
	if err != nil {
		return err
	}
	return s.q.RefreshResults(ctx, arg)
}

// ResultEvalUpdate is one row's re-evaluation for UpdateResultEvals.
type ResultEvalUpdate struct {
	ID int `json:"id"`
	ResultEvals
	PassFail *bool `json:"pass_fail"`
}

// UpdateResultEvals stores re-evaluated bounds and pass/fail for many rows in one statement, leaving
// updated_at (the value's Result Date) alone. A no-op for an empty list.
func (s *Service) UpdateResultEvals(ctx context.Context, rows []ResultEvalUpdate) error {
	if len(rows) == 0 {
		return nil
	}
	arg, err := db.JSONRows(rows)
	if err != nil {
		return err
	}
	return s.q.UpdateResultEvals(ctx, arg)
}

// DeleteResults removes result rows (resync drops archived steps that never recorded a value).
func (s *Service) DeleteResults(ctx context.Context, ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	arg, err := db.JSONRows(ids)
	if err != nil {
		return err
	}
	return s.q.DeleteResults(ctx, arg)
}

// ResultValueUpdate is one row's new value for UpdateResultValues.
type ResultValueUpdate struct {
	ID       int    `json:"id"`
	Result   string `json:"result"`
	Comment  string `json:"comment"`
	PassFail *bool  `json:"pass_fail"`
}

func (s *Service) UpdateResultValues(ctx context.Context, rows []ResultValueUpdate) error {
	if len(rows) == 0 {
		return nil
	}
	arg, err := db.JSONRows(rows)
	if err != nil {
		return err
	}
	return s.q.UpdateResultValues(ctx, arg)
}

// ClaimRecord takes a WIP record's row lock for the rest of the tx (#191); false = locked or missing.
func (s *Service) ClaimRecord(ctx context.Context, id int) (bool, error) {
	n, err := s.q.ClaimRecord(ctx, id)
	return n > 0, err
}

// RecordSave is the record-level part of a results save. A nil RecordDate keeps the stored date; Notes ""
// stores NULL; nil ids store NULL. NextDueDate is always written: nil clears it (#447).
type RecordSave struct {
	RecordDate                        *time.Time
	RecordType, Notes, InstrumentType string
	LotID, BuildID, UnitID            *int
	NextDueDate                       *time.Time
}

func (s *Service) UpdateRecordAfterSave(ctx context.Context, id int, r RecordSave) error {
	return s.q.UpdateRecordAfterSave(ctx, dbq.UpdateRecordAfterSaveParams{ID: id, RecordType: r.RecordType,
		Notes: nullText(r.Notes), InstrumentType: r.InstrumentType, LotID: r.LotID, BuildID: r.BuildID,
		UnitID: r.UnitID, NextDueDate: r.NextDueDate, RecordDate: r.RecordDate})
}

// ResyncRecordHeader re-stamps a record's step order and form revision after a resync.
func (s *Service) ResyncRecordHeader(ctx context.Context, id int, testOrder string, formRevision int) error {
	return s.q.ResyncRecordHeader(ctx, dbq.ResyncRecordHeaderParams{ID: id, TestOrder: testOrder, FormRevision: formRevision})
}

// CompleteRecord moves a WIP record to Complete, taking its row lock; formID > 0 also requires it to be one of
// that form's records. False = nothing changed.
func (s *Service) CompleteRecord(ctx context.Context, id, formID int) (bool, error) {
	p := dbq.CompleteRecordParams{ID: id}
	if formID > 0 {
		p.FormID = &formID
	}
	n, err := s.q.CompleteRecord(ctx, p)
	return n > 0, err
}

// ApproveRecord approves a Complete record; false = not Complete (or already approved).
func (s *Service) ApproveRecord(ctx context.Context, id int) (bool, error) {
	n, err := s.q.ApproveRecord(ctx, id)
	return n > 0, err
}

// UnlockRecord returns a locked record to WIP (clearing approval); an approved one only when
// mayUnlockApproved. False = nothing changed.
func (s *Service) UnlockRecord(ctx context.Context, id int, mayUnlockApproved bool) (bool, error) {
	n, err := s.q.UnlockRecord(ctx, dbq.UnlockRecordParams{ID: id, MayUnlockApproved: mayUnlockApproved})
	return n > 0, err
}

// InsertRecordEvent logs a lifecycle event and returns its id; comments "" stores NULL.
func (s *Service) InsertRecordEvent(ctx context.Context, recordID int, eventType, username, comments string) (int, error) {
	return s.q.InsertRecordEvent(ctx, dbq.InsertRecordEventParams{RecordID: recordID, EventType: eventType,
		Username: username, Comments: nullText(comments)})
}

// InsertEventResults stores a completion snapshot for the event, in display order.
func (s *Service) InsertEventResults(ctx context.Context, eventID int, rows []RecordResultSnapshot) error {
	if len(rows) == 0 {
		return nil
	}
	type row struct {
		Ord           int    `json:"ord"`
		FormRowID     int    `json:"form_row_id"`
		Parameter     string `json:"parameter"`
		Specification string `json:"specification"`
		SpecUnits     string `json:"spec_units"`
		Result        string `json:"result"`
		PassFail      *bool  `json:"pass_fail"`
		Comment       string `json:"comment"`
	}
	out := make([]row, len(rows))
	for i, e := range rows {
		out[i] = row{i, e.FormRowID, e.Parameter, e.Specification, e.SpecUnits, e.Result, e.PassFail, e.Comment}
	}
	arg, err := db.JSONRows(out)
	if err != nil {
		return err
	}
	return s.q.InsertEventResults(ctx, dbq.InsertEventResultsParams{EventID: eventID, Rows: arg})
}

// ── Form writes ──────────────────────────────────────────────────────────────

// SetAuditUser sets the tx-local username the form_row history trigger (trg_form_row_history) attributes
// changes to. Callers treat it as best-effort: a failure only leaves the history row unattributed.
func (s *Service) SetAuditUser(ctx context.Context, username string) error {
	return s.q.SetAuditUser(ctx, username)
}

// LockForm releases a form (locks it and bumps its revision); false = it was already locked.
func (s *Service) LockForm(ctx context.Context, id int) (bool, error) {
	n, err := s.q.LockForm(ctx, id)
	return n > 0, err
}

// UnlockForm unlocks a form; false = it wasn't locked.
func (s *Service) UnlockForm(ctx context.Context, id int) (bool, error) {
	n, err := s.q.UnlockForm(ctx, id)
	return n > 0, err
}

// InsertFormEvent logs a form lifecycle event; comments "" stores NULL.
func (s *Service) InsertFormEvent(ctx context.Context, formID int, eventType, username, comments string) error {
	return s.q.InsertFormEvent(ctx, dbq.InsertFormEventParams{FormID: formID, EventType: eventType,
		Username: username, Comments: nullText(comments)})
}

// StepDef is a step's editable fields as posted. On write "" stores NULL, except where UpdateSteps /
// InsertSteps say otherwise.
type StepDef struct {
	Type            int    `json:"type"`
	Parameter       string `json:"parameter"`
	Specification   string `json:"specification"`
	SpecNom         string `json:"spec_nom"`
	SpecMin         string `json:"spec_min"`
	SpecMax         string `json:"spec_max"`
	SpecUnits       string `json:"spec_units"`
	PFType          string `json:"pf_type"`
	DefaultResult   string `json:"default_result"`
	HideFormula     string `json:"hide_formula"`
	Category        string `json:"category"`
	SheetName       string `json:"sheet_name"`
	InstrumentTypes string `json:"instrument_types"`
	Format          string `json:"format"`
	Comment         string `json:"comment"`
}

// StepUpdate is an existing step's new definition for UpdateSteps.
type StepUpdate struct {
	ID int `json:"id"`
	StepDef
}

// UpdateSteps saves steps of formID, another form's being left alone; parameter and specification are
// stored as given ("" stays "").
func (s *Service) UpdateSteps(ctx context.Context, formID int, rows []StepUpdate) error {
	if len(rows) == 0 {
		return nil
	}
	ids, err := db.JSONRows(db.MapRows(rows, func(r StepUpdate) int { return r.ID }))
	if err != nil {
		return err
	}
	if err := s.q.LockSteps(ctx, dbq.LockStepsParams{FormID: formID, Ids: ids}); err != nil {
		return err
	}
	arg, err := db.JSONRows(rows)
	if err != nil {
		return err
	}
	return s.q.UpdateSteps(ctx, dbq.UpdateStepsParams{FormID: formID, Rows: arg})
}

// InsertSteps adds steps to formID and returns their ids, in the same order; parameter is stored as given
// ("" stays "").
func (s *Service) InsertSteps(ctx context.Context, formID int, steps []StepDef) ([]int, error) {
	if len(steps) == 0 {
		return nil, nil
	}
	type row struct {
		Ord int `json:"ord"`
		StepDef
	}
	rows := make([]row, len(steps))
	for i, d := range steps {
		rows[i] = row{i, d}
	}
	arg, err := db.JSONRows(rows)
	if err != nil {
		return nil, err
	}
	ids, err := s.q.InsertSteps(ctx, dbq.InsertStepsParams{FormID: formID, Rows: arg})
	slices.Sort(ids) // ids ascend in insertion order; RETURNING doesn't promise to
	return ids, err
}

// CopySteps copies steps of fromFormID, given in step order, into toFormID and sets toFormID's step order to
// the copies. Ids that aren't fromFormID's steps are skipped.
func (s *Service) CopySteps(ctx context.Context, fromFormID, toFormID int, stepIDs []int) error {
	if len(stepIDs) == 0 {
		return nil // a new form's step order is already empty
	}
	arg, err := db.JSONRows(stepIDs)
	if err != nil {
		return err
	}
	return s.q.CopySteps(ctx, dbq.CopyStepsParams{FromFormID: fromFormID, ToFormID: toFormID, StepIds: arg})
}

func (s *Service) SetStepArchived(ctx context.Context, formID, id int, archived bool) error {
	return s.q.SetStepArchived(ctx, dbq.SetStepArchivedParams{ID: id, FormID: formID, Archived: archived})
}

func (s *Service) SetFormTestOrder(ctx context.Context, id int, testOrder string) error {
	return s.q.SetFormTestOrder(ctx, dbq.SetFormTestOrderParams{ID: id, TestOrder: testOrder})
}

// SetFormSerialFormat saves a form's serial prefix and zero-padding width (#450).
func (s *Service) SetFormSerialFormat(ctx context.Context, id int, prefix string, pad int) error {
	return s.q.SetFormSerialFormat(ctx, dbq.SetFormSerialFormatParams{ID: id, SerialPrefix: prefix, SerialPad: pad})
}

// SetFormTypes saves a form's allowed record / instrument types; "" stores NULL (free text).
func (s *Service) SetFormTypes(ctx context.Context, id int, recordTypes, instrumentTypes string) error {
	return s.q.SetFormTypes(ctx, dbq.SetFormTypesParams{ID: id, RecordTypes: nullText(recordTypes),
		InstrumentTypes: nullText(instrumentTypes)})
}

// IsFormPart reports whether partID is an active FORM-category part.
func (s *Service) IsFormPart(ctx context.Context, partID int) (bool, error) {
	return s.q.IsFormPart(ctx, partID)
}

// InsertForm creates an empty form for partID, copying record / instrument types from sourceID (0 = none).
func (s *Service) InsertForm(ctx context.Context, partID, sourceID int) (int, error) {
	return s.q.InsertForm(ctx, dbq.InsertFormParams{PartNumberID: partID, SourceID: sourceID})
}

// ── Named queries (#250) ─────────────────────────────────────────────────────

type (
	NamedQueryInfo  = dbq.ListActiveNamedQueriesRow
	NamedQuery      = dbq.ListNamedQueriesRow
	NamedQueryInput = dbq.InsertNamedQueryParams
)

// ListActiveNamedQueries returns the active named queries (no SQL) by name.
func (s *Service) ListActiveNamedQueries(ctx context.Context) ([]NamedQueryInfo, error) {
	return s.q.ListActiveNamedQueries(ctx)
}

// ListNamedQueries returns every named query, active or not, by name.
func (s *Service) ListNamedQueries(ctx context.Context) ([]NamedQuery, error) {
	return s.q.ListNamedQueries(ctx)
}

// GetActiveNamedQuery returns an active named query's SQL and result type; sql.ErrNoRows when there is none.
func (s *Service) GetActiveNamedQuery(ctx context.Context, name string) (sqlText, resultType string, err error) {
	r, err := s.q.GetActiveNamedQuery(ctx, name)
	return r.Sql, r.ResultType, err
}

func (s *Service) InsertNamedQuery(ctx context.Context, q NamedQueryInput) (int, error) {
	return s.q.InsertNamedQuery(ctx, q)
}

// UpdateNamedQuery saves a named query; false = no such id.
func (s *Service) UpdateNamedQuery(ctx context.Context, id int, q NamedQueryInput) (bool, error) {
	n, err := s.q.UpdateNamedQuery(ctx, dbq.UpdateNamedQueryParams{ID: id, Name: q.Name, Description: q.Description,
		Sql: q.Sql, Params: q.Params, ResultType: q.ResultType, IsActive: q.IsActive})
	return n > 0, err
}

// ── Reports ──────────────────────────────────────────────────────────────────

// ListYieldRecords returns the form's active records in [from, to] (a zero bound is open; to covers its
// whole day) with whether any result failed.
func (s *Service) ListYieldRecords(ctx context.Context, formID int, from, to time.Time) ([]YieldRecord, error) {
	rows, err := s.q.ListYieldRecords(ctx, dbq.ListYieldRecordsParams{FormID: formID, FromDate: optDate(from), ToDate: optDate(to)})
	if err != nil {
		return nil, err
	}
	out := make([]YieldRecord, len(rows))
	for i, r := range rows {
		out[i] = YieldRecord{RecordDate: r.RecordDate, AnyFail: r.AnyFail}
	}
	return out, nil
}

// ListFailureModes returns each step's failure tally over the same date range, most failures first.
func (s *Service) ListFailureModes(ctx context.Context, formID int, from, to time.Time) ([]FailureMode, error) {
	return s.q.ListFailureModes(ctx, dbq.ListFailureModesParams{FormID: formID, FromDate: optDate(from), ToDate: optDate(to)})
}

// UnitRecordSummary is one active test record of a unit with its data-row pass/fail tallies.
type UnitRecordSummary struct {
	ID     int
	Date   *time.Time
	Type   string
	Passed int
	Failed int
}

// State rolls the tallies up to one word: Fail if any data row failed, else Pass if any passed,
// else Not evaluated.
func (u UnitRecordSummary) State() string {
	switch {
	case u.Failed > 0:
		return "Fail"
	case u.Passed > 0:
		return "Pass"
	}
	return "Not evaluated"
}

// UnitRecordSummary lists a unit's active test records, newest first.
func (s *Service) UnitRecordSummary(ctx context.Context, unitID int) ([]UnitRecordSummary, error) {
	rows, err := s.q.ListUnitRecordSummary(ctx, unitID)
	if err != nil {
		return nil, err
	}
	out := make([]UnitRecordSummary, len(rows))
	for i, r := range rows {
		out[i] = UnitRecordSummary{r.ID, r.RecordDate, r.RecordType, r.Passed, r.Failed}
	}
	return out, nil
}

// Due-date statuses (#447) and the fixed "due soon" window in days.
const (
	DueOverdue  = "overdue"
	DueSoon     = "soon"
	DueSoonDays = 30
)

// DueStatus classifies a due date against today: overdue, due within DueSoonDays, or "". Both are
// calendar dates at UTC midnight (what the DATE column scans to).
func DueStatus(due, today time.Time) string {
	switch days := int(due.Sub(today).Hours() / 24); {
	case days < 0:
		return DueOverdue
	case days <= DueSoonDays:
		return DueSoon
	}
	return ""
}

// Today is the current calendar date at UTC midnight, the form DueStatus compares against.
func Today() time.Time {
	n := time.Now()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

// DueUnit and UnitDue are rows of the due-date reads: the dashboard card and one unit's page.
type (
	DueUnit = dbq.ListDueUnitsRow
	UnitDue = dbq.ListUnitDueRow
)

// ListDueUnits returns up to limit units overdue or due within DueSoonDays, soonest first.
func (s *Service) ListDueUnits(ctx context.Context, limit int) ([]DueUnit, error) {
	return s.q.ListDueUnits(ctx, dbq.ListDueUnitsParams{Today: Today(), SoonDays: DueSoonDays, RowLimit: limit})
}

// ListUnitDue returns one unit's tracked due dates, one per recurring form, soonest first.
func (s *Service) ListUnitDue(ctx context.Context, unitID int) ([]UnitDue, error) {
	return s.q.ListUnitDue(ctx, unitID)
}

// SetFormRecurrence saves a form's default recurrence interval in days; nil = not recurring (#447).
func (s *Service) SetFormRecurrence(ctx context.Context, id int, days *int) error {
	return s.q.SetFormRecurrence(ctx, dbq.SetFormRecurrenceParams{ID: id, RecurrenceDays: days})
}
