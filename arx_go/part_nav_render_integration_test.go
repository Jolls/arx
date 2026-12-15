//go:build integration

package main

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Page-map contract of the part detail pages (#510): the back link from the session nav
// context, the active detail tab, the test-mode banner and the CSRF token that render stamps.

type navPage struct {
	name  string
	fn    func(*Handler) http.HandlerFunc
	id    string
	extra map[string]string // secondary path values
	tabs  bool              // renders the part detail tab bar (and its back link)
	form  bool              // page carries a form, so a csrf_token input
}

var navPages = []navPage{
	{"PartDetails", func(h *Handler) http.HandlerFunc { return h.PartDetails }, "3005", nil, true, false},
	{"PartEdit", func(h *Handler) http.HandlerFunc { return h.PartEdit }, "3005", nil, true, true},
	{"PartBOM", func(h *Handler) http.HandlerFunc { return h.PartBOM }, "3005", nil, true, false},
	{"PartBOMEdit", func(h *Handler) http.HandlerFunc { return h.PartBOMEdit }, "3005", nil, true, true},
	{"PartCreateRFQs", func(h *Handler) http.HandlerFunc { return h.PartCreateRFQs }, "3005", nil, true, false},
	{"PartPricing", func(h *Handler) http.HandlerFunc { return h.PartPricing }, "3002", nil, true, true},
	{"PriceNew", func(h *Handler) http.HandlerFunc { return h.PriceNew }, "3002", nil, true, true},
	{"PartMfgParts", func(h *Handler) http.HandlerFunc { return h.PartMfgParts }, "3002", nil, true, true},
	{"PartSourcing", func(h *Handler) http.HandlerFunc { return h.PartSourcing }, "3002", nil, true, true},
	{"PartAttachments", func(h *Handler) http.HandlerFunc { return h.PartAttachments }, "3005", nil, true, true},
	{"PartLots", func(h *Handler) http.HandlerFunc { return h.PartLots }, "3007", nil, true, false},
	{"LotEdit", func(h *Handler) http.HandlerFunc { return h.LotEdit }, "3007", map[string]string{"lotID": "8301"}, false, true},
	{"PartUnits", func(h *Handler) http.HandlerFunc { return h.PartUnits }, "3005", nil, true, false},
	{"UnitNew", func(h *Handler) http.HandlerFunc { return h.UnitNew }, "3005", nil, true, true},
}

func (p navPage) get(h *Handler, referer string, seedNav bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/part/"+p.id+"/x?qty=1", nil)
	req.SetPathValue("id", p.id)
	for k, v := range p.extra {
		req.SetPathValue(k, v)
	}
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	if seedNav {
		sess := h.session(req) // the registry lives on req, so the handler sees these values
		sess.Values["nav_current_url"] = "/po/5002"
		sess.Values["nav_current_label"] = "PO 5002"
	}
	rec := httptest.NewRecorder()
	p.fn(h)(rec, req)
	return rec
}

func TestIntegration_PartTabs_NavBackLink(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	type getter struct {
		name string
		get  func(referer string, seedNav bool) *httptest.ResponseRecorder
	}
	var all []getter
	for _, tab := range partTabs {
		tab := tab
		all = append(all, getter{tab.name, func(ref string, seed bool) *httptest.ResponseRecorder {
			pp := navPage{tab.name, tab.fn, strconv.Itoa(tab.id), nil, true, false}
			return pp.get(h, ref, seed)
		}})
	}
	for _, p := range navPages {
		p := p
		if !p.tabs {
			continue
		}
		all = append(all, getter{p.name, func(ref string, seed bool) *httptest.ResponseRecorder { return p.get(h, ref, seed) }})
	}
	all = append(all, getter{"PartBuildCost", func(ref string, seed bool) *httptest.ResponseRecorder {
		return navPage{"PartBuildCost", func(h *Handler) http.HandlerFunc { return h.PartBuildCost }, "3005", nil, true, false}.get(h, ref, seed)
	}})

	for _, g := range all {
		body := g.get("http://example.com/po/5002", true).Body.String()
		if !strings.Contains(body, `href="/po/5002"`) || !strings.Contains(body, "Back to PO 5002") {
			t.Errorf("%s: from a PO page, body missing the Back to PO 5002 link", g.name)
		}
		body = g.get("http://example.com/pos", true).Body.String()
		if strings.Contains(body, "Back to PO 5002") || !strings.Contains(body, "Back to Parts List") {
			t.Errorf("%s: from a list page, want the default Back to Parts List link", g.name)
		}
	}
}

var activeDetailTab = regexp.MustCompile(`class="detail-tab[^"]* active"`)

func TestIntegration_PartPages_RenderContract(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	for _, p := range navPages {
		rec := p.get(h, "", false)
		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d", p.name, rec.Code)
			continue
		}
		if !strings.Contains(body, "TEST MODE") {
			t.Errorf("%s: body missing the TEST MODE banner", p.name)
		}
		// The Edit tab link never carries "active" (pre-existing template behaviour).
		if p.tabs && p.name != "PartEdit" && !activeDetailTab.MatchString(body) {
			t.Errorf("%s: no active detail tab", p.name)
		}
		if p.form && !strings.Contains(body, `name="csrf_token" value="`) {
			t.Errorf("%s: body missing the csrf_token input", p.name)
		}
		if strings.Contains(body, `name="csrf_token" value=""`) {
			t.Errorf("%s: empty csrf_token", p.name)
		}
		onePage(t, p.name, body)
	}
}
