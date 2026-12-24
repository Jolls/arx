// Package inventory is the inventory domain (#190, #222): typed access to the stock ledger
// (inventory_transaction and part.stock_on_hand), lots, builds, serialized units and the
// genealogy edges between them, via the sqlc-generated queries in inventory.sql. Every method
// runs on the DBTX the Service was built over, so a caller inside a transaction (PO receiving,
// stock adjustment, a build) passes its tx and keeps one atomic unit of work.
package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"arx/internal/db"
	"arx/internal/dbq"
	"arx/internal/usererr"

	"github.com/shopspring/decimal"
)

// Service wraps the generated queries over one DBTX (a connection wrapper or a tx).
type Service struct{ q *dbq.Queries }

func New(conn dbq.DBTX) *Service { return &Service{q: dbq.New(conn)} }

func nullText(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

// ── Ledger ─────────────────────────────────────────────────────────────────────

// Txn is one ledger movement. Reference and Note are stored NULL when blank; the
// optional ids are nil for movements that don't involve a PO line, lot or build.
type Txn struct {
	PartID    int
	Type      string
	Qty       decimal.Decimal
	Date      time.Time
	Username  string
	Reference string
	Note      string
	POLineID  *int
	LotID     *int
	BuildID   *int
}

// RecordTxns appends the ledger rows in order, and moves each part's cached stock_on_hand by the sum
// of its rows. It locks the parts first, ascending by id, so two calls that share parts can't deadlock
// (#268): build the service over a tx.
func (s *Service) RecordTxns(ctx context.Context, txns []Txn) error {
	if len(txns) == 0 {
		return nil
	}
	type row struct {
		Ord       int             `json:"ord"`
		PartID    int             `json:"part_id"`
		Type      string          `json:"txn_type"`
		Qty       decimal.Decimal `json:"qty"`
		Date      string          `json:"txn_date"`
		Username  string          `json:"username"`
		Reference string          `json:"reference"`
		Note      string          `json:"note"`
		POLineID  *int            `json:"po_line_id"`
		LotID     *int            `json:"lot_id"`
		BuildID   *int            `json:"build_id"`
	}
	rows, partIDs := make([]row, len(txns)), make([]int, len(txns))
	for i, t := range txns {
		rows[i] = row{i, t.PartID, t.Type, t.Qty, t.Date.Format(time.DateOnly), t.Username, t.Reference, t.Note,
			t.POLineID, t.LotID, t.BuildID}
		partIDs[i] = t.PartID
	}
	ids, err := db.JSONRows(partIDs)
	if err != nil {
		return err
	}
	arg, err := db.JSONRows(rows)
	if err != nil {
		return err
	}
	if err := s.q.LockParts(ctx, ids); err != nil {
		return err
	}
	return s.q.InsertInventoryTxns(ctx, arg)
}

// ReceiptLine is one catalog PO line of a goods receipt.
type ReceiptLine struct {
	POLineID   int
	PartID     int
	Qty        decimal.Decimal
	LotTracked bool   // the line gets a lot of its own
	VendorLot  string // supplier's own lot/batch id; "" when unknown
}

// StockReceipt is one goods receipt on a PO.
type StockReceipt struct {
	PONumber string
	Date     time.Time
	Username string
	Lines    []ReceiptLine
}

// ReceiveStock posts a 'receipt' ledger row per line. A lot-tracked line (#676) gets this receipt's lot
// first, so its ledger row can reference it; the lot is numbered with its own id (#687) and described
// with the PO. Build the service over a tx. Every error names the step that failed.
func (s *Service) ReceiveStock(ctx context.Context, in StockReceipt) error {
	lots, err := s.createReceiptLots(ctx, "PO "+in.PONumber, in.Lines)
	if err != nil {
		return fmt.Errorf("creating lot: %w", err)
	}
	txns := make([]Txn, len(in.Lines))
	for i, l := range in.Lines {
		txns[i] = Txn{PartID: l.PartID, Type: "receipt", Qty: l.Qty, Date: in.Date, Username: in.Username,
			Reference: in.PONumber, POLineID: &l.POLineID}
		if lotID, ok := lots[l.POLineID]; ok {
			txns[i].LotID = &lotID
		}
	}
	if err := s.RecordTxns(ctx, txns); err != nil {
		return fmt.Errorf("recording receipt: %w", err)
	}
	return nil
}

// createReceiptLots inserts a lot for each lot-tracked line and returns their ids by PO line id.
func (s *Service) createReceiptLots(ctx context.Context, description string, lines []ReceiptLine) (map[int]int, error) {
	type row struct {
		Ord       int    `json:"ord"`
		PartID    int    `json:"part_id"`
		VendorLot string `json:"vendor_lot_number"`
		POLineID  int    `json:"po_line_id"`
	}
	var rows []row
	for i, l := range lines {
		if l.LotTracked {
			rows = append(rows, row{i, l.PartID, l.VendorLot, l.POLineID})
		}
	}
	if len(rows) == 0 {
		return nil, nil
	}
	arg, err := db.JSONRows(rows)
	if err != nil {
		return nil, err
	}
	created, err := s.q.CreateReceiptLots(ctx, dbq.CreateReceiptLotsParams{LotDescription: description, Rows: arg})
	if err != nil {
		return nil, err
	}
	lots := make(map[int]int, len(created))
	for _, c := range created {
		lots[c.PoLineID] = c.ID
	}
	return lots, nil
}

// LedgerRow is one ledger row with its lot (LotID 0 / LotNumber "" when none).
type LedgerRow = dbq.ListPartLedgerRow

// ListLedger returns a part's ledger oldest first.
func (s *Service) ListLedger(ctx context.Context, partID int) ([]LedgerRow, error) {
	return s.q.ListPartLedger(ctx, partID)
}

// ── Lots ───────────────────────────────────────────────────────────────────────

// LotStock is one lot's ledger balance (stock popout, #386).
type LotStock = dbq.ListPartLotStockRow

// PartLotStock returns a part's lots with a non-zero balance (newest first) and the
// balance not assigned to any lot.
func (s *Service) PartLotStock(ctx context.Context, partID int) ([]LotStock, decimal.Decimal, error) {
	rows, err := s.q.ListPartLotStock(ctx, partID)
	if err != nil {
		return nil, decimal.Zero, err
	}
	unlotted, err := s.q.GetPartUnlottedQty(ctx, partID)
	if err != nil {
		return nil, decimal.Zero, err
	}
	return rows, unlotted, nil
}

// LotOption is one active lot of a part, for a lot picker. Label is the lot number plus a
// vendor-lot hint.
type LotOption struct {
	ID    int
	Label string
}

// LotCreate groups CreateLot's free-text fields so a positional call can't swap VendorLot
// and Description.
type LotCreate struct {
	LotNumber   string // "" for auto-issued lots: defaults to the lot's own id (#687)
	VendorLot   string // supplier's own lot/batch id; "" when unknown
	Description string // human-readable provenance stored in lot_description
}

// CreateLot inserts one lot and returns its id. A blank LotNumber is then set to the lot's own
// id, which is unique by construction.
func (s *Service) CreateLot(ctx context.Context, partID int, c LotCreate, poLineID *int) (int, error) {
	id, err := s.q.CreateLot(ctx, dbq.CreateLotParams{
		PartID: partID, LotNumber: c.LotNumber, LotDescription: c.Description,
		VendorLotNumber: nullText(c.VendorLot), PoLineID: poLineID,
	})
	if err != nil || c.LotNumber != "" {
		return id, err
	}
	return id, s.q.SetLotNumber(ctx, dbq.SetLotNumberParams{LotNumber: strconv.Itoa(id), ID: id})
}

// ListActiveLots returns a part's active lots, newest first. Empty (not an error) when none.
func (s *Service) ListActiveLots(ctx context.Context, partID int) ([]LotOption, error) {
	rows, err := s.q.ListActiveLots(ctx, partID)
	if err != nil {
		return nil, err
	}
	var out []LotOption
	for _, r := range rows {
		label := r.LotNumber
		if r.VendorLot != "" {
			label += " (vendor " + r.VendorLot + ")"
		}
		out = append(out, LotOption{ID: r.ID, Label: label})
	}
	return out, nil
}

// LotBelongsToPart reports whether lotID is an active lot of partID.
func (s *Service) LotBelongsToPart(ctx context.Context, lotID, partID int) (bool, error) {
	n, err := s.q.CountActivePartLot(ctx, dbq.CountActivePartLotParams{ID: lotID, PartID: partID})
	return n == 1, err
}

// PartHasLot reports whether lotID is a lot of partID, retired or not.
func (s *Service) PartHasLot(ctx context.Context, lotID, partID int) (bool, error) {
	n, err := s.q.CountPartLot(ctx, dbq.CountPartLotParams{ID: lotID, PartID: partID})
	return n == 1, err
}

// PartHasBuild reports whether buildID is a build of partID.
func (s *Service) PartHasBuild(ctx context.Context, buildID, partID int) (bool, error) {
	n, err := s.q.CountPartBuild(ctx, dbq.CountPartBuildParams{ID: buildID, PartID: partID})
	return n == 1, err
}

// genealogyEdge is a lot consumed (Qty) into another.
type genealogyEdge struct {
	Ord         int             `json:"ord"`
	ParentLotID int             `json:"parent_lot_id"`
	Qty         decimal.Decimal `json:"qty_consumed"`
}

// recordGenealogy inserts lot→lot edges into childLotID.
func (s *Service) recordGenealogy(ctx context.Context, childLotID int, edges []genealogyEdge) error {
	if len(edges) == 0 {
		return nil
	}
	arg, err := db.JSONRows(edges)
	if err != nil {
		return err
	}
	return s.q.InsertGenealogyEdges(ctx, dbq.InsertGenealogyEdgesParams{ChildLotID: childLotID, Rows: arg})
}

// LotRow is one lot joined to its part, for the lot lists and a trace header. LotDescription
// is the provenance stored at creation ("PO <n>", "Build #<id>", "Manual entry"). TotalCount is
// the matching-lot count before the limit applies, the same on every row (see queryLots).
type LotRow = dbq.ListLotsRow

// queryLots runs ListLots; a nil filter is off. total is the matching count before n applies (0 when no rows).
func (s *Service) queryLots(ctx context.Context, id, partID, n *int) (lots []LotRow, total int, err error) {
	lots, err = s.q.ListLots(ctx, dbq.ListLotsParams{ID: id, PartID: partID, N: n})
	if err != nil || len(lots) == 0 {
		return nil, 0, err
	}
	return lots, lots[0].TotalCount, nil
}

func (s *Service) listLots(ctx context.Context, partID, n *int) ([]LotRow, error) {
	lots, _, err := s.queryLots(ctx, nil, partID, n)
	return lots, err
}

// ListPartLots returns every lot of a part, newest first.
func (s *Service) ListPartLots(ctx context.Context, partID int) ([]LotRow, error) {
	return s.listLots(ctx, &partID, nil)
}

// ListRecentPartLots returns a part's n newest lots and its total lot count.
func (s *Service) ListRecentPartLots(ctx context.Context, partID, n int) ([]LotRow, int, error) {
	return s.queryLots(ctx, nil, &partID, &n)
}

// ListAllLots returns every lot of every part, newest first.
func (s *Service) ListAllLots(ctx context.Context) ([]LotRow, error) {
	return s.listLots(ctx, nil, nil)
}

// ListRecentLots returns the n newest lots of every part.
func (s *Service) ListRecentLots(ctx context.Context, n int) ([]LotRow, error) {
	return s.listLots(ctx, nil, &n)
}

// GetLot loads one lot; found is false (nil error) when it does not exist.
func (s *Service) GetLot(ctx context.Context, id int) (lot LotRow, found bool, err error) {
	lots, _, err := s.queryLots(ctx, &id, nil, nil)
	if err != nil || len(lots) == 0 {
		return LotRow{}, false, err
	}
	return lots[0], true, nil
}

// UpdateLot saves a lot's description, vendor lot and notes (blank vendor lot / notes → NULL).
func (s *Service) UpdateLot(ctx context.Context, lotID, partID int, description, vendorLot, notes string) error {
	return s.q.UpdateLot(ctx, dbq.UpdateLotParams{
		LotDescription: description, VendorLotNumber: nullText(vendorLot), Notes: nullText(notes),
		ID: lotID, PartID: partID,
	})
}

// AppendLotNote appends one "[username date] text" entry to a lot's notes. The concatenation
// happens in SQL from just the new text, so a caller holding a stale copy of the field can't
// overwrite entries added meanwhile.
func (s *Service) AppendLotNote(ctx context.Context, lotID int, text, username string, now time.Time) error {
	entry := fmt.Sprintf("[%s %s] %s", username, now.Format("2006-01-02"), strings.TrimSpace(text))
	return s.q.AppendLotNote(ctx, dbq.AppendLotNoteParams{Entry: entry, SeparatedEntry: "\n\n" + entry, ID: lotID})
}

// ── Genealogy trace ────────────────────────────────────────────────────────────

// TraceNode is one lot or unit in a genealogy trace, flattened with Depth. NodeType
// ("lot"|"unit") says which; Number is the lot_number or the unit's serial_number. Qty is
// qty_consumed on the edge connecting this node to its predecessor.
type TraceNode struct {
	NodeType        string
	ID              int
	Number          string
	VendorLot       string // lot nodes only
	Notes           string // lot nodes only
	PartID          int
	PartNumber      string
	PartDescription string
	IsVendorLot     bool // lot nodes only: po_line_id set, a purchased raw lot (a genealogy leaf)
	Qty             decimal.Decimal
	Depth           int
}

// IsUnit reports whether this node is a serialized unit (vs a lot).
func (n TraceNode) IsUnit() bool { return n.NodeType == "unit" }

// TraceRoot is one starting node for a genealogy walk.
type TraceRoot struct {
	ID       int    `json:"id"`
	NodeType string `json:"node_type"` // "lot" | "unit"
}

// traceEdges returns, in one query, the neighbors (ancestors: parents; otherwise children) of the
// roots and, with recurse, of every node reachable from them, keyed by the node they adjoin. Each
// list holds lots then units, ordered by id.
func (s *Service) traceEdges(ctx context.Context, roots []TraceRoot, ancestors, recurse bool) (map[TraceRoot][]TraceNode, error) {
	arg, err := db.JSONRows(roots)
	if err != nil {
		return nil, err
	}
	var rows []dbq.ListTraceAncestorsRow
	if ancestors {
		rows, err = s.q.ListTraceAncestors(ctx, dbq.ListTraceAncestorsParams{Roots: arg, Recurse: recurse})
	} else {
		var desc []dbq.ListTraceDescendantsRow
		desc, err = s.q.ListTraceDescendants(ctx, dbq.ListTraceDescendantsParams{Roots: arg, Recurse: recurse})
		for _, r := range desc {
			rows = append(rows, dbq.ListTraceAncestorsRow(r))
		}
	}
	if err != nil {
		return nil, err
	}
	out := map[TraceRoot][]TraceNode{}
	for _, r := range rows {
		near := TraceRoot{ID: r.NearID, NodeType: r.NearType}
		out[near] = append(out[near], TraceNode{
			NodeType: r.NodeType, ID: r.ID, Number: r.Number, VendorLot: r.VendorLot, Notes: r.Notes,
			PartID: r.PartID, PartNumber: r.PartNumber, PartDescription: r.PartDescription,
			IsVendorLot: r.IsVendorLot, Qty: r.Qty,
		})
	}
	return out, nil
}

// neighbors returns the immediate parents (ancestors) or children of one node, lots then
// units, each ordered by id.
func (s *Service) neighbors(ctx context.Context, id int, nodeType string, ancestors bool) ([]TraceNode, error) {
	root := TraceRoot{ID: id, NodeType: nodeType}
	edges, err := s.traceEdges(ctx, []TraceRoot{root}, ancestors, false)
	return edges[root], err
}

// LotsWithSources returns the subset of lotIDs that have at least one source (parent) edge.
func (s *Service) LotsWithSources(ctx context.Context, lotIDs []int) (map[int]bool, error) {
	out := map[int]bool{}
	if len(lotIDs) == 0 {
		return out, nil
	}
	parts := make([]string, len(lotIDs))
	for i, id := range lotIDs {
		parts[i] = strconv.Itoa(id)
	}
	ids, err := s.q.ListLotIDsWithSources(ctx, strings.Join(parts, ","))
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// SourceNode is one immediate source (parent) of a lot; HasSources says whether a lot source
// has sources of its own, so the UI can offer a further expand.
type SourceNode struct {
	TraceNode
	HasSources bool
}

// Sources returns the immediate source lots/units of one lot (one genealogy level).
func (s *Service) Sources(ctx context.Context, lotID int) ([]SourceNode, error) {
	nodes, err := s.neighbors(ctx, lotID, "lot", true)
	if err != nil {
		return nil, err
	}
	var lotIDs []int
	for _, n := range nodes {
		if !n.IsUnit() {
			lotIDs = append(lotIDs, n.ID)
		}
	}
	has, err := s.LotsWithSources(ctx, lotIDs)
	if err != nil {
		return nil, err
	}
	out := make([]SourceNode, len(nodes))
	for i, n := range nodes {
		out[i] = SourceNode{n, !n.IsUnit() && has[n.ID]}
	}
	return out, nil
}

// Consumers returns the immediate child lots/units one lot was consumed into (one level down).
func (s *Service) Consumers(ctx context.Context, lotID int) ([]TraceNode, error) {
	return s.neighbors(ctx, lotID, "lot", false)
}

// UnitConsumers returns the immediate child lots/units one unit was consumed into (one level down).
func (s *Service) UnitConsumers(ctx context.Context, unitID int) ([]TraceNode, error) {
	return s.neighbors(ctx, unitID, "unit", false)
}

// Trace walks the genealogy from one or more roots and returns the reachable nodes flattened
// depth-first (ancestors: parents down to raw vendor lots / root units; otherwise children).
// One visited set, keyed by (NodeType, ID) since lot and unit ids are independent spaces, is
// shared across roots so a node reachable from several is expanded once. It runs one query
// however many nodes are linked (#657).
func (s *Service) Trace(ctx context.Context, roots []TraceRoot, ancestors bool) ([]TraceNode, error) {
	edges, err := s.traceEdges(ctx, roots, ancestors, true)
	if err != nil {
		return nil, err
	}
	var out []TraceNode
	visited := map[TraceRoot]bool{}
	for _, rt := range roots {
		visited[rt] = true
	}
	var walk func(from TraceRoot, depth int)
	walk = func(from TraceRoot, depth int) {
		for _, n := range edges[from] {
			n.Depth = depth
			out = append(out, n)
			k := TraceRoot{ID: n.ID, NodeType: n.NodeType}
			if !visited[k] {
				visited[k] = true
				walk(k, depth+1)
			}
		}
	}
	for _, rt := range roots {
		walk(rt, 0)
	}
	return out, nil
}

// ── Units ──────────────────────────────────────────────────────────────────────

// UnitRow is one serialized unit joined to its part and (nullable) lot; LotNumber is "" when
// LotID is nil. Source is "test" or "manual". TotalCount is the matching-unit count before the
// limit applies, the same on every row (see queryUnits). A defined type over the row so it can
// carry methods; converting to and from the row is free.
type UnitRow dbq.ListUnitsRow

// IsManual reports whether this unit was manually back-filled.
func (u UnitRow) IsManual() bool { return u.Source == "manual" }

// LotIDVal / BuildIDVal return the dereferenced id (0 when nil) for template links; templates
// gate on {{if .LotID}} first, so 0 is never rendered as a live link.
func (u UnitRow) LotIDVal() int {
	if u.LotID != nil {
		return *u.LotID
	}
	return 0
}
func (u UnitRow) BuildIDVal() int {
	if u.BuildID != nil {
		return *u.BuildID
	}
	return 0
}

// queryUnits runs ListUnits; a nil filter is off. total is the matching count before n applies (0 when no rows).
func (s *Service) queryUnits(ctx context.Context, id, partID, lotID, n *int) (units []UnitRow, total int, err error) {
	rows, err := s.q.ListUnits(ctx, dbq.ListUnitsParams{ID: id, PartID: partID, LotID: lotID, N: n})
	if err != nil || len(rows) == 0 {
		return nil, 0, err
	}
	return db.MapRows(rows, func(r dbq.ListUnitsRow) UnitRow { return UnitRow(r) }), rows[0].TotalCount, nil
}

// ListPartUnits returns every unit of a part, newest first.
func (s *Service) ListPartUnits(ctx context.Context, partID int) ([]UnitRow, error) {
	units, _, err := s.queryUnits(ctx, nil, &partID, nil, nil)
	return units, err
}

// ListLotUnits returns the units that live in a lot, newest first.
func (s *Service) ListLotUnits(ctx context.Context, lotID int) ([]UnitRow, error) {
	units, _, err := s.queryUnits(ctx, nil, nil, &lotID, nil)
	return units, err
}

// ListRecentPartUnits returns a part's n newest units and its total unit count.
func (s *Service) ListRecentPartUnits(ctx context.Context, partID, n int) ([]UnitRow, int, error) {
	return s.queryUnits(ctx, nil, &partID, nil, &n)
}

// ListAllUnits returns every unit of every part, newest first.
func (s *Service) ListAllUnits(ctx context.Context) ([]UnitRow, error) {
	units, _, err := s.queryUnits(ctx, nil, nil, nil, nil)
	return units, err
}

// GetUnit loads one unit; found is false (nil error) when it does not exist.
func (s *Service) GetUnit(ctx context.Context, id int) (unit UnitRow, found bool, err error) {
	units, _, err := s.queryUnits(ctx, &id, nil, nil, nil)
	if err != nil || len(units) == 0 {
		return UnitRow{}, false, err
	}
	return units[0], true, nil
}

// CountPartBuilds returns the total number of builds of a part.
func (s *Service) CountPartBuilds(ctx context.Context, partID int) (int, error) {
	n, err := s.q.CountPartBuilds(ctx, partID)
	return int(n), err
}

// UnitSerialLocked reports whether a unit's serial is frozen: true once any locked test
// record points at it.
func (s *Service) UnitSerialLocked(ctx context.Context, unitID int) (bool, error) {
	n, err := s.q.CountLockedUnitRecords(ctx, &unitID)
	return n > 0, err
}

// CreateManualUnit mints a source='manual' unit and returns its id. A duplicate serial fails
// with the unmodified database error (constraint uq_unit_serial).
func (s *Service) CreateManualUnit(ctx context.Context, partID int, serial string, lotID, buildID *int) (int, error) {
	return s.q.CreateManualUnit(ctx, dbq.CreateManualUnitParams{PartID: partID, SerialNumber: serial, LotID: lotID, BuildID: buildID})
}

// SetUnitActive saves only the scrap flag.
func (s *Service) SetUnitActive(ctx context.Context, unitID, partID int, active bool) error {
	return s.q.SetUnitActive(ctx, dbq.SetUnitActiveParams{IsActive: active, ID: unitID, PartID: partID})
}

// UpdateUnit saves the scrap flag and the serial.
func (s *Service) UpdateUnit(ctx context.Context, unitID, partID int, serial string, active bool) error {
	return s.q.UpdateUnit(ctx, dbq.UpdateUnitParams{IsActive: active, SerialNumber: serial, ID: unitID, PartID: partID})
}

// ResolveTestUnit returns the unit a test record of a serial-tracked part refers to for (partID, serial)
// (#745, Q5). With a build or lot picked, it finds or creates the unit, filling only a NULL lot/build (#422).
// With neither, a part with no BOM (#452: it can never offer provenance) finds or mints a provenance-less
// source='test' unit. A part that has a BOM only looks the unit up (nil when there is none), so a forgotten
// build/lot pick stays visible instead of silently minting an untraceable unit.
func (s *Service) ResolveTestUnit(ctx context.Context, partID int, serial string, buildID, lotID *int) (*int, error) {
	if buildID != nil || lotID != nil {
		id, err := s.upsertTestUnit(ctx, partID, serial, buildID, lotID)
		if err != nil {
			return nil, err
		}
		return &id, nil
	}
	lines, err := s.ListBuildLines(ctx, partID)
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		id, err := s.findOrCreateTestUnit(ctx, partID, serial)
		if err != nil {
			return nil, err
		}
		return &id, nil
	}
	return s.findUnitIDBySerial(ctx, partID, serial)
}

// upsertTestUnit finds or creates the unit for (partID, serial) in one statement, so
// concurrent saves of a new serial converge on one unit. On an existing unit only a NULL
// lot/build is filled, so a retest never overwrites provenance; the unit becomes source 'test'.
func (s *Service) upsertTestUnit(ctx context.Context, partID int, serial string, buildID, lotID *int) (int, error) {
	return s.q.UpsertTestUnit(ctx, dbq.UpsertTestUnitParams{PartID: partID, SerialNumber: serial, BuildID: buildID, LotID: lotID})
}

// findOrCreateTestUnit finds the unit for (partID, serial), or mints it as source='test' with
// lot_id/build_id both NULL when none exists (#452); never modifies an existing unit. The lookup
// is a separate statement from the insert on purpose: when a concurrent save commits the same
// serial first, the insert does nothing and only a new statement's snapshot sees that row.
func (s *Service) findOrCreateTestUnit(ctx context.Context, partID int, serial string) (int, error) {
	id, err := s.q.InsertTestUnitIfAbsent(ctx, dbq.InsertTestUnitIfAbsentParams{PartID: partID, SerialNumber: serial})
	if errors.Is(err, sql.ErrNoRows) {
		return s.q.FindUnitIDBySerial(ctx, dbq.FindUnitIDBySerialParams{PartID: partID, SerialNumber: serial})
	}
	return id, err
}

// findUnitIDBySerial returns the id of the existing unit for (partID, serial), or nil when there is none.
func (s *Service) findUnitIDBySerial(ctx context.Context, partID int, serial string) (*int, error) {
	id, err := s.q.FindUnitIDBySerial(ctx, dbq.FindUnitIDBySerialParams{PartID: partID, SerialNumber: serial})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// UnitProvenance returns a unit's lot and build; both nil when the unit doesn't exist.
func (s *Service) UnitProvenance(ctx context.Context, unitID int) (lotID, buildID *int, err error) {
	r, err := s.q.GetUnitProvenance(ctx, unitID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	return r.LotID, r.BuildID, err
}

// ── Builds ─────────────────────────────────────────────────────────────────────

// BuildOption is one build, labelled for a picker or badge.
type BuildOption struct {
	ID    int
	Label string
}

// buildOptionLabel formats a build, e.g. "Build #12 — qty 1 — 2026-05-25".
func buildOptionLabel(id int, qty decimal.Decimal, date time.Time) string {
	return fmt.Sprintf("Build #%d — qty %s — %s", id, qty, date.Format("2006-01-02"))
}

// ListBuildOptions returns a part's builds, newest first. Empty (not an error) when none.
func (s *Service) ListBuildOptions(ctx context.Context, partID int) ([]BuildOption, error) {
	rows, err := s.q.ListPartBuilds(ctx, partID)
	if err != nil {
		return nil, err
	}
	var out []BuildOption
	for _, r := range rows {
		out = append(out, BuildOption{r.ID, buildOptionLabel(r.ID, r.Qty, r.BuildDate)})
	}
	return out, nil
}

// GetBuildOption loads one build; nil (no error) when it does not exist.
func (s *Service) GetBuildOption(ctx context.Context, id int) (*BuildOption, error) {
	r, err := s.q.GetBuild(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &BuildOption{r.ID, buildOptionLabel(r.ID, r.Qty, r.BuildDate)}, nil
}

// BuildHistoryRow is one past build. TestedCount is the serialized units minted for it so
// far, excluding manual back-fills.
type BuildHistoryRow = dbq.ListBuildHistoryRow

// ListBuildHistory returns a part's builds, newest first.
func (s *Service) ListBuildHistory(ctx context.Context, partID int) ([]BuildHistoryRow, error) {
	return s.q.ListBuildHistory(ctx, partID)
}

// BuildListRow is one build joined to its output part and (nullable) output lot, for the
// cross-part builds list; LotNumber is "" when OutputLotID is nil. A defined type over the row so
// it can carry a method.
type BuildListRow dbq.ListBuildsRow

// OutputLotIDVal returns the dereferenced lot id (0 when nil) for template links, which gate
// on {{if .OutputLotID}} first.
func (b BuildListRow) OutputLotIDVal() int {
	if b.OutputLotID != nil {
		return *b.OutputLotID
	}
	return 0
}

func (s *Service) listBuilds(ctx context.Context, n *int) ([]BuildListRow, error) {
	rows, err := s.q.ListBuilds(ctx, n)
	return db.MapRows(rows, func(r dbq.ListBuildsRow) BuildListRow { return BuildListRow(r) }), err
}

// ListAllBuilds returns every build of every part, newest first.
func (s *Service) ListAllBuilds(ctx context.Context) ([]BuildListRow, error) {
	return s.listBuilds(ctx, nil)
}

// ListRecentBuilds returns the n newest builds of every part.
func (s *Service) ListRecentBuilds(ctx context.Context, n int) ([]BuildListRow, error) {
	return s.listBuilds(ctx, &n)
}

// BuildDetail is one build with its part and (nullable) output lot, for the build popout.
type BuildDetail = dbq.GetBuildDetailRow

// GetBuildDetail loads one build; found is false (nil error) when it does not exist.
func (s *Service) GetBuildDetail(ctx context.Context, id int) (b BuildDetail, found bool, err error) {
	b, err = s.q.GetBuildDetail(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return BuildDetail{}, false, nil
	}
	if err != nil {
		return BuildDetail{}, false, err
	}
	return b, true, nil
}

// BuildConsumed is one lot or unit a build consumed, with the quantity summed over its edges.
// A defined type over the row so it can carry a method.
type BuildConsumed dbq.ListBuildConsumedRow

// IsUnit reports whether this consumed node is a serialized unit (vs a lot).
func (c BuildConsumed) IsUnit() bool { return c.NodeType == "unit" }

// ListBuildConsumed returns up to n lots/units consumed by a build, lots then units.
func (s *Service) ListBuildConsumed(ctx context.Context, buildID, n int) ([]BuildConsumed, error) {
	rows, err := s.q.ListBuildConsumed(ctx, dbq.ListBuildConsumedParams{BuildID: buildID, N: n})
	return db.MapRows(rows, func(r dbq.ListBuildConsumedRow) BuildConsumed { return BuildConsumed(r) }), err
}

// BuildUnit is one serialized unit a build produced.
type BuildUnit = dbq.ListBuildUnitsRow

// ListBuildUnits returns up to n units produced by a build.
func (s *Service) ListBuildUnits(ctx context.Context, buildID, n int) ([]BuildUnit, error) {
	return s.q.ListBuildUnits(ctx, dbq.ListBuildUnitsParams{BuildID: buildID, N: n})
}

// BuildComponent is one BOM line of an output part with the component's on-hand.
type BuildComponent = dbq.ListBuildComponentsRow

// ListBuildComponents returns the output part's BOM lines in line order.
func (s *Service) ListBuildComponents(ctx context.Context, outputPartID int) ([]BuildComponent, error) {
	return s.q.ListBuildComponents(ctx, outputPartID)
}

// BuildLine is one BOM component line loaded for a build.
type BuildLine = dbq.ListBuildLinesRow

// ListBuildLines returns the output part's BOM component lines. Empty when it has no BOM.
func (s *Service) ListBuildLines(ctx context.Context, partID int) ([]BuildLine, error) {
	return s.q.ListBuildLines(ctx, partID)
}

// CreateBuild records a build event (output lot unset) and returns its id.
func (s *Service) CreateBuild(ctx context.Context, partID int, qty decimal.Decimal, date time.Time, username, note string) (int, error) {
	return s.q.CreateBuild(ctx, dbq.CreateBuildParams{PartID: partID, Qty: qty, BuildDate: date, Username: username, Note: nullText(note)})
}

// SetBuildOutputLot links a build to the lot it produced.
func (s *Service) SetBuildOutputLot(ctx context.Context, buildID, lotID int) error {
	return s.q.SetBuildOutputLot(ctx, dbq.SetBuildOutputLotParams{OutputLotID: &lotID, ID: buildID})
}

// BuildIssue is one stocked component a build consumes. LotID is the picked lot, nil when the
// component isn't lot-tracked.
type BuildIssue struct {
	PartID     int
	PartNumber string
	QtyPer     decimal.Decimal
	LotID      *int
}

// BuildInput is one build of PartID. The ledger rows keep the order of Issues.
type BuildInput struct {
	PartID     int
	LotTracked bool // the output part is lot-tracked: create its lot and the genealogy edges
	Qty        decimal.Decimal
	Date       time.Time
	Username   string
	Note       string
	Issues     []BuildIssue
}

// PerformBuild writes one build (#747): the build event, the output lot when the output part is
// lot-tracked, an issue per component (quantity per assembly × Qty, with the picked lot and, into a
// lot-tracked output, a genealogy edge), and the receipt of the built quantity. It returns the
// build id and the output lot id (0 when not lot-tracked). Build the service over a tx: the caller
// owns the commit, and locks any test record first.
func (s *Service) PerformBuild(ctx context.Context, in BuildInput) (buildID, outputLotID int, err error) {
	// Record the build event first so its id can label the ledger rows and output lot.
	if buildID, err = s.CreateBuild(ctx, in.PartID, in.Qty, in.Date, in.Username, in.Note); err != nil {
		return 0, 0, fmt.Errorf("recording build: %w", err)
	}
	label := fmt.Sprintf("Build #%d", buildID)

	// Lot-tracked output (#676): create the produced lot and link the build to it.
	var outputLot *int
	if in.LotTracked {
		if outputLotID, err = s.CreateLot(ctx, in.PartID, LotCreate{Description: label}, nil); err != nil {
			return 0, 0, fmt.Errorf("creating output lot: %w", err)
		}
		if err = s.SetBuildOutputLot(ctx, buildID, outputLotID); err != nil {
			return 0, 0, fmt.Errorf("linking output lot: %w", err)
		}
		outputLot = &outputLotID
	}

	txn := Txn{Date: in.Date, Username: in.Username, Note: label, BuildID: &buildID}
	if in.Note != "" {
		txn.Note += " — " + in.Note
	}

	// Shortages go negative (matching manual adjustments).
	var issued []BuildIssue
	var txns []Txn
	var edges []genealogyEdge
	for _, c := range in.Issues {
		consumed := c.QtyPer.Mul(in.Qty)
		if consumed.IsZero() {
			continue // degenerate BOM line (qty 0) — nothing to issue.
		}
		issued = append(issued, c)
		issue := txn
		issue.PartID, issue.Type, issue.Qty, issue.LotID = c.PartID, "issue", consumed.Neg(), c.LotID
		txns = append(txns, issue)
		if in.LotTracked && c.LotID != nil {
			edges = append(edges, genealogyEdge{Ord: len(edges), ParentLotID: *c.LotID, Qty: consumed})
		}
	}
	if err := s.checkIssueLots(ctx, issued); err != nil {
		return 0, 0, err
	}
	receipt := txn
	receipt.PartID, receipt.Type, receipt.Qty, receipt.LotID = in.PartID, "receipt", in.Qty, outputLot
	if err := s.RecordTxns(ctx, append(txns, receipt)); err != nil {
		return 0, 0, fmt.Errorf("recording stock: %w", err)
	}
	if err := s.recordGenealogy(ctx, outputLotID, edges); err != nil {
		return 0, 0, fmt.Errorf("recording lot genealogy: %w", err)
	}
	return buildID, outputLotID, nil
}

// checkIssueLots returns a user error when a picked lot isn't an active lot of its component.
func (s *Service) checkIssueLots(ctx context.Context, issues []BuildIssue) error {
	var ids []int
	for _, c := range issues {
		if c.LotID != nil {
			ids = append(ids, *c.LotID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	arg, err := db.JSONRows(ids)
	if err != nil {
		return fmt.Errorf("validating component lot: %w", err)
	}
	lots, err := s.q.ListActiveLotParts(ctx, arg)
	if err != nil {
		return fmt.Errorf("validating component lot: %w", err)
	}
	partOf := make(map[int]int, len(lots))
	for _, l := range lots {
		partOf[l.ID] = l.PartID
	}
	for _, c := range issues {
		if c.LotID != nil && partOf[*c.LotID] != c.PartID {
			return usererr.Errorf("selected lot is not an active lot of component %s", c.PartNumber)
		}
	}
	return nil
}

// LockRecord takes a row lock on a test record for the rest of the transaction. A missing
// record is not an error.
func (s *Service) LockRecord(ctx context.Context, recordID int) error {
	if _, err := s.q.LockRecord(ctx, recordID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

// LinkRecordToBuild points a test record of partID at a build (and its output lot, if any),
// only while the record is unlocked. linked is false when nothing matched: missing, a
// different part, or locked.
func (s *Service) LinkRecordToBuild(ctx context.Context, recordID, partID int, lotID *int, buildID int) (linked bool, err error) {
	n, err := s.q.LinkRecordToBuild(ctx, dbq.LinkRecordToBuildParams{LotID: lotID, BuildID: &buildID, ID: recordID, PartID: &partID})
	return n > 0, err
}

// FindResult is one lot, unit, build, part, PO, company, contact, manufacturer part number,
// supplier part number or unlinked PO line vendor part number matched by FindRecords (#416, #2).
// OutputLotID is 0 except for a build that produced a lot. For a part, mfg_part or supplier_part,
// ID/PartID are both the owning part's id (a mfg_part/supplier_part match lands on that part's
// Sourcing tab, not a page of its own). PartID is 0 for a PO, company, contact or po_line (none
// is scoped to one part); PartDescription instead carries the PO's supplier name, the contact's
// company name or the PO line's description. A "company" match isn't restricted to is_supplier
// rows, since /supplier/{id} shows any company. A po or po_line match lands on the PO (PoNumber).
// Kind is "lot" | "unit" | "build" | "part" | "po" | "company" | "contact" | "mfg_part" |
// "supplier_part" | "po_line". Name is the lot/serial/part number, po.number, company.name,
// contact.display_name, mfg_part_number, supplier_pn or vendor_part_number; "" for a build.
type FindResult = dbq.FindTraceRecordsRow

// FindRecords returns every lot, unit, build, part, PO, company, contact, manufacturer part
// number, supplier part number and unlinked PO line vendor part number whose id, lot number,
// serial, part number, PO number, company name, contact name, MPN, supplier PN or vendor PN
// equals q, text case-insensitively (lots first, then units, builds, parts, POs, companies,
// contacts, MPNs, supplier PNs, then PO lines). q must be non-empty; the caller trims it.
func (s *Service) FindRecords(ctx context.Context, q string) ([]FindResult, error) {
	var id *int
	if n, err := strconv.Atoi(q); err == nil && q[0] != '+' && n > 0 && n <= math.MaxInt32 {
		id = &n
	}
	return s.q.FindTraceRecords(ctx, dbq.FindTraceRecordsParams{ID: id, Q: q})
}
