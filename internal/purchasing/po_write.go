package purchasing

import (
	"context"
	"fmt"

	"github.com/shopspring/decimal"
)

// The PO save sequences (#624). Build the service over a tx: the caller owns the commit and takes
// the PO's row lock first. Every error names the step that failed, e.g. "adding PO line: ...".

// CreatePOWithLines writes a new PO: its header (CreatePO's fields), the creation status event, its
// lines and its total. A PO in status "rfq" also joins RFQ group po.RfqGroupID; nil starts a group
// named after the PO's own id (#270). An RFQ's supplier is linked to the parts on its lines too. It
// returns the PO's id.
func (s *Service) CreatePOWithLines(ctx context.Context, po PO, lines []POLine, actor string) (int, error) {
	id, err := s.CreatePO(ctx, po)
	if err != nil {
		return 0, fmt.Errorf("creating PO: %w", err)
	}
	if err := s.CreatePOStatusEvent(ctx, id, nil, po.Status, actor); err != nil {
		return 0, fmt.Errorf("recording PO status: %w", err)
	}
	if po.Status == "rfq" {
		groupID := id
		if po.RfqGroupID != nil {
			groupID = *po.RfqGroupID
		}
		if err := s.SetRFQGroup(ctx, id, groupID); err != nil {
			return 0, fmt.Errorf("setting RFQ group: %w", err)
		}
	}
	if err := s.InsertPOLines(ctx, id, lines); err != nil {
		return 0, fmt.Errorf("adding PO line: %w", err)
	}
	if po.Status == "rfq" {
		if err := s.LinkRFQParts(ctx, id); err != nil {
			return 0, fmt.Errorf("linking supplier to parts: %w", err)
		}
	}
	var lineSum decimal.Decimal
	for _, l := range lines {
		lineSum = lineSum.Add(l.Qty.Mul(l.UnitCost))
	}
	if err := s.SetPOTotal(ctx, id, poTotal(lineSum, po)); err != nil {
		return 0, fmt.Errorf("updating PO total: %w", err)
	}
	return id, nil
}

// POEdit is one save of a PO: its header (PO.Number says which PO) and the line changes.
type POEdit struct {
	PO     PO
	Delete []int    // po_line ids
	Update []POLine // by ID
	Add    []POLine
}

// UpdatePOWithLines writes in to the PO in st: line deletes, updates and inserts, then the header
// with the total of the remaining lines. An approved or pending PO goes back to not_submitted
// (#267). An RFQ's supplier is linked to the parts on its lines, as in CreatePOWithLines. Status and
// is_active are left alone: they change only through ChangeStatus. st must come from LockPOState on
// the same transaction, so the approval can't go stale (#261).
func (s *Service) UpdatePOWithLines(ctx context.Context, st POState, in POEdit, actor string) error {
	if err := s.DeletePOLines(ctx, st.ID, in.Delete); err != nil {
		return fmt.Errorf("deleting PO line: %w", err)
	}
	if err := s.UpdatePOLines(ctx, st.ID, in.Update); err != nil {
		return fmt.Errorf("updating PO line: %w", err)
	}
	if err := s.InsertPOLines(ctx, st.ID, in.Add); err != nil {
		return fmt.Errorf("adding PO line: %w", err)
	}
	// Read inside the transaction, so the sum sees the line changes above.
	lineSum, err := s.SumPOLines(ctx, st.ID)
	if err != nil {
		return fmt.Errorf("recalculating PO total: %w", err)
	}
	if err := s.UpdatePOHeader(ctx, in.PO.Number, poTotal(lineSum, in.PO), in.PO); err != nil {
		return fmt.Errorf("saving PO: %w", err)
	}
	// After the header, which can change the supplier.
	if st.Status == "rfq" {
		if err := s.LinkRFQParts(ctx, st.ID); err != nil {
			return fmt.Errorf("linking supplier to parts: %w", err)
		}
	}
	if st.ApprovalStatus == "approved" || st.ApprovalStatus == "pending" {
		if err := s.ResetApproval(ctx, st.ID, "PO edited after "+st.ApprovalStatus, actor); err != nil {
			return fmt.Errorf("resetting approval: %w", err)
		}
	}
	return nil
}

// poTotal is the PO total: the line sum plus tax, shipping and misc (nil reads as 0).
func poTotal(lineSum decimal.Decimal, po PO) decimal.Decimal {
	for _, d := range []*decimal.Decimal{po.Tax1, po.ShippingCost, po.MiscCost} {
		if d != nil {
			lineSum = lineSum.Add(*d)
		}
	}
	return lineSum
}
