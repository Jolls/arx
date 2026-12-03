//go:build integration

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func poLineRows(t *testing.T, h *Handler, supplierID int) (string, bool) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.SupplierPOLineRows(rec, withID(getReq("/api/supplier/x/po-lines/rows"), supplierID))
	if rec.Code != http.StatusOK {
		t.Errorf("rows status = %d, want 200", rec.Code)
		return "", false
	}
	return strings.TrimSpace(rec.Body.String()), true
}

// #496: one row per PO line of the vendor, newest PO first (undated first), then line number.
func TestIntegration_SupplierPOLineRows(t *testing.T) {
	h, done := liveHandler(t)
	defer done()
	ctx := context.Background()
	base := smokeUniq("PL") // purchase_order.number is VARCHAR(32)

	var companies, poIDs []int
	var partID int
	scan := func(dst *int, q string, args ...any) {
		t.Helper()
		if err := h.queryRowContext(ctx, q, args...).Scan(dst); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	defer func() {
		for _, id := range poIDs {
			smokeExec(ctx, h, `DELETE FROM po_line WHERE po_id=$1`, id)
			smokeExec(ctx, h, `DELETE FROM purchase_order WHERE id=$1`, id)
		}
		smokeExec(ctx, h, `DELETE FROM part WHERE id=$1`, partID)
		for _, id := range companies {
			smokeExec(ctx, h, `DELETE FROM company WHERE id=$1`, id)
		}
	}()

	var v, w int
	for _, c := range []struct {
		dst  *int
		name string
	}{{&v, base + "-V"}, {&w, base + "-W"}} {
		scan(c.dst, `INSERT INTO company (name, is_supplier) VALUES ($1, TRUE) RETURNING id`, c.name)
		companies = append(companies, *c.dst)
	}
	scan(&partID, `INSERT INTO part (part_number, description, revision, category) VALUES ($1,'d','A','BUY') RETURNING id`, base+"-P")

	po := func(key string, company int, ordered, closed, status string, rfq any) int {
		var id int
		scan(&id, `INSERT INTO purchase_order (number, supplier_id, date_ordered, date_closed, status, rfq_group_id)
			VALUES ($1,$2,NULLIF($3,'')::date,NULLIF($4,'')::date,$5,$6) RETURNING id`,
			base+"-"+key, company, ordered, closed, status, rfq)
		poIDs = append(poIDs, id)
		return id
	}
	line := func(poID, n int, part, pn, vpn, desc any) {
		t.Helper()
		if _, err := h.execContext(ctx, `INSERT INTO po_line (po_id, line_number, part_id, part_number_snapshot, vendor_part_number, description, qty, unit_cost)
			VALUES ($1,$2,$3,$4,$5,$6,5,1.25)`, poID, n, part, pn, vpn, desc); err != nil {
			t.Fatalf("fixture line: %v", err)
		}
	}
	a := po("A", v, "2026-01-10", "2026-01-20", "closed", nil)
	line(a, 2, partID, "SNAP", "VPN", "second")
	line(a, 1, partID, "SNAP", "VPN", "first")
	line(po("B", v, "2026-02-01", "", "cancelled", nil), 1, nil, "typed", "VPN", "non-catalog")
	line(po("C", v, "", "", "draft", nil), 1, partID, "SNAP", nil, nil)
	line(po("R", v, "2025-12-01", "", "rfq", 999999), 1, partID, "SNAP", "VPN", "quote")
	po("E", v, "2026-03-01", "", "open", nil)
	line(po("X", w, "2026-04-01", "", "open", nil), 1, partID, "SNAP", "VPN", "other vendor")

	body, ok := poLineRows(t, h, v)
	if !ok {
		return
	}
	var got []map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	row := func(key, status, ordered, closed string, n int, part any, pn, vpn, desc string) map[string]any {
		return map[string]any{"po": base + "-" + key, "status": status, "ordered": ordered, "closed": closed,
			"line": float64(n), "partId": part, "pn": pn, "vendorPn": vpn, "desc": desc, "qty": 5.0, "cost": 1.25}
	}
	pid := float64(partID)
	want := []map[string]any{
		row("C", "draft", "", "", 1, pid, "SNAP", "", ""),
		row("B", "cancelled", "2026-02-01", "", 1, nil, "typed", "VPN", "non-catalog"),
		row("A", "closed", "2026-01-10", "2026-01-20", 1, pid, "SNAP", "VPN", "first"),
		row("A", "closed", "2026-01-10", "2026-01-20", 2, pid, "SNAP", "VPN", "second"),
		row("R", "rfq", "2025-12-01", "", 1, pid, "SNAP", "VPN", "quote"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows\n got: %v\nwant: %v", got, want)
	}
}

func TestIntegration_SupplierPOLineRows_Empty(t *testing.T) {
	h, done := liveHandler(t)
	defer done()
	if body, ok := poLineRows(t, h, 999999999); ok && body != "[]" {
		t.Errorf("body = %q, want []", body)
	}
}

func TestIntegration_SupplierPartsOrderedPage(t *testing.T) {
	h, done := liveHandler(t)
	defer done()
	rec := httptest.NewRecorder()
	h.SupplierPartsOrdered(rec, withID(getReq("/supplier/1001/parts-ordered"), 1001))
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
		return
	}
	for _, w := range []string{"Acme Fasteners", `class="detail-tab active">Parts Ordered`,
		`data-rows-url="/api/supplier/1001/po-lines/rows"`, "data-empty-message="} {
		if !strings.Contains(rec.Body.String(), w) {
			t.Errorf("page missing %q", w)
		}
	}
}
