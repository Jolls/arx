package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The parts domain uses the #510 request helpers: no hand-parsed path ids, no redundant
// TestMode keys, and the replaced part-page helpers are gone.
func TestPartsDomain_NoLegacyRequestBoilerplate(t *testing.T) {
	read := func(f string) string {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, f := range []string{"parts.go", "lot.go", "mfg_parts.go", "unit.go", "sourcing.go", "rfq_bom.go", "build.go", "inventory.go"} {
		for i, line := range strings.Split(read(f), "\n") {
			if strings.Contains(line, "strconv.Atoi(r.PathValue(") {
				t.Errorf("%s:%d: parse path ids with pathID/pathIDJSON", f, i+1)
			}
			if strings.Contains(line, `"TestMode":`) {
				t.Errorf("%s:%d: render already sets TestMode", f, i+1)
			}
		}
	}

	contacts := read("contacts.go")
	start := strings.Index(contacts, "func (h *Handler) APISupplierContacts")
	if start < 0 {
		t.Fatal("APISupplierContacts not found in contacts.go")
	}
	body := contacts[start:]
	if end := strings.Index(body[1:], "\nfunc "); end >= 0 {
		body = body[:end+1]
	}
	if strings.Contains(body, "strconv.Atoi(r.PathValue(") {
		t.Error("APISupplierContacts: parse the id with pathIDJSON")
	}

	legacy := regexp.MustCompile(`\b(partPageBase|partTabPage|partTabGate|partForMutation|requireTab|finishPartLoad)\b`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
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
