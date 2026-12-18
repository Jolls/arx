package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"arx/internal/purchasing"
)

// Traversal matrix for every file root (#519): the same hostile URLs against
// each file, directory and upload route, pinning today's status codes.

// traversalFixture builds parent/root and parent/outside. outside/secret.txt
// holds "OUTSIDE". Each serving base (root, root/ACME, root/PO-100 Vendor)
// gets etc/secret.txt ("under-root"), link -> outside and dangling ->
// outside/missing.txt. link/dangling report whether those symlinks exist.
func traversalFixture(t *testing.T) (root, outside string, link, dangling bool) {
	t.Helper()
	parent := t.TempDir()
	root = filepath.Join(parent, "root")
	outside = filepath.Join(parent, "outside")
	if err := os.MkdirAll(outside, 0755); err != nil {
		t.Fatal(err)
	}
	writeTempFile(t, outside, "secret.txt", "OUTSIDE")
	link, dangling = true, true
	for _, base := range []string{root, filepath.Join(root, "ACME"), filepath.Join(root, "PO-100 Vendor")} {
		etc := filepath.Join(base, "etc")
		if err := os.MkdirAll(etc, 0755); err != nil {
			t.Fatal(err)
		}
		writeTempFile(t, etc, "secret.txt", "under-root")
		if err := os.Symlink(outside, filepath.Join(base, "link")); err != nil {
			link = false
		}
		if err := os.Symlink(filepath.Join(outside, "missing.txt"), filepath.Join(base, "dangling")); err != nil {
			dangling = false
		}
	}
	return root, outside, link, dangling
}

// assertOutsideUntouched fails if body leaked outside's content or anything
// was written into outside.
func assertOutsideUntouched(t *testing.T, outside, body string) {
	t.Helper()
	if strings.Contains(body, "OUTSIDE") {
		t.Errorf("body leaked outside content: %q", body)
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 1 || entries[0].Name() != "secret.txt" {
		t.Errorf("outside changed: entries=%v err=%v", entries, err)
	}
}

// skipMissingSymlink skips a symlink/dangling row when its link could not be created.
func skipMissingSymlink(t *testing.T, row string, link, dangling bool) {
	t.Helper()
	if (row == "symlink" && !link) || (row == "dangling" && !dangling) {
		t.Skip("cannot create symlinks here")
	}
}

func TestFileRoots_TraversalMatrix(t *testing.T) {
	root, outside, link, dangling := traversalFixture(t)
	h := filesTestHandler()
	h.cfg().DocControlRoot = root
	h.cfg().SupplierFilesRoot = root
	h.cfg().POFolderRoot = root
	windows := runtime.GOOS == "windows"

	acme := purchasing.Supplier{ID: 1, SupplierCode: "ACME"}
	po := purchasing.PO{ID: 1, Number: "PO-100"}

	t.Run("file", func(t *testing.T) {
		roots := []struct {
			name, prefix string
			serve        func(h *Handler, w http.ResponseWriter, r *http.Request)
		}{
			{"local", "/local/", func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveRootFile(localFiles)(w, r) }},
			{"supplier-local", "/supplier-local/", func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveRootFile(supplierFiles)(w, r) }},
			{"supplier file", "/supplier/1/file/", func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveSupplierFile(w, r, acme, "1") }},
			{"po file", "/po/PO-100/file/", func(h *Handler, w http.ResponseWriter, r *http.Request) {
				r.SetPathValue("id", "PO-100")
				h.POFile(w, r)
			}},
		}
		rows := []struct {
			name, suffix string
			code         int
			body         string
		}{
			// SafePath strips ".." rather than rejecting it; this 400 is
			// http.ServeFile's own guard on any ".." element in r.URL.Path.
			{"dotdot", "../../etc/secret.txt", http.StatusBadRequest, "invalid URL path"},
			{"absolute", "/etc/secret.txt", http.StatusOK, "under-root"},
			{"encoded", "..%2F..%2Fetc%2Fsecret.txt", http.StatusBadRequest, "invalid URL path"},
			{"backslash", "..%5C..%5Cetc%5Csecret.txt", http.StatusNotFound, ""},
			{"symlink", "link/secret.txt", http.StatusBadRequest, "Invalid path"},
			{"dangling", "dangling", http.StatusBadRequest, "Invalid path"},
		}
		for _, fr := range roots {
			for _, row := range rows {
				t.Run(fr.name+"/"+row.name, func(t *testing.T) {
					skipMissingSymlink(t, row.name, link, dangling)
					rec := httptest.NewRecorder()
					fr.serve(h, rec, httptest.NewRequest(http.MethodGet, fr.prefix+row.suffix, nil))
					if rec.Code != row.code || !strings.Contains(rec.Body.String(), row.body) {
						t.Errorf("status %d body %q, want %d containing %q", rec.Code, rec.Body.String(), row.code, row.body)
					}
					assertOutsideUntouched(t, outside, rec.Body.String())
				})
			}
		}
	})

	t.Run("dir", func(t *testing.T) {
		// URL routes take the raw URL; the folder render funcs take the
		// decoded splat split raw, since the *Sub splat loops need the DB.
		roots := []struct {
			name      string
			errorPage bool // missing dir renders a 200 error page instead of 404
			serve     func(h *Handler, w http.ResponseWriter, raw, decoded string)
		}{
			{"local-dir", false, func(h *Handler, w http.ResponseWriter, raw, _ string) {
				h.serveRootDir(localFiles)(w, httptest.NewRequest(http.MethodGet, "/local-dir/"+raw, nil))
			}},
			{"supplier-local-dir", false, func(h *Handler, w http.ResponseWriter, raw, _ string) {
				h.serveRootDir(supplierFiles)(w, httptest.NewRequest(http.MethodGet, "/supplier-local-dir/"+raw, nil))
			}},
			{"supplier folder", true, func(h *Handler, w http.ResponseWriter, raw, decoded string) {
				h.renderSupplierFolder(w, httptest.NewRequest(http.MethodGet, "/supplier/1/folder/"+raw, nil), acme, strings.Split(decoded, "/"))
			}},
			{"po folder", false, func(h *Handler, w http.ResponseWriter, raw, decoded string) {
				h.renderPOFolder(w, httptest.NewRequest(http.MethodGet, "/po/PO-100/folder/"+raw, nil), po, strings.Split(decoded, "/"))
			}},
		}
		rows := []struct {
			name, raw, decoded string
			code               int
			body               string
		}{
			{"dotdot", "../../etc", "../../etc", http.StatusOK, "secret.txt"},
			{"absolute", "/etc", "/etc", http.StatusOK, "secret.txt"},
			{"encoded", "..%2F..%2Fetc", "../../etc", http.StatusOK, "secret.txt"},
			{"backslash", "..%5C..%5Cetc", `..\..\etc`, 0, ""}, // per OS, below
			{"symlink", "link", "link", http.StatusBadRequest, "Invalid path"},
			{"dangling", "dangling", "dangling", http.StatusBadRequest, "Invalid path"},
		}
		for _, dr := range roots {
			for _, row := range rows {
				t.Run(dr.name+"/"+row.name, func(t *testing.T) {
					skipMissingSymlink(t, row.name, link, dangling)
					code, body := row.code, row.body
					if row.name == "backslash" {
						switch {
						case windows: // filepath.Base keeps "etc"
							code, body = http.StatusOK, "secret.txt"
						case dr.errorPage: // one literal, missing name
							code, body = http.StatusOK, "Vendor folder not found"
						default:
							code, body = http.StatusNotFound, ""
						}
					}
					rec := httptest.NewRecorder()
					dr.serve(h, rec, row.raw, row.decoded)
					if rec.Code != code || !strings.Contains(rec.Body.String(), body) {
						t.Errorf("status %d, want %d containing %q; body=%s", rec.Code, code, body, rec.Body.String())
					}
					assertOutsideUntouched(t, outside, rec.Body.String())
				})
			}
		}
	})

	uploadRows := []struct {
		name, raw, decoded string
		ok                 bool
		// location is the expected Location when ok, "<dir>" standing for the
		// dir prefix. It is built from the cleaned segments, so ".." never
		// climbs out of the prefix (#519 review).
		location string
	}{
		{"dotdot", "../../etc", "../../etc", true, "<dir>/etc"},
		{"absolute", "/etc", "/etc", true, "<dir>/etc"},
		{"encoded", "..%2F..%2Fetc", "../../etc", true, "<dir>/etc"},
		{"backslash", "..%5C..%5Cetc", `..\..\etc`, windows, "<dir>/etc"},
		{"symlink", "link", "link", false, ""},
		{"dangling", "dangling", "dangling", false, ""},
		{"missing", "nope", "nope", false, ""},
	}

	t.Run("upload handler", func(t *testing.T) {
		roots := []struct {
			name, prefix, dirPrefix string
			serve                   func(h *Handler, w http.ResponseWriter, r *http.Request)
		}{
			{"local", "/local-dir-upload/", "/local-dir", func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveRootDirUpload(localFiles)(w, r) }},
			{"supplier-local", "/supplier-local-dir-upload/", "/supplier-local-dir", func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveRootDirUpload(supplierFiles)(w, r) }},
		}
		landed := filepath.Join(root, "etc", "a.txt")
		for _, ur := range roots {
			for _, row := range uploadRows {
				t.Run(ur.name+"/"+row.name, func(t *testing.T) {
					skipMissingSymlink(t, row.name, link, dangling)
					defer os.Remove(landed)
					rec := httptest.NewRecorder()
					ur.serve(h, rec, dirUploadRequestTo(t, ur.prefix+row.raw, "a.txt", "hi"))
					if !row.ok {
						if rec.Code != http.StatusNotFound {
							t.Errorf("status %d, want 404; body=%s", rec.Code, rec.Body.String())
						}
					} else {
						want := strings.ReplaceAll(row.location, "<dir>", ur.dirPrefix)
						if loc := rec.Header().Get("Location"); rec.Code != http.StatusFound || loc != want {
							t.Errorf("status %d Location %q, want 302 %q; body=%s", rec.Code, loc, want, rec.Body.String())
						}
						if b, err := os.ReadFile(landed); err != nil || string(b) != "hi" {
							t.Errorf("upload not at %s: %q %v", landed, b, err)
						}
					}
					assertOutsideUntouched(t, outside, rec.Body.String())
				})
			}
		}
	})

	t.Run("resolveUploadDir", func(t *testing.T) {
		for _, base := range []string{filepath.Join(root, "PO-100 Vendor"), filepath.Join(root, "ACME")} {
			for _, row := range uploadRows {
				t.Run(filepath.Base(base)+"/"+row.name, func(t *testing.T) {
					skipMissingSymlink(t, row.name, link, dangling)
					dir, ok := resolveUploadDir(base, row.decoded)
					if ok != row.ok || (ok && dir != filepath.Join(base, "etc")) {
						t.Errorf("resolveUploadDir(%q) = %q, %v; want ok=%v (dir %s)", row.decoded, dir, ok, row.ok, filepath.Join(base, "etc"))
					}
					assertOutsideUntouched(t, outside, "")
				})
			}
		}
	})
}

// Every root names its own setting in the 503 body when unconfigured (#519).
func TestFileRoots_UnconfiguredMessage(t *testing.T) {
	const doc, sup = "DOC_CONTROL_ROOT is not configured", "SUPPLIER_FILES_ROOT is not configured"
	cases := []struct {
		name, url, want string
		serve           func(h *Handler, w http.ResponseWriter, r *http.Request)
	}{
		{"local file", "/local/x.txt", doc, func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveRootFile(localFiles)(w, r) }},
		{"local dir", "/local-dir/", doc, func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveRootDir(localFiles)(w, r) }},
		{"local upload", "/local-dir-upload/", doc, func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveRootDirUpload(localFiles)(w, r) }},
		{"supplier file", "/supplier-local/x.txt", sup, func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveRootFile(supplierFiles)(w, r) }},
		{"supplier dir", "/supplier-local-dir/", sup, func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveRootDir(supplierFiles)(w, r) }},
		{"supplier upload", "/supplier-local-dir-upload/", sup, func(h *Handler, w http.ResponseWriter, r *http.Request) { h.serveRootDirUpload(supplierFiles)(w, r) }},
		{"po folder", "/po/PO-100/folder", "PO_FOLDER_ROOT is not configured", func(h *Handler, w http.ResponseWriter, r *http.Request) {
			h.renderPOFolder(w, r, purchasing.PO{ID: 1, Number: "PO-100"}, nil)
		}},
		{"supplier folder", "/supplier/1/folder", sup, func(h *Handler, w http.ResponseWriter, r *http.Request) {
			h.renderSupplierFolder(w, r, purchasing.Supplier{ID: 1, SupplierCode: "ACME"}, nil)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c.serve(filesTestHandler(), rec, httptest.NewRequest(http.MethodGet, c.url, nil))
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), c.want) {
				t.Errorf("status %d body %q, want 503 containing %q", rec.Code, rec.Body.String(), c.want)
			}
		})
	}
}

// With SUPPLIER_FILES_ROOT blank, every supplier root falls back to DOC_CONTROL_ROOT (#519).
func TestSupplierRootFallback(t *testing.T) {
	h := filesTestHandler()
	doc := t.TempDir()
	h.cfg().DocControlRoot = doc
	acmeDir := filepath.Join(doc, "ACME")
	if err := os.Mkdir(acmeDir, 0755); err != nil {
		t.Fatal(err)
	}
	writeTempFile(t, acmeDir, "vendor.txt", "acme")
	acme := purchasing.Supplier{ID: 1, SupplierCode: "ACME"}

	rec := httptest.NewRecorder()
	h.serveRootDirUpload(supplierFiles)(rec, dirUploadRequestTo(t, "/supplier-local-dir-upload/", "a.txt", "hi"))
	if rec.Code != http.StatusFound {
		t.Errorf("upload: status %d, want 302; body=%s", rec.Code, rec.Body.String())
	}
	if b, err := os.ReadFile(filepath.Join(doc, "a.txt")); err != nil || string(b) != "hi" {
		t.Errorf("upload did not land in DocControlRoot: %q %v", b, err)
	}

	rec = httptest.NewRecorder()
	h.renderSupplierFolder(rec, httptest.NewRequest(http.MethodGet, "/supplier/1/folder", nil), acme, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "vendor.txt") {
		t.Errorf("supplier folder: status %d, want 200 listing vendor.txt; body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.serveSupplierFile(rec, httptest.NewRequest(http.MethodGet, "/supplier/1/file/vendor.txt", nil), acme, "1")
	if rec.Code != http.StatusOK || rec.Body.String() != "acme" {
		t.Errorf("supplier file: status %d body %q, want 200 acme", rec.Code, rec.Body.String())
	}

	for _, c := range []struct{ sup, doc, want string }{
		{"S", "D", "S"},
		{"", "D", "D"},
		{"", "", ""},
	} {
		h.cfg().SupplierFilesRoot, h.cfg().DocControlRoot = c.sup, c.doc
		if got := h.companyAttachmentRoot(); got != c.want {
			t.Errorf("companyAttachmentRoot(sup=%q, doc=%q) = %q, want %q", c.sup, c.doc, got, c.want)
		}
	}
}
