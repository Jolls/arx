# #519 — internal/docfiles: one filesystem layer, collapse the Local/Supplier twins

Branch: `feature/519-docfiles`. The code moves and keeps its behaviour, apart from the deltas listed under "Behaviour deltas". Every route keeps its method, its pattern and its status codes. `arx_go/testdata/route_table.golden` must not change.

## 1. `internal/docfiles` API (new package, imports only stdlib + `arx/internal/urlutil`)

No `net/http`, no `syscall`, no build tags. Separators come from `filepath` only.

### `internal/docfiles/paths.go`
Package comment: `// Package docfiles is the HTTP-free filesystem layer for Doc Control, supplier and PO folders: path guards, attachment writers, file naming and content hashing. Every function takes its root as a parameter.`

| Exported | Source | Body |
|---|---|---|
| `func SafePath(root, splat string) (string, bool)` | `arx_go/files.go` `safePath` | Same body, but the segment loop becomes `clean := SplatParts(splat)` |
| `func SplatParts(splat string) []string` | the loop inside `safePath` | Copy it exactly (see below) |
| `func SupplierRoot(supplierFilesRoot, docControlRoot string) string` | the fallback in `companyAttachmentRoot` | `if supplierFilesRoot != "" { return supplierFilesRoot }; return docControlRoot` |
| unexported `resolvedInside(absRoot, absPath string) bool` | files.go | Same body |
| unexported `resolveExisting(p string) (string, error)` | files.go | Same body, including the dangling-symlink `os.Lstat` refusal |

```go
// SplatParts splits a URL splat on "/" into safe single path segments: each is
// trimmed, "", "." and ".." are dropped, and only filepath.Base of the rest is
// kept. The only splat parser for SafePath and the PO/supplier folder routes (#519).
func SplatParts(splat string) []string {
	var clean []string
	for seg := range strings.SplitSeq(splat, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		base := filepath.Base(seg)
		if base != "" && base != "." && base != ".." {
			clean = append(clean, base)
		}
	}
	return clean
}
```

### `internal/docfiles/write.go` (from `arx_go/attachments.go`, same bodies; internal calls renamed)
| Exported | Source |
|---|---|
| `func Target(root, name string) (string, error)` | `docControlTarget` |
| `func CopyInto(root, name string, src io.Reader) (existed bool, err error)` | `copyReaderIntoDocControl` |
| `func WriteInto(root, name string, data []byte) (existed bool, err error)` | `writeIntoDocControl` |
| `func CopyIntoUnique(root, name, ext string, src io.Reader) (finalName string, err error)` | `copyReaderIntoDocControlUnique` |
| `func WriteIntoUnique(root, name, ext string, data []byte) (finalName string, err error)` | `writeIntoDocControlUnique` |
| `func ReplaceFrom(root, name string, src io.Reader) error` | `replaceLocalFileFrom` |
| `func ReplaceData(root, name string, data []byte) error` | `replaceDocControlData` |

Keep the doc comments, updating only the function names they mention.

### `internal/docfiles/names.go`
| Exported | Source |
|---|---|
| `func SanitizeFileNamePart(s string) string` | `sanitizeFileNamePart` |
| `func BuildAttachmentFileName(partNumber, rev, description, category, ext string) string` | `buildAttachmentFileName` (keep its #558 comment) |
| unexported `truncateRunes`, `descriptionMaxLen`, `illegalFileNameChars` | attachments.go |

### `internal/docfiles/hash.go`
| Exported | Source |
|---|---|
| `func HashBytes(data []byte) string` | `hashBytes` |
| `func HashLinkString(link string) string` | `hashLinkString` |
| `func ComputeAttachmentHash(root, link string) string` | `computeAttachmentHash` (calls `SafePath`) |

### These stay in `arx_go` (HTTP-coupled or not in the issue's Scope)
`serveLocalizedFile`, `fileServingParams`, `renderDirListing`, `dirListingParams`, `dirParentURL`, `relSegments`, `resolveUploadDir`, `handleDirUpload`, `saveDirUpload`, `findPOBaseFolder`, `createPOFolder`, `localFilePath`, `copyFile`, `deadLocalTarget`, `deleteAttachmentFileIfUnshared`, `errLocalLinkEscapes`, `companyAttachmentRoot` (its body becomes a call to `docfiles.SupplierRoot`).

## 2. Root-parameterized handler collapse (`arx_go/files.go`)

### Local/Supplier twins
Delete `ServeLocalFile`, `ServeSupplierFile`, `ServeLocalDir`, `ServeSupplierDir`, `ServeLocalDirUpload` and `ServeSupplierDirUpload`. Add the following:

```go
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
		root:    func(h *Handler) string { return h.cfg().DocControlRoot },
		envName: "DOC_CONTROL_ROOT",
		filePrefix: "/local", dirPrefix: "/local-dir", uploadPrefix: "/local-dir-upload",
	}
	supplierFiles = fileRoot{
		root:    (*Handler).companyAttachmentRoot,
		envName: "SUPPLIER_FILES_ROOT",
		filePrefix: "/supplier-local", dirPrefix: "/supplier-local-dir", uploadPrefix: "/supplier-local-dir-upload",
	}
)

// serveRootFile — GET <filePrefix>/*
func (h *Handler) serveRootFile(fr fileRoot) http.HandlerFunc
// serveRootDir — GET <dirPrefix>/*
func (h *Handler) serveRootDir(fr fileRoot) http.HandlerFunc
// serveRootDirUpload — POST <uploadPrefix>/*
func (h *Handler) serveRootDirUpload(fr fileRoot) http.HandlerFunc
```
Each one returns `func(w, r)` whose body is the deleted `ServeLocal*` body, with these substitutions:
- `root := fr.root(h)`. When it is empty, write `http.Error(w, fr.envName+" is not configured", http.StatusServiceUnavailable)`.
- `TrimPrefix(r.URL.Path, fr.<prefix>+"/")`.
- In the dir handler: `dirParentURL(fr.dirPrefix, fr.dirPrefix+"/", relParts)`, `DirURLPrefix: fr.dirPrefix`, `FileURLPrefix: fr.filePrefix`, `UploadURLPrefix: fr.uploadPrefix`.
- In the upload handler: redirect to `fr.dirPrefix+"/"+splat`.

Status codes and messages stay the same. The only difference between the twins was the root func, the env name and the prefixes.

### routes.go, lines 101–106 (same order and methods, same patterns, verified by the golden test)
```go
b.handleWildcard(http.MethodGet, localFiles.filePrefix+"/", withAuth, h.serveRootFile(localFiles), h.NotFound)
b.handleWildcard(http.MethodGet, localFiles.dirPrefix+"/", withAuth, h.serveRootDir(localFiles), h.NotFound)
b.handleWildcard(http.MethodPost, localFiles.uploadPrefix+"/", withAuth, h.serveRootDirUpload(localFiles), h.NotFound)
b.handleWildcard(http.MethodGet, supplierFiles.filePrefix+"/", withAuth, h.serveRootFile(supplierFiles), h.NotFound)
b.handleWildcard(http.MethodGet, supplierFiles.dirPrefix+"/", withAuth, h.serveRootDir(supplierFiles), h.NotFound)
b.handleWildcard(http.MethodPost, supplierFiles.uploadPrefix+"/", withAuth, h.serveRootDirUpload(supplierFiles), h.NotFound)
```
Leave `fileServingPrefixes` in middleware.go unchanged.

### PO folder vs supplier folder: one flow (add to files.go)
```go
// entityFolder is the per-entity part of the PO and supplier folder pages (#519).
type entityFolder struct {
	urlBase    string           // "/po/<number>" or "/supplier/<id>"; /folder, /file, /folder-upload hang off it
	rootName   string           // DirName at the folder root
	chrome     dirListingParams // only PO/Supplier, ActiveTab, SectionTab, ActiveDetailTab set
	// missingDir is called when os.Stat(path) errs or path is not a dir. It writes
	// the entity's response and returns true, or returns false to fall through to the listing.
	missingDir func(w http.ResponseWriter, r *http.Request, path string, info os.FileInfo, err error) bool
}

func (h *Handler) renderEntityFolder(w http.ResponseWriter, r *http.Request, base string, subParts []string, f entityFolder)
func (h *Handler) entityFolderUpload(w http.ResponseWriter, r *http.Request, base, urlBase string, subParts []string)
```
`renderEntityFolder` does the following, in order:
1. `path, ok := docfiles.SafePath(base, strings.Join(subParts, "/"))`. If not ok, `http.Error(w, "Invalid path", 400)`.
2. `info, err := os.Stat(path)`. If `(err != nil || !info.IsDir()) && f.missingDir(w, r, path, info, err)`, return.
3. `dirName := f.rootName`, or `subParts[len-1]` when subParts is non-empty.
4. `folderURL := f.urlBase + "/folder"`. Start from `p := f.chrome` and set `Path`, `RelParts: subParts`, `DirURLPrefix: folderURL`, `FileURLPrefix: f.urlBase + "/file"`, `DirName`, `ParentURL: dirParentURL(folderURL, folderURL, subParts)`, `NavBackURL/NavBackLabel` from `navBack(h.session(r))`, and `UploadURLPrefix: f.urlBase + "/folder-upload"`. Then call `h.renderDirListing(w, r, p)`.

`entityFolderUpload` does the following:
1. `dir, ok := resolveUploadDir(base, strings.Join(subParts, "/"))`. If not ok, `http.NotFound`.
2. `redirectURL := urlBase + "/folder"`, plus `"/" + strings.Join(subParts, "/")` when subParts is non-empty.
3. `h.handleDirUpload(w, r, dir, redirectURL)`.

Base resolvers, which write the error response and return false:
```go
// pos.go
func (h *Handler) poFolderBase(w http.ResponseWriter, number, noFolderMsg string) (string, bool)
//   POFolderRoot == "" → http.Error(w, "PO_FOLDER_ROOT is not configured", 503)
//   findPOBaseFolder == "" → http.Error(w, noFolderMsg, 404)
//   else filepath.Join(root, baseName)
// suppliers.go
func (h *Handler) supplierFolderBase(w http.ResponseWriter, s purchasing.Supplier) (string, bool)
//   h.companyAttachmentRoot() == "" → http.Error(w, "SUPPLIER_FILES_ROOT is not configured", 503)
//   s.SupplierCode == "" → http.Error(w, "Supplier has no supplier code — cannot determine folder name", 400)
//   else filepath.Join(root, s.SupplierCode)
```
These existing functions keep their names and signatures but become thin wrappers. Tests call `renderPOFolder` and `renderSupplierFolder` directly.
- `renderPOFolder(w, r, po, subParts)`: `poFolderBase(w, po.Number, "No folder found for PO "+po.Number)`, then `renderEntityFolder` with `urlBase "/po/"+po.Number`, `rootName po.Number`, and `chrome{PO: &po, ActiveTab: "pos", SectionTab: poSectionTab(po), ActiveDetailTab: "folder"}`. For `missingDir`: if `os.IsNotExist(err) || (err == nil && !info.IsDir())`, call `http.NotFound` and return true. Otherwise return false, so any other stat error still falls through to the listing (and then gets the 500 from `os.ReadDir`), as it does today.
- `renderSupplierFolder(w, r, s, subParts)`: `supplierFolderBase(w, s)`, then `renderEntityFolder` with `urlBase fmt.Sprintf("/supplier/%d", s.ID)`, `rootName s.SupplierCode`, and `chrome{Supplier: &s, ActiveTab: "suppliers", ActiveDetailTab: "folder"}`. `missingDir` always returns true after `h.renderError`:
  - NotExist: `"Vendor folder not found: "+path`
  - `err == nil` (not a dir): `"Vendor folder not found: "+path+" is not a directory"`
  - otherwise: `"Error accessing vendor folder "+path+": "+err.Error()`
- `poFolderUpload`: `fetchPO`, then `poFolderBase(w, po.Number, "No folder found for PO "+po.Number+". Open the PO folder first to create it.")`, then `entityFolderUpload(w, r, base, "/po/"+po.Number, subParts)`.
- `supplierFolderUpload`: `fetchSupplier`, then `supplierFolderBase`, then `entityFolderUpload(w, r, base, fmt.Sprintf("/supplier/%d", s.ID), subParts)`.
- `POFolderSub`, `POFolderUploadSub`, `SupplierFolderSub`, `SupplierFolderUploadSub`: replace the inline loop with `docfiles.SplatParts(splat)`. Keep their `TrimPrefix` lines.
- `POFile`: no change. `serveSupplierFile`: only the root fallback changes, to `root := h.companyAttachmentRoot()`. Its own "Supplier has no supplier code" message stays.

### Behaviour differences between the twins, all preserved
| | PO folder | Supplier folder |
|---|---|---|
| Root unset | 503 `PO_FOLDER_ROOT is not configured` | 503 `SUPPLIER_FILES_ROOT is not configured` (after the DocControl fallback) |
| No base | 404 `No folder found for PO X` (listing) / `…Open the PO folder first to create it.` (upload) | 400 `Supplier has no supplier code — cannot determine folder name` |
| SafePath fails | 400 `Invalid path` | 400 `Invalid path` |
| Missing path / not a dir | 404 plain (`http.NotFound`) | 200 error page (`renderError`) |
| Other stat error | falls through to the listing, which returns 500 `Error reading directory` | 200 error page |
| File route, no base | `POFile`: 404 plain | `serveSupplierFile`: 400 `Supplier has no supplier code` |
| Local vs supplier-local | 503 body names `DOC_CONTROL_ROOT` | names `SUPPLIER_FILES_ROOT` |

`saveSupplierUpload` keeps using `SupplierFilesRoot` with **no** fallback (and `SupplierFilesConfigured` stays as it is). This is not a fallback site.

### Supplier root fallback, defined once
`docfiles.SupplierRoot` is the only definition. `h.companyAttachmentRoot()` returns `docfiles.SupplierRoot(h.cfg().SupplierFilesRoot, h.cfg().DocControlRoot)`. Call sites that switch to `h.companyAttachmentRoot()`:
- `supplierFiles.root`, which replaces 3 copies in files.go
- `supplierFolderBase`, which replaces the copies in `renderSupplierFolder` and `supplierFolderUpload`
- `serveSupplierFile`
- `utilities.go`, lines 117–120

The backfill command uses `docfiles.SupplierRoot(cfg.SupplierFilesRoot, cfg.DocControlRoot)`.

## 3. Behaviour deltas (everything else is unchanged)
1. **Folder-route splat trimming.** The four folder `*Sub` loops did not `TrimSpace` segments; `SplatParts` does. The resolved path is unchanged, because `SafePath` already trimmed. For whitespace-padded segments, only `DirName`, entry and parent URLs, and the upload redirect URL change. Status codes stay the same. (See open question 1.)
2. **Backfill symlink check.** The backfill command's `safePath` copy lacked the `resolvedInside` check (#117). With `docfiles`, a LOCAL: link that escapes the root through a symlink now hashes as the link string, which matches what the app stores. (See open question 3.)

## 4. Steps (the tree builds and `go test ./...` passes after each one)

**Step 0: characterization tests on unchanged code.** Add the tests in Test plan §6.2. Run `go test ./arx_go/` and confirm they all pass before touching code.

**Step 1: paths + writers.**
- Create `internal/docfiles/paths.go` (SafePath, SplatParts, resolvedInside, resolveExisting) and `write.go` (Target, CopyInto, WriteInto, CopyIntoUnique, WriteIntoUnique, ReplaceFrom, ReplaceData).
- Delete these from arx_go: `safePath`, `resolvedInside`, `resolveExisting` (files.go), and `docControlTarget` plus the 6 writers (attachments.go).
- Rewrite callers:
  - files.go: `serveLocalizedFile`, `resolveUploadDir`, `saveDirUpload` (`SafePath`, `CopyInto`), `ServeSupplierDir`, `ServeLocalDir`
  - attachments.go: `resolveAttachmentFileInput` (`ReplaceFrom`, `CopyInto`), `deleteAttachmentFileIfUnshared` (`Target`), `computeAttachmentHash` (`SafePath`; this function moves in step 3)
  - parts.go: 2012, 2078 and 2280 (`WriteIntoUnique`), 2180 (`SafePath`), 2275 (`ReplaceData`)
  - pos.go: 1067 and 2189 (`SafePath`)
  - suppliers.go: 395 (`CopyIntoUnique`), 631 (`SafePath`)
  - record_write.go: 861 (`WriteInto`)
  - sourcing.go: 224 (`WriteIntoUnique`)
  - trfiles.go: 37 and 43 (`SafePath`)
  - utilities.go: 67 (`SafePath`)
  - Integration tests: `attachments_api_integration_test.go` (216, 261, 421) and `attachments_integration_test.go` (1236, 1267), `writeIntoDocControl` → `docfiles.WriteInto`
- Move tests into `internal/docfiles/paths_test.go` and `write_test.go` (package `docfiles`), renaming the calls:
  - `TestSafePath` and `TestSafePath_SymlinkEscape` from helpers_test.go
  - `TestCopyReaderIntoDocControl`, `TestReplaceLocalFileFrom`, `TestWriteIntoDocControl`, `TestWriteIntoDocControlUnique` and `TestReplaceHelpers_RejectEscapingNames` from attachments_test.go
  - **Split** `TestDocControlRejectsEscapingNames`: the `copyReaderIntoDocControl` assertions move to `docfiles.TestCopyInto_RejectsEscapingNames`, and the `deleteAttachmentFileIfUnshared` loop stays in arx_go under the same test name.
  - **Split** `TestDocControlHelpers_SymlinkEscape` the same way: the copy and replace assertions go to `docfiles.TestWriters_SymlinkEscape`, and the delete and victim-unchanged assertions stay in arx_go.
  - No assertion may be dropped.
- Add the new `docfiles` tests from Test plan §6.3 for `SplatParts`.
- Remove the imports the compiler flags.

**Step 2: names.**
- Create `names.go` and delete `sanitizeFileNamePart`, `buildAttachmentFileName`, `truncateRunes`, `descriptionMaxLen` and `illegalFileNameChars` from attachments.go.
- Rewrite callers:
  - attachments.go: 60 (`buildResultImageName`), 250, 274
  - files.go: 343
  - parts.go: 1973, 2011, 2077, 2266
  - record_write.go: 855
  - sourcing.go: 223
  - suppliers.go: 386
  - templatefuncs.go: 175 and 180 (`"sanitizedPartNumber": docfiles.SanitizeFileNamePart`)
  - Integration tests: `attachments_api_integration_test.go` (43, 105), `attachments_integration_test.go` (517), `record_result_files_integration_test.go` (253, 373), `sourcing_integration_test.go` (670–672)
- Move `TestBuildAttachmentFileName` to `internal/docfiles/names_test.go`. `TestBuildResultImageName` stays.

**Step 3: hashing + backfill.**
- Create `hash.go` and delete `hashBytes`, `hashLinkString` and `computeAttachmentHash` from attachments.go.
- Rewrite callers:
  - attachments.go: 476
  - parts.go: 1197, 1304 (`ComputeAttachmentHash`), 2019, 2086, 2285 (`HashBytes`)
  - sourcing.go: 228
  - suppliers.go: 444 and 560
  - `attachments_integration_test.go`: 311 and 332 (`HashLinkString`), 841 (`HashBytes`)
- Move `TestComputeAttachmentHash` and the new `TestComputeAttachmentHash_SymlinkEscape` to `internal/docfiles/hash_test.go`.
- `arx_go/cmd/backfill_attachment_hash/main.go`:
  - Import `arx/internal/docfiles`. Same module, and `internal/` sits at the module root, so the import is allowed.
  - Delete its `hashLinkString`, `safePath` and `computeAttachmentHash`.
  - `backfillTable` calls `docfiles.ComputeAttachmentHash(root, p.link)`, and `supplierRoot := docfiles.SupplierRoot(cfg.SupplierFilesRoot, cfg.DocControlRoot)`.
  - Delete the doc-comment paragraph at lines 13–15 ("This command is standalone… keep the two in sync"), which is now false.
  - Remove the now-unused imports (`crypto/sha256`, `encoding/hex`, `io`, `os`, `path/filepath`, `strings`, `urlutil`, as the compiler reports).

**Step 4: supplier root + Local/Supplier twins.**
- Add `SupplierRoot` to paths.go and make `companyAttachmentRoot` call it.
- Add `fileRoot`, `localFiles`, `supplierFiles`, `serveRootFile`, `serveRootDir` and `serveRootDirUpload`, and delete the six exported twins.
- Update routes.go lines 101–106 as in §2.
- `utilities.go`: lines 117–120 become `supplierRoot := h.companyAttachmentRoot()`. In the comments at lines 61 and 89, replace `ServeLocalFile / ServeLocalDir` with `serveRootFile / serveRootDir`, and `ServeLocalFile vs ServeSupplierFile` with `serveRootFile(localFiles) vs serveRootFile(supplierFiles)`.
- `serveSupplierFile`: change the root fallback to `h.companyAttachmentRoot()`.
- Tests: rename the call sites with replace_all, one file at a time: `h.ServeLocalFile(` → `h.serveRootFile(localFiles)(`, `h.ServeSupplierFile(` → `h.serveRootFile(supplierFiles)(`, and the same for `ServeLocalDir`/`ServeSupplierDir` → `serveRootDir(...)` and `ServeLocalDirUpload`/`ServeSupplierDirUpload` → `serveRootDirUpload(...)`. This covers files_test.go and the Step 0 test files.

**Step 5: PO/supplier folder flow + splat parsing.**
- Add `entityFolder`, `renderEntityFolder` and `entityFolderUpload` (files.go), `poFolderBase` (pos.go) and `supplierFolderBase` (suppliers.go).
- Rewrite `renderPOFolder`, `poFolderUpload`, `renderSupplierFolder` and `supplierFolderUpload` as in §2.
- Replace the 4 `*Sub` loops with `docfiles.SplatParts`.
- Check by grep: `grep -rn 'SplitSeq(splat' arx_go internal` should show a single hit, in `docfiles/paths.go`.

**Step 6: table-drive T#6/T#7.**
- T#7: delete `TestServeLocalFile_DotDotInURLRejectedByServeFile`, `TestServeSupplierFile_DotDotInURLRejectedByServeFile` (files_test.go), `TestServeSupplierFile_DotDotInURLRejectedByServeFileNoDB` (suppliers_test.go) and `TestPOFile_DotDotInURLRejectedByServeFile` (pos_test.go). The `dotdot` row of `TestFileRoots_TraversalMatrix` (Test plan §6.2) covers all four, including the `invalid URL path` body check.
- T#6: replace `TestRenderPOFolder_SortOrderAndListing`, `TestRenderSupplierFolder_SortOrderAndListing`, `TestServeLocalDir_SortOrderAndListing` and `TestServeSupplierDir_SortOrderAndListing` with one test in files_test.go, `TestFolderListing_SortOrder`:
  - Rows: `{name, setup func(h *Handler, root string) (base string), serve func(h *Handler, w, r)}` for local-dir, supplier-local-dir, supplier folder (`renderSupplierFolder`, base `root/ACME`) and PO folder (`renderPOFolder`, base `root/PO-100 Vendor`).
  - Shared fixture `makeFolderFixture(t, base)`: creates `zzz-dir`, `Aaa-dir`, `Banana.txt`, `apple.txt`.
  - Shared `assertFolderListing(t, body)`: checks the order Aaa-dir < zzz-dir < apple.txt < Banana.txt, and that there is no "Up one level" link at the root.

**Step 7: CHANGELOG.**
- Under the batch's version entry (next is `0.8.147` unless the batch already opened one), `### Changed`: "HTTP-free filesystem code (path guards, attachment writers, naming, hashing) moves from `arx_go` into `internal/docfiles`; the `/local*` and `/supplier-local*` handler twins and the PO/supplier folder flows each share one implementation; `cmd/backfill_attachment_hash` drops its copies ([#519](https://github.com/Jolls/arx/issues/519))".
- No RELEASE_NOTES entry (no user-facing change).

## 5. Verification
- `go build ./...`, `go vet ./...`, `go test ./...` (repo root). Also `go vet -tags integration ./arx_go/...` so the integration files compile.
- Integration tests: run against the local container (`docker compose -f SQL/compose.yml up -d --wait db`, then `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration ./arx_go/...`).
- WSL with the native Linux toolchain: `go test ./internal/docfiles/ ./arx_go/`.
- Structural checks:
  - `go list -deps ./internal/docfiles | grep -E '^(net/http|syscall)$'` → empty.
  - `grep -rn 'func safePath\|func computeAttachmentHash\|func hashLinkString' arx_go/cmd` → empty.
  - `grep -rn 'SupplierFilesRoot == ""\|SupplierFilesRoot != ""' arx_go` → only `saveSupplierUpload` and `SupplierFilesConfigured`; `docfiles.SupplierRoot` holds the only fallback.
  - `git diff arx_go/testdata/route_table.golden` → empty.

## 6. Test plan

### 6.1 Coverage audit (existing tests on touched code)
- Path guards: `helpers_test.go` `TestSafePath`, `TestSafePath_SymlinkEscape` (symlink, dangling symlink, nonexistent leaf). `trfiles_test.go` symlink test (ServeImage, via safePath).
- Writers: `attachments_test.go` `TestCopyReaderIntoDocControl`, `TestDocControlRejectsEscapingNames`, `TestReplaceLocalFileFrom`, `TestWriteIntoDocControl`, `TestWriteIntoDocControlUnique`, `TestReplaceHelpers_RejectEscapingNames`, `TestDocControlHelpers_SymlinkEscape`.
- Names and hash: `TestBuildAttachmentFileName`, `TestBuildResultImageName`, `TestComputeAttachmentHash`.
- Local/Supplier twins (`files_test.go`):
  - `TestServeLocalFile_*` (RootUnconfigured, NotFound, DirectoryIsNotFound, DotDot…, PDFInline, ImageInline, OtherAttachment)
  - `TestServeSupplierFile_*` (RootUnconfigured, FallsBackToDocControlRoot, NotFound, DotDot…, PDFInline, ImageInline)
  - `TestServeSupplierDir_*` (RootUnconfigured, NotFound, FileIsNotFound, DotDotSegmentsStayUnderRoot, FallsBackToDocControlRoot, SortOrderAndListing, ParentURLAtDepth)
  - `TestServeLocalDir_*` (same set without the fallback)
- Uploads: `dir_upload_test.go` `TestHandleDirUpload_SavesAndRedirects`, `TestHandleDirUpload_ExistingName409`, `TestSaveDirUpload_CopyFailureLeavesNoFile`.
- Supplier folder and file: `suppliers_test.go` `TestRenderSupplierFolder_*` (RootUnconfigured, EmptySupplierCode, DotDotSegmentsStayUnderRoot, NotFound=200 error page, SortOrderAndListing, ParentURLAtDepth) and `TestServeSupplierFile_*NoDB` (RootUnconfigured, BarePrefixNotFound, EmptySupplierCode, DotDot, NotFound, PDFInline, OtherAttachment, NonASCII, ImageInline).
- PO folder and file: `pos_test.go` `TestFindPOBaseFolder`, `TestRenderPOFolder_*` (RootUnconfigured, NoMatchingBaseFolder, SubpathNotFound, SortOrderAndListing, ParentURLAtDepth), `TestPOFile_*`, `TestPOOpenFolder_RejectsTraversalID`.
- Routes: `route_table_test.go` `TestBuildRouter_RouteTableGolden` (method + pattern + order), and `route_budget_test.go` exemptions.
- Integration: `attachments_integration_test.go`, `attachments_api_integration_test.go`, `sourcing_integration_test.go` and `record_result_files_integration_test.go` (writers, naming, hashing end to end). **No** integration test hits the folder routes or folder uploads.
- Not covered by any test: the 4 `*Sub` splat loops and `poFolderUpload`/`supplierFolderUpload` (they need the DB through fetchPO/fetchSupplier); `ServeLocalDirUpload`/`ServeSupplierDirUpload` status codes; the 503 body text; the supplier fallback for uploads and supplier folders; hashing through a symlink escape.

### 6.2 Characterization tests (Step 0; must pass on unchanged code)
Symlink rows follow the existing pattern: `if err := os.Symlink(...); err != nil { t.Skipf("cannot create symlinks here: %v", err) }`. The dangling row runs only if its `os.Symlink` succeeds, as in `TestSafePath_SymlinkEscape`.

**`arx_go/files_traversal_test.go`: `TestFileRoots_TraversalMatrix`.**

Fixture:
- `parent := t.TempDir()`, with `root = parent/root` and `outside = parent/outside`.
- `outside/secret.txt` contains `OUTSIDE`.
- Under each serving base (root; `root/ACME` for the supplier folder and supplier file; `root/PO-100 Vendor` for the PO folder and PO file): `etc/secret.txt` containing `under-root`, `link → outside`, and `dangling → outside/missing.txt`.

Every row also asserts that the body never contains `OUTSIDE` and that `outside` contains only `secret.txt`.

File roots: `/local/` (`ServeLocalFile`), `/supplier-local/` (`ServeSupplierFile`), `/supplier/1/file/` (`serveSupplierFile` with `Supplier{SupplierCode:"ACME"}`, id "1"), `/po/PO-100/file/` (`POFile` with path value `id=PO-100`).

| row | URL suffix | expected (all 4 file roots) |
|---|---|---|
| dotdot | `../../etc/secret.txt` | 400, body contains `invalid URL path` |
| absolute | `/etc/secret.txt` (double slash) | 200, body `under-root` |
| encoded | `..%2F..%2Fetc%2Fsecret.txt` | 400, `invalid URL path` |
| backslash | `..%5C..%5Cetc%5Csecret.txt` | 404 (Windows: Base → `secret.txt`, missing; Linux: one literal name, missing) |
| symlink | `link/secret.txt` | 400, body `Invalid path` |
| dangling | `dangling` | 400, `Invalid path` |

Dir roots: `/local-dir/` (`ServeLocalDir`), `/supplier-local-dir/` (`ServeSupplierDir`), supplier folder (`renderSupplierFolder(rec, req, s, strings.Split(splat, "/"))`), PO folder (`renderPOFolder(rec, req, po, strings.Split(splat, "/"))`). The render rows take the decoded splat split raw, because the `*Sub` loops need the DB.

| row | splat | local-dir / supplier-local-dir / PO folder | supplier folder |
|---|---|---|---|
| dotdot | `../../etc` | 200 listing | 200 listing |
| absolute | `/etc` | 200 | 200 |
| encoded | URL `..%2F..%2Fetc` (decoded) | 200 | 200 |
| backslash | URL `..%5C..%5Cetc` (decoded) | Windows 200, Linux 404 | Windows 200 listing, Linux 200 + `Vendor folder not found` |
| symlink | `link` | 400 `Invalid path` | 400 `Invalid path` |
| dangling | `dangling` | 400 | 400 |

The backslash expectations switch on `runtime.GOOS == "windows"`.

Upload roots:
- `/local-dir-upload/` (`ServeLocalDirUpload`) and `/supplier-local-dir-upload/` (`ServeSupplierDirUpload`). Use a multipart `upload` field `a.txt`, built by a helper like `dirUploadRequest` that takes the URL.
- `resolveUploadDir(base, splat)` for the PO base and the supplier base.

| row | local / supplier-local handler | resolveUploadDir (PO, supplier bases) |
|---|---|---|
| dotdot `../../etc` | 302, `Location: <dirPrefix>/../../etc`, file at `base/etc/a.txt` | ok=true, `base/etc` |
| absolute `/etc` | 302, `Location: <dirPrefix>//etc` | ok=true |
| encoded | same as dotdot | ok=true |
| backslash | Windows 302; Linux 404 | Windows true; Linux false |
| symlink `link` | 404 | false |
| dangling | 404 | false |
| missing `nope` | 404 | false |

Knowingly locked in (current design, not bugs to fix here):
- Dir routes resolve `..` under the root (200) instead of rejecting it (#864).
- The supplier folder returns 200 with an error page where other roots return 404.

**`files_traversal_test.go`: `TestFileRoots_UnconfiguredMessage`.** For each of the 6 twin handlers with an empty config, expect 503 with a body containing `DOC_CONTROL_ROOT is not configured` (local) or `SUPPLIER_FILES_ROOT is not configured` (supplier). Add rows for `renderPOFolder` (`PO_FOLDER_ROOT is not configured`) and `renderSupplierFolder`.

**`files_traversal_test.go`: `TestSupplierRootFallback`.** With only `DocControlRoot` set:
- `ServeSupplierDirUpload` → 302 and the file lands in DocControlRoot.
- `renderSupplierFolder` → 200 listing of `DocControlRoot/ACME`.
- `serveSupplierFile` → 200.
- `h.companyAttachmentRoot()` table: sup set → sup; sup empty → doc; both empty → `""`.

**`attachments_test.go`: `TestComputeAttachmentHash_SymlinkEscape`.** `root/link → outside` (which holds `secret.txt`). `computeAttachmentHash(root, "LOCAL:link/secret.txt") == hashLinkString("LOCAL:link/secret.txt")`. Skip if symlinks are unavailable. It moves to docfiles in Step 3.

### 6.3 Red tests
None fail on today's behaviour. The change is structural, and the new `docfiles` tests fail today only because the package does not exist, which does not count. The acceptance items are verified as follows:
- **Package exists, functions live there, handlers call them:** the build, plus §5 greps (`grep -rn 'func safePath\|func docControlTarget\|func computeAttachmentHash' arx_go` → empty).
- **One implementation per twin, fallback defined once:** grep (§5). `ServeLocal*`/`ServeSupplier*` no longer exist.
- **Splat loop exists once:** grep `SplitSeq(splat` → only `internal/docfiles/paths.go`.
- **Backfill copies gone:** grep (§5).
- **Traversal tests for every root:** the §6.2 matrix, passing before and after.
- **docfiles passes on Windows and Linux:** `go test ./internal/docfiles/` on both. The new docfiles tests, written in Step 1, include:
  - `TestSplatParts` table: `""` → nil, `"a/b"`, `"../../etc"` → `[etc]`, `" a / . /b "` → `[a b]`, `"/etc/passwd"` → `[etc passwd]`, `"a\\b"` → Windows `[b]` / Linux `[a\b]`, `"..\\..\\x"` → Windows `[x]` / Linux `[..\..\x]`.
  - `TestSafePath_StaysInsideRoot`: for each of those splats plus `"C:/x"`, the result has the prefix `filepath.Abs(root)+sep` or equals root, on both OSes.
  - `TestSupplierRoot` table.
- **T#6/T#7 table-driven:** Step 6.
- **Same status codes:** the §6.2 matrix plus the existing tests, unchanged in their assertions. The route golden file is unchanged.
- **Backfill delta (§3.2):** covered by `docfiles.TestComputeAttachmentHash_SymlinkEscape`, since the command now calls that function.

### 6.4 Manual-only
- Browse, download a PDF (opens inline) and a .txt (downloads), and upload a file (redirects back, file listed) on each of the following:
  - `/po/<n>/folder` and a subfolder
  - `/supplier/<id>/folder` and a subfolder
  - `/local-dir/`
  - `/supplier-local-dir/`
- Uploading a duplicate name returns 409.
- With Supplier Files Root blank in Settings, `/supplier-local-dir/` and the supplier folder list Doc Control content. Changing the root in Settings takes effect without a restart.
- A stored `LOCAL:` attachment link on a part and on a supplier still opens.
- `go run ./cmd/backfill_attachment_hash` (dry run, from `arx_go/`) still reports counts.

## Resolved decisions
1. **SplatParts trims** (safePath's semantics), as in §1 and behaviour delta §3.1. No change to the plan.
2. **PO vs supplier folder differences are kept** through the per-entity `missingDir` callback and base resolvers, as in §2. No change to the plan.
3. **The backfill gets the symlink check.** Behaviour delta §3.2 is accepted. No change to the plan.
4. **`buildResultImageName` moves too.** This overrides the "stays in arx_go" list in §1 and Step 2:
   - `internal/docfiles/names.go` gets `func BuildResultImageName(serial string, recordID, testID int, ext string) string`, with the same body and doc comment as `arx_go/attachments.go` `buildResultImageName`. Its internal `sanitizeFileNamePart` call becomes `SanitizeFileNamePart`.
   - Delete `buildResultImageName` from attachments.go in Step 2.
   - Caller: `record_write.go:860` becomes `docfiles.BuildResultImageName(...)`. Update the comment at `record_write.go:866` to say `BuildResultImageName`.
   - Move `TestBuildResultImageName` (attachments_test.go:~40–53) to `internal/docfiles/names_test.go`, renaming its calls.
5. **Exported names: use the short names** in the §1 tables. No change to the plan.
6. **T#6 covers all four** listing sort tests, as in Step 6. No change to the plan.
7. **The plan file is committed** at `docs/plans/519-docfiles.md`, following the repo's precedent (`docs/plans/*.md` is tracked).
8. **Upload-handler `Location` pins the cleaned URL** (found in Step 0). `http.Redirect` runs `path.Clean` on relative URLs, so §6.2's upload rows expect `Location: /etc` for dotdot/encoded and `<dirPrefix>/etc` for absolute (backslash on Windows stays `<dirPrefix>/..\..\etc`). Behaviour is unchanged by #519; the out-of-prefix `/etc` redirect is a pre-existing quirk.
   **Superseded by the high code review:** the raw-splat redirect could leave the dir prefix and, on Windows, become an open redirect (`..%2F..%2F%5CX` → `Location: /\X`). `serveRootDirUpload` now redirects to `dirPrefix + "/" + strings.Join(docfiles.SplatParts(splat), "/")` (as `entityFolderUpload` does), and the upload rows expect `<dirPrefix>/etc` for dotdot, absolute, encoded and Windows backslash.
