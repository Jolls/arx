//go:build integration

package main

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	"arx/internal/inventory"
)

// A build's ledger rows follow ListBuildLines, so its order must not depend on the BOM (ascending
// component id). The lock order doesn't come from here: RecordTxns locks the parts itself.
func TestIntegration_BuildLinesOrderedByComponentID(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	parent, _, cleanup := seedThrowawayPart(t, h, ctx, "268")
	t.Cleanup(cleanup)
	var comps []int
	for range 3 {
		id, _, c := seedThrowawayPart(t, h, ctx, "268")
		t.Cleanup(c)
		comps = append(comps, id) // ascending: each id is newer than the last
	}
	tx := invTx(t, h)

	// Insert the BOM lines highest component first, so heap order is descending.
	for i := len(comps) - 1; i >= 0; i-- {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO bom (parent_part_id, component_part_id, line_number, qty) VALUES ($1, $2, $3, 1)`,
			parent, comps[i], len(comps)-i); err != nil {
			t.Fatalf("seed bom: %v", err)
		}
	}

	// bom has no index on parent_part_id, so without an ORDER BY the row order is whatever the
	// planner's join gives. Pin it to nested loop (bom heap order) so the test can't pass by chance.
	for _, s := range []string{`SET LOCAL enable_hashjoin = off`, `SET LOCAL enable_mergejoin = off`} {
		if _, err := tx.ExecContext(ctx, s); err != nil {
			t.Fatal(err)
		}
	}

	lines, err := inventory.New(tx).ListBuildLines(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != len(comps) {
		t.Fatalf("got %d build lines, want %d", len(lines), len(comps))
	}
	for i, l := range lines {
		if l.ComponentPartID != comps[i] {
			t.Errorf("line %d component = %d, want %d (ascending component id)", i, l.ComponentPartID, comps[i])
		}
	}
}

// #268: a stock write locks its parts in ascending id order, whatever the order of its rows. While it waits
// for the lowest one, the others must still be free.
func TestIntegration_RecordTxnsLocksPartsInOrder(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	ids, _ := saveParts(t, h, 10)
	// Rewrite the lowest part last, so a scan of the table meets the others first.
	for _, id := range slices.Backward(ids) {
		scaleExec(t, h, `UPDATE part SET description='moved' WHERE id=$1`, id)
	}

	holder := invTx(t, h)
	if _, err := holder.ExecContext(ctx, `SELECT 1 FROM part WHERE id=$1 FOR UPDATE`, ids[0]); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- h.inTx(ctx, func(tx *txLogger) error {
			var txns []inventory.Txn
			for _, id := range slices.Backward(ids) {
				txns = append(txns, inventory.Txn{PartID: id, Type: "adjustment", Qty: d(1), Date: time.Now()})
			}
			return inventory.New(tx).RecordTxns(ctx, txns)
		})
	}()
	waitForLockWaiter(t, h, ctx)
	for _, id := range ids[1:] {
		if _, err := holder.ExecContext(ctx, `SELECT 1 FROM part WHERE id=$1 FOR UPDATE NOWAIT`, id); err != nil {
			t.Fatalf("part %d is locked before part %d: %v", id, ids[0], err)
		}
	}
	if err := holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	stockMatchesLedger(t, h, ids...)
}

// Two builds that share components, one of them building the other's component, run at the same time
// without a deadlock and without losing a stock change.
func TestIntegration_ConcurrentBuildsShareComponents(t *testing.T) {
	h := liveHandler(t)
	ids, _ := saveParts(t, h, 4)
	sub, shared, other, top := ids[0], ids[1], ids[2], ids[3]
	t.Cleanup(func() {
		smokeExec(context.Background(), h, `DELETE FROM bom WHERE parent_part_id IN ($1,$2)`, sub, top)
	})
	scaleExec(t, h, `INSERT INTO bom (parent_part_id, component_part_id, line_number, qty) VALUES
		($1,$3,1,1), ($2,$1,1,1), ($2,$3,2,2), ($2,$4,3,1)`, sub, top, shared, other)

	const rounds = 15
	var wg sync.WaitGroup
	for _, part := range []int{sub, top} {
		wg.Go(func() {
			for range rounds {
				if rec := wPost(h.PartBuildCreate, "/part/x/build", url.Values{"qty": {"1"}}, part); rec.Code != http.StatusFound {
					t.Errorf("build of %d: status %d: %s", part, rec.Code, rec.Body.String())
					return
				}
			}
		})
	}
	wg.Wait()
	for id, want := range map[int]int{sub: 0, shared: -3 * rounds, other: -rounds, top: rounds} {
		if got := scaleScan(t, h, `SELECT stock_on_hand::int FROM part WHERE id=$1`, id); got != want {
			t.Errorf("part %d stock = %d, want %d", id, got, want)
		}
	}
	stockMatchesLedger(t, h, ids...)
}
