package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// navAfter runs setNavContext for /supplier/2 with the given Referer on a session whose
// current page is /part/9 and back link /old, and returns the resulting back and current URLs.
func navAfter(t *testing.T, referer string) (back, current string) {
	t.Helper()
	h := testHandler()
	req := httptest.NewRequest(http.MethodGet, "/supplier/2", nil)
	req.Host = "example.com"
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	sess := h.session(req)
	sess.Values["nav_current_url"], sess.Values["nav_current_label"] = "/part/9", "P9"
	sess.Values["nav_back_url"], sess.Values["nav_back_label"] = "/old", "Old"
	h.setNavContext(httptest.NewRecorder(), req, "/supplier/2", "S2")
	sess = h.session(req)
	back, _ = navBack(sess)
	current, _ = sess.Values["nav_current_url"].(string)
	return back, current
}

func TestSetNavContext_Characterization(t *testing.T) {
	for _, c := range []struct{ name, referer, wantBack string }{
		{"detail page elsewhere: back becomes the prior page", "http://example.com/part/9", "/part/9"},
		{"list page clears back", "http://example.com/pos?q=x", ""},
		{"list page with trailing slash clears back", "http://example.com/pos/", ""},
		{"home clears back", "http://example.com/", ""},
		{"same resource keeps back", "http://example.com/supplier/2/parts", "/old"},
		{"no referer keeps back", "", "/old"},
	} {
		back, current := navAfter(t, c.referer)
		if back != c.wantBack || current != "/supplier/2" {
			t.Errorf("%s: back %q current %q, want back %q current /supplier/2", c.name, back, current, c.wantBack)
		}
	}
}

// #580 B6#15: a cross-origin or unparsable Referer leaves the back link alone.
func TestSetNavContext_CrossOriginRefererIgnored(t *testing.T) {
	for _, ref := range []string{"http://evil.example/pos/5", "http://[bad"} {
		back, current := navAfter(t, ref)
		if back != "/old" || current != "/supplier/2" {
			t.Errorf("Referer %q: back %q current %q, want back /old current /supplier/2", ref, back, current)
		}
	}
}
