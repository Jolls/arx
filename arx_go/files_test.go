package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	arxbase "arx/internal/config"
	"arx/internal/purchasing"
)

// filesTestHandler builds a Handler with no DB, real templates, and a session
// secret — enough for both the file-serving handlers (no render) and the
// directory-listing handlers (which call h.render, needing templatesFS and a
// working session store for csrfToken).
func filesTestHandler() *Handler {
	cfg := &arxbase.Config{}
	cfg.SessionSecret = "test-secret"
	h := New(nil, cfg, templatesFS, nil)
	if err := h.loadTemplates(); err != nil {
		panic(err)
	}
	return h
}

func writeTempFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatalf("WriteFile(%q): %v", p, err)
	}
	return p
}

// ── ServeLocalFile ───────────────────────────────────────────────────────────

func TestServeLocalFile_RootUnconfigured(t *testing.T) {
	h := filesTestHandler()
	req := httptest.NewRequest(http.MethodGet, "/local/foo.txt", nil)
	rec := httptest.NewRecorder()
	h.serveRootFile(localFiles)(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestServeLocalFile_NotFound(t *testing.T) {
	h := filesTestHandler()
	h.cfg().DocControlRoot = t.TempDir()
	req := httptest.NewRequest(http.MethodGet, "/local/missing.txt", nil)
	rec := httptest.NewRecorder()
	h.serveRootFile(localFiles)(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestServeLocalFile_DirectoryIsNotFound(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().DocControlRoot = root
	if err := os.Mkdir(filepath.Join(root, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/local/sub", nil)
	rec := httptest.NewRecorder()
	h.serveRootFile(localFiles)(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestServeLocalFile_PDFInline(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().DocControlRoot = root
	writeTempFile(t, root, "doc.pdf", "%PDF-1.4")
	req := httptest.NewRequest(http.MethodGet, "/local/doc.pdf", nil)
	rec := httptest.NewRecorder()
	h.serveRootFile(localFiles)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Disposition"); got != "inline" {
		t.Errorf("Content-Disposition = %q, want %q", got, "inline")
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want %q", got, "no-cache")
	}
}

func TestServeLocalFile_ImageInline(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().DocControlRoot = root
	writeTempFile(t, root, "pic.png", "fake-png")
	req := httptest.NewRequest(http.MethodGet, "/local/pic.png", nil)
	rec := httptest.NewRecorder()
	h.serveRootFile(localFiles)(rec, req)
	if got := rec.Header().Get("Content-Disposition"); got != "inline" {
		t.Errorf("Content-Disposition = %q, want %q", got, "inline")
	}
}

func TestServeLocalFile_OtherAttachment(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().DocControlRoot = root
	writeTempFile(t, root, "notes.txt", "hi")
	req := httptest.NewRequest(http.MethodGet, "/local/notes.txt", nil)
	rec := httptest.NewRecorder()
	h.serveRootFile(localFiles)(rec, req)
	got := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(got, "attachment") || !strings.Contains(got, "notes.txt") {
		t.Errorf("Content-Disposition = %q, want attachment with filename notes.txt", got)
	}
}

// ── ServeSupplierFile ────────────────────────────────────────────────────────

func TestServeSupplierFile_RootUnconfigured(t *testing.T) {
	h := filesTestHandler()
	req := httptest.NewRequest(http.MethodGet, "/supplier-local/foo.txt", nil)
	rec := httptest.NewRecorder()
	h.serveRootFile(supplierFiles)(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestServeSupplierFile_FallsBackToDocControlRoot(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().DocControlRoot = root
	writeTempFile(t, root, "doc.pdf", "%PDF-1.4")
	req := httptest.NewRequest(http.MethodGet, "/supplier-local/doc.pdf", nil)
	rec := httptest.NewRecorder()
	h.serveRootFile(supplierFiles)(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
}

func TestServeSupplierFile_NotFound(t *testing.T) {
	h := filesTestHandler()
	h.cfg().SupplierFilesRoot = t.TempDir()
	req := httptest.NewRequest(http.MethodGet, "/supplier-local/missing.txt", nil)
	rec := httptest.NewRecorder()
	h.serveRootFile(supplierFiles)(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestServeSupplierFile_PDFInline(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().SupplierFilesRoot = root
	writeTempFile(t, root, "doc.pdf", "%PDF-1.4")
	req := httptest.NewRequest(http.MethodGet, "/supplier-local/doc.pdf", nil)
	rec := httptest.NewRecorder()
	h.serveRootFile(supplierFiles)(rec, req)
	if got := rec.Header().Get("Content-Disposition"); got != "inline" {
		t.Errorf("Content-Disposition = %q, want %q", got, "inline")
	}
}

// ServeSupplierFile now inlines images the same way ServeLocalFile does (#861).
func TestServeSupplierFile_ImageInline(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().SupplierFilesRoot = root
	writeTempFile(t, root, "pic.png", "fake-png")
	req := httptest.NewRequest(http.MethodGet, "/supplier-local/pic.png", nil)
	rec := httptest.NewRecorder()
	h.serveRootFile(supplierFiles)(rec, req)
	if got := rec.Header().Get("Content-Disposition"); got != "inline" {
		t.Errorf("Content-Disposition = %q, want %q", got, "inline")
	}
}

// ── ServeSupplierDir ─────────────────────────────────────────────────────────

func TestServeSupplierDir_RootUnconfigured(t *testing.T) {
	h := filesTestHandler()
	req := httptest.NewRequest(http.MethodGet, "/supplier-local-dir/", nil)
	rec := httptest.NewRecorder()
	h.serveRootDir(supplierFiles)(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestServeSupplierDir_NotFound(t *testing.T) {
	h := filesTestHandler()
	h.cfg().SupplierFilesRoot = t.TempDir()
	req := httptest.NewRequest(http.MethodGet, "/supplier-local-dir/missing", nil)
	rec := httptest.NewRecorder()
	h.serveRootDir(supplierFiles)(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestServeSupplierDir_FileIsNotFound(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().SupplierFilesRoot = root
	writeTempFile(t, root, "file.txt", "hi")
	req := httptest.NewRequest(http.MethodGet, "/supplier-local-dir/file.txt", nil)
	rec := httptest.NewRecorder()
	h.serveRootDir(supplierFiles)(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestServeSupplierDir_DotDotSegmentsStayUnderRoot(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().SupplierFilesRoot = root
	if err := os.Mkdir(filepath.Join(root, "etc"), 0755); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/supplier-local-dir/../../etc", nil)
	rec := httptest.NewRecorder()
	h.serveRootDir(supplierFiles)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (resolves to root/etc), body=%s", rec.Code, rec.Body.String())
	}
}

func TestServeSupplierDir_FallsBackToDocControlRoot(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().DocControlRoot = root
	req := httptest.NewRequest(http.MethodGet, "/supplier-local-dir/", nil)
	rec := httptest.NewRecorder()
	h.serveRootDir(supplierFiles)(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
}

// makeFolderFixture fills base with two dirs and two files whose names sort
// differently case-sensitively than case-insensitively.
func makeFolderFixture(t *testing.T, base string) {
	t.Helper()
	for _, d := range []string{"zzz-dir", "Aaa-dir"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	writeTempFile(t, base, "Banana.txt", "b")
	writeTempFile(t, base, "apple.txt", "a")
}

// assertFolderListing checks dirs come first, each group sorted
// case-insensitively, and that a root listing has no "Up one level" link.
func assertFolderListing(t *testing.T, body string) {
	t.Helper()
	posAaa := strings.Index(body, "Aaa-dir")
	posZzz := strings.Index(body, "zzz-dir")
	posApple := strings.Index(body, "apple.txt")
	posBanana := strings.Index(body, "Banana.txt")
	if posAaa < 0 || posZzz < 0 || posApple < 0 || posBanana < 0 {
		t.Fatalf("expected all four entries in body, got:\n%s", body)
	}
	if !(posAaa < posZzz && posZzz < posApple && posApple < posBanana) {
		t.Errorf("expected order Aaa-dir < zzz-dir < apple.txt < Banana.txt, got positions %d,%d,%d,%d",
			posAaa, posZzz, posApple, posBanana)
	}
	if strings.Contains(body, "Up one level") {
		t.Error("root listing should not show an Up one level link")
	}
}

// Every directory-listing site shares renderDirListing's sort order (#519).
func TestFolderListing_SortOrder(t *testing.T) {
	cases := []struct {
		name, url string
		setup     func(h *Handler, root string) (base string)
		serve     func(h *Handler, w http.ResponseWriter, r *http.Request)
	}{
		{"local-dir", "/local-dir/",
			func(h *Handler, root string) string { h.cfg().DocControlRoot = root; return root },
			func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveRootDir(localFiles)(w, r) }},
		{"supplier-local-dir", "/supplier-local-dir/",
			func(h *Handler, root string) string { h.cfg().SupplierFilesRoot = root; return root },
			func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveRootDir(supplierFiles)(w, r) }},
		{"supplier folder", "/supplier/1/folder",
			func(h *Handler, root string) string {
				h.cfg().SupplierFilesRoot = root
				return filepath.Join(root, "ACME")
			},
			func(h *Handler, w http.ResponseWriter, r *http.Request) {
				h.renderSupplierFolder(w, r, purchasing.Supplier{ID: 1, SupplierCode: "ACME"}, nil)
			}},
		{"po folder", "/po/PO-100/folder",
			func(h *Handler, root string) string {
				h.cfg().POFolderRoot = root
				return filepath.Join(root, "PO-100 Vendor")
			},
			func(h *Handler, w http.ResponseWriter, r *http.Request) {
				h.renderPOFolder(w, r, purchasing.PO{ID: 1, Number: "PO-100"}, nil)
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := filesTestHandler()
			makeFolderFixture(t, c.setup(h, t.TempDir()))
			rec := httptest.NewRecorder()
			c.serve(h, rec, httptest.NewRequest(http.MethodGet, c.url, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
			}
			assertFolderListing(t, rec.Body.String())
		})
	}
}

func TestServeSupplierDir_ParentURLAtDepth(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().SupplierFilesRoot = root
	if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0755); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/supplier-local-dir/a", nil)
	rec := httptest.NewRecorder()
	h.serveRootDir(supplierFiles)(rec, req)
	if !strings.Contains(rec.Body.String(), "Up one level") {
		t.Error("depth-1 listing should show an Up one level link")
	}

	req2 := httptest.NewRequest(http.MethodGet, "/supplier-local-dir/a/b", nil)
	rec2 := httptest.NewRecorder()
	h.serveRootDir(supplierFiles)(rec2, req2)
	if !strings.Contains(rec2.Body.String(), "Up one level") {
		t.Error("depth-2 listing should show an Up one level link")
	}
}

// ── ServeLocalDir ────────────────────────────────────────────────────────────

func TestServeLocalDir_RootUnconfigured(t *testing.T) {
	h := filesTestHandler()
	req := httptest.NewRequest(http.MethodGet, "/local-dir/", nil)
	rec := httptest.NewRecorder()
	h.serveRootDir(localFiles)(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestServeLocalDir_NotFound(t *testing.T) {
	h := filesTestHandler()
	h.cfg().DocControlRoot = t.TempDir()
	req := httptest.NewRequest(http.MethodGet, "/local-dir/missing", nil)
	rec := httptest.NewRecorder()
	h.serveRootDir(localFiles)(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestServeLocalDir_FileIsNotFound(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().DocControlRoot = root
	writeTempFile(t, root, "file.txt", "hi")
	req := httptest.NewRequest(http.MethodGet, "/local-dir/file.txt", nil)
	rec := httptest.NewRecorder()
	h.serveRootDir(localFiles)(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestServeLocalDir_DotDotSegmentsStayUnderRoot(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().DocControlRoot = root
	if err := os.Mkdir(filepath.Join(root, "etc"), 0755); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/local-dir/../../etc", nil)
	rec := httptest.NewRecorder()
	h.serveRootDir(localFiles)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (resolves to root/etc), body=%s", rec.Code, rec.Body.String())
	}
}

func TestServeLocalDir_ParentURLAtDepth(t *testing.T) {
	h := filesTestHandler()
	root := t.TempDir()
	h.cfg().DocControlRoot = root
	if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0755); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/local-dir/", nil)
	rec := httptest.NewRecorder()
	h.serveRootDir(localFiles)(rec, req)
	if strings.Contains(rec.Body.String(), "Up one level") {
		t.Error("root listing should not show an Up one level link")
	}

	req2 := httptest.NewRequest(http.MethodGet, "/local-dir/a", nil)
	rec2 := httptest.NewRecorder()
	h.serveRootDir(localFiles)(rec2, req2)
	if !strings.Contains(rec2.Body.String(), "Up one level") {
		t.Error("depth-1 listing should show an Up one level link")
	}

	req3 := httptest.NewRequest(http.MethodGet, "/local-dir/a/b", nil)
	rec3 := httptest.NewRecorder()
	h.serveRootDir(localFiles)(rec3, req3)
	if !strings.Contains(rec3.Body.String(), "Up one level") {
		t.Error("depth-2 listing should show an Up one level link")
	}
}
