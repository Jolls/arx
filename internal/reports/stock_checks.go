package reports

import (
	"context"
	"slices"

	"arx/internal/db"
	"arx/internal/dbq"

	"github.com/shopspring/decimal"
)

// StockPart is a part listed with one stock quantity.
type StockPart struct {
	ID          int
	PartNumber  string
	Description string
	Category    string
	Qty         decimal.Decimal
}

// NegativeStockParts lists active stocked parts with less than zero on hand.
func (s *Service) NegativeStockParts(ctx context.Context) ([]StockPart, error) {
	rows, err := s.q.ListNegativeStockParts(ctx)
	return db.MapRows(rows, func(r dbq.ListNegativeStockPartsRow) StockPart { return StockPart(r) }), err
}

// UnlottedStockParts lists active lot-tracked parts whose transactions without a lot don't add up to zero.
func (s *Service) UnlottedStockParts(ctx context.Context) ([]StockPart, error) {
	rows, err := s.q.ListUnlottedStockParts(ctx)
	return db.MapRows(rows, func(r dbq.ListUnlottedStockPartsRow) StockPart { return StockPart(r) }), err
}

// StockMismatch is a part whose on-hand differs from the total of its transactions.
type StockMismatch struct {
	ID          int
	PartNumber  string
	Category    string
	StockOnHand decimal.Decimal
	TxnTotal    decimal.Decimal
}

// StockMismatchParts lists active parts whose on-hand differs from the total of their transactions.
func (s *Service) StockMismatchParts(ctx context.Context) ([]StockMismatch, error) {
	rows, err := s.q.ListStockMismatchParts(ctx)
	return db.MapRows(rows, func(r dbq.ListStockMismatchPartsRow) StockMismatch { return StockMismatch(r) }), err
}

// LookAlike is a part, company or manufacturer part whose name or number differs from Others only in
// capitals, spaces or dashes.
type LookAlike struct {
	Type       string // "Part", "Company" or "Manufacturer part"
	ID         int    // the company's id, otherwise the part's
	Value      string
	Maker      string // manufacturer part only
	PartNumber string // manufacturer part only
	Category   string // manufacturer part only: the part's category
	Others     []string
}

// LookAlikes lists the active records of every look-alike group, each group's rows together.
func (s *Service) LookAlikes(ctx context.Context) ([]LookAlike, error) {
	rows, err := s.q.ListLookAlikes(ctx)
	type group struct {
		recordType string
		scope      int
		key        string
	}
	groupOf := func(r dbq.ListLookAlikesRow) group { return group{r.RecordType, r.Scope, r.Key} }
	spellings := map[group][]string{}
	for _, r := range rows {
		if g := groupOf(r); !slices.Contains(spellings[g], r.Value) {
			spellings[g] = append(spellings[g], r.Value)
		}
	}
	return db.MapRows(rows, func(r dbq.ListLookAlikesRow) LookAlike {
		others := slices.DeleteFunc(slices.Clone(spellings[groupOf(r)]), func(v string) bool { return v == r.Value })
		return LookAlike{r.RecordType, r.RecordID, r.Value, r.Maker, r.PartNumber, r.Category, others}
	}), err
}

// POLineWrongPart is a PO line whose part number belongs to another part than the linked one.
type POLineWrongPart struct {
	Number         string // PO number
	LineNumber     int
	LinePartNumber string
	PartID         int // the linked part
	PartNumber     string
}

// POLinesWrongPart lists those lines on every PO that isn't cancelled.
func (s *Service) POLinesWrongPart(ctx context.Context) ([]POLineWrongPart, error) {
	rows, err := s.q.ListPOLinesWrongPart(ctx)
	return db.MapRows(rows, func(r dbq.ListPOLinesWrongPartRow) POLineWrongPart { return POLineWrongPart(r) }), err
}
