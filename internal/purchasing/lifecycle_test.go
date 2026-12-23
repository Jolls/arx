package purchasing

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestApprovalAllowsSend(t *testing.T) {
	if !ApprovalAllowsSend("approved") {
		t.Error("ApprovalAllowsSend(approved) = false, want true")
	}
	for _, s := range []string{"not_submitted", "pending", "rejected", ""} {
		if ApprovalAllowsSend(s) {
			t.Errorf("ApprovalAllowsSend(%q) = true, want false", s)
		}
	}
}

func TestCanTransition(t *testing.T) {
	allowed := []struct{ from, to string }{
		{"rfq", "cancelled"}, // decline (#270)
		{"draft", "open"},
		{"draft", "cancelled"},
		{"open", "sent"},
		{"sent", "partially_received"},
		{"sent", "closed"},
		{"partially_received", "closed"},
		{"closed", "open"},     // reopen
		{"cancelled", "draft"}, // reopen
	}
	for _, c := range allowed {
		if !CanTransition(c.from, c.to) {
			t.Errorf("CanTransition(%q,%q) = false, want true", c.from, c.to)
		}
	}

	disallowed := []struct{ from, to string }{
		{"rfq", "draft"},               // awarding is a duplicate-to-PO, not a generic transition (#270)
		{"rfq", "sent"},                // RFQ can only be declined
		{"draft", "rfq"},               // nothing transitions into rfq
		{"draft", "sent"},              // must go through open
		{"draft", "closed"},            // skips the chain
		{"open", "partially_received"}, // must be sent first
		{"closed", "cancelled"},        // closed only reopens to open
		{"cancelled", "open"},          // cancelled only reopens to draft
		{"sent", "draft"},              // no backward jump
		{"draft", "draft"},             // no self-transition
		{"bogus", "open"},              // unknown source
	}
	for _, c := range disallowed {
		if CanTransition(c.from, c.to) {
			t.Errorf("CanTransition(%q,%q) = true, want false", c.from, c.to)
		}
	}
}

func TestReceiptStatus(t *testing.T) {
	line := func(ordered, received float64) POLine {
		return POLine{Qty: decimal.NewFromFloat(ordered), ReceivedQty: decimal.NewFromFloat(received)}
	}
	cases := []struct {
		name  string
		items []POLine
		want  string
	}{
		{"nothing received", []POLine{line(10, 0), line(5, 0)}, ""},
		{"some received", []POLine{line(10, 4), line(5, 0)}, "partially_received"},
		{"all fully received", []POLine{line(10, 10), line(5, 5)}, "closed"},
		{"over-receipt counts as full", []POLine{line(10, 12), line(5, 5)}, "closed"},
		{"mixed full and partial", []POLine{line(10, 10), line(5, 2)}, "partially_received"},
		{"no lines", nil, ""},
	}
	for _, c := range cases {
		if got := receiptStatus(c.items); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
