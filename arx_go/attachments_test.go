package main

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Names reach these helpers from form fields and stored file_name values, so
// one that resolves outside root must be refused before touching the disk.
// The writer half lives in docfiles.TestCopyInto_RejectsEscapingNames (#519).
func TestDocControlRejectsEscapingNames(t *testing.T) {
	outside := t.TempDir()
	root := filepath.Join(outside, "root")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	notInUse := func(context.Context, string, int) (bool, error) { return false, nil }

	for _, name := range []string{"../victim.txt", "sub/../../victim.txt", victim} {
		if err := deleteAttachmentFileIfUnshared(context.Background(), notInUse, 0, "LOCAL:"+name, root, name); err == nil {
			t.Errorf("delete %q: want error, got nil", name)
		}
		if _, err := os.Stat(victim); err != nil {
			t.Fatalf("delete %q removed a file outside root: %v", name, err)
		}
	}
}

// An unconfigured (empty) root must not resolve names against the working
// directory (#572).
func TestDeleteAttachmentFileRefusesEmptyRoot(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("victim.txt", []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	notInUse := func(context.Context, string, int) (bool, error) { return false, nil }
	if err := deleteAttachmentFileIfUnshared(context.Background(), notInUse, 0, "LOCAL:victim.txt", "", "victim.txt"); err != nil {
		t.Errorf("delete with empty root: %v, want nil (nothing to remove)", err)
	}
	if _, err := os.Stat("victim.txt"); err != nil {
		t.Fatalf("delete with empty root removed a file in the working directory: %v", err)
	}
}

func TestAttachmentUploads(t *testing.T) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("upload_file", "test.pdf")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write([]byte("data"))
	mw.Close()

	req := httptest.NewRequest("POST", "/", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if err := req.ParseMultipartForm(10 << 20); err != nil {
		t.Fatal(err)
	}
	ups := attachmentUploads(req, "upload_file")
	if len(ups) != 1 || ups[0].Filename != "test.pdf" {
		t.Fatalf("attachmentUploads = %v, want one file named test.pdf", ups)
	}

	if ups := attachmentUploads(req, "other_field"); len(ups) != 0 {
		t.Fatalf("attachmentUploads for missing field = %v, want empty", ups)
	}

	// non-multipart POST: r.MultipartForm is nil
	plainReq := httptest.NewRequest("POST", "/", strings.NewReader("a=b"))
	plainReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if ups := attachmentUploads(plainReq, "upload_file"); ups != nil {
		t.Fatalf("attachmentUploads for non-multipart request = %v, want nil", ups)
	}
}

// A symlinked directory inside the root that points outside it must not be
// deleted through (#117). The writer half lives in docfiles.TestWriters_SymlinkEscape (#519).
func TestDocControlHelpers_SymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}

	inUse := func(context.Context, string, int) (bool, error) { return false, nil }
	if err := deleteAttachmentFileIfUnshared(context.Background(), inUse, 0, "LOCAL:link/victim.txt", root, "link/victim.txt"); err == nil {
		t.Error("deleteAttachmentFileIfUnshared through symlink dir = nil, want error")
	}
	if b, err := os.ReadFile(victim); err != nil || string(b) != "keep" {
		t.Errorf("victim file changed: %q, %v", b, err)
	}
}

// A batch resume posts the staging directory back, and a rejected one is left alone while an
// accepted one is read and later removed: only this part's own directory directly in TEMP passes (#70).
func TestIsBatchTempDir(t *testing.T) {
	mk := func(parent, pattern, partID string) string {
		t.Helper()
		dir, err := os.MkdirTemp(parent, pattern)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		if partID != "" {
			if err := os.WriteFile(filepath.Join(dir, batchPartIDMarker), []byte(partID), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	own := mk("", batchDirPrefix, "7")
	for _, c := range []struct {
		name, dir string
		want      bool
	}{
		{"own", own, true},
		{"another part's", mk("", batchDirPrefix, "8"), false},
		{"no marker", mk("", batchDirPrefix, ""), false},
		{"without the prefix", mk("", "other-", "7"), false},
		{"nested below TEMP", mk(own, batchDirPrefix, "7"), false},
		{"missing", own + "-gone", false},
	} {
		if got := isBatchTempDir(c.dir, 7); got != c.want {
			t.Errorf("%s: isBatchTempDir(%q) = %v, want %v", c.name, c.dir, got, c.want)
		}
	}
}
