package main

import (
	"net/url"
	"testing"

	"github.com/shopspring/decimal"

	"arx/internal/purchasing"
)

type parsedPol struct {
	Blank bool
	Line  purchasing.POLine
}

// parsePolLines adapts the PO line-form parser to a key → line map so the
// cases below pin its behavior independent of its shape (#577).
func parsePolLines(form url.Values, prefix string) map[string]parsedPol {
	out := map[string]parsedPol{}
	for _, l := range poLinesFromForm(form, prefix) {
		out[l.Key] = parsedPol{l.Blank, l.POLine}
	}
	return out
}

func TestPolLinesFromFormCharacterization(t *testing.T) {
	ptr := func(n int) *int { return &n }
	dec := decimal.RequireFromString
	type want struct {
		blank  bool
		item   int
		pn     string
		rev    string
		desc   string
		vpn    string
		qty    decimal.Decimal
		cost   decimal.Decimal
		partID *int
	}
	check := func(t *testing.T, got map[string]parsedPol, key string, w want) {
		t.Helper()
		g, ok := got[key]
		if !ok {
			t.Fatalf("no entry for key %q (got %v)", key, got)
		}
		l := g.Line
		if g.Blank != w.blank || l.LineNumber != w.item || l.PartNumberSnapshot != w.pn || l.RevisionSnapshot != w.rev ||
			l.Description != w.desc || l.VendorPartNumber != w.vpn || !l.Qty.Equal(w.qty) || !l.UnitCost.Equal(w.cost) {
			t.Errorf("key %q = blank %v %+v, want %+v", key, g.Blank, l, w)
		}
		switch {
		case w.partID == nil && l.PartID != nil:
			t.Errorf("key %q PartID = %d, want nil", key, *l.PartID)
		case w.partID != nil && (l.PartID == nil || *l.PartID != *w.partID):
			t.Errorf("key %q PartID = %v, want %d", key, l.PartID, *w.partID)
		}
	}
	zero := decimal.Zero
	fields := func(key string, item, pn, rev, desc, vpn, qty, cost, pnid string) url.Values {
		p := "pol[" + key + "]"
		return url.Values{p + "[POLItem]": {item}, p + "[POLPNPartNumber]": {pn}, p + "[POLRev]": {rev}, p + "[POLDesc]": {desc},
			p + "[VendorPN]": {vpn}, p + "[POLQty]": {qty}, p + "[POLCost]": {cost}, p + "[POLPNID]": {pnid}}
	}

	t.Run("all_fields_trimmed", func(t *testing.T) {
		got := parsePolLines(fields("7", " 2 ", " PN-1 ", " B ", " desc ", " V-9 ", "  5  ", " 1.25 ", " 42 "), "pol")
		check(t, got, "7", want{false, 2, "PN-1", "B", "desc", "V-9", dec("5"), dec("1.25"), ptr(42)})
	})
	t.Run("all_empty_is_blank", func(t *testing.T) {
		check(t, parsePolLines(fields("1", "", "", "", "", "", "", "", ""), "pol"), "1", want{blank: true, qty: zero, cost: zero})
	})
	t.Run("whitespace_only_is_blank", func(t *testing.T) {
		check(t, parsePolLines(fields("1", " ", "  ", "\t", " ", " ", " ", " ", " "), "pol"), "1", want{blank: true, qty: zero, cost: zero})
	})
	t.Run("pnid_zero_alone_not_blank", func(t *testing.T) {
		check(t, parsePolLines(url.Values{"pol[1][POLPNID]": {"0"}}, "pol"), "1", want{qty: zero, cost: zero})
	})
	t.Run("bad_numbers_zero_not_blank", func(t *testing.T) {
		got := parsePolLines(url.Values{"pol[1][POLItem]": {"bad"}, "pol[1][POLQty]": {"bad"}, "pol[1][POLCost]": {"bad"}, "pol[1][POLPNID]": {"bad"}}, "pol")
		check(t, got, "1", want{qty: zero, cost: zero})
	})
	t.Run("number_edges", func(t *testing.T) {
		got := parsePolLines(url.Values{
			"pol[a][POLPNID]": {"-3"}, "pol[a][POLItem]": {"3.5"}, "pol[a][POLQty]": {"1e2"},
			"pol[b][POLPNID]": {"007"}, "pol[b][POLItem]": {"+3"}, "pol[b][POLQty]": {"1e20"},
			"pol[c][POLPNID]": {"+7"},
		}, "pol")
		check(t, got, "a", want{qty: dec("100"), cost: zero})
		check(t, got, "b", want{item: 3, qty: zero, cost: zero, partID: ptr(7)})
		check(t, got, "c", want{qty: zero, cost: zero, partID: ptr(7)})
	})
	t.Run("unknown_field_creates_blank_entry", func(t *testing.T) {
		check(t, parsePolLines(url.Values{"pol[5][Foo]": {"x"}}, "pol"), "5", want{blank: true, qty: zero, cost: zero})
	})
	t.Run("malformed_and_foreign_keys_ignored", func(t *testing.T) {
		got := parsePolLines(url.Values{"pol[1]": {"x"}, "pol[1": {"x"}, "polx[1][POLQty]": {"1"}, "new_pol[1][POLQty]": {"1"}}, "pol")
		if len(got) != 0 {
			t.Errorf("got %v, want no entries", got)
		}
	})
	t.Run("nested_field_suffix", func(t *testing.T) {
		check(t, parsePolLines(url.Values{"pol[1][POLQty][0]": {"9"}}, "pol"), "1", want{blank: true, qty: zero, cost: zero})
	})
	t.Run("first_value_wins_and_empty_slice", func(t *testing.T) {
		got := parsePolLines(url.Values{"pol[1][POLQty]": {"4", "8"}, "pol[2][POLQty]": {}}, "pol")
		check(t, got, "1", want{qty: dec("4"), cost: zero})
		check(t, got, "2", want{blank: true, qty: zero, cost: zero})
	})
	t.Run("keys_do_not_bleed", func(t *testing.T) {
		got := parsePolLines(url.Values{"new_pol[dup0][POLDesc]": {"first"}, "new_pol[a][POLQty]": {"2"}}, "new_pol")
		check(t, got, "dup0", want{desc: "first", qty: zero, cost: zero})
		check(t, got, "a", want{qty: dec("2"), cost: zero})
	})
}
