package purchasing

import "testing"

func TestRFQBaseNumber(t *testing.T) {
	cases := []struct{ in, want string }{
		{"1050R1", "1050"},
		{"1050R2", "1050"},
		{"1050R10", "1050"}, // multi-digit suffix
		{"1050", "1050"},    // no suffix (already a bare PO number)
		{"1050R", "1050R"},  // 'R' without a number is not a suffix
		{"12R3R4", "12R3"},  // only the trailing R<n> is stripped
		{"", ""},
	}
	for _, c := range cases {
		if got := RFQBaseNumber(c.in); got != c.want {
			t.Errorf("RFQBaseNumber(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
