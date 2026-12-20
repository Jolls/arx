package records

import (
	"math"
	"strings"
	"testing"
)

// TestEvalMath pins the grammar stored formulas rely on (#468): what parses, what it computes, and the 10-decimal formatting.
// Grammar cases came from the pre-#524 parser (parity-checked against seed formulas in #524 before that oracle was removed).
func TestEvalMath(t *testing.T) {
	ok := []struct {
		expr string
		want string
	}{
		{"1+2*3", "7"},
		{"(1+2)*3", "9"},
		{" 10 / 4 ", "2.5"},
		{"-3+5", "2"},
		{"--3", "3"},
		{"+4", "4"},
		{"5*0.9", "4.5"},
		{"5*1.1", "5.5"},
		{"0.1+0.2", "0.3"}, // 10-decimal rounding hides float noise
		{"min(3, 1, 2)", "1"},
		{"max(3, 1, 2)", "3"},
		{"abs(-2.5)", "2.5"},
		{"mod(7, 3)", "1"},
		{"mod(-7, 3)", "2"}, // divisor's sign
		{"mod(7, -3)", "-2"},
		{"round(2.5)", "3"},
		{"round(-2.5)", "-2"}, // JS Math.round: halves round up
		{"round(5.30*165/1000, 2)", "0.87"},
		{"round(1.005, 1)", "1"},
		{"round(1234, -2)", "1200"},
		{"floor(-1.5)", "-2"},
		{"ceil(1.2)", "2"},
		{"sqrt(16)", "4"},
		{"pow(2, 10)", "1024"},
		{"min(4.5, max(1, 2))", "2"},
		{"-0*1", "0"},
		{"08", "8"}, {"09", "9"}, {"007.50", "7.5"}, {"1.", "1"}, {"1\n+\n2", "3"}, {"\t3\r\n", "3"},
		{"min (1 , 2)", "1"}, {"8/4/2", "1"}, {"100/10/10", "1"}, {"12/29", "0.4137931034"}, {"2*-3", "-6"},
		{"1-2-3", "-4"}, {"round(1.5, 0.9)", "2"},
		{"1", "1"}, {"-2*3", "-6"}, {"+-+3", "-3"}, {"-(-(2))", "2"}, {"((((1))))", "1"}, {"2*3+4", "10"},
		{"2+3*4", "14"}, {"1+2*3-4/2", "5"}, {"max(3,1,2)", "3"}, {"min(0,-0)", "0"}, {"max(-0,0)", "0"},
		{"max(min(1,2),abs(-3))", "3"}, {"-0", "0"}, {strings.Repeat("(", 500) + "1" + strings.Repeat(")", 500), "1"},
	}
	for _, c := range ok {
		v, good := evalMath(c.expr)
		if !good {
			t.Errorf("evalMath(%q) failed, want %s", c.expr, c.want)
			continue
		}
		if got := formatMathResult(v); got != c.want {
			t.Errorf("evalMath(%q) = %s, want %s", c.expr, got, c.want)
		}
	}

	bad := []string{
		"", "1+", "(1", "1)", "1 2", ".5", "1.2.3", "abc", "alert(1)", "min(1)", "abs(1,2)", "pow(2)", "round(1,2,3)",
		"max()", "1/0", "sqrt(-1)", "12/29/2026", "{12}*2", "5mW", "query:x",
		"1_0", "1e5", "0x10", "1\v+2", "Min(1,2)", "min(1,)", "8/4/22", " 1/2/26", "mod(1,0)", "0/0", "1/0-1/0",
		"pow(0,-1)", "2^3", "1,2", "abs()", "１", strings.Repeat("9", 400),
		" ", "1..2", "1E5", "1\f+2", "()", "+", "-", "e", "min()", "min(,1)", "max(1)", "mod(1)", "mod(1,2,3)", "round()",
		"floor(1,2)", "ceil()", "sqrt(1,2)", "pow(1,2,3)", "sqrt(-1)*0", "-1/0", "1/2/2026+1", "½",
	}
	for _, expr := range bad {
		if v, good := evalMath(expr); good {
			t.Errorf("evalMath(%q) = %v, want failure", expr, v)
		}
	}
	// -0 survives evaluation (formatMathResult normalizes it); min/max order signed zeros as the old parser did.
	for expr, neg := range map[string]bool{"-0": true, "min(0,-0)": true, "max(-0,0)": false} {
		if v, _ := evalMath(expr); math.Signbit(v) != neg {
			t.Errorf("evalMath(%q) signbit = %v, want %v", expr, math.Signbit(v), neg)
		}
	}
}
