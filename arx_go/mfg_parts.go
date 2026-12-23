package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"arx/internal/parts"
)

// ── PartMfgParts — GET /part/{id}/mfg-parts ─────────────────────────────────

func (h *Handler) PartMfgParts(w http.ResponseWriter, r *http.Request) {
	h.renderMfgParts(w, r, mfgPartsOpts{})
}

// ── MfgPartCreate — POST /part/{id}/mfg-parts ───────────────────────────────

func (h *Handler) MfgPartCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "mfg-parts")
	if !ok {
		return
	}
	mp, err := mfgPartFromForm(r)
	if errors.Is(err, errMfgPartRequired) {
		h.renderMfgParts(w, r, mfgPartsOpts{Err: err.Error()})
		return
	}
	if err == nil {
		mp.PartID = p.ID
		err = h.parts().CreateMfgPart(r.Context(), mp)
	}
	if err != nil {
		h.renderMfgParts(w, r, mfgPartsOpts{Err: h.userErr("Error adding manufacturer part", err)})
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/mfg-parts", p.ID), http.StatusFound)
}

// ── MfgPartEdit — GET /part/{id}/mfg-parts/{mid}/edit ───────────────────────

func (h *Handler) MfgPartEdit(w http.ResponseWriter, r *http.Request) {
	h.renderMfgParts(w, r, mfgPartsOpts{LoadEditing: true})
}

// ── MfgPartUpdate — POST /part/{id}/mfg-parts/{mid} ─────────────────────────

func (h *Handler) MfgPartUpdate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "mfg-parts")
	if !ok {
		return
	}
	mfgPartID, ok := h.pathID(w, r, "mid")
	if !ok {
		return
	}
	mp, err := mfgPartFromForm(r)
	if errors.Is(err, errMfgPartRequired) {
		h.renderMfgParts(w, r, mfgPartsOpts{Err: err.Error()})
		return
	}
	if err == nil {
		mp.ID, mp.PartID = mfgPartID, p.ID
		err = h.parts().UpdateMfgPart(r.Context(), mp)
	}
	if err != nil {
		h.renderError(w, r, h.userErr("Error updating manufacturer part", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/mfg-parts", p.ID), http.StatusFound)
}

// ── MfgPartDelete — POST /part/{id}/mfg-parts/{mid}/delete ──────────────────

func (h *Handler) MfgPartDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "mfg-parts")
	if !ok {
		return
	}
	mfgPartID, ok := h.pathID(w, r, "mid")
	if !ok {
		return
	}

	if err := h.parts().DeleteMfgPart(r.Context(), mfgPartID, p.ID); err != nil {
		h.renderError(w, r, h.userErr("Error deleting manufacturer part", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/mfg-parts", p.ID), http.StatusFound)
}

// ── helpers ──────────────────────────────────────────────────────────────────

func (h *Handler) fetchMfgParts(r *http.Request, partID int) ([]parts.MfgPart, error) {
	return h.parts().ListMfgParts(r.Context(), partID)
}

// errMfgPartRequired is mfgPartFromForm's error for a missing manufacturer or MPN.
var errMfgPartRequired = errors.New("Manufacturer and MPN are required") //nolint:staticcheck // ST1005: shown to the user as written

// mfgPartFromForm reads the manufacturer-part form (trimmed). It returns
// errMfgPartRequired when the manufacturer or MPN is blank, or the Atoi error
// for a non-numeric manufacturer id. The caller sets PartID (and ID).
func mfgPartFromForm(r *http.Request) (parts.MfgPart, error) {
	mfgID := strings.TrimSpace(r.FormValue("mfg_id"))
	mpn := strings.TrimSpace(r.FormValue("mfg_part_number"))
	if mfgID == "" || mpn == "" {
		return parts.MfgPart{}, errMfgPartRequired
	}
	mfg, err := strconv.Atoi(mfgID)
	if err != nil {
		return parts.MfgPart{}, err
	}
	return parts.MfgPart{MfgID: mfg, MfgPartNumber: mpn, Description: strings.TrimSpace(r.FormValue("description"))}, nil
}

// mfgPartsOpts selects what renderMfgParts shows besides the part's list.
type mfgPartsOpts struct {
	LoadEditing bool   // GET edit page: load the row named by path value "mid"
	Err         string // failed create/update: show this message, and ignore list-load errors
}

// renderMfgParts renders the mfg-parts page: the list, the add form, and the
// edit form when opts.LoadEditing. After a failed write (opts.Err set) a list
// that fails to load is shown empty rather than replacing the form.
func (h *Handler) renderMfgParts(w http.ResponseWriter, r *http.Request, opts mfgPartsOpts) {
	lenient := opts.Err != ""
	var mfgParts []parts.MfgPart
	var manufacturers []parts.Manufacturer
	var attsByLink map[int][]parts.Attachment
	data, p, ok := h.partTab(w, r, "mfg-parts", func(ctx context.Context, pid int) (err error) {
		rc := r.WithContext(ctx)
		if mfgParts, err = h.fetchMfgParts(rc, pid); err != nil && !lenient {
			return pageErr("Error retrieving manufacturer parts", err)
		}
		if manufacturers, err = h.parts().ListManufacturers(ctx); err != nil && !lenient {
			return pageErr("Error retrieving manufacturers", err)
		}
		attsByLink = h.fetchAttachmentsByVendor(rc, pid, mfgScopeCol)
		return nil
	})
	if !ok {
		return
	}
	var editing *parts.MfgPart
	if opts.LoadEditing {
		mfgPartID, ok := h.pathID(w, r, "mid")
		if !ok {
			return
		}
		mp, err := h.parts().GetMfgPart(r.Context(), mfgPartID, p.ID)
		if errors.Is(err, sql.ErrNoRows) {
			h.renderError(w, r, "Manufacturer part not found")
			return
		}
		if err != nil {
			h.renderError(w, r, h.userErr("Error retrieving manufacturer part", err))
			return
		}
		editing = &mp
	}

	data["MfgParts"] = mfgParts
	data["EditingMfgPart"] = editing
	data["Manufacturers"] = manufacturers
	data["AttachmentsByLink"] = attsByLink
	data["Error"] = opts.Err
	h.render(w, r, "parts/mfg_parts.html", data)
}
