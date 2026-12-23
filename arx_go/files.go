package main

import (
	"cmp"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"arx/internal/docfiles"
	"arx/internal/purchasing"
	"arx/internal/urlutil"
)

// maxUploadBytes bounds a single directory-listing upload's memory/disk use.
const maxUploadBytes = 100 << 20 // 100 MB

type DirEntry struct {
	Name  string
	IsDir bool
	URL   string
	Size  string
	Ext   string // uppercase, no dot — e.g. "PDF"
}

// fileServingParams parameterizes serveLocalizedFile by root and URL splat —
// the only real variation across the file-serving handlers (#864).
type fileServingParams struct {
	Root  string
	Splat string
}

// serveLocalizedFile serves a single file from p.Root, resolving p.Splat
// safely under it. PDFs and images open inline; everything else downloads.
func (h *Handler) serveLocalizedFile(w http.ResponseWriter, r *http.Request, p fileServingParams) {
	path, ok := docfiles.SafePath(p.Root, p.Splat)
	if !ok {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	info, err := os.Stat(path)
	if os.IsNotExist(err) || (err == nil && info.IsDir()) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Error accessing file", http.StatusInternalServerError)
		return
	}

	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".pdf" || urlutil.IsImage(path) {
		w.Header().Set("Content-Disposition", "inline")
	} else {
		w.Header().Set("Content-Disposition",
			mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(path)}))
	}
	// Force revalidation on every request: an attachment's stored name (and
	// therefore this URL) stays the same when the underlying file is
	// replaced via Edit, so without this a browser can serve the old PDF
	// straight from cache and the replace looks like it silently failed (#839).
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, path)
}

// fileRoot is one root-parameterized file tree behind the /local* and
// /supplier-local* route families (#519). root is read per request so a
// Settings save takes effect without a restart.
type fileRoot struct {
	root         func(h *Handler) string // "" = not configured
	envName      string                  // named in the 503 body
	filePrefix   string                  // no trailing slash
	dirPrefix    string                  // no trailing slash
	uploadPrefix string                  // no trailing slash
}

var (
	localFiles = fileRoot{
		root:       func(h *Handler) string { return h.cfg().DocControlRoot },
		envName:    "DOC_CONTROL_ROOT",
		filePrefix: "/local", dirPrefix: "/local-dir", uploadPrefix: "/local-dir-upload",
	}
	supplierFiles = fileRoot{
		root:       (*Handler).companyAttachmentRoot,
		envName:    "SUPPLIER_FILES_ROOT",
		filePrefix: "/supplier-local", dirPrefix: "/supplier-local-dir", uploadPrefix: "/supplier-local-dir-upload",
	}
)

// serveRootFile — GET <filePrefix>/*
// Serves a single file from fr's root.
func (h *Handler) serveRootFile(fr fileRoot) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		root := fr.root(h)
		if root == "" {
			http.Error(w, fr.envName+" is not configured", http.StatusServiceUnavailable)
			return
		}
		splat := strings.TrimPrefix(r.URL.Path, fr.filePrefix+"/")
		h.serveLocalizedFile(w, r, fileServingParams{Root: root, Splat: splat})
	}
}

// dirListingParams parameterizes renderDirListing by root resolution and URL
// prefixes — the only real variation across the directory-listing handlers (#864).
type dirListingParams struct {
	Path            string // absolute path to list; caller has validated existence/is-dir/containment
	RelParts        []string
	DirURLPrefix    string // no trailing slash
	FileURLPrefix   string // no trailing slash
	DirName         string
	ParentURL       string
	PO              *purchasing.PO       // set only for PO-folder listings
	Supplier        *purchasing.Supplier // set only for supplier-folder listings
	ActiveTab       string
	SectionTab      string
	ActiveDetailTab string
	NavBackURL      string
	NavBackLabel    string
	UploadURLPrefix string // no trailing slash; empty disables the upload form (#36)
}

// dirParentURL derives the "up one level" URL for a directory listing.
// joinPrefix + "/" + parent segments covers 2+ relative segments; rootURL is
// returned as-is for exactly 1 segment (splat-based routes need a trailing
// slash there, entity-scoped routes don't — callers pass what their own
// routing convention requires).
func dirParentURL(joinPrefix, rootURL string, relParts []string) string {
	switch {
	case len(relParts) > 1:
		return joinPrefix + "/" + strings.Join(relParts[:len(relParts)-1], "/")
	case len(relParts) == 1:
		return rootURL
	default:
		return ""
	}
}

// renderDirListing reads p.Path and renders shared/local_dir.html — the sort
// order, entry loop, and render map shared by all four directory-listing sites (#864).
func (h *Handler) renderDirListing(w http.ResponseWriter, r *http.Request, p dirListingParams) {
	rawEntries, err := os.ReadDir(p.Path)
	if err != nil {
		http.Error(w, "Error reading directory", http.StatusInternalServerError)
		return
	}
	slices.SortStableFunc(rawEntries, func(a, b os.DirEntry) int {
		if a.IsDir() != b.IsDir() {
			if a.IsDir() {
				return -1 // dirs first
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name()))
	})

	relPrefix := strings.Join(p.RelParts, "/")
	var entries []DirEntry
	var numDirs, numFiles int
	for _, e := range rawEntries {
		name := e.Name()
		isDir := e.IsDir()
		relURL := name
		if relPrefix != "" {
			relURL = relPrefix + "/" + name
		}

		entry := DirEntry{Name: name, IsDir: isDir}
		if isDir {
			entry.URL = p.DirURLPrefix + "/" + relURL
			numDirs++
		} else {
			entry.URL = p.FileURLPrefix + "/" + relURL
			entry.Ext = strings.ToUpper(strings.TrimPrefix(filepath.Ext(name), "."))
			if fi, err := e.Info(); err == nil {
				entry.Size = formatFileSize(fi.Size())
			}
			numFiles++
		}
		entries = append(entries, entry)
	}

	uploadURL := ""
	if p.UploadURLPrefix != "" {
		uploadURL = p.UploadURLPrefix
		if relPrefix != "" {
			uploadURL += "/" + relPrefix
		}
	}

	data := map[string]any{
		"DirName":          p.DirName,
		"FullPath":         p.Path,
		"ParentURL":        p.ParentURL,
		"Entries":          entries,
		"NumDirs":          numDirs,
		"NumFiles":         numFiles,
		"ActiveTab":        p.ActiveTab,
		"SectionTab":       p.SectionTab,
		"ActiveDetailTab":  p.ActiveDetailTab,
		"NavBackURL":       p.NavBackURL,
		"NavBackLabel":     p.NavBackLabel,
		"UploadFormAction": uploadURL,
		// CSRFToken is not set here — h.render() (render.go) unconditionally
		// injects it into every page's data map.
	}
	if p.PO != nil {
		data["PO"] = p.PO
	}
	if p.Supplier != nil {
		data["Supplier"] = p.Supplier
	}
	h.render(w, r, "shared/local_dir.html", data)
}

// relSegments returns path's segments relative to root, split on the OS
// path separator with empties dropped. Used by handlers whose root/path pair
// come from docfiles.SafePath rather than a splat already split into subParts (#864).
func relSegments(root, path string) []string {
	absRoot, _ := filepath.Abs(root)
	absPath, _ := filepath.Abs(path)
	rel, _ := filepath.Rel(absRoot, absPath)
	var relParts []string
	if rel != "." && rel != "" {
		for p := range strings.SplitSeq(rel, string(filepath.Separator)) {
			if p != "" {
				relParts = append(relParts, p)
			}
		}
	}
	return relParts
}

// resolveUploadDir re-derives and validates the directory a client is
// uploading into from its declared root+splat, mirroring the corresponding
// GET listing handler's path resolution so the destination can't diverge
// from what's actually being browsed (#36).
func resolveUploadDir(base, splat string) (string, bool) {
	path, ok := docfiles.SafePath(base, splat)
	if !ok {
		return "", false
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", false
	}
	return path, true
}

// handleDirUpload saves an uploaded "upload" form file into dir and redirects
// back to redirectURL — the POST counterpart shared by all upload-capable
// directory-listing sites (#864/#36).
func (h *Handler) handleDirUpload(w http.ResponseWriter, r *http.Request, dir, redirectURL string) {
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		log.Printf("Error parsing upload: %v", err)
		http.Error(w, "Error parsing upload", http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("upload")
	if err != nil {
		http.Error(w, "No file selected", http.StatusBadRequest)
		return
	}
	defer file.Close()

	if saveDirUpload(w, dir, header.Filename, file) {
		http.Redirect(w, r, redirectURL, http.StatusFound)
	}
}

// saveDirUpload writes src into dir under the sanitized base of filename. On failure it
// writes the error response and returns false. A failed copy leaves no partial file
// (docfiles.CopyInto), so a retry is not refused as "already exists".
func saveDirUpload(w http.ResponseWriter, dir, filename string, src io.Reader) bool {
	name := docfiles.SanitizeFileNamePart(filepath.Base(filename))
	dst, ok := docfiles.SafePath(dir, name)
	// filepath.IsLocal also rejects Windows device names (NUL, CON, ...), which
	// docfiles.CopyInto would otherwise refuse as a server error.
	if !ok || name == "" || !filepath.IsLocal(name) {
		http.Error(w, "Invalid filename", http.StatusBadRequest)
		return false
	}
	// docfiles.CopyInto creates with O_EXCL, so two concurrent uploads of the
	// same name can't race past a separate existence check and clobber each other.
	existed, err := docfiles.CopyInto(dir, name, src)
	if existed {
		http.Error(w, "A file named \""+filepath.Base(dst)+"\" already exists in this folder", http.StatusConflict)
		return false
	}
	if err != nil {
		serverError(w, "Error saving file", err)
		return false
	}
	return true
}

// entityFolder is the per-entity part of the PO and supplier folder pages (#519).
type entityFolder struct {
	urlBase  string           // "/po/<number>" or "/supplier/<id>"; /folder, /file, /folder-upload hang off it
	rootName string           // DirName at the folder root
	chrome   dirListingParams // only PO/Supplier, ActiveTab, SectionTab, ActiveDetailTab set
	// missingDir is called when os.Stat(path) errs or path is not a dir. It writes
	// the entity's response and returns true, or returns false to fall through to the listing.
	missingDir func(w http.ResponseWriter, r *http.Request, path string, info os.FileInfo, err error) bool
}

// renderEntityFolder lists base/subParts as a PO or supplier folder page.
func (h *Handler) renderEntityFolder(w http.ResponseWriter, r *http.Request, base string, subParts []string, f entityFolder) {
	path, ok := docfiles.SafePath(base, strings.Join(subParts, "/"))
	if !ok {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	info, err := os.Stat(path)
	if (err != nil || !info.IsDir()) && f.missingDir(w, r, path, info, err) {
		return
	}

	dirName := f.rootName
	if len(subParts) > 0 {
		dirName = subParts[len(subParts)-1]
	}

	folderURL := f.urlBase + "/folder"
	p := f.chrome
	p.Path = path
	p.RelParts = subParts
	p.DirURLPrefix = folderURL
	p.FileURLPrefix = f.urlBase + "/file"
	p.DirName = dirName
	p.ParentURL = dirParentURL(folderURL, folderURL, subParts)
	p.NavBackURL, p.NavBackLabel = navBack(h.session(r))
	p.UploadURLPrefix = f.urlBase + "/folder-upload"
	h.renderDirListing(w, r, p)
}

// entityFolderUpload saves an upload into base/subParts and redirects back to
// that folder page under urlBase.
func (h *Handler) entityFolderUpload(w http.ResponseWriter, r *http.Request, base, urlBase string, subParts []string) {
	dir, ok := resolveUploadDir(base, strings.Join(subParts, "/"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	redirectURL := urlBase + "/folder"
	if len(subParts) > 0 {
		redirectURL += "/" + strings.Join(subParts, "/")
	}
	h.handleDirUpload(w, r, dir, redirectURL)
}

// serveRootDirUpload — POST <uploadPrefix>/*
func (h *Handler) serveRootDirUpload(fr fileRoot) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		root := fr.root(h)
		if root == "" {
			http.Error(w, fr.envName+" is not configured", http.StatusServiceUnavailable)
			return
		}
		splat := strings.TrimPrefix(r.URL.Path, fr.uploadPrefix+"/")
		dir, ok := resolveUploadDir(root, splat)
		if !ok {
			http.NotFound(w, r)
			return
		}
		// Redirect via the cleaned segments: the raw splat's ".." would let
		// http.Redirect's path.Clean climb out of dirPrefix.
		h.handleDirUpload(w, r, dir, fr.dirPrefix+"/"+strings.Join(docfiles.SplatParts(splat), "/"))
	}
}

// serveRootDir — GET <dirPrefix>/*
// Renders a directory listing from fr's root.
func (h *Handler) serveRootDir(fr fileRoot) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		root := fr.root(h)
		if root == "" {
			http.Error(w, fr.envName+" is not configured", http.StatusServiceUnavailable)
			return
		}

		splat := strings.TrimPrefix(r.URL.Path, fr.dirPrefix+"/")
		path, ok := docfiles.SafePath(root, splat)
		if !ok {
			http.Error(w, "Invalid path", http.StatusBadRequest)
			return
		}

		info, err := os.Stat(path)
		if os.IsNotExist(err) || (err == nil && !info.IsDir()) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "Error accessing directory", http.StatusInternalServerError)
			return
		}

		relParts := relSegments(root, path)
		parentURL := dirParentURL(fr.dirPrefix, fr.dirPrefix+"/", relParts)

		dirName := filepath.Base(path)
		if dirName == "." || dirName == "" {
			dirName = filepath.Base(root)
		}

		h.renderDirListing(w, r, dirListingParams{
			Path: path, RelParts: relParts,
			DirURLPrefix: fr.dirPrefix, FileURLPrefix: fr.filePrefix,
			DirName: dirName, ParentURL: parentURL,
			UploadURLPrefix: fr.uploadPrefix,
		})
	}
}
