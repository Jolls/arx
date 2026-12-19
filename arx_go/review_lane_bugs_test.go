package main

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	arxbase "arx/internal/config"
)

// Regression tests for the code-review lane bugs (#507).

func TestPartsNextNumber_DBErrorReturns500(t *testing.T) {
	db, err := sql.Open("failing-driver", "")
	if err != nil {
		t.Fatal(err)
	}
	h := New(db, &arxbase.Config{}, nil, nil)
	rec := httptest.NewRecorder()
	h.PartsNextNumber(rec, httptest.NewRequest(http.MethodGet, "/api/parts/next-number", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status %d, want 500", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type %q, want application/json", ct)
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil || body["error"] == "" {
		t.Errorf("body %v (decode err %v), want a non-empty error", body, err)
	}
}

func TestSortedRowIdxs(t *testing.T) {
	m := map[string]int{"10": 0, "2": 0, "0": 0, "9": 0, "1": 0, "b": 0, "a": 0}
	want := []string{"0", "1", "2", "9", "10", "a", "b"}
	if got := sortedRowIdxs(m); !slices.Equal(got, want) {
		t.Errorf("sortedRowIdxs = %v, want %v", got, want)
	}
}

func TestImgHoverWiring_SharedOnly(t *testing.T) {
	read := func(p string) string {
		b, err := fs.ReadFile(staticFS, p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	shared := read("static/shared/img-hover.js")
	if !strings.Contains(shared, "\nfunction wireImgHoverPreview(") || !strings.Contains(shared, ".forEach(wireImgHoverPreview)") {
		t.Error("static/shared/img-hover.js should define and apply wireImgHoverPreview")
	}
	for _, p := range []string{"static/records/app.js", "static/parts/paste_attachment.js"} {
		if s := read(p); strings.Contains(s, "img-hover-wrap") || strings.Contains(s, "function wireImgHoverPreview") {
			t.Errorf("%s still wires hover previews; it should live only in shared/img-hover.js", p)
		}
	}
	if !strings.Contains(read("static/records/paste_result_image.js"), "wireImgHoverPreview(preview)") {
		t.Error("paste_result_image.js should still call wireImgHoverPreview(preview)")
	}
}

// Mojibake: UTF-8 punctuation decoded as Windows-1252 and re-encoded. Written as escapes so
// this file doesn't match itself.
func TestGoSourcesHaveNoMojibake(t *testing.T) {
	bad := []string{"\u00e2\u20ac", "\u00e2\u2020"}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			for _, s := range bad {
				if strings.Contains(line, s) {
					t.Errorf("%s:%d: mojibake: %s", f, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
}
