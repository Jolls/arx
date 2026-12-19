package main

import (
	"strings"
	"testing"
)

// sharedJSFiles is the former shared/app.js, split per feature (#562), in layout load order.
var sharedJSFiles = []string{"static/shared/app.js", "static/shared/list.js", "static/shared/columns.js",
	"static/shared/popout.js", "static/shared/section-tabs.js", "static/shared/scroll-regions.js",
	"static/shared/detail-tabs.js", "static/shared/img-hover.js", "static/reports/dashboard.js"}

// readAllSharedJS concatenates sharedJSFiles, for "this string is nowhere in the old app.js" checks.
func readAllSharedJS(t *testing.T) string {
	t.Helper()
	var parts []string
	for _, p := range sharedJSFiles {
		parts = append(parts, readStatic(t, p))
	}
	return strings.Join(parts, "\n;\n")
}

// TestPopoutJS_CachesByURL pins the per-URL popout cache the TTL change builds on (#386).
func TestPopoutJS_CachesByURL(t *testing.T) {
	src := readStatic(t, "static/shared/popout.js")
	for _, want := range []string{"cache[url] !== undefined", "cache[url] ="} {
		if !strings.Contains(src, want) {
			t.Errorf("popout.js cache: missing %q", want)
		}
	}
}

// TestPopoutJS_CacheHasTTL: stock and PO status go stale, so cached popouts expire (#386).
func TestPopoutJS_CacheHasTTL(t *testing.T) {
	src := readStatic(t, "static/shared/popout.js")
	for _, want := range []string{"TTL_MS = 45000", "Date.now() - cache[url].at < TTL_MS"} {
		if !strings.Contains(src, want) {
			t.Errorf("popout.js cache: missing %q", want)
		}
	}
}

// The parts-grid Below Min badge sits in a single-quoted string inside a template literal, so
// its popout URL must be concatenated; ${r.id} there is sent literally and 404s (#386).
func TestPopoutJS_GridBelowMinURLInterpolated(t *testing.T) {
	if !strings.Contains(readStatic(t, "static/shared/list.js"), `data-popout-url="/popout/part/' + r.id + '/below-min"`) {
		t.Error("grid Below Min badge popout URL is not concatenated with r.id")
	}
}
