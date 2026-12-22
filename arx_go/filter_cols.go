package main

import "fmt"

// Column filter definitions for every list table that renders a filter row (#411).
// Pages call {{template "filter_row" (filterRow "name" dyn)}}; the markup lives
// once in templates/shared/layout.html.

type FilterOption struct {
	Value, Label string
	Selected     bool
}

// FilterCol describes one <th> of a filter row. Kind: "text" (the default input),
// "date" (engine-rendered date popover), "select" (static Options), "datalist"
// (text input suggesting FilterRow.Dyn strings), "dynselect" (select of
// FilterRow.Dyn part categories) or "none" (empty cell).
type FilterCol struct {
	Key     string
	Kind    string
	Aria    string // aria-label
	ID      string // select id
	ListID  string // datalist id
	Options []FilterOption
}

// FilterRow is the argument to the filter_row partial; Dyn feeds the datalist and
// dynselect columns, which are the only per-request content in a filter row.
type FilterRow struct {
	Cols []FilterCol
	Dyn  any
}

// ftext is a text filter and fselect a select; name completes the aria-label ("Filter <name>").
func ftext(key, name string) FilterCol { return FilterCol{Key: key, Kind: "text", Aria: "Filter " + name} }
func fdate(key string) FilterCol       { return FilterCol{Key: key, Kind: "date"} }
func fnone(key string) FilterCol       { return FilterCol{Key: key, Kind: "none"} }
func fselect(key, name string, opts ...FilterOption) FilterCol {
	return FilterCol{Key: key, Kind: "select", Aria: "Filter " + name, Options: opts}
}

func fopts(pairs ...string) []FilterOption {
	out := make([]FilterOption, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, FilterOption{Value: pairs[i], Label: pairs[i+1]})
	}
	return out
}

// poStatusOptions are the PO statuses shared by the PO tables' status filters.
var poStatusOptions = fopts("draft", "Draft", "open", "Open", "sent", "Sent", "partially_received", "Partially Received",
	"closed", "Closed", "cancelled", "Cancelled")

// recordStatusSelect is the WIP/Complete/Approved status filter shared by the records tables.
func recordStatusSelect(key string) FilterCol {
	return fselect(key, "status", fopts("", "All", "wip", "WIP", "complete", "Complete", "approved", "Approved")...)
}

func recordTypeFilter(key, listID string) FilterCol {
	return FilterCol{Key: key, Kind: "datalist", ListID: listID, Aria: "Filter type"}
}

// scopedRecordCols is the column set of the part/lot/unit-scoped records tables.
func scopedRecordCols(typeListID string) []FilterCol {
	return []FilterCol{
		ftext("col-sn", "serial number"), ftext("col-pn", "part number"), ftext("col-desc", "description"),
		fdate("col-date"), recordTypeFilter("col-type", typeListID), recordStatusSelect("col-status"),
		fnone("col-form-rev"), ftext("col-form", "form"),
	}
}

var filterRows = map[string][]FilterCol{
	"suppliers": {ftext("col-name", "vendor name"), ftext("col-status", "status"), ftext("col-country", "country"), ftext("col-links", "linked parts"), ftext("col-pos", "POs"), ftext("col-contact", "default contact"), ftext("col-stub", "folder stub")},
	"contacts": {ftext("col-supplier", "associated supplier"), ftext("col-name", "name"), ftext("col-email", "email"), ftext("col-country", "country"), ftext("col-state", "state"), ftext("col-city", "city"),
		ftext("col-phone", "phone"), ftext("col-web", "web"), fdate("col-modified"), ftext("col-notes", "notes"), ftext("col-active", "active")},
	"parts": {ftext("col-pn", "part number"), ftext("col-rev", "rev"), ftext("col-title", "description"), ftext("col-detail", "detail"), ftext("col-reqby", "originator"), fdate("col-date"),
		{Key: "col-cat", Kind: "dynselect", Aria: "Filter type"}, fdate("col-modified"), ftext("col-attach", "attachments"), ftext("col-polines", "PO lines")},
	"pos": {ftext("col-num", "PO number"),
		fselect("col-status", "status", append(fopts("", "All"), poStatusOptions...)...),
		ftext("col-vendor", "vendor"), fdate("col-ordered"), fdate("col-closed"), ftext("col-orderer", "orderer"), ftext("col-cost", "total cost")},
	"rfqs": {ftext("col-num", "RFQ number"), fselect("col-status", "status", fopts("", "All", "open", "Open", "awarded", "Awarded", "declined", "Declined")...),
		ftext("col-quotes", "quotes"), ftext("col-vendors", "vendors"), fdate("col-requested"), ftext("col-cost", "quoted cost")},
	"forms": {ftext("col-pn", "part number"), ftext("col-desc", "description"), ftext("col-rev", "rev"), ftext("col-status", "status")},
	"test_report": {ftext("col-sn", "serial number"), ftext("col-pn", "part number"), fdate("col-record-date"), fdate("col-result-date"),
		ftext("col-result", "result"), ftext("col-pf", "pass/fail"), ftext("col-comment", "comment")},
	"records_index": {fnone("col-select"), ftext("col-sn", "serial number"), ftext("col-pn", "part number"),
		ftext("col-desc", "description"), fdate("col-date"), recordTypeFilter("col-type", "type-options"),
		{Key: "col-status", Kind: "select", ID: "status-filter", Aria: "Filter status",
			Options: []FilterOption{{Value: "wip", Label: "WIP", Selected: true}, {Value: "complete", Label: "Complete"},
				{Value: "approved", Label: "Approved"}, {Value: "", Label: "All"}}},
		fnone("col-form-rev")},
	"part_records":    scopedRecordCols("type-options"),
	"supplier_parts_ordered": {ftext("col-po", "PO number"), ftext("col-line", "line number"), ftext("col-pn", "internal part number"), ftext("col-vpn", "vendor part number"), ftext("col-desc", "description"),
		ftext("col-qty", "quantity"), ftext("col-cost", "unit cost"), fdate("col-ordered"), fdate("col-closed"),
		fselect("col-status", "status", append(fopts("", "All", "rfq", "RFQ"), poStatusOptions...)...)},
	"part_lot_trace":  scopedRecordCols("lot-type-options"),
	"part_unit_trace": scopedRecordCols("unit-type-options"),
	"lots": {ftext("col-lot", "lot number"), ftext("col-vendorlot", "vendor lot"), ftext("col-lotdesc", "lot description"), ftext("col-pn", "part number"), ftext("col-partdesc", "part description"), ftext("col-notes", "notes"),
		// "active*" is a whole-field glob: a plain "active" substring would also match "inactive".
		fdate("col-created"), fselect("col-status", "status", fopts("", "All", "active*", "Active", "inactive", "Inactive")...)},
	"units": {ftext("col-sn", "serial number"), ftext("col-pn", "part number"), ftext("col-partdesc", "description"), ftext("col-lot", "lot"), fdate("col-created"),
		fselect("col-status", "status", fopts("", "All", "active", "Active", "scrapped", "Scrapped")...)},
	"builds": {ftext("col-build", "build"), ftext("col-pn", "part number"), ftext("col-partdesc", "description"), ftext("col-qty", "quantity"), fdate("col-date"), ftext("col-lot", "output lot"), ftext("col-note", "note")},
}

// filterRow returns the filter_row argument for a named table. dyn is the optional
// per-request list (record types, or part categories) for datalist/dynselect columns.
func filterRow(name string, dyn ...any) (FilterRow, error) {
	cols, ok := filterRows[name]
	if !ok {
		return FilterRow{}, fmt.Errorf("filterRow: unknown table %q", name)
	}
	r := FilterRow{Cols: cols}
	if len(dyn) > 0 {
		r.Dyn = dyn[0]
	}
	return r, nil
}
