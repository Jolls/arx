package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"arx/arx_go/models"
	"arx/internal/records"
)

// FormsList — GET /
func (h *Handler) FormsList(w http.ResponseWriter, r *http.Request) {
	h.renderRecords(w, r, "index.html", map[string]any{
		"ActiveTab": "records",
		"TestMode":  h.cfg().TestMode,
	})
}

// FormsRows — GET /api/forms/rows. JSON rows for the Test Forms list.
func (h *Handler) FormsRows(w http.ResponseWriter, r *http.Request) {
	forms, err := h.records().ListForms(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	type row struct {
		ID     int    `json:"id"`
		PN     string `json:"pn"`
		Desc   string `json:"desc"`
		Rev    int    `json:"rev"`
		Locked bool   `json:"locked"`
	}
	out := make([]row, len(forms))
	for i, f := range forms {
		out[i] = row{ID: f.ID, PN: f.PartNumber, Desc: f.Description, Rev: f.Revision, Locked: f.IsLocked}
	}
	writeJSON(w, out)
}

// LockForm — POST /forms/{id}/lock
// Sets locked=1 on the form and writes a 'locked' event to form_events.
func (h *Handler) LockForm(w http.ResponseWriter, r *http.Request) {
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	username := ""
	if u := h.currentUser(r); u != nil {
		username = u.Username
	}

	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := records.New(tx)
		locked, err := svc.LockForm(r.Context(), formID)
		if err != nil || !locked {
			return err
		}
		return svc.InsertFormEvent(r.Context(), formID, "locked", username, "")
	}); err != nil {
		serverError(w, "lock error", err)
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/forms/%d/def", formID), http.StatusSeeOther)
}

// UnlockForm — POST /forms/{id}/unlock
// Requires a comment, sets locked=0, and writes an 'unlocked' event to form_events.
func (h *Handler) UnlockForm(w http.ResponseWriter, r *http.Request) {
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}

	comment := strings.TrimSpace(r.FormValue("comment"))
	if comment == "" {
		http.Error(w, "a comment is required to unlock a form", http.StatusBadRequest)
		return
	}

	username := ""
	if u := h.currentUser(r); u != nil {
		username = u.Username
	}

	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := records.New(tx)
		unlocked, err := svc.UnlockForm(r.Context(), formID)
		if err != nil || !unlocked {
			return err
		}
		return svc.InsertFormEvent(r.Context(), formID, "unlocked", username, comment)
	}); err != nil {
		serverError(w, "unlock error", err)
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/forms/%d/def", formID), http.StatusSeeOther)
}

// formPN is a selectable part number for the new-form / duplicate-form PN picker.
type formPN struct {
	PartNumberID int
	PartNumber   string
	Description  string
}

// formPNList returns FORM-category PNs that don't already have an active form.
// Used by both NewForm and DuplicateForm to populate the PN picker.
func (h *Handler) formPNList(ctx context.Context) ([]formPN, error) {
	rows, err := h.records().ListFormPartOptions(ctx)
	if err != nil {
		return nil, err
	}
	var list []formPN
	for _, p := range rows {
		list = append(list, formPN{PartNumberID: p.ID, PartNumber: p.PartNumber, Description: p.Description})
	}
	return list, nil
}

// copyFormSteps copies all test steps from sourceID into newFormID (svc runs on the caller's tx)
// and sets test_order on the new form. Returns an error on any failure (a missing source included).
func (h *Handler) copyFormSteps(ctx context.Context, svc *records.Service, sourceID, newFormID int) error {
	src, err := svc.GetFormHeader(ctx, sourceID)
	if err != nil {
		return err
	}

	// Walk steps in source test_order sequence; ids that aren't the source's steps are skipped.
	form := testForm(src)
	orderedIDs := form.OrderedTestIDs()
	idParts := make([]string, 0, len(orderedIDs))
	for _, oldID := range orderedIDs {
		newStepID, err := svc.CopyStep(ctx, sourceID, oldID, newFormID)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return err
		}
		idParts = append(idParts, strconv.Itoa(newStepID))
	}
	return svc.SetFormTestOrder(ctx, newFormID, strings.Join(idParts, ","))
}

// NewForm — GET /forms/new
func (h *Handler) NewForm(w http.ResponseWriter, r *http.Request) {
	pns, err := h.formPNList(r.Context())
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	// Load existing active forms for the "copy steps from" dropdown.
	rows, err := h.records().ListSourceForms(r.Context())
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	var sourceForms []models.TestForm
	for _, f := range rows {
		sourceForms = append(sourceForms, models.TestForm{ID: f.ID, PartNumber: f.PartNumber, Description: f.Description})
	}

	h.renderRecords(w, r, "form_new.html", map[string]any{
		"PNs":         pns,
		"SourceForms": sourceForms,
		"CSRFToken":   h.csrfToken(w, r),
		"ActiveTab":   "records",
		"TestMode":    h.cfg().TestMode,
	})
}

// CreateForm — POST /forms/new
// Inserts a form row and redirects to its definition edit page.
// If source_id is provided, copies all steps from that form.
func (h *Handler) CreateForm(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}

	pnid, err := strconv.Atoi(r.FormValue("pnid"))
	if err != nil || pnid <= 0 {
		http.Error(w, "invalid part number", http.StatusBadRequest)
		return
	}

	// Verify the PNID is a valid active FORM-category part number.
	if ok, err := h.records().IsFormPart(r.Context(), pnid); err != nil || !ok {
		http.Error(w, "invalid part number", http.StatusBadRequest)
		return
	}

	sourceID, _ := strconv.Atoi(r.FormValue("source_id")) // 0 = blank form

	var abort func()
	var newID int
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := records.New(tx)

		// If copying from a source, carry over form-level settings.
		var err error
		newID, err = svc.InsertForm(r.Context(), pnid, sourceID)
		if err != nil {
			abort = func() { serverError(w, "create error", err) }
			return errTxAbort
		}

		if sourceID > 0 {
			if err := h.copyFormSteps(r.Context(), svc, sourceID, newID); err != nil {
				abort = func() { serverError(w, "copy error", err) }
				return errTxAbort
			}
		}

		return nil
	}); err != nil {
		if abort != nil {
			abort()
		} else {
			serverError(w, "commit error", err)
		}
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/forms/%d/def/edit", newID), http.StatusSeeOther)
}

// DuplicateForm — GET /forms/{id}/duplicate
func (h *Handler) DuplicateForm(w http.ResponseWriter, r *http.Request) {
	formID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	hdr, err := h.records().GetFormHeader(r.Context(), formID)
	if err == sql.ErrNoRows {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "query error", err)
		return
	}
	form := testForm(hdr)

	stepCount, _ := h.records().CountFormSteps(r.Context(), formID)

	pns, err := h.formPNList(r.Context())
	if err != nil {
		serverError(w, "query error", err)
		return
	}

	h.renderRecords(w, r, "form_duplicate.html", map[string]any{
		"Form":      form,
		"StepCount": stepCount,
		"PNs":       pns,
		"CSRFToken": h.csrfToken(w, r),
		"ActiveTab": "records",
		"TestMode":  h.cfg().TestMode,
	})
}

// CreateDuplicate — POST /forms/{id}/duplicate
// Copies all steps from the source form into a new form with the chosen PN.
func (h *Handler) CreateDuplicate(w http.ResponseWriter, r *http.Request) {
	sourceID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form data", http.StatusBadRequest)
		return
	}

	pnid, err := strconv.Atoi(r.FormValue("pnid"))
	if err != nil || pnid <= 0 {
		http.Error(w, "invalid part number", http.StatusBadRequest)
		return
	}

	// Verify the PNID is a valid active FORM-category part number.
	if ok, err := h.records().IsFormPart(r.Context(), pnid); err != nil || !ok {
		http.Error(w, "invalid part number", http.StatusBadRequest)
		return
	}

	var abort func()
	var newFormID int
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := records.New(tx)

		// Carry over form-level settings from the source form.
		var err error
		newFormID, err = svc.InsertForm(r.Context(), pnid, sourceID)
		if err != nil {
			abort = func() { serverError(w, "insert error", err) }
			return errTxAbort
		}

		if err := h.copyFormSteps(r.Context(), svc, sourceID, newFormID); err != nil {
			abort = func() { serverError(w, "copy error", err) }
			return errTxAbort
		}

		return nil
	}); err != nil {
		if abort != nil {
			abort()
		} else {
			serverError(w, "commit error", err)
		}
		return
	}

	http.Redirect(w, r, fmt.Sprintf("/forms/%d/def/edit", newFormID), http.StatusSeeOther)
}
