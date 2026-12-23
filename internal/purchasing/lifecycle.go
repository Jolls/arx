package purchasing

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Transitions maps each PO status to the statuses it may move to.
var Transitions = map[string][]string{
	"rfq":                {"cancelled"}, // decline (#270); awarding is a duplicate-to-PO via RFQConvert
	"draft":              {"open", "cancelled"},
	"open":               {"sent", "cancelled"},
	"sent":               {"partially_received", "closed", "cancelled"},
	"partially_received": {"closed", "cancelled"},
	"closed":             {"open"},  // reopen
	"cancelled":          {"draft"}, // reopen
}

// CanTransition reports whether a PO may move from status from to status to.
func CanTransition(from, to string) bool {
	return slices.Contains(Transitions[from], to)
}

// ApprovalAllowsSend reports whether a PO in the given approval status may be
// sent or printed (#267).
func ApprovalAllowsSend(approval string) bool { return approval == "approved" }

// ChangeStatus's rule errors; any other error is a database error.
var (
	ErrBadTransition = errors.New("status change not allowed")
	ErrNotApproved   = errors.New("PO is not approved")
)

// ChangeStatus moves the PO in st to target: it checks the transition and the
// approval gate (a PO cannot be sent until approved, #267), records the status
// event, sets the status (is_active and date_closed follow in SQL) and, when
// cancelling, clears any approval so a reopened PO goes through approval again.
// st must come from LockPOState on the same transaction, so the checks run
// against the locked row (#191, #261).
func (s *Service) ChangeStatus(ctx context.Context, st POState, target, actor string, now time.Time) error {
	if !CanTransition(st.Status, target) {
		return ErrBadTransition
	}
	if target == "sent" && !ApprovalAllowsSend(st.ApprovalStatus) {
		return ErrNotApproved
	}
	if err := s.CreatePOStatusEvent(ctx, st.ID, &st.Status, target, actor); err != nil {
		return err
	}
	if err := s.SetPOStatus(ctx, st.ID, st.Status, target, now); err != nil {
		return err
	}
	if target == "cancelled" && st.ApprovalStatus != "not_submitted" {
		return s.ResetApproval(ctx, st.ID, "PO cancelled", actor)
	}
	return nil
}

// UpdateReceiptStatus moves the sent or partially received PO in st to the status its lines'
// receipts call for (receiptStatus), if that differs. st must come from LockPOState on the
// transaction that recorded the receipts.
func (s *Service) UpdateReceiptStatus(ctx context.Context, st POState, actor string, now time.Time) error {
	lines, err := s.ListPOLineQtys(ctx, st.ID)
	if err != nil {
		return fmt.Errorf("reloading PO lines: %w", err)
	}
	target := receiptStatus(lines)
	if target == "" || target == st.Status {
		return nil
	}
	// From sent or partially_received, every derived target is an allowed transition.
	if err := s.ChangeStatus(ctx, st, target, actor, now); err != nil {
		return fmt.Errorf("updating PO status: %w", err)
	}
	return nil
}

// receiptStatus returns the status a sent / partially-received PO should
// hold given its current lines: "closed" when every line is fully received
// (received >= ordered), "partially_received" when any qty has been received, or
// "" (no change) when nothing has been received.
func receiptStatus(items []POLine) string {
	if len(items) == 0 {
		return ""
	}
	anyReceived, allFull := false, true
	for _, it := range items {
		if it.ReceivedQty.IsPositive() {
			anyReceived = true
		}
		if it.ReceivedQty.LessThan(it.Qty) {
			allFull = false
		}
	}
	switch {
	case allFull:
		return "closed"
	case anyReceived:
		return "partially_received"
	default:
		return ""
	}
}

// ResetApproval clears PO poID's approval back to not_submitted and logs a
// 'reset' approval event with note. Used when an edit or a cancellation
// invalidates a prior approval decision (#267).
func (s *Service) ResetApproval(ctx context.Context, poID int, note, actor string) error {
	if err := s.SetPOApproval(ctx, poID, "not_submitted"); err != nil {
		return err
	}
	return s.CreatePOApprovalEvent(ctx, poID, "reset", &note, actor)
}

// DeclineRFQSiblings cancels group groupID's quotes other than awardedID (retained, not deleted) and
// records note on each. A quote no longer in 'rfq', e.g. changed meanwhile, is left alone (#191).
func (s *Service) DeclineRFQSiblings(ctx context.Context, groupID, awardedID int, note, actor string) error {
	ids, err := s.ListOpenRFQSiblings(ctx, groupID, awardedID)
	if err != nil {
		return fmt.Errorf("finding sibling quotes: %w", err)
	}
	rfq := "rfq"
	for _, id := range ids {
		declined, err := s.DeclineRFQQuote(ctx, id)
		if err != nil {
			return fmt.Errorf("declining quote: %w", err)
		}
		if !declined {
			continue
		}
		if err := s.CreatePOStatusEventNote(ctx, id, &rfq, "cancelled", note, actor); err != nil {
			return fmt.Errorf("recording decline: %w", err)
		}
	}
	return nil
}
