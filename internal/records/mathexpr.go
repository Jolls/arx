package records

import (
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
)

// evalMath evaluates an arithmetic expression: numbers, + - * /, parentheses, unary +/-, and calls to
// the functions in mathFuncs (#95, #132, #468). Its grammar is what stored formulas were written against
// and must not change: a number is digits with at most one '.', never a leading '.', no exponent, '_' or
// hex prefix; whitespace is space, tab, CR and LF (TestEvalMath pins it). ok is false for invalid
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

// formatMathResult renders an evalMath result the way the edit page always has
// (String(parseFloat(result.toFixed(10))) in JS): rounded to 10 decimals, no trailing zeros.
func formatMathResult(v float64) string {
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 10, 64), 64)
	if r == 0 {
		r = 0 // normalize -0
	}
	return strconv.FormatFloat(r, 'f', -1, 64)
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

func (p *mathParser) skipSpace() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\n' || p.s[p.i] == '\r') {
		p.i++
	}
}

// peek returns the current byte, or 0 at end of input.
func (p *mathParser) peek() byte {
	if p.i < len(p.s) {
		return p.s[p.i]
	}
	return 0
}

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

func (p *mathParser) unary() (float64, error) {
	p.skipSpace()
	switch p.peek() {
	case '-':
		p.i++
		v, err := p.unary()
		return -v, err
	case '+':
		p.i++
		return p.unary()
	}
	return p.atom()
}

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
