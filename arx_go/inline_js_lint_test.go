package main

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// noInlineJSDirs are the template folders whose page scripts all live in static files (#571).
var noInlineJSDirs = []string{"parts", "pos", "records", "settings", "suppliers"}

// TestTemplatesNoInlineJS: no inline on*= handlers and no executable inline <script>; only
// src scripts and application/json page data (docs/conventions.md, #516).
func TestTemplatesNoInlineJS(t *testing.T) {
	handler := regexp.MustCompile(`(?i)\son[a-z]+\s*=`)
	scriptTag := regexp.MustCompile(`(?i)<script(\s[^>]*)?>`)
	for _, dir := range noInlineJSDirs {
		files, err := fs.Glob(templatesFS, "templates/"+dir+"/*.html")
		if err != nil || len(files) == 0 {
			t.Fatalf("templates/%s: %d files, %v", dir, len(files), err)
		}
		for _, f := range files {
			src := readTemplate(t, f)
			for _, m := range handler.FindAllString(src, -1) {
				t.Errorf("%s: inline handler %q", f, strings.TrimSpace(m))
			}
			for _, tag := range scriptTag.FindAllString(src, -1) {
				if !strings.Contains(tag, " src=") && !strings.Contains(tag, `type="application/json"`) {
					t.Errorf("%s: inline %s", f, tag)
				}
			}
		}
	}
}
