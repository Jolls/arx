// Package contacts is the contacts domain (#190): typed access to the contact
// table via the sqlc-generated queries in contacts.sql.
package contacts

import (
	"context"

	"arx/internal/db"
	"arx/internal/dbq"
)

// Contact is a contact row plus its company's name (SupplierName). ListContacts and
// ListActiveCompanyContacts select the same columns, so their rows convert to it.
type Contact = dbq.GetContactRow

// PO is one row in the Contact dashboard "Purchase Orders" card (#597). Role is "Supplier"
// or "Receiver" (how this contact is linked to the PO); Counterparty is the supplier name
// snapshot, for context.
type PO = dbq.ListContactPOsRow

// Sibling is one row in the Contact dashboard "Related" card (#521).
type Sibling struct {
	ID          int
	DisplayName string
}

type Service struct{ q *dbq.Queries }

func New(conn dbq.DBTX) *Service { return &Service{q: dbq.New(conn)} }

// List returns every contact, ordered by company name then contact name.
func (s *Service) List(ctx context.Context) ([]Contact, error) {
	rows, err := s.q.ListContacts(ctx)
	return db.MapRows(rows, func(r dbq.ListContactsRow) Contact { return Contact(r) }), err
}

// Get returns one contact; sql.ErrNoRows when it doesn't exist.
func (s *Service) Get(ctx context.Context, id int) (Contact, error) {
	return s.q.GetContact(ctx, id)
}

// Create inserts c (ID, UpdatedAt and SupplierName are ignored) and returns the new id.
func (s *Service) Create(ctx context.Context, c Contact) (int, error) {
	return s.q.CreateContact(ctx, dbq.CreateContactParams{
		DisplayName: c.DisplayName, CompanyID: c.CompanyID,
		Email: c.Email, Phone1: c.Phone1, Phone2: c.Phone2, Fax: c.Fax,
		Address: c.Address, City: c.City, State: c.State, Zipcode: c.Zipcode, Country: c.Country,
		Website: c.Website, IsActive: c.IsActive, Notes: c.Notes,
	})
}

// Update overwrites contact id with c's editable fields and bumps updated_at.
func (s *Service) Update(ctx context.Context, id int, c Contact) error {
	return s.q.UpdateContact(ctx, dbq.UpdateContactParams{
		DisplayName: c.DisplayName, CompanyID: c.CompanyID,
		Email: c.Email, Phone1: c.Phone1, Phone2: c.Phone2, Fax: c.Fax,
		Address: c.Address, City: c.City, State: c.State, Zipcode: c.Zipcode, Country: c.Country,
		Website: c.Website, IsActive: c.IsActive, Notes: c.Notes,
		ID: id,
	})
}

// Siblings returns the other active contacts at companyID, excluding excludeID.
func (s *Service) Siblings(ctx context.Context, companyID, excludeID int) ([]Sibling, error) {
	rows, err := s.q.ListSiblingContacts(ctx, dbq.ListSiblingContactsParams{
		CompanyID: companyID, ExcludeID: excludeID,
	})
	if err != nil {
		return nil, err
	}
	var out []Sibling
	for _, r := range rows {
		out = append(out, Sibling(r))
	}
	return out, nil
}

// POs returns the POs linked to contactID as supplier or receiver contact, most recent first.
func (s *Service) POs(ctx context.Context, contactID int) ([]PO, error) {
	return s.q.ListContactPOs(ctx, contactID)
}

// ListActiveForCompany returns companyID's active contacts by name.
func (s *Service) ListActiveForCompany(ctx context.Context, companyID int) ([]Contact, error) {
	rows, err := s.q.ListActiveCompanyContacts(ctx, companyID)
	return db.MapRows(rows, func(r dbq.ListActiveCompanyContactsRow) Contact { return Contact(r) }), err
}
