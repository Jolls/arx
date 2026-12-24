package records

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"arx/internal/dbq"
)

// TestForm is a form with its part's number/description (GetFormHeader). Revision counts releases
// (0 = never released, "Draft", #260); SerialPrefix/SerialPad shape the suggested serial (#450);
// RecurrenceDays nil = not recurring (#447).
type TestForm dbq.GetFormHeaderRow

// OrderedTestIDs parses TestOrder into a slice of integer step IDs.
func (f *TestForm) OrderedTestIDs() []int {
	return parseIDList(f.TestOrder)
}

// InstrumentTypeList splits InstrumentTypes into individual options for template rendering.
// Returns nil when InstrumentTypes is empty (caller shows a free-text input instead).
func (f TestForm) InstrumentTypeList() []string {
	if f.InstrumentTypes == "" {
		return nil
	}
	var out []string
	for _, t := range strings.Split(f.InstrumentTypes, ",") {
		if t = trim(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// InstrumentTypeOptions returns InstrumentTypeList plus the record's saved type when it isn't one of them,
// so saving the edit page doesn't blank a type the user never touched (#659).
func (f TestForm) InstrumentTypeOptions(saved string) []string {
	opts := f.InstrumentTypeList()
	if opts != nil && saved != "" && !slices.Contains(opts, saved) {
		opts = append(opts, saved)
	}
	return opts
}

// RecordTypeList splits RecordTypes into individual options for template rendering.
// Returns nil when RecordTypes is empty (caller shows a free-text input instead).
func (f TestForm) RecordTypeList() []string {
	if f.RecordTypes == "" {
		return nil
	}
	var out []string
	for _, t := range strings.Split(f.RecordTypes, ",") {
		if t = trim(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// OrderedTestIDs parses TestOrder into a slice of integer step IDs.
func (r *Record) OrderedTestIDs() []int {
	return parseIDList(r.TestOrder)
}

// FormRevLabel is the display label for the captured form revision: "" when unknown
// (nil — pre-#260 or legacy), "Draft" when captured against an unreleased form (0),
// or "Rev N" for a released revision (#260).
func (l Listed) FormRevLabel() string {
	if l.FormRevision == nil {
		return ""
	}
	if *l.FormRevision == 0 {
		return "Draft"
	}
	return "Rev " + strconv.Itoa(*l.FormRevision)
}

// TestStep is a row in the form_row table.
// Type is the heading level: 0 = data row, 1/2/3 = section heading.
type TestStep struct {
	ID            int
	FormID        int
	Parameter     string
	Specification string
	DefaultResult string
	HideFormula   string
	Type          int    // 0=data, 1=Heading1, 2=Heading2, 3=Heading3
	Archived      bool   // true = retired step; hidden from new records and live def view, kept on historical records that recorded a result
	SpecMin       string // acceptance window lower bound (VARCHAR in DB)
	SpecMax       string // acceptance window upper bound (VARCHAR in DB)
	PFType        string // evaluator type: 'range' or empty = range check

	// debug fields still needed for form-def authoring
	Category        string
	SheetName       string
	SpecUnits       string
	SpecNom         string
	InstrumentTypes string
	Format          string
	StepComment     string
	StepCreatedAt   *time.Time
	StepUpdatedAt   *time.Time
}

// ResultRow pairs a step definition with its recorded result for template rendering.
type ResultRow struct {
	Step             *TestStep
	Result           *TestResult // nil if no result recorded for this step
	Level            int         // mirrors Step.Type; 0=data, 1/2/3=heading
	HasDefault       bool        // the step has a default_result — edit view: the live resolver fills it in
	Hidden           bool        // hide_formula currently evaluates to hidden — edit view renders it display:none for live toggling
	QueryDescription string      // description of the named query backing this row's spec_nom, if any — edit view tooltip
}

// EffectiveParameter returns the result snapshot if available, else the step definition.
func (r ResultRow) EffectiveParameter() string {
	if r.Result != nil && r.Result.Parameter != "" {
		return r.Result.Parameter
	}
	if r.Step != nil {
		return r.Step.Parameter
	}
	return ""
}

// EffectiveSpec returns the result snapshot spec if available, else the step definition.
func (r ResultRow) EffectiveSpec() string {
	if r.Result != nil && r.Result.Specification != "" {
		return r.Result.Specification
	}
	if r.Step != nil {
		return r.Step.Specification
	}
	return ""
}

// RecordEvent is a row in the record_events table.
// Records state changes on a Record (locked, unlocked, archived, activated, etc.).
type RecordEvent struct {
	ID           int
	TestRecordID int
	EventType    string
	Username     string
	EventDate    *time.Time
	Comments     string
}

// RecordResultSnapshot is one captured result value within a Complete-event snapshot (#251).
// Stored in record_event_results, keyed to a record_events row.
type RecordResultSnapshot dbq.ListRecordEventResultsRow

// PF renders the snapshot's pass/fail as "PASS", "FAIL", or "" for templates.
func (s RecordResultSnapshot) PF() string {
	if s.PassFail == nil {
		return ""
	}
	if *s.PassFail {
		return "PASS"
	}
	return "FAIL"
}

// SnapshotDiffRow is a snapshot row annotated with how it changed vs. the prior snapshot:
// "added" (form_row_id absent from the prior snapshot), "changed" (value/pass-fail/comment
// differ), or "unchanged".
type SnapshotDiffRow struct {
	RecordResultSnapshot
	Status string
}

// ComputePassFail evaluates pass/fail for a result value against a step's (resolved) spec bounds.
// Returns nil if the result cannot be evaluated (empty, non-numeric, no bounds, or a bound that
// isn't a number — #468: an unevaluable bound must not silently pass).
// pf_type values:
//
//	"filled" — PASS if non-empty, nil (MISSING) if blank
//	"attach" — PASS if non-empty (an image has been pasted), nil (MISSING) if blank
//	"range"  — numeric range check against spec_min / spec_max (default)
func ComputePassFail(value string, step *TestStep) *bool {
	if step == nil {
		return nil
	}
	val := strings.TrimSpace(value)

	switch strings.ToLower(step.PFType) {
	case "comment":
		t := true
		return &t
	case "filled", "attach":
		if val == "" {
			return nil
		}
		t := true
		return &t
	default: // range
		if val == "" {
			return nil
		}
		hasMin := step.SpecMin != ""
		hasMax := step.SpecMax != ""
		if !hasMin && !hasMax {
			return nil
		}
		f, ok := DecimalNumber(val)
		if !ok {
			return nil
		}
		pass := true
		if hasMin {
			minV, ok := DecimalNumber(step.SpecMin)
			if !ok {
				return nil
			}
			pass = pass && f >= minV
		}
		if hasMax {
			maxV, ok := DecimalNumber(step.SpecMax)
			if !ok {
				return nil
			}
			pass = pass && f <= maxV
		}
		return &pass
	}
}

// decimalNumberRE is a plain decimal number, optionally signed and with an exponent — what the edit page's
// strictNum (static/records/app.js) accepts too, so the live badge and the saved P/F agree. ParseFloat alone
// would also take "NaN", "Inf" and hex floats.
var decimalNumberRE = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

// DecimalNumber parses a trimmed plain decimal number.
func DecimalNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if !decimalNumberRE.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

// CalcPF returns "PASS", "FAIL", "MISSING", or "" for template rendering.
func (r ResultRow) CalcPF() string {
	if r.Level > 0 || r.Step == nil {
		return ""
	}
	val := strings.TrimSpace(r.EffectiveValue())
	pfType := strings.ToLower(r.Step.PFType)

	if pfType == "comment" {
		return "PASS"
	}

	// Show MISSING for filled/attach type with no value, or range type with bounds but no value
	if val == "" {
		if pfType == "filled" || pfType == "attach" {
			return "MISSING"
		}
		if r.Step.SpecMin != "" || r.Step.SpecMax != "" {
			return "MISSING"
		}
		return ""
	}

	pf := ComputePassFail(val, r.Step)
	if pf == nil {
		return ""
	}
	if *pf {
		return "PASS"
	}
	return "FAIL"
}

// ListOptions parses "List:opt1;opt2" spec_nom into individual options, trimmed as a saved result is.
// Returns nil if spec_nom is not a List: value.
func (s *TestStep) ListOptions() []string {
	if !strings.HasPrefix(s.SpecNom, "List:") {
		return nil
	}
	opts := strings.Split(strings.TrimPrefix(s.SpecNom, "List:"), ";")
	for i := range opts {
		opts[i] = strings.TrimSpace(opts[i])
	}
	return opts
}

// ListOptions returns the step's List: options plus the saved result when it isn't one of them, so
// saving the edit page doesn't blank a result the user never touched (#656).
func (r ResultRow) ListOptions() []string {
	opts := r.Step.ListOptions()
	if opts == nil || r.Result == nil {
		return opts
	}
	if saved := strings.TrimSpace(r.Result.Result); saved != "" && !slices.Contains(opts, saved) {
		opts = append(opts, saved)
	}
	return opts
}

// EffectiveValue returns the recorded result value, or the step default if none.
func (r ResultRow) EffectiveValue() string {
	if r.Result != nil && r.Result.Result != "" {
		return r.Result.Result
	}
	if r.Step != nil {
		return r.Step.DefaultResult
	}
	return ""
}

func parseIDList(s string) []int {
	if s == "" {
		return nil
	}
	var ids []int
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			tok := trim(s[start:i])
			if tok != "" {
				n := 0
				for _, c := range tok {
					if c >= '0' && c <= '9' {
						n = n*10 + int(c-'0')
					} else {
						n = 0
						break
					}
				}
				if n > 0 {
					ids = append(ids, n)
				}
			}
			start = i + 1
		}
	}
	return ids
}

func trim(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}
