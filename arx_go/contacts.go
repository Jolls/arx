package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"time"

	"arx/internal/contacts"
)

func (h *Handler) ContactsList(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, "contacts/contacts.html", map[string]any{
		"ActiveTab": "suppliers", "SectionTab": "contacts",
	})
}

func (h *Handler) ContactsRows(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	type row struct {
		ID       int    `json:"id"`
		SUID     *int   `json:"suid"`
		Supplier string `json:"supplier"`
		Name     string `json:"name"`
		Email    string `json:"email"`
		Country  string `json:"country"`
		State    string `json:"state"`
		City     string `json:"city"`
		Phone    string `json:"phone"`
		Web      string `json:"web"`
		Modified string `json:"modified"`
		Notes    string `json:"notes"`
		Active   bool   `json:"active"`
	}
	list, err := h.contacts().List(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	out := make([]row, 0, len(list))
	for _, c := range list {
		o := row{
			ID: c.ID, SUID: c.CompanyID, Supplier: c.SupplierName, Name: c.DisplayName,
			Email: c.Email, Country: c.Country, State: c.State, City: c.City,
			Phone: c.Phone1, Web: c.Website, Notes: c.Notes, Active: c.IsActive,
		}
		if c.UpdatedAt != nil {
			o.Modified = c.UpdatedAt.In(h.userLocation(r)).Format("2006-01-02")
		}
		out = append(out, o)
	}
	log.Printf("[rows] contacts: %d rows in %v", len(out), time.Since(start))
	writeJSON(w, out)
}

func (h *Handler) ContactDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	c, ok := h.fetchContact(w, r, id)
	if !ok {
		return
	}
	h.setNavContext(w, r, fmt.Sprintf("/contact/%d", c.ID), c.DisplayName)
	sess := h.session(r)
	backURL, backLabel := navBack(sess)
	var siblings []contacts.Sibling
	if c.CompanyID != nil {
		siblings = h.siblingContacts(r.Context(), *c.CompanyID, c.ID)
	}
	h.render(w, r, "contacts/contact_detail.html", map[string]any{
		"Contact": c, "ActiveTab": "suppliers", "SectionTab": "contacts",
		"NavBackURL": backURL, "NavBackLabel": backLabel,
		"Siblings": siblings,
		"POs":      h.contactPOs(r.Context(), c.ID),
	})
}

// contactPOs returns the POs a contact is linked to via supplier_contact_id or
// receiver_contact_id, most recent first. Returns nil when none or on error.
func (h *Handler) contactPOs(ctx context.Context, contactID int) []contacts.PO {
	if contactID <= 0 {
		return nil
	}
	out, err := h.contacts().POs(ctx, contactID)
	if err != nil {
		return nil
	}
	return out
}

// siblingContacts returns other active contacts at the same supplier, excluding
// the current contact. Returns nil when there is no supplier or on error.
func (h *Handler) siblingContacts(ctx context.Context, supplierID, excludeContactID int) []contacts.Sibling {
	if supplierID <= 0 {
		return nil
	}
	out, err := h.contacts().Siblings(ctx, supplierID, excludeContactID)
	if err != nil {
		return nil
	}
	return out
}

func (h *Handler) ContactsNew(w http.ResponseWriter, r *http.Request) {
	h.renderContactEdit(w, r, contacts.Contact{}, true, "", nil)
}

func (h *Handler) ContactsCreate(w http.ResponseWriter, r *http.Request) {
	if err := validateContact(r); err != nil {
		h.renderContactEdit(w, r, contactFromForm(r), true, err.Error(), nil)
		return
	}
	newID, err := h.contacts().Create(r.Context(), contactInput(r))
	if err != nil {
		h.renderContactEdit(w, r, contactFromForm(r), true, h.userErr("Error creating contact", err), nil)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/contact/%d", newID), http.StatusFound)
}

func (h *Handler) ContactEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	c, ok := h.fetchContact(w, r, id)
	if !ok {
		return
	}
	h.setNavContext(w, r, fmt.Sprintf("/contact/%d", c.ID), c.DisplayName)
	sess := h.session(r)
	backURL, backLabel := navBack(sess)
	h.renderContactEdit(w, r, c, false, "", map[string]any{"NavBackURL": backURL, "NavBackLabel": backLabel})
}

func (h *Handler) ContactUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	// fail re-renders the form with what the user typed, still posting to this contact.
	fail := func(msg string) {
		c := contactFromForm(r)
		c.ID = id
		h.renderContactEdit(w, r, c, false, msg, nil)
	}
	if err := validateContact(r); err != nil {
		fail(err.Error())
		return
	}
	if err := h.contacts().Update(r.Context(), id, contactInput(r)); err != nil {
		fail(h.userErr("Error saving contact", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/contact/%d", id), http.StatusFound)
}

// renderContactEdit renders contact_edit.html for c; msg, when set, is the
// error shown above the form, and extra adds page-specific keys.
func (h *Handler) renderContactEdit(w http.ResponseWriter, r *http.Request, c contacts.Contact, isNew bool, msg string, extra map[string]any) {
	data := map[string]any{
		"Contact": c, "IsNew": isNew,
		"ActiveTab": "suppliers", "SectionTab": "contacts",
	}
	if msg != "" {
		data["Error"] = msg
	}
	maps.Copy(data, extra)
	h.render(w, r, "contacts/contact_edit.html", data)
}

// validateContact checks the contact form: a name is required.
func validateContact(r *http.Request) error {
	if fv(r, "CNName") == "" {
		return errors.New("Contact name is required") //nolint:staticcheck // ST1005: shown to the user as written
	}
	return nil
}

// ── helpers ─────────────────────────────────────────────────────────────────

func (h *Handler) fetchContact(w http.ResponseWriter, r *http.Request, id int) (contacts.Contact, bool) {
	c, err := h.contacts().Get(r.Context(), id)
	if err != nil {
		h.renderError(w, r, h.userText(loadErr("contact", err)))
		return c, false
	}
	return c, true
}

// contactInput is contactFromForm plus the company id, for writes.
func contactInput(r *http.Request) contacts.Contact {
	c := contactFromForm(r)
	c.CompanyID = intPtrOrNil(fv(r, "CNSUID"))
	return c
}

func contactFromForm(r *http.Request) contacts.Contact {
	c := contacts.Contact{
		DisplayName: fv(r, "CNName"), Email: fv(r, "CNEmail"),
		Phone1: fv(r, "CNPhone1"), Phone2: fv(r, "CNPhone2"), Fax: fv(r, "CNFAX"),
		Address: fv(r, "CNAddress"), City: fv(r, "CNCity"), State: fv(r, "CNState"),
		Zipcode: fv(r, "CNZipcode"), Country: fv(r, "CNCountry"),
		Website: fv(r, "CNWeb"),
		Notes:   fv(r, "CNNotes"), IsActive: r.FormValue("CNActive") == "1",
	}
	return c
}

func (h *Handler) APISupplierContacts(w http.ResponseWriter, r *http.Request) {
	id, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	cs, err := h.contacts().ListActiveForCompany(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, h.userErr("Error loading contacts", err))
		return
	}
	type result struct {
		ID      int    `json:"id"`
		Name    string `json:"name"`
		Address string `json:"address"`
		City    string `json:"city"`
		State   string `json:"state"`
		Zipcode string `json:"zipcode"`
		Country string `json:"country"`
		Phone   string `json:"phone"`
		Fax     string `json:"fax"`
		Email   string `json:"email"`
	}
	out := make([]result, len(cs))
	for i, c := range cs {
		out[i] = result{ID: c.ID, Name: c.DisplayName, Address: c.Address, City: c.City, State: c.State,
			Zipcode: c.Zipcode, Country: c.Country, Phone: c.Phone1, Fax: c.Fax, Email: c.Email}
	}
	writeJSON(w, out)
}

// PopoutContact renders a contact's employer, phone/email and open POs (#386).
func (h *Handler) PopoutContact(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	c, err := h.contacts().Get(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		serverError(w, "database error", err)
		return
	}
	all, err := h.contacts().POs(r.Context(), id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	var open []contacts.PO
	for _, po := range all {
		switch po.Status {
		case "open", "sent", "partially_received":
			open = append(open, po)
		}
	}
	open, more := capPopoutRows(open)
	h.renderPopout(w, "popout_contact", map[string]any{"ID": id, "DisplayName": c.DisplayName, "Employer": c.SupplierName,
		"CompanyID": c.CompanyID, "Phone": c.Phone1, "Email": c.Email, "OpenPOs": open, "More": more})
}
