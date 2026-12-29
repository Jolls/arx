package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Handlers use the request helpers (#510, #531): no hand-parsed path ids and no redundant
// TestMode keys.
func TestNoLegacyRequestBoilerplate(t *testing.T) {
	read := func(f string) string {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// Renderers that do not set TestMode themselves: the map literal opened on the call line keeps the key.
	keepKeys := regexp.MustCompile(`h\.(renderLogin|renderPrint)\(.*\{\s*$`)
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
			if !inAllowed && strings.Contains(line, `"TestMode":`) {
				t.Errorf("%s:%d: render already sets TestMode", f, i+1)
			}
		}
	}

	if !strings.Contains(read("render.go"), "func (h *Handler) render(w http.ResponseWriter, r *http.Request, page string, data map[string]any)") {
		t.Error("render must take data map[string]any")
	}
}
