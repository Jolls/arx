//go:build integration

package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestIntegration_StockMismatch(t *testing.T) {
	h := liveHandler(t)
	add := func(onHand string, txns ...string) (int, string) {
		t.Helper()
		id, pn := repPart(t, h, "BUY")
		repExec(t, h, `UPDATE part SET stock_on_hand=$2::text::numeric WHERE id=$1`, id, onHand)
		for _, q := range txns {
			stockTxn(t, h, id, q, 0)
		}
		return id, pn
	}
	over, overPN := add("10", "4", "3")
	bare, barePN := add("0.00000001")
	under, underPN := add("0", "5")
	dwg, dwgPN := add("1") // no Transactions tab
	repExec(t, h, `UPDATE part SET category='DWG' WHERE id=$1`, dwg)
	_, okPN := add("3", "5", "-2")
	_, emptyPN := add("0")
	gone, gonePN := add("9")
	repExec(t, h, `UPDATE part SET is_active=FALSE WHERE id=$1`, gone)

	rows := stockRows(t, h.recordChecks(), "stock-mismatch", "Part Number", "On Hand", "Transactions total", "Difference")
	for _, c := range []struct {
		id                       int
		pn, onHand, total, delta string
	}{
		{over, overPN, "10", "7", "3"},
		{bare, barePN, "0.00000001", "0", "0.00000001"},
		{under, underPN, "0", "5", "-5"},
	} {
		wantRow(t, rows, c.pn, checkCell{Text: c.pn, URL: fmt.Sprintf("/part/%d/transactions", c.id)},
			checkCell{Text: c.onHand}, checkCell{Text: c.total}, checkCell{Text: c.delta})
	}
	wantRow(t, rows, dwgPN, checkCell{Text: dwgPN, URL: fmt.Sprintf("/part/%d", dwg)},
		checkCell{Text: "1"}, checkCell{Text: "0"}, checkCell{Text: "1"})
	for _, pn := range []string{okPN, emptyPN, gonePN} {
		if got := rows[pn]; got != nil {
			t.Errorf("listed %v, want %s left out", got, pn)
		}
	}

	rec := getAs(t, h, "/settings/utilities/stock-mismatch", &User{ID: seedAdminUserID, Username: "admin", IsAdmin: true})
	assertStatusOK(t, rec)
	requireContains(t, "fragment", rec.Body.String(), fmt.Sprintf(`<a href="/part/%d/transactions">%s</a>`, over, overPN))
}

func TestIntegration_LookAlikes(t *testing.T) {
	h := liveHandler(t)
	// uniq is "LA-<time>-<n>"; dropping or respacing its dashes gives a look-alike.
	uniq := smokeUniq("LA")
	spaced := strings.ReplaceAll(uniq, "-", " ")
	tight := strings.ToLower(strings.ReplaceAll(uniq, "-", ""))

	part := func(pn string, active bool) int {
		t.Helper()
		id, _ := repPart(t, h, "BUY")
		repExec(t, h, `UPDATE part SET part_number=$2, is_active=$3 WHERE id=$1`, id, pn, active)
		return id
	}
	p1 := part(uniq+"-P", true)
	p2 := part(spaced+" p", true)
	p3 := part(tight+"p", true)
	part(uniq+"P", false)
	part(uniq+"-Q", true) // one character differs from nothing
	part(uniq+".P", true) // a dot counts

	company := func(name string, active bool) int {
		t.Helper()
		id, _ := repCompany(t, h)
		repExec(t, h, `UPDATE company SET name=$2, is_active=$3 WHERE id=$1`, id, name, active)
		return id
	}
	c1 := company(uniq+" Co", true)
	c2 := company(tight+"CO", true)
	company(spaced+" co", false)
	company(uniq+" Company", true)

	makerA := company("Maker A "+uniq, true)
	makerB := company("Maker B "+uniq, true)
	mfg := func(part, maker int, number string, active bool) {
		t.Helper()
		repInsert(t, h, `INSERT INTO mfg_part (part_id, mfg_id, mfg_part_number, is_active) VALUES ($1,$2,$3,$4) RETURNING id`,
			[]any{part, maker, number, active}, `DELETE FROM mfg_part WHERE id=$1`)
	}
	holder := func(n int) (int, string) {
		t.Helper()
		pn := uniq + "-holder" + strconv.Itoa(n)
		return part(pn, true), pn
	}
	h1, pn1 := holder(1)
	h2, pn2 := holder(2)
	h3, pn3 := holder(3)
	repExec(t, h, `UPDATE part SET category='DWG' WHERE id=$1`, h3) // no Mfg Parts tab
	h4, _ := holder(4)
	h5, _ := holder(5)
	gone, _ := holder(6)
	repExec(t, h, `UPDATE part SET is_active=FALSE WHERE id=$1`, gone)
	mfg(h1, makerA, "UQ-77", true)
	mfg(h2, makerA, "uq 77", true)
	mfg(h3, makerA, "UQ-77", true) // same spelling as h1's
	mfg(h4, makerA, "U Q77", false)
	mfg(gone, makerA, "Uq77", true)
	mfg(h4, makerB, "uq77", true)   // another manufacturer
	mfg(h4, makerB, "SAME-1", true) // one number on two parts is not a look-alike
	mfg(h5, makerB, "SAME-1", true)
	mfg(h1, makerA, " - ", true) // nothing left to compare
	mfg(h2, makerA, "--", true)

	c, ok := findCheck(h.recordChecks(), "look-alikes")
	if !ok {
		t.Fatal("no look-alikes check")
	}
	if want := []string{"Type", "Record", "Looks like"}; !slices.Equal(c.Headers, want) {
		t.Errorf("headers = %v, want %v", c.Headers, want)
	}
	rows, err := c.run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// This test's rows, as "type|record|url" → the sorted "looks like" values.
	got := map[string][]string{}
	var at []int // their positions, per type
	var types []string
	for i, r := range rows {
		if !strings.Contains(r[1].Text, uniq) && !strings.Contains(r[1].Text, spaced) && !strings.Contains(r[1].Text, tight) {
			continue
		}
		others := strings.Split(r[2].Text, ", ")
		slices.Sort(others)
		got[r[0].Text+"|"+r[1].Text+"|"+r[1].URL] = others
		at = append(at, i)
		types = append(types, r[0].Text)
	}
	mfgRecord := func(number, pn string, part int) string {
		return fmt.Sprintf("Manufacturer part|Maker A %s: %s (part %s)|/part/%d/mfg-parts", uniq, number, pn, part)
	}
	sorted := func(s ...string) []string { slices.Sort(s); return s }
	want := map[string][]string{
		fmt.Sprintf("Part|%s-P|/part/%d", uniq, p1):                   sorted(spaced+" p", tight+"p"),
		fmt.Sprintf("Part|%s p|/part/%d", spaced, p2):                 sorted(uniq+"-P", tight+"p"),
		fmt.Sprintf("Part|%sp|/part/%d", tight, p3):                   sorted(uniq+"-P", spaced+" p"),
		fmt.Sprintf("Company|%s Co|/supplier/%d", uniq, c1):           {tight + "CO"},
		fmt.Sprintf("Company|%sCO|/supplier/%d", tight, c2):           {uniq + " Co"},
		mfgRecord("UQ-77", pn1, h1):                                   {"uq 77"},
		mfgRecord("uq 77", pn2, h2):                                   {"UQ-77"},
		strings.TrimSuffix(mfgRecord("UQ-77", pn3, h3), "/mfg-parts"): {"uq 77"},
	}
	for k, v := range want {
		if !slices.Equal(got[k], v) {
			t.Errorf("row %s looks like %q, want %q", k, got[k], v)
		}
	}
	for k, v := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("unexpected row %s looks like %q", k, v)
		}
	}
	// A group's rows are together, and parts come before companies before manufacturer parts.
	wantTypes := []string{"Part", "Part", "Part", "Company", "Company", "Manufacturer part", "Manufacturer part", "Manufacturer part"}
	if !slices.Equal(types, wantTypes) {
		t.Errorf("types in order = %v, want %v", types, wantTypes)
	}
	for i := 1; i < len(at); i++ {
		if types[i] == types[i-1] && at[i] != at[i-1]+1 {
			t.Errorf("rows of one group are apart: positions %v", at)
		}
	}
}

func TestIntegration_POLineWrongPart(t *testing.T) {
	h := liveHandler(t)
	co, _ := repCompany(t, h)
	linked, linkedPN := repPart(t, h, "BUY")
	_, otherPN := repPart(t, h, "BUY")
	twin, _ := repPart(t, h, "BUY") // the linked part's number in other capitals
	repExec(t, h, `UPDATE part SET part_number=$2 WHERE id=$1`, twin, strings.ToLower(linkedPN))
	line := func(po, number int, snapshot string, part any) {
		t.Helper()
		repInsert(t, h, `INSERT INTO po_line (po_id, line_number, part_number_snapshot, part_id, qty) VALUES ($1,$2,$3,$4,1) RETURNING id`,
			[]any{po, number, snapshot, part}, `DELETE FROM po_line WHERE id=$1`)
	}
	open, openNum := repPO(t, h, co, strp("open"), nil, nil)
	line(open, 2, " "+strings.ToLower(otherPN)+" ", linked)
	line(open, 1, otherPN, linked)
	line(open, 3, strings.ToLower(linkedPN), linked) // its own number
	line(open, 4, "OLD-"+linkedPN, linked)           // renumbered: no part has it
	line(open, 5, otherPN, nil)                      // not linked
	line(open, 6, " "+linkedPN+" ", linked)          // its own number, untrimmed
	closed, closedNum := repPO(t, h, co, strp("closed"), boolp(false), nil)
	line(closed, 1, otherPN, linked)
	rfq, rfqNum := repPO(t, h, co, strp("rfq"), nil, nil)
	line(rfq, 1, otherPN, linked)
	cancelled, cancelledNum := repPO(t, h, co, strp("cancelled"), boolp(false), nil)
	line(cancelled, 1, otherPN, linked)

	rows := stockRows(t, h.recordChecks(), "po-line-wrong-part", "PO", "Line", "Part number on the line", "Linked part")
	row := func(num, line, snapshot string) []checkCell {
		return []checkCell{{Text: num, URL: "/po/" + num}, {Text: line}, {Text: snapshot},
			{Text: linkedPN, URL: fmt.Sprintf("/part/%d", linked)}}
	}
	for num, want := range map[string][][]checkCell{
		openNum:   {row(openNum, "1", otherPN), row(openNum, "2", strings.ToLower(otherPN))},
		closedNum: {row(closedNum, "1", otherPN)},
		rfqNum:    {row(rfqNum, "1", otherPN)},
	} {
		if got := rows[num]; !slices.EqualFunc(got, want, slices.Equal) {
			t.Errorf("rows for PO %s = %v, want %v", num, got, want)
		}
	}
	if got := rows[cancelledNum]; got != nil {
		t.Errorf("listed a cancelled PO: %v", got)
	}
}
