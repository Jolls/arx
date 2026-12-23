package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	arxbase "arx/internal/config"
	"arx/internal/docfiles"
)

func attachHandler(imageRoot, docRoot string) *Handler {
	h := &Handler{}
	h.state.Store(&runtimeState{cfg: &arxbase.Config{ImageRoot: imageRoot, DocControlRoot: docRoot}})
	return h
}

func linkExistingReq(name string) *http.Request {
	body := url.Values{"link_existing": {"1"}, "link_name": {name}}.Encode()
	r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

// assertNoFiles fails if dir holds any entry other than those in keep.
func assertNoFiles(t *testing.T, dir string, keep ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !slices.Contains(keep, e.Name()) {
			t.Errorf("unexpected entry %q in %s", e.Name(), dir)
		}
	}
}

// Characterization (#554): the write folder is IMAGE_ROOT/<SanitizeFileNamePart(pn)>,
// the same name the imageURL/sanitizedPartNumber template funcs use for display.
func TestSaveAttachResultFile_WritesIntoSanitizedFolder(t *testing.T) {
	for _, pn := range []string{"AB/12:3", "PN-100"} {
		t.Run(pn, func(t *testing.T) {
			root := t.TempDir()
			h := attachHandler(root, "")
			name, err := h.saveAttachResultFile(pn, "S1", 7, 9, ".png", []byte("x"), "image")
			status, msg := attachErrParts(err)
			if status != 0 || msg != "" {
				t.Fatalf("status=%d msg=%q, want 0/\"\"", status, msg)
			}
			got, err := os.ReadFile(filepath.Join(root, docfiles.SanitizeFileNamePart(pn), name))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != "x" {
				t.Errorf("contents = %q, want %q", got, "x")
			}
		})
	}
}

// Red (#554): a part number that sanitizes to "", "." or ".." (or, on Windows,
// a trailing-dot name that normalizes to root) must not write into IMAGE_ROOT
// itself or its parent.
func TestSaveAttachResultFile_RejectsEscapingPartNumber(t *testing.T) {
	pns := []string{"..", ".", "", " "}
	if runtime.GOOS == "windows" {
		pns = append(pns, "...", ". .")
	}
	for _, pn := range pns {
		t.Run(pn, func(t *testing.T) {
			parent := t.TempDir()
			root := filepath.Join(parent, "images")
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
			h := attachHandler(root, "")
			_, err := h.saveAttachResultFile(pn, "S1", 7, 9, ".png", []byte("x"), "image")
			status, msg := attachErrParts(err)
			if status != http.StatusBadRequest || msg != "Part number can't be used as an image folder name" {
				t.Errorf("status=%d msg=%q, want 400 + folder-name error", status, msg)
			}
			assertNoFiles(t, parent, "images")
			assertNoFiles(t, root)
		})
	}
}

// An unreachable IMAGE_ROOT is reported as an IO error, not a bad part number (#554).
func TestSaveAttachResultFile_UnreachableRoot(t *testing.T) {
	h := attachHandler(filepath.Join(t.TempDir(), "missing"), "")
	_, err := h.saveAttachResultFile("..", "S1", 7, 9, ".png", []byte("x"), "image")
	status, msg := attachErrParts(err)
	if status != http.StatusInternalServerError || msg != "Error opening image folder: the file or folder was not found" {
		t.Errorf("status=%d msg=%q, want 500 + opening-folder error", status, msg)
	}
}

// Red (#554): a part folder that is a symlink pointing outside IMAGE_ROOT is refused.
func TestSaveAttachResultFile_RejectsSymlinkedFolder(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "PN")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	h := attachHandler(root, "")
	_, err := h.saveAttachResultFile("PN", "S1", 7, 9, ".png", []byte("x"), "image")
	status, _ := attachErrParts(err)
	if status != http.StatusBadRequest {
		t.Errorf("status=%d, want 400", status)
	}
	assertNoFiles(t, outside)
}

const linkMissingMsg = "That file no longer exists in Doc Control."

func TestResolveAttachmentFileInput_LinkExisting(t *testing.T) {
	for _, c := range []struct {
		name, linkName, wantFile, wantErr string
	}{
		// Characterization (#554).
		{"Normal", "spec.pdf", "LOCAL:spec.pdf", ""},
		{"Missing", "nope.pdf", "", linkMissingMsg},
		{"DotDotBase", `..\..\evil.txt`, "", linkMissingMsg},
		// Red (#554): "." names the Doc Control root folder itself.
		{"Dot", ".", "", linkMissingMsg},
		{"TrailingDots", "...", "", linkMissingMsg},
	} {
		t.Run(c.name, func(t *testing.T) {
			docRoot := t.TempDir()
			if err := os.WriteFile(filepath.Join(docRoot, "spec.pdf"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			h := attachHandler("", docRoot)
			got := h.resolveAttachmentFileInput(context.Background(), linkExistingReq(c.linkName), 0, "A", "Datasheet", "", "", nil, true)
			if got.FileName != c.wantFile || got.ErrMsg != c.wantErr {
				t.Errorf("got FileName=%q ErrMsg=%q, want %q/%q", got.FileName, got.ErrMsg, c.wantFile, c.wantErr)
			}
		})
	}
}

// Red (#554): a Doc Control entry that symlinks outside the root is not linkable.
func TestResolveAttachmentFileInput_LinkExisting_SymlinkEscape(t *testing.T) {
	docRoot, outside := t.TempDir(), t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(docRoot, "secret.txt")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	h := attachHandler("", docRoot)
	got := h.resolveAttachmentFileInput(context.Background(), linkExistingReq("secret.txt"), 0, "A", "Datasheet", "", "", nil, true)
	if got.FileName != "" || got.ErrMsg != linkMissingMsg {
		t.Errorf("got FileName=%q ErrMsg=%q, want \"\"/%q", got.FileName, got.ErrMsg, linkMissingMsg)
	}
}

// attachErrParts splits saveAttachResultFile's error into the status and
// message its JSON response uses (0 and "" for nil).
func attachErrParts(err error) (int, string) {
	if err == nil {
		return 0, ""
	}
	e, ok := errors.AsType[*statusErr](err)
	if !ok {
		return -1, err.Error()
	}
	msg, _ := splitErr(err)
	return e.Code, msg
}
