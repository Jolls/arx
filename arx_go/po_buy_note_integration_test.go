//go:build integration

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The PO form shows the note on the lines whose part isn't normally bought, when a PO or RFQ is
// edited and when its lines are copied to a new one (#691).
func TestIntegration_POForm_BuyNote(t *testing.T) {
	h := liveHandler(t)
	f := newRFQBOM(t, h)
	asm, asmPN := f.part("ASM", "ASM", nil)
	buy, buyPN := f.part("BUY", "BUY", nil)
	none, nonePN := f.part("NONE", "BUY", nil)
	if _, err := h.execContext(context.Background(), `UPDATE part SET category=NULL WHERE id=$1`, none); err != nil {
		t.Fatal(err)
	}
	f.link(asm, buy)
	q := newOpenRFQ(f)
	id := q.quote(1001, "rfq")
	q.line(id, 1, asm, asmPN, "", 1, 0)
	q.line(id, 2, buy, buyPN, "", 1, 0)
	q.line(id, 3, none, nonePN, "", 1, 0)
	q.line(id, 4, nil, asmPN, "typed", 1, 0)

	const note = "ASM parts aren&#39;t normally bought. This line doesn&#39;t order the material on its BOM."
	for name, handler := range map[string]http.HandlerFunc{"edit": h.POEdit, "duplicate": h.PODuplicate, "add quote": h.RFQAddSupplier} {
		req := httptest.NewRequest(http.MethodGet, "/po/x", nil)
		req.SetPathValue("id", q.Base+"R1")
		rec := httptest.NewRecorder()
		handler(rec, req)
		assertStatus(t, name, rec, http.StatusOK)
		body, _, _ := strings.Cut(rec.Body.String(), `<template id="new-line-tpl">`)
		var shown []bool
		for _, row := range strings.Split(body, "data-po-buy-note>")[1:] {
			text, _, _ := strings.Cut(row, "</div>")
			shown = append(shown, text == note)
			if text != note && text != "" {
				t.Errorf("%s: note %q", name, text)
			}
		}
		if len(shown) != 4 || !shown[0] || shown[1] || shown[2] || shown[3] {
			t.Errorf("%s: note on lines %v, want only the first of 4", name, shown)
		}
	}
}
