//go:build integration

package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// bomPart is an assembly whose BOM lines, and lines that use it, are removed after the test.
func bomPart(t *testing.T, h *Handler) (int, string) {
	t.Helper()
	id, pn := repPart(t, h, "ASM")
	t.Cleanup(func() {
		smokeExec(context.Background(), h, `DELETE FROM bom WHERE parent_part_id=$1 OR component_part_id=$1`, id)
	})
	return id, pn
}

func bomLine(t *testing.T, h *Handler, parent, component, line int, qty string) int {
	t.Helper()
	return repInsert(t, h, `INSERT INTO bom (parent_part_id, component_part_id, line_number, qty) VALUES ($1,$2,$3,$4::numeric) RETURNING id`,
		[]any{parent, component, line, qty})
}

func inactivate(t *testing.T, h *Handler, partID int) {
	t.Helper()
	repExec(t, h, `UPDATE part SET is_active=FALSE WHERE id=$1`, partID)
}

// checkRowsFor is the CSV rows of a Data Quality check whose first cell is one of pns, cells joined by "|".
func checkRowsFor(t *testing.T, h *Handler, key string, pns ...string) []string {
	t.Helper()
	rec := getAs(t, h, "/reports/data-quality/"+key+"/export", &User{ID: 7, Username: "tester"})
	assertStatusOK(t, rec)
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	var out []string
	for _, r := range records[1:] {
		if slices.Contains(pns, r[0]) {
			out = append(out, strings.Join(r, "|"))
		}
	}
	return out
}

func wantBOMLink(t *testing.T, h *Handler, key string, id int, pn string) {
	t.Helper()
	rec := getAs(t, h, "/reports/data-quality/"+key, &User{ID: 7, Username: "tester"})
	assertStatusOK(t, rec)
	requireContains(t, key, rec.Body.String(), fmt.Sprintf(`<a href="/part/%d/bom">%s</a>`, id, pn))
}

func TestIntegration_BOMCheck_Loops(t *testing.T) {
	h := liveHandler(t)
	var ids []int
	var pns []string
	for range 10 {
		id, pn := bomPart(t, h)
		ids, pns = append(ids, id), append(pns, pn)
	}
	bomLine(t, h, ids[0], ids[1], 1, "1") // 0 → 1 → 0
	bomLine(t, h, ids[1], ids[0], 1, "1")
	bomLine(t, h, ids[2], ids[2], 1, "1") // on its own BOM
	bomLine(t, h, ids[3], ids[4], 1, "1") // a shared sub-assembly isn't a loop
	bomLine(t, h, ids[3], ids[5], 2, "1")
	bomLine(t, h, ids[4], ids[6], 1, "1")
	bomLine(t, h, ids[5], ids[6], 1, "1")
	bomLine(t, h, ids[7], ids[8], 1, "1") // through an inactive assembly: costing the active one still fails
	bomLine(t, h, ids[8], ids[7], 1, "1")
	inactivate(t, h, ids[7])
	bomLine(t, h, ids[9], ids[9], 1, "1") // only inactive parts
	inactivate(t, h, ids[9])

	first, second, firstID := pns[0], pns[1], ids[0]
	if second < first {
		first, second, firstID = second, first, ids[1]
	}
	mixed := min(pns[7], pns[8])
	want := []string{
		first + "|" + first + " → " + second + " → " + first,
		pns[2] + "|" + pns[2] + " → " + pns[2],
		mixed + "|" + mixed + " → " + max(pns[7], pns[8]) + " → " + mixed,
	}
	slices.Sort(want)
	if got := checkRowsFor(t, h, "bom-loops", pns...); !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
	wantBOMLink(t, h, "bom-loops", firstID, first)
}

func TestIntegration_BOMCheck_NoQuantity(t *testing.T) {
	h := liveHandler(t)
	asm, asmPN := bomPart(t, h)
	gone, gonePN := bomPart(t, h)
	c, cPN := bomPart(t, h)
	bomLine(t, h, asm, c, 2, "-1")
	bomLine(t, h, asm, c, 1, "0")
	bomLine(t, h, asm, c, 3, "0.00001")
	bomLine(t, h, gone, c, 1, "0")
	inactivate(t, h, gone)

	want := []string{asmPN + "|1|" + cPN + "|0", asmPN + "|2|" + cPN + "|-1"}
	if got := checkRowsFor(t, h, "bom-no-quantity", asmPN, gonePN); !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
	wantBOMLink(t, h, "bom-no-quantity", asm, asmPN)
}

func TestIntegration_BOMCheck_InactiveParts(t *testing.T) {
	h := liveHandler(t)
	asm, asmPN := bomPart(t, h)
	gone, gonePN := bomPart(t, h)
	dead, deadPN := bomPart(t, h)
	live, _ := bomPart(t, h)
	bomLine(t, h, asm, live, 1, "1")
	bomLine(t, h, asm, dead, 2, "1")
	bomLine(t, h, gone, dead, 1, "1")
	inactivate(t, h, gone)
	inactivate(t, h, dead)

	want := []string{asmPN + "|2|" + deadPN}
	if got := checkRowsFor(t, h, "bom-inactive-parts", asmPN, gonePN); !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
	wantBOMLink(t, h, "bom-inactive-parts", asm, asmPN)
}

func TestIntegration_BOMCheck_RepeatedParts(t *testing.T) {
	h := liveHandler(t)
	asm, asmPN := bomPart(t, h)
	other, otherPN := bomPart(t, h)
	gone, gonePN := bomPart(t, h)
	x, xPN := bomPart(t, h)
	y, _ := bomPart(t, h)
	bomLine(t, h, asm, x, 3, "1")
	bomLine(t, h, asm, x, 1, "2")
	bomLine(t, h, asm, y, 2, "1")
	bomLine(t, h, other, y, 1, "1") // the same part on two assemblies is fine
	bomLine(t, h, gone, x, 1, "1")
	bomLine(t, h, gone, x, 2, "1")
	inactivate(t, h, gone)

	want := []string{asmPN + "|" + xPN + "|1, 3"}
	if got := checkRowsFor(t, h, "bom-repeated-parts", asmPN, otherPN, gonePN); !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
	wantBOMLink(t, h, "bom-repeated-parts", asm, asmPN)
}

// setBOMRow fills one row of the BOM editor form.
func setBOMRow(vals url.Values, name string, line int, qty string, partID int, pn string) {
	vals.Set(name+"[PLItem]", strconv.Itoa(line))
	vals.Set(name+"[PLQty]", qty)
	vals.Set(name+"[PLPNID]", strconv.Itoa(partID))
	vals.Set(name+"[PLPartNumber]", pn)
}

func saveBOMForm(h *Handler, parent int, vals url.Values) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.PartBOMSave(rec, withID(postForm("/part/x/bom", vals), parent))
	return rec
}

// A changed or added line needs a quantity above zero; a line left as it was saved doesn't (#704).
func TestIntegration_BOMSave_Quantity(t *testing.T) {
	h := liveHandler(t)
	p, _ := bomPart(t, h)
	z, zPN := bomPart(t, h) // on a saved line with quantity 0
	q, qPN := bomPart(t, h)
	n, nPN := bomPart(t, h)
	zLine := bomLine(t, h, p, z, 1, "0")
	qLine := bomLine(t, h, p, q, 2, "1")
	zName, qName := fmt.Sprintf("pl[%d]", zLine), fmt.Sprintf("pl[%d]", qLine)
	untouched := func() url.Values {
		vals := url.Values{}
		setBOMRow(vals, zName, 1, "0", z, zPN)
		setBOMRow(vals, qName, 2, "1", q, qPN)
		return vals
	}
	before := bomLines(t, h, p)

	type change = func(url.Values)
	add := func(qty string) change {
		return func(v url.Values) { setBOMRow(v, "new_pl[2]", 3, qty, n, nPN) }
	}
	row := func(name string, line int, qty string, id int, pn string) change {
		return func(v url.Values) { setBOMRow(v, name, line, qty, id, pn) }
	}
	for _, c := range []struct {
		name string
		edit change
		pn   string
	}{
		{"added blank", add(""), nPN},
		{"added zero", add("0"), nPN},
		{"added negative", add("-1"), nPN},
		{"added not a number", add("abc"), nPN},
		{"added too small to store", add("0.000001"), nPN},
		{"changed to zero", row(qName, 2, "0", q, qPN), qPN},
		{"changed to blank", row(qName, 2, "", q, qPN), qPN},
		{"zero line blanked", row(zName, 1, "", z, zPN), zPN},
		{"zero line renumbered", row(zName, 9, "0", z, zPN), zPN},
		{"zero line, other part", row(zName, 1, "0", n, nPN), nPN},
	} {
		t.Run(c.name, func(t *testing.T) {
			vals := untouched()
			c.edit(vals)
			body := saveBOMForm(h, p, vals).Body.String()
			requireContains(t, c.name, body,
				"Enter a quantity above zero for: "+c.pn+". The BOM was not saved.", `value="`+c.pn+`"`)
			if got := bomLines(t, h, p); !reflect.DeepEqual(got, before) {
				t.Errorf("BOM changed by a refused save: got %v, want %v", got, before)
			}
		})
	}

	// The zero line written either way is untouched, so the rest saves.
	for i, zero := range []string{"0", "0.00000"} {
		vals := untouched()
		vals.Set(zName+"[PLQty]", zero)
		vals.Set(qName+"[PLQty]", strconv.Itoa(5+i))
		assert302(t, "untouched zero line written "+zero, saveBOMForm(h, p, vals))
		want := []string{fmt.Sprintf("%d:1:0", z), fmt.Sprintf("%d:2:%d", q, 5+i)}
		if got := bomLines(t, h, p); !reflect.DeepEqual(got, want) {
			t.Errorf("after save: got %v, want %v", got, want)
		}
	}
}

// A save that would put the part below itself is refused, showing the path (#704).
func TestIntegration_BOMSave_Loop(t *testing.T) {
	h := liveHandler(t)
	p, pPN := bomPart(t, h)
	s, sPN := bomPart(t, h)
	leaf, leafPN := bomPart(t, h)
	x, xPN := bomPart(t, h)
	y, _ := bomPart(t, h)
	bomLine(t, h, p, s, 1, "1")
	sLine := bomLine(t, h, s, leaf, 1, "1")
	bomLine(t, h, x, y, 1, "1") // an older loop that has nothing to do with p
	bomLine(t, h, y, x, 1, "1")

	refused := func(name string, parent int, vals url.Values, pn, path string) {
		t.Helper()
		before := bomLines(t, h, parent)
		requireContains(t, name, saveBOMForm(h, parent, vals).Body.String(),
			"This would put "+pn+" inside its own BOM: "+path+". The BOM was not saved.")
		if got := bomLines(t, h, parent); !reflect.DeepEqual(got, before) {
			t.Errorf("%s: BOM changed by a refused save: got %v, want %v", name, got, before)
		}
	}

	vals := url.Values{}
	setBOMRow(vals, "new_pl[0]", 1, "3", p, pPN)
	refused("added line", leaf, vals, leafPN, leafPN+" → "+pPN+" → "+sPN+" → "+leafPN)
	requireContains(t, "typed row kept", saveBOMForm(h, leaf, vals).Body.String(),
		`name="new_pl[0][PLPartNumber]" value="`+pPN+`"`, `name="new_pl[0][PLQty]" value="3"`)
	refused("own BOM", leaf, url.Values{"new_pl[0][PLItem]": {"1"}, "new_pl[0][PLQty]": {"1"}, "new_pl[0][PLPartNumber]": {leafPN}},
		leafPN, leafPN+" → "+leafPN)

	vals = url.Values{}
	setBOMRow(vals, fmt.Sprintf("pl[%d]", sLine), 1, "1", p, pPN)
	refused("changed component", s, vals, sPN, sPN+" → "+pPN+" → "+sPN)

	vals = url.Values{}
	setBOMRow(vals, "new_pl[0]", 2, "1", x, xPN)
	assert302(t, "older loop further down", saveBOMForm(h, leaf, vals))

	// With p already in a loop, a save that adds no line and changes no part isn't checked.
	bomLine(t, h, s, p, 5, "1")
	vals = url.Values{}
	setBOMRow(vals, fmt.Sprintf("pl[%d]", sLine), 7, "9", leaf, leafPN)
	assert302(t, "quantity change in a loop", saveBOMForm(h, s, vals))
}

// A pasted row without a quantity above zero is an error in the preview.
func TestIntegration_BOMPastePreview_Quantity(t *testing.T) {
	h := liveHandler(t)
	p, _ := bomPart(t, h)
	var pns []string
	for range 6 {
		_, pn := bomPart(t, h)
		pns = append(pns, pn)
	}
	paste := pns[0] + "\t2\n" + pns[1] + "\t0\n" + pns[2] + "\t-3\n" + pns[3] + "\t\n" + pns[4] + "\tabc\n" + pns[5] + "\t0.000001"
	rec := httptest.NewRecorder()
	h.PartBOMPastePreview(rec, withID(postForm("/part/x/bom/preview", url.Values{"paste_text": {paste}}), p))
	assertStatus(t, "preview", rec, http.StatusOK)
	body := rec.Body.String()
	var statuses []string
	for _, m := range pastePreviewRow.FindAllStringSubmatch(body, -1) {
		statuses = append(statuses, m[1])
	}
	if want := []string{"new", "error", "error", "error", "error", "error"}; !reflect.DeepEqual(statuses, want) {
		t.Errorf("statuses = %q, want %q", statuses, want)
	}
	if got := strings.Count(body, "Quantity must be above zero: <code>"); got != 5 {
		t.Errorf("%d rows labelled with the quantity problem, want 5", got)
	}
	requireContains(t, "preview", body, `id="bom-paste-confirm-btn" disabled`, "a quantity above zero")
}
