package main

import (
	"regexp"
	"strings"
	"testing"
)

// List view state lives only in the URL query (#517, F1#14): no sessionStorage copy.
func TestListStateURLOnly(t *testing.T) {
	src := readAllSharedJS(t)
	if strings.Contains(src, "sessionStorage") {
		t.Error("shared JS still uses sessionStorage")
	}
	for _, re := range []string{`\bsaveFilterState\(`, `\brestoreFilterState\(`} {
		if regexp.MustCompile(re).MatchString(src) {
			t.Errorf("shared JS still has %s", re)
		}
	}
	for _, w := range []string{"saveFilterStateToURL(", "restoreFilterStateFromURL("} {
		if !strings.Contains(src, w) {
			t.Errorf("shared JS lost %s", w)
		}
	}
}
