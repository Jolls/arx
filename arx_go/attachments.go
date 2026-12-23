package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"maps"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"arx/internal/attachments"
	"arx/internal/docfiles"
	"arx/internal/parts"
	"arx/internal/urlutil"
)

// errLocalLinkEscapes is the form error shown when a LOCAL: link would point
// outside the Doc Control root (absolute path or "..").
const errLocalLinkEscapes = "A LOCAL: link must be a relative path inside the Doc Control folder (no leading \\ or / and no \"..\")."

// attachmentFileInput carries the outcome of resolveAttachmentFileInput: the
// file_name value to store, or a reason (error / import collision) the
// caller must surface to the user instead of saving.
type attachmentFileInput struct {
	FileName  string
	Collision map[string]string
	ErrMsg    string
	Imported  bool // FileName is a new file this request copied into Doc Control
}

// attachmentUploads returns the files submitted under the given multipart form
// field, or nil when none were submitted. It returns a slice (not a single
// file) so a future multi-file upload can accept multiple files per submission
// without reshaping the callers' contract; today every caller uses only the
// first entry. Does not call r.ParseMultipartForm — the CSRF middleware
// (RequireCsrfOnPost) already parses the body ahead of every handler.
func attachmentUploads(r *http.Request, field string) []*multipart.FileHeader {
	if r.MultipartForm == nil || r.MultipartForm.File == nil {
		return nil
	}
	return r.MultipartForm.File[field]
}

// attachmentUploadSource abstracts a single pending file's bytes for
// resolveAttachmentFileInput, so the same resolution logic serves both a live
// multipart upload (single-file Create/Update) and a file staged to disk from
// an earlier multi-file batch POST that's resuming after a collision decision
// (#70) — its bytes no longer live in any *http.Request by the time of resume.
type attachmentUploadSource struct {
	ext  string
	open func() (io.ReadCloser, error)
}

// multipartUploadSource wraps a directly-submitted upload.
func multipartUploadSource(fh *multipart.FileHeader) attachmentUploadSource {
	return attachmentUploadSource{
		ext:  filepath.Ext(fh.Filename),
		open: func() (io.ReadCloser, error) { return fh.Open() },
	}
}

// stagedUploadSource wraps a file previously staged to disk by
// startAttachmentBatch, resumed after a collision decision (#70).
func stagedUploadSource(path string) attachmentUploadSource {
	return attachmentUploadSource{
		ext:  filepath.Ext(path),
		open: func() (io.ReadCloser, error) { return os.Open(path) },
	}
}

// resolveAttachmentFileInput inspects the form for either a manual FILFileName
// value, an uploaded file, or a link_existing carry-over from a prior
// collision, shared by PartAttachmentCreate and PartAttachmentUpdate.
// replaceName, when non-empty, is the current LOCAL: file (already stripped
// of its prefix) that this same row is replacing; if the newly generated name
// matches it exactly, docfiles.ReplaceFrom is used instead of
// docfiles.CopyInto so the row's own file is swapped in place rather
// than reported as a false collision against itself. replaceName is always
// empty for Create, so this branch never affects that path. upload is nil
// when the caller has no pending file (manual FILFileName / link_existing).
// allowLinkExisting must be false when resolving a later file in a batch
// resumed after a "Link to existing file" decision (#70): the resume POST's
// link_existing=1/link_name form values apply only to the one file that
// collided, but the same *http.Request is reused for every file
// imported afterward — without this, every subsequent file in the batch
// would also be silently linked to that same colliding name instead of
// being imported from its staged bytes.
func (h *Handler) resolveAttachmentFileInput(ctx context.Context, r *http.Request, partID int, rev, category, comment, replaceName string, upload *attachmentUploadSource, allowLinkExisting bool) attachmentFileInput {
	if allowLinkExisting && fv(r, "link_existing") == "1" {
		name := docfiles.SanitizeFileNamePart(filepath.Base(fv(r, "link_name")))
		target, err := docfiles.Target(h.cfg().DocControlRoot, name)
		if err != nil {
			return attachmentFileInput{ErrMsg: "That file no longer exists in Doc Control."}
		}
		if _, err := os.Stat(target); err != nil {
			return attachmentFileInput{ErrMsg: "That file no longer exists in Doc Control."}
		}
		return attachmentFileInput{FileName: "LOCAL:" + name}
	}

	if upload == nil {
		link := urlutil.NormalizeLink(fv(r, "FILFileName"))
		if urlutil.LocalLinkEscapes(link) {
			return attachmentFileInput{ErrMsg: errLocalLinkEscapes}
		}
		return attachmentFileInput{FileName: link}
	}
	if h.cfg().DocControlRoot == "" {
		return attachmentFileInput{ErrMsg: "DOC_CONTROL_ROOT is not configured; cannot import files."}
	}
	p, err := h.fetchPartBasic(ctx, partID)
	if err != nil {
		return attachmentFileInput{ErrMsg: h.userErr("Error loading part", err)}
	}
	name := docfiles.BuildAttachmentFileName(p.PartNumber, rev, p.Description, category, upload.ext)
	f, err := upload.open()
	if err != nil {
		return attachmentFileInput{ErrMsg: h.userErr("Error reading upload", err)}
	}
	defer f.Close()

	if replaceName != "" && strings.EqualFold(name, replaceName) {
		if err := docfiles.ReplaceFrom(h.cfg().DocControlRoot, name, f); err != nil {
			return attachmentFileInput{ErrMsg: h.userErr("Error replacing file", err)}
		}
	} else {
		existed, err := docfiles.CopyInto(h.cfg().DocControlRoot, name, f)
		if err != nil {
			return attachmentFileInput{ErrMsg: h.userErr("Error copying file", err)}
		}
		if existed {
			return attachmentFileInput{Collision: map[string]string{
				"Name":     name,
				"Category": category, "Rev": rev, "OrderID": fv(r, "order_id"),
				"Comment": comment, "VendorScope": fv(r, "vendor_scope"),
			}}
		}
		return attachmentFileInput{FileName: "LOCAL:" + name, Imported: true}
	}
	return attachmentFileInput{FileName: "LOCAL:" + name}
}

// batchDirPrefix names every temp directory created by a multi-file
// attachment batch (#70), so a client-supplied batch_dir value can be
// verified to be one of ours before anything touches the filesystem with it.
const batchDirPrefix = "arx-attach-batch-"

// stagedFileNamePattern matches the "NNN.ext" names startAttachmentBatch
// gives staged files. Used to validate a client-supplied batch_remaining
// value before joining it onto a filesystem path.
var stagedFileNamePattern = regexp.MustCompile(`^[0-9]{3}[A-Za-z0-9.]*$`)

// batchPartIDMarker is the name of the file startAttachmentBatch writes
// inside its temp dir recording which part the batch belongs to, so a
// forged/stale batch_dir posted to a different part's attachments page is
// rejected instead of importing staged files under the wrong part (#70).
const batchPartIDMarker = ".part_id"

// isBatchTempDir reports whether dir is exactly one of ours — a direct child
// of the OS temp directory, named with batchDirPrefix, that still exists —
// and was created for partID.
func isBatchTempDir(dir string, partID int) bool {
	if !strings.HasPrefix(filepath.Base(dir), batchDirPrefix) {
		return false
	}
	if filepath.Dir(dir) != filepath.Clean(os.TempDir()) {
		return false
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return false
	}
	marker, err := os.ReadFile(filepath.Join(dir, batchPartIDMarker))
	return err == nil && string(marker) == strconv.Itoa(partID)
}

// startAttachmentBatch handles a multi-file Add Attachment submission (#70).
// categories holds one category per file in ups, same order — batch files
// need their own category (rather than the single-file form's one shared
// Category field) because docfiles.BuildAttachmentFileName only varies by
// category/rev/ext, so two files in one batch sharing a category (and
// extension) would generate identical names and collide with each other,
// not just with pre-existing files.
// Every uploaded file is staged to its own temp file, named "<3-digit
// index><ext>" in submission order, before any import runs — a mid-batch
// collision re-renders the page (a fresh request), and the original
// multipart upload's bytes do not survive that. Only the extension is staged
// per name because docfiles.BuildAttachmentFileName never uses the original filename.
func (h *Handler) startAttachmentBatch(w http.ResponseWriter, r *http.Request, id int, rev, comment string, oID, supplierPartID, mfgPartID *int, ups []*multipart.FileHeader, categories []string) {
	dir, err := os.MkdirTemp("", batchDirPrefix)
	if err != nil {
		h.renderError(w, r, h.userErr("Error starting import", err))
		return
	}
	if err := os.WriteFile(filepath.Join(dir, batchPartIDMarker), []byte(strconv.Itoa(id)), 0600); err != nil {
		os.RemoveAll(dir)
		h.renderError(w, r, h.userErr("Error starting import", err))
		return
	}
	staged := make([]string, 0, len(ups))
	for i, fh := range ups {
		name := fmt.Sprintf("%03d%s", i, filepath.Ext(fh.Filename))
		src, err := fh.Open()
		if err != nil {
			os.RemoveAll(dir)
			h.renderError(w, r, h.userErr("Error reading upload", err))
			return
		}
		dst, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			src.Close()
			os.RemoveAll(dir)
			h.renderError(w, r, h.userErr("Error staging upload", err))
			return
		}
		_, copyErr := io.Copy(dst, src)
		src.Close()
		dst.Close()
		if copyErr != nil {
			os.RemoveAll(dir)
			h.renderError(w, r, h.userErr("Error staging upload", copyErr))
			return
		}
		staged = append(staged, name)
	}
	h.importAttachmentBatch(w, r, batchCtx{id, rev, comment, oID, supplierPartID, mfgPartID, dir, len(staged)}, staged, categories, false)
}

// resumeAttachmentBatch continues a batch after a collision decision posted
// back from the collision page (#70): "Link to existing file" (link_existing=1,
// batch_remaining/batch_categories include the colliding file so it's
// retried and resolved via the link_existing branch above) or "Cancel"
// (batch_remaining is empty, aborting the rest of the batch — files already
// imported stay imported). dir, remaining, and their categories are
// client-supplied (hidden form fields) and are validated before any
// filesystem access or DB write.
func (h *Handler) resumeAttachmentBatch(w http.ResponseWriter, r *http.Request, id int, rev, comment string, oID, supplierPartID, mfgPartID *int, dir string) {
	if !isBatchTempDir(dir, id) {
		h.renderError(w, r, "This import batch has expired or is invalid. Please re-select your files.")
		return
	}
	total, err := strconv.Atoi(fv(r, "batch_total"))
	if err != nil || total <= 0 {
		os.RemoveAll(dir)
		h.renderError(w, r, "This import batch has expired or is invalid. Please re-select your files.")
		return
	}
	var remaining []string
	if v := fv(r, "batch_remaining"); v != "" {
		remaining = strings.Split(v, ",")
	}
	for _, name := range remaining {
		if !stagedFileNamePattern.MatchString(name) {
			os.RemoveAll(dir)
			h.renderError(w, r, "This import batch has expired or is invalid. Please re-select your files.")
			return
		}
	}
	var categories []string
	if v := fv(r, "batch_categories"); v != "" {
		categories = strings.Split(v, ",")
	}
	if len(categories) != len(remaining) {
		os.RemoveAll(dir)
		h.renderError(w, r, "This import batch has expired or is invalid. Please re-select your files.")
		return
	}
	for _, category := range categories {
		if category == "" || isGeneratedCategory(category) {
			os.RemoveAll(dir)
			h.renderError(w, r, "This import batch has expired or is invalid. Please re-select your files.")
			return
		}
	}
	h.importAttachmentBatch(w, r, batchCtx{id, rev, comment, oID, supplierPartID, mfgPartID, dir, total}, remaining, categories, true)
}

// batchCtx is what every file of one attachment batch shares (#70).
type batchCtx struct {
	id                             int
	rev, comment                   string
	oID, supplierPartID, mfgPartID *int
	dir                            string
	total                          int
}

// importAttachmentBatch imports staged[i] under categories[i], one file at a
// time in submission order (#70). A collision stops the loop and re-renders
// the attachments page with the colliding file onward (staged[i:] and
// categories[i:]) encoded into ImportCollision, so the "Link to existing" POST
// retries that file and resumes via resumeAttachmentBatch. bc.dir is removed
// once every file is imported or an error (not a collision) aborts the batch.
// allowLinkExisting is true only when staged[0] is the file a "Link to
// existing file" resume POST is retrying: r's link_existing=1/link_name values
// apply to that one file only, so later files are resolved without them.
func (h *Handler) importAttachmentBatch(w http.ResponseWriter, r *http.Request, bc batchCtx, staged, categories []string, allowLinkExisting bool) {
	for i := range staged {
		upload := stagedUploadSource(filepath.Join(bc.dir, staged[i]))
		in := h.resolveAttachmentFileInput(r.Context(), r, bc.id, bc.rev, categories[i], bc.comment, "", &upload, allowLinkExisting && i == 0)
		if in.ErrMsg != "" {
			os.RemoveAll(bc.dir)
			h.renderPartAttachments(w, r, map[string]any{"Error": in.ErrMsg})
			return
		}
		if in.Collision != nil {
			in.Collision["BatchDir"] = bc.dir
			in.Collision["BatchTotal"] = strconv.Itoa(bc.total)
			in.Collision["BatchIndex"] = strconv.Itoa(bc.total - len(staged) + i + 1)
			// For "Link to existing file": resume must retry staged[i] itself
			// (this time taking the link_existing branch), so the list from the
			// current file onward is what that form's batch_remaining/
			// batch_categories post.
			in.Collision["BatchRemaining"] = strings.Join(staged[i:], ",")
			in.Collision["BatchCategories"] = strings.Join(categories[i:], ",")
			h.renderPartAttachments(w, r, map[string]any{"ImportCollision": in.Collision})
			return
		}
		// Batch imports record the hash but do not warn on a duplicate (#71): the
		// mid-batch collision-resume state machine is already the most intricate
		// code in this file, and a second interrupt state would double it.
		hash := docfiles.ComputeAttachmentHash(h.cfg().DocControlRoot, in.FileName)
		if err := h.insertAttachmentRow(r.Context(), bc.id, in.FileName, bc.rev, categories[i], bc.oID, bc.comment, bc.supplierPartID, bc.mfgPartID, hash); err != nil {
			os.RemoveAll(bc.dir)
			h.renderError(w, r, h.userErr("Error adding attachment", err))
			return
		}
	}
	os.RemoveAll(bc.dir)
	http.Redirect(w, r, fmt.Sprintf("/part/%d/attachments", bc.id), http.StatusFound)
}

// deleteAttachmentFileIfUnshared removes root/<strippedName> unless inUse (the
// Handler.partFileInUse / companyFileInUse) reports another active row still has
// fullFileName (e.g. via the "Link to existing file" import flow), in which case
// the file is left in place for that row. A file that's already gone is treated
// as success, not an error. strippedName comes from form input or a stored
// file_name, so a name that would escape root is refused. With no root
// configured there is no managed file to remove, so it does nothing rather than
// resolve strippedName against the working directory (#572).
func deleteAttachmentFileIfUnshared(ctx context.Context, inUse func(context.Context, string, int) (bool, error), excludeID int, fullFileName, root, strippedName string) error {
	if root == "" {
		return nil
	}
	target, err := docfiles.Target(root, strippedName)
	if err != nil {
		return err
	}
	used, err := inUse(ctx, fullFileName, excludeID)
	if err != nil {
		return err
	}
	if used {
		return nil
	}
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// pendingDiscardKey is the session key listing the imported files that
// duplicate-hash warnings (#71) have offered to discard, as NUL-separated
// "<scope>|<link>" entries (NUL can't occur in a file name). Cancel deletes only
// a listed name, never one taken from the form alone (#572). scope
// ("part"/"supplier") keeps a name issued under one root from being deleted
// under the other. The list holds the newest entries that fit in
// maxPendingDiscardBytes, so warnings open in several tabs each keep a working
// Cancel while the cookie stays under securecookie's 4096-byte limit.
const (
	pendingDiscardKey      = "pending_discards"
	maxPendingDiscardBytes = 1200 // the longest file name is about 765 bytes
)

// rememberPendingDiscard lists link as an import the warning now rendering may discard.
func (h *Handler) rememberPendingDiscard(w http.ResponseWriter, r *http.Request, scope, link string) {
	sess := h.session(r)
	s, _ := sess.Values[pendingDiscardKey].(string)
	list := append(strings.FieldsFunc(s, func(c rune) bool { return c == 0 }), scope+"|"+link)
	for len(list) > 1 && len(strings.Join(list, "\x00")) > maxPendingDiscardBytes {
		list = list[1:]
	}
	sess.Values[pendingDiscardKey] = strings.Join(list, "\x00")
	if err := sess.Save(r, w); err != nil {
		log.Printf("remember pending discard: %v", err)
	}
}

// takePendingDiscard reports whether rememberPendingDiscard listed link for
// scope, and unlists it so it can't be replayed.
func (h *Handler) takePendingDiscard(w http.ResponseWriter, r *http.Request, scope, link string) bool {
	sess := h.session(r)
	s, _ := sess.Values[pendingDiscardKey].(string)
	list := strings.FieldsFunc(s, func(c rune) bool { return c == 0 })
	i := slices.Index(list, scope+"|"+link)
	if i < 0 {
		return false
	}
	sess.Values[pendingDiscardKey] = strings.Join(slices.Delete(list, i, i+1), "\x00")
	sess.Save(r, w)
	return true
}

// discardPendingImport handles Cancel on a duplicate-hash warning: it removes
// link from root only if a warning issued it for scope.
func (h *Handler) discardPendingImport(w http.ResponseWriter, r *http.Request, scope, link string, inUse func(context.Context, string, int) (bool, error), root string) {
	if !h.takePendingDiscard(w, r, scope, link) {
		return
	}
	if urlutil.IsLocalFile(link) && !urlutil.IsLocalDir(link) {
		_ = deleteAttachmentFileIfUnshared(r.Context(), inUse, 0, link, root, urlutil.StripLocalPrefix(link))
	}
}

// Vendor-scope columns on part_attachment (#56); fetchAttachmentsByVendor keys by one.
const (
	supplierScopeCol = "supplier_part_id"
	mfgScopeCol      = "mfg_part_id"
)

// vendorScopeOption is one choice in the attachments page's "Linked Vendor" picker.
// Value is the form token parsed by resolveVendorScope.
type vendorScopeOption struct {
	Value string
	Label string
}

// fetchVendorScopeOptions lists the part's own supplier links and manufacturer parts —
// the only vendors one of its attachments may be scoped to (#56).
func (h *Handler) fetchVendorScopeOptions(r *http.Request, partID int) ([]vendorScopeOption, error) {
	links, err := h.fetchSupplierLinks(r, partID)
	if err != nil {
		return nil, err
	}
	var opts []vendorScopeOption
	for _, lk := range links {
		opts = append(opts, vendorScopeOption{
			Value: fmt.Sprintf("s:%d", lk.ID),
			Label: vendorScopeLabel("Supplier", lk.SupplierName, lk.SupplierPN),
		})
	}
	mfgParts, err := h.fetchMfgParts(r, partID)
	if err != nil {
		return nil, err
	}
	for _, mp := range mfgParts {
		opts = append(opts, vendorScopeOption{
			Value: fmt.Sprintf("m:%d", mp.ID),
			Label: vendorScopeLabel("Mfg", mp.MfgName, mp.MfgPartNumber),
		})
	}
	return opts, nil
}

func vendorScopeLabel(kind, name, pn string) string {
	if pn == "" {
		return kind + ": " + name
	}
	return kind + ": " + name + " (" + pn + ")"
}

// resolveVendorScope turns a submitted "Linked Vendor" token into the supplier_part_id /
// mfg_part_id pair to store (#56). An empty token means part-level (both NULL). The
// referenced link must belong to partID — the picker only offers this part's own vendors,
// and nothing else may be scoped to an attachment of a different part.
func (h *Handler) resolveVendorScope(ctx context.Context, partID int, token string) (supplierPartID, mfgPartID *int, err error) {
	if token == "" {
		return nil, nil, nil
	}
	kind, rest, ok := strings.Cut(token, ":")
	if !ok {
		return nil, nil, badRequest("invalid linked vendor selection")
	}
	id, convErr := strconv.Atoi(rest)
	if convErr != nil {
		return nil, nil, badRequest("invalid linked vendor selection")
	}
	var linked bool
	switch kind {
	case "s":
		linked, err = h.attachments().SupplierPartOfPart(ctx, id, partID)
	case "m":
		linked, err = h.attachments().MfgPartOfPart(ctx, id, partID)
	default:
		return nil, nil, badRequest("invalid linked vendor selection")
	}
	if err != nil {
		return nil, nil, serverErr("Error checking linked vendor", err)
	}
	if !linked {
		return nil, nil, badRequest("that supplier or manufacturer is not linked to this part")
	}
	if kind == "s" {
		return &id, nil, nil
	}
	return nil, &id, nil
}

// fetchAttachmentsByVendor returns a part's active attachments that are scoped to a vendor
// link, keyed by that link's id, for the Suppliers / Mfg Parts tabs (#56). col is one of
// supplierScopeCol / mfgScopeCol.
func (h *Handler) fetchAttachmentsByVendor(r *http.Request, partID int, col string) map[int][]parts.Attachment {
	atts, err := h.attachments().ListPartAttachments(r.Context(), partID)
	if err != nil {
		return nil
	}
	out := map[int][]parts.Attachment{}
	for _, a := range atts {
		vendorID := a.SupplierPartID
		if col == mfgScopeCol {
			vendorID = a.MfgPartID
		}
		if vendorID == nil {
			continue
		}
		out[*vendorID] = append(out[*vendorID], parts.Attachment{
			ID: a.ID, FileName: a.FileName, Category: a.Category, PartRevision: a.PartRevision})
	}
	return out
}

// AttachmentWhereUsed shows every part and supplier that links the given file
// (exact stored-string match — see docs/plans/557-attachment-where-used.md for
// the LOCAL: root-ambiguity caveat between DocControlRoot and SupplierFilesRoot).
func (h *Handler) AttachmentWhereUsed(w http.ResponseWriter, r *http.Request) {
	file := strings.TrimSpace(r.URL.Query().Get("file"))
	if file == "" {
		h.renderError(w, r, "No file link specified.")
		return
	}
	usages, err := h.attachments().WhereUsed(r.Context(), file)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving where-used", err))
		return
	}
	h.render(w, r, "parts/attachment_where_used.html", map[string]any{
		"FileLink": file, "Usages": usages,
		"ActiveTab": "parts",
	})
}

// ── Content hash / duplicate detection (#71) ────────────────────────────────

// companyAttachmentRoot is the filesystem root company_attachment LOCAL: links
// resolve against: SUPPLIER_FILES_ROOT, falling back to DOC_CONTROL_ROOT.
func (h *Handler) companyAttachmentRoot() string {
	return docfiles.SupplierRoot(h.cfg().SupplierFilesRoot, h.cfg().DocControlRoot)
}

// attIDFromExtra returns the AttID recorded under the first of keys present
// in extra whose value carries one (e.g. "ImportCollision", "DuplicateWarning"),
// so a warning rendered directly (not via redirect) keeps the same Edit form
// open that raised it, matching the ?edit= query-param behavior.
func attIDFromExtra(extra map[string]any, keys ...string) string {
	for _, k := range keys {
		if m, ok := extra[k].(map[string]string); ok {
			if id := m["AttID"]; id != "" {
				return id
			}
		}
	}
	return ""
}

// duplicateAttachment identifies the existing active attachment a pending one
// collides with, for the warning banner's link.
type duplicateAttachment struct {
	ID    int
	Label string // part number, or company name
	URL   string // "/part/<id>/attachments" or "/supplier/<id>/attachments"
}

// duplicateAt adds the owner page URL (urlFmt takes the owner id) to a
// Find*DuplicateAttachment result; nil stays nil.
func duplicateAt(d *attachments.Duplicate, err error, urlFmt string) (*duplicateAttachment, error) {
	if d == nil || err != nil {
		return nil, err
	}
	return &duplicateAttachment{ID: d.ID, Label: d.Label, URL: fmt.Sprintf(urlFmt, d.OwnerID)}, nil
}

// findDuplicatePartAttachment / findDuplicateCompanyAttachment return the oldest
// active row of their table whose hash matches, excluding excludeID (0 = exclude
// nothing, i.e. the create path); nil when hash is empty or nothing matches. The
// two tables are checked independently (a match in one never flags the other).
func (h *Handler) findDuplicatePartAttachment(ctx context.Context, hash string, excludeID int) (*duplicateAttachment, error) {
	d, err := h.attachments().FindDuplicatePartAttachment(ctx, hash, excludeID)
	return duplicateAt(d, err, "/part/%d/attachments")
}

func (h *Handler) findDuplicateCompanyAttachment(ctx context.Context, hash string, excludeID int) (*duplicateAttachment, error) {
	d, err := h.attachments().FindDuplicateCompanyAttachment(ctx, hash, excludeID)
	return duplicateAt(d, err, "/supplier/%d/attachments")
}

// fileInUseFunc reports whether another active row links fullFileName; excludeID
// is the caller's own row, skipped by the check.
type fileInUseFunc func(ctx context.Context, fullFileName string, excludeID int) (bool, error)

// combineInUse returns own, widened to also ask other when shared (part and
// supplier attachments keep files in the same folder, #233).
func combineInUse(own, other fileInUseFunc, shared bool) fileInUseFunc {
	if !shared {
		return own
	}
	return func(ctx context.Context, fullFileName string, excludeID int) (bool, error) {
		if used, err := own(ctx, fullFileName, excludeID); err != nil || used {
			return used, err
		}
		// excludeID is an id in the caller's table, so it can't exclude a row in the other one.
		return other(ctx, fullFileName, 0)
	}
}

// sharedAttachmentRoot reports whether part and supplier LOCAL: links resolve to the
// same folder (SUPPLIER_FILES_ROOT blank, or set to the Doc Control folder).
func (h *Handler) sharedAttachmentRoot() bool {
	sup, err1 := filepath.Abs(h.companyAttachmentRoot())
	doc, err2 := filepath.Abs(h.cfg().DocControlRoot)
	return err1 == nil && err2 == nil && sup == doc
}

// partFileInUse / companyFileInUse are the deleteAttachmentFileIfUnshared callbacks:
// each table's own check, plus the other table's when the folder is shared.
func (h *Handler) partFileInUse(ctx context.Context, fullFileName string, excludeID int) (bool, error) {
	svc := h.attachments()
	return combineInUse(svc.PartFileInUse, svc.CompanyFileInUse, h.sharedAttachmentRoot())(ctx, fullFileName, excludeID)
}

func (h *Handler) companyFileInUse(ctx context.Context, fullFileName string, excludeID int) (bool, error) {
	svc := h.attachments()
	return combineInUse(svc.CompanyFileInUse, svc.PartFileInUse, h.sharedAttachmentRoot())(ctx, fullFileName, excludeID)
}

var pasteImageExts = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/webp": ".webp",
	"image/gif":  ".gif",
}

// attachResultExts extends pasteImageExts with application/pdf for
// test-record attach-step results only (#446) — kept separate (cloned, not
// aliased) so the part-Photo clipboard-paste endpoints and the company-logo
// upload (which both reuse pasteImageExts) do not start accepting PDFs, while
// still deriving the four shared entries from pasteImageExts so they can't
// drift out of sync if an image type is ever added or removed there.
var attachResultExts = func() map[string]string {
	m := maps.Clone(pasteImageExts)
	m["application/pdf"] = ".pdf"
	return m
}()

// decodeDataURL parses a "data:<mime>;base64,<data>" URL into a file
// extension (looked up in exts) and the raw decoded bytes.
func decodeDataURL(dataURL string, exts map[string]string) (ext string, data []byte, err error) {
	commaIdx := strings.Index(dataURL, ",")
	if commaIdx < 0 || !strings.HasPrefix(dataURL, "data:") {
		return "", nil, badRequest("image_data must be a data: URL")
	}
	header := dataURL[len("data:"):commaIdx]
	mime := strings.TrimSuffix(header, ";base64")
	ext, ok := exts[mime]
	if !ok {
		return "", nil, badRequest("Unsupported image type: " + mime)
	}
	data, err = base64.StdEncoding.DecodeString(dataURL[commaIdx+1:])
	if err != nil {
		return "", nil, badRequest("Invalid base64 image data")
	}
	return ext, data, nil
}

// decodePastedImage decodes a data: URL restricted to the four pasteable
// image types. Used by the part-Photo / company-logo clipboard-paste paths.
func decodePastedImage(dataURL string) (ext string, data []byte, err error) {
	return decodeDataURL(dataURL, pasteImageExts)
}
