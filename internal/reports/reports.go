// Package reports is the reporting domain (#190, #246, #225): typed access to the Reports
// dashboard/report queries and the Settings -> Utilities data-integrity checks, via the
// sqlc-generated queries in reports.sql. Everything here is read-only and spans several domains
// (POs, parts, forms/records), which is why it isn't split across their packages.
package reports

import (
	"context"
	"sort"
	"time"

	"arx/internal/db"
	"arx/internal/dbq"
)

// Service wraps the generated queries over one DBTX.
type Service struct{ q *dbq.Queries }

func New(db dbq.DBTX) *Service { return &Service{q: dbq.New(db)} }

// DateRange is a report's date filter. A zero From/To leaves that side open; To is an inclusive
// day (applied as an exclusive bound on the following day), like recordFilters.
type DateRange struct{ From, To time.Time }

func (r DateRange) bounds() (from, to *time.Time) {
	if !r.From.IsZero() {
		from = &r.From
	}
	if !r.To.IsZero() {
		next := r.To.AddDate(0, 0, 1)
		to = &next
	}
	return from, to
}

// ── Dashboard ──────────────────────────────────────────────────────────────────

// OpenPOCount counts POs in the 'open' lifecycle status.
func (s *Service) OpenPOCount(ctx context.Context) (int, error) { return s.q.CountOpenPOs(ctx) }

// POsReceivedThisMonth counts distinct POs with a line received since the first of today's month.
func (s *Service) POsReceivedThisMonth(ctx context.Context, today time.Time) (int, error) {
	return s.q.CountPOsReceivedThisMonth(ctx, today)
}

// FailureMode is one failing test step on one form. Parameter and the spec fields are the step's raw
// live definition, the eval fields its latest saved evaluated values; the caller resolves the label.
type FailureMode = dbq.ListTopFailureModesRow

func (s *Service) TopFailureModes(ctx context.Context, limit int) ([]FailureMode, error) {
	return s.q.ListTopFailureModes(ctx, limit)
}

// FormYield is one form's all-time first-pass yield.
type FormYield struct {
	FormID     int
	PartNumber string
	Total      int
	Passed     int
}

// FPYPct returns the first-pass yield percentage, or 0 if there are no records.
func (y FormYield) FPYPct() float64 {
	if y.Total == 0 {
		return 0
	}
	return float64(y.Passed) / float64(y.Total) * 100
}

// LowestYieldForms lists the forms with the lowest first-pass yield, worst first. A record's
// outcome depends on all of its result rows (any failure fails it), so the per-record flags
// are tallied per form here.
func (s *Service) LowestYieldForms(ctx context.Context, limit int) ([]FormYield, error) {
	rows, err := s.q.ListRecordFailFlags(ctx)
	if err != nil {
		return nil, err
	}
	byForm := make(map[int]*FormYield)
	var order []int
	for _, r := range rows {
		y, ok := byForm[r.FormID]
		if !ok {
			y = &FormYield{FormID: r.FormID, PartNumber: r.PartNumber}
			byForm[r.FormID] = y
			order = append(order, r.FormID)
		}
		y.Total++
		if r.AnyFail == 0 {
			y.Passed++
		}
	}
	out := make([]FormYield, 0, len(order))
	for _, id := range order {
		out = append(out, *byForm[id])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FPYPct() < out[j].FPYPct() })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// StaleWIP is an unlocked record older than the stale threshold.
type StaleWIP = dbq.ListStaleWIPRecordsRow

// StaleWIPRecords lists unlocked records created at least staleDays ago, oldest first.
func (s *Service) StaleWIPRecords(ctx context.Context, limit, staleDays int) ([]StaleWIP, error) {
	return s.q.ListStaleWIPRecords(ctx, dbq.ListStaleWIPRecordsParams{StaleDays: staleDays, RowLimit: limit})
}

// PendingApproval is a PO awaiting approval; SubmittedAt is only meaningful when HasSubmitted
// (the PO has a 'submitted' approval event).
type PendingApproval = dbq.ListPendingApprovalPOsRow

func (s *Service) PendingApprovalPOs(ctx context.Context, limit int) ([]PendingApproval, error) {
	return s.q.ListPendingApprovalPOs(ctx, limit)
}

// BelowReorder is a part whose on-hand stock is under its reorder minimum.
type BelowReorder = dbq.ListBelowReorderPartsRow

func (s *Service) BelowReorderParts(ctx context.Context, limit int) ([]BelowReorder, error) {
	return s.q.ListBelowReorderParts(ctx, limit)
}

// RecentPart is a recently modified part (ModifiedDate is a DATE).
type RecentPart = dbq.ListRecentModifiedPartsRow

func (s *Service) RecentModifiedParts(ctx context.Context, limit int) ([]RecentPart, error) {
	return s.q.ListRecentModifiedParts(ctx, limit)
}

// POEvent is one PO history row with its PO number.
type POEvent = dbq.ListRecentPOEventsRow

func (s *Service) RecentPOEvents(ctx context.Context, limit int) ([]POEvent, error) {
	return s.q.ListRecentPOEvents(ctx, limit)
}

// ── Spend / on-time / cycle time ───────────────────────────────────────────────

// SupplierSpend is PO line spend (qty * unit_cost) for one supplier name.
type SupplierSpend = dbq.SpendBySupplierRow

// SpendBySupplier totals spend by supplier over the range (on PO date_ordered), biggest first.
func (s *Service) SpendBySupplier(ctx context.Context, r DateRange) ([]SupplierSpend, error) {
	from, to := r.bounds()
	return s.q.SpendBySupplier(ctx, dbq.SpendBySupplierParams{DateFrom: from, DateTo: to})
}

// PartSpend is PO line spend for one part (or one freeform part-number snapshot).
type PartSpend = dbq.SpendByPartRow

func (s *Service) SpendByPart(ctx context.Context, r DateRange) ([]PartSpend, error) {
	from, to := r.bounds()
	return s.q.SpendByPart(ctx, dbq.SpendByPartParams{DateFrom: from, DateTo: to})
}

// OnTimeSupplier is one supplier's on-time delivery aggregate. Only lines with both a quoted
// lead time and a receipt date count; OnTimePct is OnTimeLines/TotalLines*100 and AvgDaysLate is
// signed (positive = late).
type OnTimeSupplier = dbq.OnTimeDeliveryBySupplierRow

// OnTimeDelivery ranks suppliers worst on-time % first (ties by name): a watchlist report.
func (s *Service) OnTimeDelivery(ctx context.Context, r DateRange) ([]OnTimeSupplier, error) {
	from, to := r.bounds()
	out, err := s.q.OnTimeDeliveryBySupplier(ctx, dbq.OnTimeDeliveryBySupplierParams{DateFrom: from, DateTo: to})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].OnTimePct != out[j].OnTimePct {
			return out[i].OnTimePct < out[j].OnTimePct
		}
		return out[i].SupplierName < out[j].SupplierName
	})
	return out, nil
}

// CycleStage is one lifecycle stage's average dwell time (only transitions with a recorded exit).
type CycleStage = dbq.POCycleTimeByStageRow

// POCycleTime averages the time POs spend in each stage, filtered on stage-entry time.
func (s *Service) POCycleTime(ctx context.Context, r DateRange) ([]CycleStage, error) {
	from, to := r.bounds()
	return s.q.POCycleTimeByStage(ctx, dbq.POCycleTimeByStageParams{EnteredFrom: from, EnteredTo: to})
}

// ── Data-quality gaps ──────────────────────────────────────────────────────────

// DataQualityPart is one part flagged by a data-quality gap check. The three checks return
// identical rows but sqlc gives each query its own row type, so one is the alias target and the
// others convert to it.
type DataQualityPart = dbq.ListPartsMissingDefaultSupplierRow

// PartsNoAttachments lists active BUY/ASM/DWG parts with no attachments.
func (s *Service) PartsNoAttachments(ctx context.Context) ([]DataQualityPart, error) {
	rows, err := s.q.ListPartsNoAttachments(ctx)
	return db.MapRows(rows, func(r dbq.ListPartsNoAttachmentsRow) DataQualityPart { return DataQualityPart(r) }), err
}

// PartsMissingDefaultSupplier lists active BUY parts with no default supplier.
func (s *Service) PartsMissingDefaultSupplier(ctx context.Context) ([]DataQualityPart, error) {
	return s.q.ListPartsMissingDefaultSupplier(ctx)
}

// PartsStaleRollup lists active parts whose cost rollup was never computed.
func (s *Service) PartsStaleRollup(ctx context.Context) ([]DataQualityPart, error) {
	rows, err := s.q.ListPartsStaleRollup(ctx)
	return db.MapRows(rows, func(r dbq.ListPartsStaleRollupRow) DataQualityPart { return DataQualityPart(r) }), err
}

// FormOption is one active form on a per-form report picker.
type FormOption = dbq.ListActiveFormOptionsRow

func (s *Service) ActiveFormOptions(ctx context.Context) ([]FormOption, error) {
	return s.q.ListActiveFormOptions(ctx)
}

// ── Utilities ──────────────────────────────────────────────────────────────────

// AttachmentLink is an active attachment's link (file name / path) with its owner. The part and
// company queries return identical rows; the company one converts to the part one's type.
type AttachmentLink = dbq.ListPartAttachmentLinksRow

// PartAttachmentLinks lists active part attachments with their part.
func (s *Service) PartAttachmentLinks(ctx context.Context) ([]AttachmentLink, error) {
	return s.q.ListPartAttachmentLinks(ctx)
}

// CompanyAttachmentLinks lists active company attachments with their company.
func (s *Service) CompanyAttachmentLinks(ctx context.Context) ([]AttachmentLink, error) {
	rows, err := s.q.ListCompanyAttachmentLinks(ctx)
	return db.MapRows(rows, func(r dbq.ListCompanyAttachmentLinksRow) AttachmentLink { return AttachmentLink(r) }), err
}

// Labeled is an owner row (part or company) with its display label.
type Labeled = dbq.ListPartsWithDeletedPrimaryRow

// PartsWithDeletedPrimary lists parts whose primary attachment is soft-deleted.
func (s *Service) PartsWithDeletedPrimary(ctx context.Context) ([]Labeled, error) {
	return s.q.ListPartsWithDeletedPrimary(ctx)
}

// CompaniesWithDeletedPrimary lists companies whose primary attachment is soft-deleted.
func (s *Service) CompaniesWithDeletedPrimary(ctx context.Context) ([]Labeled, error) {
	rows, err := s.q.ListCompaniesWithDeletedPrimary(ctx)
	return db.MapRows(rows, func(r dbq.ListCompaniesWithDeletedPrimaryRow) Labeled { return Labeled(r) }), err
}

// POActiveState is a PO's stored status and is_active flag (NULL reads as "" / false).
type POActiveState struct {
	ID       int
	Number   string
	Status   string
	IsActive bool
}

// POActiveDrift lists POs whose is_active disagrees with what their status implies.
func (s *Service) POActiveDrift(ctx context.Context) ([]POActiveState, error) {
	rows, err := s.q.ListPOActiveDrift(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]POActiveState, len(rows))
	for i, r := range rows {
		out[i] = POActiveState(r)
	}
	return out, nil
}
