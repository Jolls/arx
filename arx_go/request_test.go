package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	arxbase "arx/internal/config"
)

// Request helpers (#510).

// render takes the page map itself, so a non-map can no longer silently skip the common keys.
var _ func(*Handler, http.ResponseWriter, *http.Request, string, map[string]any) = (*Handler).render

func templateHandler(t *testing.T) *Handler {
	t.Helper()
	h := New(nil, &arxbase.Config{}, templatesFS, nil)
	if err := h.loadTemplates(); err != nil {
		t.Fatal(err)
	}
	return h
}

func pathReq(name, val string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.SetPathValue(name, val)
	return req
}

func TestPathID_BadID_RendersNotFoundPage(t *testing.T) {
	h := templateHandler(t)
	for _, v := range []string{"abc", "", "1.5"} {
		rec := httptest.NewRecorder()
		_, ok := h.pathID(rec, pathReq("id", v), "id")
		if ok || rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Page not found.") {
			t.Errorf("%q: ok=%v status %d, want false, 404 and the not-found page", v, ok, rec.Code)
		}
	}
}

func TestPathID_ValidID(t *testing.T) {
	h := templateHandler(t)
	rec := httptest.NewRecorder()
	id, ok := h.pathID(rec, pathReq("lotID", "42"), "lotID")
	if id != 42 || !ok || rec.Body.Len() != 0 {
		t.Errorf("got %d, %v, %d bytes written; want 42, true, nothing written", id, ok, rec.Body.Len())
	}
}

func TestPathIDJSON_BadID(t *testing.T) {
	rec := httptest.NewRecorder()
	_, ok := pathIDJSON(rec, pathReq("id", "abc"), "id")
	if ok {
		t.Error("ok = true, want false")
	}
	wantJSONError(t, "pathIDJSON", rec, http.StatusNotFound)
}

func TestPathIDJSON_ValidID(t *testing.T) {
	rec := httptest.NewRecorder()
	id, ok := pathIDJSON(rec, pathReq("id", "42"), "id")
	if id != 42 || !ok || rec.Body.Len() != 0 {
		t.Errorf("got %d, %v, %d bytes written; want 42, true, nothing written", id, ok, rec.Body.Len())
	}
}

func TestLoadErr(t *testing.T) {
	if err := loadErr("part", nil); err != nil {
		t.Errorf("nil: got %v", err)
	}
	for _, e := range []error{sql.ErrNoRows, fmt.Errorf("x: %w", sql.ErrNoRows)} {
		if err := loadErr("part", e); err == nil || err.Error() != "Part not found" {
			t.Errorf("%v: got %v, want Part not found", e, err)
		}
	}
	boom := errors.New("boom")
	err := loadErr("part", boom)
	if err == nil || err.Error() != "Error loading part: boom" || !errors.Is(err, boom) {
		t.Errorf("boom: got %v, want a wrapped Error loading part: boom", err)
	}
}

// fail writes each phase error's response (#524): a statusErr as its code and message (a serverErr's
// cause never reaches the client), a redirectErr as a 303, anything else the fallback 500.
func TestFail(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		code     int
		body     string
		location string
	}{
		{"bad request", &statusErr{Code: 400, Msg: "bad"}, 400, "bad\n", ""},
		{"server error hides cause", serverErr("could not x", errors.New("secret")), 500, "could not x\n", ""},
		{"500 without cause", &statusErr{Code: 500, Msg: "m: detail"}, 500, "m: detail\n", ""},
		{"wrapped", fmt.Errorf("x: %w", badRequest("w")), 400, "w\n", ""},
		{"redirect", &redirectErr{URL: "/records/5"}, 303, "", "/records/5"},
		{"plain", errors.New("plain"), 500, "fb\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			fail(rec, httptest.NewRequest(http.MethodPost, "/x", nil), c.err, "fb")
			if rec.Code != c.code {
				t.Errorf("code = %d, want %d", rec.Code, c.code)
			}
			if c.location != "" {
				if got := rec.Header().Get("Location"); got != c.location {
					t.Errorf("Location = %q, want %q", got, c.location)
				}
			} else if got := rec.Body.String(); got != c.body {
				t.Errorf("body = %q, want %q", got, c.body)
			}
		})
	}
}
