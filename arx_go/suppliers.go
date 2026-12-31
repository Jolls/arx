package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"maps"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"arx/internal/attachments"
	"arx/internal/contacts"
	"arx/internal/docfiles"
	"arx/internal/purchasing"
	"arx/internal/urlutil"

	"github.com/shopspring/decimal"
)

// validateFolderStub ensures supplier_code is safe to use as a single filesystem
// path component (see renderSupplierFolder / createPOFolder) — it must not contain
// path separators, "." / "..", or other characters that break folder names on
// Windows, macOS, or Linux.
func validateFolderStub(code string) error {
	if code == "" {
		return nil
	}
	if code == "." || code == ".." {
		return errors.New(`folder stub cannot be "." or ".."`)
	}
	if strings.ContainsAny(code, "/\\:*?\"<>|") {
		return errors.New(`folder stub cannot contain / \ : * ? " < > |`)
	}
	return nil
}

func (h *Handler) SuppliersList(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, "suppliers/suppliers.html", map[string]any{
		"ActiveTab": "suppliers",
	})
}

func (h *Handler) SuppliersRows(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	type row struct {
		ID      int    `json:"id"`
		Name    string `json:"name"`
		Active  bool   `json:"active"`
		Country string `json:"country"`
		Links   int    `json:"links"`
		POs     int    `json:"pos"`
		Contact string `json:"contact"`
		Code    string `json:"code"`
	}
	suppliers, err := h.purchasing().ListSupplierRows(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	out := make([]row, len(suppliers))
	for i, s := range suppliers {
		out[i] = row{ID: s.ID, Name: s.Name, Active: s.IsActive, Country: s.ContactCountry,
			Links: s.SupplierPartCount, POs: s.PoCount, Contact: s.ContactName, Code: s.SupplierCode}
	}
	log.Printf("[rows] suppliers: %d rows in %v", len(out), time.Since(start))
	writeJSON(w, out)
}

func (h *Handler) SupplierDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	s, ok := h.fetchSupplier(w, r, id)
	if !ok {
		return
	}

	// Independent reads (#647). The dashboard cards are best-effort: a failed read just hides the card.
	var (
		primaryAtt *attachments.CompanyAttachment
		recentPOs  []purchasing.SupplierPO
		topParts   []purchasing.SupplierPartSummary
		active     []contacts.Contact
	)
	_ = parallel(r.Context(), // no branch returns an error
		func(ctx context.Context) error {
			if s.PrimaryAttachmentID != nil {
				if a, err := h.attachments().GetCompanyAttachment(ctx, *s.PrimaryAttachmentID); err == nil {
					primaryAtt = &a
				}
			}
			return nil
		},
		func(ctx context.Context) error {
			recentPOs, _ = h.purchasing().ListSupplierPOs(ctx, s.ID, 5)
			return nil
		},
		func(ctx context.Context) error {
			topParts, _ = h.purchasing().ListTopSupplierParts(ctx, s.ID, 5)
			return nil
		},
		func(ctx context.Context) error {
			active = h.contactsForSupplier(r.WithContext(ctx), s.ID)
			return nil
		},
	)

	// Active contacts for this vendor, excluding the default (shown in its own card).
	var otherContacts []contacts.Contact
	for _, c := range active {
		if s.DefaultContact != nil && c.ID == *s.DefaultContact {
			continue
		}
		otherContacts = append(otherContacts, c)
	}

	h.setNavContext(w, r, fmt.Sprintf("/supplier/%d", s.ID), s.Name)
	sess := h.session(r)
	backURL, backLabel := navBack(sess)
	h.render(w, r, "suppliers/supplier_detail.html", map[string]any{
		"Supplier": s, "PrimaryAtt": primaryAtt,
		"RecentPOs": recentPOs, "TopParts": topParts, "OtherContacts": otherContacts,
		"ActiveTab": "suppliers", "ActiveDetailTab": "details",
		"NavBackURL": backURL, "NavBackLabel": backLabel,
	})
}

func (h *Handler) SuppliersNew(w http.ResponseWriter, r *http.Request) {
	h.renderSupplierEdit(w, r, purchasing.Supplier{}, true, nil, "", nil)
}

func (h *Handler) SuppliersCreate(w http.ResponseWriter, r *http.Request) {
	if err := validateSupplier(r); err != nil {
		h.renderSupplierEdit(w, r, supplierFromForm(r), true, nil, err.Error(), nil)
		return
	}
	newID, err := h.purchasing().CreateSupplier(r.Context(), supplierFromForm(r))
	if err != nil {
		h.renderSupplierEdit(w, r, supplierFromForm(r), true, nil, h.userErr("Error creating supplier", err), nil)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/supplier/%d", newID), http.StatusFound)
}

func (h *Handler) SupplierEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	s, ok := h.fetchSupplier(w, r, id)
	if !ok {
		return
	}
	cs := h.contactsForSupplier(r, s.ID)
	h.setNavContext(w, r, fmt.Sprintf("/supplier/%d", s.ID), s.Name)
	sess := h.session(r)
	backURL, backLabel := navBack(sess)
	h.renderSupplierEdit(w, r, s, false, cs, "", map[string]any{"NavBackURL": backURL, "NavBackLabel": backLabel})
}

func (h *Handler) SupplierUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	cs := h.contactsForSupplier(r, id)
	// fail re-renders the form with what the user typed, still posting to this supplier.
	fail := func(msg string) {
		s := supplierFromForm(r)
		s.ID = id
		h.renderSupplierEdit(w, r, s, false, cs, msg, nil)
	}
	if err := validateSupplier(r); err != nil {
		fail(err.Error())
		return
	}
	if err := h.purchasing().UpdateSupplier(r.Context(), id, supplierFromForm(r)); err != nil {
		fail(h.userErr("Error saving supplier", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/supplier/%d", id), http.StatusFound)
}

// renderSupplierEdit renders supplier_edit.html for s; msg, when set, is the
// error shown above the form, and extra adds page-specific keys.
func (h *Handler) renderSupplierEdit(w http.ResponseWriter, r *http.Request, s purchasing.Supplier, isNew bool, cs []contacts.Contact, msg string, extra map[string]any) {
	data := map[string]any{
		"Supplier": s, "IsNew": isNew, "Contacts": cs,
		"ActiveTab": "suppliers", "ActiveDetailTab": "edit",
	}
	if msg != "" {
		data["Error"] = msg
	}
	maps.Copy(data, extra)
	h.render(w, r, "suppliers/supplier_edit.html", data)
}

// validateSupplier checks the supplier form: a name, and a folder stub
// validateFolderStub accepts.
func validateSupplier(r *http.Request) error {
	if fv(r, "name") == "" {
		return errors.New("Supplier name is required") //nolint:staticcheck // ST1005: shown to the user as written
	}
	return validateFolderStub(fv(r, "supplier_code"))
}

// supplierPartLink is one row of the supplier's Parts tab: the link, its part's /parts-style
// hover thumbnail URL (#63, "" when the part has none) and the PO numbers placed with this
// vendor for the part.
type supplierPartLink struct {
	purchasing.LinkedPart
	Thumb   string
	POLinks []string
}

func (h *Handler) SupplierParts(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	s, ok := h.fetchSupplier(w, r, id)
	if !ok {
		return
	}

	parts, err := h.purchasing().ListLinkedParts(r.Context(), s.ID, thumbnailCategory)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving linked parts", err))
		return
	}
	// PO links: numbers of POs placed with this vendor for each part (RFQ quotes excluded).
	poByPart, err := h.purchasing().SupplierPOLinks(r.Context(), s.ID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving PO links", err))
		return
	}
	links := make([]supplierPartLink, len(parts))
	for i, p := range parts {
		links[i] = supplierPartLink{LinkedPart: p, POLinks: poByPart[p.PartID]}
		if urlutil.IsLocalFile(p.ThumbFile) {
			links[i].Thumb = urlutil.LocalFileURL(p.ThumbFile, "/local/")
		}
	}

	h.setNavContext(w, r, fmt.Sprintf("/supplier/%d", s.ID), s.Name)
	sess := h.session(r)
	backURL, backLabel := navBack(sess)
	h.render(w, r, "suppliers/supplier_parts.html", map[string]any{
		"Supplier": s, "Links": links,
		"ActiveTab": "suppliers", "ActiveDetailTab": "parts",
		"NavBackURL": backURL, "NavBackLabel": backLabel,
	})
}

func (h *Handler) SupplierPOs(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	s, ok := h.fetchSupplier(w, r, id)
	if !ok {
		return
	}

	orders, _ := h.purchasing().ListSupplierPOs(r.Context(), s.ID, 0)

	h.setNavContext(w, r, fmt.Sprintf("/supplier/%d", s.ID), s.Name)
	sess := h.session(r)
	backURL, backLabel := navBack(sess)
	h.render(w, r, "suppliers/supplier_pos.html", map[string]any{
		"Supplier": s, "Orders": orders,
		"ActiveTab": "suppliers", "ActiveDetailTab": "pos",
		"NavBackURL": backURL, "NavBackLabel": backLabel,
	})
}

// SupplierPartsOrdered renders the vendor's Parts Ordered detail tab (#496); the
// rows come from SupplierPOLineRows.
func (h *Handler) SupplierPartsOrdered(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	s, ok := h.fetchSupplier(w, r, id)
	if !ok {
		return
	}

	h.setNavContext(w, r, fmt.Sprintf("/supplier/%d", s.ID), s.Name)
	sess := h.session(r)
	backURL, backLabel := navBack(sess)
	h.render(w, r, "suppliers/supplier_parts_ordered.html", map[string]any{
		"Supplier":  s,
		"ActiveTab": "suppliers", "ActiveDetailTab": "parts-ordered",
		"NavBackURL": backURL, "NavBackLabel": backLabel,
	})
}

func (h *Handler) SupplierPOLineRows(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	id, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	lines, err := h.purchasing().ListSupplierPOLines(r.Context(), id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	type row struct {
		PO       string          `json:"po"`
		Status   string          `json:"status"`
		Ordered  string          `json:"ordered"`
		Closed   string          `json:"closed"`
		Line     int             `json:"line"`
		PartID   *int            `json:"partId"`
		PN       string          `json:"pn"`
		VendorPN string          `json:"vendorPn"`
		Desc     string          `json:"desc"`
		Qty      decimal.Decimal `json:"qty"`
		Cost     decimal.Decimal `json:"cost"`
	}
	out := make([]row, len(lines))
	for i, l := range lines {
		out[i] = row{PO: l.Number, Status: l.Status, Ordered: isoDate(l.DateOrdered), Closed: isoDate(l.DateClosed),
			Line: l.LineNumber, PartID: l.PartID, PN: l.PartNumber, VendorPN: l.VendorPartNumber, Desc: l.Description,
			Qty: l.Qty, Cost: l.UnitCost}
	}
	writeJSON(w, out)
	log.Printf("[rows] supplier po lines: %d rows in %v", len(out), time.Since(start))
}

func (h *Handler) SupplierAttachments(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	h.renderSupplierAttachments(w, r, id, nil)
}

// renderSupplierAttachments loads a supplier's attachments and renders the
// attachments page. extra is merged into the template data (used to surface
// errors or a duplicate-hash warning on the POST path, #71).
func (h *Handler) renderSupplierAttachments(w http.ResponseWriter, r *http.Request, id int, extra map[string]any) {
	s, ok := h.fetchSupplier(w, r, id)
	if !ok {
		return
	}

	atts, err := h.attachments().ListCompanyAttachments(r.Context(), s.ID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving attachments", err))
		return
	}

	nextOrderID := 1
	for _, row := range atts {
		if row.SortOrder != nil && *row.SortOrder+1 > nextOrderID {
			nextOrderID = *row.SortOrder + 1
		}
	}

	editID := r.URL.Query().Get("edit")
	if editID == "" {
		editID = attIDFromExtra(extra, "DuplicateWarning")
	}
	var editingAtt *attachments.CompanyAttachment
	if editID != "" {
		for i := range atts {
			if strconv.Itoa(atts[i].ID) == editID {
				editingAtt = &atts[i]
				break
			}
		}
	}

	h.setNavContext(w, r, fmt.Sprintf("/supplier/%d", s.ID), s.Name)
	sess := h.session(r)
	backURL, backLabel := navBack(sess)
	data := map[string]any{
		"Supplier":    s,
		"Attachments": atts,
		"EditingAtt":  editingAtt,
		"ActiveTab":   "suppliers", "ActiveDetailTab": "attachments",
		"NavBackURL": backURL, "NavBackLabel": backLabel,
		"NextOrderID":             nextOrderID,
		"SupplierFilesConfigured": h.cfg().SupplierFilesRoot != "",
	}
	maps.Copy(data, extra)
	h.render(w, r, "suppliers/supplier_attachments.html", data)
}

// saveSupplierUpload writes an uploaded file into SupplierFilesRoot under its
// sanitized original name, auto-suffixing " (2)", " (3)", ... on collision
// (mirrors the clipboard-paste unique-name pattern; suppliers have no
// per-part naming convention to render a destination-name collision banner
// against). Returns the LOCAL:<name> value to store.
func (h *Handler) saveSupplierUpload(hdr *multipart.FileHeader) (filePath string, err error) {
	if h.cfg().SupplierFilesRoot == "" {
		return "", &statusErr{Code: http.StatusInternalServerError, Msg: "Supplier Files Root is not configured; cannot import files"}
	}
	ext := filepath.Ext(hdr.Filename)
	base := docfiles.SanitizeFileNamePart(strings.TrimSuffix(filepath.Base(hdr.Filename), ext))
	if base == "" {
		base = "file"
	}
	f, err := hdr.Open()
	if err != nil {
		return "", serverErr("error reading upload", err)
	}
	defer f.Close()
	name, err := docfiles.CopyIntoUnique(h.cfg().SupplierFilesRoot, base+ext, ext, f)
	if err != nil {
		return "", serverErr("error copying file", err)
	}
	return "LOCAL:" + name, nil
}

func (h *Handler) SupplierAttachmentCreate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	// Cancel from a duplicate-hash warning (#71): the file was already copied
	// into SupplierFilesRoot by the time the duplicate was detected, so discard
	// it unless some other active row already links the same name.
	if link := fv(r, "discard_import"); link != "" {
		h.discardPendingImport(w, r, "supplier", link, h.companyFileInUse, h.companyAttachmentRoot())
		http.Redirect(w, r, fmt.Sprintf("/supplier/%d/attachments", id), http.StatusFound)
		return
	}

	var filePath string
	var imported bool
	if ups := attachmentUploads(r, "upload_file"); len(ups) > 0 {
		fp, err := h.saveSupplierUpload(ups[0])
		if err != nil {
			h.renderError(w, r, h.userErr("Error adding attachment", err))
			return
		}
		filePath = fp
		imported = true
	} else {
		filePath = strings.TrimSpace(r.FormValue("file_path"))
		if filePath == "" {
			http.Redirect(w, r, fmt.Sprintf("/supplier/%d/attachments", id), http.StatusFound)
			return
		}
		filePath = urlutil.NormalizeLink(filePath)
		if urlutil.LocalLinkEscapes(filePath) {
			h.renderSupplierAttachments(w, r, id, map[string]any{"Error": errLocalLinkEscapes})
			return
		}
	}
	notes := strings.TrimSpace(r.FormValue("notes"))
	sortOrderStr := strings.TrimSpace(r.FormValue("sort_order"))

	sortOrderVal := intPtrOrNil(sortOrderStr)

	hash := docfiles.ComputeAttachmentHash(h.companyAttachmentRoot(), filePath)
	if h.companyAttachmentDuplicateWarning(w, r, id, "", hash, 0, imported, filePath, notes, sortOrderStr) {
		return
	}

	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		s := attachments.New(tx)
		if err := s.CreateCompanyAttachment(r.Context(), attachments.CompanyAttachment{SupplierID: id,
			FilePath: filePath, Notes: notes, SortOrder: sortOrderVal, Hash: hash}); err != nil {
			return err
		}
		return s.EnsureCompanyPrimary(r.Context(), id)
	}); err != nil {
		h.renderError(w, r, h.userErr("Error adding attachment", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/supplier/%d/attachments", id), http.StatusFound)
}

// companyAttachmentDuplicateWarning runs the #71 duplicate-hash check shared
// by SupplierAttachmentCreate and SupplierAttachmentUpdate. On a match it
// renders the dismissible warning banner and returns true (the caller must
// return immediately without writing); on no match, or confirm_duplicate=1,
// it returns false. attID is "" for the create path.
func (h *Handler) companyAttachmentDuplicateWarning(w http.ResponseWriter, r *http.Request, id int, attID, hash string, excludeID int, imported bool, filePath, notes, sortOrderStr string) bool {
	if fv(r, "confirm_duplicate") == "1" {
		h.takePendingDiscard(w, r, "supplier", filePath) // kept, so no longer discardable
		return false
	}
	dup, err := h.findDuplicateCompanyAttachment(r.Context(), hash, excludeID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error checking for duplicate attachments", err))
		return true
	}
	if dup == nil {
		return false
	}
	importedFlag := ""
	if imported {
		importedFlag = "1"
		h.rememberPendingDiscard(w, r, "supplier", filePath)
	}
	h.renderSupplierAttachments(w, r, id, map[string]any{"DuplicateWarning": map[string]string{
		"FilePath": filePath,
		"DupLabel": dup.Label,
		"DupURL":   dup.URL,
		"Notes":    notes, "SortOrder": sortOrderStr,
		"Imported": importedFlag,
		"AttID":    attID,
	}})
	return true
}

func (h *Handler) SupplierAttachmentDelete(w http.ResponseWriter, r *http.Request) {
	supplierID, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	attID, ok := h.pathID(w, r, "attID")
	if !ok {
		return
	}
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		s := attachments.New(tx)
		if err := s.DeleteCompanyAttachment(r.Context(), attID, supplierID); err != nil {
			return err
		}
		return s.EnsureCompanyPrimary(r.Context(), supplierID)
	}); err != nil {
		h.renderError(w, r, h.userErr("Error deleting attachment", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/supplier/%d/attachments", supplierID), http.StatusFound)
}

func (h *Handler) SupplierAttachmentUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	attID, ok := h.pathID(w, r, "attID")
	if !ok {
		return
	}
	notes := strings.TrimSpace(r.FormValue("notes"))
	sortOrderStr := strings.TrimSpace(r.FormValue("sort_order"))
	var newFilePath string
	var imported bool
	if ups := attachmentUploads(r, "upload_file"); len(ups) > 0 {
		fp, err := h.saveSupplierUpload(ups[0])
		if err != nil {
			h.renderError(w, r, h.userErr("Error updating attachment", err))
			return
		}
		newFilePath = fp
		imported = true
	} else {
		newFilePath = urlutil.NormalizeLink(strings.TrimSpace(r.FormValue("file_path")))
		if urlutil.LocalLinkEscapes(newFilePath) {
			h.renderSupplierAttachments(w, r, id, map[string]any{"Error": errLocalLinkEscapes})
			return
		}
	}

	sortOrderVal := intPtrOrNil(sortOrderStr)

	oldFilePath, err := h.attachments().CompanyAttachmentPath(r.Context(), attID, id)
	if err != nil {
		h.renderError(w, r, h.userErr("Error loading attachment", err))
		return
	}

	fileChanged := newFilePath != "" && newFilePath != oldFilePath
	var hash string
	if fileChanged {
		hash = docfiles.ComputeAttachmentHash(h.companyAttachmentRoot(), newFilePath)
		if h.companyAttachmentDuplicateWarning(w, r, id, strconv.Itoa(attID), hash, attID, imported, newFilePath, notes, sortOrderStr) {
			return
		}
	}
	att := attachments.CompanyAttachment{ID: attID, SupplierID: id, FilePath: newFilePath,
		Notes: notes, SortOrder: sortOrderVal, Hash: hash}
	if fileChanged {
		err = h.attachments().UpdateCompanyAttachmentFile(r.Context(), att)
	} else {
		err = h.attachments().UpdateCompanyAttachment(r.Context(), att)
	}
	if err != nil {
		h.renderError(w, r, h.userErr("Error updating attachment", err))
		return
	}

	if fileChanged && urlutil.IsLocalFile(oldFilePath) {
		if err := deleteAttachmentFileIfUnshared(r.Context(), h.companyFileInUse,
			attID, oldFilePath, h.companyAttachmentRoot(), urlutil.StripLocalPrefix(oldFilePath)); err != nil {
			h.renderError(w, r, h.userErr("Attachment updated, but the old file could not be removed", err))
			return
		}
	}
	http.Redirect(w, r, fmt.Sprintf("/supplier/%d/attachments", id), http.StatusFound)
}

// ── helpers ─────────────────────────────────────────────────────────────────

func (h *Handler) fetchSupplier(w http.ResponseWriter, r *http.Request, id int) (purchasing.Supplier, bool) {
	su, err := h.purchasing().GetSupplier(r.Context(), id)
	if err != nil {
		h.renderError(w, r, h.userText(loadErr("supplier", err)))
		return purchasing.Supplier{}, false
	}
	return su, true
}

func (h *Handler) SupplierSetPrimaryAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	attIDStr := r.FormValue("attachment_id")
	var val *int
	if n, err2 := strconv.Atoi(attIDStr); err2 == nil && n != 0 {
		val = &n
	}
	if err := h.attachments().SetCompanyPrimary(r.Context(), id, val); err != nil {
		h.renderError(w, r, h.userErr("Error setting preferred attachment", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/supplier/%d/attachments", id), http.StatusFound)
}

// ── Supplier folder ──────────────────────────────────────────────────────────

// supplierFolderBase resolves the supplier's folder under the supplier root,
// or writes the error response and returns false.
func (h *Handler) supplierFolderBase(w http.ResponseWriter, s purchasing.Supplier) (string, bool) {
	root := h.companyAttachmentRoot()
	if root == "" {
		http.Error(w, "SUPPLIER_FILES_ROOT is not configured", http.StatusServiceUnavailable)
		return "", false
	}
	if s.SupplierCode == "" {
		http.Error(w, "Supplier has no supplier code — cannot determine folder name", http.StatusBadRequest)
		return "", false
	}
	return filepath.Join(root, s.SupplierCode), true
}

func (h *Handler) renderSupplierFolder(w http.ResponseWriter, r *http.Request, s purchasing.Supplier, subParts []string) {
	base, ok := h.supplierFolderBase(w, s)
	if !ok {
		return
	}
	h.renderEntityFolder(w, r, base, subParts, entityFolder{
		urlBase:  fmt.Sprintf("/supplier/%d", s.ID),
		rootName: s.SupplierCode,
		chrome:   dirListingParams{Supplier: &s, ActiveTab: "suppliers", ActiveDetailTab: "folder"},
		missingDir: func(w http.ResponseWriter, r *http.Request, path string, _ os.FileInfo, err error) bool {
			switch {
			case os.IsNotExist(err):
				h.renderError(w, r, "Vendor folder not found: "+path)
			case err == nil:
				h.renderError(w, r, "Vendor folder not found: "+path+" is not a directory")
			default:
				h.renderError(w, r, h.userErr("Error accessing vendor folder "+path, err))
			}
			return true
		},
	})
}

// SupplierFolderUpload — POST /supplier/{id}/folder-upload
func (h *Handler) SupplierFolderUpload(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	h.supplierFolderUpload(w, r, id, nil)
}

// SupplierFolderUploadSub — POST /supplier/{id}/folder-upload/*
func (h *Handler) SupplierFolderUploadSub(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	// The prefix uses the raw path text so it matches the URL as typed (#570).
	splat := strings.TrimPrefix(r.URL.Path, fmt.Sprintf("/supplier/%s/folder-upload/", r.PathValue("id")))
	h.supplierFolderUpload(w, r, id, docfiles.SplatParts(splat))
}

func (h *Handler) supplierFolderUpload(w http.ResponseWriter, r *http.Request, id int, subParts []string) {
	s, ok := h.fetchSupplier(w, r, id)
	if !ok {
		return
	}
	base, ok := h.supplierFolderBase(w, s)
	if !ok {
		return
	}
	h.entityFolderUpload(w, r, base, fmt.Sprintf("/supplier/%d", s.ID), subParts)
}

func (h *Handler) SupplierFolder(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	s, ok := h.fetchSupplier(w, r, id)
	if !ok {
		return
	}
	h.setNavContext(w, r, fmt.Sprintf("/supplier/%d", s.ID), s.Name)
	h.renderSupplierFolder(w, r, s, nil)
}

func (h *Handler) SupplierFolderSub(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	s, ok := h.fetchSupplier(w, r, id)
	if !ok {
		return
	}
	h.setNavContext(w, r, fmt.Sprintf("/supplier/%d", s.ID), s.Name)
	splat := strings.TrimPrefix(r.URL.Path, fmt.Sprintf("/supplier/%s/folder/", r.PathValue("id")))
	h.renderSupplierFolder(w, r, s, docfiles.SplatParts(splat))
}

func (h *Handler) SupplierFile(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	s, ok := h.fetchSupplier(w, r, id)
	if !ok {
		return
	}
	h.serveSupplierFile(w, r, s, r.PathValue("id"))
}

// serveSupplierFile holds SupplierFile's logic once the supplier row is in
// hand, split out so it can be exercised in tests without a DB (#863). rawID is
// the path id as typed, so the prefix below matches the URL (#570).
func (h *Handler) serveSupplierFile(w http.ResponseWriter, r *http.Request, s purchasing.Supplier, rawID string) {
	root := h.companyAttachmentRoot()
	if root == "" {
		http.Error(w, "SUPPLIER_FILES_ROOT is not configured", http.StatusServiceUnavailable)
		return
	}
	if s.SupplierCode == "" {
		http.Error(w, "Supplier has no supplier code", http.StatusBadRequest)
		return
	}

	base := filepath.Join(root, s.SupplierCode)
	prefix := fmt.Sprintf("/supplier/%s/file/", rawID)
	// The router's own handleWildcard sibling already 404s a bare
	// "/supplier/{id}/file" (no trailing slash) before this handler ever
	// runs (#319) — but serveSupplierFile is also called directly by
	// tests (and could be reused outside the router), so it re-asserts
	// its own prefix invariant rather than trusting every caller only
	// ever passes a path with the literal prefix (#329).
	if !strings.HasPrefix(r.URL.Path, prefix) {
		h.NotFound(w, r)
		return
	}
	splat := strings.TrimPrefix(r.URL.Path, prefix)
	h.serveLocalizedFile(w, r, fileServingParams{Root: base, Splat: splat})
}

// supplierFromForm reads the supplier edit form's editable fields.
func supplierFromForm(r *http.Request) purchasing.Supplier {
	return purchasing.Supplier{
		Name: fv(r, "name"), SupplierCode: fv(r, "supplier_code"),
		DefaultContact:     intPtrOrNil(fv(r, "default_contact")),
		IsActive:           r.FormValue("is_active") == "1",
		IsSupplier:         r.FormValue("is_supplier") == "1",
		IsManufacturer:     r.FormValue("is_manufacturer") == "1",
		Notes:              fv(r, "notes"),
		BulkOrderDelimiter: bulkOrderDelimiterOrDefault(fv(r, "bulk_order_delimiter")),
		BulkOrderPnSource:  bulkOrderPNSourceOrDefault(fv(r, "bulk_order_pn_source")),
	}
}

// bulkOrderDelimiterOrDefault restricts the PO "Copy for Ordering" delimiter (#80) to known values.
func bulkOrderDelimiterOrDefault(v string) string {
	switch v {
	case "comma", "tab", "newline":
		return v
	default:
		return "comma"
	}
}

// bulkOrderPNSourceOrDefault restricts the PO "Copy for Ordering" PN source (#80) to known values.
func bulkOrderPNSourceOrDefault(v string) string {
	switch v {
	case "internal", "vendor":
		return v
	default:
		return "internal"
	}
}

// atoiOrZero parses s as an int: 0 for empty or invalid input.
func atoiOrZero(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// intPtrOrNil parses s as an int for a nullable sqlc param: nil for empty or invalid input.
func intPtrOrNil(s string) *int {
	if n, err := strconv.Atoi(s); err == nil {
		return &n
	}
	return nil
}

func (h *Handler) APISupplierSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) < 2 {
		writeJSON(w, []any{})
		return
	}
	matches, err := h.purchasing().SearchSuppliers(r.Context(), q, r.URL.Query().Get("supplier_only") == "1", 20)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, h.userErr("Error searching suppliers", err))
		return
	}
	type result struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
		City string `json:"city"`
	}
	out := make([]result, len(matches))
	for i, m := range matches {
		out[i] = result(m)
	}
	writeJSON(w, out)
}

// PopoutSupplier renders a supplier's primary contact, open PO tally and last order date (#386).
func (h *Handler) PopoutSupplier(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	sup, err := h.purchasing().GetSupplier(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		serverError(w, "database error", err)
		return
	}
	sum, err := h.purchasing().GetSupplierPOSummary(r.Context(), id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	h.renderPopout(w, "popout_supplier", map[string]any{"ID": id, "Name": sup.Name, "ContactName": sup.ContactName,
		"ContactPhone": sup.ContactPhone, "ContactEmail": sup.ContactEmail,
		"OpenCount": sum.OpenCount, "OpenValue": sum.OpenValue, "LastOrdered": sum.LastOrdered})
}
