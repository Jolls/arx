//go:build integration

package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"slices"
	"testing"
)

// stockRows runs the check and returns its rows by the text of their first column, checking the
// column names on the way.
func stockRows(t *testing.T, checks []dataCheck, key string, headers ...string) map[string][][]checkCell {
	t.Helper()
	c, ok := findCheck(checks, key)
	if !ok {
		t.Fatalf("no check %q", key)
	}
	if !slices.Equal(c.Headers, headers) {
		t.Errorf("%s headers = %v, want %v", key, c.Headers, headers)
	}
	rows, err := c.run(context.Background())
	if err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	byFirst := map[string][][]checkCell{}
	for _, r := range rows {
		byFirst[r[0].Text] = append(byFirst[r[0].Text], r)
	}
	return byFirst
}

// wantRow asserts that first is listed exactly once, with these cells.
func wantRow(t *testing.T, rows map[string][][]checkCell, first string, want ...checkCell) {
	t.Helper()
	got := rows[first]
	if len(got) != 1 || !slices.Equal(got[0], want) {
		t.Errorf("rows for %s = %v, want one row %v", first, got, want)
	}
}

// stockTxn adds a ledger row without moving the part's on-hand; lot 0 means no lot.
func stockTxn(t *testing.T, h *Handler, part int, qty string, lot int) {
	t.Helper()
	repInsert(t, h, `INSERT INTO inventory_transaction (part_id, txn_type, qty, txn_date, lot_id)
		VALUES ($1,'adjustment',$2::text::numeric,CURRENT_DATE,NULLIF($3::int,0)) RETURNING id`,
		[]any{part, qty, lot},
		`DELETE FROM inventory_transaction WHERE id=$1`)
}

func TestIntegration_NegativeStock(t *testing.T) {
	h := liveHandler(t)
	add := func(category, onHand string) (int, string) {
		t.Helper()
		id, pn := repPart(t, h, category)
		repExec(t, h, `UPDATE part SET stock_on_hand=$2::text::numeric WHERE id=$1`, id, onHand)
		return id, pn
	}
	low, lowPN := add("BUY", "-2.5")
	none, nonePN := add("BUY", "-0.00000001")
	repExec(t, h, `UPDATE part SET category=NULL WHERE id=$1`, none)
	_, zeroPN := add("BUY", "0")
	_, unstockedPN := add("DWG", "-3") // Inventory off
	gone, gonePN := add("BUY", "-4")
	repExec(t, h, `UPDATE part SET is_active=FALSE WHERE id=$1`, gone)

	rows := stockRows(t, h.stockChecks(), "negative-stock", "Part Number", "Description", "On Hand")
	wantRow(t, rows, lowPN, checkCell{Text: lowPN, URL: fmt.Sprintf("/part/%d/transactions", low)},
		checkCell{Text: "rpt desc"}, checkCell{Text: "-2.5"})
	wantRow(t, rows, nonePN, checkCell{Text: nonePN, URL: fmt.Sprintf("/part/%d/transactions", none)},
		checkCell{Text: "rpt desc"}, checkCell{Text: "-0.00000001"})
	for _, pn := range []string{zeroPN, unstockedPN, gonePN} {
		if got := rows[pn]; got != nil {
			t.Errorf("listed %v, want %s left out", got, pn)
		}
	}

	user := &User{ID: 7, Username: "tester"}
	rec := getAs(t, h, "/reports/data-quality/negative-stock", user)
	assertStatusOK(t, rec)
	requireContains(t, "fragment", rec.Body.String(), fmt.Sprintf(`<a href="/part/%d/transactions">%s</a>`, low, lowPN), "-2.5")
	rec = getAs(t, h, "/reports/data-quality/negative-stock/export", user)
	assertStatusOK(t, rec)
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if !csvRowsContain(records, []string{lowPN, "rpt desc", "-2.5"}) {
		t.Errorf("CSV = %v, want a row for %s", records, lowPN)
	}
}

func TestIntegration_UnlottedStock(t *testing.T) {
	h := liveHandler(t)
	add := func(mode string) (int, string) {
		t.Helper()
		id, pn := repPart(t, h, "BUY")
		repExec(t, h, `UPDATE part SET tracking_mode=$2 WHERE id=$1`, id, mode)
		return id, pn
	}
	lot := func(part int) int {
		t.Helper()
		return repInsert(t, h, `INSERT INTO lot (part_id) VALUES ($1) RETURNING id`, []any{part}, `DELETE FROM lot WHERE id=$1`)
	}
	some, somePN := add("lot")
	stockTxn(t, h, some, "3", 0)
	stockTxn(t, h, some, "-1", 0)
	stockTxn(t, h, some, "10", lot(some))
	short, shortPN := add("lot_serial")
	stockTxn(t, h, short, "-1.5", 0)

	dwg, dwgPN := add("lot") // no Transactions tab
	repExec(t, h, `UPDATE part SET category='DWG' WHERE id=$1`, dwg)
	stockTxn(t, h, dwg, "1", 0)

	even, evenPN := add("lot") // the rows without a lot cancel out
	evenLot := lot(even)
	stockTxn(t, h, even, "5", 0)
	stockTxn(t, h, even, "-5", 0)
	stockTxn(t, h, even, "4", evenLot)
	untracked, untrackedPN := add("none")
	stockTxn(t, h, untracked, "3", 0)
	serial, serialPN := add("serial")
	stockTxn(t, h, serial, "3", 0)
	gone, gonePN := add("lot")
	stockTxn(t, h, gone, "3", 0)
	repExec(t, h, `UPDATE part SET is_active=FALSE WHERE id=$1`, gone)

	rows := stockRows(t, h.stockChecks(), "unlotted-stock", "Part Number", "Description", "Quantity without a lot")
	wantRow(t, rows, somePN, checkCell{Text: somePN, URL: fmt.Sprintf("/part/%d/transactions", some)},
		checkCell{Text: "rpt desc"}, checkCell{Text: "2"})
	wantRow(t, rows, shortPN, checkCell{Text: shortPN, URL: fmt.Sprintf("/part/%d/transactions", short)},
		checkCell{Text: "rpt desc"}, checkCell{Text: "-1.5"})
	wantRow(t, rows, dwgPN, checkCell{Text: dwgPN, URL: fmt.Sprintf("/part/%d", dwg)},
		checkCell{Text: "rpt desc"}, checkCell{Text: "1"})
	for _, pn := range []string{evenPN, untrackedPN, serialPN, gonePN} {
		if got := rows[pn]; got != nil {
			t.Errorf("listed %v, want %s left out", got, pn)
		}
	}
}
