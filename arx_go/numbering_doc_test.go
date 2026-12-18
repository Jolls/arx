package main

import (
	"strings"
	"testing"

	"arx/internal/attachments"
)

func TestAttachmentLinkTemplate_ByKind(t *testing.T) {
	m, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ file, want string }{
		"url":     {"https://x.test/a.pdf", `href="https://x.test/a.pdf" target="_blank"`},
		"pdf":     {"LOCAL:a.pdf", `href="/local/a.pdf" target="_blank"`},
		"other":   {"LOCAL:a.step", `download="a.step"`},
		"image":   {"LOCAL:a.png", "img-hover-wrap"},
		"dir":     {"LOCAL:dir/", `href="/local-dir/`},
		"abspath": {`C:\x\a.pdf`, `data-copy="C:\x\a.pdf"`},
	} {
		var sb strings.Builder
		if err := m["layout:parts/part_attachments.html"].ExecuteTemplate(&sb, "attachment_link", c.file); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		requireAll(t, name, sb.String(), []string{c.want}, nil)
	}
}

func TestPopoutPartAttachmentsFragment(t *testing.T) {
	out := execPopoutAny(t, "popout_part_attachments", []attachments.PartAttachment{
		{FileName: "https://x.test/a.pdf", Category: "Datasheet", PartRevision: "A"},
		{FileName: "LOCAL:b.pdf", Category: "COA"},
	})
	requireAll(t, "attachments", out, []string{`href="https://x.test/a.pdf"`, `href="/local/b.pdf"`, "Datasheet rev A", "COA"}, []string{"COA rev"})
	if strings.Index(out, "a.pdf") > strings.Index(out, "b.pdf") {
		t.Errorf("order not preserved\n%s", out)
	}
	requireAll(t, "none", execPopoutAny(t, "popout_part_attachments", []attachments.PartAttachment(nil)), []string{"No attachments."}, nil)
}

// execPopoutAny is execPopout for fragments whose pipeline is not a map.
func execPopoutAny(t *testing.T, tmpl string, data any) string {
	t.Helper()
	m, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	if err := m["popouts"].ExecuteTemplate(&sb, tmpl, data); err != nil {
		t.Fatalf("%s: %v", tmpl, err)
	}
	return sb.String()
}

// The lazy image preview is never wired for fetched HTML, so the popup links images plainly.
func TestPopoutPartAttachments_ImageIsPlainLink(t *testing.T) {
	out := execPopoutAny(t, "popout_part_attachments", []attachments.PartAttachment{{FileName: "LOCAL:chart.png"}})
	requireAll(t, "image", out, []string{`href="/local/chart.png" target="_blank"`}, []string{"img-hover", "<img"})
}

// A same-tab folder link would navigate away from a half-filled New Part form.
func TestPopoutPartAttachments_FolderOpensNewTab(t *testing.T) {
	out := execPopoutAny(t, "popout_part_attachments", []attachments.PartAttachment{{FileName: "LOCAL:procedures/"}})
	requireAll(t, "folder", out, []string{`href="/local-dir/`, `target="_blank"`}, nil)
}
