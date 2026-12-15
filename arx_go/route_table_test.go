package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuildRouter_RouteTableGolden pins buildRouter's full route table
// (method + pattern, in registration order) against testdata/route_table.golden,
// so a dropped, duplicated or re-methoded route shows up in review (#508).
// Adding or removing a route is intentional: regenerate with UPDATE_GOLDEN=1.
func TestBuildRouter_RouteTableGolden(t *testing.T) {
	_, routes := buildRouter(testHandlerWithDB())
	var b strings.Builder
	for _, rt := range routes {
		b.WriteString(rt.method + " " + rt.pattern + "\n")
	}
	got := b.String()

	path := filepath.Join("testdata", "route_table.golden")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with UPDATE_GOLDEN=1 to create): %v", err)
	}
	if string(want) != got {
		t.Errorf("route table changed; diff testdata/route_table.golden against:\n%s", got)
	}
}
