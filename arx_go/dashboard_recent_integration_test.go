//go:build integration

package main

import (
	"context"
	"testing"
	"time"

	"arx/internal/reports"
)

// Seed: lots 8306 (2026-05-30), 8302 (05-25) are the two newest; builds 8203 (05-30) then 8202,
// 8201 on a shared date, so id DESC breaks the tie.
func TestIntegration_DashboardRecentLots(t *testing.T) {
	h, done := liveHandler(t)
	defer done()

	items, err := h.dashboardRecentLots(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != 8306 || items[1].ID != 8302 {
		t.Fatalf("recent lots (n=2) = %+v, want ids [8306 8302]", items)
	}
	// Created is formatted in the user's zone, so it may land a day either side of the seed's UTC date.
	if _, err := time.Parse("2006-01-02", items[0].Created); err != nil || items[0].PartNumber == "" {
		t.Errorf("first lot = %+v, want a part number and a YYYY-MM-DD created date", items[0])
	}
	all, err := h.dashboardRecentLots(t.Context(), 50)
	if err != nil || len(all) < 4 {
		t.Errorf("recent lots (n=50) = %d rows, %v; want at least 4", len(all), err)
	}
}

func TestIntegration_DashboardRecentBuilds(t *testing.T) {
	h, done := liveHandler(t)
	defer done()

	items, err := h.inventory().ListRecentBuilds(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != 8203 || items[1].ID != 8202 {
		t.Fatalf("recent builds (n=2) = %+v, want ids [8203 8202]", items)
	}
	if items[0].PartNumber == "" {
		t.Errorf("first build has no part number: %+v", items[0])
	}
}

// TestIntegration_DashboardStaleWIPRecords verifies the Reports dashboard's
// Stale WIP Records card (#658, RPT-7) against the pinned seed data: record
// 7001 is unlocked (WIP) with created_at pinned to 2026-06-01, well past
// staleWIPThresholdDays, so it must be returned; the other seeded records are
// all locked and must not appear. Read-only — no cleanup.
func TestIntegration_DashboardStaleWIPRecords(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	items, err := h.dashboardStaleWIPRecords(ctx, 10)
	if err != nil {
		t.Fatalf("dashboardStaleWIPRecords: %v", err)
	}

	var found *dashboardStaleWIPItem
	for i := range items {
		if items[i].RecordID == 7001 {
			found = &items[i]
		}
		if items[i].RecordID != 7001 && items[i].RecordID >= 7001 && items[i].RecordID <= 7009 {
			t.Errorf("dashboardStaleWIPRecords: seeded locked record %d should not appear as stale WIP", items[i].RecordID)
		}
	}
	if found == nil {
		t.Fatalf("dashboardStaleWIPRecords: seed record 7001 not found (ArxDev may need reseeding): %+v", items)
	}
	if found.PartNumber != "FORM-1001" {
		t.Errorf("dashboardStaleWIPRecords: record 7001 PartNumber = %q, want FORM-1001 (the form's part, matching dashboardTopFailureModes/dashboardLowestYieldForms convention)", found.PartNumber)
	}
	if found.AgeDays < staleWIPThresholdDays {
		t.Errorf("dashboardStaleWIPRecords: record 7001 AgeDays = %d, want >= %d", found.AgeDays, staleWIPThresholdDays)
	}
}

// TestIntegration_DashboardPendingApprovalPOs verifies the Reports dashboard's
// POs Pending Approval card (#658, RPT-7) against the pinned seed data: PO
// 5009 sits in approval_status='pending' with a 'submitted' history event
// dated 2026-06-20, so it must be returned with a non-zero age. Read-only —
// no cleanup.
func TestIntegration_DashboardPendingApprovalPOs(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	items, err := h.dashboardPendingApprovalPOs(ctx, 10)
	if err != nil {
		t.Fatalf("dashboardPendingApprovalPOs: %v", err)
	}

	var found *dashboardPendingApprovalItem
	for i := range items {
		if items[i].Number == "5009" {
			found = &items[i]
		}
	}
	if found == nil {
		t.Fatalf("dashboardPendingApprovalPOs: seed PO 5009 not found (ArxDev may need reseeding): %+v", items)
	}
	if found.AgeDays <= 0 {
		t.Errorf("dashboardPendingApprovalPOs: PO 5009 AgeDays = %d, want > 0 (submitted 2026-06-20)", found.AgeDays)
	}
}

// TestIntegration_DashboardBelowReorderParts verifies the Reports dashboard's
// Below Reorder Point card (#273, INV-2) against the pinned seed data: part 3007
// has stock_on_hand 16 and reorder_min 25, so it must be returned. Read-only —
// no cleanup.
func TestIntegration_DashboardBelowReorderParts(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	items, err := h.reports().BelowReorderParts(ctx, 50)
	if err != nil {
		t.Fatalf("dashboardBelowReorderParts: %v", err)
	}

	var found *reports.BelowReorder
	for i := range items {
		if items[i].PartID == 3007 {
			found = &items[i]
		}
		if items[i].StockOnHand.GreaterThanOrEqual(items[i].ReorderMin) {
			t.Errorf("dashboardBelowReorderParts: part %d returned with on-hand %s >= min %s",
				items[i].PartID, items[i].StockOnHand, items[i].ReorderMin)
		}
	}
	if found == nil {
		t.Fatalf("dashboardBelowReorderParts: seed part 3007 not found (ArxDev may need reseeding): %+v", items)
	}
	if !found.StockOnHand.Equal(d(16)) || !found.ReorderMin.Equal(d(25)) {
		t.Errorf("dashboardBelowReorderParts: part 3007 = {on-hand %s, min %s}, want {16, 25} (ArxDev may need reseeding)",
			found.StockOnHand, found.ReorderMin)
	}
}
