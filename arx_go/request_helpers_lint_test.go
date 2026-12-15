package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Handlers use the request helpers (#510, #531): no hand-parsed path ids, no redundant
// TestMode/CSRFToken keys, and the replaced part-page helpers are gone.
func TestNoLegacyRequestBoilerplate(t *testing.T) {
	read := func(f string) string {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// Renderers that do not set TestMode/CSRFToken themselves: the map literal opened on the call line keeps the keys.
	keepKeys := regexp.MustCompile(`h\.(renderLogin|renderPrint|renderPrintRecords)\(.*\{\s*$`)
	sources, _ := filepath.Glob("*.go")
	for _, f := range sources {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		inAllowed := false
		for i, line := range strings.Split(read(f), "\n") {
			switch {
			case keepKeys.MatchString(line):
				inAllowed = true
			case strings.HasPrefix(strings.TrimSpace(line), "})"), strings.HasPrefix(line, "func "):
				inAllowed = false
			}
			if f != "request.go" && strings.Contains(line, "strconv.Atoi(r.PathValue(") {
				t.Errorf("%s:%d: parse path ids with pathID/pathIDJSON", f, i+1)
			}
			if !inAllowed && (strings.Contains(line, `"TestMode":`) || strings.Contains(line, `"CSRFToken":`)) {
				t.Errorf("%s:%d: render/renderRecords already set TestMode and CSRFToken", f, i+1)
			}
		}
	}

	legacy := regexp.MustCompile(`\b(partPageBase|partTabPage|partTabGate|partForMutation|requireTab|finishPartLoad)\b`)
	for _, f := range sources {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		for i, line := range strings.Split(read(f), "\n") {
			if m := legacy.FindString(line); m != "" {
				t.Errorf("%s:%d: %s was replaced by partTab/partForWrite", f, i+1, m)
			}
		}
	}

	if !strings.Contains(read("render.go"), "func (h *Handler) render(w http.ResponseWriter, r *http.Request, page string, data map[string]any)") {
		t.Error("render must take data map[string]any")
	}
}
