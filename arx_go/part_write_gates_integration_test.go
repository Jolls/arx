//go:build integration

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// Category tab gate on every gated part handler (#510): a part whose category hides a detail
// tab must get the "does not apply" page on GET and POST alike, before any secondary path id
// is parsed, and a POST must write nothing.

type partGateRow struct {
	name   string
	fn     func(*Handler) http.HandlerFunc
	tab    string
	post   bool
	second string // secondary path value name, set to "abc"
}

var partGateRows = []partGateRow{
	{"PartBOMSave", func(h *Handler) http.HandlerFunc { return h.PartBOMSave }, "bom", true, ""},
	{"PartRollupCost", func(h *Handler) http.HandlerFunc { return h.PartRollupCost }, "bom", true, ""},
	{"PartCreateRFQsConfirm", func(h *Handler) http.HandlerFunc { return h.PartCreateRFQsConfirm }, "bom", true, ""},
	{"BOMExportCSV", func(h *Handler) http.HandlerFunc { return h.BOMExportCSV }, "bom", false, ""},
	{"PartBOMEdit", func(h *Handler) http.HandlerFunc { return h.PartBOMEdit }, "bom", false, ""},
	{"PartBuildCost", func(h *Handler) http.HandlerFunc { return h.PartBuildCost }, "bom", false, ""},
	{"PartCreateRFQs", func(h *Handler) http.HandlerFunc { return h.PartCreateRFQs }, "bom", false, ""},
	{"PartBuildCreate", func(h *Handler) http.HandlerFunc { return h.PartBuildCreate }, "build", true, ""},
	{"PartStockAdjust", func(h *Handler) http.HandlerFunc { return h.PartStockAdjust }, "transactions", true, ""},
	{"LotUpdate", func(h *Handler) http.HandlerFunc { return h.LotUpdate }, "lots", true, "lotID"},
	{"LotEdit", func(h *Handler) http.HandlerFunc { return h.LotEdit }, "lots", false, "lotID"},
	{"PartLotTrace", func(h *Handler) http.HandlerFunc { return h.PartLotTrace }, "lots", false, "lotID"},
	{"UnitCreate", func(h *Handler) http.HandlerFunc { return h.UnitCreate }, "units", true, ""},
	{"UnitUpdate", func(h *Handler) http.HandlerFunc { return h.UnitUpdate }, "units", true, "unitID"},
	{"UnitNew", func(h *Handler) http.HandlerFunc { return h.UnitNew }, "units", false, ""},
	{"UnitEdit", func(h *Handler) http.HandlerFunc { return h.UnitEdit }, "units", false, "unitID"},
	{"PartUnitTrace", func(h *Handler) http.HandlerFunc { return h.PartUnitTrace }, "units", false, "unitID"},
	{"PricePreferred", func(h *Handler) http.HandlerFunc { return h.PricePreferred }, "pricing", true, ""},
	{"PriceCreate", func(h *Handler) http.HandlerFunc { return h.PriceCreate }, "pricing", true, ""},
	{"PriceUpdate", func(h *Handler) http.HandlerFunc { return h.PriceUpdate }, "pricing", true, "priceID"},
	{"PriceDeactivate", func(h *Handler) http.HandlerFunc { return h.PriceDeactivate }, "pricing", true, "priceID"},
	{"PriceDelete", func(h *Handler) http.HandlerFunc { return h.PriceDelete }, "pricing", true, "priceID"},
	{"PriceActivate", func(h *Handler) http.HandlerFunc { return h.PriceActivate }, "pricing", true, "priceID"},
	{"PriceNew", func(h *Handler) http.HandlerFunc { return h.PriceNew }, "pricing", false, ""},
	{"PriceEdit", func(h *Handler) http.HandlerFunc { return h.PriceEdit }, "pricing", false, "priceID"},
	{"PartPriceHistory", func(h *Handler) http.HandlerFunc { return h.PartPriceHistory }, "price-history", false, ""},
	{"MfgPartCreate", func(h *Handler) http.HandlerFunc { return h.MfgPartCreate }, "mfg-parts", true, ""},
	{"MfgPartUpdate", func(h *Handler) http.HandlerFunc { return h.MfgPartUpdate }, "mfg-parts", true, "mid"},
	{"MfgPartDelete", func(h *Handler) http.HandlerFunc { return h.MfgPartDelete }, "mfg-parts", true, "mid"},
	{"MfgPartEdit", func(h *Handler) http.HandlerFunc { return h.MfgPartEdit }, "mfg-parts", false, "mid"},
	{"SupplierPartCreate", func(h *Handler) http.HandlerFunc { return h.SupplierPartCreate }, "suppliers", true, ""},
	{"SupplierPartPreferred", func(h *Handler) http.HandlerFunc { return h.SupplierPartPreferred }, "suppliers", true, ""},
	{"SupplierPartUpdate", func(h *Handler) http.HandlerFunc { return h.SupplierPartUpdate }, "suppliers", true, "spID"},
	{"SupplierPartDelete", func(h *Handler) http.HandlerFunc { return h.SupplierPartDelete }, "suppliers", true, "spID"},
	{"SupplierPartEdit", func(h *Handler) http.HandlerFunc { return h.SupplierPartEdit }, "suppliers", false, "spID"},
}

// Tables a gated POST could write to.
var partGateTables = []string{"bom", "build", "inventory_transaction", "lot", "unit", "price", "mfg_part", "supplier_part", "purchase_order"}

func (row partGateRow) call(h *Handler, id string) *httptest.ResponseRecorder {
	var req *http.Request
	if row.post {
		req = postForm("/part/"+id+"/x", url.Values{"qty": {"1"}, "part_number": {"X"}})
	} else {
		req = httptest.NewRequest(http.MethodGet, "/part/"+id+"/x?qty=1", nil)
	}
	req.SetPathValue("id", id)
	if row.second != "" {
		req.SetPathValue(row.second, "abc")
	}
	rec := httptest.NewRecorder()
	row.fn(h)(rec, req)
	return rec
}

func partGateCounts(t *testing.T, h *Handler, ctx context.Context) map[string]int {
	t.Helper()
	m := map[string]int{}
	for _, tbl := range partGateTables {
		m[tbl] = countRows(t, h, ctx, tbl)
	}
	return m
}

func TestIntegration_PartGates_HiddenCategory(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	id, del := seedPart(t, h, ctx, "DOC") // DOC, no BOM, no tracking: every gated tab hidden
	defer del()
	sid := strconv.Itoa(id)

	before := partGateCounts(t, h, ctx)
	for _, row := range partGateRows {
		rec := row.call(h, sid)
		body := rec.Body.String()
		if rec.Code == http.StatusFound || rec.Code == http.StatusSeeOther {
			t.Errorf("%s: redirected (%d) instead of the gate page", row.name, rec.Code)
			continue
		}
		want := "The " + row.tab + " section does not apply to DOC parts."
		if !strings.Contains(body, want) {
			t.Errorf("%s: status %d, body missing %q", row.name, rec.Code, want)
		}
		onePage(t, row.name, body)
	}
	after := partGateCounts(t, h, ctx)
	for tbl, n := range before {
		if after[tbl] != n {
			t.Errorf("%s row count changed %d → %d on a gated POST", tbl, n, after[tbl])
		}
	}

	// The JS-fetched paste preview answers in plain text.
	req := postForm("/part/"+sid+"/bom/paste-preview", url.Values{"paste": {""}})
	req.SetPathValue("id", sid)
	rec := httptest.NewRecorder()
	h.PartBOMPastePreview(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "The bom section does not apply to DOC parts.") {
		t.Errorf("PartBOMPastePreview: status %d, body %q", rec.Code, rec.Body.String())
	}
}

func TestIntegration_PartGates_MissingPart(t *testing.T) {
	h := liveHandler(t)
	for _, row := range partGateRows {
		rec := row.call(h, "999999999")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Part not found") {
			t.Errorf("%s: status %d, body missing %q", row.name, rec.Code, "Part not found")
		}
	}
	req := postForm("/part/999999999/bom/paste-preview", url.Values{"paste": {""}})
	req.SetPathValue("id", "999999999")
	rec := httptest.NewRecorder()
	h.PartBOMPastePreview(rec, req)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Part not found") {
		t.Errorf("PartBOMPastePreview: status %d, body %q", rec.Code, rec.Body.String())
	}
}
