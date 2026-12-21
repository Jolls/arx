package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// parseBuildQty's message is shown to the user as-is.
func TestParseBuildQty(t *testing.T) {
	for _, in := range []string{"", "0", "-1", "abc"} {
		req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(url.Values{"qty": {in}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if _, err := parseBuildQty(req); err == nil || err.Error() != "Enter a positive build quantity." {
			t.Errorf("parseBuildQty(%q) err = %v, want the positive-quantity message", in, err)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("qty=2.5"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if q, err := parseBuildQty(req); err != nil || q.String() != "2.5" {
		t.Errorf("parseBuildQty(2.5) = %v, %v", q, err)
	}
}
