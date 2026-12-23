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
// named after the PO's own id (#270).
func (s *Service) CreatePOWithLines(ctx context.Context, po PO, lines []POLine, actor string) error {
	id, err := s.CreatePO(ctx, po)
	if err != nil {
		return fmt.Errorf("creating PO: %w", err)
	}
	if err := s.CreatePOStatusEvent(ctx, id, nil, po.Status, actor); err != nil {
		return fmt.Errorf("recording PO status: %w", err)
	}
	if po.Status == "rfq" {
		groupID := id
		if po.RfqGroupID != nil {
			groupID = *po.RfqGroupID
		}
		if err := s.SetRFQGroup(ctx, id, groupID); err != nil {
			return fmt.Errorf("setting RFQ group: %w", err)
		}
	}
	if err := s.addPOLines(ctx, id, lines); err != nil {
		return err
	}
	var lineSum decimal.Decimal
	for _, l := range lines {
		lineSum = lineSum.Add(l.Qty.Mul(l.UnitCost))
	}
	if err := s.SetPOTotal(ctx, id, poTotal(lineSum, po)); err != nil {
		return fmt.Errorf("updating PO total: %w", err)
	}
	return nil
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
// (#267). Status and is_active are left alone: they change only through ChangeStatus. st must come
// from LockPOState on the same transaction, so the approval can't go stale (#261).
func (s *Service) UpdatePOWithLines(ctx context.Context, st POState, in POEdit, actor string) error {
	for _, id := range in.Delete {
		if err := s.DeletePOLine(ctx, st.ID, id); err != nil {
			return fmt.Errorf("deleting PO line: %w", err)
		}
	}
	for _, l := range in.Update {
		l.RevisionSnapshot = s.LineRevision(ctx, l.RevisionSnapshot, l.PartID)
		if err := s.UpdatePOLine(ctx, st.ID, l); err != nil {
			return fmt.Errorf("updating PO line: %w", err)
		}
	}
	if err := s.addPOLines(ctx, st.ID, in.Add); err != nil {
		return err
	}
	// Read inside the transaction, so the sum sees the line changes above.
	lineSum, err := s.SumPOLines(ctx, st.ID)
	if err != nil {
		return fmt.Errorf("recalculating PO total: %w", err)
	}
	if err := s.UpdatePOHeader(ctx, in.PO.Number, poTotal(lineSum, in.PO), in.PO); err != nil {
		return fmt.Errorf("saving PO: %w", err)
	}
	if st.ApprovalStatus == "approved" || st.ApprovalStatus == "pending" {
		if err := s.ResetApproval(ctx, st.ID, "PO edited after "+st.ApprovalStatus, actor); err != nil {
			return fmt.Errorf("resetting approval: %w", err)
		}
	}
	return nil
}

func (s *Service) addPOLines(ctx context.Context, poID int, lines []POLine) error {
	for _, l := range lines {
		l.RevisionSnapshot = s.LineRevision(ctx, l.RevisionSnapshot, l.PartID)
		if err := s.CreatePOLine(ctx, poID, l); err != nil {
			return fmt.Errorf("adding PO line: %w", err)
		}
	}
	return nil
}

// LineRevision returns the revision to store on a PO line: rev if given, else the current revision
// of partID, so a save always captures the snapshot. "" without a part or for an unknown one.
func (s *Service) LineRevision(ctx context.Context, rev string, partID *int) string {
	if rev != "" || partID == nil {
		return rev
	}
	rev, _ = s.q.GetPartRevision(ctx, *partID) // unknown part → ""
	return rev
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
