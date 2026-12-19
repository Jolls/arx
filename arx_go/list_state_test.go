package main

import (
	"regexp"
	"strings"
	"testing"
)

// List view state lives only in the URL query (#517, F1#14): no sessionStorage copy.
func TestListStateURLOnly(t *testing.T) {
	src := readStatic(t, "static/shared/app.js")
	if strings.Contains(src, "sessionStorage") {
		t.Error("app.js still uses sessionStorage")
	}
	for _, re := range []string{`\bsaveFilterState\(`, `\brestoreFilterState\(`} {
		if regexp.MustCompile(re).MatchString(src) {
			t.Errorf("app.js still has %s", re)
		}
	}
	for _, w := range []string{"saveFilterStateToURL(", "restoreFilterStateFromURL("} {
		if !strings.Contains(src, w) {
			t.Errorf("app.js lost %s", w)
		}
	}
}
