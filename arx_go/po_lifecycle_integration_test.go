//go:build integration

package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// lifecycleSetup opens a live handler and seedPOFixture, both torn down with t.Cleanup so the
// POs seedLifecyclePO registers are removed first.
func lifecycleSetup(t *testing.T) (*Handler, poFixture) {
	t.Helper()
	h, done := liveHandler(t)
	t.Cleanup(done)
	f, cleanup := seedPOFixture(t, h)
	t.Cleanup(cleanup)
	return h, f
}

type lcLine struct {
	part any // nil = freeform
	qty  float64
}

// seedLifecyclePO inserts a PO on the fixture company with the given state and lines; its lines'
// ledger rows, lines, history and the PO are deleted on cleanup.
func seedLifecyclePO(t *testing.T, h *Handler, f poFixture, suffix, status, approval, dateClosed string, lines ...lcLine) (num string, id int, lineIDs []int) {
	t.Helper()
	ctx := context.Background()
	num = strings.TrimSuffix(f.Full, "-f") + "-" + suffix
	if err := h.queryRowContext(ctx, `INSERT INTO purchase_order (number, supplier_id, status, approval_status, is_active, date_closed, date_modified)
		VALUES ($1,$2,$3,$4,TRUE,NULLIF($5,'')::date,'2026-01-01') RETURNING id`,
		num, f.Co, status, approval, dateClosed).Scan(&id); err != nil {
		t.Fatalf("seed PO: %v", err)
	}
	t.Cleanup(func() {
		smokeExec(ctx, h, `DELETE FROM inventory_transaction WHERE po_line_id IN (SELECT id FROM po_line WHERE po_id=$1)`, id)
		cleanupPO(ctx, h, id)
	})
	for i, l := range lines {
		var lid int
		if err := h.queryRowContext(ctx, `INSERT INTO po_line (po_id, part_id, line_number, description, qty, unit_cost)
			VALUES ($1,$2,$3,'lc',$4,1) RETURNING id`, id, l.part, i+1, l.qty).Scan(&lid); err != nil {
			t.Fatalf("seed line: %v", err)
		}
		lineIDs = append(lineIDs, lid)
	}
	return num, id, lineIDs
}

type poRowState struct {
	Status, Approval string
	Active           bool
	Closed, Modified string
}

func readPOState(t *testing.T, h *Handler, id int) poRowState {
	t.Helper()
	var s poRowState
	if err := h.queryRowContext(context.Background(), `SELECT COALESCE(status,''), COALESCE(approval_status,''), is_active,
		COALESCE(date_closed::text,''), COALESCE(date_modified::date::text,'') FROM purchase_order WHERE id=$1`, id).
		Scan(&s.Status, &s.Approval, &s.Active, &s.Closed, &s.Modified); err != nil {
		t.Fatalf("read PO %d: %v", id, err)
	}
	return s
}

// lastEvent returns the newest history row of eventType as "from>to|action|note|by" (NULL → "∅").
func lastEvent(t *testing.T, h *Handler, id int, eventType string) string {
	t.Helper()
	var s string
	err := h.queryRowContext(context.Background(), `SELECT COALESCE(from_status,'∅') || '>' || COALESCE(to_status,'∅') || '|' ||
		COALESCE(action,'∅') || '|' || COALESCE(note,'∅') || '|' || changed_by FROM purchase_order_history WHERE po_id=$1 AND event_type=$2 ORDER BY id DESC LIMIT 1`,
		id, eventType).Scan(&s)
	if err != nil {
		return ""
	}
	return s
}

func dbToday(t *testing.T, h *Handler) string {
	t.Helper()
	var s string
	if err := h.queryRowContext(context.Background(), `SELECT CURRENT_DATE::text`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// userToday is the calendar day in the zone the app writes date-only business columns in
// (the request user's timezone, #265), unlike dbToday which is the DB session's day.
func userToday(h *Handler) string {
	return time.Now().In(h.userLocationCtx(context.Background())).Format("2006-01-02")
}

// POStatusTransition: closing keeps an existing date_closed, reopening clears it; is_active,
// date_modified and the history actor; cancel resets only a live approval.
func TestIntegration_POLifecycle_StatusTransition(t *testing.T) {
	h, f := lifecycleSetup(t)
	today := dbToday(t, h)
	transition := func(num, target string, asApprover bool) *httptest.ResponseRecorder {
		req := withIDStr(postForm("/po/x/status", url.Values{"target": {target}}), num)
		if asApprover {
			req = approverCtx(req)
		}
		rec := httptest.NewRecorder()
		h.POStatusTransition(rec, req)
		return rec
	}

	num, id, _ := seedLifecyclePO(t, h, f, "s1", "sent", "approved", "2026-01-05")
	assert302(t, "sent→closed", transition(num, "closed", true))
	if got, want := readPOState(t, h, id), (poRowState{"closed", "approved", false, "2026-01-05", today}); got != want {
		t.Errorf("closed: %+v, want %+v", got, want)
	}
	if got := lastEvent(t, h, id, "status"); got != "sent>closed|∅|∅|admin" {
		t.Errorf("close event = %q", got)
	}
	assert302(t, "closed→open", transition(num, "open", false))
	if got, want := readPOState(t, h, id), (poRowState{"open", "approved", true, "", today}); got != want {
		t.Errorf("reopened: %+v, want %+v", got, want)
	}
	if got := lastEvent(t, h, id, "status"); got != "closed>open|∅|∅|system" {
		t.Errorf("reopen event = %q", got)
	}

	num, id, _ = seedLifecyclePO(t, h, f, "s2", "open", "not_submitted", "")
	assert302(t, "cancel unsubmitted", transition(num, "cancelled", false))
	if got := readPOState(t, h, id); got.Status != "cancelled" || got.Active || got.Approval != "not_submitted" {
		t.Errorf("cancelled: %+v", got)
	}
	if got := lastEvent(t, h, id, "approval"); got != "" {
		t.Errorf("unsubmitted cancel wrote approval event %q", got)
	}

	num, id, _ = seedLifecyclePO(t, h, f, "s3", "open", "pending", "")
	assert302(t, "cancel pending", transition(num, "cancelled", false))
	if got := readPOState(t, h, id).Approval; got != "not_submitted" {
		t.Errorf("pending cancel approval = %q", got)
	}
	if got := lastEvent(t, h, id, "approval"); got != "∅>∅|reset|PO cancelled|system" {
		t.Errorf("reset event = %q", got)
	}

	for _, c := range []struct{ num, target, want string }{
		{num, "bogus", "Unknown status: bogus"},
		{num + "x", "open", "Purchase order not found"},
	} {
		if body := transition(c.num, c.target, false).Body.String(); !strings.Contains(body, c.want) {
			t.Errorf("transition %s→%s: body missing %q", c.num, c.target, c.want)
		}
	}
}

// POApprovalAction: an empty note is stored as NULL, the actor is recorded, status is untouched;
// disallowed actions and unknown POs are rejected.
func TestIntegration_POLifecycle_ApprovalAction(t *testing.T) {
	h, f := lifecycleSetup(t)
	act := func(num, action, note string, asApprover bool) *httptest.ResponseRecorder {
		req := withIDStr(postForm("/po/x/approval", url.Values{"action": {action}, "note": {note}}), num)
		if asApprover {
			req = approverCtx(req)
		}
		rec := httptest.NewRecorder()
		h.POApprovalAction(rec, req)
		return rec
	}

	num, id, _ := seedLifecyclePO(t, h, f, "a1", "open", "not_submitted", "")
	assert302(t, "submit", act(num, "submit", "", false))
	if got := readPOState(t, h, id); got.Approval != "pending" || got.Status != "open" || got.Modified != "2026-01-01" {
		t.Errorf("submitted: %+v", got)
	}
	if got := lastEvent(t, h, id, "approval"); got != "∅>∅|submitted|∅|system" {
		t.Errorf("submit event = %q", got)
	}
	assert302(t, "approve", act(num, "approve", "ok", true))
	if got := readPOState(t, h, id).Approval; got != "approved" {
		t.Errorf("approved: %q", got)
	}
	if got := lastEvent(t, h, id, "approval"); got != "∅>∅|approved|ok|admin" {
		t.Errorf("approve event = %q", got)
	}

	for _, c := range []struct{ num, action, want string }{
		{num, "approve", "Cannot approve a PO whose approval status is"},
		{num, "bogus", "Unknown approval action: bogus"},
		{num + "x", "submit", "Purchase order not found"},
	} {
		if body := act(c.num, c.action, "", true).Body.String(); !strings.Contains(body, c.want) {
			t.Errorf("%s %s: body missing %q", c.action, c.num, c.want)
		}
	}
}

// POReceive: a freeform line records receipt without a ledger row; date_received is the txn date
// (today when blank); untouched lines stay put; a full receipt closes the PO.
func TestIntegration_POLifecycle_Receive(t *testing.T) {
	h, f := lifecycleSetup(t)
	ctx := context.Background()
	num, id, lines := seedLifecyclePO(t, h, f, "r1", "sent", "approved", "",
		lcLine{f.P2, 4}, lcLine{nil, 2}, lcLine{f.P2, 5})
	receive := func(n string, vals url.Values) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.POReceive(rec, withIDStr(postForm("/po/x/receive", vals), n))
		return rec
	}
	recv := func(i int) string { return fmt.Sprintf("recv[%d]", lines[i]) }
	lineState := func() string {
		t.Helper()
		var s string
		if err := h.queryRowContext(ctx, `SELECT string_agg(received_qty::float8 || '@' || COALESCE(date_received::text,'∅'), ',' ORDER BY line_number)
			FROM po_line WHERE po_id=$1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	ledger := func() string {
		t.Helper()
		var s string
		if err := h.queryRowContext(ctx, `SELECT COALESCE(string_agg(po_line_id || ':' || qty::float8 || '@' || txn_date, ',' ORDER BY id), '')
			FROM inventory_transaction WHERE po_line_id IN (SELECT id FROM po_line WHERE po_id=$1)`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	assert302(t, "partial", receive(num, url.Values{recv(0): {"4"}, recv(1): {"1"}, recv(2): {""}, "txn_date": {"2026-03-10"}}))
	if got, want := lineState(), "4@2026-03-10,1@2026-03-10,0@∅"; got != want {
		t.Errorf("lines = %s, want %s", got, want)
	}
	if got, want := ledger(), fmt.Sprintf("%d:4@2026-03-10", lines[0]); got != want {
		t.Errorf("ledger = %s, want %s", got, want)
	}
	if got := readPOState(t, h, id); got.Status != "partially_received" || !got.Active || got.Closed != "" {
		t.Errorf("after partial: %+v", got)
	}
	if got := lastEvent(t, h, id, "status"); got != "sent>partially_received|∅|∅|system" {
		t.Errorf("partial event = %q", got)
	}

	localToday := userToday(h)
	assert302(t, "full", receive(num, url.Values{recv(1): {"1"}, recv(2): {"5"}}))
	if got, want := lineState(), fmt.Sprintf("4@2026-03-10,2@%[1]s,5@%[1]s", localToday); got != want {
		t.Errorf("lines = %s, want %s", got, want)
	}
	if got := readPOState(t, h, id); got.Status != "closed" || got.Active || got.Closed != userToday(h) {
		t.Errorf("after full: %+v", got)
	}
	if got := lastEvent(t, h, id, "status"); got != "partially_received>closed|∅|∅|system" {
		t.Errorf("close event = %q", got)
	}

	num2, _, lines2 := seedLifecyclePO(t, h, f, "r2", "sent", "approved", "", lcLine{f.P2, 1})
	for _, c := range []struct {
		num  string
		vals url.Values
		want string
	}{
		{num2, url.Values{fmt.Sprintf("recv[%d]", lines2[0]): {"abc"}}, "Invalid quantity for a line item."},
		{num2, url.Values{fmt.Sprintf("recv[%d]", lines2[0]): {"0"}}, "Enter a quantity to receive on at least one line."},
		{num2 + "x", url.Values{}, "Purchase order not found"},
		{num, url.Values{recv(0): {"1"}}, "Only a sent or partially-received PO can receive goods."},
	} {
		if body := receive(c.num, c.vals).Body.String(); !strings.Contains(body, c.want) {
			t.Errorf("receive %s %v: body missing %q", c.num, c.vals, c.want)
		}
	}
}

func TestIntegration_POStatusTransition_AllowedAndRejected(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx)
	defer poCleanup()
	numID, err := strconv.Atoi(poNumber)
	if err != nil {
		t.Fatalf("PO number %q not numeric: %v", poNumber, err)
	}

	// Rejected transition: draft -> sent must go through open first, and must
	// not write a history row or change status.
	histBefore := countRows(t, h, ctx, fmt.Sprintf("purchase_order_history WHERE po_id=%d", poID))
	rec := httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"sent"}}), numID))
	assertStatus(t, "draft->sent rejected", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "Cannot change status") {
		t.Errorf("draft->sent: expected rejection message in body, got: %s", rec.Body.String())
	}
	var statusAfterReject string
	if err := h.queryRowContext(ctx, "SELECT status FROM purchase_order WHERE ID=$1", poID).
		Scan(&statusAfterReject); err != nil {
		t.Fatalf("read status: %v", err)
	}
	if statusAfterReject != "draft" {
		t.Errorf("draft->sent rejected: status = %q, want unchanged draft", statusAfterReject)
	}
	histAfterReject := countRows(t, h, ctx, fmt.Sprintf("purchase_order_history WHERE po_id=%d", poID))
	if histAfterReject != histBefore {
		t.Errorf("draft->sent rejected: history rows = %d, want unchanged %d", histAfterReject, histBefore)
	}

	// Allowed transition: draft -> open.
	rec = httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"open"}}), numID))
	assert302(t, "draft->open", rec)

	var status string
	var isActive bool
	if err := h.queryRowContext(ctx,
		"SELECT status, is_active FROM purchase_order WHERE ID=$1", poID,
	).Scan(&status, &isActive); err != nil {
		t.Fatalf("read status: %v", err)
	}
	if status != "open" || !isActive {
		t.Errorf("draft->open: got status=%q is_active=%v, want open/true", status, isActive)
	}

	var fromStatus, toStatus, changedBy string
	if err := h.queryRowContext(ctx,
		`SELECT from_status, to_status, changed_by FROM purchase_order_history WHERE po_id=$1 AND event_type='status' ORDER BY id DESC LIMIT 1`,
		poID,
	).Scan(&fromStatus, &toStatus, &changedBy); err != nil {
		t.Fatalf("read history: %v", err)
	}
	if fromStatus != "draft" || toStatus != "open" || changedBy == "" {
		t.Errorf("history row = {from:%q to:%q by:%q}, want {draft open <non-empty>}", fromStatus, toStatus, changedBy)
	}

	// sent -> closed sets date_closed; closed -> open (reopen) clears it.
	setPOStatus(t, h, ctx, poID, "sent", "approved")
	rec = httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"closed"}}), numID))
	assert302(t, "sent->closed", rec)
	var dateClosed sql.NullTime
	if err := h.queryRowContext(ctx,
		"SELECT status, date_closed FROM purchase_order WHERE ID=$1", poID,
	).Scan(&status, &dateClosed); err != nil {
		t.Fatalf("read status: %v", err)
	}
	if status != "closed" || !dateClosed.Valid {
		t.Errorf("sent->closed: got status=%q date_closed.Valid=%v, want closed/true", status, dateClosed.Valid)
	}

	rec = httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"open"}}), numID))
	assert302(t, "closed->open reopen", rec)
	if err := h.queryRowContext(ctx,
		"SELECT status, date_closed FROM purchase_order WHERE ID=$1", poID,
	).Scan(&status, &dateClosed); err != nil {
		t.Fatalf("read status: %v", err)
	}
	if status != "open" || dateClosed.Valid {
		t.Errorf("closed->open reopen: got status=%q date_closed.Valid=%v, want open/false (cleared)", status, dateClosed.Valid)
	}
}

func TestIntegration_POStatusTransition_ApprovalGateForSent(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx)
	defer poCleanup()
	numID, _ := strconv.Atoi(poNumber)

	setPOStatus(t, h, ctx, poID, "open", "pending")

	rec := httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"sent"}}), numID))
	assertStatus(t, "open->sent without approval", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "must be approved") {
		t.Errorf("open->sent without approval: expected approval-gate message, got: %s", rec.Body.String())
	}
	var status string
	h.queryRowContext(ctx, "SELECT status FROM purchase_order WHERE ID=$1", poID).Scan(&status)
	if status != "open" {
		t.Errorf("open->sent without approval: status = %q, want unchanged open", status)
	}

	setPOStatus(t, h, ctx, poID, "open", "approved")
	rec = httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"sent"}}), numID))
	assert302(t, "open->sent with approval", rec)
}

func TestIntegration_POStatusTransition_CancelClearsApproval(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx)
	defer poCleanup()
	numID, _ := strconv.Atoi(poNumber)

	setPOStatus(t, h, ctx, poID, "open", "approved")
	rec := httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"cancelled"}}), numID))
	assert302(t, "open->cancelled", rec)

	var status, approval string
	h.queryRowContext(ctx,
		"SELECT status, approval_status FROM purchase_order WHERE ID=$1", poID,
	).Scan(&status, &approval)
	if status != "cancelled" || approval != "not_submitted" {
		t.Errorf("cancel: got status=%q approval=%q, want cancelled/not_submitted", status, approval)
	}

	var resetAction string
	if err := h.queryRowContext(ctx,
		`SELECT action FROM purchase_order_history WHERE po_id=$1 AND event_type='approval' ORDER BY id DESC LIMIT 1`,
		poID,
	).Scan(&resetAction); err != nil {
		t.Fatalf("read reset history: %v", err)
	}
	if resetAction != "reset" {
		t.Errorf("cancel: last approval history action = %q, want reset", resetAction)
	}
}

func TestIntegration_POReceive_PartialThenFull(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx)
	defer poCleanup()
	numID, _ := strconv.Atoi(poNumber)

	lineID := seedPOLine(t, h, ctx, poID, 3001, "RAW-1001", 10, 2.50) // not lot-tracked
	defer smokeExec(ctx, h, "DELETE FROM inventory_transaction WHERE po_line_id=$1", lineID)
	// stock_on_hand is app-maintained, not reversed by deleting the ledger row above —
	// restore it explicitly so this test doesn't leak +10 onto part 3001.
	defer smokeExec(ctx, h, "UPDATE part SET stock_on_hand = stock_on_hand - 10 WHERE id = 3001")
	setPOStatus(t, h, ctx, poID, "sent", "approved")

	// Partial receipt: 4 of 10.
	rec := httptest.NewRecorder()
	h.POReceive(rec, withID(postForm("/po/{id}/receive", url.Values{
		fmt.Sprintf("recv[%d]", lineID): {"4"},
	}), numID))
	assert302(t, "partial receive", rec)

	var status string
	var receivedQty float64
	h.queryRowContext(ctx, "SELECT status FROM purchase_order WHERE ID=$1", poID).Scan(&status)
	h.queryRowContext(ctx, "SELECT received_qty FROM po_line WHERE id=$1", lineID).Scan(&receivedQty)
	if status != "partially_received" {
		t.Errorf("after partial receive: PO status = %q, want partially_received", status)
	}
	if receivedQty != 4 {
		t.Errorf("after partial receive: line received_qty = %v, want 4", receivedQty)
	}
	invAfterPartial := countRows(t, h, ctx, fmt.Sprintf("inventory_transaction WHERE po_line_id=%d", lineID))
	if invAfterPartial != 1 {
		t.Fatalf("after partial receive: inventory_transaction rows for line = %d, want 1", invAfterPartial)
	}
	var txnType, reference string
	var txnQty float64
	h.queryRowContext(ctx,
		`SELECT txn_type, qty, reference FROM inventory_transaction WHERE po_line_id=$1 ORDER BY id DESC LIMIT 1`,
		lineID,
	).Scan(&txnType, &txnQty, &reference)
	if txnType != "receipt" || txnQty != 4 || reference != poNumber {
		t.Errorf("inventory_transaction row = {type:%q qty:%v ref:%q}, want {receipt 4 %q}", txnType, txnQty, reference, poNumber)
	}

	// Full receipt: remaining 6 of 10 -> closed.
	rec = httptest.NewRecorder()
	h.POReceive(rec, withID(postForm("/po/{id}/receive", url.Values{
		fmt.Sprintf("recv[%d]", lineID): {"6"},
	}), numID))
	assert302(t, "final receive", rec)
	h.queryRowContext(ctx, "SELECT status FROM purchase_order WHERE ID=$1", poID).Scan(&status)
	h.queryRowContext(ctx, "SELECT received_qty FROM po_line WHERE id=$1", lineID).Scan(&receivedQty)
	if status != "closed" {
		t.Errorf("after full receive: PO status = %q, want closed", status)
	}
	if receivedQty != 10 {
		t.Errorf("after full receive: line received_qty = %v, want 10", receivedQty)
	}
	invAfterFull := countRows(t, h, ctx, fmt.Sprintf("inventory_transaction WHERE po_line_id=%d", lineID))
	if invAfterFull != 2 {
		t.Errorf("after full receive: inventory_transaction rows for line = %d, want 2", invAfterFull)
	}

	partialEvent := countRows(t, h, ctx, fmt.Sprintf(
		"purchase_order_history WHERE po_id=%d AND event_type='status' AND from_status='sent' AND to_status='partially_received'",
		poID))
	closedEvent := countRows(t, h, ctx, fmt.Sprintf(
		"purchase_order_history WHERE po_id=%d AND event_type='status' AND from_status='partially_received' AND to_status='closed'",
		poID))
	if partialEvent != 1 || closedEvent != 1 {
		t.Errorf("PO_history status events: sent->partially_received=%d, partially_received->closed=%d, want 1 each", partialEvent, closedEvent)
	}
}

func TestIntegration_POReceive_CreatesLotForLotTrackedPart(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx)
	defer poCleanup()
	numID, _ := strconv.Atoi(poNumber)

	lineID := seedPOLine(t, h, ctx, poID, 3007, "RAW-1002", 5, 4.10) // tracking_mode = 'lot'
	// stock_on_hand is app-maintained, not reversed by deleting the ledger row below —
	// restore it explicitly so this test doesn't leak +5 onto part 3007.
	defer smokeExec(ctx, h, "UPDATE part SET stock_on_hand = stock_on_hand - 5 WHERE id = 3007")
	defer smokeExec(ctx, h, "DELETE FROM lot WHERE po_line_id=$1", lineID)
	defer smokeExec(ctx, h, "DELETE FROM inventory_transaction WHERE po_line_id=$1", lineID)
	setPOStatus(t, h, ctx, poID, "sent", "approved")

	rec := httptest.NewRecorder()
	h.POReceive(rec, withID(postForm("/po/{id}/receive", url.Values{
		fmt.Sprintf("recv[%d]", lineID): {"5"},
		fmt.Sprintf("vlot[%d]", lineID): {"VENDOR-LOT-803"},
	}), numID))
	assert302(t, "lot-tracked receive", rec)

	var lotID int
	var lotDesc, vendorLot string
	var lotPOLineID sql.NullInt64
	if err := h.queryRowContext(ctx,
		`SELECT id, lot_description, vendor_lot_number, po_line_id FROM lot WHERE po_line_id=$1 ORDER BY id DESC LIMIT 1`,
		lineID,
	).Scan(&lotID, &lotDesc, &vendorLot, &lotPOLineID); err != nil {
		t.Fatalf("read created lot: %v", err)
	}
	wantDesc := "PO " + poNumber
	if lotDesc != wantDesc || vendorLot != "VENDOR-LOT-803" || !lotPOLineID.Valid || int(lotPOLineID.Int64) != lineID {
		t.Errorf("lot row = {desc:%q vendorLot:%q poLineID:%v}, want {%q VENDOR-LOT-803 %d}",
			lotDesc, vendorLot, lotPOLineID, wantDesc, lineID)
	}

	var invLotID sql.NullInt64
	h.queryRowContext(ctx,
		`SELECT lot_id FROM inventory_transaction WHERE po_line_id=$1 ORDER BY id DESC LIMIT 1`, lineID,
	).Scan(&invLotID)
	if !invLotID.Valid || int(invLotID.Int64) != lotID {
		t.Errorf("inventory_transaction.lot_id = %v, want %d", invLotID, lotID)
	}
}

func TestIntegration_POReceive_RejectsWrongStatus(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	_, poNumber, poCleanup := seedThrowawayPO(t, h, ctx) // status=draft
	defer poCleanup()
	numID, _ := strconv.Atoi(poNumber)

	rec := httptest.NewRecorder()
	h.POReceive(rec, withID(postForm("/po/{id}/receive", url.Values{"recv[1]": {"1"}}), numID))
	assertStatus(t, "receive on draft PO", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "Only a sent or partially-received PO") {
		t.Errorf("receive on draft PO: expected rejection message, got: %s", rec.Body.String())
	}
}

func TestIntegration_POApprovalAction_FullWorkflow(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx) // approval_status=not_submitted
	defer poCleanup()
	numID, _ := strconv.Atoi(poNumber)

	rec := httptest.NewRecorder()
	h.POApprovalAction(rec, withID(postForm("/po/{id}/approval", url.Values{"action": {"submit"}}), numID))
	assert302(t, "submit", rec)
	var approval string
	h.queryRowContext(ctx, "SELECT approval_status FROM purchase_order WHERE ID=$1", poID).Scan(&approval)
	if approval != "pending" {
		t.Errorf("after submit: approval_status = %q, want pending", approval)
	}

	// Reject without an authorized approver on the request context must be rejected.
	rec = httptest.NewRecorder()
	h.POApprovalAction(rec, withID(postForm("/po/{id}/approval", url.Values{"action": {"reject"}, "note": {"needs rework"}}), numID))
	assertStatus(t, "reject without approver", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "not authorized") {
		t.Errorf("reject without approver: expected authorization error, got: %s", rec.Body.String())
	}
	h.queryRowContext(ctx, "SELECT approval_status FROM purchase_order WHERE ID=$1", poID).Scan(&approval)
	if approval != "pending" {
		t.Errorf("after unauthorized reject: approval_status = %q, want unchanged pending", approval)
	}

	// Reject as an authorized approver.
	rec = httptest.NewRecorder()
	h.POApprovalAction(rec, approverCtx(withID(postForm("/po/{id}/approval",
		url.Values{"action": {"reject"}, "note": {"needs rework"}}), numID)))
	assert302(t, "reject as approver", rec)
	h.queryRowContext(ctx, "SELECT approval_status FROM purchase_order WHERE ID=$1", poID).Scan(&approval)
	if approval != "rejected" {
		t.Errorf("after reject: approval_status = %q, want rejected", approval)
	}
	var lastAction, lastNote string
	h.queryRowContext(ctx,
		`SELECT action, note FROM purchase_order_history WHERE po_id=$1 AND event_type='approval' ORDER BY id DESC LIMIT 1`,
		poID,
	).Scan(&lastAction, &lastNote)
	if lastAction != "rejected" || lastNote != "needs rework" {
		t.Errorf("history row = {action:%q note:%q}, want {rejected \"needs rework\"}", lastAction, lastNote)
	}

	// Resubmit after reject -> pending, then approve -> approved.
	rec = httptest.NewRecorder()
	h.POApprovalAction(rec, withID(postForm("/po/{id}/approval", url.Values{"action": {"submit"}}), numID))
	assert302(t, "resubmit after reject", rec)

	rec = httptest.NewRecorder()
	h.POApprovalAction(rec, approverCtx(withID(postForm("/po/{id}/approval", url.Values{"action": {"approve"}}), numID)))
	assert302(t, "approve as approver", rec)
	h.queryRowContext(ctx, "SELECT approval_status FROM purchase_order WHERE ID=$1", poID).Scan(&approval)
	if approval != "approved" {
		t.Errorf("after approve: approval_status = %q, want approved", approval)
	}
}
