package main

import (
	"io/fs"
	"strings"
	"testing"
	"time"

	"arx/internal/attachments"
	"arx/internal/parts"
	"arx/internal/purchasing"
)

// Attachment-link ladder (#517, F2#1): every page renders an attachment
// file_name through attachHref + the attachment_anchor partial, with one rule
// for titles, the folder prefix and how each kind opens.

// attachKinds is one attachment file_name per kind the ladder distinguishes.
var attachKinds = map[string]string{
	"http":  "https://example.com/spec",
	"dir":   "LOCAL:Drawings/ASM/",
	"pdf":   "LOCAL:Drawings/ASM-1001.pdf",
	"image": "LOCAL:Photos/board.png",
	"other": "LOCAL:Drawings/ASM-1001.step",
	"abs":   "C:/Docs/spec.txt",
	"text":  "see binder",
}

func TestAttachHref(t *testing.T) {
	for _, c := range []struct {
		kind, scope string
		want        attachTarget
	}{
		{"http", "part", attachTarget{Kind: "http", Href: "https://example.com/spec", Label: "https://example.com/spec", Title: "https://example.com/spec", NewTab: true}},
		{"dir", "part", attachTarget{Kind: "dir", Href: "/local-dir/Drawings/ASM", Label: "Drawings/ASM/", Title: "Open folder"}},
		{"dir", "supplier", attachTarget{Kind: "dir", Href: "/supplier-local-dir/Drawings/ASM", Label: "Drawings/ASM/", Title: "Open folder"}},
		{"pdf", "part", attachTarget{Kind: "file", Href: "/local/Drawings/ASM-1001.pdf", Label: "ASM-1001.pdf", Title: "ASM-1001.pdf", NewTab: true}},
		{"pdf", "supplier", attachTarget{Kind: "file", Href: "/supplier-local/Drawings/ASM-1001.pdf", Label: "ASM-1001.pdf", Title: "ASM-1001.pdf", NewTab: true}},
		{"image", "part", attachTarget{Kind: "file", Href: "/local/Photos/board.png", Label: "board.png", Title: "board.png", NewTab: true}},
		{"other", "part", attachTarget{Kind: "file", Href: "/local/Drawings/ASM-1001.step", Label: "ASM-1001.step", Title: "ASM-1001.step", Download: "ASM-1001.step"}},
		{"other", "supplier", attachTarget{Kind: "file", Href: "/supplier-local/Drawings/ASM-1001.step", Label: "ASM-1001.step", Title: "ASM-1001.step", Download: "ASM-1001.step"}},
		{"abs", "part", attachTarget{Kind: "abs", Label: "C:/Docs/spec.txt", Title: "C:/Docs/spec.txt"}},
		{"text", "supplier", attachTarget{Kind: "text", Label: "see binder", Title: "see binder"}},
	} {
		if got := attachHref(attachKinds[c.kind], c.scope); got != c.want {
			t.Errorf("attachHref(%s, %s) = %+v, want %+v", c.kind, c.scope, got, c.want)
		}
	}
	if got, want := attachHref(attachKinds["pdf"], ""), attachHref(attachKinds["pdf"], "part"); got != want {
		t.Errorf("unknown scope = %+v, want the part scope %+v", got, want)
	}
}

// wantAnchor is the anchor every call site renders for a link kind under the
// one rule; label and class are the call site's.
func wantAnchor(kind, scope, label, class string) string {
	tg := attachHref(attachKinds[kind], scope)
	if label == "" {
		label = tg.Label
	}
	if kind == "dir" {
		label = "&#128193; " + label
	}
	a := `<a href="` + tg.Href + `"`
	if class != "" {
		a += ` class="` + class + `"`
	}
	if tg.NewTab {
		a += ` target="_blank"`
	}
	if kind == "http" {
		a += ` rel="noopener noreferrer"`
	}
	if tg.Download != "" {
		a += ` download="` + tg.Download + `"`
	}
	return a + ` title="` + tg.Title + `">` + label + `</a>`
}

// attachSite renders one page or partial around a single attachment file_name.
type attachSite struct {
	scope, label, class string
	textOnly            bool // abs/text show the label instead of the path (PO line)
	render              func(t *testing.T, file string) string
}

func renderPageContent(t *testing.T, page string, data map[string]any) string {
	t.Helper()
	tmpls, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	data["UserLoc"] = time.UTC
	return renderToString(t, tmpls["layout:"+page], "content", coreLayoutFakeData(data))
}

var attachSites = map[string]attachSite{
	"attachment_link": {scope: "part", render: func(t *testing.T, f string) string {
		return renderToString(t, partialsOnly(t), "attachment_link", f)
	}},
	"part_status_bar": {scope: "part", label: "Drawing", class: "part-status-value d-block text-truncate", render: func(t *testing.T, f string) string {
		return renderToString(t, partialsOnly(t), "part_status_bar", map[string]any{
			"Part": parts.Part{ID: 7}, "PrimaryAtt": &parts.Attachment{FileName: f, Category: "Drawing"}})
	}},
	"part_detail": {scope: "part", render: func(t *testing.T, f string) string {
		return renderPageContent(t, "parts/part_detail.html", map[string]any{
			"Part": parts.Part{ID: 7}, "PrimaryAtt": &parts.Attachment{FileName: f}})
	}},
	"part_detail_top": {scope: "part", render: func(t *testing.T, f string) string {
		return renderPageContent(t, "parts/part_detail.html", map[string]any{
			"Part": parts.Part{ID: 7}, "TopAtts": []parts.Attachment{{FileName: f}}})
	}},
	"attachment_where_used": {scope: "part", render: func(t *testing.T, f string) string {
		return renderPageContent(t, "parts/attachment_where_used.html", map[string]any{"FileLink": f})
	}},
	"po_detail": {scope: "part", label: "VPN-9", textOnly: true, render: func(t *testing.T, f string) string {
		one := 1
		return renderPageContent(t, "pos/po_detail.html", map[string]any{
			"PO":      purchasing.PO{Number: "P1", Status: "open"},
			"POItems": []purchasing.POLine{{AttID: &one, AttFileName: f, VendorPartNumber: "VPN-9"}}})
	}},
	"supplier_detail": {scope: "supplier", label: "Quote", render: func(t *testing.T, f string) string {
		return renderPageContent(t, "suppliers/supplier_detail.html", map[string]any{
			"Supplier": purchasing.Supplier{ID: 7}, "PrimaryAtt": map[string]any{"FilePath": f, "Notes": "Quote"}})
	}},
	"supplier_attachments": {scope: "supplier", render: func(t *testing.T, f string) string {
		return renderPageContent(t, "suppliers/supplier_attachments.html", map[string]any{
			"Supplier": purchasing.Supplier{ID: 7}, "Attachments": []map[string]any{{"FilePath": f, "SupplierAttachmentID": 1}}})
	}},
	"popout": {scope: "part", render: func(t *testing.T, f string) string {
		return execPopoutAny(t, "popout_part_attachments", []attachments.PartAttachment{{FileName: f, Category: "Drawing"}})
	}},
}

// Characterization: the href per scope and each page's own label survive the
// change (#517). Passes before and after.
func TestAttachSites_HrefAndLabel(t *testing.T) {
	for name, s := range attachSites {
		for _, kind := range []string{"http", "dir", "pdf", "other"} {
			out := s.render(t, attachKinds[kind])
			href := map[string]map[string]string{
				"part":     {"http": "https://example.com/spec", "dir": "/local-dir/Drawings/ASM", "pdf": "/local/Drawings/ASM-1001.pdf", "other": "/local/Drawings/ASM-1001.step"},
				"supplier": {"http": "https://example.com/spec", "dir": "/supplier-local-dir/Drawings/ASM", "pdf": "/supplier-local/Drawings/ASM-1001.pdf", "other": "/supplier-local/Drawings/ASM-1001.step"},
			}[s.scope][kind]
			if !strings.Contains(out, `href="`+href+`"`) {
				t.Errorf("%s/%s: missing href %q", name, kind, href)
			}
			if s.label != "" && !strings.Contains(out, ">"+s.label+"<") && !strings.Contains(out, " "+s.label+"<") {
				t.Errorf("%s/%s: missing label %q", name, kind, s.label)
			}
			if s.class != "" && !strings.Contains(out, `class="`+s.class+`"`) {
				t.Errorf("%s/%s: missing class %q", name, kind, s.class)
			}
		}
	}
}

// Every site renders each link kind as the one-rule anchor (#517 decisions:
// PDFs and images open in a tab, other files download, folders get the
// prefix, "Open folder" title and displayLink text, abs paths the copy button).
func TestAttachSites_OneRule(t *testing.T) {
	for name, s := range attachSites {
		for _, kind := range []string{"http", "dir", "pdf", "image", "other"} {
			out := spaceRe.ReplaceAllString(s.render(t, attachKinds[kind]), " ")
			want := wantAnchor(kind, s.scope, s.label, s.class)
			if name == "popout" && kind == "dir" {
				want = strings.Replace(want, `" title=`, `" target="_blank" title=`, 1)
			}
			if !strings.Contains(out, want) {
				t.Errorf("%s/%s: missing %s", name, kind, want)
			}
		}
		abs := s.render(t, attachKinds["abs"])
		if hasCopy := strings.Contains(abs, `data-copy="C:/Docs/spec.txt"`); hasCopy == s.textOnly {
			t.Errorf("%s/abs: copy button = %v, want %v", name, hasCopy, !s.textOnly)
		}
		if s.textOnly && !strings.Contains(s.render(t, attachKinds["text"]), s.label) {
			t.Errorf("%s/text: missing label %q", name, s.label)
		}
	}
	if out := renderToString(t, partialsOnly(t), "attachment_link", attachKinds["image"]); !strings.Contains(out, "img-hover-wrap") {
		t.Error("attachment_link lost the image hover preview")
	}
}

// No template hand-writes the ladder: the only isLocalDir left picks an icon in
// part_detail's attachment card, which is not a link.
func TestNoHandWrittenAttachmentLadder(t *testing.T) {
	err := fs.WalkDir(templatesFS, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		for i, line := range strings.Split(readTemplate(t, p), "\n") {
			if strings.Contains(line, "isLocalDir") && !strings.Contains(line, `<i class="bi`) {
				t.Errorf("%s:%d hand-writes the attachment-link ladder: %s", p, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
