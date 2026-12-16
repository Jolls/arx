//go:build integration

package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// Serial GET reads collapsed into parallel groups (#514).

var (
	bomTab = partTab{name: "bom", fn: func(h *Handler) http.HandlerFunc { return h.PartBOM }, tab: "bom"}
	txnTab = partTab{name: "transactions", fn: func(h *Handler) http.HandlerFunc { return h.PartTransactions }, tab: "transactions"}
)

// ── Characterization: pass before and after the change ───────────────────────

// The BOM header shows the part's primary attachment, even soft-deleted, and only when it
// belongs to the part (GetPartAttachment matches id AND part_id, no is_active filter).
func TestIntegration_PartBOM_PrimaryAttachment(t *testing.T) {
	h, done := liveHandler(t)
	t.Cleanup(done)
	const drawing, datasheet = "example.com/drawings/widget-housing.pdf", "example.com/datasheets/m3x8-shcs.pdf"
	bom := func() string { return bomTab.get(context.Background(), h, "3004").Body.String() }

	if !strings.Contains(bom(), drawing) {
		t.Error("seeded primary attachment 8102 missing from part 3004's BOM header")
	}

	// Restores are registered before each change so a failure mid-test can't leave the seed altered
	// (cleanups run LIFO, so before done closes the handler).
	t.Cleanup(func() { repExec(t, h, `UPDATE part_attachment SET is_active = TRUE WHERE id = 8102`) })
	repExec(t, h, `UPDATE part_attachment SET is_active = FALSE WHERE id = 8102`)
	soft := bom()
	repExec(t, h, `UPDATE part_attachment SET is_active = TRUE WHERE id = 8102`)
	if !strings.Contains(soft, drawing) {
		t.Error("soft-deleted primary attachment no longer shown")
	}

	t.Cleanup(func() { repExec(t, h, `UPDATE part SET primary_attachment_id = 8102 WHERE id = 3004`) })
	repExec(t, h, `UPDATE part SET primary_attachment_id = 8101 WHERE id = 3004`)
	other := bom()
	if strings.Contains(other, datasheet) {
		t.Error("another part's attachment shown as 3004's primary")
	}
}

// Transactions offers the lot picker only for a lot-tracked part, and a lots-read failure
// surfaces only there.
func TestIntegration_PartTransactions_Lots(t *testing.T) {
	h, done := liveHandler(t)
	t.Cleanup(done)
	get := func(id string) string { return txnTab.get(context.Background(), h, id).Body.String() }

	tracked, untracked := get("3007"), get("3005")
	for _, want := range []string{`<option value="8301"`, `<option value="8303"`} {
		if !strings.Contains(tracked, want) {
			t.Errorf("lot-tracked 3007: missing %s", want)
		}
	}
	if strings.Contains(untracked, `<option value="83`) {
		t.Error("untracked 3005: lot picker options present")
	}

	restore := withFault(t, h, "ListActiveLots")
	tracked, untracked = get("3007"), get("3005")
	restore()
	if !strings.Contains(tracked, "Error retrieving lots: ") || !strings.Contains(tracked, "injected fault") {
		t.Error("lot-tracked 3007: lots failure not surfaced")
	}
	if strings.Contains(untracked, "injected fault") || strings.Contains(untracked, "Error retrieving lots") {
		t.Error("untracked 3005: lots failure surfaced for a part that has no lots")
	}
}

// A failed users or named-queries read degrades its own Settings card, not the page.
func TestIntegration_Settings_ReadFailuresDegrade(t *testing.T) {
	h, done := liveHandler(t)
	t.Cleanup(done)
	admin := &User{ID: 8001, Username: "admin", IsAdmin: true}
	for fault, want := range map[string]string{"ListUsers": "could not load users", "ListNamedQueries": "could not load named queries"} {
		restore := withFault(t, h, fault)
		rec, _ := getThroughMux("/settings", h.Settings, "/settings", admin)
		restore()
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s fault: status %d, body missing %q", fault, rec.Code, want)
		}
	}
}

// ── Red: fail before the change, pass after ──────────────────────────────────

// The extra reads (primary attachment, active lots) ride the part lookup's round trip.
func TestIntegration_PartTabs_ExtraReadsRoundTrips(t *testing.T) {
	h, done := liveHandler(t)
	t.Cleanup(done)
	for _, c := range []struct {
		tab              partTab
		id, trips, total int
	}{
		{bomTab, 3004, 1, 2}, // part (with primary attachment), BOM lines
		{txnTab, 3007, 1, 3}, // part, ledger, active lots
	} {
		ctx, st := withStats(context.Background())
		if rec := c.tab.get(ctx, h, strconv.Itoa(c.id)); rec.Code != http.StatusOK {
			t.Errorf("%s %d: status %d", c.tab.name, c.id, rec.Code)
		}
		if st.count != c.trips || st.queries != c.total {
			t.Errorf("%s %d: %d round trips / %d queries, want %d / %d", c.tab.name, c.id, st.count, st.queries, c.trips, c.total)
		}
	}
}
