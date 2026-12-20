//go:build integration

package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestIntegration_PartTrackingModeRoundTrip pins that tracking_mode round-trips
// through PartsCreate/PartUpdate and that IsLotTracked is derived from it.
func TestIntegration_PartTrackingModeRoundTrip(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	vals := url.Values{
		"part_number":    {smokeUniq("TRK-PN")},
		"revision":       {"A"},
		"description":    {"tracking mode round trip"},
		"category":       {"BUY"},
		"release_status": {"U"},
		"active":         {"1"},
		"tracking_mode":  {"lot"},
	}
	rec := httptest.NewRecorder()
	h.PartsCreate(rec, postForm("/parts", vals))
	id := locID(t, rec, "/part/")
	defer smokeExec(ctx, h, "DELETE FROM part WHERE id=$1", id)

	check := func(step, wantMode string, wantLot bool) {
		t.Helper()
		p, err := h.fetchPartBasic(ctx, id)
		if err != nil {
			t.Fatalf("%s: fetchPartBasic: %v", step, err)
		}
		if p.TrackingMode != wantMode || p.IsLotTracked() != wantLot {
			t.Errorf("%s: TrackingMode=%q IsLotTracked=%v, want %q %v", step, p.TrackingMode, p.IsLotTracked(), wantMode, wantLot)
		}
	}
	check("create", "lot", true)

	for _, tc := range []struct {
		mode    string
		wantLot bool
	}{{"none", false}, {"lot_serial", true}} {
		vals.Set("tracking_mode", tc.mode)
		rec := httptest.NewRecorder()
		h.PartUpdate(rec, withID(postForm(fmt.Sprintf("/part/%d", id), vals), id))
		assert302(t, "PartUpdate "+tc.mode, rec)
		check("update "+tc.mode, tc.mode, tc.wantLot)
	}
}

// TestIntegration_DeadSchemaObjectsGone checks the live schema after the
// dead-column cleanup (#31): legacy company columns renamed, dropped columns and
// the logs/release_notes tables gone.
func TestIntegration_DeadSchemaObjectsGone(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	columns := func(table string) map[string]bool {
		rows, err := h.queryContext(ctx,
			`SELECT lower(column_name) FROM information_schema.columns WHERE lower(table_name)=$1`, table)
		if err != nil {
			t.Fatalf("columns of %s: %v", table, err)
		}
		defer rows.Close()
		cols := map[string]bool{}
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				t.Fatal(err)
			}
			cols[c] = true
		}
		return cols
	}

	company := columns("company")
	for _, c := range []string{"notes", "supplier_code"} {
		if !company[c] {
			t.Errorf("company.%s missing", c)
		}
	}
	for _, c := range []string{"suweb", "sucontact1", "sunotes", "susuppliercode", "sunumoflnks", "sunumofpos",
		"supplier_part_count", "po_count"} {
		if company[c] {
			t.Errorf("company.%s still present", c)
		}
	}
	part := columns("part")
	for _, c := range []string{"is_lot_tracked", "attachment_count", "po_line_count"} {
		if part[c] {
			t.Errorf("part.%s still present", c)
		}
	}

	// #526: the count triggers and their functions are gone.
	var n int
	if err := h.queryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM pg_trigger WHERE NOT tgisinternal
		           AND tgname ~* '^trg_(supplier_part_company|PO_company|FIL_part|POL_part)_count')
		      + (SELECT COUNT(*) FROM pg_proc WHERE lower(proname) IN
		           ('trg_supplier_part_company_count','trg_po_company_count','trg_fil_part_count','trg_pol_part_count'))`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d count triggers/functions still present", n)
	}

	// #526: the DEFAULT '' text columns are NOT NULL.
	rows, err := h.queryContext(ctx,
		`SELECT lower(table_name) || '.' || lower(column_name) FROM information_schema.columns
		 WHERE lower(table_name) IN ('part','purchase_order') AND is_nullable = 'YES'`)
	if err != nil {
		t.Fatal(err)
	}
	nullable := map[string]bool{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		nullable[c] = true
	}
	rows.Close()
	notNull := []string{"part.revision", "part.description", "part.detail", "part.requested_by", "part.notes",
		"purchase_order.internal_notes"}
	for i := 1; i <= 10; i++ {
		notNull = append(notNull, fmt.Sprintf("part.user_field_%d", i))
	}
	for _, c := range notNull {
		if nullable[c] {
			t.Errorf("%s is still nullable", c)
		}
	}

	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM information_schema.tables WHERE lower(table_name) IN ('logs','release_notes')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d of logs/release_notes tables still present", n)
	}
}

// TestIntegration_PartLifecycle exercises the full part + attachment round-trip
// against the ArxDev database:
//
//  1. Create a part (identity INSERT with RETURNING id)
//  2. Update the part description
//  3. Add an attachment (1 active attachment)
//  4. Soft-delete the attachment (0 active)
//  5. Hard-delete the test rows (cleanup)
func TestIntegration_PartLifecycle(t *testing.T) {
	h := liveHandler(t)

	ctx := context.Background()
	partNumber := "ITEST-" + strconv.FormatInt(time.Now().UnixNano(), 10)

	// ── 1. Create ─────────────────────────────────────────────────────────────
	createVals := url.Values{
		"part_number":    {partNumber},
		"revision":       {"A"},
		"description":    {"Integration Test Part"},
		"release_status": {"U"},
		"active":         {"1"},
	}
	rec := httptest.NewRecorder()
	h.PartsCreate(rec, postForm("/parts", createVals))
	assert302(t, "PartsCreate", rec)

	// Parse the new PNID from the redirect Location: /part/{id}/details
	loc := rec.Header().Get("Location")
	pnIDStr := strings.TrimSuffix(strings.TrimPrefix(loc, "/part/"), "/details")
	pnID, err := strconv.Atoi(pnIDStr)
	if err != nil || pnID == 0 {
		t.Fatalf("PartsCreate: could not parse PNID from Location %q: %v", loc, err)
	}

	// Register cleanup — hard-delete FIL rows then the PN row.
	defer func() {
		deletePartAttachments(ctx, h, pnID)
		_, _ = h.execContext(ctx,
			`DELETE FROM part WHERE id=$1`, pnID)
	}()

	// ── 2. Update ─────────────────────────────────────────────────────────────
	newDescription := "Updated Integration Test Part"
	updateVals := url.Values{
		"part_number":    {partNumber},
		"description":    {newDescription},
		"release_status": {"U"},
		"active":         {"1"},
	}
	rec = httptest.NewRecorder()
	h.PartUpdate(rec, withID(postForm(fmt.Sprintf("/part/%d", pnID), updateVals), pnID))
	assert302(t, "PartUpdate", rec)

	var gotDescription string
	err = h.queryRowContext(ctx,
		`SELECT description FROM part WHERE id=$1`, pnID,
	).Scan(&gotDescription)
	if err != nil {
		t.Fatalf("SELECT description after PartUpdate: %v", err)
	}
	if gotDescription != newDescription {
		t.Errorf("PartUpdate: description = %q, want %q", gotDescription, newDescription)
	}

	// ── 3. Attachment create + count check ─────────────────────────────────────
	attVals := url.Values{
		"FILFileName": {"http://example.test/itest"},
		"FILPNRev":    {"A"},
		"category":    {"integration-test-category"},
	}
	rec = httptest.NewRecorder()
	h.PartAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/part/%d/attachments", pnID), attVals), pnID))
	assert302(t, "PartAttachmentCreate", rec)

	var filLinks int
	err = h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM part_attachment WHERE part_id=$1 AND is_active`, pnID,
	).Scan(&filLinks)
	if err != nil {
		t.Fatalf("SELECT active attachments after attach create: %v", err)
	}
	if filLinks != 1 {
		t.Errorf("active attachments after attach create = %d, want 1", filLinks)
	}

	// Capture the new ID for the delete step.
	var filID int
	err = h.queryRowContext(ctx,
		`SELECT MAX(id) FROM part_attachment WHERE part_id=$1`, pnID,
	).Scan(&filID)
	if err != nil || filID == 0 {
		t.Fatalf("could not retrieve id after attach create: %v", err)
	}

	// Regression (#527): PartAttachmentCreate must persist the submitted
	// "category" form value, not an unrelated field.
	var attCategory string
	err = h.queryRowContext(ctx,
		`SELECT category FROM part_attachment WHERE id=$1`, filID,
	).Scan(&attCategory)
	if err != nil {
		t.Fatalf("SELECT category after attach create: %v", err)
	}
	if attCategory != "integration-test-category" {
		t.Errorf("attachment category after create = %q, want %q", attCategory, "integration-test-category")
	}

	// ── 4. Attachment soft-delete + count check ────────────────────────────────
	rec = httptest.NewRecorder()
	h.PartAttachmentDelete(rec, withPath(
		postForm(fmt.Sprintf("/part/%d/attachments/%d/delete", pnID, filID), url.Values{}),
		"id", strconv.Itoa(pnID), "attID", strconv.Itoa(filID)))
	assert302(t, "PartAttachmentDelete", rec)

	err = h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM part_attachment WHERE part_id=$1 AND is_active`, pnID,
	).Scan(&filLinks)
	if err != nil {
		t.Fatalf("SELECT active attachments after attach delete: %v", err)
	}
	if filLinks != 0 {
		t.Errorf("active attachments after attach delete = %d, want 0", filLinks)
	}
}
