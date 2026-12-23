package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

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
		func(ctx context.Context) (err error) {
			receivedThisMonth, err = h.dashboardPOsReceivedThisMonth(ctx)
			return
		},
	)
	if err != nil {
		h.renderError(w, r, h.userErr("Error loading dashboard", err))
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
	h.renderDashboardCard(w, "dashboard_card_error", map[string]any{"Error": h.userText(err)})
}

// dashboardCard serves one lazy-loaded card fragment (#435): the empty card when there is no
// database, the shared failure fragment when load fails, else the card with load's result under key.
func (h *Handler) dashboardCard(w http.ResponseWriter, r *http.Request, name, key string, load func(ctx context.Context) (any, error)) {
	if h.database() == nil {
		h.renderDashboardCard(w, name, map[string]any{})
		return
	}
	items, err := load(r.Context())
	if err != nil {
		h.renderDashboardCardError(w, err)
		return
	}
	h.renderDashboardCard(w, name, map[string]any{key: items})
}

// ReportsDashboardTopFailures renders the Top Failing Steps card fragment — GET
// /api/reports/dashboard/top-failures (issue #435).
func (h *Handler) ReportsDashboardTopFailures(w http.ResponseWriter, r *http.Request) {
	h.dashboardCard(w, r, "dashboard_card_top_failures", "TopFailureModes", func(ctx context.Context) (any, error) {
		return h.dashboardTopFailureModes(ctx, 5)
	})
}

// ReportsDashboardLowestYield renders the Lowest Yield Forms card fragment — GET
// /api/reports/dashboard/lowest-yield (issue #435).
func (h *Handler) ReportsDashboardLowestYield(w http.ResponseWriter, r *http.Request) {
	h.dashboardCard(w, r, "dashboard_card_lowest_yield", "LowestYieldForms", func(ctx context.Context) (any, error) {
		return h.reports().LowestYieldForms(ctx, 5)
	})
}

// ReportsDashboardStaleWIP renders the Stale WIP Records card fragment — GET
// /api/reports/dashboard/stale-wip (issue #435).
func (h *Handler) ReportsDashboardStaleWIP(w http.ResponseWriter, r *http.Request) {
	h.dashboardCard(w, r, "dashboard_card_stale_wip", "StaleWIPRecords", func(ctx context.Context) (any, error) {
		return h.dashboardStaleWIPRecords(ctx, 5)
	})
}

// ReportsDashboardDueOverdue renders the Due / Overdue card fragment — GET
// /api/reports/dashboard/due-overdue (#447).
func (h *Handler) ReportsDashboardDueOverdue(w http.ResponseWriter, r *http.Request) {
	h.dashboardCard(w, r, "dashboard_card_due_overdue", "DueItems", func(ctx context.Context) (any, error) {
		return h.dashboardDueItems(ctx)
	})
}

// dashboardDueItems lists the units whose latest locked record of a recurring form is overdue or
// due soon (#447), capped at dashboardDueLimit.
func (h *Handler) dashboardDueItems(ctx context.Context) ([]dashboardDueItem, error) {
	rows, err := h.records().ListDueUnits(ctx, dashboardDueLimit)
	if err != nil {
		return nil, err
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
	return items, nil
}

// ReportsDashboardPendingApproval renders the POs Pending Approval card fragment — GET
// /api/reports/dashboard/pending-approval (issue #435).
func (h *Handler) ReportsDashboardPendingApproval(w http.ResponseWriter, r *http.Request) {
	h.dashboardCard(w, r, "dashboard_card_pending_approval", "PendingApprovalPOs", func(ctx context.Context) (any, error) {
		return h.dashboardPendingApprovalPOs(ctx, 5)
	})
}

// ReportsDashboardBelowReorder renders the Below Reorder Point card fragment — GET
// /api/reports/dashboard/below-reorder (issue #435).
func (h *Handler) ReportsDashboardBelowReorder(w http.ResponseWriter, r *http.Request) {
	h.dashboardCard(w, r, "dashboard_card_below_reorder", "BelowReorderParts", func(ctx context.Context) (any, error) {
		return h.reports().BelowReorderParts(ctx, 5)
	})
}

// ReportsDashboardRecentLots renders the Recent Lots card fragment — GET
// /api/reports/dashboard/recent-lots (issue #435).
func (h *Handler) ReportsDashboardRecentLots(w http.ResponseWriter, r *http.Request) {
	h.dashboardCard(w, r, "dashboard_card_recent_lots", "RecentLots", func(ctx context.Context) (any, error) {
		return h.dashboardRecentLots(ctx, 5)
	})
}

// ReportsDashboardRecentBuilds renders the Recent Builds card fragment — GET
// /api/reports/dashboard/recent-builds (issue #435).
func (h *Handler) ReportsDashboardRecentBuilds(w http.ResponseWriter, r *http.Request) {
	h.dashboardCard(w, r, "dashboard_card_recent_builds", "RecentBuilds", func(ctx context.Context) (any, error) {
		return h.inventory().ListRecentBuilds(ctx, 5)
	})
}

// ReportsDashboardRecentActivity renders the Recent Activity card fragment — GET
// /api/reports/dashboard/recent-activity (issue #435).
func (h *Handler) ReportsDashboardRecentActivity(w http.ResponseWriter, r *http.Request) {
	h.dashboardCard(w, r, "dashboard_card_recent_activity", "RecentActivity", func(ctx context.Context) (any, error) {
		return h.dashboardRecentActivity(ctx, 10)
	})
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
		items[i].Parameter = records.StepLabel(&records.TestStep{ID: m.FormRowID, Parameter: m.Parameter, SpecNom: m.SpecNom,
			SpecMin: m.SpecMin, SpecMax: m.SpecMax, SpecUnits: m.SpecUnits},
			records.StepEvals{Min: m.EvalMin, Nom: m.EvalNom, Max: m.EvalMax},
			&records.TestForm{ID: m.FormID, PartNumberID: m.PartNumberID, PartNumber: m.PartNumber})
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
			RecordID: r.ID, FormID: r.FormID, PartNumber: r.PartNumber, AgeDays: ageDays(r.CreatedAt),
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
		if r.HasSubmitted {
			item.AgeDays = ageDays(r.SubmittedAt)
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
		modified := p.ModifiedDate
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
			Label: "PO " + e.Number, URL: fmt.Sprintf("/po/%d", e.PoID),
			Detail: detail, When: formatDate(&local), Timestamp: e.ChangedAt,
		})
	}

	slices.SortStableFunc(items, func(a, b dashboardActivityItem) int { return b.Timestamp.Compare(a.Timestamp) })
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

// resolveReportRange resolves the query string's range selection into
// concrete date bounds relative to now. Missing/unrecognized presets default
// to "this_month". Unparseable custom dates are dropped (no bound), not
// silently replaced with the default preset's bounds.
func resolveReportRange(q url.Values, now time.Time) reportDateRange {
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

// dateRangeReport serves a date-range report page (spend, on-time, cycle time): it resolves the
// range from the query string, renders the page with only the range when there is no database,
// and otherwise merges what load returns into the page data. load's error is shown as the page
// error, so it carries its own message (see pageErr).
func (h *Handler) dateRangeReport(w http.ResponseWriter, r *http.Request, tpl, tab string, load func(ctx context.Context, rng reports.DateRange) (map[string]any, error)) {
	rng := resolveReportRange(r.URL.Query(), h.userNow(r))
	data := map[string]any{"ActiveTab": "reports", "ActiveDetailTab": tab, "Range": rng, "DateRangeAction": "/reports/" + tab}
	if h.database() != nil {
		extra, err := load(r.Context(), rng.serviceRange())
		if err != nil {
			h.renderError(w, r, h.userText(err))
			return
		}
		maps.Copy(data, extra)
	}
	h.render(w, r, "reports/"+tpl, data)
}

// rangeCSV streams a date-range report's table as CSV: it resolves the range, then writes header
// followed by the rows load builds.
func (h *Handler) rangeCSV(w http.ResponseWriter, r *http.Request, filename string, header []string, load func(ctx context.Context, rng reports.DateRange) ([][]string, error)) {
	rows, err := load(r.Context(), resolveReportRange(r.URL.Query(), h.userNow(r)).serviceRange())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	writeSpendCSV(w, filename, header, rows)
}

// ReportsSpend is the Spend Analysis report page — GET /reports/spend.
func (h *Handler) ReportsSpend(w http.ResponseWriter, r *http.Request) {
	h.dateRangeReport(w, r, "spend.html", "spend", func(ctx context.Context, rng reports.DateRange) (map[string]any, error) {
		bySupplier, err := h.reports().SpendBySupplier(ctx, rng)
		if err != nil {
			return nil, pageErr("Error loading spend by supplier", err)
		}
		byPart, err := h.reports().SpendByPart(ctx, rng)
		if err != nil {
			return nil, pageErr("Error loading spend by part", err)
		}
		return map[string]any{"BySupplier": bySupplier, "ByPart": byPart}, nil
	})
}

// ── Supplier On-Time Delivery (issue #659, RPT-8) ───────────────────────────

// ReportsOnTime is the Supplier On-Time Delivery report page — GET /reports/on-time.
func (h *Handler) ReportsOnTime(w http.ResponseWriter, r *http.Request) {
	h.dateRangeReport(w, r, "on_time.html", "on-time", func(ctx context.Context, rng reports.DateRange) (map[string]any, error) {
		rows, err := h.reports().OnTimeDelivery(ctx, rng)
		return map[string]any{"Rows": rows}, pageErr("Error loading on-time delivery", err)
	})
}

// ReportsOnTimeExportCSV streams the Supplier On-Time Delivery table as CSV
// — GET /reports/on-time/export.csv.
func (h *Handler) ReportsOnTimeExportCSV(w http.ResponseWriter, r *http.Request) {
	h.rangeCSV(w, r, "on_time_delivery.csv", []string{"Supplier", "Total Lines", "On-Time Lines", "On-Time %", "Avg Days Late"},
		func(ctx context.Context, rng reports.DateRange) ([][]string, error) {
			rows, err := h.reports().OnTimeDelivery(ctx, rng)
			var csvRows [][]string
			for _, row := range rows {
				csvRows = append(csvRows, []string{
					row.SupplierName,
					strconv.Itoa(row.TotalLines),
					strconv.Itoa(row.OnTimeLines),
					fmt.Sprintf("%.1f", row.OnTimePct),
					fmt.Sprintf("%.1f", row.AvgDaysLate),
				})
			}
			return csvRows, err
		})
}

// ── PO Cycle Time (issue #659, RPT-8) ───────────────────────────────────────

// ReportsCycleTime is the PO Cycle Time report page — GET /reports/cycle-time.
func (h *Handler) ReportsCycleTime(w http.ResponseWriter, r *http.Request) {
	h.dateRangeReport(w, r, "cycle_time.html", "cycle-time", func(ctx context.Context, rng reports.DateRange) (map[string]any, error) {
		rows, err := h.reports().POCycleTime(ctx, rng)
		return map[string]any{"Rows": rows}, pageErr("Error loading PO cycle time", err)
	})
}

// ReportsCycleTimeExportCSV streams the PO Cycle Time table as CSV — GET
// /reports/cycle-time/export.csv.
func (h *Handler) ReportsCycleTimeExportCSV(w http.ResponseWriter, r *http.Request) {
	h.rangeCSV(w, r, "po_cycle_time.csv", []string{"Stage", "PO Count", "Avg Days"},
		func(ctx context.Context, rng reports.DateRange) ([][]string, error) {
			rows, err := h.reports().POCycleTime(ctx, rng)
			var csvRows [][]string
			for _, row := range rows {
				csvRows = append(csvRows, []string{row.Stage, strconv.Itoa(row.PoCount), fmt.Sprintf("%.1f", row.AvgDays)})
			}
			return csvRows, err
		})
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
		h.renderError(w, r, h.userErr("Error loading parts missing attachments", err))
		return
	}
	noSupplier, err := h.reports().PartsMissingDefaultSupplier(ctx)
	if err != nil {
		h.renderError(w, r, h.userErr("Error loading parts missing default supplier", err))
		return
	}
	staleRollup, err := h.reports().PartsStaleRollup(ctx)
	if err != nil {
		h.renderError(w, r, h.userErr("Error loading parts with no/stale cost rollup", err))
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
		h.renderError(w, r, h.userErr("Error loading forms", err))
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
		h.renderError(w, r, h.userErr("Error loading forms", err))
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
	h.rangeCSV(w, r, "spend-by-supplier.csv", []string{"Supplier", "Total Spend"},
		func(ctx context.Context, rng reports.DateRange) ([][]string, error) {
			rows, err := h.reports().SpendBySupplier(ctx, rng)
			csvRows := make([][]string, len(rows))
			for i, row := range rows {
				csvRows[i] = []string{row.SupplierName, row.TotalSpend.StringFixed(2)}
			}
			return csvRows, err
		})
}

// ReportsSpendByPartExportCSV streams the spend-by-part table as CSV — GET
// /reports/spend/export-parts.csv.
func (h *Handler) ReportsSpendByPartExportCSV(w http.ResponseWriter, r *http.Request) {
	h.rangeCSV(w, r, "spend-by-part.csv", []string{"Part Number", "Description", "Total Spend"},
		func(ctx context.Context, rng reports.DateRange) ([][]string, error) {
			rows, err := h.reports().SpendByPart(ctx, rng)
			csvRows := make([][]string, len(rows))
			for i, row := range rows {
				csvRows[i] = []string{row.PartNumber, row.Description, row.TotalSpend.StringFixed(2)}
			}
			return csvRows, err
		})
}
