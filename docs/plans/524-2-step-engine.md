# #524 G2 — Step engine move into `internal/records` (B4#5, B4#10, B4#6 safe variant)

This plan is written against the tree **after G1**. Every `models.X` in today's code is `records.X` (inside package `records`, plain `X`), and `models.TestRecord` is `records.Record`.
- `rec.RecordType`, `SerialNumberPN`, `SerialNumber`, `SerialNumberDesc` and `RecordDate` below mean whatever field names G1 gives those five fields on the merged `records.Record`.
- `ResultRow` means the type G1 lands for `models.ResultRow`.

No behaviour change. No schema, no seed, no template edits, no CHANGELOG line of its own (the batch's single `### Changed` entry covers it).

## Exported API after G2 (G3–G5 assume these names)

All of these live in package `records`.

| Old (package main) | New |
|---|---|
| `stepEvals` | `StepEvals` (gets json tags in Step 4) |
| `stepCtx{record, form, values, stored, queries, rerunQueries}` | `StepCtx{Record *Record, Form *TestForm, Values map[int]string, Stored map[int]StepEvals, Queries map[string]string, RerunQueries bool}` |
| `resolvedStep` (fields unchanged) / `.passFail` | `ResolvedStep` / `.PassFail` |
| `stepResolver` / `.step` / `.pendingQueries` | `StepResolver` / `.Step` / `.PendingQueries` |
| `res.steps`, `res.c.stored` (read in record_view.go) | new accessors `(*StepResolver).Steps() map[int]*TestStep` and `(*StepResolver).Stored() map[int]StepEvals` |
| `newStepResolver` | `NewStepResolver` |
| `recordStepSet` / `recordStepCtx` / `applyResolved` | `RecordStepSet` / `RecordStepCtx` / `ApplyResolved` |
| `stepLabel` | `StepLabel` |
| `stepWarning` / `lintStep` | `StepWarning` / `LintStep` |
| `stepFromResult` (record_view.go) | `StepFromResult` (moves with `RecordStepSet`, its caller) |
| `historyPoint` / `buildTimeline` | `HistoryPoint` / `BuildTimeline` |
| `yieldBucket` (+ `FPYPct`) / `computeYieldBuckets` | `YieldBucket` / `ComputeYieldBuckets` |
| `yieldRecord` | deleted; the existing identical `records.YieldRecord` is used |
| `diffSnapshot` / `boolPtrEqual` | `DiffSnapshot` / `BoolPtrEqual` (record_write.go:457 also calls it) |

These stay unexported in `records`:
- stepexpr: `evalMath`, `formatMathResult`, `mathParses`, `mathField` (new), `stepToken`, `fieldVal`, `idMode` + consts, `subst`, `nominal`, `evalField`, `defaultResult`, `orText`, `onlyUnits`, `isPickerSpec`, `hideFormulaHides`, `recordToken`, `formToken`, `stepFieldRules`, `stepFieldRule` (new), `anyToken`, `querySyntax`, `recordTokens`, `lintQuerySyntax`, `lintTokens`/`lintDirective` (new), `StepEvals.get`.
- timeline and yield: `timelinePositions`, `addYieldRecord`.

These stay in `arx_go` because they are not in the issue's list, or need the Handler/HTTP: `runStepQueries`, `saveQueryValues`, `submittedValues`, `resultsUseQueries`, `stepQueryError`, `orderedResultIDs`, `stepVisibleOnRecord`, `stepAppliesToRecord`, `frozenRows`, `resolveRows`, `resolveReadOnlyRows`, and the `stepDefJSON` family.

Pass/fail: `ComputePassFail`/`DecimalNumber`/`CalcPF` are already moved by G1. `ResolvedStep.PassFail` moves with stepexpr. Nothing else.

Not in G2: naming `runStepQueries`' results (the tail of B4#10, which #524 does not list).

## Step 0 — characterization tests, in `arx_go` against current names (must pass before any move)

See Test plan §2 for exact contents. Add C1–C4 now. They move or get mechanical renames in later steps; their assertions never change.

Verify: `go test ./arx_go/` green.

## Step 1 — pure move (behaviour-identical)

New files are copies of the source text except for the package line, the `models.` prefix removal (G1) and the renames in the table. Comments are kept verbatim.

1. **`internal/records/mathexpr.go`**: all of `arx_go/mathexpr.go`, `package records`. Delete `arx_go/mathexpr.go`.
   **`internal/records/mathexpr_test.go`**: all of `arx_go/mathexpr_test.go` (with C4's additions). Delete the old file.
2. **`internal/records/stepexpr.go`**: all of `arx_go/stepexpr.go`, with these changes:
   - Apply the renames, including the `StepCtx` fields at every `r.c.X` use: `r.c.queries`, `r.c.rerunQueries`, `r.c.stored`, `r.c.record`, `r.c.form`, `r.c.values`.
   - `recordToken(inner string, record *Record, m string)` and `formToken(..., form *TestForm, ...)`.
   - `passFail` → `PassFail` calls `ComputePassFail(value, &TestStep{...})`. `lintStep` uses `DecimalNumber`.
   - Append `StepFromResult`, moved verbatim from `arx_go/record_view.go:85-102` with the doc comment. Delete it there.
   - Add after `PendingQueries`:
     ```go
     // Steps is the step set the resolver reads (not a copy).
     func (r *StepResolver) Steps() map[int]*TestStep { return r.steps }

     // Stored is the context's stored evaluated values (not a copy).
     func (r *StepResolver) Stored() map[int]StepEvals { return r.c.Stored }
     ```
   - Delete `arx_go/stepexpr.go`.
3. **`internal/records/stepexpr_test.go`**: all of `arx_go/stepexpr_test.go`, including C2 and C3.
   - Apply the renames: `stepCtx{record: …, values: …, stored: …, form: …}` → `StepCtx{Record:, Values:, Stored:, Form:}`, `c.values/queries/rerunQueries` → `c.Values/Queries/RerunQueries`, `.step(` → `.Step(`, `.passFail(` → `.PassFail(`, `.pendingQueries()` → `.PendingQueries()`.
   - `models.TestRecord{…}` → `Record{…}` (G1 field names).
   - Append `TestStepFromResult`, moved from `arx_go/helpers_tr_test.go:158-169`, calling `StepFromResult`. Delete it there and drop that file's now-unused imports, if any.
   - Delete `arx_go/stepexpr_test.go`.
   - **`pfString`**: also used by `arx_go/records_writes_integration_test.go:342-343`. Copy the 9-line function verbatim to the end of `records_writes_integration_test.go`. The copy in `internal/records/stepexpr_test.go` stays too.
4. **`internal/records/timeline.go`**: `historyPoint` (→ `HistoryPoint`), `buildTimeline` (→ `BuildTimeline`) and `timelinePositions`, from `arx_go/form_def.go:107-203`, with their comments. In `BuildTimeline`, `records.TimelineRow` → `TimelineRow`. Imports: `fmt`, `net/url`, `time`. Delete those lines from form_def.go.
   **`internal/records/timeline_test.go`**: all of `arx_go/records_timeline_test.go`, `package records`. Make these changes:
   - `records.TimelineRow` → `TimelineRow`
   - `historyPoint` → `HistoryPoint`
   - `buildTimeline(` → `BuildTimeline(`
   - drop the `arx/internal/records` import
   Delete the old file.
5. **`internal/records/yield.go`**: `yieldBucket` (→ `YieldBucket`), `FPYPct`, `addYieldRecord` and `computeYieldBuckets` (→ `ComputeYieldBuckets(records []YieldRecord, grouped bool) (total YieldBucket, monthly []YieldBucket)`), from `arx_go/records_yield.go:17-80`. Import `sort`. Do not copy `yieldRecord` (lines 10-15): use the existing `YieldRecord` in records.go:116, which has the same fields.
   **`internal/records/yield_test.go`**: both tests from `arx_go/records_yield_test.go`, with `yieldRecord` → `YieldRecord`, `yieldBucket` → `YieldBucket`, `computeYieldBuckets` → `ComputeYieldBuckets`. Delete the old file.
6. **`internal/records/diff.go`**: `diffSnapshot` (→ `DiffSnapshot`) and `boolPtrEqual` (→ `BoolPtrEqual`), from `arx_go/record_lifecycle.go:301-334`, with their comments. Delete them there.
   **`internal/records/diff_test.go`**: all of `arx_go/records_history_test.go`, with `models.` dropped and `diffSnapshot` → `DiffSnapshot`. Delete the old file.
7. **Call sites in `arx_go`** (add `"arx/internal/records"` and drop now-unused imports in each file):
   - `form_def.go`:
     - :51 → `records.NewStepResolver(stepsMap, records.StepCtx{Form: &form})`
     - :54 → `[]*records.ResolvedStep`
     - :61 → `res.Step(tid)`
     - :85 → `[]records.HistoryPoint`
     - :88 → `records.BuildTimeline(...)`
     - remove the `net/url` import (its only use moved)
   - `records_eval.go`:
     - :68-70 → `c := records.RecordStepCtx(...)`, `c.RerunQueries = true`, `submittedValues(c.Values, form)`
     - :75 → `records.RecordStepSet(...)`
     - :106 param `c records.StepCtx`
     - :107 `c.Queries`
     - :117 `c.Queries = queries`
     - :118 `records.NewStepResolver`
     - :120 `res.Step(id)`
     - :123 `res.PendingQueries()`
   - `steps_api.go`:
     - :92 `Warnings []records.StepWarning`
     - :136 `c := records.StepCtx{Values: map[int]string{}, Stored: map[int]records.StepEvals{}, RerunQueries: req.RunQueries}`
     - :138 `c.Stored[id] = records.StepEvals{Min: e.Min, Nom: e.Nom, Max: e.Max}`
     - :141 `c.Record = &records.Record{…G1 names…}`
     - :145 `c.Form = &records.TestForm{…}`
     - :158 `c.Values[id] = v`
     - :167/169/187 `c.Queries`
     - :172 `records.NewStepResolver`
     - :175 `res.Step(id)`
     - :183 `records.LintStep`
     - :195 `c *records.StepCtx`
     - :201 `c.Form = &f`
     - :227 `c.Record = &record`
     - :228 `records.RecordStepCtx`
     - :229 `c.Values, c.Stored = rc.Values, rc.Stored`
   - `record_view.go`:
     - :266 and :281 return `*records.StepResolver`
     - :282 `records.NewStepResolver(records.RecordStepSet(...), records.RecordStepCtx(...))`
     - :293/:308 `res.Step(tid)`
     - :297 `records.StepFromResult(tid, r)`
     - :322/:332 param `res *records.StepResolver`
     - :325 `records.ApplyResolved(&rows[i], res.Step(rows[i].Step.ID))`
     - :701 `range res.Steps()`
     - :704 `range res.Stored()`
     - :705 `records.StepEvals{}`
   - `record_write.go`:
     - :396 `records.RecordStepCtx`
     - :397 `sc.Queries, sc.RerunQueries`
     - :398 `sc.Values`
     - :399 and :732 `records.RecordStepSet`
     - :404 `sc.Values[id]`
     - :409 and :777 `records.NewStepResolver`
     - :410 `res.Step(id).PassFail(sc.Values[id], …)`
     - :451/:780 `res.Step(…)`
     - :457 `records.BoolPtrEqual`
     - :759 `records.RecordStepCtx`
     - :765/:775 `rc.Stored[tid]`
     - :783 `rs.PassFail(…)`
   - `record_lifecycle.go`:
     - :191 `records.NewStepResolver(records.RecordStepSet(...), records.RecordStepCtx(...))`
     - :197 `res.Step(...)`
     - :258 `records.DiffSnapshot`
   - `records_failure_modes.go:58-60`: `records.StepLabel(&records.TestStep{…}, records.StepEvals{Min: row.EvalMin, Nom: row.EvalNom, Max: row.EvalMax}, &form)`.
   - `reports.go:236-239`: `records.StepLabel(&records.TestStep{…}, records.StepEvals{…}, &records.TestForm{…})`.
   - `records_yield.go`:
     - delete lines 10-80
     - in the handler, delete the `var records []yieldRecord` loop (111-114) and call `total, monthly := records.ComputeYieldBuckets(rows, grouped)`
     - imports become `database/sql`, `net/http`, `arx/internal/records`
   - `templates_parse_test.go:168`: `records.YieldBucket{…}`.
   - `named_query.go:102` comment: `stepexpr.go` → `internal/records/stepexpr.go`.
   - Use the lines above to find each spot; line numbers are from today's tree and G1 shifts them.
8. Verify:
   - `go build ./... && go vet ./... && go test ./...` (repo root)
   - `go vet -tags integration ./arx_go/` (the integration files compile, including `pfString`)
   - `grep -rn "newStepResolver\|stepEvals\|historyPoint\|yieldBucket\|diffSnapshot\|evalMath" arx_go --include=*.go` returns nothing

## Step 2 — parity oracle (characterization, green trivially)

1. **`internal/records/mathexpr_oracle_test.go`**: a verbatim copy of `internal/records/mathexpr.go` as it stands after Step 1, in `package records`.
   - Rename `evalMath`→`oldEvalMath`, `mathParser`→`oldMathParser`, `mathFuncs`→`oldMathFuncs`, `unaryFunc`→`oldUnaryFunc`, `dateLikeRE`→`oldDateLikeRE`, `errMathSyntax`→`oldErrMathSyntax`.
   - Delete `formatMathResult` from the copy.
   - Header comment:
     `// oldEvalMath is a frozen copy of the pre-#524 recursive-descent evalMath: the parity oracle for mathexpr.go (TestEvalMathParity). Do not edit; delete only together with a deliberate grammar change.`
2. **`internal/records/mathexpr_parity_test.go`**: `TestEvalMathParity`, `FuzzEvalMathParity`, `sameMath`, `seedLiterals` and `mathParityEdges`, exactly as specified in Test plan §2 (C5).
3. Verify: `go test ./internal/records/ -run 'Parity'` green.

## Step 3 — mathexpr rewrite (B4#6 safe variant)

Replace the body of `internal/records/mathexpr.go` below `formatMathResult`, and the `evalMath` doc comment. `formatMathResult` is unchanged. Imports: `errors`, `math`, `regexp`, `slices`, `strconv`.

```go
// evalMath evaluates an arithmetic expression: numbers, + - * /, parentheses, unary +/-, and calls to
// the functions in mathFuncs (#95, #132, #468). Its grammar is what stored formulas were written against
// and must not change: a number is digits with at most one '.', never a leading '.', no exponent, '_' or
// hex prefix; whitespace is space, tab, CR and LF (mathexpr_oracle_test.go pins it). ok is false for invalid
// input or a non-finite result (division by zero, sqrt of a negative).
func evalMath(expr string) (float64, bool) {
	// Reject date-like strings (e.g. "12/29/2026") — slashes would be evaluated as division.
	if dateLikeRE.MatchString(expr) {
		return 0, false
	}
	p := mathParser{s: expr}
	v, err := p.binary(1)
	if err != nil {
		return 0, false
	}
	p.skipSpace()
	if p.i != len(p.s) || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

var (
	dateLikeRE = regexp.MustCompile(`^\s*\d{1,2}/\d{1,2}/\d{2,4}`)
	numRE      = regexp.MustCompile(`^[0-9]+(?:\.[0-9]*)?`)
	identRE    = regexp.MustCompile(`^[A-Za-z]+`)
)

var errMathSyntax = errors.New("invalid expression")

// mathFunc is a callable function taking minArgs..maxArgs arguments (maxArgs -1 = no limit).
type mathFunc struct {
	minArgs, maxArgs int
	fn               func(a []float64) float64
}

func unaryFunc(f func(float64) float64) mathFunc {
	return mathFunc{1, 1, func(a []float64) float64 { return f(a[0]) }}
}

var mathFuncs = map[string]mathFunc{
	"min": {2, -1, slices.Min[[]float64]},
	"max": {2, -1, slices.Max[[]float64]},
	"abs": unaryFunc(math.Abs),
	"mod": {2, 2, func(a []float64) float64 {
		r := math.Mod(a[0], a[1])
		if r != 0 && (r < 0) != (a[1] < 0) {
			r += a[1] // result takes the divisor's sign
		}
		return r
	}},
	// round(x) or round(x, digits); halves round up, as JS Math.round did.
	"round": {1, 2, func(a []float64) float64 {
		scale := 1.0
		if len(a) == 2 {
			scale = math.Pow(10, math.Trunc(a[1]))
		}
		return math.Floor(a[0]*scale+0.5) / scale
	}},
	"floor": unaryFunc(math.Floor),
	"ceil":  unaryFunc(math.Ceil),
	"sqrt":  unaryFunc(math.Sqrt),
	"pow":   {2, 2, func(a []float64) float64 { return math.Pow(a[0], a[1]) }},
}

// binPrec is each binary operator's precedence; higher binds tighter.
var binPrec = map[byte]int{'+': 1, '-': 1, '*': 2, '/': 2}

type mathParser struct {
	s string
	i int
}

// skipSpace and peek: unchanged from today.

// binary parses operands joined by operators of precedence >= minPrec, left-associative (precedence climbing).
func (p *mathParser) binary(minPrec int) (float64, error) {
	v, err := p.unary()
	for err == nil {
		p.skipSpace()
		op := p.peek()
		prec, isOp := binPrec[op]
		if !isOp || prec < minPrec {
			break
		}
		p.i++
		var r float64
		if r, err = p.binary(prec + 1); err == nil {
			switch op {
			case '+':
				v += r
			case '-':
				v -= r
			case '*':
				v *= r
			default:
				v /= r
			}
		}
	}
	return v, err
}

// unary: unchanged from today.

// accept skips spaces and consumes c if it is next.
func (p *mathParser) accept(c byte) bool {
	p.skipSpace()
	if p.peek() != c {
		return false
	}
	p.i++
	return true
}

func (p *mathParser) atom() (float64, error) {
	if p.accept('(') {
		v, err := p.binary(1)
		if err != nil {
			return 0, err
		}
		if !p.accept(')') {
			return 0, errMathSyntax
		}
		return v, nil
	}
	rest := p.s[p.i:] // accept skipped the spaces
	if num := numRE.FindString(rest); num != "" {
		p.i += len(num)
		return strconv.ParseFloat(num, 64)
	}
	name := identRE.FindString(rest)
	f, known := mathFuncs[name]
	p.i += len(name)
	if !known || !p.accept('(') {
		return 0, errMathSyntax
	}
	args, err := p.args()
	if err != nil {
		return 0, err
	}
	if !p.accept(')') || len(args) < f.minArgs || (f.maxArgs >= 0 && len(args) > f.maxArgs) {
		return 0, errMathSyntax
	}
	return f.fn(args), nil
}

func (p *mathParser) args() ([]float64, error) {
	p.skipSpace()
	if p.peek() == ')' {
		return nil, nil
	}
	var args []float64
	for {
		v, err := p.binary(1)
		if err != nil {
			return nil, err
		}
		args = append(args, v)
		if !p.accept(',') {
			return args, nil
		}
	}
}
```

Delete `expression` and `term`. In `internal/records/mathexpr_test.go`, replace the `TestEvalMath` doc comment (the stale app.js reference) with:
`// TestEvalMath pins the grammar stored formulas rely on (#468): what parses, what it computes, and the 10-decimal formatting.`

Verify: `go test ./internal/records/` green, with `TestEvalMath`, `TestEvalMathParity` and the `FuzzEvalMathParity` seeds all passing. If `slices.Min[[]float64]` fails to compile, stop and ask; do not substitute a hand loop without checking `-0`/NaN parity.

## Step 4 — stepexpr simplifications (B4#10 a–d)

All of these are in `internal/records/stepexpr.go` unless a file is named.

- **(a) Rule table carries the getter.** Replace the anonymous struct with:
  ```go
  // stepFieldRule is what one definition column accepts (the help table in form_def_edit.html says the
  // same): math/query = "=" math and query: directives may start the value; self = the self tokens it sees.
  type stepFieldRule struct {
  	field       string
  	get         func(*TestStep) string
  	math, query bool
  	self        string
  }
  ```
  `stepFieldRules = []stepFieldRule{…}` keeps today's 8 rows in today's order. Each gets `get: func(s *TestStep) string { return s.<Col> }`, where `<Col>` is `Parameter`, `Specification`, `SpecUnits`, `SpecNom`, `SpecMin`, `SpecMax`, `DefaultResult`, `HideFormula` respectively. Delete `stepFieldValue`.
- **(b) One `mathField`.** Add:
  ```go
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
  ```
  - `evalField`'s `"="` case becomes `if v, ok := mathField(t); ok { return fieldVal{text: v, ok: true} }; return fieldVal{text: t}`.
  - `defaultResult`'s body after `t := strings.TrimSpace(d)` becomes:
    ```go
    switch {
    case strings.HasPrefix(t, "="):
    	v, _ := mathField(t)
    	return v
    case stepToken.MatchString(t):
    	return ""
    }
    return d
    ```
  - Keep both doc comments.
- **(c) Split `LintStep`.**
  - `LintStep` keeps its doc comment and is the loop: heading skip, `v := strings.TrimSpace(rule.get(s))`, empty skip. Then it calls `for _, msg := range lintTokens(rule, v, ids) { out = append(out, StepWarning{rule.field, msg}) }` and `if msg := lintDirective(rule, v); msg != "" { out = append(out, StepWarning{rule.field, msg}) }`.
  - `lintTokens(rule stepFieldRule, v string, ids map[int]bool) []string` is today's token `for` loop, appending each message instead of calling `warn`. Doc comment: `// lintTokens flags unknown tokens, an {id} with no such step (ids nil = don't check) and a self token the column doesn't see.`
  - `lintDirective(rule stepFieldRule, v string) string` is today's directive `switch`, returning each message instead of calling `warn`. `lintQuerySyntax(v)` is returned directly. The `=` case returns the `!rule.math` message, else the `!mathParses` message. The function ends with `return ""`. Doc comment: `// lintDirective flags a query:, List: or "=" the column doesn't run, malformed query or math syntax, and a plain bound that isn't a number ("" = fine).`
  - Delete the `warn` closure.
- **(d) One `StepEvals` type with json tags.**
  - `type StepEvals struct { Min string \`json:"min"\`; Nom string \`json:"nom"\`; Max string \`json:"max"\` }` (one field per line, keep the doc comment).
  - `arx_go/steps_api.go`:
    - delete `stepEvalJSON` (:77-81)
    - `stepResolveRequest.Stored` and `stepPageCtx.Stored` become `map[int]records.StepEvals`
    - replace the :137-139 copy loop with `maps.Copy(c.Stored, req.Stored)`, and add the `maps` import
  - `arx_go/record_view.go:697-707`: `Stored: map[int]records.StepEvals{}`, and inside the loop `pageCtx.Stored[id] = e`.
  - `arx_go/record_write.go:455` and `:782`: `ev := records.ResultEvals(rs.Evals)`.
  - `arx_go/steps_api_test.go` (C1): `stepEvalJSON` → `records.StepEvals`.
  - Add R1 (Test plan §3).

Verify: `go build ./... && go vet ./... && go test ./...`, then the integration suite (below).

## Final verification (end of G2)

- `go build ./... && go vet ./... && go test ./...` from repo root.
- Integration suite on the local throwaway container (CLAUDE.md "Integration tests"; remap the port per the local port-override note if 55432 is reserved):
  1. `docker compose -f SQL/compose.yml up -d --wait db`
  2. `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration ./arx_go/...`
  3. `docker compose -f SQL/compose.yml down`
- `ls arx_go/stepexpr*.go arx_go/mathexpr*.go arx_go/records_timeline_test.go arx_go/records_history_test.go arx_go/records_yield_test.go` lists nothing.

## Test plan

### 1. Coverage audit (existing)

- mathexpr: `arx_go/mathexpr_test.go` `TestEvalMath`.
- stepexpr, in `arx_go/stepexpr_test.go`:
  - `TestResolveStep_MathBoundsFromNominal` (includes `passFail`)
  - `TestResolveStep_CrossStepBounds`, `TestResolveStep_Default`, `TestLintStep` (first warning only)
  - `TestResolveStep_QueryBounds`, `TestResolveStep_QueryNominalIsLazy`, `TestResolveStep_ListNominal`, `TestResolveStep_CrossStepCycle`
  - `TestResolveStep_TokensAndHeadings`, `TestResolveStep_Hide`
  - `TestApplyResolved` (`recordStepSet`/`recordStepCtx`), `TestStepLabel`
- `stepFromResult`: `arx_go/helpers_tr_test.go` `TestStepFromResult`.
- Pass/fail core: `arx_go/models/trmodels_test.go` `TestComputePassFail` (moved by G1).
- Timeline: `arx_go/records_timeline_test.go` `TestTimelinePositions`, `TestBuildTimeline`.
- Yield:
  - `arx_go/records_yield_test.go` `TestComputeYieldBuckets`, `TestYieldBucketFPYPct_ZeroTotal`
  - `arx_go/templates_parse_test.go` `TestYieldTemplateRenders`
- Diff: `arx_go/records_history_test.go`, the 7 `TestDiffSnapshot_*` tests.
- Integration:
  - `steps_api_integration_test.go`: `TestIntegration_StepsResolve_EditPageLive` (STEP_CTX round-trip, live bounds/default/hide/query) and `TestIntegration_StepsResolve_DefinitionPreview` (lint through the API)
  - `records_writes_integration_test.go`: `TestIntegration_RecordsWrites_SaveResultsEvaluatesBounds` (stored evals + P/F)
  - `forms_integration_test.go`: `TestIntegration_FormDef_RendersStepsAndArchivedToggle`, `TestIntegration_FormDef_ReleaseMarker` (def-page resolver + timeline)
  - `records_reads_integration_test.go`: `TestIntegration_RecordsReads_YieldAndFailureModesDateRange`, `TestIntegration_RecordsReads_FailureModesNullParameter`
- Gaps the change could break silently:
  - the JSON wire names (`stored` min/nom/max, `warnings` field/msg): the integration tests decode with the same Go types, so a tag typo round-trips unnoticed
  - which column each lint rule reads, for every column
  - lint warning order when a field has several warnings
  - the `mathField` edge branches
  - grammar corners of `evalMath` (`08`, `1.`, `1_0`, exponents, `\v`, date-likes)

### 2. Characterization tests (pass on unchanged code)

C1–C4 are written in Step 0 in `arx_go` against today's names. They survive the move with the mechanical renames listed in Steps 1/4, and their assertions never change. C5 is written in Step 2 inside `internal/records`; it is green trivially until Step 3, and Step 3 must keep it green. None knowingly locks in a bug.

- **C1 `TestStepJSONWireShape`**, new file `arx_go/steps_api_test.go` (package main; imports `encoding/json`, `strings`, `testing`):
  - `json.Marshal(stepPageCtx{Stored: map[int]stepEvalJSON{3: {Min: "1", Nom: "2", Max: "3"}}})` contains `"stored":{"3":{"min":"1","nom":"2","max":"3"}}`.
  - `json.Marshal(stepResolvedJSON{Warnings: []stepWarning{{Field: "spec_min", Msg: "m"}}})` contains `"warnings":[{"field":"spec_min","msg":"m"}]`.
  - `json.Unmarshal` of `{"stored":{"3":{"min":"1","nom":"2","max":"3"}}}` into `stepResolveRequest` gives `Stored[3] == {Min:"1",Nom:"2",Max:"3"}`.
  - Renames: Step 1 `stepWarning`→`records.StepWarning`; Step 4 `stepEvalJSON`→`records.StepEvals`.
- **C2 `TestLintStep_EachFieldInOrder`**, in `arx_go/stepexpr_test.go`, using `ids := map[int]bool{1: true}`.
  - Step `{Parameter: "{bad_p}", Specification: "{bad_s}", SpecUnits: "{bad_u}", SpecNom: "{bad_n}", SpecMin: "{bad_lo}", SpecMax: "={min}+", DefaultResult: "{bad_d}", HideFormula: "{bad_h}"}`. `lintStep` returns exactly, in order (`slices.Equal`):
    1. parameter: `Unknown token {bad_p}`
    2. specification: `Unknown token {bad_s}`
    3. spec_units: `Unknown token {bad_u}`
    4. spec_nom: `Unknown token {bad_n}`
    5. spec_min: `Unknown token {bad_lo}`
    6. spec_max: `{min} isn't available in spec_max`
    7. spec_max: `Invalid math expression`
    8. default_result: `Unknown token {bad_d}`
    9. hide: `Unknown token {bad_h}`
  - The same step with `Type: 1` gives exactly the parameter and hide entries.
  - This pins each rule's getter (B4#10a) and the token→directive order (B4#10c).
- **C3 `TestResolveStep_MathFields`**, in `arx_go/stepexpr_test.go`, using ctx `stepCtx{values: map[int]string{}}` and one resolver over these steps:

  | Step | Field value | Expected |
  |---|---|---|
  | 1 | `DefaultResult "=1/0"` | `""` |
  | 2 | `DefaultResult "  =2*3 "` | `"6"` |
  | 3 | `DefaultResult "{record.sn} x"` | `""` |
  | 4 | `DefaultResult " keep spaces "` | `" keep spaces "` (untrimmed) |
  | 5 | `SpecMax "=abc"` | `SpecMax "=abc"`, `Evals.Max ""` |
  | 6 | `SpecMax " =1+1 "` | `SpecMax "2"`, `Evals.Max "2"` |
  | 7 | `SpecMax "={99}*2"` | `SpecMax "={99}*2"`, `Evals.Max ""` |
  | 8 | `SpecNom "=sqrt(-1)"` | `SpecNom "=sqrt(-1)"`, `Evals.Nom ""` |

  This pins B4#10b.
- **C4: extend `TestEvalMath`** in `arx_go/mathexpr_test.go` (add the `strings` import). These pin the grammar independently of the oracle; all values were checked against today's parser.
  - Append to `ok`:
    `{"08","8"}, {"09","9"}, {"007.50","7.5"}, {"1.","1"}, {"1\n+\n2","3"}, {"\t3\r\n","3"}, {"min (1 , 2)","1"}, {"8/4/2","1"}, {"100/10/10","1"}, {"12/29","0.4137931034"}, {"2*-3","-6"}, {"1-2-3","-4"}, {"round(1.5, 0.9)","2"}`
  - Append to `bad`:
    `"1_0", "1e5", "0x10", "1\v+2", "Min(1,2)", "min(1,)", "8/4/22", " 1/2/26", "mod(1,0)", "0/0", "1/0-1/0", "pow(0,-1)", "2^3", "1,2", "abs()", "１", strings.Repeat("9", 400)`
- **C5 parity**, `internal/records/mathexpr_parity_test.go`:
  - `sameMath(t *testing.T, expr string)`: calls `t.Helper()`, then compares `evalMath(expr)` with `oldEvalMath(expr)`. It fails unless the two `ok` values are equal and, when ok, `math.Float64bits` of the two values are equal. Bit equality also catches `-0` vs `0`.
  - `mathParityEdges []string`, exactly:
    `"", " ", "1", "08", "09", "007.50", "1.", ".5", "1..2", "1.2.3", "1_0", "1e5", "1E5", "0x10", "1\n+\n2", "\t3\r\n", "1\v+2", "1\f+2", "-2*3", "2*-3", "--3", "+-+3", "-(-(2))", "((((1))))", "(1", "1)", "()", "1 2", "1+", "+", "-", "1-2-3", "8/4/2", "2*3+4", "2+3*4", "1+2*3-4/2", "2^3", "1,2", "abc", "e", "Min(1,2)", "min (1 , 2)", "min(1)", "min()", "min(1,)", "min(,1)", "max(1)", "max(3,1,2)", "min(0,-0)", "max(-0,0)", "max(min(1,2),abs(-3))", "abs()", "abs(1,2)", "abs(-2.5)", "mod(1)", "mod(1,2,3)", "mod(-7,3)", "mod(7,-3)", "mod(1,0)", "round()", "round(2.5)", "round(-2.5)", "round(1,2,3)", "round(1234,-2)", "round(1.5, 0.9)", "round(5.30*165/1000, 2)", "floor(1,2)", "floor(-1.5)", "ceil()", "ceil(1.2)", "sqrt(1,2)", "sqrt(16)", "sqrt(-1)", "sqrt(-1)*0", "pow(2)", "pow(1,2,3)", "pow(2,10)", "pow(0,-1)", "1/0", "-1/0", "0/0", "1/0-1/0", "-0", "-0*1", "0.1+0.2", "12/29/2026", " 1/2/26", "1/2/2026+1", "8/4/22", "100/10/10", "12/29", "{12}*2", "5mW", "query:x", "alert(1)", "１", "½", strings.Repeat("9", 400), strings.Repeat("(", 500) + "1" + strings.Repeat(")", 500)`
  - `seedLiterals(t) []string`:
    - Reads `../../SQL/seed_test_data.sql` with `os.ReadFile`; `t.Fatal` on error.
    - For each line (`strings.Lines`), scans bytes with an in-literal flag:
      - outside a literal, `--` ends the line
      - outside a literal, `'` opens a literal
      - inside a literal, `''` appends one `'` and skips a byte
      - inside a literal, `'` closes it and appends the literal to the result
      - any other byte inside a literal is kept
    - An unterminated literal at end of line is dropped.
  - `TestEvalMathParity`:
    1. `sameMath` on every edge.
    2. `sameMath` on every seed literal, raw.
    3. Every literal whose `strings.TrimSpace` starts with `=` is a formula: strip that `=`.
    4. Assert the formulas include exactly-equal `min(max({6102},4.75),5.25)` and `round({6102}*{6103}/1000,2)`. This guards against extraction silently finding nothing.
    5. For each formula, `sameMath` on it raw and with every `anyToken` match replaced by each of `"1", "2.5", "0", "-3", "08", ".5", "1_0"`.
  - `FuzzEvalMathParity(f *testing.F)`: `f.Add` each edge, then `f.Fuzz(sameMath)`. Plain `go test` runs only the seeds. `go test -fuzz=FuzzEvalMathParity ./internal/records/` is optional, for the human.
  - Why it is meaningful: before Step 3, old and new are the same code, so it passes trivially; that only proves the oracle copy and the extraction work. Step 3 replaces the parser while this test stays in place, and it must stay green across the rewrite. That is the acceptance criterion "old and new parsers give identical results/errors, including `08`, `.5` and `1_0`".

### 3. Red tests (fail today, pass after)

- **R1 `TestStepEvalsJSON`**, in `internal/records/stepexpr_test.go`, written just before Step 4.
  - Asserts: `json.Marshal(StepEvals{Min: "1", Nom: "2", Max: "3"})` == `{"min":"1","nom":"2","max":"3"}`, and `ResultEvals(StepEvals{Min: "1"}) == ResultEvals{Min: "1"}`. The second check confirms the conversion that replaces the field copies compiles and holds.
  - Fails today: there is no `records.StepEvals`. After Step 1 it still fails, because untagged fields marshal as `{"Min":"1",…}`. Step 4 (d) adds the tags.
- **R2: the moved suites** in `internal/records/{stepexpr,mathexpr,timeline,yield,diff}_test.go`. They fail to compile on today's tree (`undefined: NewStepResolver`, `BuildTimeline`, `ComputeYieldBuckets`, `DiffSnapshot`, `evalMath`) and pass after Step 1. This is the acceptance criterion "stepexpr, mathexpr, pass/fail, timeline, yield and diff live in `internal/records`, with their tests".
- The parity test is not red; it is C5 (see above).
- B4#10 a–c and B4#6 have no behaviour to make red. Characterization tests C2–C5 guard them.

### 4. Manual-only

- Record edit page (a form with `=` bounds, a `{id}` default and a hide formula, e.g. seed form 6001 on a Re-Test record):
  - typing updates bounds, defaults and hidden rows live
  - save stores P/F
  - Resync keeps the evaluated bounds
- Definition editor: a bad value (e.g. `=min(` in spec_max, `{record.serial}` in specification) shows its warning under the field on blur. Preview against the newest record fills tokens.
- Form definition page: the timeline dots, tooltips and release markers render as before.
- These pages show resolved step labels: the form yield page (monthly toggle), the failure modes page, and the reports dashboard "top failure modes".
- Completed-record history: the snapshot diff badges (added/changed) render.

No new seed data.

## Resolved decisions (2026-12-19)

- **Q1: (B). Delete the oracle once parity has passed.** This adds a **Step 5**, run after Step 4 is green:
  1. With Steps 3–4 in place and `TestEvalMathParity` green, write a throwaway test, or a temporary `t.Log` in the parity test, that prints `oldEvalMath(e)` (`ok` plus `formatMathResult(v)`) for every entry of `mathParityEdges`.
  2. Fold every edge that C4 doesn't already cover into `TestEvalMath` in `internal/records/mathexpr_test.go`, using the printed oracle results: `ok` entries go to the `ok` list with the formatted value, the rest to the `bad` list. Include at minimum `.5`, `1..2`, `1.2.3`, `1E5`, `1\f+2`, `--3`, `+-+3`, `min(0,-0)`, `max(-0,0)`, `-0`, `mod(-7,3)`, `mod(7,-3)`, `round(-2.5)`, `round(1234,-2)`, `sqrt(-1)*0`, `12/29/2026`, `1/2/2026+1`, `{12}*2`, `5mW` and the 500-deep paren nest. For `-0` vs `0`, add one assertion that `math.Signbit` of `evalMath("-0")` matches the oracle's.
  3. Delete `internal/records/mathexpr_oracle_test.go` and `internal/records/mathexpr_parity_test.go`, including `FuzzEvalMathParity`, `sameMath` and `seedLiterals`.
  4. Extend the `TestEvalMath` doc comment with: `// Grammar cases came from the pre-#524 parser (parity-checked against seed formulas in #524 before that oracle was removed).`
  5. Verify that `go test ./internal/records/` is green.
  - The PR test plan records that the parity test passed over every seed formula before the oracle was removed (acceptance criterion).
- G1's rename table (`docs/plans/524-1-records-types.md`) applies to every name in this plan: `records.Record` fields `PartID`/`SubjectPartNumber`/`SubjectPnDescription`, `records.ResultRow` = render row, `records.TestResult` = the dbq result alias, and `FormRowID`.

## Open questions (resolved above)

1. **Keep the parity oracle permanently?**
   - (A) Keep `mathexpr_oracle_test.go` permanently, marked frozen. Its cost is about 250 lines of test-only code, and it keeps fuzz parity available for any future mathexpr edit.
   - (B) Delete it in a last G2 step once parity has passed, and rely on C4's pinned grammar cases.
   - *Recommendation: A.* The criterion names a parity test, and C4 covers far fewer inputs than the seed corpus plus fuzz. The plan above assumes A.
