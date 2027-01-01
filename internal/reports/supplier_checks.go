package reports

import (
	"context"

	"arx/internal/db"
	"arx/internal/dbq"
)

// SupplierLink is one link of a part and supplier that have two or more. SupplierPn is "" when
// blank; ComparePn is it without capitals, spaces and dashes.
type SupplierLink = dbq.ListDuplicateSupplierLinksRow

// DuplicateSupplierLinks lists the links of each part and supplier with two or more, each pair's
// links together and in the order they were added.
func (s *Service) DuplicateSupplierLinks(ctx context.Context) ([]SupplierLink, error) {
	return s.q.ListDuplicateSupplierLinks(ctx)
}

// InactivePreferred is a part whose preferred supplier is inactive or not a supplier.
type InactivePreferred = dbq.ListInactivePreferredSuppliersRow

func (s *Service) PartsInactivePreferredSupplier(ctx context.Context) ([]InactivePreferred, error) {
	return s.q.ListInactivePreferredSuppliers(ctx)
}

// NoCostPart is a part on a BOM with no cost; BomCount is the number of active parts using it.
type NoCostPart = dbq.ListBOMPartsNoCostRow

func (s *Service) BOMPartsNoCost(ctx context.Context) ([]NoCostPart, error) {
	return s.q.ListBOMPartsNoCost(ctx)
}

// BadDefaultContact is a company whose default contact is inactive or not its own.
type BadDefaultContact = dbq.ListBadDefaultContactsRow

func (s *Service) BadDefaultContacts(ctx context.Context) ([]BadDefaultContact, error) {
	return s.q.ListBadDefaultContacts(ctx)
}

// PartsMissingDefaultSupplier lists active parts in a Purchased category with no default supplier.
func (s *Service) PartsMissingDefaultSupplier(ctx context.Context) ([]DataQualityPart, error) {
	rows, err := s.q.ListPartsMissingDefaultSupplier(ctx)
	return db.MapRows(rows, func(r dbq.ListPartsMissingDefaultSupplierRow) DataQualityPart { return DataQualityPart(r) }), err
}

// PartsStaleRollup lists active parts whose cost rollup was never computed.
func (s *Service) PartsStaleRollup(ctx context.Context) ([]DataQualityPart, error) {
	rows, err := s.q.ListPartsStaleRollup(ctx)
	return db.MapRows(rows, func(r dbq.ListPartsStaleRollupRow) DataQualityPart { return DataQualityPart(r) }), err
}
