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

	"github.com/shopspring/decimal"

	"arx/internal/inventory"
)

// Characterization tests for the inventory domain (#222): gaps the older integration tests
// left, written against the pre-sqlc code. Read-only against seed rows 3005/3007/3012/3013 and
// lots 8301–8306; anything written is rolled back or removed on cleanup.

// invTx opens a tx that is rolled back at cleanup (registered after the handler's, so it
// rolls back first).
func invTx(t *testing.T, h *Handler) *txLogger {
	t.Helper()
	tx, err := h.beginTx(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback() })
	return tx
}

func TestIntegration_InventoryLedgerView(t *testing.T) {
	h := liveHandler(t)

	rec := httptest.NewRecorder()
	h.PartTransactions(rec, withID(httptest.NewRequest(http.MethodGet, "/part/3007/transactions", nil), 3007))
	assertStatus(t, "PartTransactions", rec, http.StatusOK)
	body := rec.Body.String()

	// Seed ledger for 3007 (oldest→newest): receipt +20, issue -5, adjustment -1, count +2.
	// Shown newest first, each with the running balance as of that row.
	var last int
	for _, want := range []string{"Physical count - found 2 extra", "Cycle count correction", "Pulled for build", "Receipt against PO 5003"} {
		i := strings.Index(body, want)
		if i < 0 {
			t.Fatalf("ledger missing %q", want)
		}
		if i < last {
			t.Errorf("ledger row %q out of newest-first order", want)
		}
		last = i
	}
	for _, bal := range []string{">16.00<", ">14.00<", ">15.00<", ">20.00<"} {
		if !strings.Contains(body, bal) {
			t.Errorf("ledger missing running balance %s", bal)
		}
	}
	if !strings.Contains(body, "/part/3007/lots/8301") {
		t.Error("receipt row should link to its lot 8301")
	}
}

func TestIntegration_InventoryCreateLot(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx := invTx(t, h)

	type lotState struct {
		Part         int
		Number, Desc string
		Vendor       sql.NullString
		POLine       sql.NullInt64
		Source       sql.NullString
		Active       bool
		Notes        sql.NullString
		created      time.Time
	}
	read := func(id int) lotState {
		var s lotState
		if err := tx.QueryRowContext(ctx,
			`SELECT part_id, lot_number, lot_description, vendor_lot_number, po_line_id, source, is_active, notes, created_at FROM lot WHERE id=$1`,
			id).Scan(&s.Part, &s.Number, &s.Desc, &s.Vendor, &s.POLine, &s.Source, &s.Active, &s.Notes, &s.created); err != nil {
			t.Fatal(err)
		}
		return s
	}

	id, err := inventory.New(tx).CreateLot(ctx, 3007, inventory.LotCreate{LotNumber: "ITEST-222", VendorLot: "V-9", Description: "PO ITEST"}, &[]int{5504}[0])
	if err != nil {
		t.Fatal(err)
	}
	s := read(id)
	if s.Part != 3007 || s.Number != "ITEST-222" || s.Desc != "PO ITEST" || s.Vendor.String != "V-9" || s.POLine.Int64 != 5504 || !s.Active || s.Source.Valid || s.Notes.Valid {
		t.Errorf("explicit lot = %+v", s)
	}

	auto, err := inventory.New(tx).CreateLot(ctx, 3012, inventory.LotCreate{Description: "Build #1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s = read(auto)
	if s.Number != fmt.Sprint(auto) || s.Vendor.Valid || s.POLine.Valid || s.Desc != "Build #1" {
		t.Errorf("auto lot = %+v, want lot_number %d, NULL vendor/po_line", s, auto)
	}
}

func TestIntegration_InventoryRecordTxn(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx := invTx(t, h)
	req := userCtxTZ(httptest.NewRequest(http.MethodPost, "/", nil), "America/Los_Angeles")

	stock := func() float64 {
		var v float64
		if err := tx.QueryRowContext(ctx, `SELECT stock_on_hand FROM part WHERE id=3002`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := stock()
	type row struct {
		Type, User     string
		Qty            float64
		Date           string
		Ref, Note      sql.NullString
		PO, Lot, Build sql.NullInt64
	}
	last := func() (r row) {
		if err := tx.QueryRowContext(ctx,
			`SELECT txn_type, username, qty::float8, txn_date::text, reference, note, po_line_id, lot_id, build_id
			 FROM inventory_transaction WHERE part_id=3002 ORDER BY id DESC LIMIT 1`).
			Scan(&r.Type, &r.User, &r.Qty, &r.Date, &r.Ref, &r.Note, &r.PO, &r.Lot, &r.Build); err != nil {
			t.Fatal(err)
		}
		return
	}

	day := time.Date(2026, 3, 4, 0, 0, 0, 0, time.Local)
	if err := h.recordInventoryTxn(req, tx, 3002, "adjustment", d(-2.5), day, "", "", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	r := last()
	if r.Type != "adjustment" || r.User != h.actorName(req) || r.Qty != -2.5 || r.Date != "2026-03-04" || r.Ref.Valid || r.Note.Valid || r.PO.Valid || r.Lot.Valid || r.Build.Valid {
		t.Errorf("blank-optionals row = %+v", r)
	}
	if got := stock(); got != before-2.5 {
		t.Errorf("stock_on_hand = %v, want %v", got, before-2.5)
	}

	po, lot, build := 5504, 8301, 8201
	if err := h.recordInventoryTxn(req, tx, 3002, "receipt", d(4), day, "REF", "a note", &po, &lot, &build); err != nil {
		t.Fatal(err)
	}
	r = last()
	if r.Ref.String != "REF" || r.Note.String != "a note" || r.PO.Int64 != 5504 || r.Lot.Int64 != 8301 || r.Build.Int64 != 8201 {
		t.Errorf("full row = %+v", r)
	}
	if got := stock(); got != before+1.5 {
		t.Errorf("stock_on_hand = %v, want %v", got, before+1.5)
	}
}

func TestIntegration_InventoryAppendLotNote(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx := invTx(t, h)

	id, err := inventory.New(tx).CreateLot(ctx, 3007, inventory.LotCreate{Description: "itest-222 note"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	notes := func() sql.NullString {
		var n sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT notes FROM lot WHERE id=$1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// The raw CONCAT(notes, $2) left $2 untyped, which Postgres rejected, so no lot note could
	// ever be appended before this conversion (#222).
	today := userToday(h)
	if err := h.appendLotNote(ctx, tx, id, "  first  ", "bob"); err != nil {
		t.Fatal(err)
	}
	first := fmt.Sprintf("[bob %s] first", today)
	if got := notes(); got.String != first {
		t.Errorf("after first append notes = %q, want %q", got.String, first)
	}
	if err := h.appendLotNote(ctx, tx, id, "second", "amy"); err != nil {
		t.Fatal(err)
	}
	if got, want := notes().String, first+"\n\n"+fmt.Sprintf("[amy %s] second", today); got != want {
		t.Errorf("after second append notes = %q, want %q", got, want)
	}
}

func TestIntegration_InventoryDescendantTrace(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	type node struct {
		Type   string
		ID     int
		Number string
		Depth  int
		Qty    float64
		Vendor bool
	}
	flat := func(ns []inventory.TraceNode) (out []node) {
		for _, n := range ns {
			out = append(out, node{n.NodeType, n.ID, n.Number, n.Depth, n.Qty.InexactFloat64(), n.IsVendorLot})
		}
		return
	}
	// Seed edges: lot 8301 → lot 8302 (1) → lot 8306 (1); lot 8301 → unit 8501 (2).
	got, err := h.genealogyTrace(ctx, 8301, "lot", false)
	if err != nil {
		t.Fatal(err)
	}
	want := []node{{"lot", 8302, "8302", 0, 1, false}, {"lot", 8306, "8306", 1, 1, false}, {"unit", 8501, "SN-3013-001", 0, 2, false}}
	if fmt.Sprint(flat(got)) != fmt.Sprint(want) {
		t.Errorf("descendants of lot 8301:\n got %v\nwant %v", flat(got), want)
	}
	// Unit 8503 (unit endpoint) feeds unit 8501.
	got, err = h.genealogyTrace(ctx, 8503, "unit", false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []node{{"unit", 8501, "SN-3013-001", 0, 1, false}}; fmt.Sprint(flat(got)) != fmt.Sprint(want) {
		t.Errorf("descendants of unit 8503: got %v want %v", flat(got), want)
	}
	// Ancestors of unit 8501 walked together with its lot 8306: parent unit 8503, raw lot 8301
	// (a vendor lot, leaf), and lot 8306's own chain, each node expanded once.
	got, err = h.genealogyTraceRoots(ctx, []traceRoot{{8501, "unit"}, {8306, "lot"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	want = []node{
		{"lot", 8301, "8301", 0, 2, true}, {"unit", 8503, "SN-3005-001", 0, 1, false},
		{"lot", 8302, "8302", 0, 1, false}, {"lot", 8301, "8301", 1, 1, true},
		{"lot", 8303, "8303", 0, 1, false},
	}
	if fmt.Sprint(flat(got)) != fmt.Sprint(want) {
		t.Errorf("multi-root ancestors:\n got %v\nwant %v", flat(got), want)
	}
	// Nothing feeds a raw vendor lot.
	if got, err := h.genealogyTrace(ctx, 8301, "lot", true); err != nil || len(got) != 0 {
		t.Errorf("ancestors of vendor lot 8301 = %v, %v; want none", got, err)
	}
}

// TestIntegration_InventoryTraceShapes (#657): a node reached by several paths is listed each time but
// expanded once, a loop ends, and lots and units mix, in both directions with one query each.
func TestIntegration_InventoryTraceShapes(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx, err := h.beginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()

	names := map[inventory.TraceRoot]string{}
	add := func(nodeType, name string) inventory.TraceRoot {
		q := `INSERT INTO lot (part_id, lot_number, lot_description) VALUES (3007, $1, 'itest') RETURNING id`
		if nodeType == "unit" {
			q = `INSERT INTO unit (part_id, serial_number, source) VALUES (3013, $1, 'test') RETURNING id`
		}
		n := inventory.TraceRoot{NodeType: nodeType}
		if err := tx.QueryRowContext(ctx, q, "ITEST-657-"+name).Scan(&n.ID); err != nil {
			t.Fatal(err)
		}
		names[n] = name
		return n
	}
	link := func(parent, child inventory.TraceRoot, qty int) {
		q := fmt.Sprintf(`INSERT INTO genealogy (parent_%s_id, child_%s_id, qty_consumed) VALUES ($1, $2, $3)`, parent.NodeType, child.NodeType)
		if _, err := tx.ExecContext(ctx, q, parent.ID, child.ID, qty); err != nil {
			t.Fatal(err)
		}
	}
	a, b, c, d := add("lot", "A"), add("lot", "B"), add("lot", "C"), add("lot", "D")
	u, v := add("unit", "U"), add("unit", "V")
	link(a, c, 2) // inserted before a→b: siblings are ordered by id, not by edge
	link(a, b, 1)
	link(a, u, 3)
	link(b, d, 4)
	link(c, d, 5) // d is reached through b and c
	link(d, u, 6) // u is reached through a and d
	link(u, v, 7)
	link(v, a, 8) // closes a loop back to a

	for _, tc := range []struct {
		name      string
		roots     []inventory.TraceRoot
		ancestors bool
		want      string // name:depth:qty
	}{
		{"descendants", []inventory.TraceRoot{a}, false, "B:0:1 D:1:4 U:2:6 V:3:7 A:4:8 C:0:2 D:1:5 U:0:3"},
		{"ancestors", []inventory.TraceRoot{d}, true, "B:0:4 A:1:1 V:2:8 U:3:7 A:4:3 D:4:6 C:0:5 A:1:2"},
		{"unit with its lot", []inventory.TraceRoot{v, d}, true, "U:0:7 A:1:3 V:2:8 D:1:6 B:0:4 A:1:1 C:0:5 A:1:2"},
	} {
		sctx, st := withStats(ctx)
		nodes, err := inventory.New(tx).Trace(sctx, tc.roots, tc.ancestors)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var got []string
		for _, n := range nodes {
			got = append(got, fmt.Sprintf("%s:%d:%s", names[inventory.TraceRoot{ID: n.ID, NodeType: n.NodeType}], n.Depth, n.Qty))
		}
		if g := strings.Join(got, " "); g != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, g, tc.want)
		}
		if st.queries != 1 {
			t.Errorf("%s: %d queries, want 1", tc.name, st.queries)
		}
	}
}

func TestIntegration_InventoryPartCards(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	lots, n, err := h.inventory().ListRecentPartLots(ctx, 3007, 1)
	if err != nil || len(lots) != 1 || lots[0].ID != 8303 || lots[0].PartNumber == "" || lots[0].LotDescription != "Cycle count - unlabeled found lot" || lots[0].VendorLot != "" {
		t.Errorf("recentPartLots(3007,1) = %+v, %v; want just lot 8303 with part fields", lots, err)
	}
	if n != 2 { // total ignores the limit
		t.Errorf("recentPartLots(3007,1) total = %d; want 2", n)
	}
	if lots, n, err := h.inventory().ListRecentPartLots(ctx, 3005, 5); err != nil || len(lots) != 0 || n != 0 {
		t.Errorf("recentPartLots(3005,5) = %+v, %d, %v; want empty, 0", lots, n, err)
	}
	if units, n, err := h.inventory().ListRecentPartUnits(ctx, 3005, 1); err != nil || len(units) != 1 || n != 2 {
		t.Errorf("recentPartUnits(3005,1) = %+v, %d, %v; want one row, total 2", units, n, err)
	}
	if units, n, err := h.inventory().ListRecentPartUnits(ctx, 3002, 5); err != nil || len(units) != 0 || n != 0 {
		t.Errorf("recentPartUnits(3002,5) = %+v, %d, %v; want empty, 0", units, n, err)
	}
	units, _, err := h.inventory().ListRecentPartUnits(ctx, 3005, 5)
	if err != nil || len(units) != 2 || units[0].ID != 8504 || units[1].ID != 8503 {
		t.Fatalf("recentPartUnits(3005,5) = %+v, %v; want [8504 8503]", units, err)
	}
	if u := units[0]; !u.IsManual() || u.LotID != nil || u.BuildID != nil || u.LotNumber != "" || u.SerialNumber != "SN-3005-MANUAL-1" {
		t.Errorf("manual unit 8504 = %+v", u)
	}
	if u := units[1]; u.IsManual() || u.LotID != nil || u.BuildID == nil || *u.BuildID != 8201 {
		t.Errorf("test unit 8503 = %+v", u)
	}
	u, found, err := h.inventory().GetUnit(ctx, 8501)
	if err != nil || !found || u.LotID == nil || *u.LotID != 8306 || u.LotNumber != "8306" || u.PartNumber == "" {
		t.Errorf("fetchUnitRow(8501) = %+v, %v, %v; want lot 8306 joined", u, found, err)
	}
	if _, found, err := h.inventory().GetUnit(ctx, 999999999); err != nil || found {
		t.Errorf("fetchUnitRow(missing) found=%v err=%v", found, err)
	}
}

func TestIntegration_InventoryBuildOptions(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	builds, err := h.inventory().ListBuildOptions(ctx, 3005)
	if err != nil {
		t.Fatal(err)
	}
	var label string
	for _, b := range builds {
		if b.ID == 8201 {
			label = b.Label
		}
	}
	if label != "Build #8201 — qty 1 — 2026-05-25" {
		t.Errorf("activeBuildsForPart(3005) label for 8201 = %q", label)
	}
	b, err := h.inventory().GetBuildOption(ctx, 8202)
	if err != nil || b == nil || b.Label != "Build #8202 — qty 1 — 2026-05-25" {
		t.Errorf("fetchBuildOption(8202) = %+v, %v", b, err)
	}
	if b, err := h.inventory().GetBuildOption(ctx, 999999999); err != nil || b != nil {
		t.Errorf("fetchBuildOption(missing) = %+v, %v; want nil, nil", b, err)
	}
}

func TestIntegration_InventoryUnitCreateUpdate(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	// Manual unit linked to build 8201 (a build of part 3005), no lot.
	serial := smokeUniq("SN-222")
	rec := httptest.NewRecorder()
	h.UnitCreate(rec, withID(postForm("/part/3005/units", url.Values{"serial_number": {serial}, "build_id": {"8201"}}), 3005))
	assertStatus(t, "UnitCreate(build link)", rec, http.StatusSeeOther)
	var unitID int
	var lot, build sql.NullInt64
	var source string
	var active bool
	if err := h.queryRowContext(ctx, `SELECT id, lot_id, build_id, source, is_active FROM unit WHERE part_id=3005 AND serial_number=$1`, serial).
		Scan(&unitID, &lot, &build, &source, &active); err != nil {
		t.Fatalf("unit not created: %v", err)
	}
	t.Cleanup(func() { smokeExec(ctx, h, `DELETE FROM unit WHERE id=$1`, unitID) })
	if lot.Valid || build.Int64 != 8201 || source != "manual" || !active {
		t.Errorf("unit = lot %v build %v source %q active %v", lot, build, source, active)
	}
	if loc := rec.Header().Get("Location"); loc != fmt.Sprintf("/part/3005/units/%d", unitID) {
		t.Errorf("redirect = %q", loc)
	}

	// A lot of a different part is rejected before anything is written.
	rec = httptest.NewRecorder()
	h.UnitCreate(rec, withID(postForm("/part/3005/units", url.Values{"serial_number": {serial + "-x"}, "lot_id": {"8301"}}), 3005))
	assertStatus(t, "UnitCreate(foreign lot)", rec, http.StatusBadRequest)
	// Blank serial.
	rec = httptest.NewRecorder()
	h.UnitCreate(rec, withID(postForm("/part/3005/units", url.Values{"serial_number": {""}}), 3005))
	if !strings.Contains(rec.Body.String(), "Serial # is required.") {
		t.Errorf("blank serial: %s", rec.Body.String())
	}

	state := func() (string, bool) {
		var s string
		var a bool
		if err := h.queryRowContext(ctx, `SELECT serial_number, is_active FROM unit WHERE id=$1`, unitID).Scan(&s, &a); err != nil {
			t.Fatal(err)
		}
		return s, a
	}
	update := func(part int, vals url.Values) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.UnitUpdate(rec, withPath(postForm(fmt.Sprintf("/part/%d/units/%d", part, unitID), vals), "id", strconv.Itoa(part), "unitID", strconv.Itoa(unitID)))
		return rec
	}

	// Unlocked: serial and scrap toggle both save (is_active absent = scrapped).
	assertStatus(t, "UnitUpdate(unlocked)", update(3005, url.Values{"serial_number": {serial + "-r"}}), http.StatusSeeOther)
	if s, a := state(); s != serial+"-r" || a {
		t.Errorf("after unlocked update: serial %q active %v", s, a)
	}
	// Blank serial refused while unlocked.
	if body := update(3005, url.Values{"serial_number": {""}, "is_active": {"1"}}).Body.String(); !strings.Contains(body, "Serial # is required.") {
		t.Errorf("unlocked blank serial: %s", body)
	}
	// Wrong part.
	if body := update(3013, url.Values{"serial_number": {"nope"}}).Body.String(); !strings.Contains(body, "Unit not found for this part") {
		t.Errorf("wrong-part update: %s", body)
	}
	// Duplicate serial → friendly message.
	if body := update(3005, url.Values{"serial_number": {"SN-3005-001"}}).Body.String(); !strings.Contains(body, "A unit with this serial already exists for this part.") {
		t.Errorf("duplicate serial: %s", body)
	}

	// Locked: a locked record now points at the unit, so the serial is frozen but scrap still saves.
	var recID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active, unit_id) VALUES (6001, 3005, $1, 'x', 'x', '', '', TRUE, TRUE, $2) RETURNING id`,
		serial, unitID).Scan(&recID); err != nil {
		t.Fatalf("seed locked record (ArxDev may need reseed): %v", err)
	}
	t.Cleanup(func() { smokeExec(ctx, h, `DELETE FROM form_record WHERE id=$1`, recID) })
	assertStatus(t, "UnitUpdate(locked)", update(3005, url.Values{"serial_number": {"changed"}, "is_active": {"1"}}), http.StatusSeeOther)
	if s, a := state(); s != serial+"-r" || !a {
		t.Errorf("after locked update: serial %q active %v; want serial unchanged, active", s, a)
	}
}

func TestIntegration_InventoryLotUpdateWrongPart(t *testing.T) {
	h := liveHandler(t)

	rec := httptest.NewRecorder()
	h.LotUpdate(rec, withPath(postForm("/part/3012/lots/8301", url.Values{"lot_description": {"hijack"}}), "id", "3012", "lotID", "8301"))
	if !strings.Contains(rec.Body.String(), "Lot not found for this part") {
		t.Errorf("LotUpdate wrong part: %s", rec.Body.String())
	}
	var desc string
	if err := h.queryRowContext(context.Background(), `SELECT lot_description FROM lot WHERE id=8301`).Scan(&desc); err != nil || desc != "PO 5003" {
		t.Errorf("lot 8301 description = %q, %v; want unchanged", desc, err)
	}
}

func TestIntegration_InventoryRecordLinkage(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	var retired int
	if err := h.queryRowContext(ctx,
		`INSERT INTO lot (part_id, lot_number, lot_description, is_active) VALUES (3007, 'ITEST-RETIRED', 'itest-222', FALSE) RETURNING id`).Scan(&retired); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { smokeExec(ctx, h, `DELETE FROM lot WHERE id=$1`, retired) })

	args := func(part int, vals url.Values) (*int, *int, error) {
		r := postForm("/x", vals)
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		return h.recordLinkageArgs(r, h.inventory(), part)
	}
	// A retired lot of the part is still accepted; blank fields stay nil.
	lot, build, err := args(3007, url.Values{"lot_id": {fmt.Sprint(retired)}})
	if err != nil || lot == nil || *lot != retired || build != nil {
		t.Errorf("retired lot: got %v, %v, %v", lot, build, err)
	}
	lot, build, err = args(3005, url.Values{"build_id": {"8201"}})
	if err != nil || lot != nil || build == nil || *build != 8201 {
		t.Errorf("build: got %v, %v, %v", lot, build, err)
	}
	if _, _, err := args(3005, url.Values{"lot_id": {"8301"}}); err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Errorf("foreign lot: err = %v", err)
	}
	if _, _, err := args(3005, url.Values{"build_id": {"8202"}}); err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Errorf("foreign build: err = %v", err)
	}
	if _, _, err := args(3005, url.Values{"lot_id": {"abc"}}); err == nil || !strings.Contains(err.Error(), "invalid selection") {
		t.Errorf("non-numeric lot: err = %v", err)
	}
}

// resolveUnitID is ResolveTestUnit on a path that always yields a unit (a build/lot pick, or a no-BOM
// part); no unit is an error.
func resolveUnitID(ctx context.Context, inv *inventory.Service, partID int, serial string, buildID, lotID *int) (int, error) {
	id, err := inv.ResolveTestUnit(ctx, partID, serial, buildID, lotID)
	if id == nil {
		if err == nil {
			err = fmt.Errorf("ResolveTestUnit(%d, %q) returned no unit", partID, serial)
		}
		return 0, err
	}
	return *id, err
}

func TestIntegration_InventoryUpsertUnitForRecord(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx := invTx(t, h)

	serial := smokeUniq("SN-222U")
	build8201, b8202 := 8201, 8202
	first, err := resolveUnitID(ctx, inventory.New(tx), 3005, serial, &build8201, nil)
	if err != nil {
		t.Fatal(err)
	}
	var lot, build sql.NullInt64
	var source string
	if err := tx.QueryRowContext(ctx, `SELECT lot_id, build_id, source FROM unit WHERE id=$1`, first).Scan(&lot, &build, &source); err != nil {
		t.Fatal(err)
	}
	if lot.Valid || build.Int64 != 8201 || source != "test" {
		t.Errorf("new unit = lot %v build %v source %q", lot, build, source)
	}
	// A retest with different provenance reuses the unit and leaves its provenance alone.
	again, err := resolveUnitID(ctx, inventory.New(tx), 3005, serial, &b8202, nil)
	if err != nil || again != first {
		t.Errorf("second upsert = %d, %v; want %d", again, err, first)
	}
}

// An existing unit is re-linked with its provenance untouched (#263).
func TestIntegration_InventoryUpsertTestUnit_ExistingSeedSerial(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx := invTx(t, h)

	row := func() (build, lot sql.NullInt64, source string) {
		t.Helper()
		if err := tx.QueryRowContext(ctx, `SELECT build_id, lot_id, source FROM unit WHERE id=8503`).Scan(&build, &lot, &source); err != nil {
			t.Fatal(err)
		}
		return
	}
	b0, l0, s0 := row()
	b8202 := 8202
	id, err := resolveUnitID(ctx, inventory.New(tx), 3005, "SN-3005-001", &b8202, nil)
	if err != nil || id != 8503 {
		t.Fatalf("upsert seed serial = %d, %v; want 8503", id, err)
	}
	if b1, l1, s1 := row(); b1 != b0 || l1 != l0 || s1 != s0 {
		t.Errorf("seed unit changed: build %v->%v lot %v->%v source %q->%q", b0, b1, l0, l1, s0, s1)
	}
}

// A no-BOM part's ResolveTestUnit with no pick mints a source='test' unit with lot_id/build_id both
// NULL when none exists yet (#452).
func TestIntegration_InventoryFindOrCreateTestUnit_CreatesWhenAbsent(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	partID, _ := noBOMSerialPart(t, h)
	tx := invTx(t, h)

	serial := smokeUniq("SN-452-FOC")
	id, err := resolveUnitID(ctx, inventory.New(tx), partID, serial, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var lot, build sql.NullInt64
	var source string
	if err := tx.QueryRowContext(ctx, `SELECT lot_id, build_id, source FROM unit WHERE id=$1`, id).Scan(&lot, &build, &source); err != nil {
		t.Fatal(err)
	}
	if lot.Valid || build.Valid || source != "test" {
		t.Errorf("new unit lot=%v build=%v source=%q, want NULL/NULL/\"test\"", lot, build, source)
	}
}

// Unlike a pick's upsert, a no-BOM part's ResolveTestUnit with no pick leaves an EXISTING unit's
// source/provenance completely untouched — a plain no-pick save must not flip a 'manual' unit (#799)
// to 'test' (#422), nor fill its NULL lot/build from nothing.
func TestIntegration_InventoryFindOrCreateTestUnit_PreservesExistingUnit(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	partID, _ := noBOMSerialPart(t, h)
	tx := invTx(t, h)

	serial := smokeUniq("SN-452-FOC2")
	manualID, err := inventory.New(tx).CreateManualUnit(ctx, partID, serial, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	id, err := resolveUnitID(ctx, inventory.New(tx), partID, serial, nil, nil)
	if err != nil || id != manualID {
		t.Fatalf("ResolveTestUnit = %d, %v; want %d", id, err, manualID)
	}
	var lot, build sql.NullInt64
	var source string
	if err := tx.QueryRowContext(ctx, `SELECT lot_id, build_id, source FROM unit WHERE id=$1`, id).Scan(&lot, &build, &source); err != nil {
		t.Fatal(err)
	}
	if lot.Valid || build.Valid || source != "manual" {
		t.Errorf("existing unit lot=%v build=%v source=%q, want unchanged NULL/NULL/\"manual\"", lot, build, source)
	}
}

// The same serial on two parts is two units (#263).
func TestIntegration_InventoryUpsertTestUnit_SamePartSerialDifferentPart(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx := invTx(t, h)

	serial := smokeUniq("SN-263P")
	b1, b2 := 8201, 8202
	a, err := resolveUnitID(ctx, inventory.New(tx), 3005, serial, &b1, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := resolveUnitID(ctx, inventory.New(tx), 3012, serial, &b2, nil)
	if err != nil || a == b {
		t.Errorf("units = %d, %d (err %v); want two different ids", a, b, err)
	}
}

// Two transactions saving the same new serial at once: the second links to the unit the first
// created instead of failing on uq_unit_serial (#263). Returns both ids and the second's error.
func concurrentUpsertSameSerial(t *testing.T, h *Handler, serial string, build1, build2 *int) (id1, id2 int, err2 error) {
	t.Helper()
	ctx := context.Background()
	t.Cleanup(func() { smokeExec(ctx, h, `DELETE FROM unit WHERE part_id=3005 AND serial_number=$1`, serial) })

	tx1, err := h.beginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx1.Rollback()
	tx2, err := h.beginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx2.Rollback()

	if id1, err = resolveUnitID(ctx, inventory.New(tx1), 3005, serial, build1, nil); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		id2, err2 = resolveUnitID(ctx, inventory.New(tx2), 3005, serial, build2, nil)
	}()
	time.Sleep(300 * time.Millisecond) // let tx2 run past any existence check and block on tx1's row
	if err := tx1.Commit(); err != nil {
		t.Fatal(err)
	}
	<-done
	if err2 == nil {
		if err := tx2.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	return id1, id2, err2
}

func TestIntegration_InventoryUpsertTestUnit_Concurrent(t *testing.T) {
	h := liveHandler(t)
	serial := smokeUniq("SN-263C")
	b := 8201

	id1, id2, err2 := concurrentUpsertSameSerial(t, h, serial, &b, &b)
	if err2 != nil || id2 != id1 {
		t.Fatalf("second save = %d, %v; want %d, nil", id2, err2, id1)
	}
	var n int
	if err := h.queryRowContext(context.Background(), `SELECT count(*) FROM unit WHERE part_id=3005 AND serial_number=$1`, serial).Scan(&n); err != nil || n != 1 {
		t.Errorf("units for serial = %d, %v; want 1", n, err)
	}
}

func TestIntegration_InventoryUpsertTestUnit_ConcurrentProvenanceKept(t *testing.T) {
	h := liveHandler(t)
	serial := smokeUniq("SN-263K")
	b, b2 := 8201, 8202

	id1, id2, err2 := concurrentUpsertSameSerial(t, h, serial, &b, &b2)
	if err2 != nil || id2 != id1 {
		t.Fatalf("second save = %d, %v; want %d, nil", id2, err2, id1)
	}
	var build sql.NullInt64
	var source string
	if err := h.queryRowContext(context.Background(), `SELECT build_id, source FROM unit WHERE id=$1`, id1).Scan(&build, &source); err != nil {
		t.Fatal(err)
	}
	if build.Int64 != 8201 || source != "test" {
		t.Errorf("unit build %v source %q; want 8201, test", build, source)
	}
}

// lot, unit and build share trace_id_seq (#420): a number names exactly one record.
func TestIntegration_TraceIDsSharedAcrossLotUnitBuild(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	tx := invTx(t, h)
	inv := inventory.New(tx)
	buildID, err := inv.CreateBuild(ctx, 3005, decimal.NewFromInt(1), time.Now(), "itest", "")
	if err != nil {
		t.Fatal(err)
	}
	lotID, err := inv.CreateLot(ctx, 3007, inventory.LotCreate{Description: "itest shared id"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	unitID, err := inv.CreateManualUnit(ctx, 3005, smokeUniq("U"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if buildID == lotID || buildID == unitID || lotID == unitID {
		t.Errorf("ids not distinct: build %d, lot %d, unit %d", buildID, lotID, unitID)
	}
	if !(buildID < lotID && lotID < unitID) {
		t.Errorf("ids not drawn in creation order from one sequence: build %d, lot %d, unit %d", buildID, lotID, unitID)
	}

	// No id is shared across the three tables, seed and new rows alike.
	var rows, distinct int
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*), count(DISTINCT id)
		FROM (SELECT id FROM lot UNION ALL SELECT id FROM unit UNION ALL SELECT id FROM build) a`).Scan(&rows, &distinct); err != nil {
		t.Fatal(err)
	}
	if rows != distinct {
		t.Errorf("%d lot/unit/build rows but %d distinct ids", rows, distinct)
	}
}

// An existing unit keeps the provenance it was created with (#422): a later upsert never overwrites it.
func TestIntegration_InventoryUpsertTestUnit_KeepsExistingProvenance(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx := invTx(t, h)

	serial := smokeUniq("SN-422K")
	b1, b2 := 8201, 8202
	id, err := resolveUnitID(ctx, inventory.New(tx), 3005, serial, &b1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := resolveUnitID(ctx, inventory.New(tx), 3005, serial, &b2, nil); err != nil || again != id {
		t.Fatalf("second upsert = %d, %v; want %d", again, err, id)
	}
	var build sql.NullInt64
	var source string
	if err := tx.QueryRowContext(ctx, `SELECT build_id, source FROM unit WHERE id=$1`, id).Scan(&build, &source); err != nil {
		t.Fatal(err)
	}
	if build.Int64 != 8201 || source != "test" {
		t.Errorf("unit build %v source %q; want 8201, test", build, source)
	}
}

// A hand-added unit with no provenance is enriched by a test record's pick and becomes a test unit (#422).
func TestIntegration_InventoryUpsertTestUnit_FillsNullProvenanceOnManualUnit(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx := invTx(t, h)

	serial := smokeUniq("SN-422F")
	manual, err := inventory.New(tx).CreateManualUnit(ctx, 3005, serial, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := 8201
	id, err := resolveUnitID(ctx, inventory.New(tx), 3005, serial, &b, nil)
	if err != nil || id != manual {
		t.Fatalf("upsert = %d, %v; want %d", id, err, manual)
	}
	var build sql.NullInt64
	var source string
	if err := tx.QueryRowContext(ctx, `SELECT build_id, source FROM unit WHERE id=$1`, id).Scan(&build, &source); err != nil {
		t.Fatal(err)
	}
	if build.Int64 != 8201 || source != "test" {
		t.Errorf("unit build %v source %q; want 8201, test", build, source)
	}
}

// Only the NULL side is filled: an existing build stays while a missing lot is supplied (#422).
func TestIntegration_InventoryUpsertTestUnit_FillsOnlyNullSide(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx := invTx(t, h)

	serial := smokeUniq("SN-422N")
	b1, b2, lot := 8201, 8202, 8301
	id, err := inventory.New(tx).CreateManualUnit(ctx, 3005, serial, nil, &b1)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := resolveUnitID(ctx, inventory.New(tx), 3005, serial, &b2, &lot); err != nil || got != id {
		t.Fatalf("upsert = %d, %v; want %d", got, err, id)
	}
	var gotLot, gotBuild sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT lot_id, build_id FROM unit WHERE id=$1`, id).Scan(&gotLot, &gotBuild); err != nil {
		t.Fatal(err)
	}
	if gotBuild.Int64 != 8201 || gotLot.Int64 != 8301 {
		t.Errorf("unit lot %v build %v; want lot 8301, build 8201", gotLot, gotBuild)
	}
}

// With no pick, a part that has a BOM resolves the existing unit for (part, serial) only (#422).
func TestIntegration_InventoryFindUnitIDBySerial(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx := invTx(t, h)

	inv := inventory.New(tx)
	if id, err := inv.ResolveTestUnit(ctx, 3005, "SN-3005-001", nil, nil); err != nil || id == nil || *id != 8503 {
		t.Errorf("seed serial = %v, %v; want 8503", id, err)
	}
	if id, err := inv.ResolveTestUnit(ctx, 3005, smokeUniq("SN-NONE"), nil, nil); err != nil || id != nil {
		t.Errorf("unknown serial = %v, %v; want nil", id, err)
	}
	if id, err := inv.ResolveTestUnit(ctx, 3012, "SN-3005-001", nil, nil); err != nil || id != nil {
		t.Errorf("same serial on another part = %v, %v; want nil", id, err)
	}
}

// A build/lot pick finds or creates the unit with that provenance (#524).
func TestIntegration_InventoryResolveTestUnit_PickUpserts(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx := invTx(t, h)

	b8201 := 8201
	id, err := inventory.New(tx).ResolveTestUnit(ctx, 3005, smokeUniq("SN-G3-UP"), &b8201, nil)
	if err != nil || id == nil {
		t.Fatalf("ResolveTestUnit = %v, %v; want a unit", id, err)
	}
	var lot, build sql.NullInt64
	var source string
	if err := tx.QueryRowContext(ctx, `SELECT lot_id, build_id, source FROM unit WHERE id=$1`, *id).Scan(&lot, &build, &source); err != nil {
		t.Fatal(err)
	}
	if lot.Valid || build.Int64 != 8201 || source != "test" {
		t.Errorf("unit lot=%v build=%v source=%q, want NULL/8201/test", lot, build, source)
	}
}

// With no pick, a part with no BOM mints a provenance-less test unit (#452, #524).
func TestIntegration_InventoryResolveTestUnit_NoBOMMintsWithoutProvenance(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	partID, _ := noBOMSerialPart(t, h)
	tx := invTx(t, h)

	id, err := inventory.New(tx).ResolveTestUnit(ctx, partID, smokeUniq("SN-G3-NB"), nil, nil)
	if err != nil || id == nil {
		t.Fatalf("ResolveTestUnit = %v, %v; want a unit", id, err)
	}
	var lot, build sql.NullInt64
	var source string
	if err := tx.QueryRowContext(ctx, `SELECT lot_id, build_id, source FROM unit WHERE id=$1`, *id).Scan(&lot, &build, &source); err != nil {
		t.Fatal(err)
	}
	if lot.Valid || build.Valid || source != "test" {
		t.Errorf("unit lot=%v build=%v source=%q, want NULL/NULL/test", lot, build, source)
	}
}

// With no pick, a part that has a BOM only looks the unit up and never mints one (#422, #524).
func TestIntegration_InventoryResolveTestUnit_BOMWithoutPickOnlyLooksUp(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	tx := invTx(t, h)

	inv := inventory.New(tx)
	if id, err := inv.ResolveTestUnit(ctx, 3005, "SN-3005-001", nil, nil); err != nil || id == nil || *id != 8503 {
		t.Errorf("seed serial = %v, %v; want 8503", id, err)
	}
	serial := smokeUniq("SN-G3-LU")
	if id, err := inv.ResolveTestUnit(ctx, 3005, serial, nil, nil); err != nil || id != nil {
		t.Errorf("unknown serial = %v, %v; want nil", id, err)
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM unit WHERE part_id=3005 AND serial_number=$1`, serial).Scan(&n); err != nil || n != 0 {
		t.Errorf("units minted = %d, %v; want 0", n, err)
	}
}

// Read-only — no cleanup. Covers lotsForPart + scanLotRow + lotRowSelect + PartLots.
func TestIntegration_LotsForPart(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	lots, err := h.inventory().ListPartLots(ctx, 3007)
	if err != nil {
		t.Fatalf("lotsForPart(3007): %v", err)
	}
	if len(lots) != 2 {
		t.Fatalf("lotsForPart(3007): len = %d, want 2", len(lots))
	}
	// Newest first: 8303 (2026-05-22) before 8301 (2026-05-15).
	if lots[0].ID != 8303 || lots[1].ID != 8301 {
		t.Fatalf("lotsForPart(3007) order = [%d,%d], want [8303,8301]", lots[0].ID, lots[1].ID)
	}
	for _, lr := range lots {
		if lr.PartID != 3007 || lr.PartNumber != "RAW-1002" {
			t.Errorf("lot %d: PartID=%d PartNumber=%q, want 3007/RAW-1002", lr.ID, lr.PartID, lr.PartNumber)
		}
	}
	if lots[1].VendorLot != "SS304-LOT-0088" {
		t.Errorf("lot 8301.VendorLot = %q, want %q", lots[1].VendorLot, "SS304-LOT-0088")
	}
	if lots[1].LotDescription != "PO 5003" {
		t.Errorf("lot 8301.LotDescription = %q, want %q", lots[1].LotDescription, "PO 5003")
	}
	if lots[0].VendorLot != "" {
		t.Errorf("lot 8303.VendorLot = %q, want \"\" (NULL)", lots[0].VendorLot)
	}
	if lots[0].LotDescription != "Cycle count - unlabeled found lot" {
		t.Errorf("lot 8303.LotDescription = %q, want %q", lots[0].LotDescription, "Cycle count - unlabeled found lot")
	}

	empty, err := h.inventory().ListPartLots(ctx, 3099999)
	if err != nil {
		t.Fatalf("lotsForPart(no lots): %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("lotsForPart(no lots): len = %d, want 0", len(empty))
	}

	rec := httptest.NewRecorder()
	h.PartLots(rec, withID(httptest.NewRequest(http.MethodGet, "/part/3007/lots", nil), 3007))
	if rec.Code != http.StatusOK {
		t.Fatalf("PartLots(3007): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"8301", "8303", "RAW-1002"} {
		if !strings.Contains(body, want) {
			t.Errorf("PartLots(3007): body missing %q", want)
		}
	}

	rec2 := httptest.NewRecorder()
	h.PartLots(rec2, withID(httptest.NewRequest(http.MethodGet, "/part/3005/lots", nil), 3005))
	if !strings.Contains(rec2.Body.String(), "does not apply to") {
		t.Errorf("PartLots(3005, not lot-tracked): expected tab-not-applicable error, got body: %s", rec2.Body.String())
	}
}

// Read-only — no cleanup. Covers fetchLotRow directly.
func TestIntegration_FetchLotRow(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	lr, found, err := h.inventory().GetLot(ctx, 8301)
	if err != nil {
		t.Fatalf("fetchLotRow(8301): %v", err)
	}
	if !found {
		t.Fatalf("fetchLotRow(8301): found = false, want true")
	}
	if lr.PartID != 3007 || lr.LotNumber != "8301" || !lr.IsActive {
		t.Errorf("fetchLotRow(8301) = %+v, want PartID=3007 LotNumber=8301 IsActive=true", lr)
	}

	_, found2, err := h.inventory().GetLot(ctx, 999999999)
	if err != nil {
		t.Fatalf("fetchLotRow(nonexistent): %v", err)
	}
	if found2 {
		t.Errorf("fetchLotRow(nonexistent): found = true, want false")
	}
}

// The shared guard test — the ONE place lotBelongsToPart is exercised directly.
// PartLotTrace/LotEdit/LotUpdate and PartStockAdjust below reuse this guard's wiring
// without re-deriving its true/false logic.
func TestIntegration_LotBelongsToPart(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	var inactiveLotID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO lot (part_id, lot_number, lot_description, is_active) VALUES ($1, 'ITEST-INACTIVE', 'itest inactive lot', FALSE) RETURNING id`,
		3007,
	).Scan(&inactiveLotID); err != nil {
		t.Fatalf("seed inactive lot: %v", err)
	}
	defer smokeExec(ctx, h, `DELETE FROM lot WHERE id=$1`, inactiveLotID)

	tx, err := h.beginTx(ctx)
	if err != nil {
		t.Fatalf("beginTx: %v", err)
	}
	defer tx.Rollback()

	if ok, err := inventory.New(tx).LotBelongsToPart(ctx, 8301, 3007); err != nil || !ok {
		t.Errorf("lotBelongsToPart(8301,3007) = %v,%v, want true,nil", ok, err)
	}
	if ok, err := inventory.New(tx).LotBelongsToPart(ctx, 8301, 3012); err != nil || ok {
		t.Errorf("lotBelongsToPart(8301,3012) = %v,%v, want false,nil (wrong part)", ok, err)
	}
	if ok, err := inventory.New(tx).LotBelongsToPart(ctx, 999999999, 3007); err != nil || ok {
		t.Errorf("lotBelongsToPart(nonexistent,3007) = %v,%v, want false,nil", ok, err)
	}
	if ok, err := inventory.New(tx).LotBelongsToPart(ctx, inactiveLotID, 3007); err != nil || ok {
		t.Errorf("lotBelongsToPart(inactive,3007) = %v,%v, want false,nil (inactive)", ok, err)
	}
}

// Covers PartLotTrace + genealogy wiring for lots + the lot-not-found/wrong-part guards.
func TestIntegration_PartLotTrace(t *testing.T) {
	h := liveHandler(t)

	rec := httptest.NewRecorder()
	h.PartLotTrace(rec, withPath(httptest.NewRequest(http.MethodGet, "/part/3013/lots/8306", nil), "id", "3013", "lotID", "8306"))
	if rec.Code != http.StatusOK {
		t.Fatalf("PartLotTrace(3013,8306): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"8302", "8303", "8301", "ASM-1002", "RAW-1002"} {
		if !strings.Contains(body, want) {
			t.Errorf("PartLotTrace(3013,8306): body missing %q", want)
		}
	}

	wrongPartRec := httptest.NewRecorder()
	h.PartLotTrace(wrongPartRec, withPath(httptest.NewRequest(http.MethodGet, "/part/3012/lots/8301", nil), "id", "3012", "lotID", "8301"))
	if !strings.Contains(wrongPartRec.Body.String(), "Lot not found for this part") {
		t.Errorf("PartLotTrace(3012,8301, wrong part): expected \"Lot not found for this part\", got body: %s", wrongPartRec.Body.String())
	}

	missingRec := httptest.NewRecorder()
	h.PartLotTrace(missingRec, withPath(httptest.NewRequest(http.MethodGet, "/part/3007/lots/999999999", nil), "id", "3007", "lotID", "999999999"))
	if !strings.Contains(missingRec.Body.String(), "Lot not found for this part") {
		t.Errorf("PartLotTrace(3007,999999999): expected \"Lot not found for this part\", got body: %s", missingRec.Body.String())
	}

	badReq := httptest.NewRequest(http.MethodGet, "/part/3007/lots/abc", nil)
	badReq.SetPathValue("id", "3007")
	badReq.SetPathValue("lotID", "abc")
	badRec := httptest.NewRecorder()
	h.PartLotTrace(badRec, badReq)
	if badRec.Code != http.StatusNotFound || !strings.Contains(badRec.Body.String(), "Page not found.") {
		t.Errorf("PartLotTrace(3007,abc): status %d, want 404 \"Page not found.\", got body: %s", badRec.Code, badRec.Body.String())
	}

	tabRec := httptest.NewRecorder()
	h.PartLotTrace(tabRec, withPath(httptest.NewRequest(http.MethodGet, "/part/3005/lots/1", nil), "id", "3005", "lotID", "1"))
	if !strings.Contains(tabRec.Body.String(), "does not apply to") {
		t.Errorf("PartLotTrace(3005, not lot-tracked): expected tab-not-applicable error, got body: %s", tabRec.Body.String())
	}
}

// Covers LotEdit (GET) and LotUpdate (POST) together — Update's happy path is verified
// by re-fetching the throwaway lot after the call.
func TestIntegration_LotEditAndUpdate(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	rec := httptest.NewRecorder()
	h.LotEdit(rec, withPath(httptest.NewRequest(http.MethodGet, "/part/3007/lots/8301/edit", nil), "id", "3007", "lotID", "8301"))
	if rec.Code != http.StatusOK {
		t.Fatalf("LotEdit(3007,8301): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"8301", "PO 5003", "SS304-LOT-0088"} {
		if !strings.Contains(body, want) {
			t.Errorf("LotEdit(3007,8301): body missing %q", want)
		}
	}

	wrongPartRec := httptest.NewRecorder()
	h.LotEdit(wrongPartRec, withPath(httptest.NewRequest(http.MethodGet, "/part/3012/lots/8301/edit", nil), "id", "3012", "lotID", "8301"))
	if !strings.Contains(wrongPartRec.Body.String(), "Lot not found for this part") {
		t.Errorf("LotEdit(3012,8301, wrong part): expected \"Lot not found for this part\", got body: %s", wrongPartRec.Body.String())
	}

	// LotUpdate happy path — a throwaway lot, not one of the shared seed lots.
	var throwawayLotID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO lot (part_id, lot_number, lot_description, is_active) VALUES ($1, 'ITEST-LOTUPD', 'orig desc', TRUE) RETURNING id`,
		3007,
	).Scan(&throwawayLotID); err != nil {
		t.Fatalf("seed throwaway lot: %v", err)
	}
	defer smokeExec(ctx, h, `DELETE FROM lot WHERE id=$1`, throwawayLotID)

	updateRec := httptest.NewRecorder()
	h.LotUpdate(updateRec, withPath(postForm(fmt.Sprintf("/part/3007/lots/%d", throwawayLotID), url.Values{
		"lot_description": {"new desc"}, "vendor_lot": {"NEWVENDOR123"},
	}), "id", "3007", "lotID", strconv.Itoa(throwawayLotID)))
	assert302(t, "LotUpdate", updateRec)

	var gotDesc, gotVendor string
	if err := h.queryRowContext(ctx,
		`SELECT lot_description, vendor_lot_number FROM lot WHERE id=$1`, throwawayLotID,
	).Scan(&gotDesc, &gotVendor); err != nil {
		t.Fatalf("select updated lot: %v", err)
	}
	if gotDesc != "new desc" || gotVendor != "NEWVENDOR123" {
		t.Errorf("lot after update: desc=%q vendor=%q, want %q/%q", gotDesc, gotVendor, "new desc", "NEWVENDOR123")
	}

	// Wrong-part guard: POST against the throwaway lot but under a different part id.
	wrongUpdateRec := httptest.NewRecorder()
	h.LotUpdate(wrongUpdateRec, withPath(postForm(fmt.Sprintf("/part/3012/lots/%d", throwawayLotID), url.Values{
		"lot_description": {"hacked desc"}, "vendor_lot": {"HACKED"},
	}), "id", "3012", "lotID", strconv.Itoa(throwawayLotID)))
	if !strings.Contains(wrongUpdateRec.Body.String(), "Lot not found for this part") {
		t.Errorf("LotUpdate(wrong part): expected \"Lot not found for this part\", got body: %s", wrongUpdateRec.Body.String())
	}
	var afterDesc string
	if err := h.queryRowContext(ctx,
		`SELECT lot_description FROM lot WHERE id=$1`, throwawayLotID,
	).Scan(&afterDesc); err != nil {
		t.Fatalf("select lot after wrong-part update: %v", err)
	}
	if afterDesc != "new desc" {
		t.Errorf("lot_description after wrong-part update = %q, want unchanged %q (guard should block the write)", afterDesc, "new desc")
	}

	// Invalid lotID: non-numeric route param.
	badReq := postForm("/part/3007/lots/abc", url.Values{})
	badReq.SetPathValue("id", "3007")
	badReq.SetPathValue("lotID", "abc")
	badRec := httptest.NewRecorder()
	h.LotUpdate(badRec, badReq)
	if badRec.Code != http.StatusNotFound || !strings.Contains(badRec.Body.String(), "Page not found.") {
		t.Errorf("LotUpdate(abc): status %d, want 404 \"Page not found.\", got body: %s", badRec.Code, badRec.Body.String())
	}

	tabRec := httptest.NewRecorder()
	h.LotUpdate(tabRec, withPath(postForm("/part/3005/lots/1", url.Values{}), "id", "3005", "lotID", "1"))
	if !strings.Contains(tabRec.Body.String(), "does not apply to") {
		t.Errorf("LotUpdate(3005, not lot-tracked): expected tab-not-applicable error, got body: %s", tabRec.Body.String())
	}
}

// Read-only — no cleanup. Covers AllLots (page shell) and AllLotsRows (#411).
func TestIntegration_AllLots(t *testing.T) {
	h := liveHandler(t)

	rec := httptest.NewRecorder()
	h.AllLots(rec, httptest.NewRequest(http.MethodGet, "/lots", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `data-rows-url="/api/lots/rows"`) {
		t.Fatalf("AllLots: status %d, want 200 with the rows table", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.AllLotsRows(rec, httptest.NewRequest(http.MethodGet, "/api/lots/rows", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("AllLotsRows: status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`"id":8301`, `"id":8302`, `"id":8303`, `"id":8306`, "RAW-1002", "ASM-1003"} {
		if !strings.Contains(body, want) {
			t.Errorf("AllLotsRows: body missing %q", want)
		}
	}
}

// Read-only — no cleanup. Covers AllUnitsRows and AllBuildsRows (#362, #411).
func TestIntegration_AllUnitsAndBuilds(t *testing.T) {
	h := liveHandler(t)

	for _, tc := range []struct {
		path    string
		handler http.HandlerFunc
		want    []string
	}{
		{"/api/units/rows", h.AllUnitsRows, []string{"SN-3013-001", "SN-3007-A1", "SN-3005-MANUAL-1"}},
		{"/api/builds/rows", h.AllBuildsRows, []string{`"id":8201`, `"id":8202`, `"id":8203`, "ASM-1003"}},
	} {
		rec := httptest.NewRecorder()
		tc.handler(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d, want 200", tc.path, rec.Code)
		}
		for _, want := range tc.want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s: body missing %q", tc.path, want)
			}
		}
	}
}

// Covers PartStockAdjust, reusing the lotBelongsToPart guard already proven above —
// only asserts the handler wires it correctly, not the guard's own true/false logic.
func TestIntegration_PartStockAdjust(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	// Non-lot-tracked happy path: part 3002 (BUY-1001) is never marked lot-tracked in
	// the seed, and BUY is a stockable category so ShowInventory()/partForWrite("transactions")
	// pass regardless of pre-existing ledger activity.
	const nonLotTrackedPart = 3002
	var stockBefore float64
	if err := h.queryRowContext(ctx,
		`SELECT stock_on_hand FROM part WHERE id=$1`, nonLotTrackedPart,
	).Scan(&stockBefore); err != nil {
		t.Fatalf("select stock_on_hand before: %v", err)
	}
	rec := httptest.NewRecorder()
	h.PartStockAdjust(rec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", nonLotTrackedPart), url.Values{
		"qty": {"5"}, "reason": {"itest count correction"}, "txn_date": {"2026-07-01"},
	}), nonLotTrackedPart))
	assert302(t, "PartStockAdjust (non-lot-tracked)", rec)

	var txnID int
	var stockAfter float64
	if err := h.queryRowContext(ctx,
		`SELECT stock_on_hand FROM part WHERE id=$1`, nonLotTrackedPart,
	).Scan(&stockAfter); err != nil {
		t.Fatalf("select stock_on_hand after: %v", err)
	}
	if stockAfter != stockBefore+5 {
		t.Errorf("stock_on_hand after = %v, want %v (before %v + 5)", stockAfter, stockBefore+5, stockBefore)
	}
	var qty float64
	var note string
	var lotIDNull sql.NullInt64
	if err := h.queryRowContext(ctx,
		`SELECT id, qty, note, lot_id FROM inventory_transaction WHERE part_id=$1 AND txn_type='adjustment' ORDER BY id DESC LIMIT 1`,
		nonLotTrackedPart,
	).Scan(&txnID, &qty, &note, &lotIDNull); err != nil {
		t.Fatalf("select new ledger row: %v", err)
	}
	defer func() {
		smokeExec(ctx, h, `DELETE FROM inventory_transaction WHERE id=$1`, txnID)
		smokeExec(ctx, h, `UPDATE part SET stock_on_hand=$1 WHERE id=$2`, stockBefore, nonLotTrackedPart)
	}()
	if qty != 5 || note != "itest count correction" || lotIDNull.Valid {
		t.Errorf("ledger row: qty=%v note=%q lot_id.Valid=%v, want 5/\"itest count correction\"/false", qty, note, lotIDNull.Valid)
	}

	// Missing/zero qty.
	zeroRec := httptest.NewRecorder()
	h.PartStockAdjust(zeroRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", nonLotTrackedPart), url.Values{
		"qty": {"0"}, "reason": {"x"},
	}), nonLotTrackedPart))
	if !strings.Contains(zeroRec.Body.String(), "Enter a non-zero quantity") {
		t.Errorf("PartStockAdjust(qty=0): expected \"Enter a non-zero quantity\", got body: %s", zeroRec.Body.String())
	}

	// Missing reason.
	noReasonRec := httptest.NewRecorder()
	h.PartStockAdjust(noReasonRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", nonLotTrackedPart), url.Values{
		"qty": {"5"},
	}), nonLotTrackedPart))
	if !strings.Contains(noReasonRec.Body.String(), "A reason is required") {
		t.Errorf("PartStockAdjust(no reason): expected \"A reason is required\", got body: %s", noReasonRec.Body.String())
	}

	// Lot-tracked, pick an existing active lot (3007, lot 8301).
	const lotTrackedPart = 3007
	var lotStockBefore float64
	if err := h.queryRowContext(ctx,
		`SELECT stock_on_hand FROM part WHERE id=$1`, lotTrackedPart,
	).Scan(&lotStockBefore); err != nil {
		t.Fatalf("select stock_on_hand before (lot-tracked): %v", err)
	}
	pickRec := httptest.NewRecorder()
	h.PartStockAdjust(pickRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", lotTrackedPart), url.Values{
		"qty": {"3"}, "reason": {"itest"}, "lot_id": {"8301"},
	}), lotTrackedPart))
	assert302(t, "PartStockAdjust (existing lot)", pickRec)

	var pickTxnID int
	var pickLotID int64
	var lotStockAfter float64
	if err := h.queryRowContext(ctx,
		`SELECT stock_on_hand FROM part WHERE id=$1`, lotTrackedPart,
	).Scan(&lotStockAfter); err != nil {
		t.Fatalf("select stock_on_hand after (lot-tracked): %v", err)
	}
	if lotStockAfter != lotStockBefore+3 {
		t.Errorf("stock_on_hand (lot-tracked) after = %v, want %v", lotStockAfter, lotStockBefore+3)
	}
	if err := h.queryRowContext(ctx,
		`SELECT id, lot_id FROM inventory_transaction WHERE part_id=$1 AND txn_type='adjustment' ORDER BY id DESC LIMIT 1`,
		lotTrackedPart,
	).Scan(&pickTxnID, &pickLotID); err != nil {
		t.Fatalf("select new ledger row (lot-tracked): %v", err)
	}
	defer func() {
		smokeExec(ctx, h, `DELETE FROM inventory_transaction WHERE id=$1`, pickTxnID)
		smokeExec(ctx, h, `UPDATE part SET stock_on_hand=$1 WHERE id=$2`, lotStockBefore, lotTrackedPart)
	}()
	if pickLotID != 8301 {
		t.Errorf("ledger row lot_id = %d, want 8301", pickLotID)
	}

	// Lot-tracked, lot belongs to a DIFFERENT part (guard from TestIntegration_LotBelongsToPart).
	wrongLotRec := httptest.NewRecorder()
	h.PartStockAdjust(wrongLotRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", lotTrackedPart), url.Values{
		"qty": {"3"}, "reason": {"itest"}, "lot_id": {"8302"},
	}), lotTrackedPart))
	if !strings.Contains(wrongLotRec.Body.String(), "Selected lot is not an active lot of this part") {
		t.Errorf("PartStockAdjust(wrong-part lot): expected guard message, got body: %s", wrongLotRec.Body.String())
	}
	var afterWrongLotStock float64
	if err := h.queryRowContext(ctx,
		`SELECT stock_on_hand FROM part WHERE id=$1`, lotTrackedPart,
	).Scan(&afterWrongLotStock); err != nil {
		t.Fatalf("select stock_on_hand after wrong-lot attempt: %v", err)
	}
	if afterWrongLotStock != lotStockAfter {
		t.Errorf("stock_on_hand changed after blocked wrong-lot adjustment: before=%v after=%v", lotStockAfter, afterWrongLotStock)
	}

	// Both lot_id and new_lot_number set.
	bothRec := httptest.NewRecorder()
	h.PartStockAdjust(bothRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", lotTrackedPart), url.Values{
		"qty": {"1"}, "reason": {"itest"}, "lot_id": {"8301"}, "new_lot_number": {"ITEST-BOTH"},
	}), lotTrackedPart))
	if !strings.Contains(bothRec.Body.String(), "Choose an existing lot or enter a new lot number, not both") {
		t.Errorf("PartStockAdjust(both lot_id+new_lot_number): expected guard message, got body: %s", bothRec.Body.String())
	}

	// Neither lot_id nor new_lot_number set.
	neitherRec := httptest.NewRecorder()
	h.PartStockAdjust(neitherRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", lotTrackedPart), url.Values{
		"qty": {"1"}, "reason": {"itest"},
	}), lotTrackedPart))
	if !strings.Contains(neitherRec.Body.String(), "This part is lot-controlled — select a lot or enter a new lot number.") {
		t.Errorf("PartStockAdjust(no lot fields): expected guard message, got body: %s", neitherRec.Body.String())
	}

	// new_lot_number creates a brand-new lot inline.
	newLotNumber := "ITEST-NEWLOT-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	newLotRec := httptest.NewRecorder()
	h.PartStockAdjust(newLotRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", lotTrackedPart), url.Values{
		"qty": {"2"}, "reason": {"itest new lot"}, "new_lot_number": {newLotNumber},
	}), lotTrackedPart))
	assert302(t, "PartStockAdjust (new lot)", newLotRec)

	var newLotID int
	if err := h.queryRowContext(ctx,
		`SELECT id FROM lot WHERE part_id=$1 AND lot_number=$2`, lotTrackedPart, newLotNumber,
	).Scan(&newLotID); err != nil {
		t.Fatalf("select new lot: %v", err)
	}
	var newLotDesc string
	if err := h.queryRowContext(ctx,
		`SELECT lot_description FROM lot WHERE id=$1`, newLotID,
	).Scan(&newLotDesc); err != nil {
		t.Fatalf("select new lot description: %v", err)
	}
	if newLotDesc != "Manual entry" {
		t.Errorf("new lot description = %q, want %q", newLotDesc, "Manual entry")
	}
	var newLotTxnID int
	var newLotTxnLotID int64
	if err := h.queryRowContext(ctx,
		`SELECT id, lot_id FROM inventory_transaction WHERE part_id=$1 AND txn_type='adjustment' ORDER BY id DESC LIMIT 1`,
		lotTrackedPart,
	).Scan(&newLotTxnID, &newLotTxnLotID); err != nil {
		t.Fatalf("select new-lot ledger row: %v", err)
	}
	defer func() {
		smokeExec(ctx, h, `DELETE FROM inventory_transaction WHERE id=$1`, newLotTxnID)
		smokeExec(ctx, h, `DELETE FROM lot WHERE id=$1`, newLotID)
		smokeExec(ctx, h, `UPDATE part SET stock_on_hand=stock_on_hand-2 WHERE id=$1`, lotTrackedPart)
	}()
	if int(newLotTxnLotID) != newLotID {
		t.Errorf("new-lot ledger row lot_id = %d, want %d", newLotTxnLotID, newLotID)
	}

	// Invalid lot_id (non-numeric).
	invalidLotRec := httptest.NewRecorder()
	h.PartStockAdjust(invalidLotRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", lotTrackedPart), url.Values{
		"qty": {"1"}, "reason": {"itest"}, "lot_id": {"abc"},
	}), lotTrackedPart))
	if !strings.Contains(invalidLotRec.Body.String(), "Invalid lot selection") {
		t.Errorf("PartStockAdjust(invalid lot_id): expected \"Invalid lot selection\", got body: %s", invalidLotRec.Body.String())
	}
}
