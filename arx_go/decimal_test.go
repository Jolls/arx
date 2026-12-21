package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shopspring/decimal"


	"arx/internal/parts"
)

// d converts a test-table float literal to a decimal (shortest representation, so d(0.1) is 0.1).
func d(f float64) decimal.Decimal { return decimal.NewFromFloat(f) }

// dp is d as a pointer, for nullable decimal fields.
func dp(f float64) *decimal.Decimal { v := d(f); return &v }

func TestTemplatePrintf(t *testing.T) {
	cases := []struct {
		format string
		args   []any
		want   string
	}{
		{"%.2f", []any{decimal.RequireFromString("1.005")}, "1.01"}, // float64 would give 1.00
		{"%.4f", []any{decimal.RequireFromString("0.1").Mul(decimal.NewFromInt(3))}, "0.3000"},
		{"$%.2f", []any{dp(12.5)}, "$12.50"},
		{"%+.2f", []any{decimal.RequireFromString("2.5")}, "+2.50"},
		{"%+.2f", []any{decimal.RequireFromString("-2.5")}, "-2.50"},
		{"%g", []any{decimal.RequireFromString("0.125")}, "0.125"},
		{"%.5g", []any{decimal.RequireFromString("1234.5678")}, "1234.6"},
		{"%d / %.2f", []any{3, decimal.RequireFromString("1.5")}, "3 / 1.50"},
		{"%.1f%%", []any{12.34}, "12.3%"}, // non-decimal args pass through
		{"%-8.2f|", []any{decimal.RequireFromString("1.5")}, "1.50    |"},
		{"%+-8.2f|", []any{decimal.RequireFromString("1.5")}, "+1.50   |"},
	}
	for _, c := range cases {
		if got := templatePrintf(c.format, c.args...); got != c.want {
			t.Errorf("templatePrintf(%q, %v) = %q, want %q", c.format, c.args, got, c.want)
		}
	}
}

// The BOM-children endpoint's JSON is read by shared/tree.js, which calls .toFixed() on
// LineUnitCost/LineExtCost, so decimals must marshal as JSON numbers, not strings.
func TestDecimalMarshalsAsJSONNumber(t *testing.T) {
	b, err := json.Marshal(parts.BOMItem{Qty: d(2), LineUnitCost: d(0.1), LineExtCost: d(0.2)})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"Qty":2`, `"LineUnitCost":0.1`, `"LineExtCost":0.2`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("BOMItem JSON = %s, want it to contain %s", b, want)
		}
	}
}
