package main

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"arx/internal/inventory"
	"github.com/shopspring/decimal"
)

// recordInventoryTxn appends one row to the inventory ledger and updates the
// part's cached stock_on_hand by the same signed qty, inside the caller's tx.
// Shared by manual adjustments (#272/#274) and PO receiving (#269). poLineID is
// nil for everything except receipts. lotID (#676) is the lot this movement touched
// — the lot created on a receipt, the component lot consumed by a build issue, or the
// output lot produced by a build receipt — and is nil for non-lot-tracked parts.
// buildID (#677) is the build that wrote this row (component issue / output receipt),
// nil for movements not driven by a build.
func (h *Handler) recordInventoryTxn(r *http.Request, tx *txLogger, partID int, txnType string, qty decimal.Decimal, txnDate time.Time, reference, note string, poLineID, lotID, buildID *int) error {
	return inventory.New(tx).RecordTxns(r.Context(), []inventory.Txn{{
		PartID: partID, Type: txnType, Qty: qty, Date: txnDate, Username: h.actorName(r),
		Reference: reference, Note: note, POLineID: poLineID, LotID: lotID, BuildID: buildID,
	}})
}

// InventoryTxnView is one ledger row for the Transactions tab, with the running
// on-hand balance as of that transaction.
type InventoryTxnView struct {
	Type      string
	Qty       decimal.Decimal
	Date      string
	Username  string
	Reference string
	Note      string
	LotID     int
	LotNumber string
	Balance   decimal.Decimal
}

// ledgerWithBalances takes ledger rows oldest-first, fills each row's running
// on-hand Balance (accumulated oldest→newest), and returns them newest-first for
// display. Pure function so the balance math is unit-testable.
func ledgerWithBalances(asc []InventoryTxnView) []InventoryTxnView {
	var balance decimal.Decimal
	for i := range asc {
		balance = balance.Add(asc[i].Qty)
		asc[i].Balance = balance
	}
	out := make([]InventoryTxnView, len(asc))
	for i, v := range asc {
		out[len(asc)-1-i] = v
	}
	return out
}

// ── PartTransactions — GET /part/{id}/transactions ───────────────────────────

func (h *Handler) PartTransactions(w http.ResponseWriter, r *http.Request) {
	var rows []inventory.LedgerRow
	var lots []inventory.LotOption
	var lotsErr error
	// Lots are read alongside the ledger, before the part says whether it is
	// lot-tracked, so they cost no extra round trip (#514); the result is
	// discarded below for untracked parts.
	data, p, ok := h.partTab(w, r, "transactions", func(ctx context.Context, pid int) error {
		var ledgerErr error
		_ = parallel(ctx,
			func(ctx context.Context) error { rows, ledgerErr = h.inventory().ListLedger(ctx, pid); return nil },
			func(ctx context.Context) error { lots, lotsErr = h.inventory().ListActiveLots(ctx, pid); return nil },
		)
		return pageErr("Error retrieving transactions", ledgerErr)
	})
	if !ok {
		return
	}
	if !p.IsLotTracked() {
		lots = nil
	} else if lotsErr != nil {
		h.renderError(w, r, h.userErr("Error retrieving lots", lotsErr))
		return
	}
	asc := make([]InventoryTxnView, len(rows))
	for i, row := range rows {
		asc[i] = InventoryTxnView{
			Type: row.TxnType, Qty: row.Qty, Date: row.TxnDate.Format("2006-01-02"), Username: row.Username,
			Reference: row.Reference, Note: row.Note, LotID: row.LotID, LotNumber: row.LotNumber,
		}
	}
	txns := ledgerWithBalances(asc)

	data["Txns"] = txns
	data["Lots"] = lots
	data["Today"] = h.userNow(r).Format("2006-01-02")
	h.render(w, r, "parts/part_transactions.html", data)
}

// ── PartStockAdjust — POST /part/{id}/adjust-stock ───────────────────────────

func (h *Handler) PartStockAdjust(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "transactions")
	if !ok {
		return
	}
	partID := p.ID
	if err := r.ParseForm(); err != nil {
		h.renderError(w, r, h.userErr("Error parsing form", err))
		return
	}
	qty, err := parseDecimal(fv(r, "qty"))
	if err != nil || qty.IsZero() {
		h.renderError(w, r, "Enter a non-zero quantity (use a negative value to remove stock).")
		return
	}
	reason := fv(r, "reason")
	if reason == "" {
		h.renderError(w, r, "A reason is required for a stock adjustment.")
		return
	}
	txnDate := parseFormDate(fv(r, "txn_date"))
	if txnDate == nil {
		now := h.userNow(r)
		txnDate = &now
	}

	if err := h.inTx(r.Context(), func(tx *txLogger) error {

		// A lot-tracked part must attribute every adjustment to a lot — same invariant
		// a build's component consumption enforces — either an existing active lot or
		// a brand-new one named on the spot (e.g. a cycle count finding stock that isn't
		// part of any existing lot). Non-lot-tracked parts ignore both fields entirely.
		var lotID *int
		if p.IsLotTracked() {
			lotStr := fv(r, "lot_id")
			newLotNumber := fv(r, "new_lot_number")
			switch {
			case lotStr != "" && newLotNumber != "":
				return badRequest("Choose an existing lot or enter a new lot number, not both.")
			case lotStr != "":
				picked, err := strconv.Atoi(lotStr)
				if err != nil {
					return badRequest("Invalid lot selection.")
				}
				okLot, err := inventory.New(tx).LotBelongsToPart(r.Context(), picked, partID)
				if err != nil {
					return serverErr("Error validating lot", err)
				}
				if !okLot {
					return badRequest("Selected lot is not an active lot of this part.")
				}
				lotID = &picked
			case newLotNumber != "":
				created, err := inventory.New(tx).CreateLot(r.Context(), partID,
					inventory.LotCreate{LotNumber: newLotNumber, Description: "Manual entry"}, nil)
				if err != nil {
					return serverErr("Error creating lot", err)
				}
				lotID = &created
			default:
				return badRequest("This part is lot-controlled — select a lot or enter a new lot number.")
			}
		}

		if err := h.recordInventoryTxn(r, tx, partID, "adjustment", qty, *txnDate, "", reason, nil, lotID, nil); err != nil {
			return serverErr("Error recording adjustment", err)
		}

		return nil
	}); err != nil {
		h.failPage(w, r, err, "Error recording adjustment")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/transactions", partID), http.StatusFound)
}
