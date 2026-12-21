package records

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Step expression engine (#468): the one place that decides what a test step's definition fields resolve
// to on a record. Save, view, print, resync, the lock snapshot and the definition view all go through it.
//
// Column rules:
//
//	Parameter, Specification   tokens, incl. self {nom}/{min}/{max}/{units}; headings too
//	spec_units                 tokens
//	spec_nom                   tokens; "=" math; "query:" (picker, first row = nominal); "List:" (picker)
//	spec_min / spec_max        tokens + {nom}/{units}; "=" math; "query:" (first row value)
//	default_result             tokens; "=" math; an unfilled {id} means no default
//	hide                       tokens; an unfilled {id} reads as ""
//
// Tokens: {id} = that step's result, falling back to its resolved nominal; {record.X}; {form.X}.
// Nothing runs a query here: query values come in through StepCtx.queries (run by the caller outside any
// tx) or, when that has no entry, from the evaluated values the last save stored (StepCtx.stored).

// stepToken matches every token a step field may hold.
var stepToken = regexp.MustCompile(`\{(\d+|record\.\w+|form\.\w+|nom|min|max|units)\}`)

// StepEvals are a step's evaluated min/nom/max as stored on its result row by the last save ("" = none).
type StepEvals struct {
	Min string `json:"min"`
	Nom string `json:"nom"`
	Max string `json:"max"`
}

func (e StepEvals) get(field string) string {
	switch field {
	case "min":
		return e.Min
	case "nom":
		return e.Nom
	}
	return e.Max
}

// StepCtx is what a record gives its steps to resolve against.
type StepCtx struct {
	Record  *Record
	Form    *TestForm
	Values  map[int]string    // step id → result (every row on the record, "" when unfilled); nil = no record (definition view)
	Stored  map[int]StepEvals // step id → evaluated values stored by the last save
	Queries map[string]string // resolved query: spec → first-row value ("" = ran, no row); entries win over stored
	// RerunQueries (save, edit page) reports every needed query as pending even when a stored value exists,
	// so the caller runs it afresh; a query that then fails still falls back to the stored value.
	RerunQueries bool
}

// ResolvedStep is a step's definition with every resolvable token, math expression and query value applied.
// A field that can't fully resolve keeps its partially-resolved text.
type ResolvedStep struct {
	Parameter, Specification, SpecNom, SpecMin, SpecMax, SpecUnits, DefaultResult string
	Evals                                                                         StepEvals // fully resolved min/nom/max ("" = unresolved or blank) — what a save stores
	Hidden                                                                        bool
}

// fieldVal is one resolved field: ok when fully resolved to a value (no tokens, directives or math left).
type fieldVal struct {
	text string
	ok   bool
}

type StepResolver struct {
	c       StepCtx
	steps   map[int]*TestStep
	memo    map[int]*ResolvedStep
	noms    map[int]fieldVal
	busy    map[int]bool    // nominals being resolved — a cross-step cycle resolves to nothing
	pending map[string]bool // query specs needed but not yet run
}

// NewStepResolver resolves the given steps (keyed by id) lazily on demand. steps must not be mutated while
// the resolver is in use.
func NewStepResolver(steps map[int]*TestStep, c StepCtx) *StepResolver {
	return &StepResolver{c: c, steps: steps, memo: map[int]*ResolvedStep{}, noms: map[int]fieldVal{},
		busy: map[int]bool{}, pending: map[string]bool{}}
}

// pendingQueries lists the query specs resolution needed that neither StepCtx.queries nor stored values had.
func (r *StepResolver) PendingQueries() []string {
	out := make([]string, 0, len(r.pending))
	for q := range r.pending {
		out = append(out, q)
	}
	slices.Sort(out)
	return out
}

// Steps is the step set the resolver reads (not a copy).
func (r *StepResolver) Steps() map[int]*TestStep { return r.steps }

// Stored is the context's stored evaluated values (not a copy).
func (r *StepResolver) Stored() map[int]StepEvals { return r.c.Stored }

// step resolves one step; nil when the id isn't in the step set.
func (r *StepResolver) Step(id int) *ResolvedStep {
	if rs := r.memo[id]; rs != nil {
		return rs
	}
	s := r.steps[id]
	if s == nil {
		return nil
	}
	units := r.subst(s.SpecUnits, idNominal, nil)
	nomUnits := func(name string) (string, bool) {
		switch name {
		case "units":
			return units, true
		case "nom":
			v := r.nominal(id)
			return v.text, v.ok
		}
		return "", false
	}
	minV := r.evalField(id, "min", s.SpecMin, nomUnits)
	maxV := r.evalField(id, "max", s.SpecMax, nomUnits)
	all := func(name string) (string, bool) {
		switch name {
		case "min":
			return minV.text, minV.ok
		case "max":
			return maxV.text, maxV.ok
		}
		return nomUnits(name)
	}

	rs := &ResolvedStep{
		Parameter:     r.subst(s.Parameter, idNominal, all),
		Specification: r.subst(s.Specification, idNominal, all),
		SpecMin:       minV.text,
		SpecMax:       maxV.text,
		SpecUnits:     units,
		DefaultResult: r.defaultResult(s.DefaultResult, all),
		Hidden:        hideFormulaHides(r.subst(s.HideFormula, idHide, nil)),
	}
	if nom := strings.TrimSpace(s.SpecNom); isPickerSpec(nom) {
		// The picker directive, with its params resolved. Its nominal is only resolved when something
		// asks for {nom}, so a plain picker never needs its query run on save.
		rs.SpecNom = r.subst(nom, idNominal, onlyUnits(units))
	} else {
		rs.SpecNom = r.nominal(id).text
	}
	if v, ok := r.noms[id]; ok && v.ok {
		rs.Evals.Nom = v.text
	}
	if minV.ok {
		rs.Evals.Min = minV.text
	}
	if maxV.ok {
		rs.Evals.Max = maxV.text
	}
	r.memo[id] = rs
	return rs
}

// passFail evaluates a value against a resolved step's bounds (nil for an empty value).
func (rs *ResolvedStep) PassFail(value, pfType string) *bool {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return ComputePassFail(value, &TestStep{PFType: pfType, SpecMin: rs.SpecMin, SpecMax: rs.SpecMax})
}

func isPickerSpec(s string) bool {
	return strings.HasPrefix(s, "query:") || strings.HasPrefix(s, "List:")
}

func onlyUnits(units string) func(string) (string, bool) {
	return func(name string) (string, bool) { return units, name == "units" }
}

// nominal resolves a step's spec_nom to its value (memoized). A List: picker has no nominal; a query:
// nominal is the query's first row.
func (r *StepResolver) nominal(id int) fieldVal {
	if v, ok := r.noms[id]; ok {
		return v
	}
	s := r.steps[id]
	if s == nil || r.busy[id] {
		return fieldVal{}
	}
	if strings.HasPrefix(strings.TrimSpace(s.SpecNom), "List:") {
		r.noms[id] = fieldVal{}
		return fieldVal{}
	}
	r.busy[id] = true
	v := r.evalField(id, "nom", s.SpecNom, onlyUnits(r.subst(s.SpecUnits, idNominal, nil)))
	delete(r.busy, id)
	r.noms[id] = v
	return v
}

// evalField resolves a spec_min/nom/max value: tokens, then a query: directive or "=" math.
func (r *StepResolver) evalField(id int, field, raw string, self func(string) (string, bool)) fieldVal {
	t := strings.TrimSpace(r.subst(raw, idNominal, self))
	switch {
	case strings.HasPrefix(t, "query:"):
		if stepToken.MatchString(t) {
			return fieldVal{text: t}
		}
		if v, ran := r.c.Queries[t]; ran {
			return fieldVal{text: orText(v, t), ok: v != ""}
		}
		if r.c.RerunQueries {
			r.pending[t] = true
		}
		// Not run (or it failed): the last save's value stands in.
		if v := r.c.Stored[id].get(field); v != "" {
			return fieldVal{text: v, ok: true}
		}
		r.pending[t] = true
		return fieldVal{text: t}
	case strings.HasPrefix(t, "="):
		if v, ok := mathField(t); ok {
			return fieldVal{text: v, ok: true}
		}
		return fieldVal{text: t}
	}
	return fieldVal{text: t, ok: !stepToken.MatchString(t)}
}

func orText(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

// defaultResult resolves default_result: plain text as-is, a leading "=" evaluated as math (#132). Any
// unresolved token (e.g. an unfilled {id}) or invalid math means no default.
func (r *StepResolver) defaultResult(raw string, self func(string) (string, bool)) string {
	d := r.subst(raw, idDefault, self)
	t := strings.TrimSpace(d)
	switch {
	case strings.HasPrefix(t, "="):
		v, _ := mathField(t)
		return v
	case stepToken.MatchString(t):
		return ""
	}
	return d
}

// mathField evaluates an "=" value t: ok when it has no unresolved token and its math is valid.
func mathField(t string) (string, bool) {
	if stepToken.MatchString(t) {
		return "", false
	}
	v, ok := evalMath(t[1:])
	if !ok {
		return "", false
	}
	return formatMathResult(v), true
}

// idMode is how an {id} token whose step has no result resolves.
type idMode int

const (
	idNominal idMode = iota // fall back to that step's resolved nominal
	idDefault               // stay unresolved (no default from nominals)
	idHide                  // read as "" when the step is on the record, as the edit page shows it
)

// subst replaces tokens in s. self supplies {nom}/{min}/{max}/{units} (nil = leave them). Unresolvable
// tokens are left as-is.
func (r *StepResolver) subst(s string, mode idMode, self func(string) (string, bool)) string {
	if !strings.Contains(s, "{") {
		return s
	}
	return stepToken.ReplaceAllStringFunc(s, func(m string) string {
		inner := m[1 : len(m)-1]
		switch {
		case strings.HasPrefix(inner, "record."):
			return recordToken(inner, r.c.Record, m)
		case strings.HasPrefix(inner, "form."):
			return formToken(inner, r.c.Form, m)
		case inner == "nom" || inner == "min" || inner == "max" || inner == "units":
			if self != nil {
				if v, ok := self(inner); ok {
					return v
				}
			}
			return m
		}
		id, _ := strconv.Atoi(inner)
		v, onRecord := r.c.Values[id]
		if v != "" {
			return v
		}
		switch mode {
		case idHide:
			if onRecord {
				return ""
			}
		case idNominal:
			if n := r.nominal(id); n.ok {
				return n.text
			}
		}
		return m
	})
}

// recordToken resolves a {record.X} token; m (the token itself) when unknown or there's no record.
//   - {record.type}      → record's Type (record_type field)
//   - {record.pn}        → record's unit-under-test part number (subject_part_number)
//   - {record.sn}        → record's serial number
//   - {record.pndesc}    → record's unit-under-test description (subject_pn_description / description)
//   - {record.date}      → record's test date (MM/DD/YYYY) — date only, safe for SQL format 101
//   - {record.datetime}  → record's test date + time (MM/DD/YYYY H:MM AM/PM)
func recordToken(inner string, record *Record, m string) string {
	if record == nil {
		return m
	}
	switch inner {
	case "record.type":
		return record.RecordType
	case "record.pn":
		return record.SubjectPartNumber
	case "record.sn":
		return record.SerialNumber
	case "record.pndesc":
		return record.SubjectPnDescription
	case "record.date":
		if record.RecordDate != nil {
			return record.RecordDate.Format("01/02/2006")
		}
		return ""
	case "record.datetime":
		if record.RecordDate != nil {
			return record.RecordDate.Format("01/02/2006 3:04 PM")
		}
		return ""
	}
	return m
}

// formToken resolves a {form.X} token; m when unknown or there's no form.
func formToken(inner string, form *TestForm, m string) string {
	if form == nil {
		return m
	}
	switch inner {
	case "form.id":
		return strconv.Itoa(form.ID)
	case "form.pnid":
		return strconv.Itoa(form.PartNumberID)
	case "form.pn":
		return form.PartNumber
	}
	return m
}

// hideFormulaHides reports whether an already-resolved hide formula hides its step:
//
//	""  or  "SHOW"   → visible
//	"HIDE"           → hidden
//	"lhs=rhs"        → hidden when equal (case-insensitive, trimmed)
//	"lhs!=rhs"       → hidden when not equal
//
// Anything else shows. An unresolved token compares as its own text, so "=" never matches it.
func hideFormulaHides(resolved string) bool {
	resolved = strings.TrimSpace(resolved)
	switch {
	case resolved == "" || strings.EqualFold(resolved, "SHOW"):
		return false
	case strings.EqualFold(resolved, "HIDE"):
		return true
	}
	// Check != before = to avoid splitting on the = within !=.
	if before, after, ok := strings.Cut(resolved, "!="); ok {
		return !strings.EqualFold(strings.TrimSpace(before), strings.TrimSpace(after))
	}
	if before, after, ok := strings.Cut(resolved, "="); ok {
		return strings.EqualFold(strings.TrimSpace(before), strings.TrimSpace(after))
	}
	return false
}

// RecordStepSet is the step set a saved record resolves over: the live definition (so an {id} can fall
// back to a step that isn't on the record), overridden by the record's own frozen snapshot rows (#487).
func RecordStepSet(results map[int]*TestResult, liveSteps map[int]*TestStep) map[int]*TestStep {
	steps := make(map[int]*TestStep, len(liveSteps)+len(results))
	for id, s := range liveSteps {
		steps[id] = s
	}
	for id, res := range results {
		steps[id] = StepFromResult(id, res)
	}
	return steps
}

// RecordStepCtx is a saved record's resolution context: its own results and stored evaluated values.
func RecordStepCtx(results map[int]*TestResult, record *Record, form *TestForm) StepCtx {
	c := StepCtx{Record: record, Form: form, Values: map[int]string{}, Stored: map[int]StepEvals{}}
	for id, res := range results {
		c.Values[id] = res.Result
		c.Stored[id] = StepEvals{Min: res.EvalMin, Nom: res.EvalNom, Max: res.EvalMax}
	}
	return c
}

// ApplyResolved writes a resolved step onto a render row (whose Step is the row's own copy). Templates show
// the frozen result's parameter/specification when one exists, so those go onto a copy of the result too —
// the shared result map entry stays untouched.
func ApplyResolved(row *ResultRow, rs *ResolvedStep) {
	if rs == nil {
		return
	}
	s := row.Step
	s.Parameter, s.Specification, s.SpecNom = rs.Parameter, rs.Specification, rs.SpecNom
	s.SpecMin, s.SpecMax, s.SpecUnits, s.DefaultResult = rs.SpecMin, rs.SpecMax, rs.SpecUnits, rs.DefaultResult
	if row.Result != nil {
		res := *row.Result
		res.Parameter, res.Specification = rs.Parameter, rs.Specification
		row.Result = &res
	}
}

// StepLabel resolves a step's parameter for an aggregate page with no record (#473): its own
// {nom}/{min}/{max}/{units} and {form.X} resolve, a query: value from stored (the latest save's);
// {record.X} and {id} tokens stay as written.
func StepLabel(s *TestStep, stored StepEvals, form *TestForm) string {
	c := StepCtx{Form: form, Stored: map[int]StepEvals{s.ID: stored}}
	return NewStepResolver(map[int]*TestStep{s.ID: s}, c).Step(s.ID).Parameter
}

// StepWarning is a definition problem the editor flags on a field (#471).
type StepWarning struct {
	Field string `json:"field"`
	Msg   string `json:"msg"`
}

// stepFieldRule is what one definition column accepts (the help table in form_def_edit.html says the
// same): math/query = "=" math and query: directives may start the value; self = the self tokens it sees.
type stepFieldRule struct {
	field       string
	get         func(*TestStep) string
	math, query bool
	self        string
}

var stepFieldRules = []stepFieldRule{
	{"parameter", func(s *TestStep) string { return s.Parameter }, false, false, "nom min max units"},
	{"specification", func(s *TestStep) string { return s.Specification }, false, false, "nom min max units"},
	{"spec_units", func(s *TestStep) string { return s.SpecUnits }, false, false, ""},
	{"spec_nom", func(s *TestStep) string { return s.SpecNom }, true, true, "units"},
	{"spec_min", func(s *TestStep) string { return s.SpecMin }, true, true, "nom units"},
	{"spec_max", func(s *TestStep) string { return s.SpecMax }, true, true, "nom units"},
	{"default_result", func(s *TestStep) string { return s.DefaultResult }, true, false, "nom min max units"},
	{"hide", func(s *TestStep) string { return s.HideFormula }, false, false, ""},
}

var (
	anyToken     = regexp.MustCompile(`\{[^{}]*\}`)
	querySyntax  = regexp.MustCompile(`^query:(\w*)(?:\(([^)]*)\))?$`)
	recordTokens = map[string]bool{"record.type": true, "record.pn": true, "record.sn": true, "record.pndesc": true,
		"record.date": true, "record.datetime": true, "form.id": true, "form.pnid": true, "form.pn": true}
)

// LintStep flags definition values that won't do what they look like (#471): a query: or "=" in a column
// that doesn't run it, "=query:", malformed math or query syntax, unknown tokens, an {id} with no such step
// (ids nil = don't check), and a plain bound that isn't a number. Syntax only — nothing runs.
func LintStep(s *TestStep, ids map[int]bool) []StepWarning {
	var out []StepWarning
	for _, rule := range stepFieldRules {
		if s.Type > 0 && rule.field != "parameter" && rule.field != "hide" {
			continue // a heading only shows its parameter
		}
		v := strings.TrimSpace(rule.get(s))
		if v == "" {
			continue
		}
		for _, msg := range lintTokens(rule, v, ids) {
			out = append(out, StepWarning{rule.field, msg})
		}
		if msg := lintDirective(rule, v); msg != "" {
			out = append(out, StepWarning{rule.field, msg})
		}
	}
	return out
}

// lintTokens flags unknown tokens, an {id} with no such step (ids nil = don't check) and a self token the column doesn't see.
func lintTokens(rule stepFieldRule, v string, ids map[int]bool) []string {
	var out []string
	for _, tok := range anyToken.FindAllString(v, -1) {
		inner := tok[1 : len(tok)-1]
		id, err := strconv.Atoi(inner)
		switch {
		case err == nil:
			if ids != nil && !ids[id] {
				out = append(out, "No step "+tok+" on this form")
			}
		case recordTokens[inner]:
		case inner == "nom" || inner == "min" || inner == "max" || inner == "units":
			if !strings.Contains(" "+rule.self+" ", " "+inner+" ") {
				out = append(out, tok+" isn't available in "+rule.field)
			}
		default:
			out = append(out, "Unknown token "+tok)
		}
	}
	return out
}

// lintDirective flags a query:, List: or "=" the column doesn't run, malformed query or math syntax, and a plain bound that isn't a number ("" = fine).
func lintDirective(rule stepFieldRule, v string) string {
	switch {
	case strings.HasPrefix(strings.ReplaceAll(v, " ", ""), "=query:"):
		return "= math can't run a query; start the value with query: instead"
	case strings.Contains(v, "query:") && !rule.query:
		return "query: only runs in spec_nom, spec_min and spec_max"
	case strings.Contains(v, "query:") && !strings.HasPrefix(v, "query:"):
		return "query: must start the value"
	case strings.HasPrefix(v, "query:"):
		return lintQuerySyntax(v)
	case strings.HasPrefix(v, "List:") && rule.math && rule.field != "spec_nom":
		return "List: only works in spec_nom"
	case strings.HasPrefix(v, "=") && rule.field != "hide":
		if !rule.math {
			return "= math only works in spec_nom, spec_min, spec_max and default_result"
		} else if !mathParses(v[1:]) {
			return "Invalid math expression"
		}
	case rule.field == "spec_min" || rule.field == "spec_max":
		if _, ok := DecimalNumber(v); !ok && !anyToken.MatchString(v) {
			return "Not a number; P/F will be blank"
		}
	}
	return ""
}

// lintQuerySyntax checks query:name or query:name(@param=value, ...) — "" when well-formed.
func lintQuerySyntax(v string) string {
	m := querySyntax.FindStringSubmatch(v)
	switch {
	case m == nil:
		return "Malformed query: (missing closing parenthesis?)"
	case m[1] == "":
		return "Missing query name after query:"
	}
	var bad []string
	for p := range strings.SplitSeq(m[2], ",") {
		if p = strings.TrimSpace(p); p != "" && !strings.HasPrefix(p, "@") {
			bad = append(bad, "@"+strings.TrimSpace(strings.SplitN(p, "=", 2)[0]))
		}
	}
	if len(bad) > 0 {
		return "Params need @: " + strings.Join(bad, ", ")
	}
	return ""
}

// mathParses reports whether an "=" expression is valid math once its tokens hold numbers. Two sample values
// so an expression that only divides by zero for one of them still counts as valid.
func mathParses(expr string) bool {
	for _, sample := range []string{"1", "2.5"} {
		if _, ok := evalMath(anyToken.ReplaceAllString(expr, sample)); ok {
			return true
		}
	}
	return false
}

// StepFromResult builds a render step from a materialized snapshot row (#487). A saved record
// renders entirely from these — the live form_row is never consulted for a materialized row.
func StepFromResult(tid int, res *TestResult) *TestStep {
	return &TestStep{
		ID:            tid,
		Type:          res.Type,
		Parameter:     res.Parameter,
		Specification: res.Specification,
		SpecMin:       res.SpecMin,
		SpecNom:       res.SpecNom,
		SpecMax:       res.SpecMax,
		SpecUnits:     res.SpecUnits,
		PFType:        res.PfType,
		Format:        res.Format,
		HideFormula:   res.HideFormula,
		DefaultResult: res.DefaultResult,
	}
}
