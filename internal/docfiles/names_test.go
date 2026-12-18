package docfiles

import (
	"regexp"
	"testing"
)

func TestBuildAttachmentFileName(t *testing.T) {
	cases := []struct {
		partNumber, rev, description, category, ext string
		want                                        string
	}{
		{"1234-567", "B", "Widget Bracket", "Drawing", ".pdf", "1234-567 B Widget Bracket Drawing.pdf"},
		{"1234-567", "", "Widget", "Drawing", ".pdf", "1234-567 Widget Drawing.pdf"},
		{"1234-567", "", "", "", ".pdf", "1234-567.pdf"},
		{"1234-567", "B", "", "", ".pdf", "1234-567 B.pdf"},
		// whitespace-only fields are treated as blank
		{"1234-567", "", "   ", "  ", ".pdf", "1234-567.pdf"},
		// description longer than descriptionMaxLen (20) is truncated, trailing space trimmed
		{"1234-567", "B", "This is a very long part description here", "Drawing", ".pdf", "1234-567 B This is a very long Drawing.pdf"},
		// illegal filesystem characters are replaced with '-'
		{"AB/CD", "R?2", "Ti:tle", "Spec\\1", ".dwg", "AB-CD R-2 Ti-tle Spec-1.dwg"},
	}
	for _, c := range cases {
		got := BuildAttachmentFileName(c.partNumber, c.rev, c.description, c.category, c.ext)
		if got != c.want {
			t.Errorf("BuildAttachmentFileName(%q,%q,%q,%q,%q) = %q, want %q",
				c.partNumber, c.rev, c.description, c.category, c.ext, got, c.want)
		}
	}
}

func TestBuildResultImageName(t *testing.T) {
	re := regexp.MustCompile(`^SN123_rID45_tID6_\d{8}_\d{6}\.png$`)
	got := BuildResultImageName("123", 45, 6, ".png")
	if !re.MatchString(got) {
		t.Errorf("BuildResultImageName(...) = %q, want to match %s", got, re.String())
	}

	// illegal filesystem characters in the serial are sanitized
	got = BuildResultImageName("AB/CD", 1, 2, ".jpg")
	if !regexp.MustCompile(`^SNAB-CD_rID1_tID2_\d{8}_\d{6}\.jpg$`).MatchString(got) {
		t.Errorf("BuildResultImageName with illegal serial chars = %q, want sanitized", got)
	}
}
