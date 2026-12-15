package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"arx/arx_go/models"
	"arx/internal/parts"
)

// ── PartMfgParts — GET /part/{id}/mfg-parts ─────────────────────────────────

func (h *Handler) PartMfgParts(w http.ResponseWriter, r *http.Request) {
	var mfgParts []parts.MfgPart
	var manufacturers []parts.Manufacturer
	var attsByLink map[int][]models.Attachment
	data, _, ok := h.partTab(w, r, "mfg-parts", func(ctx context.Context, pid int) (err error) {
		rc := r.WithContext(ctx)
		if mfgParts, err = h.fetchMfgParts(rc, pid); err != nil {
			return pageErr("Error retrieving manufacturer parts", err)
		}
		if manufacturers, err = h.fetchManufacturers(rc); err != nil {
			return pageErr("Error retrieving manufacturers", err)
		}
		attsByLink = h.fetchAttachmentsByVendor(rc, pid, mfgScopeCol)
		return nil
	})
	if !ok {
		return
	}

	data["MfgParts"] = mfgParts
	data["Manufacturers"] = manufacturers
	data["AttachmentsByLink"] = attsByLink
	h.render(w, r, "parts/mfg_parts.html", data)
}

// ── MfgPartCreate — POST /part/{id}/mfg-parts ───────────────────────────────

func (h *Handler) MfgPartCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "mfg-parts")
	if !ok {
		return
	}
	mfgID := strings.TrimSpace(r.FormValue("mfg_id"))
	mpn := strings.TrimSpace(r.FormValue("mfg_part_number"))

	if mfgID == "" || mpn == "" {
		h.renderMfgPartsWithError(w, r, "Manufacturer and MPN are required")
		return
	}

	mfg, err := strconv.Atoi(mfgID)
	if err == nil {
		err = h.parts().CreateMfgPart(r.Context(), parts.MfgPart{
			PartID: p.ID, MfgID: mfg, MfgPartNumber: mpn, Description: strings.TrimSpace(r.FormValue("description")),
		})
	}
	if err != nil {
		h.renderMfgPartsWithError(w, r, "Error adding manufacturer part: "+err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/mfg-parts", p.ID), http.StatusFound)
}

// ── MfgPartEdit — GET /part/{id}/mfg-parts/{mid}/edit ───────────────────────

func (h *Handler) MfgPartEdit(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "mfg-parts", nil)
	if !ok {
		return
	}
	mfgPartID, ok := h.pathID(w, r, "mid")
	if !ok {
		return
	}
	mp, err := h.parts().GetMfgPart(r.Context(), mfgPartID, p.ID)
	if err == sql.ErrNoRows {
		h.renderError(w, r, "Manufacturer part not found")
		return
	}
	if err != nil {
		h.renderError(w, r, "Error retrieving manufacturer part: "+err.Error())
		return
	}

	mfgParts, err := h.fetchMfgParts(r, p.ID)
	if err != nil {
		h.renderError(w, r, "Error retrieving manufacturer parts: "+err.Error())
		return
	}

	manufacturers, err := h.fetchManufacturers(r)
	if err != nil {
		h.renderError(w, r, "Error retrieving manufacturers: "+err.Error())
		return
	}

	data["MfgParts"] = mfgParts
	data["EditingMfgPart"] = &mp
	data["Manufacturers"] = manufacturers
	data["AttachmentsByLink"] = h.fetchAttachmentsByVendor(r, p.ID, mfgScopeCol)
	h.render(w, r, "parts/mfg_parts.html", data)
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
	mfgID := strings.TrimSpace(r.FormValue("mfg_id"))
	mpn := strings.TrimSpace(r.FormValue("mfg_part_number"))

	if mfgID == "" || mpn == "" {
		h.renderMfgPartsWithError(w, r, "Manufacturer and MPN are required")
		return
	}

	mfg, err := strconv.Atoi(mfgID)
	if err == nil {
		err = h.parts().UpdateMfgPart(r.Context(), parts.MfgPart{
			ID: mfgPartID, PartID: p.ID, MfgID: mfg, MfgPartNumber: mpn,
			Description: strings.TrimSpace(r.FormValue("description")),
		})
	}
	if err != nil {
		h.renderError(w, r, "Error updating manufacturer part: "+err.Error())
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
		h.renderError(w, r, "Error deleting manufacturer part: "+err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/mfg-parts", p.ID), http.StatusFound)
}

// ── helpers ──────────────────────────────────────────────────────────────────

func (h *Handler) fetchMfgParts(r *http.Request, partID int) ([]parts.MfgPart, error) {
	return h.parts().ListMfgParts(r.Context(), partID)
}

func (h *Handler) fetchManufacturers(r *http.Request) ([]parts.Manufacturer, error) {
	return h.parts().ListManufacturers(r.Context())
}

// renderMfgPartsWithError re-renders the mfg_parts page with an error message.
func (h *Handler) renderMfgPartsWithError(w http.ResponseWriter, r *http.Request, errMsg string) {
	data, p, ok := h.partTab(w, r, "mfg-parts", nil)
	if !ok {
		return
	}
	mfgParts, _ := h.fetchMfgParts(r, p.ID)
	manufacturers, _ := h.fetchManufacturers(r)
	data["MfgParts"] = mfgParts
	data["Manufacturers"] = manufacturers
	data["AttachmentsByLink"] = h.fetchAttachmentsByVendor(r, p.ID, mfgScopeCol)
	data["Error"] = errMsg
	h.render(w, r, "parts/mfg_parts.html", data)
}
