//go:build integration

package main

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var errorPageMsg = regexp.MustCompile(`<strong>Error:</strong> (.*)`)

// Every database error exit of the write handlers' transactions (#624): the fault rolls back and
// answers with its own message. BEGIN stands for BEGIN/COMMIT, which take the same path. A PO handler
// shows the error page (200), the others send a 500; both log the error and hide it from the user, except
// that the error page shows it in debug mode (#626).
func TestIntegration_WriteHandlerErrorExits(t *testing.T) {
	h, f := lifecycleSetup(t)
	ctx := context.Background()
	rfqNoFolder(h, t)
	base := strings.TrimSuffix(f.Full, "-f")

	poForm := func(vals url.Values) url.Values {
		vals.Set("supplier_id", strconv.Itoa(f.Co))
		vals.Set("new_pol[0][POLQty]", "1")
		return vals
	}
	sentPO, _, sentLines := seedLifecyclePO(t, h, f, "x1", "sent", "approved", "", lcLine{f.P1, 5})
	draftPO, _, draftLines := seedLifecyclePO(t, h, f, "x2", "draft", "approved", "", lcLine{f.P1, 5}, lcLine{f.P2, 1})
	rfqPO, _, _ := seedLifecyclePO(t, h, f, "x3", "draft", "not_submitted", "")
	group := seedRFQPO(t, h, f, base+"xR1", "rfq", 0)
	seedRFQLine(t, h, group, 1, f.P1, 2, 1, nil)
	seedRFQPO(t, h, f, base+"xR2", "rfq", group)

	partID, formID, testID := seedThrowawayForm(t, h, ctx, "EXIT")
	formPart, err := insertPart(ctx, h, partSeed{base + "-F", map[string]any{"category": "FORM"}})
	if err != nil {
		t.Fatal(err)
	}
	var recordID int
	if err := h.queryRowContext(ctx, `INSERT INTO form_record (form_id, serial_number) VALUES ($1,'X1') RETURNING id`, formID).Scan(&recordID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id=$1`, recordID)
		cleanupThrowawayForm(ctx, h, partID, formID, testID)
		smokeExec(ctx, h, `DELETE FROM part WHERE id=$1`, formPart)
	})
	formPartVals := url.Values{"pnid": {strconv.Itoa(formPart)}, "source_id": {strconv.Itoa(formID)}}

	type exit struct{ failOn, want string }
	for _, c := range []struct {
		name    string
		handler http.HandlerFunc
		vals    url.Values
		path    []string
		page    bool
		exits   []exit
	}{
		{"POCreate", h.POCreate, poForm(url.Values{"rfq": {"1"}}), nil, true, []exit{
			{"BEGIN", "Error saving PO"}, {"CreatePO", "Error creating PO"}, {"CreatePOStatusEvent", "Error recording PO status"},
			{"SetRFQGroup", "Error setting RFQ group"}, {"InsertPOLines", "Error adding PO line"}, {"SetPOTotal", "Error updating PO total"}}},
		{"POUpdate", h.POUpdate, poForm(url.Values{
			"delete_pol[]": {strconv.Itoa(draftLines[1])}, "pol[" + strconv.Itoa(draftLines[0]) + "][POLQty]": {"3"}}),
			[]string{"id", draftPO}, true, []exit{
				{"BEGIN", "Error saving PO"}, {"LockPOState", "Error loading PO"}, {"DeletePOLines", "Error deleting PO line"},
				{"UpdatePOLines", "Error updating PO line"}, {"InsertPOLines", "Error adding PO line"}, {"SumPOLines", "Error recalculating PO total"},
				{"UpdatePOHeader", "Error saving PO"}, {"SetPOApproval", "Error resetting approval"}}},
		{"POStatusTransition", h.POStatusTransition, url.Values{"target": {"open"}}, []string{"id", draftPO}, true, []exit{
			{"BEGIN", "Error saving status"}, {"LockPOState", "Error loading PO"}, {"SetPOStatus", "Error updating PO status"}}},
		{"POReceive", h.POReceive, url.Values{"recv[" + strconv.Itoa(sentLines[0]) + "]": {"5"}}, []string{"id", sentPO}, true, []exit{
			{"BEGIN", "Error saving receipt"}, {"LockPOState", "Error loading PO"}, {"CreateReceiptLots", "Error creating lot"},
			{"LockParts", "Error recording receipt"},
			{"InsertInventoryTxns", "Error recording receipt"}, {"ReceivePOLines", "Error updating line item"},
			{"ListPOLineQtys", "Error reloading PO lines"}, {"SetPOStatus", "Error updating PO status"}}},
		{"POApprovalAction", h.POApprovalAction, url.Values{"action": {"submit"}}, []string{"id", rfqPO}, true, []exit{
			{"BEGIN", "Error saving approval"}, {"LockPOState", "Error loading PO"}, {"CreatePOApprovalEvent", "Error recording approval"},
			{"SetPOApproval", "Error updating approval status"}}},
		{"RFQCompareSave", h.RFQCompareSave, url.Values{}, []string{"group", strconv.Itoa(group)}, true, []exit{
			{"BEGIN", "Error saving quotes"}, {"LockRFQGroup", "Error locking RFQ group"}, {"CountRFQGroupQuotes", "Error loading RFQ lines"},
			{"ListOpenRFQLineIDs", "Error loading RFQ lines"}, {"SetRFQLineQuote", "Error saving quote"}, {"RecomputeRFQTotals", "Error recomputing totals"}}},
		{"RFQConvert", h.RFQConvert, url.Values{}, []string{"id", base + "xR1"}, true, []exit{
			{"BEGIN", "Error saving conversion"}, {"LockRFQGroup", "Error locking RFQ group"}, {"AwardRFQQuote", "Error closing awarded quote"},
			{"GetPOState", "Error checking PO number"}, {"CopyPOForConversion", "Error creating PO"}, {"CopyPOLines", "Error copying line items"},
			{"CreatePOStatusEvent", "Error recording PO creation"}, {"ListOpenRFQSiblings", "Error finding sibling quotes"},
			{"DeclineRFQQuote", "Error declining quote"}}},
		{"RFQConvertPreferred", h.RFQConvert, url.Values{"make_preferred": {"1"}}, []string{"id", base + "xR1"}, true, []exit{
			{"LinkRFQParts", "Error linking supplier to parts"}, {"SetPreferredFromPO", "Error setting preferred supplier"}}},
		{"CreateRecord", h.CreateRecord, url.Values{}, []string{"id", strconv.Itoa(formID)}, false, []exit{
			{"BEGIN", "commit error"}, {"LockSerialAllocation", "serial lock error"}, {"NextFormSerial", "serial number error"},
			{"InsertRecord", "insert error"}, {"InsertResults", "materialize error"}}},
		{"DuplicateRecord", h.DuplicateRecord, nil, []string{"id", strconv.Itoa(recordID)}, false, []exit{
			{"BEGIN", "commit error"}, {"DuplicateRecord", "insert error"}, {"CopyRecordResults", "insert error"}}},
		{"CreateForm", h.CreateForm, formPartVals, nil, false, []exit{
			{"BEGIN", "commit error"}, {"InsertForm", "create error"}, {"CopySteps", "copy error"}}},
		{"CreateDuplicate", h.CreateDuplicate, formPartVals, []string{"id", strconv.Itoa(formID)}, false, []exit{
			{"BEGIN", "commit error"}, {"InsertForm", "insert error"}, {"CopySteps", "copy error"}}},
		{"ArchiveStep", h.ArchiveStep, url.Values{"archived": {"1"}}, []string{"id", strconv.Itoa(formID), "testID", strconv.Itoa(testID)}, false, []exit{
			{"BEGIN", "archive error"}, {"SetStepArchived", "archive error"}}},
	} {
		for _, e := range c.exits {
			t.Run(c.name+"/"+e.failOn, func(t *testing.T) {
				defer withFault(t, h, e.failOn)()
				saved := h.cfg().DebugMode
				defer func() { h.cfg().DebugMode = saved }()
				logs := captureLog(t)
				full := e.want + ": injected fault"
				for _, debug := range []bool{false, true} { // the rolled-back request can be repeated
					h.cfg().DebugMode = debug
					logs.Reset()
					rec := httptest.NewRecorder()
					c.handler(rec, adminCtx(withPath(postForm("/", c.vals), c.path...)))

					if c.page {
						want := e.want + ": " + reasonUnknown
						if debug {
							want = full
						}
						m := errorPageMsg.FindStringSubmatch(rec.Body.String())
						if rec.Code != http.StatusOK || m == nil || html.UnescapeString(m[1]) != want {
							t.Errorf("debug %v: response = %d %q, want the error page with %q", debug, rec.Code, m, want)
						}
					} else if rec.Code != http.StatusInternalServerError || rec.Body.String() != e.want+"\n" {
						t.Errorf("debug %v: response = %d %q, want 500 %q", debug, rec.Code, rec.Body.String(), e.want)
					}
					if n := strings.Count(logs.String(), full); n != 1 {
						t.Errorf("debug %v: %q logged %d times, want once", debug, full, n)
					}
				}
				wantRollbacks := 1
				if e.failOn == "BEGIN" {
					wantRollbacks = 0
				}
				if got := strings.Count(logs.String(), "[fault tx] rollback"); got != wantRollbacks || strings.Contains(logs.String(), "[fault tx] commit") {
					t.Errorf("rollbacks = %d, want %d and no commit; log:\n%s", got, wantRollbacks, logs)
				}
			})
		}
	}
}

func TestIntegration_DuplicateRecord_NotFound(t *testing.T) {
	h := liveHandler(t)
	rec := wPost(h.DuplicateRecord, "/records/x/duplicate", nil, 2147483000)
	if rec.Code != http.StatusNotFound || rec.Body.String() != "404 page not found\n" {
		t.Errorf("response = %d %q, want 404", rec.Code, rec.Body.String())
	}
}
