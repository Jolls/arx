package purchasing

import (
	"context"
	"errors"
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

// ResetApproval clears PO poID's approval back to not_submitted and logs a
// 'reset' approval event with note. Used when an edit or a cancellation
// invalidates a prior approval decision (#267).
func (s *Service) ResetApproval(ctx context.Context, poID int, note, actor string) error {
	if err := s.SetPOApproval(ctx, poID, "not_submitted"); err != nil {
		return err
	}
	return s.CreatePOApprovalEvent(ctx, poID, "reset", &note, actor)
}
