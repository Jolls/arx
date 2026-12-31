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
)

// Adding an assembly's parts to an existing RFQ from the Create RFQs preview (#686).

// openTestRFQ is a throwaway RFQ: quotes <Base>R1, R2, ... in one group.
type openTestRFQ struct {
	f      *rfqBOM
	Base   string
	Group  int // the first quote's id
	quotes int
}

// newOpenRFQ starts an RFQ, removed with every quote in its group when the test ends. Call it after
// newRFQBOM: its lines must go before f's parts do.
func newOpenRFQ(f *rfqBOM) *openTestRFQ {
	q := &openTestRFQ{f: f, Base: smokeUniq("Q")}
	f.t.Cleanup(func() {
		ctx := context.Background()
		const mine = `(SELECT id FROM purchase_order WHERE rfq_group_id=$1)`
		smokeExec(ctx, f.h, `DELETE FROM po_line WHERE po_id IN `+mine, q.Group)
		smokeExec(ctx, f.h, `DELETE FROM purchase_order_history WHERE po_id IN `+mine, q.Group)
		smokeExec(ctx, f.h, `DELETE FROM purchase_order WHERE rfq_group_id=$1`, q.Group)
	})
	return q
}

func (q *openTestRFQ) quote(supplier int, status string) int {
	q.f.t.Helper()
	q.quotes++
	var id int
	if err := q.f.h.queryRowContext(context.Background(), `INSERT INTO purchase_order
		(number, supplier_id, supplier_name, status, is_active, total_cost, date_modified, rfq_group_id)
		SELECT $1, id, name, $3::text, $3::text = 'rfq', 0, '2026-01-01', NULLIF($4::int, 0) FROM company WHERE id=$2 RETURNING id`,
		fmt.Sprintf("%sR%d", q.Base, q.quotes), supplier, status, q.Group).Scan(&id); err != nil {
		q.f.t.Fatalf("seed quote: %v", err)
	}
	if q.Group == 0 {
		q.Group = id
		if _, err := q.f.h.execContext(context.Background(), `UPDATE purchase_order SET rfq_group_id=id WHERE id=$1`, id); err != nil {
			q.f.t.Fatalf("seed quote group: %v", err)
		}
	}
	return id
}

// line adds a line; part is nil for one typed without a part.
func (q *openTestRFQ) line(quote, n int, part any, partNumber, description string, qty, cost float64) {
	q.f.t.Helper()
	if _, err := q.f.h.execContext(context.Background(), `INSERT INTO po_line
		(po_id, line_number, part_id, part_number_snapshot, revision_snapshot, description, qty, unit_cost) VALUES ($1,$2,$3,$4,'',$5,$6,$7)`,
		quote, n, part, partNumber, description, qty, cost); err != nil {
		q.f.t.Fatalf("seed line: %v", err)
	}
}

// quoteLines lists a quote's lines as "<n>:<part number or description>=<qty>@<unit cost>", with "?"
// after a line that has no part.
func quoteLines(t *testing.T, h *Handler, quote int) string {
	t.Helper()
	return rfqStr(t, h, `SELECT COALESCE(string_agg(line_number || ':' || COALESCE(NULLIF(part_number_snapshot,''), description) || '=' ||
		trim_scale(qty) || '@' || trim_scale(unit_cost) || CASE WHEN part_id IS NULL THEN '?' ELSE '' END, ' ' ORDER BY line_number, id), '')
		FROM po_line WHERE po_id=$1`, quote)
}

// groupQuotes lists an RFQ's quotes, oldest first, as "R<n>:<supplier>:<status>".
func (q *openTestRFQ) groupQuotes() string {
	q.f.t.Helper()
	return rfqStr(q.f.t, q.f.h, `SELECT COALESCE(string_agg(substring(number from 'R[0-9]+$') || ':' || supplier_id || ':' || status, ' ' ORDER BY id), '')
		FROM purchase_order WHERE rfq_group_id=$1`, q.Group)
}

// quoteID is the id of quote R<n>, 0 when there is none.
func (q *openTestRFQ) quoteID(n int) int {
	q.f.t.Helper()
	id, _ := strconv.Atoi(rfqStr(q.f.t, q.f.h, `SELECT COALESCE(MAX(id),0)::text FROM purchase_order WHERE number=$1`, fmt.Sprintf("%sR%d", q.Base, n)))
	return id
}

// onePart is a root assembly with one purchased part A, preferred supplier 1001.
func onePart(t *testing.T, h *Handler) (f *rfqBOM, root int, rootPN string, a int, aPN string) {
	f = newRFQBOM(t, h)
	root, rootPN = f.part("ROOT", "ASM", nil)
	a, aPN = f.part("A", "BUY", 1001)
	f.link(root, a)
	return f, root, rootPN, a, aPN
}

// addForm posts qty of one part in section 1001 to RFQ target.
func addForm(part int, qty, target string, suppliers ...string) url.Values {
	return url.Values{"n": {"1"}, "pid": {strconv.Itoa(part)}, "qty": {qty}, "sec": {"1001"}, "sup_1001": suppliers, "rfq_1001": {target}}
}

func TestIntegration_PartCreateRFQs_OpenRFQOptions(t *testing.T) {
	h := liveHandler(t)
	f, root, _, _, _ := onePart(t, h)
	open, closed := newOpenRFQ(f), newOpenRFQ(f)
	open.quote(1001, "cancelled")
	open.quote(1002, "rfq")
	closed.quote(1001, "closed")
	closed.quote(1002, "cancelled")
	body := previewRFQs(t, h, root)
	name := rfqStr(t, h, `SELECT name FROM company WHERE id=1002`)
	_, sel, found := strings.Cut(body, `<select name="rfq_1001"`)
	sel, _, _ = strings.Cut(sel, "</select>")
	if first := strings.Index(sel, `<option value="">New RFQ</option>`); !found || first < 0 || first > strings.Index(sel, fmt.Sprintf(`<option value="%d">`, open.Group)) {
		t.Errorf("section select doesn't start with New RFQ: %q", sel)
	}
	if want := fmt.Sprintf(`<option value="%d">RFQ %s &mdash; %s</option>`, open.Group, open.Base, name); !strings.Contains(sel, want) {
		t.Errorf("select lacks %q", want)
	}
	if strings.Contains(sel, closed.Base) {
		t.Error("select offers an RFQ without an open quote")
	}
}

func TestIntegration_PartCreateRFQs_OnRFQData(t *testing.T) {
	h := liveHandler(t)
	f, root, _, a, aPN := onePart(t, h)
	b, bPN := f.part("B", "BUY", nil)
	c, _ := f.part("C", "BUY", nil)
	f.link(root, b, c)
	f.supplierLink(a, 1001, 1000, 1)
	q := newOpenRFQ(f)
	q1, q2, q3 := q.quote(1001, "rfq"), q.quote(1002, "rfq"), q.quote(1004, "cancelled")
	q.line(q1, 1, a, aPN, "", 40, 0)
	q.line(q1, 2, nil, bPN, "typed", 3, 0)
	q.line(q2, 1, a, aPN, "", 1000, 0)
	q.line(q2, 2, a, aPN, "", 5, 0)
	q.line(q3, 1, a, aPN, "", 1, 0)

	body := previewRFQs(t, h, root)
	on, _ := pageData(t, body)["onRFQ"].(map[string]any)
	got := fmt.Sprint(on[strconv.Itoa(q.Group)])
	if want := fmt.Sprint(map[string]any{
		strconv.Itoa(a): map[string]any{"low": 40.0, "high": 1005.0, "new": 40.0, "by": map[string]any{"1001": 40.0, "1002": 1005.0}},
		strconv.Itoa(b): map[string]any{"low": 0.0, "high": 3.0, "new": 3.0, "by": map[string]any{"1001": 3.0, "1002": 0.0}},
	}); got != want {
		t.Errorf("quantities on the RFQ = %s, want %s", got, want)
	}
	if want := `value="1000" data-rfq-base="1" data-rfq-min="1000"`; !strings.Contains(body, want) {
		t.Errorf("preview lacks %q", want)
	}
}

func TestIntegration_RFQ_BOMAdd_RaisesAndAppends(t *testing.T) {
	h := liveHandler(t)
	f, root, rootPN, a, aPN := onePart(t, h)
	b, bPN := f.part("B", "BUY", 1001)
	f.link(root, b)
	q := newOpenRFQ(f)
	q1, q2, q3, q4 := q.quote(1001, "rfq"), q.quote(1004, "rfq"), q.quote(1002, "cancelled"), q.quote(1002, "closed")
	q.line(q1, 1, a, aPN, "", 1000, 2)
	q.line(q2, 1, a, aPN, "", 500, 0)
	q.line(q3, 1, a, aPN, "", 10, 1)
	q.line(q4, 1, a, aPN, "", 10, 1)
	for _, s := range []string{`UPDATE purchase_order SET tax1=1 WHERE id=$1`, `UPDATE po_line SET lead_time_days=14 WHERE po_id=$1`} {
		if _, err := h.execContext(context.Background(), s, q1); err != nil {
			t.Fatal(err)
		}
	}
	decided := func() string {
		return rfqStr(t, h, `SELECT string_agg(concat_ws('|', status, total_cost, date_modified), ' ' ORDER BY id) FROM purchase_order
			WHERE rfq_group_id=$1 AND status<>'rfq'`, q.Group) + quoteLines(t, h, q3) + quoteLines(t, h, q4)
	}
	before := decided()

	rec := confirmRFQs(t, f, root, rootPN, url.Values{"n": {"1"}, "pid": {strconv.Itoa(a), strconv.Itoa(b)}, "qty": {"40", "7"},
		"sec": {"1001", "1001"}, "sup_1001": {"1001"}, "rfq_1001": {strconv.Itoa(q.Group)}})
	assertStatus(t, "PartCreateRFQsConfirm", rec, 200)
	if got, want := quoteLines(t, h, q1), fmt.Sprintf("1:%s=1040@2 2:%s=7@0", aPN, bPN); got != want {
		t.Errorf("priced quote = %q, want %q", got, want)
	}
	if got, want := quoteLines(t, h, q2), fmt.Sprintf("1:%s=540@0 2:%s=7@0", aPN, bPN); got != want {
		t.Errorf("unpriced quote = %q, want %q", got, want)
	}
	if got := rfqStr(t, h, `SELECT trim_scale(po.total_cost) || '|' || l.lead_time_days FROM purchase_order po JOIN po_line l ON l.po_id=po.id
		WHERE po.id=$1 AND l.line_number=1`, q1); got != "2081|14" {
		t.Errorf("total|lead time = %q, want 2081|14", got)
	}
	if got := decided(); got != before {
		t.Errorf("decided quotes changed:\n got %q\nwant %q", got, before)
	}
	if got := bomQuotes(t, h, rootPN); got != "" {
		t.Errorf("new quotes = %q, want none", got)
	}
	body := rec.Body.String()
	requireContains(t, "result page", body, "Added parts to 1 existing RFQ.", fmt.Sprintf(`<a href="/rfq/%d/compare">RFQ %s</a>`, q.Group, q.Base))
	if strings.Contains(body, "Created ") {
		t.Error("result page says RFQs were created")
	}
	_, priced, _ := strings.Cut(body, "Priced lines")
	if !strings.Contains(priced, `<a href="/po/`+q.Base+`R1">`) || !strings.Contains(priced, aPN) ||
		strings.Contains(priced, q.Base+"R2") || strings.Contains(priced, bPN) {
		t.Errorf("priced list should name only %s on %sR1", aPN, q.Base)
	}
}

func TestIntegration_RFQ_BOMAdd_NewSupplierQuote(t *testing.T) {
	h := liveHandler(t)
	f, root, rootPN, a, aPN := onePart(t, h)
	b, bPN := f.part("B", "BUY", 1001)
	f.link(root, b)
	q := newOpenRFQ(f)
	q1, q2 := q.quote(1001, "rfq"), q.quote(1004, "rfq")
	q.line(q1, 1, a, aPN, "", 10, 2)
	q.line(q1, 2, nil, "", "setup", 3, 5)
	q.line(q1, 3, nil, bPN, "typed", 4, 0)
	q.line(q2, 1, a, aPN, "", 99, 0)
	q.line(q2, 2, nil, "ONLY-Q2", "", 2, 0)

	rec := confirmRFQs(t, f, root, rootPN, addForm(b, "5", strconv.Itoa(q.Group), "1001", "1002"))
	assertStatus(t, "PartCreateRFQsConfirm", rec, 200)
	if got, want := q.groupQuotes(), "R1:1001:rfq R2:1004:rfq R3:1002:rfq"; got != want {
		t.Fatalf("quotes = %q, want %q", got, want)
	}
	for _, c := range []struct {
		name, want string
		id         int
	}{
		{"first quote", fmt.Sprintf("1:%s=10@2 2:setup=3@5? 3:%s=9@0", aPN, bPN), q1},
		{"second quote", fmt.Sprintf("1:%s=99@0 2:ONLY-Q2=2@0? 3:%s=5@0", aPN, bPN), q2},
		{"new quote", fmt.Sprintf("1:%s=10@0 2:setup=3@0? 3:%s=9@0 4:ONLY-Q2=2@0?", aPN, bPN), q.quoteID(3)},
	} {
		if got := quoteLines(t, h, c.id); got != c.want {
			t.Errorf("%s = %q, want %q", c.name, got, c.want)
		}
	}
	if got := partLinks(t, h, b); got != "1001:∅ 1002:∅ 1004:∅" {
		t.Errorf("links = %q, want all three suppliers without a preference", got)
	}
	if got := defaultSupplier(t, h, b); got != 1001 {
		t.Errorf("preferred supplier = %d, want 1001", got)
	}
	requireContains(t, "result page", rec.Body.String(), "(new quote)")
}

// Two sections on one RFQ are added once, and a supplier in both gets one new quote.
func TestIntegration_RFQ_BOMAdd_SameRFQTwoSections(t *testing.T) {
	h := liveHandler(t)
	f, root, rootPN, a, aPN := onePart(t, h)
	b, bPN := f.part("B", "BUY", 1002)
	f.link(root, b)
	q := newOpenRFQ(f)
	q1 := q.quote(1004, "rfq")
	group := strconv.Itoa(q.Group)

	rec := confirmRFQs(t, f, root, rootPN, url.Values{"n": {"1"}, "pid": {strconv.Itoa(a), strconv.Itoa(b)}, "qty": {"2", "3"},
		"sec": {"1001", "1002"}, "sup_1001": {"1001", "1002"}, "sup_1002": {"1002", "1001"}, "rfq_1001": {group}, "rfq_1002": {group}})
	if got, want := q.groupQuotes(), "R1:1004:rfq R2:1001:rfq R3:1002:rfq"; got != want {
		t.Fatalf("quotes = %q, want %q", got, want)
	}
	for _, id := range []int{q1, q.quoteID(2), q.quoteID(3)} {
		if got, want := quoteLines(t, h, id), fmt.Sprintf("1:%s=2@0 2:%s=3@0", aPN, bPN); got != want {
			t.Errorf("quote %d = %q, want %q", id, got, want)
		}
	}
	requireContains(t, "result page", rec.Body.String(), "Added parts to 1 existing RFQ.")
}

func TestIntegration_RFQ_BOMAdd_Refused(t *testing.T) {
	h := liveHandler(t)
	f, root, rootPN, a, aPN := onePart(t, h)
	b, _ := f.part("B", "BUY", 1002)
	f.link(root, b)
	q := newOpenRFQ(f)
	q1 := q.quote(1001, "closed")
	q.line(q1, 1, a, aPN, "", 1, 0)
	for target, want := range map[string]string{
		strconv.Itoa(q.Group): "RFQ " + q.Base + " has no open quote left",
		"5001":                "Unknown RFQ", // an ordinary PO
		"2147483000":          "Unknown RFQ",
		"abc":                 "Unknown RFQ",
	} {
		v := url.Values{"n": {"1"}, "pid": {strconv.Itoa(b), strconv.Itoa(a)}, "qty": {"1", "1"}, "sec": {"1002", "1001"},
			"sup_1002": {"1002"}, "sup_1001": {"1001"}, "rfq_1002": {""}, "rfq_1001": {target}}
		rec := confirmRFQs(t, f, root, rootPN, v)
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: response lacks %q", target, want)
		}
		if got := bomQuotes(t, h, rootPN); got != "" {
			t.Errorf("%s: new quotes = %q, want none", target, got)
		}
		if got, want := quoteLines(t, h, q1), "1:"+aPN+"=1@0"; got != want {
			t.Errorf("%s: closed quote = %q, want %q", target, got, want)
		}
	}
}

// One confirm can create one RFQ and add to another; a failure saves neither.
func TestIntegration_RFQ_BOMAdd_MixedAndRollsBack(t *testing.T) {
	h := liveHandler(t)
	f, root, rootPN, a, aPN := onePart(t, h)
	b, _ := f.part("B", "BUY", 1002)
	f.link(root, b)
	q := newOpenRFQ(f)
	q1 := q.quote(1001, "rfq")
	q.line(q1, 1, a, aPN, "", 1, 0)
	form := func() url.Values {
		return url.Values{"n": {"1"}, "pid": {strconv.Itoa(b), strconv.Itoa(a)}, "qty": {"3", "4"}, "sec": {"1002", "1001"},
			"sup_1002": {"1002"}, "sup_1001": {"1001"}, "rfq_1002": {""}, "rfq_1001": {strconv.Itoa(q.Group)}}
	}

	restore := withFault(t, h, "AddPOLineQtys")
	rec := confirmRFQs(t, f, root, rootPN, form())
	restore()
	if want := "Error adding to RFQ " + q.Base; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("response lacks %q", want)
	}
	if got, lines := bomQuotes(t, h, rootPN), quoteLines(t, h, q1); got != "" || lines != "1:"+aPN+"=1@0" {
		t.Errorf("after a failure: new quotes %q, existing quote %q; want none, unchanged", got, lines)
	}

	rec = confirmRFQs(t, f, root, rootPN, form())
	requireContains(t, "result page", rec.Body.String(), "Created 1 RFQ.", "Added parts to 1 existing RFQ.")
	if got, want := bomQuotes(t, h, rootPN), fmt.Sprintf("1002:R1:%d", b); got != want {
		t.Errorf("new quotes = %q, want %q", got, want)
	}
	if got, want := quoteLines(t, h, q1), "1:"+aPN+"=5@0"; got != want {
		t.Errorf("existing quote = %q, want %q", got, want)
	}
}

// An RFQ converted while the add waits for it is refused.
func TestIntegration_RFQ_BOMAdd_QueuesBehindConvert(t *testing.T) {
	h := liveHandler(t)
	f, root, rootPN, a, aPN := onePart(t, h)
	q := newOpenRFQ(f)
	q1 := q.quote(1001, "rfq")
	q.line(q1, 1, a, aPN, "", 1, 0)
	var rec *httptest.ResponseRecorder
	raceHandler(t, h, context.Background(), []string{`UPDATE purchase_order SET status='closed' WHERE id=$1`}, [][]any{{q1}},
		func() { rec = confirmRFQs(t, f, root, rootPN, addForm(a, "4", strconv.Itoa(q.Group), "1001")) })
	requireContains(t, "response", rec.Body.String(), "no open quote left")
	if got, want := quoteLines(t, h, q1), "1:"+aPN+"=1@0"; got != want {
		t.Errorf("converted quote = %q, want %q", got, want)
	}
}

// Sending the same preview again, as a page refresh does, adds nothing twice.
func TestIntegration_RFQ_BOMAdd_RefusesRepeat(t *testing.T) {
	h := liveHandler(t)
	f, root, rootPN, a, aPN := onePart(t, h)
	q := newOpenRFQ(f)
	q1 := q.quote(1001, "rfq")
	q.line(q1, 1, a, aPN, "", 1, 0)
	_, rev, _ := strings.Cut(previewRFQs(t, h, root), fmt.Sprintf(`name="rev_%d" value="`, q.Group))
	rev, _, _ = strings.Cut(rev, `"`)
	if rev == "" {
		t.Fatal("preview doesn't carry the RFQ's state")
	}
	form := addForm(a, "4", strconv.Itoa(q.Group), "1001")
	form.Set(fmt.Sprintf("rev_%d", q.Group), rev)
	requireContains(t, "first", confirmRFQs(t, f, root, rootPN, form).Body.String(), "Added parts to 1 existing RFQ.")
	requireContains(t, "repeat", confirmRFQs(t, f, root, rootPN, form).Body.String(), "RFQ "+q.Base+" changed since the preview")
	if got, want := quoteLines(t, h, q1), "1:"+aPN+"=5@0"; got != want {
		t.Errorf("quote = %q, want %q", got, want)
	}
}

// A quote added to the RFQ while the add waits is seen: the preview is out of date, so nothing is saved.
func TestIntegration_RFQ_BOMAdd_SeesQuoteAddedMeanwhile(t *testing.T) {
	h := liveHandler(t)
	f, root, rootPN, a, _ := onePart(t, h)
	q := newOpenRFQ(f)
	q1 := q.quote(1004, "rfq")
	var rec *httptest.ResponseRecorder
	raceHandler(t, h, context.Background(),
		[]string{`SELECT id FROM purchase_order WHERE id=$1 FOR UPDATE`,
			`INSERT INTO purchase_order (number, supplier_id, status, is_active, rfq_group_id) VALUES ($1, 1002, 'rfq', TRUE, $2)`},
		[][]any{{q1}, {q.Base + "R2", q.Group}},
		func() { rec = confirmRFQs(t, f, root, rootPN, addForm(a, "4", strconv.Itoa(q.Group), "1001")) })
	requireContains(t, "response", rec.Body.String(), "RFQ "+q.Base+" changed since the preview")
	if got, want := q.groupQuotes(), "R1:1004:rfq R2:1002:rfq"; got != want {
		t.Fatalf("quotes = %q, want %q", got, want)
	}
	if got := quoteLines(t, h, q1); got != "" {
		t.Errorf("first quote = %q, want no lines", got)
	}
}
