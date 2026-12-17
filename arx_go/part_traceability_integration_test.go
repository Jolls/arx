//go:build integration

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// traceCard returns the Traceability card's HTML from a part Summary page, or "" when the card
// is absent.
func traceCard(t *testing.T, h *Handler, id int) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.PartDetail(rec, withID(httptest.NewRequest(http.MethodGet, fmt.Sprintf("/part/%d/summary", id), nil), id))
	assertStatus(t, "PartDetail", rec, http.StatusOK)
	body := rec.Body.String()
	i := strings.Index(body, "<span>Traceability</span>")
	if i < 0 {
		return ""
	}
	return body[i:]
}

// cardCount returns the link text of the card row whose href starts with prefix ("" if no such link).
func cardCount(card, prefix string) string {
	i := strings.Index(card, `href="`+prefix)
	if i < 0 {
		return ""
	}
	rest := card[i:]
	a, b := strings.Index(rest, ">"), strings.Index(rest, "</a>")
	return rest[a+1 : b]
}

// Seed: 3013 ASM-1003 (lot_serial, BOM): 1 lot, 1 unit, 1 build. 3007 RAW-1002 (lot): 2 lots,
// no BOM. 3005 ASM-1001 (serial, BOM): 2 units, 1 build.
func TestIntegration_PartTraceabilityCard(t *testing.T) {
	h, done := liveHandler(t)
	defer done()

	for _, c := range []struct {
		id                  int
		pn                  string
		lots, units, builds string
	}{
		{3013, "ASM-1003", "1", "1", "1"},
		{3007, "RAW-1002", "2", "", ""},
		{3005, "ASM-1001", "", "2", "1"},
	} {
		card := traceCard(t, h, c.id)
		if card == "" {
			t.Errorf("part %d: no Traceability card", c.id)
			continue
		}
		for _, w := range []struct{ path, want string }{{"/lots", c.lots}, {"/units", c.units}, {"/builds", c.builds}} {
			href := w.path + "?f.col-pn=" + c.pn
			if got := cardCount(card, href); got != w.want {
				t.Errorf("part %d: %s count = %q, want %q", c.id, w.path, got, w.want)
			}
		}
	}
}

// A part with no lot/serial tracking and no BOM gets no card.
func TestIntegration_PartTraceabilityCard_Hidden(t *testing.T) {
	h, done := liveHandler(t)
	defer done()
	if card := traceCard(t, h, 3002); card != "" {
		t.Errorf("part 3002: unexpected Traceability card")
	}
}

func TestIntegration_CountPartBuilds(t *testing.T) {
	h, done := liveHandler(t)
	defer done()
	for id, want := range map[int]int{3005: 1, 3012: 1, 3013: 1, 3002: 0} {
		got, err := h.inventory().CountPartBuilds(t.Context(), id)
		if err != nil || got != want {
			t.Errorf("CountPartBuilds(%d) = %d, %v; want %d", id, got, err, want)
		}
	}
}

// Read-only — no cleanup. Covers PartUnits + unitsForPart + scanUnitRow + unitRowSelect.
func TestIntegration_PartUnitsHandler(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	// Success: 3013 (lot_serial) lists its seeded unit with part/lot join fields.
	req := withID(httptest.NewRequest(http.MethodGet, "/part/3013/units", nil), 3013)
	rec := httptest.NewRecorder()
	h.PartUnits(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PartUnits(3013): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"SN-3013-001", "ASM-1003", "8306"} {
		if !strings.Contains(body, want) {
			t.Errorf("PartUnits(3013): body missing %q", want)
		}
	}

	// Tab not applicable: 3004 is not serial/lot_serial tracked.
	req2 := withID(httptest.NewRequest(http.MethodGet, "/part/3004/units", nil), 3004)
	rec2 := httptest.NewRecorder()
	h.PartUnits(rec2, req2)
	if !strings.Contains(rec2.Body.String(), "does not apply") {
		t.Errorf("PartUnits(3004): expected tab-not-applicable error, got body: %s", rec2.Body.String())
	}
}

// Read-only — no cleanup. Covers PartUnitTrace + fetchUnitRow + genealogy wiring.
func TestIntegration_PartUnitTraceHandler(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	// Success: unit 8501 belongs to part 3013, has both lot 8306 and build 8203.
	req := withIDAndUnitID(httptest.NewRequest(http.MethodGet, "/part/3013/units/8501", nil), 3013, 8501)
	rec := httptest.NewRecorder()
	h.PartUnitTrace(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PartUnitTrace(3013,8501): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"SN-3013-001", "8306", "8203"} {
		if !strings.Contains(body, want) {
			t.Errorf("PartUnitTrace(3013,8501): body missing %q", want)
		}
	}

	// Invalid unitID: non-numeric route param.
	badReq := httptest.NewRequest(http.MethodGet, "/part/3013/units/abc", nil)
	badReq.SetPathValue("id", "3013")
	badReq.SetPathValue("unitID", "abc")
	badRec := httptest.NewRecorder()
	h.PartUnitTrace(badRec, badReq)
	if badRec.Code != http.StatusNotFound || !strings.Contains(badRec.Body.String(), "Page not found.") {
		t.Errorf("PartUnitTrace(3013,abc): status %d, want 404 \"Page not found.\", got body: %s", badRec.Code, badRec.Body.String())
	}

	// Unit belongs to a different part than the URL's {id}: 8502 is part 3007's unit,
	// requested under part 3013.
	wrongPartReq := withIDAndUnitID(httptest.NewRequest(http.MethodGet, "/part/3013/units/8502", nil), 3013, 8502)
	wrongPartRec := httptest.NewRecorder()
	h.PartUnitTrace(wrongPartRec, wrongPartReq)
	if !strings.Contains(wrongPartRec.Body.String(), "Unit not found for this part") {
		t.Errorf("PartUnitTrace(3013,8502): expected \"Unit not found for this part\", got body: %s", wrongPartRec.Body.String())
	}

	// Nonexistent unit id.
	missingReq := withIDAndUnitID(httptest.NewRequest(http.MethodGet, "/part/3013/units/999999", nil), 3013, 999999)
	missingRec := httptest.NewRecorder()
	h.PartUnitTrace(missingRec, missingReq)
	if !strings.Contains(missingRec.Body.String(), "Unit not found for this part") {
		t.Errorf("PartUnitTrace(3013,999999): expected \"Unit not found for this part\", got body: %s", missingRec.Body.String())
	}
}
