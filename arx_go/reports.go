package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"time"

	"arx/arx_go/models"
	"arx/internal/records"
	"arx/internal/reports"
)

// dashboardActivityItem is one row in the Reports dashboard's recent-activity
// feed — either a part modification or a PO history event (issue #282).
type dashboardActivityItem struct {
	Label     string
	URL       string
	Detail    string
	When      string
	Timestamp time.Time
}

// dashboardStaleWIPItem is one row in the Reports dashboard's Stale WIP
// Records summary — a test record left unlocked (in progress) longer than
// staleWIPThresholdDays (issue #658, RPT-7).
type dashboardStaleWIPItem struct {
	RecordID   int
	FormID     int
	PartNumber string
	AgeDays    int
}

// dashboardDueItem is one row in the Reports dashboard's Due / Overdue card — a unit
// whose latest locked record of a recurring form is overdue or due soon (#447).
// Days is how far the due date is from today (always >= 0; Status says which side).
type dashboardDueItem struct {
	UnitID, PartID                     int
	Serial, PartNumber, FormPartNumber string
	Due                                time.Time
	Status                             string
	Days                               int
}

// dashboardDueLimit caps the Due / Overdue card's rows.
const dashboardDueLimit = 10

// dashboardPendingApprovalItem is one row in the Reports dashboard's POs
// Pending Approval summary (issue #658, RPT-7).
type dashboardPendingApprovalItem struct {
	Number  string
	AgeDays int
}

// staleWIPThresholdDays is the age (in days since creation) past which an
// unlocked test record is flagged as stale on the Reports dashboard.
const staleWIPThresholdDays = 14

// ageDays returns the number of whole days between t and now.
func ageDays(t time.Time) int {
	return int(time.Since(t).Hours() / 24)
}

// ReportsDashboard is the Reports tab landing page (issue #282, RPT-1).
func (h *Handler) ReportsDashboard(w http.ResponseWriter, r *http.Request) {
	data := map[string]any{"ActiveTab": "reports", "ActiveDetailTab": "dashboard"}
	if h.database() == nil {
		h.render(w, r, "reports/dashboard.html", data)
		return
	}

	var openPOs, receivedThisMonth int
	err := parallel(r.Context(),
		func(ctx context.Context) (err error) { openPOs, err = h.reports().OpenPOCount(ctx); return },
		func(ctx context.Context) (err error) { receivedThisMonth, err = h.dashboardPOsReceivedThisMonth(ctx); return },
	)
	if err != nil {
		h.renderError(w, r, "Error loading dashboard: "+err.Error())
		return
	}

	data["OpenPOCount"] = openPOs
	data["POsReceivedThisMonth"] = receivedThisMonth
	h.render(w, r, "reports/dashboard.html", data)
}

// renderDashboardCard executes one named card fragment from
// templates/reports/dashboard.html (no layout), for the dashboard's lazy-loaded cards (#435).
func (h *Handler) renderDashboardCard(w http.ResponseWriter, name string, data any) {
	tmpl := h.tmpl(w, "layout:reports/dashboard.html")
	if tmpl == nil {
		return
	}
	if err := tmpl.ExecuteTemplate(w, name, data); err != nil {
		serverError(w, "template execute error", err)
	}
}

// renderDashboardCardError renders the shared card-failure fragment with a 500 status, so the
// client's fetch sees a non-OK response and shows its own failure state (#435).
func (h *Handler) renderDashboardCardError(w http.ResponseWriter, err error) {
	w.WriteHeader(http.StatusInternalServerError)
	h.renderDashboardCard(w, "dashboard_card_error", map[string]any{"Error": err.Error()})
}

// ReportsDashboardTopFailures renders the Top Failing Steps card fragment — GET
// /api/reports/dashboard/top-failures (issue #435).
func (h *Handler) ReportsDashboardTopFailures(w http.ResponseWriter, r *http.Request) {
	if h.database() == nil {
		h.renderDashboardCard(w, "dashboard_card_top_failures", map[string]any{})
		return
	}
	items, err := h.dashboardTopFailureModes(r.Context(), 5)
	if err != nil {
		h.renderDashboardCardError(w, err)
		return
	}
	h.renderDashboardCard(w, "dashboard_card_top_failures", map[string]any{"TopFailureModes": items})
}

// ReportsDashboardLowestYield renders the Lowest Yield Forms card fragment — GET
// /api/reports/dashboard/lowest-yield (issue #435).
func (h *Handler) ReportsDashboardLowestYield(w http.ResponseWriter, r *http.Request) {
	if h.database() == nil {
		h.renderDashboardCard(w, "dashboard_card_lowest_yield", map[string]any{})
		return
	}
	items, err := h.reports().LowestYieldForms(r.Context(), 5)
	if err != nil {
		h.renderDashboardCardError(w, err)
		return
	}
	h.renderDashboardCard(w, "dashboard_card_lowest_yield", map[string]any{"LowestYieldForms": items})
}

// ReportsDashboardStaleWIP renders the Stale WIP Records card fragment — GET
// /api/reports/dashboard/stale-wip (issue #435).
func (h *Handler) ReportsDashboardStaleWIP(w http.ResponseWriter, r *http.Request) {
	if h.database() == nil {
		h.renderDashboardCard(w, "dashboard_card_stale_wip", map[string]any{})
		return
	}
	items, err := h.dashboardStaleWIPRecords(r.Context(), 5)
	if err != nil {
		h.renderDashboardCardError(w, err)
		return
	}
	h.renderDashboardCard(w, "dashboard_card_stale_wip", map[string]any{"StaleWIPRecords": items})
}

// ReportsDashboardDueOverdue renders the Due / Overdue card fragment — GET
// /api/reports/dashboard/due-overdue (#447).
func (h *Handler) ReportsDashboardDueOverdue(w http.ResponseWriter, r *http.Request) {
	if h.database() == nil {
		h.renderDashboardCard(w, "dashboard_card_due_overdue", map[string]any{})
		return
	}
	rows, err := h.records().ListDueUnits(r.Context(), dashboardDueLimit)
	if err != nil {
		h.renderDashboardCardError(w, err)
		return
	}
	today := records.Today()
	var items []dashboardDueItem
	for _, d := range rows {
		days := int(d.NextDueDate.Sub(today).Hours() / 24)
		if days < 0 {
			days = -days
		}
		items = append(items, dashboardDueItem{
			UnitID: d.UnitID, PartID: d.PartID, Serial: d.SerialNumber, PartNumber: d.PartNumber,
			FormPartNumber: d.FormPartNumber, Due: d.NextDueDate,
			Status: records.DueStatus(d.NextDueDate, today), Days: days,
		})
	}
	h.renderDashboardCard(w, "dashboard_card_due_overdue", map[string]any{"DueItems": items})
}

// ReportsDashboardPendingApproval renders the POs Pending Approval card fragment — GET
// /api/reports/dashboard/pending-approval (issue #435).
func (h *Handler) ReportsDashboardPendingApproval(w http.ResponseWriter, r *http.Request) {
	if h.database() == nil {
		h.renderDashboardCard(w, "dashboard_card_pending_approval", map[string]any{})
		return
	}
	items, err := h.dashboardPendingApprovalPOs(r.Context(), 5)
	if err != nil {
		h.renderDashboardCardError(w, err)
		return
	}
	h.renderDashboardCard(w, "dashboard_card_pending_approval", map[string]any{"PendingApprovalPOs": items})
}

// ReportsDashboardBelowReorder renders the Below Reorder Point card fragment — GET
// /api/reports/dashboard/below-reorder (issue #435).
func (h *Handler) ReportsDashboardBelowReorder(w http.ResponseWriter, r *http.Request) {
	if h.database() == nil {
		h.renderDashboardCard(w, "dashboard_card_below_reorder", map[string]any{})
		return
	}
	items, err := h.reports().BelowReorderParts(r.Context(), 5)
	if err != nil {
		h.renderDashboardCardError(w, err)
		return
	}
	h.renderDashboardCard(w, "dashboard_card_below_reorder", map[string]any{"BelowReorderParts": items})
}

// ReportsDashboardRecentLots renders the Recent Lots card fragment — GET
// /api/reports/dashboard/recent-lots (issue #435).
func (h *Handler) ReportsDashboardRecentLots(w http.ResponseWriter, r *http.Request) {
	if h.database() == nil {
		h.renderDashboardCard(w, "dashboard_card_recent_lots", map[string]any{})
		return
	}
	items, err := h.dashboardRecentLots(r.Context(), 5)
	if err != nil {
		h.renderDashboardCardError(w, err)
		return
	}
	h.renderDashboardCard(w, "dashboard_card_recent_lots", map[string]any{"RecentLots": items})
}

// ReportsDashboardRecentBuilds renders the Recent Builds card fragment — GET
// /api/reports/dashboard/recent-builds (issue #435).
func (h *Handler) ReportsDashboardRecentBuilds(w http.ResponseWriter, r *http.Request) {
	if h.database() == nil {
		h.renderDashboardCard(w, "dashboard_card_recent_builds", map[string]any{})
		return
	}
	items, err := h.inventory().ListRecentBuilds(r.Context(), 5)
	if err != nil {
		h.renderDashboardCardError(w, err)
		return
	}
	h.renderDashboardCard(w, "dashboard_card_recent_builds", map[string]any{"RecentBuilds": items})
}

// ReportsDashboardRecentActivity renders the Recent Activity card fragment — GET
// /api/reports/dashboard/recent-activity (issue #435).
func (h *Handler) ReportsDashboardRecentActivity(w http.ResponseWriter, r *http.Request) {
	if h.database() == nil {
		h.renderDashboardCard(w, "dashboard_card_recent_activity", map[string]any{})
		return
	}
	items, err := h.dashboardRecentActivity(r.Context(), 10)
	if err != nil {
		h.renderDashboardCardError(w, err)
		return
	}
	h.renderDashboardCard(w, "dashboard_card_recent_activity", map[string]any{"RecentActivity": items})
}

// dashboardPOsReceivedThisMonth counts distinct POs with at least one line
// received since the first of the current calendar month.
func (h *Handler) dashboardPOsReceivedThisMonth(ctx context.Context) (int, error) {
	return h.reports().POsReceivedThisMonth(ctx, time.Now().In(h.userLocationCtx(ctx)))
}

// dashboardTopFailureModes lists the top failing test steps across all forms,
// all-time, ranked by failure count descending — a dashboard-level summary of
// the per-form Failure Modes report (arx_go/records_failure_modes.go, issue
// #245).
func (h *Handler) dashboardTopFailureModes(ctx context.Context, limit int) ([]reports.FailureMode, error) {
	items, err := h.reports().TopFailureModes(ctx, limit)
	if err != nil {
		return nil, err
	}
	for i, m := range items {
		items[i].Parameter = stepLabel(&models.TestStep{ID: m.FormRowID, Parameter: m.Parameter, SpecNom: m.SpecNom,
			SpecMin: m.SpecMin, SpecMax: m.SpecMax, SpecUnits: m.SpecUnits},
			stepEvals{Min: m.EvalMin, Nom: m.EvalNom, Max: m.EvalMax},
			&models.TestForm{ID: m.FormID, PartNumberID: m.PartNumberID, PartNumber: m.PartNumber})
	}
	return items, nil
}

// dashboardStaleWIPRecords lists unlocked test records older than
// staleWIPThresholdDays, oldest first, so forgotten/abandoned test runs
// surface on the Reports dashboard (issue #658, RPT-7).
func (h *Handler) dashboardStaleWIPRecords(ctx context.Context, limit int) ([]dashboardStaleWIPItem, error) {
	rows, err := h.reports().StaleWIPRecords(ctx, limit, staleWIPThresholdDays)
	if err != nil {
		return nil, err
	}
	var items []dashboardStaleWIPItem
	for _, r := range rows {
		items = append(items, dashboardStaleWIPItem{
			RecordID: r.RecordID, FormID: r.FormID, PartNumber: r.PartNumber, AgeDays: ageDays(r.CreatedAt),
		})
	}
	return items, nil
}

// dashboardPendingApprovalPOs lists POs awaiting approval, oldest first, as a
// bottleneck indicator on the Reports dashboard (issue #658, RPT-7). Age is
// measured from the most recent 'submitted' approval event on each PO.
func (h *Handler) dashboardPendingApprovalPOs(ctx context.Context, limit int) ([]dashboardPendingApprovalItem, error) {
	rows, err := h.reports().PendingApprovalPOs(ctx, limit)
	if err != nil {
		return nil, err
	}
	var items []dashboardPendingApprovalItem
	for _, r := range rows {
		item := dashboardPendingApprovalItem{Number: r.Number}
		if r.SubmittedAt != nil {
			item.AgeDays = ageDays(*r.SubmittedAt)
		}
		items = append(items, item)
	}
	return items, nil
}

// dashboardRecentLotItem is one row in the Reports dashboard's Recent Lots card (#414).
type dashboardRecentLotItem struct {
	ID         int
	PartID     int
	LotNumber  string
	PartNumber string
	Created    string
}

// dashboardRecentLots lists the newest lots across all parts, dates in the user's zone.
func (h *Handler) dashboardRecentLots(ctx context.Context, limit int) ([]dashboardRecentLotItem, error) {
	lots, err := h.inventory().ListRecentLots(ctx, limit)
	if err != nil {
		return nil, err
	}
	loc := h.userLocationCtx(ctx)
	items := make([]dashboardRecentLotItem, len(lots))
	for i, l := range lots {
		items[i] = dashboardRecentLotItem{ID: l.ID, PartID: l.PartID, LotNumber: l.LotNumber, PartNumber: l.PartNumber,
			Created: localTime(loc, l.CreatedAt).Format("2006-01-02")}
	}
	return items, nil
}

// dashboardRecentActivity merges the most recently modified parts with the
// most recent PO history events into one newest-first feed, capped at limit.
func (h *Handler) dashboardRecentActivity(ctx context.Context, limit int) ([]dashboardActivityItem, error) {
	var items []dashboardActivityItem

	partRows, err := h.reports().RecentModifiedParts(ctx, limit)
	if err != nil {
		return nil, err
	}
	loc := h.userLocationCtx(ctx)
	for _, p := range partRows {
		modified := p.Modified
		label := p.PartNumber
		if p.Description != "" {
			label += " — " + p.Description
		}
		items = append(items, dashboardActivityItem{
			Label: label, URL: fmt.Sprintf("/part/%d", p.ID),
			// modified_date is a DATE: place it at midnight in the user's zone so it
			// sorts correctly against PO changed_at instants (#192).
			Detail: "modified", When: formatDate(&modified),
			Timestamp: time.Date(modified.Year(), modified.Month(), modified.Day(), 0, 0, 0, 0, loc),
		})
	}

	poRows, err := h.reports().RecentPOEvents(ctx, limit)
	if err != nil {
		return nil, err
	}
	for _, e := range poRows {
		detail := e.EventType
		switch {
		case e.EventType == "status" && e.ToStatus != "":
			detail = "→ " + e.ToStatus
		case e.EventType == "approval" && e.Action != "":
			detail = e.Action
		}
		local := e.ChangedAt.In(loc)
		items = append(items, dashboardActivityItem{
			Label: "PO " + e.Number, URL: fmt.Sprintf("/po/%d", e.POID),
			Detail: detail, When: formatDate(&local), Timestamp: e.ChangedAt,
		})
	}

	sort.Slice(items, func(i, j int) bool { return items[i].Timestamp.After(items[j].Timestamp) })
	if len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

// ── Spend Analysis (issue #283, RPT-2) ──────────────────────────────────────

const spendDateLayout = "2006-01-02"

// reportDateRange is the resolved date-range selection shared by all
// date-range-filterable reports (Spend Analysis #283, On-Time Delivery and
// PO Cycle Time #659/RPT-8). From/To follow the same inclusive-day convention
// as recordFilters (records_filters.go): zero value means no bound, and an
// inclusive To is applied as an exclusive bound on the following day.
type reportDateRange struct {
	Preset  string // "this_month" | "this_quarter" | "ytd" | "custom"
	From    time.Time
	To      time.Time
	FromStr string // YYYY-MM-DD, for repopulating the custom date inputs
	ToStr   string
}

// resolveSpendDateRange resolves the query string's range selection into
// concrete date bounds relative to now. Missing/unrecognized presets default
// to "this_month". Unparseable custom dates are dropped (no bound), not
// silently replaced with the default preset's bounds.
func resolveSpendDateRange(q url.Values, now time.Time) reportDateRange {
	preset := q.Get("range")

	var rng reportDateRange
	switch preset {
	case "this_quarter":
		rng.Preset = "this_quarter"
		qStartMonth := ((int(now.Month())-1)/3)*3 + 1
		rng.From = time.Date(now.Year(), time.Month(qStartMonth), 1, 0, 0, 0, 0, now.Location())
		rng.To = rng.From.AddDate(0, 3, -1)
	case "ytd":
		rng.Preset = "ytd"
		rng.From = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
		rng.To = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	case "custom":
		rng.Preset = "custom"
		rng.FromStr = q.Get("from")
		if t, err := time.ParseInLocation(spendDateLayout, rng.FromStr, now.Location()); err == nil {
			rng.From = t
		} else {
			rng.FromStr = ""
		}
		rng.ToStr = q.Get("to")
		if t, err := time.ParseInLocation(spendDateLayout, rng.ToStr, now.Location()); err == nil {
			rng.To = t
		} else {
			rng.ToStr = ""
		}
		return rng
	default:
		rng.Preset = "this_month"
		rng.From = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		rng.To = rng.From.AddDate(0, 1, -1)
	}

	rng.FromStr = rng.From.Format(spendDateLayout)
	rng.ToStr = rng.To.Format(spendDateLayout)
	return rng
}

// serviceRange is the reports service's view of the date-range filter.
func (rng reportDateRange) serviceRange() reports.DateRange {
	return reports.DateRange{From: rng.From, To: rng.To}
}

// ReportsSpend is the Spend Analysis report page — GET /reports/spend.
func (h *Handler) ReportsSpend(w http.ResponseWriter, r *http.Request) {
	rng := resolveSpendDateRange(r.URL.Query(), h.userNow(r))
	data := map[string]any{"ActiveTab": "reports", "ActiveDetailTab": "spend", "Range": rng, "DateRangeAction": "/reports/spend"}
	if h.database() == nil {
		h.render(w, r, "reports/spend.html", data)
		return
	}

	bySupplier, err := h.reports().SpendBySupplier(r.Context(), rng.serviceRange())
	if err != nil {
		h.renderError(w, r, "Error loading spend by supplier: "+err.Error())
		return
	}
	byPart, err := h.reports().SpendByPart(r.Context(), rng.serviceRange())
	if err != nil {
		h.renderError(w, r, "Error loading spend by part: "+err.Error())
		return
	}
	data["BySupplier"] = bySupplier
	data["ByPart"] = byPart
	h.render(w, r, "reports/spend.html", data)
}

// ── Supplier On-Time Delivery (issue #659, RPT-8) ───────────────────────────

// ReportsOnTime is the Supplier On-Time Delivery report page — GET /reports/on-time.
func (h *Handler) ReportsOnTime(w http.ResponseWriter, r *http.Request) {
	rng := resolveSpendDateRange(r.URL.Query(), h.userNow(r))
	data := map[string]any{"ActiveTab": "reports", "ActiveDetailTab": "on-time", "Range": rng, "DateRangeAction": "/reports/on-time"}
	if h.database() == nil {
		h.render(w, r, "reports/on_time.html", data)
		return
	}

	rows, err := h.reports().OnTimeDelivery(r.Context(), rng.serviceRange())
	if err != nil {
		h.renderError(w, r, "Error loading on-time delivery: "+err.Error())
		return
	}
	data["Rows"] = rows
	h.render(w, r, "reports/on_time.html", data)
}

// ReportsOnTimeExportCSV streams the Supplier On-Time Delivery table as CSV
// — GET /reports/on-time/export.csv.
func (h *Handler) ReportsOnTimeExportCSV(w http.ResponseWriter, r *http.Request) {
	rng := resolveSpendDateRange(r.URL.Query(), h.userNow(r))
	rows, err := h.reports().OnTimeDelivery(r.Context(), rng.serviceRange())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	var csvRows [][]string
	for _, row := range rows {
		csvRows = append(csvRows, []string{
			row.SupplierName,
			fmt.Sprintf("%d", row.TotalLines),
			fmt.Sprintf("%d", row.OnTimeLines),
			fmt.Sprintf("%.1f", row.OnTimePct),
			fmt.Sprintf("%.1f", row.AvgDaysLate),
		})
	}
	writeSpendCSV(w, "on_time_delivery.csv", []string{"Supplier", "Total Lines", "On-Time Lines", "On-Time %", "Avg Days Late"}, csvRows)
}

// ── PO Cycle Time (issue #659, RPT-8) ───────────────────────────────────────

// ReportsCycleTime is the PO Cycle Time report page — GET /reports/cycle-time.
func (h *Handler) ReportsCycleTime(w http.ResponseWriter, r *http.Request) {
	rng := resolveSpendDateRange(r.URL.Query(), time.Now().In(h.userLocation(r)))
	data := map[string]any{"ActiveTab": "reports", "ActiveDetailTab": "cycle-time", "Range": rng, "DateRangeAction": "/reports/cycle-time"}
	if h.database() == nil {
		h.render(w, r, "reports/cycle_time.html", data)
		return
	}

	rows, err := h.reports().POCycleTime(r.Context(), rng.serviceRange())
	if err != nil {
		h.renderError(w, r, "Error loading PO cycle time: "+err.Error())
		return
	}
	data["Rows"] = rows
	h.render(w, r, "reports/cycle_time.html", data)
}

// ReportsCycleTimeExportCSV streams the PO Cycle Time table as CSV — GET
// /reports/cycle-time/export.csv.
func (h *Handler) ReportsCycleTimeExportCSV(w http.ResponseWriter, r *http.Request) {
	rng := resolveSpendDateRange(r.URL.Query(), time.Now().In(h.userLocation(r)))
	rows, err := h.reports().POCycleTime(r.Context(), rng.serviceRange())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	var csvRows [][]string
	for _, row := range rows {
		csvRows = append(csvRows, []string{row.Stage, fmt.Sprintf("%d", row.POCount), fmt.Sprintf("%.1f", row.AvgDays)})
	}
	writeSpendCSV(w, "po_cycle_time.csv", []string{"Stage", "PO Count", "Avg Days"}, csvRows)
}

// ── Attachment / Data Quality Gaps (issue #659, RPT-8) ──────────────────────

// ReportsDataQuality is the Attachment / Data Quality Gaps report page — GET
// /reports/data-quality. Point-in-time snapshot; no date range.
func (h *Handler) ReportsDataQuality(w http.ResponseWriter, r *http.Request) {
	data := map[string]any{"ActiveTab": "reports", "ActiveDetailTab": "data-quality"}
	if h.database() == nil {
		h.render(w, r, "reports/data_quality.html", data)
		return
	}

	ctx := r.Context()
	noAttach, err := h.reports().PartsNoAttachments(ctx)
	if err != nil {
		h.renderError(w, r, "Error loading parts missing attachments: "+err.Error())
		return
	}
	noSupplier, err := h.reports().PartsMissingDefaultSupplier(ctx)
	if err != nil {
		h.renderError(w, r, "Error loading parts missing default supplier: "+err.Error())
		return
	}
	staleRollup, err := h.reports().PartsStaleRollup(ctx)
	if err != nil {
		h.renderError(w, r, "Error loading parts with no/stale cost rollup: "+err.Error())
		return
	}
	data["NoAttachments"] = noAttach
	data["MissingDefaultSupplier"] = noSupplier
	data["StaleRollup"] = staleRollup
	h.render(w, r, "reports/data_quality.html", data)
}

func dataQualityCSVRows(rows []reports.DataQualityPart) [][]string {
	var csvRows [][]string
	for _, row := range rows {
		csvRows = append(csvRows, []string{row.PartNumber, row.Description, row.Category})
	}
	return csvRows
}

// ReportsDataQualityNoAttachmentsExportCSV streams the missing-attachments
// table as CSV — GET /reports/data-quality/export-no-attachments.csv.
func (h *Handler) ReportsDataQualityNoAttachmentsExportCSV(w http.ResponseWriter, r *http.Request) {
	rows, err := h.reports().PartsNoAttachments(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	writeSpendCSV(w, "data_quality_no_attachments.csv", []string{"Part Number", "Description", "Category"}, dataQualityCSVRows(rows))
}

// ReportsDataQualityMissingSupplierExportCSV streams the missing-default-
// supplier table as CSV — GET /reports/data-quality/export-missing-supplier.csv.
func (h *Handler) ReportsDataQualityMissingSupplierExportCSV(w http.ResponseWriter, r *http.Request) {
	rows, err := h.reports().PartsMissingDefaultSupplier(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	writeSpendCSV(w, "data_quality_missing_supplier.csv", []string{"Part Number", "Description", "Category"}, dataQualityCSVRows(rows))
}

// ReportsDataQualityStaleRollupExportCSV streams the no/stale-rollup table as
// CSV — GET /reports/data-quality/export-stale-rollup.csv.
func (h *Handler) ReportsDataQualityStaleRollupExportCSV(w http.ResponseWriter, r *http.Request) {
	rows, err := h.reports().PartsStaleRollup(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	writeSpendCSV(w, "data_quality_stale_rollup.csv", []string{"Part Number", "Description", "Category"}, dataQualityCSVRows(rows))
}

// ReportsYieldPicker is the Reports tab's entry point into the per-form yield
// summary (arx_go/records_yield.go RecordsYieldSummary) — lists forms to pick
// from, since the yield page itself is scoped to one form (issue #244).
func (h *Handler) ReportsYieldPicker(w http.ResponseWriter, r *http.Request) {
	data := map[string]any{"ActiveTab": "reports", "ActiveDetailTab": "yield"}
	if h.database() == nil {
		h.render(w, r, "reports/yield_picker.html", data)
		return
	}

	forms, err := h.reports().ActiveFormOptions(r.Context())
	if err != nil {
		h.renderError(w, r, "Error loading forms: "+err.Error())
		return
	}

	data["Forms"] = forms
	h.render(w, r, "reports/yield_picker.html", data)
}

// ReportsFailureModesPicker is the Reports tab's entry point into the
// per-form failure mode report (arx_go/records_failure_modes.go
// RecordsFailureModes) — lists forms to pick from, since the report itself is
// scoped to one form (issue #245).
func (h *Handler) ReportsFailureModesPicker(w http.ResponseWriter, r *http.Request) {
	data := map[string]any{"ActiveTab": "reports", "ActiveDetailTab": "failure-modes"}
	if h.database() == nil {
		h.render(w, r, "reports/failure_modes_picker.html", data)
		return
	}

	forms, err := h.reports().ActiveFormOptions(r.Context())
	if err != nil {
		h.renderError(w, r, "Error loading forms: "+err.Error())
		return
	}

	data["Forms"] = forms
	h.render(w, r, "reports/failure_modes_picker.html", data)
}

// writeSpendCSV streams a spend-report CSV: header row followed by rows,
// shared by the supplier and part export handlers below.
func writeSpendCSV(w http.ResponseWriter, filename string, header []string, rows [][]string) {
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, filename))
	cw := csv.NewWriter(w)
	_ = cw.Write(header)
	_ = cw.WriteAll(rows)
}

// ReportsSpendBySupplierExportCSV streams the spend-by-supplier table as CSV
// — GET /reports/spend/export-suppliers.csv.
func (h *Handler) ReportsSpendBySupplierExportCSV(w http.ResponseWriter, r *http.Request) {
	rng := resolveSpendDateRange(r.URL.Query(), h.userNow(r))
	rows, err := h.reports().SpendBySupplier(r.Context(), rng.serviceRange())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	csvRows := make([][]string, len(rows))
	for i, row := range rows {
		csvRows[i] = []string{row.SupplierName, row.TotalSpend.StringFixed(2)}
	}
	writeSpendCSV(w, "spend-by-supplier.csv", []string{"Supplier", "Total Spend"}, csvRows)
}

// ReportsSpendByPartExportCSV streams the spend-by-part table as CSV — GET
// /reports/spend/export-parts.csv.
func (h *Handler) ReportsSpendByPartExportCSV(w http.ResponseWriter, r *http.Request) {
	rng := resolveSpendDateRange(r.URL.Query(), h.userNow(r))
	rows, err := h.reports().SpendByPart(r.Context(), rng.serviceRange())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	csvRows := make([][]string, len(rows))
	for i, row := range rows {
		csvRows[i] = []string{row.PartNumber, row.Description, row.TotalSpend.StringFixed(2)}
	}
	writeSpendCSV(w, "spend-by-part.csv", []string{"Part Number", "Description", "Total Spend"}, csvRows)
}
