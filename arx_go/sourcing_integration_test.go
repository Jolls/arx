//go:build integration

package main

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"arx/internal/docfiles"
	"arx/internal/parts"
)

// seedSupplierPart creates a supplier_part row via SupplierPartCreate and
// returns its id plus a cleanup that hard-deletes it. SupplierPartCreate
// redirects to the parent list URL (no child id in Location), so the new id
// is captured via MAX(id) for the part, same as seedMfgPart.
func seedSupplierPart(t *testing.T, h *Handler, ctx context.Context, partID, supplierID int) (int, func()) {
	t.Helper()
	// Creating the link sets the part's preferred supplier if it had none; cleanup restores it.
	var prevDefault *int
	if err := h.queryRowContext(ctx, `SELECT default_supplier_id FROM part WHERE id=$1`, partID).Scan(&prevDefault); err != nil {
		t.Fatalf("seedSupplierPart: read default supplier: %v", err)
	}
	rec := httptest.NewRecorder()
	h.SupplierPartCreate(rec, withID(postForm(fmt.Sprintf("/part/%d/suppliers", partID), url.Values{
		"supplier_id":   {strconv.Itoa(supplierID)},
		"supplier_pn":   {smokeUniq("SMOKE-SPN")},
		"supplier_desc": {"smoke supplier part"},
		"lead_time":     {"5"},
	}), partID))
	if rec.Code >= 400 {
		t.Fatalf("seedSupplierPart: SupplierPartCreate status %d, body: %s", rec.Code, rec.Body.String())
	}
	var spID int
	if err := h.queryRowContext(ctx,
		`SELECT MAX(id) FROM supplier_part WHERE part_id=$1`, partID,
	).Scan(&spID); err != nil {
		t.Fatalf("seedSupplierPart: capture new id: %v", err)
	}
	return spID, func() {
		smokeExec(ctx, h, "UPDATE part SET default_supplier_id=$1 WHERE id=$2", prevDefault, partID)
		smokeExec(ctx, h, "DELETE FROM supplier_part WHERE id=$1", spID)
	}
}

// TestIntegration_PartSourcing verifies PartSourcing's assembled page against
// pinned seed supplier_part 4002 (#817).
func TestIntegration_PartSourcing(t *testing.T) {
	h := liveHandler(t)

	rec := httptest.NewRecorder()
	h.PartSourcing(rec, withID(httptest.NewRequest(http.MethodGet, "/part/3002/suppliers", nil), 3002))
	assertStatus(t, "PartSourcing", rec, http.StatusOK)
	body := rec.Body.String()
	for _, want := range []string{"PMC-M3X8", "Precision Machining Co", "2-3 weeks"} {
		if !strings.Contains(body, want) {
			t.Errorf("PartSourcing(3002): body missing %q", want)
		}
	}
}

// TestIntegration_FetchActivePricesBySupplier verifies the active-price
// filter and pack_size ordering directly against pinned seed price rows for
// part 3002 / supplier 1002 (#817).
func TestIntegration_FetchActivePricesBySupplier(t *testing.T) {
	h := liveHandler(t)

	req := httptest.NewRequest(http.MethodGet, "/part/3002/suppliers", nil)
	prices := h.fetchActivePricesBySupplier(req, 3002)

	rows, ok := prices[1002]
	if !ok {
		t.Fatalf("prices[1002] not present, want 3 active price rows (got keys %v)", prices)
	}
	if len(rows) != 3 {
		t.Fatalf("len(prices[1002]) = %d, want 3 (inactive row 4202 must be excluded)", len(rows))
	}
	wantPackSize := []float64{1, 100, 1000}
	wantPriceEA := []float64{0.10, 0.05, 0.03}
	for i, row := range rows {
		if row.PackSize == nil || row.PriceEA == nil {
			t.Fatalf("prices[1002][%d] has nil PackSize/PriceEA: %+v", i, row)
		}
		assertFloatEqual(t, fmt.Sprintf("prices[1002][%d].PackSize", i), row.PackSize.InexactFloat64(), wantPackSize[i])
		assertFloatEqual(t, fmt.Sprintf("prices[1002][%d].PriceEA", i), row.PriceEA.InexactFloat64(), wantPriceEA[i])
	}
}

// TestIntegration_SupplierPartEdit verifies the edit form renders the seeded
// supplier_part row (#817).
func TestIntegration_SupplierPartEdit(t *testing.T) {
	h := liveHandler(t)

	rec := httptest.NewRecorder()
	h.SupplierPartEdit(rec, withPath(httptest.NewRequest(http.MethodGet, "/part/x/suppliers/x/edit", nil), "id", "3002", "spID", "4002"))
	assertStatus(t, "SupplierPartEdit", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "PMC-M3X8") {
		t.Errorf("SupplierPartEdit(3002,4002): body missing %q", "PMC-M3X8")
	}
}

// TestIntegration_SupplierPartEdit_NotFound verifies the not-found guard (#817).
func TestIntegration_SupplierPartEdit_NotFound(t *testing.T) {
	h := liveHandler(t)

	rec := httptest.NewRecorder()
	h.SupplierPartEdit(rec, withPath(httptest.NewRequest(http.MethodGet, "/part/x/suppliers/x/edit", nil), "id", "3002", "spID", "999999999"))
	if !strings.Contains(rec.Body.String(), "Supplier link not found") {
		t.Errorf("SupplierPartEdit not found: body missing %q", "Supplier link not found")
	}
}

// TestIntegration_SupplierPartEdit_WrongPartScope verifies the AND part_id=$2
// scoping guard rejects a valid spID under the wrong part (#817).
func TestIntegration_SupplierPartEdit_WrongPartScope(t *testing.T) {
	h := liveHandler(t)

	rec := httptest.NewRecorder()
	h.SupplierPartEdit(rec, withPath(httptest.NewRequest(http.MethodGet, "/part/x/suppliers/x/edit", nil), "id", "3001", "spID", "4002"))
	if !strings.Contains(rec.Body.String(), "Supplier link not found") {
		t.Errorf("SupplierPartEdit wrong part scope: body missing %q", "Supplier link not found")
	}
}

// TestIntegration_SupplierPartUpdate verifies SupplierPartUpdate persists
// every changed field (#817).
func TestIntegration_SupplierPartUpdate(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	partID, pc := seedPart(t, h, ctx, "BUY")
	defer pc()
	supplierID, sc := seedSupplier(t, h, ctx)
	defer sc()
	spID, spc := seedSupplierPart(t, h, ctx, partID, supplierID)
	defer spc()

	newSPN := smokeUniq("SMOKE-SPN-UPDATED")
	rec := httptest.NewRecorder()
	h.SupplierPartUpdate(rec, withPath(postForm(fmt.Sprintf("/part/%d/suppliers/%d", partID, spID), url.Values{
		"supplier_id":   {strconv.Itoa(supplierID)},
		"supplier_pn":   {newSPN},
		"lead_time":     {"10"},
		"min_increment": {"25"},
	}), "id", strconv.Itoa(partID), "spID", strconv.Itoa(spID)))
	assert302(t, "SupplierPartUpdate", rec)

	var supplierPN, leadTime string
	var minIncrement float64
	if err := h.queryRowContext(ctx,
		`SELECT supplier_pn, lead_time, min_increment FROM supplier_part WHERE id=$1`, spID,
	).Scan(&supplierPN, &leadTime, &minIncrement); err != nil {
		t.Fatalf("select updated supplier_part: %v", err)
	}
	if supplierPN != newSPN || leadTime != "10" {
		t.Errorf("supplier_part %d = supplier_pn=%q lead_time=%q, want supplier_pn=%q lead_time=10", spID, supplierPN, leadTime, newSPN)
	}
	assertFloatEqual(t, "min_increment", minIncrement, 25)
}

// TestIntegration_SupplierPartUpdate_MissingSupplier verifies the
// required-supplier guard re-renders without writing (#817).
func TestIntegration_SupplierPartUpdate_MissingSupplier(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	partID, pc := seedPart(t, h, ctx, "BUY")
	defer pc()
	supplierID, sc := seedSupplier(t, h, ctx)
	defer sc()
	spID, spc := seedSupplierPart(t, h, ctx, partID, supplierID)
	defer spc()

	var before string
	if err := h.queryRowContext(ctx,
		`SELECT supplier_pn FROM supplier_part WHERE id=$1`, spID,
	).Scan(&before); err != nil {
		t.Fatalf("select seeded supplier_part: %v", err)
	}

	rec := httptest.NewRecorder()
	h.SupplierPartUpdate(rec, withPath(postForm(fmt.Sprintf("/part/%d/suppliers/%d", partID, spID), url.Values{
		"supplier_id": {""},
		"supplier_pn": {smokeUniq("SMOKE-SPN-SHOULDNOTAPPLY")},
	}), "id", strconv.Itoa(partID), "spID", strconv.Itoa(spID)))
	assertStatus(t, "SupplierPartUpdate missing supplier", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "Supplier is required") {
		t.Errorf("SupplierPartUpdate missing supplier: body missing %q", "Supplier is required")
	}

	var after string
	if err := h.queryRowContext(ctx,
		`SELECT supplier_pn FROM supplier_part WHERE id=$1`, spID,
	).Scan(&after); err != nil {
		t.Fatalf("select supplier_part after rejected update: %v", err)
	}
	if after != before {
		t.Errorf("supplier_pn changed on rejected update: %q -> %q, want unchanged", before, after)
	}
}

// TestIntegration_SupplierPartDelete verifies the hard DELETE only removes the
// targeted row, leaving a sibling supplier_part on the same part intact (#817).
func TestIntegration_SupplierPartDelete(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	partID, pc := seedPart(t, h, ctx, "BUY")
	defer pc()
	supplierID1, sc1 := seedSupplier(t, h, ctx)
	defer sc1()
	supplierID2, sc2 := seedSupplier(t, h, ctx)
	defer sc2()
	spID1, spc1 := seedSupplierPart(t, h, ctx, partID, supplierID1)
	defer spc1()
	spID2, spc2 := seedSupplierPart(t, h, ctx, partID, supplierID2)
	defer spc2()

	rec := httptest.NewRecorder()
	h.SupplierPartDelete(rec, withPath(postForm(fmt.Sprintf("/part/%d/suppliers/%d/delete", partID, spID1), nil), "id", strconv.Itoa(partID), "spID", strconv.Itoa(spID1)))
	assert302(t, "SupplierPartDelete", rec)

	var remaining int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM supplier_part WHERE part_id=$1`, partID,
	).Scan(&remaining); err != nil {
		t.Fatalf("count remaining supplier_part rows: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("remaining supplier_part rows for part %d = %d, want 1", partID, remaining)
	}
	var remainingID int
	if err := h.queryRowContext(ctx,
		`SELECT id FROM supplier_part WHERE part_id=$1`, partID,
	).Scan(&remainingID); err != nil {
		t.Fatalf("select remaining supplier_part row: %v", err)
	}
	if remainingID != spID2 {
		t.Errorf("remaining supplier_part id = %d, want sibling id %d (%d should have been deleted)", remainingID, spID2, spID1)
	}
}

// createSupplierPart posts form to SupplierPartCreate for partID.
func createSupplierPart(h *Handler, partID int, form url.Values) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.SupplierPartCreate(rec, withID(postForm(fmt.Sprintf("/part/%d/suppliers", partID), form), partID))
	return rec
}

// deleteSourcingRows removes the rows SupplierPartCreate (DigiKey import
// included, attachments aside) writes for partID. Defer it after the part and
// company cleanups so it runs first (FK order).
func deleteSourcingRows(ctx context.Context, h *Handler, partID int) {
	smokeExec(ctx, h, "UPDATE part SET default_supplier_id=NULL WHERE id=$1", partID)
	smokeExec(ctx, h, "DELETE FROM price WHERE part_id=$1", partID)
	deleteMfgParts(ctx, h, partID)
	smokeExec(ctx, h, "DELETE FROM supplier_part WHERE part_id=$1", partID)
}

// countByPart counts table's rows for partID.
func countByPart(t *testing.T, h *Handler, ctx context.Context, table string, partID int) int {
	t.Helper()
	var n int
	if err := h.queryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE part_id=$1", table), partID).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

type importedPrice struct {
	packSize, priceEA, pricePack float64
	effectiveDate                string
}

// activeImportedPrices returns partID's active prices from supplierID by pack size.
func activeImportedPrices(t *testing.T, h *Handler, ctx context.Context, partID, supplierID int) []importedPrice {
	t.Helper()
	rows, err := h.queryContext(ctx, `
		SELECT pack_size, price_ea, price_pack, effective_date::text FROM price
		WHERE part_id=$1 AND supplier_id=$2 AND is_active ORDER BY pack_size`, partID, supplierID)
	if err != nil {
		t.Fatalf("query prices: %v", err)
	}
	defer rows.Close()
	var out []importedPrice
	for rows.Next() {
		var p importedPrice
		if err := rows.Scan(&p.packSize, &p.priceEA, &p.pricePack, &p.effectiveDate); err != nil {
			t.Fatalf("scan price: %v", err)
		}
		out = append(out, p)
	}
	return out
}

const dkTwoBreaks = `[{"break_quantity":1,"unit_price":0.5,"total_price":0.5},{"break_quantity":10,"unit_price":0.4,"total_price":4}]`

// TestIntegration_SupplierPartCreate_Fields pins how create/update store the
// link's fields: trimmed text, blank optionals as NULL, and the effective
// purchase unit (explicit, else the part's own).
func TestIntegration_SupplierPartCreate_Fields(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	partID, pc := seedPart(t, h, ctx, "BUY")
	defer pc()
	supplierID, sc := seedSupplier(t, h, ctx)
	defer sc()
	defer deleteSourcingRows(ctx, h, partID)

	spn := smokeUniq("SMOKE-SPN")
	assert302(t, "SupplierPartCreate", createSupplierPart(h, partID, url.Values{
		"supplier_id":   {strconv.Itoa(supplierID)},
		"supplier_pn":   {"  " + spn + "  "},
		"supplier_desc": {" desc "},
		"lead_time":     {" 3 wk "},
		"min_increment": {"2.5"},
		"unit_id":       {"2"}, // seed uom 2 = PC
	}))
	getReq := httptest.NewRequest(http.MethodGet, "/", nil)
	links, err := h.fetchSupplierLinks(getReq, partID)
	if err != nil {
		t.Fatalf("fetchSupplierLinks: %v", err)
	}
	if len(links) != 1 {
		t.Fatalf("links = %d, want 1", len(links))
	}
	lk := links[0]
	if lk.SupplierID != supplierID || lk.PartID != partID || lk.SupplierPN != spn ||
		lk.SupplierDesc != "desc" || lk.LeadTime != "3 wk" || lk.SupplierName == "" {
		t.Errorf("created link = %+v", lk)
	}
	if lk.MinIncrement == nil {
		t.Errorf("MinIncrement = nil, want 2.5")
	} else {
		assertFloatEqual(t, "MinIncrement", lk.MinIncrement.InexactFloat64(), 2.5)
	}
	if lk.UnitID == nil || *lk.UnitID != 2 || lk.PurchaseUnitAbbr != "PC" || !lk.PurchaseUnitIsExplicit {
		t.Errorf("unit = %v %q explicit=%v, want 2 PC true", lk.UnitID, lk.PurchaseUnitAbbr, lk.PurchaseUnitIsExplicit)
	}

	rec := httptest.NewRecorder()
	h.SupplierPartUpdate(rec, withPath(postForm(fmt.Sprintf("/part/%d/suppliers/%d", partID, lk.ID), url.Values{
		"supplier_id": {strconv.Itoa(supplierID)},
		"supplier_pn": {spn},
	}), "id", strconv.Itoa(partID), "spID", strconv.Itoa(lk.ID)))
	assert302(t, "SupplierPartUpdate", rec)
	var baseUnit string
	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(u.abbreviation, '') FROM part p LEFT JOIN uom u ON p.uom_id = u.uom_id WHERE p.id=$1`,
		partID).Scan(&baseUnit); err != nil {
		t.Fatalf("select part unit: %v", err)
	}
	if links, err = h.fetchSupplierLinks(getReq, partID); err != nil || len(links) != 1 {
		t.Fatalf("fetchSupplierLinks after update: %d links, %v", len(links), err)
	}
	lk = links[0]
	if lk.MinIncrement != nil || lk.UnitID != nil || lk.SupplierDesc != "" || lk.LeadTime != "" ||
		lk.PurchaseUnitIsExplicit || lk.PurchaseUnitAbbr != baseUnit {
		t.Errorf("cleared link = %+v, want NULL optionals and unit %q inherited", lk, baseUnit)
	}
}

// TestIntegration_SupplierPartCreate_DigiKeyPrices pins the imported price
// rows (active, dated today) and the default-supplier side effect.
func TestIntegration_SupplierPartCreate_DigiKeyPrices(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const supplierID = 1001 // "Acme Fasteners", seeded
	partID, pc := seedPart(t, h, ctx, "BUY")
	defer pc()
	defer deleteSourcingRows(ctx, h, partID)

	assert302(t, "SupplierPartCreate", createSupplierPart(h, partID, url.Values{
		"supplier_id":      {strconv.Itoa(supplierID)},
		"dk_import_prices": {"1"},
		"dk_prices_json":   {dkTwoBreaks},
	}))
	got := activeImportedPrices(t, h, ctx, partID, supplierID)
	want := []importedPrice{{1, 0.5, 0.5, userToday(h)}, {10, 0.4, 4, userToday(h)}}
	if len(got) != len(want) {
		t.Fatalf("prices = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("price[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	var defaultSupplier int
	if err := h.queryRowContext(ctx, `SELECT COALESCE(default_supplier_id, 0) FROM part WHERE id=$1`, partID).Scan(&defaultSupplier); err != nil {
		t.Fatalf("select default supplier: %v", err)
	}
	if defaultSupplier != supplierID {
		t.Errorf("default_supplier_id = %d, want %d", defaultSupplier, supplierID)
	}
}

// TestIntegration_SupplierPartCreate_DigiKeyNewManufacturer pins "create a
// manufacturer": a manufacturer-only company plus an active mfg_part with no
// description.
func TestIntegration_SupplierPartCreate_DigiKeyNewManufacturer(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	partID, pc := seedPart(t, h, ctx, "BUY")
	defer pc()
	mfgName := smokeUniq("SMOKE-MFG")
	defer smokeExec(ctx, h, "DELETE FROM company WHERE name=$1", mfgName)
	defer deleteSourcingRows(ctx, h, partID)

	mpn := smokeUniq("SMOKE-MPN")
	assert302(t, "SupplierPartCreate", createSupplierPart(h, partID, url.Values{
		"supplier_id":        {"1001"},
		"dk_mfg_choice":      {"create"},
		"dk_mfg_name":        {" " + mfgName + " "},
		"dk_mfg_part_number": {mpn},
	}))
	var mfgID int
	var isSupplier, isMfg bool
	if err := h.queryRowContext(ctx, `SELECT id, is_supplier, is_manufacturer FROM company WHERE name=$1`, mfgName).
		Scan(&mfgID, &isSupplier, &isMfg); err != nil {
		t.Fatalf("select new manufacturer: %v", err)
	}
	if isSupplier || !isMfg {
		t.Errorf("new company is_supplier=%v is_manufacturer=%v, want false true", isSupplier, isMfg)
	}
	var gotMPN string
	var desc sql.NullString
	if err := h.queryRowContext(ctx, `SELECT mfg_part_number, description FROM mfg_part WHERE part_id=$1 AND mfg_id=$2 AND is_active`, partID, mfgID).
		Scan(&gotMPN, &desc); err != nil {
		t.Fatalf("select mfg_part: %v", err)
	}
	if gotMPN != mpn || desc.Valid {
		t.Errorf("mfg_part = %q desc=%v, want %q NULL", gotMPN, desc, mpn)
	}
}

// TestIntegration_SupplierPartCreate_DigiKeyExistingManufacturer pins linking
// the MPN to a manufacturer picked from the list.
func TestIntegration_SupplierPartCreate_DigiKeyExistingManufacturer(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	partID, pc := seedPart(t, h, ctx, "BUY")
	defer pc()
	mfgID, mc := seedSupplier(t, h, ctx)
	defer mc()
	defer deleteSourcingRows(ctx, h, partID)

	mpn := smokeUniq("SMOKE-MPN")
	assert302(t, "SupplierPartCreate", createSupplierPart(h, partID, url.Values{
		"supplier_id":        {"1001"},
		"dk_mfg_choice":      {strconv.Itoa(mfgID)},
		"dk_mfg_part_number": {mpn},
	}))
	var n int
	if err := h.queryRowContext(ctx, `SELECT COUNT(*) FROM mfg_part WHERE part_id=$1 AND mfg_id=$2 AND mfg_part_number=$3 AND is_active`, partID, mfgID, mpn).
		Scan(&n); err != nil {
		t.Fatalf("count mfg_part: %v", err)
	}
	if n != 1 {
		t.Errorf("mfg_part rows = %d, want 1", n)
	}
}

// TestIntegration_SupplierPartDelete_WrongPartScope verifies a link can't be
// deleted through another part's URL.
func TestIntegration_SupplierPartDelete_WrongPartScope(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	partA, pca := seedPart(t, h, ctx, "BUY")
	defer pca()
	partB, pcb := seedPart(t, h, ctx, "BUY")
	defer pcb()
	spID, spc := seedSupplierPart(t, h, ctx, partA, 1001)
	defer spc()

	rec := httptest.NewRecorder()
	h.SupplierPartDelete(rec, withPath(postForm(fmt.Sprintf("/part/%d/suppliers/%d/delete", partB, spID), nil), "id", strconv.Itoa(partB), "spID", strconv.Itoa(spID)))
	assert302(t, "SupplierPartDelete", rec)
	if n := countByPart(t, h, ctx, "supplier_part", partA); n != 1 {
		t.Errorf("part %d supplier links = %d, want 1 (delete via part %d must be a no-op)", partA, n, partB)
	}
}

// TestIntegration_SupplierPartCreate_DigiKeyPriceExists: an imported break at a
// pack size that already has an active price is skipped; the rest import.
func TestIntegration_SupplierPartCreate_DigiKeyPriceExists(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const supplierID = 1001
	partID, pc := seedPart(t, h, ctx, "BUY")
	defer pc()
	defer deleteSourcingRows(ctx, h, partID)
	if _, err := h.execContext(ctx, `INSERT INTO price (part_id, supplier_id, pack_size, price_ea, price_pack, effective_date, is_active)
		VALUES ($1, $2, 1, 0.9, 0.9, '2020-01-01', TRUE)`, partID, supplierID); err != nil {
		t.Fatalf("seed price: %v", err)
	}

	rec := createSupplierPart(h, partID, url.Values{
		"supplier_id":      {strconv.Itoa(supplierID)},
		"dk_import_prices": {"1"},
		"dk_prices_json":   {dkTwoBreaks},
	})
	assert302(t, "SupplierPartCreate", rec)
	got := activeImportedPrices(t, h, ctx, partID, supplierID)
	want := []importedPrice{{1, 0.9, 0.9, "2020-01-01"}, {10, 0.4, 4, userToday(h)}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("prices = %+v, want %+v", got, want)
	}
	if n := countByPart(t, h, ctx, "supplier_part", partID); n != 1 {
		t.Errorf("supplier links = %d, want 1", n)
	}
}

// TestIntegration_SupplierPartCreate_DigiKeyMfgPartExists: importing an MPN the
// part already has leaves the existing row and still saves the link.
func TestIntegration_SupplierPartCreate_DigiKeyMfgPartExists(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	partID, pc := seedPart(t, h, ctx, "BUY")
	defer pc()
	mfgID, mc := seedSupplier(t, h, ctx)
	defer mc()
	defer deleteSourcingRows(ctx, h, partID)
	mid, _ := seedMfgPart(t, h, ctx, partID, mfgID)
	var mpn string
	if err := h.queryRowContext(ctx, `SELECT mfg_part_number FROM mfg_part WHERE id=$1`, mid).Scan(&mpn); err != nil {
		t.Fatalf("select seeded mpn: %v", err)
	}

	rec := createSupplierPart(h, partID, url.Values{
		"supplier_id":        {"1001"},
		"dk_mfg_choice":      {strconv.Itoa(mfgID)},
		"dk_mfg_part_number": {mpn},
	})
	assert302(t, "SupplierPartCreate", rec)
	if n := countByPart(t, h, ctx, "mfg_part", partID); n != 1 {
		t.Errorf("mfg_part rows = %d, want 1", n)
	}
	if n := countByPart(t, h, ctx, "supplier_part", partID); n != 1 {
		t.Errorf("supplier links = %d, want 1", n)
	}
}

// TestIntegration_SupplierPartCreate_DigiKeyManufacturerNameTaken: creating a
// manufacturer whose name a company already has shows the friendly message
// and saves nothing.
func TestIntegration_SupplierPartCreate_DigiKeyManufacturerNameTaken(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	partID, pc := seedPart(t, h, ctx, "BUY")
	defer pc()
	companyID, cc := seedSupplier(t, h, ctx)
	defer cc()
	defer deleteSourcingRows(ctx, h, partID)
	var name string
	if err := h.queryRowContext(ctx, `SELECT name FROM company WHERE id=$1`, companyID).Scan(&name); err != nil {
		t.Fatalf("select company name: %v", err)
	}

	rec := createSupplierPart(h, partID, url.Values{
		"supplier_id":        {"1001"},
		"dk_mfg_choice":      {"create"},
		"dk_mfg_name":        {name},
		"dk_mfg_part_number": {smokeUniq("SMOKE-MPN")},
	})
	assertStatus(t, "SupplierPartCreate", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "pick it from the manufacturer list instead") {
		t.Errorf("body missing the name-taken message")
	}
	if n := countByPart(t, h, ctx, "supplier_part", partID); n != 0 {
		t.Errorf("supplier links = %d, want 0", n)
	}
}

// TestIntegration_SupplierPartCreate_DigiKeyImport exercises the #62 fix: a
// DigiKey-imported "Datasheet"/"Photo" is downloaded and copied into
// DOC_CONTROL_ROOT like any other attachment (LOCAL: file_name) instead of
// stored as a bare remote URL, and the "Generate thumbnail from photo"
// checkbox produces a Thumbnail row from the imported photo.
func TestIntegration_SupplierPartCreate_DigiKeyImport(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const seedSupplierID = 1001 // "Acme Fasteners", seeded in seed_test_data.sql

	// A tiny real PNG so generateThumbnailFromPhoto's image.Decode succeeds; the
	// server path's ".jpg" extension is irrelevant to decoding (format is
	// sniffed from content) but still exercises the extension-from-URL naming
	// logic in applyDigiKeyImportExtras.
	var photoBuf bytes.Buffer
	if err := png.Encode(&photoBuf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatalf("encode test photo: %v", err)
	}
	photoBytes := photoBuf.Bytes()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/datasheet.pdf":
			w.Write([]byte("%PDF-1.4 fake datasheet"))
		case "/photo.jpg":
			w.Write(photoBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	// srv is on loopback, which the real download client refuses.
	origFileClient := h.dk.FileHTTP
	h.dk.FileHTTP = srv.Client()
	defer func() { h.dk.FileHTTP = origFileClient }()

	docRoot := tempDocControlRoot(t, h)
	partID, partNumber, cleanupPart := seedThrowawayPart(t, h, ctx, "62")
	defer cleanupPart()
	defer func() {
		deletePartAttachments(ctx, h, partID)
		_, _ = h.execContext(ctx, `DELETE FROM supplier_part WHERE part_id=$1`, partID)
	}()

	form := url.Values{
		"supplier_id":           {strconv.Itoa(seedSupplierID)},
		"dk_import_datasheet":   {"1"},
		"dk_datasheet_url":      {srv.URL + "/datasheet.pdf"},
		"dk_import_photo":       {"1"},
		"dk_photo_url":          {srv.URL + "/photo.jpg"},
		"dk_generate_thumbnail": {"1"},
	}
	req := postForm(fmt.Sprintf("/part/%d/suppliers", partID), form)
	rec := httptest.NewRecorder()
	h.SupplierPartCreate(rec, withID(req, partID))
	assert302(t, "SupplierPartCreate", rec)

	rows, err := h.queryContext(ctx,
		`SELECT category, file_name FROM part_attachment WHERE part_id=$1 AND is_active=TRUE`,
		partID)
	if err != nil {
		t.Fatalf("query attachments: %v", err)
	}
	got := map[string]string{}
	for rows.Next() {
		var category, fileName sql.NullString
		if err := rows.Scan(&category, &fileName); err != nil {
			rows.Close()
			t.Fatalf("scan attachment: %v", err)
		}
		got[category.String] = fileName.String
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	rows.Close()

	const partDesc = "Integration Test Part"
	wantDatasheet := "LOCAL:" + docfiles.BuildAttachmentFileName(partNumber, "", partDesc, "Datasheet", ".pdf")
	wantPhoto := "LOCAL:" + docfiles.BuildAttachmentFileName(partNumber, "", partDesc, "Photo", ".jpg")
	wantThumb := "LOCAL:" + docfiles.BuildAttachmentFileName(partNumber, "", partDesc, thumbnailCategory, ".png")

	if got["Datasheet"] != wantDatasheet {
		t.Errorf("Datasheet file_name = %q, want %q", got["Datasheet"], wantDatasheet)
	}
	if got["Photo"] != wantPhoto {
		t.Errorf("Photo file_name = %q, want %q", got["Photo"], wantPhoto)
	}
	if got[thumbnailCategory] != wantThumb {
		t.Errorf("%s file_name = %q, want %q", thumbnailCategory, got[thumbnailCategory], wantThumb)
	}

	for label, want := range map[string]string{"Datasheet": wantDatasheet, "Photo": wantPhoto, thumbnailCategory: wantThumb} {
		name := strings.TrimPrefix(want, "LOCAL:")
		if _, err := os.Stat(filepath.Join(docRoot, name)); err != nil {
			t.Errorf("%s: expected file at %s, stat err = %v", label, name, err)
		}
	}
}

// TestIntegration_SourcingRenders pins what the sourcing page shows on each
// path before its three render builders and the create/update twins merge
// (#577): GET, edit GET, and the create/update error re-renders.
func TestIntegration_SourcingRenders(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	const addForm = `id="add-supplier-form"`
	const addOpen = `<details class="mt-4" open>`
	const editForm = "Edit Supplier Link"

	setup := func(t *testing.T) (partID, supplierID, spID int) {
		partID, pc := seedPart(t, h, ctx, "BUY")
		supplierID, sc := seedSupplier(t, h, ctx)
		spID, spc := seedSupplierPart(t, h, ctx, partID, supplierID)
		t.Cleanup(func() { deleteSourcingRows(ctx, h, partID); spc(); sc(); pc() })
		return partID, supplierID, spID
	}
	update := func(partID, spID int, form url.Values) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.SupplierPartUpdate(rec, withPath(postForm(fmt.Sprintf("/part/%d/suppliers/%d", partID, spID), form),
			"id", strconv.Itoa(partID), "spID", strconv.Itoa(spID)))
		return rec
	}
	has := func(t *testing.T, body string, want ...string) {
		t.Helper()
		for _, s := range want {
			if !strings.Contains(body, s) {
				t.Errorf("body missing %q", s)
			}
		}
	}
	hasNot := func(t *testing.T, body string, nope ...string) {
		t.Helper()
		for _, s := range nope {
			if strings.Contains(body, s) {
				t.Errorf("body unexpectedly contains %q", s)
			}
		}
	}
	storedPN := func(t *testing.T, spID int) string {
		var pn string
		if err := h.queryRowContext(ctx, `SELECT supplier_pn FROM supplier_part WHERE id=$1`, spID).Scan(&pn); err != nil {
			t.Fatal(err)
		}
		return pn
	}

	t.Run("get_shows_add_form_only", func(t *testing.T) {
		partID, _, _ := setup(t)
		rec := httptest.NewRecorder()
		h.PartSourcing(rec, withID(httptest.NewRequest(http.MethodGet, fmt.Sprintf("/part/%d/suppliers", partID), nil), partID))
		assertStatus(t, "PartSourcing", rec, http.StatusOK)
		has(t, rec.Body.String(), addForm)
		hasNot(t, rec.Body.String(), editForm, addOpen)
	})

	t.Run("edit_get_shows_edit_form_only", func(t *testing.T) {
		partID, _, spID := setup(t)
		rec := httptest.NewRecorder()
		h.SupplierPartEdit(rec, withPath(httptest.NewRequest(http.MethodGet, fmt.Sprintf("/part/%d/suppliers/%d/edit", partID, spID), nil),
			"id", strconv.Itoa(partID), "spID", strconv.Itoa(spID)))
		assertStatus(t, "SupplierPartEdit", rec, http.StatusOK)
		has(t, rec.Body.String(), editForm, fmt.Sprintf(`action="/part/%d/suppliers/%d"`, partID, spID))
		hasNot(t, rec.Body.String(), addForm)
	})

	t.Run("create_missing_supplier_keeps_draft", func(t *testing.T) {
		partID, _, _ := setup(t)
		before := countByPart(t, h, ctx, "supplier_part", partID)
		pn := smokeUniq("DRAFT-PN")
		rec := createSupplierPart(h, partID, url.Values{"supplier_id": {""}, "supplier_pn": {pn}, "lead_time": {"17"}})
		assertStatus(t, "create missing supplier", rec, http.StatusOK)
		has(t, rec.Body.String(), "Supplier is required", pn, addOpen)
		hasNot(t, rec.Body.String(), editForm)
		if got := countByPart(t, h, ctx, "supplier_part", partID); got != before {
			t.Errorf("supplier_part rows = %d, want %d", got, before)
		}
	})

	t.Run("create_bad_supplier_id", func(t *testing.T) {
		partID, _, _ := setup(t)
		rec := createSupplierPart(h, partID, url.Values{"supplier_id": {"abc"}})
		assertStatus(t, "create bad supplier id", rec, http.StatusOK)
		has(t, rec.Body.String(), "Error adding supplier link: "+reasonNumber, addOpen)
	})

	t.Run("create_tx_failure_keeps_draft", func(t *testing.T) {
		partID, supplierID, _ := setup(t)
		before := countByPart(t, h, ctx, "supplier_part", partID)
		pn := smokeUniq("FAIL-PN")
		rec := createSupplierPart(h, partID, url.Values{"supplier_id": {strconv.Itoa(supplierID)}, "supplier_pn": {pn}, "unit_id": {"999999999"}})
		assertStatus(t, "create tx failure", rec, http.StatusOK)
		has(t, rec.Body.String(), "Error adding supplier link", pn, addOpen)
		if got := countByPart(t, h, ctx, "supplier_part", partID); got != before {
			t.Errorf("supplier_part rows = %d, want %d", got, before)
		}
	})

	t.Run("create_redirect", func(t *testing.T) {
		partID, supplierID, _ := setup(t)
		rec := createSupplierPart(h, partID, url.Values{"supplier_id": {strconv.Itoa(supplierID)}, "supplier_pn": {smokeUniq("OK-PN")}})
		assert302(t, "create", rec)
		if loc := rec.Header().Get("Location"); loc != fmt.Sprintf("/part/%d/suppliers", partID) {
			t.Errorf("Location = %q", loc)
		}
	})

	t.Run("update_tx_failure_keeps_editing", func(t *testing.T) {
		partID, supplierID, spID := setup(t)
		before := storedPN(t, spID)
		pn := smokeUniq("EDIT-PN")
		rec := update(partID, spID, url.Values{"supplier_id": {strconv.Itoa(supplierID)}, "supplier_pn": {pn}, "unit_id": {"999999999"}})
		assertStatus(t, "update tx failure", rec, http.StatusOK)
		has(t, rec.Body.String(), "Error updating supplier link", editForm, pn, fmt.Sprintf(`action="/part/%d/suppliers/%d"`, partID, spID))
		hasNot(t, rec.Body.String(), addForm)
		if after := storedPN(t, spID); after != before {
			t.Errorf("supplier_pn changed: %q -> %q", before, after)
		}
	})

	t.Run("update_bad_supplier_id", func(t *testing.T) {
		partID, _, spID := setup(t)
		rec := update(partID, spID, url.Values{"supplier_id": {"abc"}})
		assertStatus(t, "update bad supplier id", rec, http.StatusOK)
		has(t, rec.Body.String(), "Error updating supplier link: "+reasonNumber, editForm)
	})

	t.Run("update_redirect", func(t *testing.T) {
		partID, supplierID, spID := setup(t)
		rec := update(partID, spID, url.Values{"supplier_id": {strconv.Itoa(supplierID)}, "supplier_pn": {smokeUniq("UPD-PN")}})
		assert302(t, "update", rec)
		if loc := rec.Header().Get("Location"); loc != fmt.Sprintf("/part/%d/suppliers", partID) {
			t.Errorf("Location = %q", loc)
		}
	})
}

// TestIntegration_SupplierPages_NoPreference (#694): Preferred is the only ranking. The Suppliers tab
// lists that supplier first, then the others by name, each supplier's links in the order added.
func TestIntegration_SupplierPages_NoPreference(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	partID, pc := seedPart(t, h, ctx, "BUY")
	defer pc()
	defer deleteSourcingRows(ctx, h, partID)
	pn := smokeUniq("SP")
	var linkID int
	for i, supplierID := range []int{1002, 1001, 1002, 1004} {
		if err := h.queryRowContext(ctx, `INSERT INTO supplier_part (part_id, supplier_id, supplier_pn, preference) VALUES ($1,$2,$3,$4) RETURNING id`,
			partID, supplierID, fmt.Sprintf("%s-%d", pn, 9-i), i%3+1).Scan(&linkID); err != nil {
			t.Fatalf("seed link: %v", err)
		}
	}
	get := func(name string, fn http.HandlerFunc, r *http.Request) string {
		t.Helper()
		rec := httptest.NewRecorder()
		fn(rec, r)
		assertStatus(t, name, rec, http.StatusOK)
		for _, word := range []string{">Preference<", `name="preference"`, ">Pref.<", "Primary<", "Alternate<", "Backup<"} {
			if strings.Contains(rec.Body.String(), word) {
				t.Errorf("%s contains %q", name, word)
			}
		}
		return rec.Body.String()
	}
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	cell := func(n int) string { return fmt.Sprintf(">%s-%d</td>", pn, n) }

	// 1001 Acme Fasteners, 1002 Precision Machining Co
	if err := h.parts().SetDefaultSupplier(ctx, partID, 1002); err != nil {
		t.Fatal(err)
	}
	assertInOrder(t, "1002 preferred", get("Suppliers tab", h.PartSourcing, withID(req, partID)), cell(9), cell(7), cell(8))
	if err := h.parts().SetDefaultSupplier(ctx, partID, 1004); err != nil {
		t.Fatal(err)
	}
	assertInOrder(t, "1004 preferred", get("Suppliers tab", h.PartSourcing, withID(req, partID)), cell(6), cell(8), cell(9), cell(7))

	get("edit form", h.SupplierPartEdit, withPath(httptest.NewRequest(http.MethodGet, "/x", nil), "id", strconv.Itoa(partID), "spID", strconv.Itoa(linkID)))
	get("supplier's Parts tab", h.SupplierParts, withID(httptest.NewRequest(http.MethodGet, "/x", nil), 1002))
}

// TestIntegration_SupplierPartPreferred: the first supplier added to a part becomes its preferred
// one, later ones don't, and the Suppliers tab's button switches it.
func TestIntegration_SupplierPartPreferred(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	partID, pc := seedPart(t, h, ctx, "BUY")
	defer pc()
	first, sc1 := seedSupplier(t, h, ctx)
	defer sc1()
	second, sc2 := seedSupplier(t, h, ctx)
	defer sc2()
	defer deleteSourcingRows(ctx, h, partID)

	for _, id := range []int{first, second} {
		assert302(t, "SupplierPartCreate", createSupplierPart(h, partID, url.Values{"supplier_id": {strconv.Itoa(id)}}))
		if got := defaultSupplier(t, h, partID); got != first {
			t.Fatalf("after adding %d: preferred = %d, want the first supplier %d", id, got, first)
		}
	}

	// checkPage wants the badge on preferred and the button on other.
	checkPage := func(preferred, other int) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.PartSourcing(rec, withID(httptest.NewRequest(http.MethodGet, "/x", nil), partID))
		body := rec.Body.String()
		button := func(id int) string { return fmt.Sprintf(`name="supplier_id" value="%d"`, id) }
		if strings.Count(body, ">Preferred</span>") != 1 || strings.Contains(body, button(preferred)) || !strings.Contains(body, button(other)) {
			t.Errorf("want the Preferred badge on %d and the button on %d", preferred, other)
		}
	}
	checkPage(first, second)

	rec := httptest.NewRecorder()
	h.SupplierPartPreferred(rec, withID(postForm("/x", url.Values{"supplier_id": {strconv.Itoa(second)}}), partID))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != fmt.Sprintf("/part/%d/suppliers", partID) {
		t.Fatalf("SupplierPartPreferred: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := defaultSupplier(t, h, partID); got != second {
		t.Errorf("preferred = %d, want %d", got, second)
	}
	checkPage(second, first)

	// Changing the preferred link's supplier moves the preference; a non-preferred one doesn't.
	third, sc3 := seedSupplier(t, h, ctx)
	defer sc3()
	defer deleteSourcingRows(ctx, h, partID) // before sc3 (FK order)
	linkID := func(supplierID int) (id int) {
		t.Helper()
		if err := h.queryRowContext(ctx, `SELECT id FROM supplier_part WHERE part_id=$1 AND supplier_id=$2`, partID, supplierID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	svc := h.parts()
	check := func(step string, want int) {
		t.Helper()
		if got := defaultSupplier(t, h, partID); got != want {
			t.Errorf("%s: preferred = %d, want %d", step, got, want)
		}
	}
	move := func(from, to int) {
		t.Helper()
		if err := svc.UpdateSupplierPart(ctx, parts.SupplierPart{ID: linkID(from), PartID: partID, SupplierID: to}); err != nil {
			t.Fatal(err)
		}
		linkID(to)
	}
	move(first, third)
	check("moved the other link", second)
	move(second, first)
	check("moved the preferred link", first)

	// Deleting: kept while an active price remains, else cleared.
	remove := func(supplierID int) {
		t.Helper()
		if err := svc.DeleteSupplierPart(ctx, linkID(supplierID), partID); err != nil {
			t.Fatal(err)
		}
	}
	remove(third)
	check("deleted the other link", first)
	if err := svc.CreatePrice(ctx, partID, first, nil, nil, nil, "2026-01-01"); err != nil {
		t.Fatal(err)
	}
	remove(first)
	check("deleted the preferred link, price left", first)
	smokeExec(ctx, h, `DELETE FROM price WHERE part_id=$1`, partID)
	assert302(t, "SupplierPartCreate", createSupplierPart(h, partID, url.Values{"supplier_id": {strconv.Itoa(first)}}))
	remove(first)
	check("deleted the preferred link", 0)
}
