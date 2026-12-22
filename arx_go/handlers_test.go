package main

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestFormatDate(t *testing.T) {
	d := time.Date(2024, 3, 5, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		input *time.Time
		want  string
	}{
		{&d, "2024-03-05"},
		{nil, "N/A"},
	}
	for _, c := range cases {
		if got := formatDate(c.input); got != c.want {
			t.Errorf("formatDate(%v) = %q, want %q", c.input, got, c.want)
		}
	}
}

func TestValidResultType(t *testing.T) {
	cases := []struct {
		rt   string
		want bool
	}{
		{"list", true},
		{"single", true},
		{"multi", true},
		{"", false},
		{"List", false},
		{"bogus", false},
	}
	for _, c := range cases {
		if got := validResultType(c.rt); got != c.want {
			t.Errorf("validResultType(%q) = %v, want %v", c.rt, got, c.want)
		}
	}
}

func TestAccentThemeClass(t *testing.T) {
	cases := []struct {
		accentColor string
		noUser      bool
		want        string
	}{
		{accentColor: "blue", want: "theme-blue"},
		{accentColor: "indigo", want: "theme-indigo"},
		{accentColor: "teal", want: "theme-teal"},
		{accentColor: "green", want: "theme-green"},
		{accentColor: "slate", want: "theme-slate"},
		{accentColor: "", want: "theme-blue"},
		{accentColor: "not-a-real-theme", want: "theme-blue"},
		{noUser: true, want: "theme-blue"},
	}
	h := &Handler{}
	for _, c := range cases {
		req, _ := http.NewRequest("GET", "/", nil)
		if !c.noUser {
			ctx := context.WithValue(req.Context(), ctxUserKey, &User{AccentColor: c.accentColor})
			req = req.WithContext(ctx)
		}
		if got := h.accentThemeClass(req); got != c.want {
			t.Errorf("accentThemeClass() with accentColor=%q noUser=%v = %q, want %q", c.accentColor, c.noUser, got, c.want)
		}
	}
}

func TestFormatFileSize(t *testing.T) {
	cases := []struct {
		input int64
		want  string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1023, "1023 B"},
		{1024, "1.0 KB"},
		{1536, "1.5 KB"},
		{1_048_575, "1024.0 KB"},
		{1_048_576, "1.0 MB"},
		{5_242_880, "5.0 MB"},
	}
	for _, c := range cases {
		if got := formatFileSize(c.input); got != c.want {
			t.Errorf("formatFileSize(%d) = %q, want %q", c.input, got, c.want)
		}
	}
}

func TestAttachLabel(t *testing.T) {
	cases := []struct {
		filename, category, want string
	}{
		{"foo/bar/doc.pdf", "Drawing", "Drawing"}, // category wins
		{"foo/bar/doc.pdf", "", "doc.pdf"},        // no category → basename
		{"foo\\bar\\doc.pdf", "", "doc.pdf"},      // backslash path
		{"doc.pdf", "", "doc.pdf"},                // no directory
	}
	for _, c := range cases {
		if got := attachLabel(c.filename, c.category); got != c.want {
			t.Errorf("attachLabel(%q, %q) = %q, want %q", c.filename, c.category, got, c.want)
		}
	}
}

func TestResourceBase(t *testing.T) {
	cases := []struct {
		input, want string
	}{
		{"/part/42/bom", "/part/42"},
		{"/part/42/bom/edit", "/part/42"}, // deeper path truncated to 3 segments
		{"/part/42", "/part/42"},          // exactly 3 segments — unchanged
		{"/part/42/", "/part/42"},         // trailing slash stripped
		{"/supplier/7", "/supplier/7"},
		{"/po", "/po"}, // short path returned as-is
	}
	for _, c := range cases {
		if got := resourceBase(c.input); got != c.want {
			t.Errorf("resourceBase(%q) = %q, want %q", c.input, got, c.want)
		}
	}
}
