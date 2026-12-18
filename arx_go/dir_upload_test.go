package main

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

// Folder-listing uploads (handleDirUpload, #507).

func dirUploadRequest(t *testing.T, name, content string) *http.Request {
	t.Helper()
	return dirUploadRequestTo(t, "/upload", name, content)
}

// dirUploadRequestTo builds a multipart POST to target carrying one "upload" file.
func dirUploadRequestTo(t *testing.T, target, name, content string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("upload", name)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(fw, content)
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, target, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestHandleDirUpload_SavesAndRedirects(t *testing.T) {
	dir := t.TempDir()
	rec := httptest.NewRecorder()
	(&Handler{}).handleDirUpload(rec, dirUploadRequest(t, "a.txt", "hi"), dir, "/back")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/back" {
		t.Fatalf("status %d Location %q, want 302 /back", rec.Code, rec.Header().Get("Location"))
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "hi" {
		t.Errorf("a.txt = %q, want hi", b)
	}
}

func TestHandleDirUpload_ExistingName409(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("old"), 0644)
	rec := httptest.NewRecorder()
	(&Handler{}).handleDirUpload(rec, dirUploadRequest(t, "a.txt", "new"), dir, "/back")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "already exists") {
		t.Fatalf("status %d body %q, want 409 already exists", rec.Code, rec.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "old" {
		t.Errorf("a.txt = %q, want old", b)
	}
}

func TestSaveDirUpload_CopyFailureLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	rec := httptest.NewRecorder()
	if saveDirUpload(rec, dir, "p.pdf", iotest.ErrReader(io.ErrUnexpectedEOF)) || rec.Code != http.StatusInternalServerError {
		t.Fatalf("failed copy: status %d, want false + 500", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(dir, "p.pdf")); !os.IsNotExist(err) {
		t.Fatalf("partial p.pdf left behind (stat err %v)", err)
	}
	if !saveDirUpload(httptest.NewRecorder(), dir, "p.pdf", strings.NewReader("x")) {
		t.Fatal("retry after a failed copy was refused")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "p.pdf")); string(b) != "x" {
		t.Errorf("p.pdf = %q, want x", b)
	}
}
