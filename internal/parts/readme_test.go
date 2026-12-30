package parts

import (
	"os"
	"regexp"
	"slices"
	"testing"
)

// The README's chart for choosing a category has one box per built-in category, and its table lists
// their settings, in order (#673).
func TestReadmeCategories(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)

	boxes := map[string]int{} // "CODE label" -> count
	for _, m := range regexp.MustCompile(`\["<b>([A-Z]+)</b><br/>([^"]+)"\]`).FindAllStringSubmatch(readme, -1) {
		boxes[m[1]+" "+m[2]]++
	}
	mark := func(on bool) string {
		if on {
			return "✓"
		}
		return ""
	}
	var wantRows []string
	for _, c := range DefaultCategories() {
		if n := boxes[c.Code+" "+c.Label]; n != 1 {
			t.Errorf("%s (%s) is in the chart %d times, want once", c.Code, c.Label, n)
		}
		delete(boxes, c.Code+" "+c.Label)
		row := "| `" + c.Code + "` | " + c.Label + " |"
		for _, on := range []bool{c.Purchased, c.BOM, c.Orders, c.Pricing, c.MfgParts, c.Suppliers, c.Inventory} {
			row += " " + mark(on) + " |"
		}
		wantRows = append(wantRows, row)
	}
	if len(boxes) != 0 {
		t.Errorf("chart boxes that are not built-in categories: %v", boxes)
	}
	if rows := regexp.MustCompile("(?m)^\\| `[A-Z]+` \\|.*\\|$").FindAllString(readme, -1); !slices.Equal(rows, wantRows) {
		t.Errorf("settings table = %q, want %q", rows, wantRows)
	}
}
