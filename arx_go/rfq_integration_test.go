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

	"arx/internal/purchasing"
)

// Characterization of the RFQ writes (#221 slice 5): RFQCompareSave, RFQConvert and the BOM RFQ
// creator. Complements the RFQ tests at the end of this file and the #191 races in
// tx_boundaries_integration_test.go.

// rfqCols renders cols as one '|'-joined string with NULL shown as "∅".
func rfqCols(cols ...string) string {
	parts := make([]string, len(cols))
	for i, c := range cols {
		parts[i] = "COALESCE((" + c + ")::text,'∅')"
	}
	return "concat_ws('|'," + strings.Join(parts, ",") + ")"
}

func rfqStr(t *testing.T, h *Handler, q string, args ...any) string {
	t.Helper()
	var s string
	if err := h.queryRowContext(context.Background(), q, args...).Scan(&s); err != nil {
		t.Fatalf("query %q: %v", q, err)
	}
	return s
}

// seedRFQPO inserts a bare quote on the fixture company; group 0 anchors it to its own id, -1 leaves
// it out of any group.
func seedRFQPO(t *testing.T, h *Handler, f poFixture, num, status string, group int) int {
	t.Helper()
	var id int
	if err := h.queryRowContext(context.Background(), `INSERT INTO purchase_order (number, supplier_id, status, is_active, date_modified)
		VALUES ($1,$2,$3,TRUE,'2026-01-01') RETURNING id`, num, f.Co, status).Scan(&id); err != nil {
		t.Fatalf("seed quote: %v", err)
	}
	t.Cleanup(func() { cleanupPO(context.Background(), h, id) })
	if group == 0 {
		group = id
	}
	if group > 0 {
		if _, err := h.execContext(context.Background(), `UPDATE purchase_order SET rfq_group_id=$2 WHERE id=$1`, id, group); err != nil {
			t.Fatalf("seed quote group: %v", err)
		}
	}
	return id
}

func seedRFQLine(t *testing.T, h *Handler, poID, n int, part any, qty, cost float64, lead any) int {
	t.Helper()
	var id int
	if err := h.queryRowContext(context.Background(), `INSERT INTO po_line (po_id, line_number, part_id, part_number_snapshot,
		revision_snapshot, description, vendor_part_number, qty, unit_cost, lead_time_days, received_qty)
		VALUES ($1,$2,$3,$4,'B',$5,$9,$6,$7,$8,3) RETURNING id`,
		poID, n, part, "SNAP-"+strconv.Itoa(n), "line "+strconv.Itoa(n), qty, cost, lead, "VPN-"+strconv.Itoa(n)).Scan(&id); err != nil {
		t.Fatalf("seed line: %v", err)
	}
	return id
}

func rfqNoFolder(h *Handler, t *testing.T) {
	saved := h.cfg().POFolderRoot
	h.cfg().POFolderRoot = ""
	t.Cleanup(func() { h.cfg().POFolderRoot = saved })
}

func TestIntegration_RFQ_CompareSave(t *testing.T) {
	h, f := lifecycleSetup(t)
	today := dbToday(t, h)
	base := strings.TrimSuffix(f.Full, "-f")
	qa := seedRFQPO(t, h, f, base+"-aR1", "rfq", 0)
	qb := seedRFQPO(t, h, f, base+"-bR1", "rfq", 0)
	if _, err := h.execContext(context.Background(), `UPDATE purchase_order SET tax1=1.5, shipping_cost=2, misc_cost=0.5 WHERE id=$1`, qa); err != nil {
		t.Fatal(err)
	}
	if _, err := h.execContext(context.Background(), `UPDATE purchase_order SET total_cost=45 WHERE id=$1`, qb); err != nil {
		t.Fatal(err)
	}
	l1 := seedRFQLine(t, h, qa, 1, f.P1, 10, 9, 3)
	l2 := seedRFQLine(t, h, qa, 2, f.P2, 4, 3, 5)
	lb := seedRFQLine(t, h, qb, 1, f.P1, 5, 9, 2)

	quote := func(id int) string {
		return rfqStr(t, h, fmt.Sprintf(`SELECT %s FROM po_line WHERE id=$1`, rfqCols("unit_cost::float8", "lead_time_days")), id)
	}
	post := func(group string, vals url.Values) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.RFQCompareSave(rec, withGroupParam(postForm("/rfq/"+group+"/compare", vals), group))
		return rec
	}

	// cost/lead posted for a foreign group's line are ignored; the unposted line resets to 0 / NULL.
	rec := post(strconv.Itoa(qa), url.Values{
		fmt.Sprintf("cost_%d", l1): {"2.5"}, fmt.Sprintf("lead_%d", l1): {"7"},
		fmt.Sprintf("cost_%d", lb): {"1"}, fmt.Sprintf("lead_%d", lb): {"1"},
	})
	assert302(t, "RFQCompareSave", rec)
	if got := quote(l1); got != "2.5|7" {
		t.Errorf("posted line = %q, want 2.5|7", got)
	}
	if got := quote(l2); got != "0|∅" {
		t.Errorf("unposted line = %q, want 0|∅", got)
	}
	if got := quote(lb); got != "9|2" {
		t.Errorf("foreign-group line = %q, want 9|2 (untouched)", got)
	}
	if got := rfqStr(t, h, fmt.Sprintf(`SELECT %s FROM purchase_order WHERE id=$1`, rfqCols("total_cost::float8", "date_modified::date")), qa); got != "29|"+today {
		t.Errorf("group quote total|modified = %q, want 29|%s (25 lines + 1.5 tax + 2 shipping + 0.5 misc)", got, today)
	}
	if got := rfqStr(t, h, fmt.Sprintf(`SELECT %s FROM purchase_order WHERE id=$1`, rfqCols("total_cost::float8", "date_modified::date")), qb); got != "45|2026-01-01" {
		t.Errorf("foreign-group quote total|modified = %q, want 45|2026-01-01 (untouched)", got)
	}

	// Blank cost → 0, junk lead → NULL.
	assert302(t, "RFQCompareSave blank", post(strconv.Itoa(qa), url.Values{
		fmt.Sprintf("cost_%d", l1): {""}, fmt.Sprintf("lead_%d", l1): {"soon"},
	}))
	if got := quote(l1); got != "0|∅" {
		t.Errorf("blank line = %q, want 0|∅", got)
	}

	// A group with no quotes saves nothing but still redirects; a non-numeric group errors.
	assert302(t, "RFQCompareSave unknown group", post("2147483000", url.Values{}))
	rec = post("abc", url.Values{})
	assertStatus(t, "RFQCompareSave non-numeric group", rec, 200)
	if !strings.Contains(rec.Body.String(), "Error loading RFQ lines") {
		t.Errorf("non-numeric group: expected load error, got: %s", rec.Body.String())
	}
}

func TestIntegration_RFQ_ConvertCopiesQuote(t *testing.T) {
	h, f := lifecycleSetup(t)
	rfqNoFolder(h, t)
	ctx := context.Background()
	today := dbToday(t, h)
	base := strings.TrimSuffix(f.Full, "-f") + "-w"
	num := base + "R1"

	var win int
	if err := h.queryRowContext(ctx, `INSERT INTO purchase_order (number, status, approval_status, is_active, orderer, account_id,
		supplier_id, supplier_name, supplier_contact, supplier_email, supplier_address, supplier_city, supplier_state,
		supplier_zipcode, supplier_country, supplier_phone_number, supplier_fax_number,
		receiver_id, receiver_name, receiver_contact, receiver_email, receiver_address, receiver_city, receiver_state,
		receiver_zipcode, receiver_country, receiver_phone, receiver_fax,
		tax1, shipping_cost, misc_cost, total_cost, notes, internal_notes,
		date_ordered, date_requested, date_closed, date_printed, date_modified, supplier_contact_id, receiver_contact_id)
		VALUES ($1,'rfq','approved',TRUE,'Olive Orderer','ACCT-9',
		$2,$3,'Sam Sup','s@example.com','3 Sup St','Supton','SS','33333','Freedonia','555-0501','555-0502',
		$2,'Recv Co','Rae Recv','r@example.com','4 Recv Rd','Recvton','RS','44444','Ruritania','555-0601','555-0602',
		1.25,2.5,3.75,100.5,'quote notes','quote internal',
		'2026-01-15','2026-01-20','2026-03-01','2026-01-16','2026-01-01',$4,$5) RETURNING id`,
		num, f.Co, f.CoName, f.ConO, f.ConD).Scan(&win); err != nil {
		t.Fatalf("seed winner: %v", err)
	}
	t.Cleanup(func() { cleanupPO(ctx, h, win) })
	if _, err := h.execContext(ctx, `UPDATE purchase_order SET rfq_group_id=id WHERE id=$1`, win); err != nil {
		t.Fatal(err)
	}
	seedRFQLine(t, h, win, 1, f.P1, 10, 2.5, 7)
	seedRFQLine(t, h, win, 2, nil, 4, 3, nil)
	sib1 := seedRFQPO(t, h, f, base+"R2", "rfq", win)
	sib2 := seedRFQPO(t, h, f, base+"R3", "cancelled", win) // not open any more: left alone
	sib3 := seedRFQPO(t, h, f, base+"R4", "rfq", win)
	other := seedRFQPO(t, h, f, base+"-oR1", "rfq", 0) // another group: untouched
	t.Cleanup(func() {
		id, err := strconv.Atoi(rfqStr(t, h, `SELECT COALESCE((SELECT id FROM purchase_order WHERE number=$1),0)`, base))
		if err == nil && id != 0 {
			cleanupPO(ctx, h, id)
		}
	})

	req := withPath(postForm("/rfq/{id}/convert", url.Values{}), "id", num)
	actor := h.actorName(req)
	rec := httptest.NewRecorder()
	h.RFQConvert(rec, req)
	assert302(t, "RFQConvert", rec)
	if loc := rec.Header().Get("Location"); loc != "/po/"+base {
		t.Fatalf("Location = %q, want /po/%s", loc, base)
	}

	copied := rfqCols("orderer", "account_id", "supplier_id", "supplier_name", "supplier_contact", "supplier_email",
		"supplier_address", "supplier_city", "supplier_state", "supplier_zipcode", "supplier_country",
		"supplier_phone_number", "supplier_fax_number", "receiver_id", "receiver_name", "receiver_contact",
		"receiver_email", "receiver_address", "receiver_city", "receiver_state", "receiver_zipcode",
		"receiver_country", "receiver_phone", "receiver_fax", "tax1::float8", "shipping_cost::float8",
		"misc_cost::float8", "total_cost::float8", "notes", "internal_notes", "date_requested",
		"supplier_contact_id", "receiver_contact_id")
	want := rfqStr(t, h, fmt.Sprintf(`SELECT %s FROM purchase_order WHERE id=$1`, copied), win)
	if !strings.Contains(want, "Olive Orderer") || !strings.Contains(want, "Recv Co") || !strings.Contains(want, "quote internal") {
		t.Fatalf("source header looks wrong: %s", want)
	}
	if got := rfqStr(t, h, fmt.Sprintf(`SELECT %s FROM purchase_order WHERE number=$1`, copied), base); got != want {
		t.Errorf("copied header = %q, want %q", got, want)
	}
	newID, _ := strconv.Atoi(rfqStr(t, h, `SELECT id FROM purchase_order WHERE number=$1`, base))
	if got := rfqStr(t, h, fmt.Sprintf(`SELECT %s FROM purchase_order WHERE id=$1`, rfqCols("status", "approval_status", "is_active", "rfq_group_id",
		"date_ordered", "date_closed", "date_printed", "date_modified::date")), newID); got != "draft|not_submitted|true|∅|"+userToday(h)+"|∅|∅|"+today {
		t.Errorf("new PO state = %q", got)
	}

	lines := fmt.Sprintf(`SELECT COALESCE(string_agg(%s, ';' ORDER BY line_number),'') FROM po_line WHERE po_id=$1`,
		rfqCols("line_number", "part_number_snapshot", "revision_snapshot", "description", "qty::float8", "unit_cost::float8",
			"vendor_part_number", "part_id", "lead_time_days"))
	if got, w := rfqStr(t, h, lines, newID), rfqStr(t, h, lines, win); got != w || !strings.Contains(w, ";") {
		t.Errorf("copied lines = %q, want %q (two lines)", got, w)
	}
	if got := rfqStr(t, h, `SELECT COALESCE(SUM(received_qty),0)::float8::text FROM po_line WHERE po_id=$1`, newID); got != "0" {
		t.Errorf("new lines received_qty sum = %s, want 0 (not copied)", got)
	}

	if got, w := lastEvent(t, h, newID, "status"), "∅>draft|∅|Converted from RFQ "+num+"|"+actor; got != w {
		t.Errorf("new PO history = %q, want %q", got, w)
	}
	if s := readPOState(t, h, win); s.Status != "closed" || s.Active || s.Modified != today {
		t.Errorf("winner = %+v, want closed/inactive/modified today", s)
	}
	if got, w := lastEvent(t, h, win, "status"), "rfq>closed|∅|Awarded — converted to PO #"+base+"|"+actor; got != w {
		t.Errorf("winner history = %q, want %q", got, w)
	}
	for _, id := range []int{sib1, sib3} {
		if s := readPOState(t, h, id); s.Status != "cancelled" || s.Active || s.Modified != today {
			t.Errorf("sibling %d = %+v, want cancelled/inactive/modified today", id, s)
		}
		if got, w := lastEvent(t, h, id, "status"), "rfq>cancelled|∅|Not awarded — PO #"+base+" issued|"+actor; got != w {
			t.Errorf("sibling %d history = %q, want %q", id, got, w)
		}
	}
	if s := readPOState(t, h, sib2); s.Status != "cancelled" || s.Modified != "2026-01-01" || lastEvent(t, h, sib2, "status") != "" {
		t.Errorf("already-cancelled sibling was touched: %+v", s)
	}
	if s := readPOState(t, h, other); s.Status != "rfq" || !s.Active || lastEvent(t, h, other, "status") != "" {
		t.Errorf("other group's quote was touched: %+v", s)
	}
}

func TestIntegration_RFQ_ConvertEdges(t *testing.T) {
	h, f := lifecycleSetup(t)
	rfqNoFolder(h, t)
	ctx := context.Background()
	base := strings.TrimSuffix(f.Full, "-f") + "-e"

	rec := httptest.NewRecorder()
	h.RFQConvert(rec, withPath(postForm("/rfq/{id}/convert", url.Values{}), "id", base+"R9"))
	assertStatus(t, "RFQConvert unknown", rec, 200)
	if !strings.Contains(rec.Body.String(), "Purchase order not found") {
		t.Errorf("unknown quote: expected not-found error, got: %s", rec.Body.String())
	}

	// A quote outside any group converts without a group lock.
	id := seedRFQPO(t, h, f, base+"R1", "rfq", -1)
	seedRFQLine(t, h, id, 1, f.P1, 2, 1, nil)
	t.Cleanup(func() {
		if n, err := strconv.Atoi(rfqStr(t, h, `SELECT COALESCE((SELECT id FROM purchase_order WHERE number=$1),0)`, base)); err == nil && n != 0 {
			cleanupPO(ctx, h, n)
		}
	})
	rec = httptest.NewRecorder()
	h.RFQConvert(rec, withPath(postForm("/rfq/{id}/convert", url.Values{}), "id", base+"R1"))
	assert302(t, "RFQConvert ungrouped", rec)
	if s := readPOState(t, h, id); s.Status != "closed" || s.Active {
		t.Errorf("ungrouped quote = %+v, want closed/inactive", s)
	}
	if got := rfqStr(t, h, fmt.Sprintf(`SELECT %s FROM purchase_order WHERE number=$1`, rfqCols("status", "supplier_id")), base); got != fmt.Sprintf("draft|%d", f.Co) {
		t.Errorf("new PO = %q", got)
	}
}

// #522: a quote whose base number is already a PO fails with a clear message, checked under the
// locks, and the award rolls back so the quote is still an open RFQ.
func TestIntegration_RFQ_ConvertBaseInUse(t *testing.T) {
	h, f := lifecycleSetup(t)
	rfqNoFolder(h, t)
	base := strings.TrimSuffix(f.Full, "-f") + "-u"
	seedRFQPO(t, h, f, base, "draft", -1)
	quote := seedRFQPO(t, h, f, base+"R1", "rfq", 0)

	rec := httptest.NewRecorder()
	h.RFQConvert(rec, withPath(postForm("/rfq/{id}/convert", url.Values{}), "id", base+"R1"))
	assertStatus(t, "RFQConvert base in use", rec, 200)
	if want := "Cannot convert: PO number " + base + " is already in use."; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("expected %q, got: %s", want, rec.Body.String())
	}
	if s := readPOState(t, h, quote); s.Status != "rfq" || !s.Active {
		t.Errorf("quote after failed convert = %+v, want rfq/active", s)
	}
}

// preferredQuote seeds a one-quote RFQ on the fixture company with a line for P1, one for P2 and a
// freeform one. P1 has no preferred supplier and P2 prefers Acme (1001); neither is linked to the
// company. It returns the quote number and the PO number it converts to.
func preferredQuote(t *testing.T, h *Handler, f poFixture) (num, base string) {
	t.Helper()
	rfqNoFolder(h, t)
	ctx := context.Background()
	base = strings.TrimSuffix(f.Full, "-f") + "-p"
	num = base + "R1"
	id := seedRFQPO(t, h, f, num, "rfq", 0)
	seedRFQLine(t, h, id, 1, f.P1, 1, 2, nil)
	seedRFQLine(t, h, id, 2, f.P2, 1, 2, nil)
	seedRFQLine(t, h, id, 3, nil, 1, 2, nil)
	if _, err := h.execContext(ctx, `UPDATE part SET default_supplier_id = CASE WHEN id=$1 THEN 1001 END WHERE id IN ($1,$2)`, f.P2, f.P1); err != nil {
		t.Fatal(err)
	}
	if _, err := h.execContext(ctx, `DELETE FROM supplier_part WHERE part_id IN ($1,$2)`, f.P1, f.P2); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		smokeExec(ctx, h, `DELETE FROM po_line WHERE po_id IN (SELECT id FROM purchase_order WHERE number=$1)`, base)
		smokeExec(ctx, h, `DELETE FROM purchase_order_history WHERE po_id IN (SELECT id FROM purchase_order WHERE number=$1)`, base)
		smokeExec(ctx, h, `DELETE FROM purchase_order WHERE number=$1`, base)
		smokeExec(ctx, h, `DELETE FROM supplier_part WHERE part_id IN ($1,$2)`, f.P1, f.P2)
	})
	return num, base
}

// TestIntegration_RFQ_ConvertKeepsPreferred: a plain convert changes no part's preferred supplier.
func TestIntegration_RFQ_ConvertKeepsPreferred(t *testing.T) {
	h, f := lifecycleSetup(t)
	num, base := preferredQuote(t, h, f)
	rec := httptest.NewRecorder()
	h.RFQConvert(rec, withPath(postForm("/rfq/x/convert", url.Values{}), "id", num))
	assert302To(t, "RFQConvert", rec, "/po/"+base)
	if d1, d2 := defaultSupplier(t, h, f.P1), defaultSupplier(t, h, f.P2); d1 != 0 || d2 != 1001 {
		t.Errorf("preferred suppliers = %d, %d, want none, 1001", d1, d2)
	}
}

// TestIntegration_RFQ_ConvertMakesPreferred (#667): on request, a convert makes the supplier the
// preferred one of the quote's parts that have none, and links it to the parts.
func TestIntegration_RFQ_ConvertMakesPreferred(t *testing.T) {
	h, f := lifecycleSetup(t)
	num, base := preferredQuote(t, h, f)
	rec := httptest.NewRecorder()
	h.RFQConvert(rec, withPath(postForm("/rfq/x/convert", url.Values{"make_preferred": {"1"}}), "id", num))
	assert302To(t, "RFQConvert", rec, "/po/"+base)
	if d1, d2 := defaultSupplier(t, h, f.P1), defaultSupplier(t, h, f.P2); d1 != f.Co || d2 != 1001 {
		t.Errorf("preferred suppliers = %d, %d, want %d, 1001", d1, d2, f.Co)
	}
	if got, want := partLinks(t, h, f.P1), fmt.Sprintf("%d:∅", f.Co); got != want {
		t.Errorf("P1 links = %q, want %q", got, want)
	}
}

// TestIntegration_RFQ_ConvertPreferredCheckbox (#667): the RFQ and comparison pages offer to set the
// preferred supplier only while a part on the quote has none.
func TestIntegration_RFQ_ConvertPreferredCheckbox(t *testing.T) {
	h, f := lifecycleSetup(t)
	num, _ := preferredQuote(t, h, f)
	group := rfqStr(t, h, `SELECT rfq_group_id::text FROM purchase_order WHERE number=$1`, num)
	check := func(want bool) {
		t.Helper()
		detail, compare := httptest.NewRecorder(), httptest.NewRecorder()
		h.PODetail(detail, withPath(getReq("/po/x"), "id", num))
		h.RFQCompare(compare, withGroupParam(getReq("/rfq/x/compare"), group))
		for page, rec := range map[string]*httptest.ResponseRecorder{"RFQ page": detail, "comparison": compare} {
			assertStatus(t, page, rec, 200)
			if got := strings.Contains(rec.Body.String(), `name="make_preferred" value="1"`); got != want {
				t.Errorf("%s has the checkbox = %t, want %t", page, got, want)
			}
		}
	}
	check(true)
	if _, err := h.execContext(context.Background(), `UPDATE part SET default_supplier_id=1001 WHERE id=$1`, f.P1); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestIntegration_RFQ_BOMConfirmCreatesQuotes(t *testing.T) {
	h, f := lifecycleSetup(t)
	ctx := context.Background()

	root := smokeUniq("ITEST-RFQ-ROOT")
	rootID := seedPartRow(t, h, ctx, partSeed{root, map[string]any{"category": "ASM", "description": "root", "revision": "A"}})
	p3 := seedPartRow(t, h, ctx, partSeed{root + "-P3", map[string]any{"category": "BUY", "description": "p3", "revision": "D"}})
	t.Cleanup(func() {
		for _, id := range []int{rootID, p3} {
			smokeExec(ctx, h, `DELETE FROM bom WHERE parent_part_id=$1 OR component_part_id=$1`, id)
			smokeExec(ctx, h, `DELETE FROM part WHERE id=$1`, id)
		}
		var ids []int
		rows, err := h.queryContext(ctx, `SELECT id FROM purchase_order WHERE internal_notes=$1`, "Created from BOM of "+root)
		if err != nil {
			return
		}
		for rows.Next() {
			var id int
			rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		for _, id := range ids {
			cleanupPO(ctx, h, id)
		}
	})
	// P1 → fixture company, P2 → seeded Acme (1001), P3 → fixture company but never posted.
	for _, s := range []struct{ part, supplier int }{{f.P1, f.Co}, {f.P2, 1001}, {p3, f.Co}} {
		if _, err := h.execContext(ctx, `UPDATE part SET default_supplier_id=$2 WHERE id=$1`, s.part, s.supplier); err != nil {
			t.Fatal(err)
		}
		if _, err := h.execContext(ctx, `INSERT INTO bom (parent_part_id, component_part_id, qty) VALUES ($1,$2,1)`, rootID, s.part); err != nil {
			t.Fatal(err)
		}
	}

	req := withID(postForm("/part/x/create-rfqs", url.Values{
		"n": {"2"}, "pid": {strconv.Itoa(f.P2), strconv.Itoa(f.P1)}, "qty": {"2", "7"},
		"sec": {"1001", strconv.Itoa(f.Co)}, "sup_1001": {"1001"}, "sup_" + strconv.Itoa(f.Co): {strconv.Itoa(f.Co)},
	}), rootID)
	actor := h.actorName(req)
	rec := httptest.NewRecorder()
	h.PartCreateRFQsConfirm(rec, req)
	assertStatus(t, "PartCreateRFQsConfirm", rec, 200)

	rows, err := h.queryContext(ctx, `SELECT id, number FROM purchase_order WHERE internal_notes=$1 ORDER BY id`, "Created from BOM of "+root)
	if err != nil {
		t.Fatal(err)
	}
	type quote struct {
		id  int
		num string
	}
	var qs []quote
	for rows.Next() {
		var q quote
		rows.Scan(&q.id, &q.num)
		qs = append(qs, q)
	}
	rows.Close()
	if len(qs) != 2 {
		t.Fatalf("created %d quotes, want 2 (Acme, fixture company): %s", len(qs), rec.Body.String())
	}
	for _, q := range qs {
		if !strings.HasSuffix(q.num, "R1") || strings.Trim(strings.TrimSuffix(q.num, "R1"), "0123456789") != "" {
			t.Errorf("quote number %q, want <sequence>R1", q.num)
		}
	}

	header := func(id int) string {
		return rfqStr(t, h, fmt.Sprintf(`SELECT %s FROM purchase_order WHERE id=$1`, rfqCols("status", "is_active", "approval_status", "orderer", "account_id",
			"supplier_id", "supplier_name", "supplier_contact", "supplier_email", "supplier_address", "supplier_city", "supplier_state",
			"supplier_zipcode", "supplier_country", "supplier_phone_number", "supplier_fax_number",
			"receiver_id", "receiver_name", "receiver_contact", "receiver_email", "receiver_address", "receiver_city", "receiver_state",
			"receiver_zipcode", "receiver_country", "receiver_phone", "receiver_fax",
			"tax1::float8", "shipping_cost::float8", "misc_cost::float8", "total_cost::float8", "notes", "internal_notes",
			"date_ordered", "date_requested", "date_closed", "rfq_group_id = id", "supplier_contact_id", "receiver_contact_id")), id)
	}
	lineStr := func(id int) string {
		return rfqStr(t, h, fmt.Sprintf(`SELECT COALESCE(string_agg(%s, ';' ORDER BY line_number),'') FROM po_line WHERE po_id=$1`,
			rfqCols("line_number", "part_number_snapshot", "revision_snapshot", "description", "qty::float8", "unit_cost::float8",
				"vendor_part_number", "part_id", "lead_time_days")), id)
	}
	notes := "Created from BOM of " + root
	wantCo := strings.Join([]string{"rfq", "true", "not_submitted", "", "", strconv.Itoa(f.Co), f.CoName, f.ConDName, "d@example.com",
		"1 Dock Rd", "Dockton", "DS", "11111", "Freedonia", "555-0301", "555-0302",
		"∅", "", "", "", "", "", "", "", "", "", "",
		"0", "0", "0", "0", "", notes, "∅", userToday(h), "∅", "true", strconv.Itoa(f.ConD), "∅"}, "|")
	if got := header(qs[1].id); got != wantCo {
		t.Errorf("fixture-company quote header:\n got %q\nwant %q", got, wantCo)
	}
	if got := header(qs[0].id); !strings.HasPrefix(got, "rfq|true|not_submitted|||1001|Acme Fasteners|") || !strings.Contains(got, "|"+notes+"|∅|"+userToday(h)+"|∅|true|") {
		t.Errorf("Acme quote header = %q", got)
	}
	if got, w := lineStr(qs[1].id), fmt.Sprintf("1|%s|C|p1|7|0||%d|∅", f.PN1, f.P1); got != w {
		t.Errorf("fixture-company lines = %q, want %q (only the posted line)", got, w)
	}
	if got, w := lineStr(qs[0].id), fmt.Sprintf("1|%s||p2|2|0||%d|∅", f.PN2, f.P2); got != w {
		t.Errorf("Acme lines = %q, want %q (NULL revision snapshots as blank)", got, w)
	}
	for _, q := range qs {
		if got, w := lastEvent(t, h, q.id, "status"), "∅>rfq|∅|∅|"+actor; got != w {
			t.Errorf("quote %s history = %q, want %q", q.num, got, w)
		}
	}
}

// Saving a stale compare page must not rewrite quotes already awarded or cancelled (#262).
func TestIntegration_RFQ_CompareSave_SkipsNonRFQQuotes(t *testing.T) {
	h, f := lifecycleSetup(t)
	base := strings.TrimSuffix(f.Full, "-f")
	qa := seedRFQPO(t, h, f, base+"-aR2", "rfq", 0)
	qb := seedRFQPO(t, h, f, base+"-bR2", "closed", qa)
	qc := seedRFQPO(t, h, f, base+"-cR2", "cancelled", qa)
	la := seedRFQLine(t, h, qa, 1, f.P1, 10, 9, 2)
	lb := seedRFQLine(t, h, qb, 1, f.P1, 10, 9, 2)
	lc := seedRFQLine(t, h, qc, 1, f.P1, 10, 9, 2)
	for _, id := range []int{qa, qb, qc} {
		if _, err := h.execContext(context.Background(), `UPDATE purchase_order SET total_cost=45 WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
	}

	rec := httptest.NewRecorder()
	group := strconv.Itoa(qa)
	h.RFQCompareSave(rec, withGroupParam(postForm("/rfq/"+group+"/compare", url.Values{
		fmt.Sprintf("cost_%d", la): {"1"}, fmt.Sprintf("lead_%d", la): {"4"},
		fmt.Sprintf("cost_%d", lb): {"1"}, fmt.Sprintf("lead_%d", lb): {"4"},
		fmt.Sprintf("cost_%d", lc): {"1"}, fmt.Sprintf("lead_%d", lc): {"4"},
	}), group))
	assert302(t, "RFQCompareSave", rec)

	line := func(id int) string {
		return rfqStr(t, h, fmt.Sprintf(`SELECT %s FROM po_line WHERE id=$1`, rfqCols("unit_cost::float8", "lead_time_days")), id)
	}
	total := func(id int) string {
		return rfqStr(t, h, fmt.Sprintf(`SELECT %s FROM purchase_order WHERE id=$1`, rfqCols("total_cost::float8", "date_modified::date")), id)
	}
	if got := line(la); got != "1|4" {
		t.Errorf("open quote line = %q, want 1|4", got)
	}
	if got := total(qa); !strings.HasPrefix(got, "10|") {
		t.Errorf("open quote total|modified = %q, want recomputed 10|...", got)
	}
	for name, id := range map[string]int{"closed": lb, "cancelled": lc} {
		if got := line(id); got != "9|2" {
			t.Errorf("%s quote line = %q, want 9|2 (untouched)", name, got)
		}
	}
	for name, id := range map[string]int{"closed": qb, "cancelled": qc} {
		if got := total(id); got != "45|2026-01-01" {
			t.Errorf("%s quote total|modified = %q, want 45|2026-01-01 (untouched)", name, got)
		}
	}
}

// A group whose quotes are all closed or cancelled rejects the save instead of rewriting them (#262).
func TestIntegration_RFQ_CompareSave_RejectsWhenNoOpenQuote(t *testing.T) {
	h, f := lifecycleSetup(t)
	base := strings.TrimSuffix(f.Full, "-f")
	qa := seedRFQPO(t, h, f, base+"-aR3", "closed", 0)
	qb := seedRFQPO(t, h, f, base+"-bR3", "cancelled", qa)
	la := seedRFQLine(t, h, qa, 1, f.P1, 10, 9, 2)
	lb := seedRFQLine(t, h, qb, 1, f.P1, 10, 9, 2)

	rec := httptest.NewRecorder()
	group := strconv.Itoa(qa)
	h.RFQCompareSave(rec, withGroupParam(postForm("/rfq/"+group+"/compare", url.Values{
		fmt.Sprintf("cost_%d", la): {"1"}, fmt.Sprintf("cost_%d", lb): {"1"},
	}), group))
	assertStatus(t, "RFQCompareSave", rec, 200)
	if !strings.Contains(rec.Body.String(), "nothing was saved") {
		t.Errorf("body missing the no-open-quote error: %s", rec.Body.String())
	}
	for _, id := range []int{la, lb} {
		if got := rfqStr(t, h, fmt.Sprintf(`SELECT %s FROM po_line WHERE id=$1`, rfqCols("unit_cost::float8", "lead_time_days")), id); got != "9|2" {
			t.Errorf("line %d = %q, want 9|2 (untouched)", id, got)
		}
	}
}

func TestIntegration_RFQNew_RendersRFQForm(t *testing.T) {
	h := liveHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/rfqs/new", nil)
	rec := httptest.NewRecorder()
	h.RFQNew(rec, req)

	assertStatus(t, "RFQNew", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "New Request for Quotation") {
		t.Errorf("body missing RFQ marker text: %s", rec.Body.String())
	}
}

func TestIntegration_RFQAddSupplier_ClonesLinesBlanksSupplier(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	quoteID, quoteNumber := seedRFQQuote(t, h, ctx, 1001, 0, 10, 2.50)
	defer cleanupPO(ctx, h, quoteID)

	req := httptest.NewRequest(http.MethodGet, "/rfq/{id}/add-supplier", nil)
	req.SetPathValue("id", quoteNumber)

	rec := httptest.NewRecorder()
	h.RFQAddSupplier(rec, req)

	assertStatus(t, "RFQAddSupplier", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `value="RAW-1001"`) {
		t.Errorf("body missing cloned part number: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `value="1001"`) {
		t.Error("body still carries the source supplier_id (1001); expected it blanked")
	}
}

func TestIntegration_RFQCompare_BuildsGridWithBestMarkers(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	acmeID, _ := seedRFQQuote(t, h, ctx, 1001, 0, 10, 2.75) // Acme, total 27.50
	defer cleanupPO(ctx, h, acmeID)
	pmcID, _ := seedRFQQuote(t, h, ctx, 1002, acmeID, 10, 2.40) // Precision, total 24.00 (cheaper)
	defer cleanupPO(ctx, h, pmcID)

	req := withGroupParam(httptest.NewRequest(http.MethodGet, "/rfq/{group}/compare", nil), strconv.Itoa(acmeID))
	rec := httptest.NewRecorder()
	h.RFQCompare(rec, req)

	assertStatus(t, "RFQCompare", rec, http.StatusOK)
	body := rec.Body.String()
	if !strings.Contains(body, "Acme Fasteners") || !strings.Contains(body, "Precision Machining Co") {
		t.Errorf("body missing one of the two supplier names: %s", body)
	}
	if !strings.Contains(body, "Lowest") {
		t.Errorf("body missing the \"Lowest\" best-quote marker: %s", body)
	}
}

func TestIntegration_RFQCompareSave_PersistsCostAndRecomputesTotal(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	quoteID, _ := seedRFQQuote(t, h, ctx, 1001, 0, 10, 0) // unquoted line, cost 0
	defer cleanupPO(ctx, h, quoteID)

	var lineID int
	if err := h.queryRowContext(ctx,
		"SELECT id FROM po_line WHERE po_id=$1", quoteID,
	).Scan(&lineID); err != nil {
		t.Fatalf("look up seeded line id: %v", err)
	}

	rec := httptest.NewRecorder()
	h.RFQCompareSave(rec, withGroupParam(postForm("/rfq/{group}/compare", url.Values{
		fmt.Sprintf("cost_%d", lineID): {"3.25"},
		fmt.Sprintf("lead_%d", lineID): {"14"},
	}), strconv.Itoa(quoteID)))
	assert302(t, "RFQCompareSave", rec)
	if loc := rec.Header().Get("Location"); loc != fmt.Sprintf("/rfq/%d/compare", quoteID) {
		t.Errorf("Location = %q, want /rfq/%d/compare", loc, quoteID)
	}

	var unitCost float64
	var leadDays sql.NullInt64
	h.queryRowContext(ctx,
		"SELECT unit_cost, lead_time_days FROM po_line WHERE id=$1", lineID,
	).Scan(&unitCost, &leadDays)
	if unitCost != 3.25 {
		t.Errorf("unit_cost = %v, want 3.25", unitCost)
	}
	if !leadDays.Valid || leadDays.Int64 != 14 {
		t.Errorf("lead_time_days = %v, want 14", leadDays)
	}

	var totalCost float64
	h.queryRowContext(ctx,
		"SELECT total_cost FROM purchase_order WHERE ID=$1", quoteID,
	).Scan(&totalCost)
	if totalCost != 32.50 { // 10 qty * 3.25
		t.Errorf("total_cost = %v, want 32.50", totalCost)
	}
}

func TestIntegration_RFQConvert_AwardsWinnerAndCancelsSiblings(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	savedRoot := h.cfg().POFolderRoot
	h.cfg().POFolderRoot = ""
	defer func() { h.cfg().POFolderRoot = savedRoot }()

	acmeID, _ := seedRFQQuote(t, h, ctx, 1001, 0, 10, 2.75)             // Acme, total 27.50
	pmcID, pmcNumber := seedRFQQuote(t, h, ctx, 1002, acmeID, 10, 2.40) // Precision, total 24.00 (winner)
	base := purchasing.RFQBaseNumber(pmcNumber)

	rec := httptest.NewRecorder()
	h.RFQConvert(rec, withPath(postForm("/rfq/{id}/convert", url.Values{}), "id", pmcNumber))
	assert302(t, "RFQConvert", rec)
	if loc := rec.Header().Get("Location"); loc != "/po/"+base {
		t.Errorf("Location = %q, want /po/%s", loc, base)
	}

	var newID int
	if err := h.queryRowContext(ctx,
		"SELECT ID FROM purchase_order WHERE number=$1", base,
	).Scan(&newID); err != nil {
		t.Fatalf("look up converted PO: %v", err)
	}
	defer cleanupPO(ctx, h, newID)
	defer cleanupPO(ctx, h, acmeID)
	defer cleanupPO(ctx, h, pmcID)

	var newStatus string
	var newSupplierID sql.NullInt64
	var newGroupID sql.NullInt64
	h.queryRowContext(ctx,
		"SELECT status, supplier_id, rfq_group_id FROM purchase_order WHERE ID=$1", newID,
	).Scan(&newStatus, &newSupplierID, &newGroupID)
	if newStatus != "draft" {
		t.Errorf("new PO status = %q, want draft", newStatus)
	}
	if !newSupplierID.Valid || int(newSupplierID.Int64) != 1002 {
		t.Errorf("new PO supplier_id = %v, want 1002", newSupplierID)
	}
	if newGroupID.Valid {
		t.Errorf("new PO rfq_group_id = %v, want NULL", newGroupID)
	}
	newLines := countRows(t, h, ctx, fmt.Sprintf("po_line WHERE po_id=%d", newID))
	if newLines != 1 {
		t.Errorf("new PO line count = %d, want 1", newLines)
	}

	var pmcStatus, pmcActive string
	h.queryRowContext(ctx,
		"SELECT status, CAST(is_active AS VARCHAR) FROM purchase_order WHERE ID=$1", pmcID,
	).Scan(&pmcStatus, &pmcActive)
	if pmcStatus != "closed" {
		t.Errorf("awarded quote status = %q, want closed", pmcStatus)
	}

	var acmeStatus string
	h.queryRowContext(ctx,
		"SELECT status FROM purchase_order WHERE ID=$1", acmeID,
	).Scan(&acmeStatus)
	if acmeStatus != "cancelled" {
		t.Errorf("sibling quote status = %q, want cancelled", acmeStatus)
	}

	newPOHistory := countRows(t, h, ctx, fmt.Sprintf("purchase_order_history WHERE po_id=%d", newID))
	if newPOHistory != 1 {
		t.Errorf("new PO history rows = %d, want 1 (draft creation)", newPOHistory)
	}
	pmcHistory := countRows(t, h, ctx, fmt.Sprintf("purchase_order_history WHERE po_id=%d AND to_status='closed'", pmcID))
	if pmcHistory != 1 {
		t.Errorf("awarded quote history 'closed' rows = %d, want 1", pmcHistory)
	}
	acmeHistory := countRows(t, h, ctx, fmt.Sprintf("purchase_order_history WHERE po_id=%d AND to_status='cancelled'", acmeID))
	if acmeHistory != 1 {
		t.Errorf("sibling quote history 'cancelled' rows = %d, want 1", acmeHistory)
	}
}

func TestIntegration_RFQConvert_RejectsNonRFQStatus(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	_, poNumber, poCleanup := seedThrowawayPO(t, h, ctx) // status=draft, not an RFQ
	defer poCleanup()

	rec := httptest.NewRecorder()
	h.RFQConvert(rec, withPath(postForm("/rfq/{id}/convert", url.Values{}), "id", poNumber))
	assertStatus(t, "RFQConvert on non-RFQ", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "Only an RFQ can be converted to a PO.") {
		t.Errorf("expected rejection message, got: %s", rec.Body.String())
	}
}

func TestIntegration_RFQConvert_RejectsWhenBaseNumberTaken(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	quoteID, quoteNumber := seedRFQQuote(t, h, ctx, 1001, 0, 10, 2.50)
	defer cleanupPO(ctx, h, quoteID)
	base := purchasing.RFQBaseNumber(quoteNumber)

	// Manufacture the collision: insert a placeholder PO at the bare base number
	// the convert would try to claim.
	collisionID, _, collisionCleanup := seedThrowawayPO(t, h, ctx)
	defer collisionCleanup()
	if _, err := h.execContext(ctx,
		"UPDATE purchase_order SET number=$1 WHERE ID=$2", base, collisionID); err != nil {
		t.Fatalf("force collision PO number: %v", err)
	}

	rec := httptest.NewRecorder()
	h.RFQConvert(rec, withPath(postForm("/rfq/{id}/convert", url.Values{}), "id", quoteNumber))
	assertStatus(t, "RFQConvert with base number taken", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "already in use") {
		t.Errorf("expected \"already in use\" rejection, got: %s", rec.Body.String())
	}
}

// TestIntegration_RFQ_CreateLinksSupplier: creating an RFQ links its supplier to the parts on it
// once, keeps existing links, and sets no preferred supplier; a plain PO links nothing. A part
// number added later fills in the RFQ's link instead of adding a second one.
func TestIntegration_RFQ_CreateLinksSupplier(t *testing.T) {
	h, f := lifecycleSetup(t) // P1 is linked to Co as SPN-1; P2 has no link
	links := func() string {
		return rfqStr(t, h, `SELECT COALESCE(string_agg(part_id || ':' || COALESCE(supplier_pn,'∅') || ':' || COALESCE(preference::text,'∅'), ',' ORDER BY part_id, id),'')
			FROM supplier_part WHERE supplier_id=$1`, f.Co)
	}
	form := func(rfq string) url.Values {
		v := url.Values{"rfq": {rfq}, "supplier_id": {strconv.Itoa(f.Co)}}
		for i, partID := range []string{strconv.Itoa(f.P1), strconv.Itoa(f.P2), strconv.Itoa(f.P2), ""} {
			k := fmt.Sprintf("new_pol[%d]", i)
			v.Set(k+"[POLItem]", strconv.Itoa(i+1))
			v.Set(k+"[POLDesc]", "x")
			v.Set(k+"[POLQty]", "1")
			v.Set(k+"[POLPNID]", partID)
		}
		return v
	}

	before := links()
	createPO(t, h, "", form("0"))
	if got := links(); got != before {
		t.Errorf("plain PO: links = %s, want %s", got, before)
	}
	want := fmt.Sprintf("%d:SPN-1:1,%d:∅:∅", f.P1, f.P2)
	var rfqNumber string
	for i := range 2 {
		rfqNumber, _ = createPO(t, h, "", form("1"))
		if got := links(); got != want {
			t.Errorf("RFQ %d: links = %s, want %s", i+1, got, want)
		}
	}
	if d1, d2 := defaultSupplier(t, h, f.P1), defaultSupplier(t, h, f.P2); d1 != 0 || d2 != 0 {
		t.Errorf("preferred suppliers = %d, %d, want none", d1, d2)
	}

	// Editing the RFQ links the parts on lines added there.
	smokeExec(context.Background(), h, `DELETE FROM supplier_part WHERE part_id=$1`, f.P2)
	rec := httptest.NewRecorder()
	h.POUpdate(rec, withPath(postForm("/po/x", form("1")), "id", rfqNumber))
	assert302(t, "POUpdate", rec)
	if got := links(); got != want {
		t.Errorf("after editing the RFQ: links = %s, want %s", got, want)
	}

	for _, pn := range []string{"NEW", "NEW", "NEW2"} {
		if err := h.parts().LinkSupplierPN(context.Background(), f.P2, f.Co, pn); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := links(), fmt.Sprintf("%d:SPN-1:1,%d:NEW:∅,%d:NEW2:1", f.P1, f.P2, f.P2); got != want {
		t.Errorf("after adding part numbers: links = %s, want %s", got, want)
	}
}
