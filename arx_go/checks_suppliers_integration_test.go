//go:build integration

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// supPart adds an active part of the category, removing it and its links, prices and BOM lines on cleanup.
func supPart(t *testing.T, h *Handler, category string) (int, string) {
	t.Helper()
	pn := smokeUniq("SUP-P")
	id := repInsert(t, h, `INSERT INTO part (part_number, description, revision, category) VALUES ($1,'sup desc','A',$2) RETURNING id`,
		[]any{pn, category},
		`UPDATE part SET default_supplier_id=NULL WHERE id=$1`,
		`DELETE FROM price WHERE part_id=$1`,
		`DELETE FROM supplier_part WHERE part_id=$1`,
		`DELETE FROM bom WHERE parent_part_id=$1 OR component_part_id=$1`,
		`DELETE FROM part WHERE id=$1`)
	return id, pn
}

// supLink adds a supplier link; a nil pn is stored as NULL.
func supLink(t *testing.T, h *Handler, partID, supplierID int, pn any) int {
	t.Helper()
	return repInsert(t, h, `INSERT INTO supplier_part (part_id, supplier_id, supplier_pn) VALUES ($1,$2,$3) RETURNING id`,
		[]any{partID, supplierID, pn}, `DELETE FROM supplier_part WHERE id=$1`)
}

func supPrefer(t *testing.T, h *Handler, partID, supplierID int) {
	t.Helper()
	repExec(t, h, `UPDATE part SET default_supplier_id=$2 WHERE id=$1`, partID, supplierID)
}

// supCheck runs the named Data Quality check and returns its rows by the text of their first cell,
// so a test can look at its own rows only. It fails if that text is on two rows.
func supCheck(t *testing.T, h *Handler, key string, headers ...string) map[string][]checkCell {
	t.Helper()
	c, ok := findCheck(h.dataQualityChecks(), key)
	if !ok {
		t.Fatalf("no check %q", key)
	}
	if !slices.Equal(c.Headers, headers) {
		t.Errorf("%s headers = %q, want %q", key, c.Headers, headers)
	}
	rows, err := c.run(context.Background())
	if err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	byName := map[string][]checkCell{}
	for _, r := range rows {
		name := r[0].Text
		// duplicate-supplier-links has one row per part and supplier, so key those by both.
		if key == "duplicate-supplier-links" {
			name += "|" + r[1].Text
		}
		if _, dup := byName[name]; dup {
			t.Errorf("%s lists %s twice", key, name)
		}
		byName[name] = r
	}
	return byName
}

func supTexts(cells []checkCell) []string {
	var out []string
	for _, c := range cells {
		out = append(out, c.Text)
	}
	return out
}

// supWant checks one row's cells and its link; a nil want means the row must be absent.
func supWant(t *testing.T, rows map[string][]checkCell, name, url string, want []string) {
	t.Helper()
	got, ok := rows[name]
	switch {
	case want == nil:
		if ok {
			t.Errorf("%s listed: %q, want absent", name, supTexts(got))
		}
	case !ok:
		t.Errorf("%s not listed", name)
	default:
		if !slices.Equal(supTexts(got), want) {
			t.Errorf("%s = %q, want %q", name, supTexts(got), want)
		}
		if got[0].URL != url {
			t.Errorf("%s URL = %q, want %q", name, got[0].URL, url)
		}
	}
}

// One row per part and supplier with two or more links (#705).
func TestIntegration_Check_DuplicateSupplierLinks(t *testing.T) {
	h := liveHandler(t)
	co, coName := repCompany(t, h)
	co2, _ := repCompany(t, h)

	cases := []struct {
		name                 string
		links                []any // in the order added
		used, others, reason string
	}{
		{"spelling", []any{"AB-12 c", "ab12C"}, "AB-12 c", "ab12C", "Differs only in capitals, spaces or dashes"},
		{"same", []any{"X1", "X1"}, "X1", "X1", "Same part number"},
		{"different", []any{"X1", "X2"}, "X1", "X2", "Different part numbers: only the first is used"},
		// Numbers made only of dashes and spaces are compared exactly.
		{"dashes only", []any{"-", "--"}, "-", "--", "Different part numbers: only the first is used"},
		{"blank first", []any{nil, "X1"}, "(blank)", "X1", "Blank part number"},
		{"blank other", []any{"X1", "  "}, "X1", "(blank)", "Blank part number"},
		{"three", []any{"X1", "X1", ""}, "X1", "X1, (blank)", "Same part number; Blank part number"},
		{"each once", []any{"X1", "Y", "Z"}, "X1", "Y, Z", "Different part numbers: only the first is used"},
	}
	ids, pns := make([]int, len(cases)), make([]string, len(cases))
	for i, c := range cases {
		ids[i], pns[i] = supPart(t, h, "BUY")
		for _, pn := range c.links {
			supLink(t, h, ids[i], co, pn)
		}
	}
	// Near miss: one link to each of two suppliers. An inactive part's duplicates are left out.
	near, nearPN := supPart(t, h, "BUY")
	supLink(t, h, near, co, "X1")
	supLink(t, h, near, co2, "X1")
	// A part whose category has no Suppliers tab links to the part.
	dwg, dwgPN := supPart(t, h, "DWG")
	supLink(t, h, dwg, co, "X1")
	supLink(t, h, dwg, co, "X1")
	gone, gonePN := supPart(t, h, "BUY")
	supLink(t, h, gone, co, "X1")
	supLink(t, h, gone, co, "X1")
	repExec(t, h, `UPDATE part SET is_active=FALSE WHERE id=$1`, gone)

	rows := supCheck(t, h, "duplicate-supplier-links", "Part Number", "Supplier", "Used by Arx", "Other links", "Problem")
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			supWant(t, rows, pns[i]+"|"+coName, fmt.Sprintf("/part/%d/suppliers", ids[i]),
				[]string{pns[i], coName, c.used, c.others, c.reason})
		})
	}
	supWant(t, rows, dwgPN+"|"+coName, fmt.Sprintf("/part/%d", dwg), []string{dwgPN, coName, "X1", "X1", "Same part number"})
	for name := range rows {
		if strings.HasPrefix(name, nearPN+"|") || strings.HasPrefix(name, gonePN+"|") {
			t.Errorf("listed %s", name)
		}
	}
}

// Every category that is Purchased counts, not a fixed list (#705).
func TestIntegration_Check_NoPreferredSupplier(t *testing.T) {
	h := liveHandler(t)
	co, _ := repCompany(t, h)
	mfg, mfgPN := supPart(t, h, "MFG")
	raw, rawPN := supPart(t, h, "RAW")
	_, asmPN := supPart(t, h, "ASM") // not Purchased
	has, hasPN := supPart(t, h, "BUY")
	supPrefer(t, h, has, co)
	gone, gonePN := supPart(t, h, "BUY")
	repExec(t, h, `UPDATE part SET is_active=FALSE WHERE id=$1`, gone)

	rows := supCheck(t, h, "no-preferred-supplier", partListHeaders...)
	supWant(t, rows, mfgPN, fmt.Sprintf("/part/%d/suppliers", mfg), []string{mfgPN, "sup desc", "MFG"})
	supWant(t, rows, rawPN, fmt.Sprintf("/part/%d/suppliers", raw), []string{rawPN, "sup desc", "RAW"})
	for _, pn := range []string{asmPN, hasPN, gonePN} {
		supWant(t, rows, pn, "", nil)
	}
}

func TestIntegration_Check_InactivePreferredSupplier(t *testing.T) {
	h := liveHandler(t)
	company := func(isActive, isSupplier bool) (int, string) {
		id, name := repCompany(t, h)
		repExec(t, h, `UPDATE company SET is_active=$2, is_supplier=$3 WHERE id=$1`, id, isActive, isSupplier)
		return id, name
	}
	prefer := func(co int) (int, string) {
		id, pn := supPart(t, h, "BUY")
		supPrefer(t, h, id, co)
		return id, pn
	}
	good, _ := company(true, true)
	inactive, inactiveName := company(false, true)
	notSupplier, notSupplierName := company(true, false)
	both, bothName := company(false, false)

	_, goodPN := prefer(good)
	p1, pn1 := prefer(inactive)
	p2, pn2 := prefer(notSupplier)
	p3, pn3 := prefer(both)
	dwg, dwgPN := supPart(t, h, "DWG") // no Suppliers tab
	supPrefer(t, h, dwg, inactive)
	gone, gonePN := prefer(inactive)
	repExec(t, h, `UPDATE part SET is_active=FALSE WHERE id=$1`, gone)

	rows := supCheck(t, h, "inactive-preferred-supplier", "Part Number", "Preferred supplier", "Problem")
	supWant(t, rows, pn1, fmt.Sprintf("/part/%d/suppliers", p1), []string{pn1, inactiveName, "Inactive"})
	supWant(t, rows, pn2, fmt.Sprintf("/part/%d/suppliers", p2), []string{pn2, notSupplierName, "Not marked as a supplier"})
	supWant(t, rows, pn3, fmt.Sprintf("/part/%d/suppliers", p3), []string{pn3, bothName, "Inactive and not marked as a supplier"})
	supWant(t, rows, dwgPN, fmt.Sprintf("/part/%d", dwg), []string{dwgPN, inactiveName, "Inactive"})
	supWant(t, rows, goodPN, "", nil)
	supWant(t, rows, gonePN, "", nil)
}

// A purchased or labor part on an active BOM with neither a preferred-supplier price nor a unit cost.
func TestIntegration_Check_NoCost(t *testing.T) {
	h := liveHandler(t)
	co, _ := repCompany(t, h)
	other, _ := repCompany(t, h)
	top, _ := supPart(t, h, "ASM")
	top2, _ := supPart(t, h, "ASM")
	dead, _ := supPart(t, h, "ASM")
	repExec(t, h, `UPDATE part SET is_active=FALSE WHERE id=$1`, dead)

	line := 0
	child := func(category string, parents ...int) (int, string) {
		id, pn := supPart(t, h, category)
		for _, p := range parents {
			line++
			repExec(t, h, `INSERT INTO bom (parent_part_id, component_part_id, line_number, qty) VALUES ($1,$2,$3,1)`, p, id, line)
		}
		return id, pn
	}
	price := func(part, supplier int, ea float64, active bool) {
		repExec(t, h, `INSERT INTO price (part_id, supplier_id, pack_size, price_ea, is_active) VALUES ($1,$2,1,$3,$4)`,
			part, supplier, ea, active)
	}

	bare, barePN := child("BUY", top, top2)
	ops, opsPN := child("OPS", top)
	wrongPrice, wrongPricePN := child("BUY", top) // priced only by a supplier that isn't preferred
	supPrefer(t, h, wrongPrice, co)
	price(wrongPrice, other, 5, true)
	price(wrongPrice, co, 5, false)

	priced, pricedPN := child("BUY", top)
	supPrefer(t, h, priced, co)
	price(priced, co, 5, true)
	costed, costedPN := child("BUY", top)
	repExec(t, h, `UPDATE part SET current_cost=2 WHERE id=$1`, costed)
	_, asmPN := child("ASM", top) // neither Purchased nor labor
	built, builtPN := child("MFG", top)
	child("BUY", built) // gives the MFG part its own BOM
	gone, gonePN := child("BUY", top)
	repExec(t, h, `UPDATE part SET is_active=FALSE WHERE id=$1`, gone)
	_, deadOnlyPN := child("BUY", dead)
	_, loosePN := supPart(t, h, "BUY") // on no BOM

	rows := supCheck(t, h, "no-cost", "Part Number", "Description", "Category", "On BOMs")
	supWant(t, rows, barePN, fmt.Sprintf("/part/%d/pricing", bare), []string{barePN, "sup desc", "BUY", "2"})
	supWant(t, rows, opsPN, fmt.Sprintf("/part/%d", ops), []string{opsPN, "sup desc", "OPS", "1"})
	supWant(t, rows, wrongPricePN, fmt.Sprintf("/part/%d/pricing", wrongPrice), []string{wrongPricePN, "sup desc", "BUY", "1"})
	for _, pn := range []string{pricedPN, costedPN, asmPN, builtPN, gonePN, deadOnlyPN, loosePN} {
		supWant(t, rows, pn, "", nil)
	}
}

func TestIntegration_Check_DefaultContact(t *testing.T) {
	h := liveHandler(t)
	withContact := func(contactCompany func(co int) any, contactActive bool) (int, string, string) {
		co, name := repCompany(t, h)
		cname := smokeUniq("SUP-CN")
		cn := repInsert(t, h, `INSERT INTO contact (display_name, company_id, is_active) VALUES ($1,$2,$3) RETURNING id`,
			[]any{cname, contactCompany(co), contactActive},
			`UPDATE company SET default_contact=NULL WHERE default_contact=$1`,
			`DELETE FROM contact WHERE id=$1`)
		repExec(t, h, `UPDATE company SET default_contact=$2 WHERE id=$1`, co, cn)
		return co, name, cname
	}
	elsewhere, _ := repCompany(t, h)
	own := func(co int) any { return co }
	another := func(int) any { return elsewhere }
	none := func(int) any { return nil }

	_, goodName, _ := withContact(own, true)
	c1, n1, cn1 := withContact(own, false)
	c2, n2, cn2 := withContact(another, true)
	c3, n3, cn3 := withContact(none, true)
	c4, n4, cn4 := withContact(another, false)
	gone, goneName, _ := withContact(own, false)
	repExec(t, h, `UPDATE company SET is_active=FALSE WHERE id=$1`, gone)
	_, noContactName := repCompany(t, h)

	rows := supCheck(t, h, "default-contact", "Company", "Contact", "Problem")
	url := func(id int) string { return "/supplier/" + strconv.Itoa(id) }
	supWant(t, rows, n1, url(c1), []string{n1, cn1, "Contact is inactive"})
	supWant(t, rows, n2, url(c2), []string{n2, cn2, "Contact belongs to another company"})
	supWant(t, rows, n3, url(c3), []string{n3, cn3, "Contact belongs to no company"})
	supWant(t, rows, n4, url(c4), []string{n4, cn4, "Contact is inactive; Contact belongs to another company"})
	for _, n := range []string{goodName, goneName, noContactName} {
		supWant(t, rows, n, "", nil)
	}
}

// A vendor part number that differs from an existing link only in capitals, spaces or dashes adds
// nothing and leaves the link's spelling alone.
func TestIntegration_LinkSupplierPN_IgnoresCapitalsSpacesDashes(t *testing.T) {
	h := liveHandler(t)
	co, _ := repCompany(t, h)
	co2, _ := repCompany(t, h)
	links := func(part, supplier int) string {
		return rfqStr(t, h, `SELECT COALESCE(string_agg(COALESCE(supplier_pn,'NULL'), ',' ORDER BY id),'')
			FROM supplier_part WHERE part_id=$1 AND supplier_id=$2`, part, supplier)
	}
	for _, c := range []struct {
		name string
		have []any
		add  string
		want string
	}{
		{"match", []any{"AB-12 c"}, "ab12C", "AB-12 c"},
		// A match means the link without a part number isn't filled in either.
		{"match with blank link", []any{"", "AB-1"}, "ab1", ",AB-1"},
		{"blank link filled", []any{""}, "ab1", "ab1"},
		{"different", []any{"AB-1"}, "AB-2", "AB-1,AB-2"},
		{"dashes only", []any{"-"}, "--", "-,--"},
		{"dashes only, same", []any{"-"}, "-", "-"},
		{"number after dashes only", []any{"--"}, "AB", "--,AB"},
	} {
		t.Run(c.name, func(t *testing.T) {
			part, _ := supPart(t, h, "BUY")
			for _, pn := range c.have {
				supLink(t, h, part, co, pn)
			}
			if err := h.parts().LinkSupplierPN(context.Background(), part, co, c.add); err != nil {
				t.Fatal(err)
			}
			if got := links(part, co); got != c.want {
				t.Errorf("links = %q, want %q", got, c.want)
			}
		})
	}
	// Another supplier's link with the same number doesn't count.
	part, _ := supPart(t, h, "BUY")
	supLink(t, h, part, co2, "AB-1")
	if err := h.parts().LinkSupplierPN(context.Background(), part, co, "ab1"); err != nil {
		t.Fatal(err)
	}
	if got := links(part, co); got != "ab1" {
		t.Errorf("links = %q, want %q", got, "ab1")
	}
}

// A PO line's vendor part number isn't suggested as a new link when the supplier already has it,
// ignoring capitals, spaces and dashes.
func TestIntegration_SuggestedLinks_IgnoreCapitalsSpacesDashes(t *testing.T) {
	h := liveHandler(t)
	co, _ := repCompany(t, h)
	po, num := repPO(t, h, co, strp("open"), boolp(true), nil)
	line := 0
	add := func(linkPN, linePN string) string {
		part, pn := supPart(t, h, "BUY")
		t.Cleanup(func() { smokeExec(context.Background(), h, `DELETE FROM po_line WHERE part_id=$1`, part) })
		supLink(t, h, part, co, linkPN)
		line++
		repExec(t, h, `INSERT INTO po_line (po_id, part_id, line_number, part_number_snapshot, vendor_part_number, description, qty, unit_cost)
			VALUES ($1,$2,$3,$4,$5,'x',1,1)`, po, part, line, pn, linePN)
		return pn
	}
	spelled := add("AB-12 c", "ab12C")
	different := add("AB-1", "AB-2")
	dashes := add("-", "--")
	sameDashes := add("-", "-")

	got, err := h.purchasing().ListSuggestedLinks(context.Background(), num)
	if err != nil {
		t.Fatal(err)
	}
	var pns []string
	for _, l := range got {
		pns = append(pns, l.PartNumber)
	}
	slices.Sort(pns)
	want := []string{different, dashes}
	slices.Sort(want)
	if !slices.Equal(pns, want) {
		t.Errorf("suggested = %q, want %q (not %q or %q)", pns, want, spelled, sameDashes)
	}
}

// The sourcing page hands the part's links to the second-link warning.
func TestIntegration_SourcingPage_SecondLinkWarningData(t *testing.T) {
	h := liveHandler(t)
	co, _ := repCompany(t, h)
	part, _ := supPart(t, h, "BUY")
	first := supLink(t, h, part, co, `A"</script>`)
	second := supLink(t, h, part, co, nil)

	rec := httptest.NewRecorder()
	h.PartSourcing(rec, withID(httptest.NewRequest(http.MethodGet, fmt.Sprintf("/part/%d/suppliers", part), nil), part))
	assertStatusOK(t, rec)
	requireContains(t, "add form", rec.Body.String(),
		`<script type="application/json" id="page-data">{"supplierLinks": [`,
		fmt.Sprintf(`{"id":%d,"supplierId":%d,"supplierPn":"A\"\u003c/script\u003e"}`, first, co),
		fmt.Sprintf(`{"id":%d,"supplierId":%d,"supplierPn":""}`, second, co),
		`data-supplier-link-warning="add_supplier_link_warning"`,
		`<div class="alert alert-warning py-2" role="status" id="add_supplier_link_warning" hidden></div>`,
		`src="/static/parts/supplier_link_warning.js?v=`)

	rec = httptest.NewRecorder()
	h.SupplierPartEdit(rec, withPath(httptest.NewRequest(http.MethodGet, fmt.Sprintf("/part/%d/suppliers/%d/edit", part, first), nil),
		"id", strconv.Itoa(part), "spID", strconv.Itoa(first)))
	assertStatusOK(t, rec)
	requireContains(t, "edit form", rec.Body.String(),
		fmt.Sprintf(`data-supplier-link-warning="edit_supplier_link_warning" data-link-id="%d"`, first),
		`<div class="alert alert-warning py-2" role="status" id="edit_supplier_link_warning" hidden></div>`)
}
