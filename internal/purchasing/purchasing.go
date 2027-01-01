// Package purchasing is the purchasing domain (#190, #221): typed access to
// the company, purchase_order and po_line tables via the sqlc-generated
// queries in purchasing.sql. So far the supplier pages (list, detail cards,
// create/update, parts and POs tabs), the supplier typeahead and the PO reads
// (grid, CSV export, header, lines, receipts, history, link/price suggestions,
// RFQ comparison grid), PO create/edit writes, the PO lifecycle (status
// transitions, approval, receiving's PO/line statements) and the RFQ writes
// (quote save, convert to PO, create from a BOM) are converted.
package purchasing

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"time"

	"arx/internal/db"
	"arx/internal/dbq"

	"github.com/shopspring/decimal"
)

// SupplierRow is one row in the /suppliers grid.
type SupplierRow = dbq.ListSupplierRowsRow

// Supplier is a company row plus its default contact's name/phone/email/city.
// Create and Update ignore ID, the counts, DateModified, PrimaryAttachmentID
// and the contact fields; Create also ignores the bulk-order options.
type Supplier = dbq.GetSupplierRow

// SupplierMatch is one supplier typeahead hit.
type SupplierMatch = dbq.SearchSuppliersRow

// SupplierPO is one of a supplier's POs.
type SupplierPO = dbq.ListSupplierPOsRow

// SupplierPartSummary is one row in the supplier dashboard's "Linked Parts" card.
type SupplierPartSummary = dbq.ListTopSupplierPartsRow

// LinkedPart is a supplier_part row plus its part's details and effective
// purchase unit (UnitAbbr: the explicit purchase unit, else the part's base unit),
// for the supplier's Parts tab.
type LinkedPart = dbq.ListSupplierLinkedPartsRow

type Service struct{ q *dbq.Queries }

func New(conn dbq.DBTX) *Service { return &Service{q: dbq.New(conn)} }

// ListSupplierRows returns every company by name, for the /suppliers grid.
func (s *Service) ListSupplierRows(ctx context.Context) ([]SupplierRow, error) {
	return s.q.ListSupplierRows(ctx)
}

// GetSupplier returns one company; sql.ErrNoRows when it doesn't exist.
func (s *Service) GetSupplier(ctx context.Context, id int) (Supplier, error) {
	return s.q.GetSupplier(ctx, id)
}

// SupplierBasic is a company's name, code ("" when unset), default contact id (nil when
// unset) and bulk-order options.
type SupplierBasic = dbq.GetSupplierBasicRow

// GetSupplierBasic returns sql.ErrNoRows when no company has the id.
func (s *Service) GetSupplierBasic(ctx context.Context, id int) (SupplierBasic, error) {
	return s.q.GetSupplierBasic(ctx, id)
}

// CreateSupplier inserts sup and returns the new id.
func (s *Service) CreateSupplier(ctx context.Context, sup Supplier) (int, error) {
	return s.q.CreateSupplier(ctx, dbq.CreateSupplierParams{
		Name: sup.Name, SupplierCode: sup.SupplierCode, DefaultContact: sup.DefaultContact,
		IsActive: sup.IsActive, IsSupplier: sup.IsSupplier, IsManufacturer: sup.IsManufacturer,
		Notes: sup.Notes,
	})
}

// UpdateSupplier overwrites company id with sup's editable fields and bumps date_modified.
func (s *Service) UpdateSupplier(ctx context.Context, id int, sup Supplier) error {
	return s.q.UpdateSupplier(ctx, dbq.UpdateSupplierParams{
		Name: sup.Name, SupplierCode: sup.SupplierCode, DefaultContact: sup.DefaultContact,
		IsActive: sup.IsActive, IsSupplier: sup.IsSupplier, IsManufacturer: sup.IsManufacturer,
		Notes: sup.Notes, BulkOrderDelimiter: sup.BulkOrderDelimiter, BulkOrderPnSource: sup.BulkOrderPnSource,
		ID: id,
	})
}

// SearchSuppliers returns up to n active companies whose name contains q
// (case-insensitive, `*` is a wildcard, `%`/`_` match themselves), by name; supplierOnly drops non-suppliers.
func (s *Service) SearchSuppliers(ctx context.Context, q string, supplierOnly bool, n int) ([]SupplierMatch, error) {
	return s.q.SearchSuppliers(ctx, dbq.SearchSuppliersParams{Pattern: "%" + db.EscapeLike(q) + "%", SupplierOnly: supplierOnly, N: n})
}

// ListSupplierPOs returns supplierID's POs, most recent first (undated first);
// limit <= 0 means all of them.
func (s *Service) ListSupplierPOs(ctx context.Context, supplierID, limit int) ([]SupplierPO, error) {
	var n *int
	if limit > 0 {
		n = &limit
	}
	return s.q.ListSupplierPOs(ctx, dbq.ListSupplierPOsParams{SupplierID: supplierID, N: n})
}

// SupplierPOLine is one line of one of a supplier's POs.
type SupplierPOLine = dbq.ListSupplierPOLinesRow

// ListSupplierPOLines returns every line of every PO for supplierID, newest PO first
// (undated first), then line number.
func (s *Service) ListSupplierPOLines(ctx context.Context, supplierID int) ([]SupplierPOLine, error) {
	return s.q.ListSupplierPOLines(ctx, supplierID)
}

// SupplierPOSummary is a supplier's open-PO tally for its hover popout (#386). Open means
// open, sent or partially received; LastOrdered is nil when no PO has an order date.
type SupplierPOSummary struct {
	OpenCount   int
	OpenValue   decimal.Decimal
	LastOrdered *time.Time
}

func (s *Service) GetSupplierPOSummary(ctx context.Context, supplierID int) (SupplierPOSummary, error) {
	r, err := s.q.GetSupplierPOSummary(ctx, supplierID)
	if err != nil {
		return SupplierPOSummary{}, err
	}
	out := SupplierPOSummary{OpenCount: r.OpenCount, OpenValue: r.OpenValue}
	if r.HasOrdered {
		out.LastOrdered = &r.LastOrdered
	}
	return out, nil
}

// ListTopSupplierParts returns the first n parts linked to supplierID, by part number.
func (s *Service) ListTopSupplierParts(ctx context.Context, supplierID, n int) ([]SupplierPartSummary, error) {
	return s.q.ListTopSupplierParts(ctx, dbq.ListTopSupplierPartsParams{SupplierID: supplierID, N: n})
}

// ListLinkedParts returns supplierID's supplier_part links by part number;
// ThumbFile is the part's active thumbCategory attachment, if any.
func (s *Service) ListLinkedParts(ctx context.Context, supplierID int, thumbCategory string) ([]LinkedPart, error) {
	return s.q.ListSupplierLinkedParts(ctx, dbq.ListSupplierLinkedPartsParams{SupplierID: supplierID, ThumbCategory: thumbCategory})
}

// SupplierPOLinks maps each part on supplierID's POs (RFQ quotes excluded) to
// those PO numbers, descending.
func (s *Service) SupplierPOLinks(ctx context.Context, supplierID int) (map[int][]string, error) {
	rows, err := s.q.ListSupplierPOLinks(ctx, supplierID)
	if err != nil {
		return nil, err
	}
	out := map[int][]string{}
	for _, r := range rows {
		if r.PartID != nil {
			out[*r.PartID] = append(out[*r.PartID], r.Number)
		}
	}
	return out, nil
}

// PORow is one row in the /pos grid.
type PORow = dbq.ListPORowsRow

// POExportRow is one PO line (or a line-less PO, LineNumber nil) for the CSV export.
type POExportRow = dbq.ListPOExportRowsRow

// PO is a purchase_order row; NULL text reads as "". CreatePO and UpdatePOHeader
// write a zero SupplierID as NULL, which the NOT NULL column rejects.
type PO = dbq.GetPORow

// POLine is a po_line row plus its part's tracking mode and primary
// attachment (AttID nil when there is none).
type POLine = dbq.ListPOLinesRow

// POReceipt is one 'receipt' ledger row recorded against a PO line; LotID is the lot the
// receipt created, nil for non-lot-tracked parts.
type POReceipt = dbq.ListPOReceiptsRow

// POEvent is one purchase_order_history row.
type POEvent = dbq.ListPOHistoryRow

// SuggestedLink is a PO line whose vendor part number isn't a supplier_part yet.
type SuggestedLink = dbq.ListSuggestedLinksRow

// SuggestedPrice is a PO line price point no active price covers yet.
type SuggestedPrice = dbq.ListSuggestedPricesRow

// RFQGroupLine is one (quote, line) row of an RFQ group; PolID is nil for a
// quote without lines.
type RFQGroupLine = dbq.ListRFQGroupLinesRow

// RFQQuoteRow is one quote (a PO in an RFQ group) on the /rfqs page.
type RFQQuoteRow = dbq.ListRFQQuotesRow

// ListRFQQuotes returns every RFQ quote, newest group first then by number.
func (s *Service) ListRFQQuotes(ctx context.Context) ([]RFQQuoteRow, error) {
	return s.q.ListRFQQuotes(ctx)
}

// ListPORows returns every PO that is not an RFQ quote, number descending.
func (s *Service) ListPORows(ctx context.Context) ([]PORow, error) {
	return s.q.ListPORows(ctx)
}

// ListPOExportRows returns every PO line (number descending, then line
// number), with a line-less PO as one row.
func (s *Service) ListPOExportRows(ctx context.Context) ([]POExportRow, error) {
	return s.q.ListPOExportRows(ctx)
}

// GetPO returns the PO with number; sql.ErrNoRows when there is none.
func (s *Service) GetPO(ctx context.Context, number string) (PO, error) {
	return s.q.GetPO(ctx, number)
}

// GetPOSupplierID returns the supplier of the PO with number; sql.ErrNoRows when there is none.
func (s *Service) GetPOSupplierID(ctx context.Context, number string) (int, error) {
	return s.q.GetPOSupplierID(ctx, number)
}

// ListPOLines returns the lines of the PO with number, by line number.
func (s *Service) ListPOLines(ctx context.Context, number string) ([]POLine, error) {
	return s.q.ListPOLines(ctx, number)
}

// ListPOReceipts returns the receipts recorded against poID's lines, newest first.
func (s *Service) ListPOReceipts(ctx context.Context, poID int) ([]POReceipt, error) {
	return s.q.ListPOReceipts(ctx, poID)
}

// ListPOHistory returns poID's status + approval events, newest first.
func (s *Service) ListPOHistory(ctx context.Context, poID int) ([]POEvent, error) {
	return s.q.ListPOHistory(ctx, poID)
}

// ListSuggestedLinks returns the catalog lines on PO number whose vendor part
// number has no supplier_part row for the PO's supplier, ignoring capitals,
// spaces and dashes.
func (s *Service) ListSuggestedLinks(ctx context.Context, number string) ([]SuggestedLink, error) {
	return s.q.ListSuggestedLinks(ctx, number)
}

// ListSuggestedPrices returns the distinct catalog-line price points on PO
// number that no active price of the PO's supplier covers at or below the line qty.
func (s *Service) ListSuggestedPrices(ctx context.Context, number string) ([]SuggestedPrice, error) {
	return s.q.ListSuggestedPrices(ctx, number)
}

// ListRFQGroupLines returns RFQ group groupID's (quote, line) rows, quotes in id order.
func (s *Service) ListRFQGroupLines(ctx context.Context, groupID int) ([]RFQGroupLine, error) {
	return s.q.ListRFQGroupLines(ctx, groupID)
}

// POState is a PO's id and workflow state; NULLs read as "".
type POState = dbq.GetPOStateRow

// GetPOState returns the PO with number's state; sql.ErrNoRows when there is none.
func (s *Service) GetPOState(ctx context.Context, number string) (POState, error) {
	return s.q.GetPOState(ctx, number)
}

// LockPOState is GetPOState that also locks the PO row for the rest of the transaction (#261).
func (s *Service) LockPOState(ctx context.Context, number string) (POState, error) {
	r, err := s.q.LockPOState(ctx, number)
	return POState(r), err
}

// NextPONumber takes the next po_number_seq value. Call it outside the PO's
// transaction: the sequence never rolls back, so a failed PO never reuses it.
func (s *Service) NextPONumber(ctx context.Context) (string, error) {
	return s.q.NextPONumber(ctx)
}

// NextQuoteNumber returns the number for RFQ group groupID's next quote: the
// base of the group's anchor quote (the PO whose id is groupID) + "R" +
// (quote count + 1); sql.ErrNoRows when no PO has id groupID. Two callers at once
// can get the same number unless both hold LockRFQGroup; the second save then fails.
func (s *Service) NextQuoteNumber(ctx context.Context, groupID int) (string, error) {
	r, err := s.q.NextQuoteNumber(ctx, groupID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%sR%d", RFQBaseNumber(r.Number), r.QuoteCount+1), nil
}

var rfqSuffixRE = regexp.MustCompile(`R\d+$`)

// RFQBaseNumber strips a trailing RFQ quote suffix: "1050R2" -> "1050".
func RFQBaseNumber(number string) string {
	return rfqSuffixRE.ReplaceAllString(number, "")
}

// CreatePO inserts po (number, status and the editable header
// fields; is_active is derived from status in SQL; DatePrinted is ignored) with a zero total and returns its id.
func (s *Service) CreatePO(ctx context.Context, po PO) (int, error) {
	return s.q.CreatePO(ctx, dbq.CreatePOParams{
		Number: po.Number, Status: po.Status, Orderer: po.Orderer, AccountID: po.AccountID,
		SupplierID: po.SupplierID, SupplierName: po.SupplierName, SupplierContact: po.SupplierContact,
		SupplierEmail: po.SupplierEmail, SupplierAddress: po.SupplierAddress, SupplierCity: po.SupplierCity,
		SupplierState: po.SupplierState, SupplierZipcode: po.SupplierZipcode, SupplierCountry: po.SupplierCountry,
		SupplierPhoneNumber: po.SupplierPhoneNumber, SupplierFaxNumber: po.SupplierFaxNumber,
		ReceiverID: po.ReceiverID, ReceiverName: po.ReceiverName, ReceiverContact: po.ReceiverContact,
		ReceiverEmail: po.ReceiverEmail, ReceiverAddress: po.ReceiverAddress, ReceiverCity: po.ReceiverCity,
		ReceiverState: po.ReceiverState, ReceiverZipcode: po.ReceiverZipcode, ReceiverCountry: po.ReceiverCountry,
		ReceiverPhone: po.ReceiverPhone, ReceiverFax: po.ReceiverFax,
		Tax1: po.Tax1, ShippingCost: po.ShippingCost, MiscCost: po.MiscCost, Notes: po.Notes, InternalNotes: po.InternalNotes,
		DateOrdered: po.DateOrdered, DateRequested: po.DateRequested, DateClosed: po.DateClosed,
		SupplierContactID: po.SupplierContactID, ReceiverContactID: po.ReceiverContactID,
	})
}

// UpdatePOHeader overwrites the editable header fields of PO number with po's
// (including DatePrinted), sets total_cost and bumps date_modified. Status,
// is_active and approval are left alone.
func (s *Service) UpdatePOHeader(ctx context.Context, number string, total decimal.Decimal, po PO) error {
	return s.q.UpdatePOHeader(ctx, dbq.UpdatePOHeaderParams{
		Orderer: po.Orderer, AccountID: po.AccountID,
		SupplierID: po.SupplierID, SupplierName: po.SupplierName, SupplierContact: po.SupplierContact,
		SupplierEmail: po.SupplierEmail, SupplierAddress: po.SupplierAddress, SupplierCity: po.SupplierCity,
		SupplierState: po.SupplierState, SupplierZipcode: po.SupplierZipcode, SupplierCountry: po.SupplierCountry,
		SupplierPhoneNumber: po.SupplierPhoneNumber, SupplierFaxNumber: po.SupplierFaxNumber,
		ReceiverID: po.ReceiverID, ReceiverName: po.ReceiverName, ReceiverContact: po.ReceiverContact,
		ReceiverEmail: po.ReceiverEmail, ReceiverAddress: po.ReceiverAddress, ReceiverCity: po.ReceiverCity,
		ReceiverState: po.ReceiverState, ReceiverZipcode: po.ReceiverZipcode, ReceiverCountry: po.ReceiverCountry,
		ReceiverPhone: po.ReceiverPhone, ReceiverFax: po.ReceiverFax,
		Tax1: po.Tax1, ShippingCost: po.ShippingCost, MiscCost: po.MiscCost, Notes: po.Notes, InternalNotes: po.InternalNotes,
		DateOrdered: po.DateOrdered, DateRequested: po.DateRequested, DateClosed: po.DateClosed, DatePrinted: po.DatePrinted,
		TotalCost: total, SupplierContactID: po.SupplierContactID, ReceiverContactID: po.ReceiverContactID,
		Number: number,
	})
}

// SetPOTotal sets PO id's total_cost.
func (s *Service) SetPOTotal(ctx context.Context, id int, total decimal.Decimal) error {
	return s.q.SetPOTotal(ctx, dbq.SetPOTotalParams{TotalCost: total, ID: id})
}

// SetRFQGroup puts PO id in RFQ group groupID.
func (s *Service) SetRFQGroup(ctx context.Context, id, groupID int) error {
	return s.q.SetRFQGroup(ctx, dbq.SetRFQGroupParams{GroupID: groupID, ID: id})
}

// MarkPOPrinted sets PO number's date_printed to on (YYYY-MM-DD) and reports
// whether it did; false means the PO is missing or neither an RFQ nor approved.
func (s *Service) MarkPOPrinted(ctx context.Context, number, on string) (bool, error) {
	n, err := s.q.MarkPOPrinted(ctx, dbq.MarkPOPrintedParams{PrintedOn: on, Number: number})
	return n > 0, err
}

// CreatePOStatusEvent records a status change on poID; from is nil on creation.
func (s *Service) CreatePOStatusEvent(ctx context.Context, poID int, from *string, to, changedBy string) error {
	return s.createPOStatusEvent(ctx, poID, from, to, sql.NullString{}, changedBy)
}

func (s *Service) createPOStatusEvent(ctx context.Context, poID int, from *string, to string, note sql.NullString, changedBy string) error {
	var f sql.NullString
	if from != nil {
		f = sql.NullString{String: *from, Valid: true}
	}
	return s.q.CreatePOStatusEvent(ctx, dbq.CreatePOStatusEventParams{PoID: poID, FromStatus: f, ToStatus: to, Note: note, ChangedBy: changedBy})
}

// InsertPOLines adds lines to poID in order. Only the line number, snapshots, description, qty, unit
// cost, vendor PN and part id are written; a blank revision becomes the part's current one.
func (s *Service) InsertPOLines(ctx context.Context, poID int, lines []POLine) error {
	if len(lines) == 0 {
		return nil
	}
	arg, err := poLinesJSON(lines)
	if err != nil {
		return err
	}
	return s.q.InsertPOLines(ctx, dbq.InsertPOLinesParams{PoID: poID, Rows: arg})
}

// LinkRFQParts links RFQ poID's supplier to the parts on its lines that have no link to it yet. The
// parts' preferred suppliers are left alone.
func (s *Service) LinkRFQParts(ctx context.Context, poID int) error {
	return s.q.LinkRFQParts(ctx, poID)
}

// SetPreferredFromPO makes PO poID's supplier the preferred one of the parts on its lines that have
// none.
func (s *Service) SetPreferredFromPO(ctx context.Context, poID int) error {
	return s.q.SetPreferredFromPO(ctx, poID)
}

// UpdatePOLines overwrites the lines, by ID, with the fields InsertPOLines writes; a line on another
// PO is left alone.
func (s *Service) UpdatePOLines(ctx context.Context, poID int, lines []POLine) error {
	if len(lines) == 0 {
		return nil
	}
	arg, err := poLinesJSON(lines)
	if err != nil {
		return err
	}
	return s.q.UpdatePOLines(ctx, dbq.UpdatePOLinesParams{Rows: arg, PoID: poID})
}

// DeletePOLines deletes the lines that belong to poID.
func (s *Service) DeletePOLines(ctx context.Context, poID int, ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	arg, err := db.JSONRows(ids)
	if err != nil {
		return err
	}
	return s.q.DeletePOLines(ctx, dbq.DeletePOLinesParams{PoID: poID, Ids: arg})
}

// poLinesJSON is lines as the rows argument of InsertPOLines and UpdatePOLines.
func poLinesJSON(lines []POLine) (string, error) {
	type row struct {
		Ord              int             `json:"ord"`
		ID               int             `json:"id"`
		LineNumber       int             `json:"line_number"`
		PartNumber       string          `json:"part_number"`
		Revision         string          `json:"revision"`
		Description      string          `json:"description"`
		Qty              decimal.Decimal `json:"qty"`
		UnitCost         decimal.Decimal `json:"unit_cost"`
		VendorPartNumber string          `json:"vendor_part_number"`
		PartID           *int            `json:"part_id"`
	}
	rows := make([]row, len(lines))
	for i, l := range lines {
		rows[i] = row{i, l.ID, l.LineNumber, l.PartNumberSnapshot, l.RevisionSnapshot, l.Description,
			l.Qty, l.UnitCost, l.VendorPartNumber, l.PartID}
	}
	return db.JSONRows(rows)
}

// SetPOStatus moves PO id from from to to (is_active follows to in SQL) and bumps
// date_modified; closing sets date_closed to today if unset, reopening from closed clears it.
func (s *Service) SetPOStatus(ctx context.Context, id int, from, to string, today time.Time) error {
	return s.q.SetPOStatus(ctx, dbq.SetPOStatusParams{ToStatus: to, FromStatus: from, ID: id, Today: today})
}

// SetPOApproval sets PO id's approval_status.
func (s *Service) SetPOApproval(ctx context.Context, id int, approval string) error {
	return s.q.SetPOApproval(ctx, dbq.SetPOApprovalParams{ApprovalStatus: approval, ID: id})
}

// CreatePOApprovalEvent records an approval action on poID; a nil note is stored as NULL.
func (s *Service) CreatePOApprovalEvent(ctx context.Context, poID int, action string, note *string, changedBy string) error {
	var n sql.NullString
	if note != nil {
		n = sql.NullString{String: *note, Valid: true}
	}
	return s.q.CreatePOApprovalEvent(ctx, dbq.CreatePOApprovalEventParams{PoID: poID, Action: action, Note: n, ChangedBy: changedBy})
}

// POLineReceipt is a quantity received on a po_line.
type POLineReceipt struct {
	ID  int             `json:"id"`
	Qty decimal.Decimal `json:"qty"`
}

// ReceivePOLines adds each quantity to its line's received_qty and sets date_received to on. A line
// can appear only once in rows.
func (s *Service) ReceivePOLines(ctx context.Context, rows []POLineReceipt, on time.Time) error {
	if len(rows) == 0 {
		return nil
	}
	arg, err := db.JSONRows(rows)
	if err != nil {
		return err
	}
	return s.q.ReceivePOLines(ctx, dbq.ReceivePOLinesParams{DateReceived: &on, Rows: arg})
}

// ListPOLineQtys returns poID's lines with only Qty and ReceivedQty set.
func (s *Service) ListPOLineQtys(ctx context.Context, poID int) ([]POLine, error) {
	rows, err := s.q.ListPOLineQtys(ctx, poID)
	if err != nil {
		return nil, err
	}
	out := make([]POLine, len(rows))
	for i, r := range rows {
		out[i] = POLine{Qty: r.Qty, ReceivedQty: r.ReceivedQty}
	}
	return out, nil
}

// SumPOLines returns the sum of qty × unit cost over poID's lines.
func (s *Service) SumPOLines(ctx context.Context, poID int) (decimal.Decimal, error) {
	return s.q.SumPOLines(ctx, poID)
}

// RFQQuote is a quote's id, status and links; a NULL status reads as "".
type RFQQuote = dbq.GetRFQQuoteRow

// GetRFQQuote returns the PO with number's id, status and links; sql.ErrNoRows when there is none.
func (s *Service) GetRFQQuote(ctx context.Context, number string) (RFQQuote, error) {
	return s.q.GetRFQQuote(ctx, number)
}

// OpenRFQLine is one (quote, line) row of a quote still in 'rfq'; PolID is nil for a quote without lines.
type OpenRFQLine = dbq.ListOpenRFQLinesRow

// ListOpenRFQLines returns the lines of every quote still in 'rfq', newest RFQ first, quotes in id
// order; groupID limits it to one RFQ, nil means all.
func (s *Service) ListOpenRFQLines(ctx context.Context, groupID *int) ([]OpenRFQLine, error) {
	return s.q.ListOpenRFQLines(ctx, groupID)
}

// POLineAdd raises line ID's quantity by Qty, and links it to PartID if it has no part.
type POLineAdd struct {
	ID     int             `json:"id"`
	Qty    decimal.Decimal `json:"qty"`
	PartID int             `json:"part_id"`
}

// AddPOLineQtys applies rows. A line can appear only once in them.
func (s *Service) AddPOLineQtys(ctx context.Context, rows []POLineAdd) error {
	if len(rows) == 0 {
		return nil
	}
	arg, err := db.JSONRows(rows)
	if err != nil {
		return err
	}
	return s.q.AddPOLineQtys(ctx, arg)
}

// ListOpenRFQLineIDs returns the ids of every line of every quote in RFQ group groupID that is
// still in 'rfq'.
func (s *Service) ListOpenRFQLineIDs(ctx context.Context, groupID int) ([]int, error) {
	return s.q.ListOpenRFQLineIDs(ctx, groupID)
}

// CountRFQGroupQuotes returns how many quotes RFQ group groupID has and how many are still in 'rfq'.
func (s *Service) CountRFQGroupQuotes(ctx context.Context, groupID int) (total, open int, err error) {
	r, err := s.q.CountRFQGroupQuotes(ctx, groupID)
	return r.Total, r.Open, err
}

// SetRFQLineQuote sets line id's quoted unit cost and lead time (nil clears it); a no-op on a
// line whose quote is no longer in 'rfq'.
func (s *Service) SetRFQLineQuote(ctx context.Context, id int, unitCost decimal.Decimal, leadDays *int) error {
	return s.q.SetRFQLineQuote(ctx, dbq.SetRFQLineQuoteParams{UnitCost: unitCost, LeadTimeDays: leadDays, ID: id})
}

// RecomputeRFQTotals sets every still-'rfq' quote's total in group groupID to its line sum plus
// its own tax/shipping/misc.
func (s *Service) RecomputeRFQTotals(ctx context.Context, groupID int) error {
	return s.q.RecomputeRFQTotals(ctx, groupID)
}

// LockRFQGroup locks group groupID's quotes in id order for the rest of the transaction.
func (s *Service) LockRFQGroup(ctx context.Context, groupID int) error {
	_, err := s.q.LockRFQGroup(ctx, groupID)
	return err
}

// AwardRFQQuote closes quote id out as the winner; false when it is no longer in 'rfq'.
func (s *Service) AwardRFQQuote(ctx context.Context, id int) (bool, error) {
	n, err := s.q.AwardRFQQuote(ctx, id)
	return n > 0, err
}

// DeclineRFQQuote cancels quote id; false when it is no longer in 'rfq' (left untouched).
func (s *Service) DeclineRFQQuote(ctx context.Context, id int) (bool, error) {
	n, err := s.q.DeclineRFQQuote(ctx, id)
	return n > 0, err
}

// ListOpenRFQSiblings returns the ids of group groupID's quotes other than exceptID still in 'rfq'.
func (s *Service) ListOpenRFQSiblings(ctx context.Context, groupID, exceptID int) ([]int, error) {
	return s.q.ListOpenRFQSiblings(ctx, dbq.ListOpenRFQSiblingsParams{GroupID: groupID, ID: exceptID})
}

// CopyPOForConversion duplicates PO sourceID's header as a draft PO at number (no RFQ group,
// ordered today, approval not submitted) and returns its id.
func (s *Service) CopyPOForConversion(ctx context.Context, sourceID int, number string, today time.Time) (int, error) {
	return s.q.CopyPOForConversion(ctx, dbq.CopyPOForConversionParams{Number: number, SourceID: sourceID, Today: today})
}

// CopyPOLines copies PO sourceID's lines onto PO poID.
func (s *Service) CopyPOLines(ctx context.Context, sourceID, poID int) error {
	return s.q.CopyPOLines(ctx, dbq.CopyPOLinesParams{PoID: poID, SourceID: sourceID})
}

// CreatePOStatusEventNote is CreatePOStatusEvent with a note.
func (s *Service) CreatePOStatusEventNote(ctx context.Context, poID int, from *string, to, note, changedBy string) error {
	return s.createPOStatusEvent(ctx, poID, from, to, sql.NullString{String: note, Valid: true}, changedBy)
}
