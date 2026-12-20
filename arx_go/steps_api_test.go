package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"arx/internal/records"
)

// TestStepJSONWireShape pins the step resolver's JSON wire names (#524): the edit page posts STEP_CTX's
// stored evals back and reads warnings, so a tag change would break the page silently.
func TestStepJSONWireShape(t *testing.T) {
	b, err := json.Marshal(stepPageCtx{Stored: map[int]records.StepEvals{3: {Min: "1", Nom: "2", Max: "3"}}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"stored":{"3":{"min":"1","nom":"2","max":"3"}}`; !strings.Contains(string(b), want) {
		t.Errorf("stepPageCtx JSON %s missing %s", b, want)
	}
	b, err = json.Marshal(stepResolvedJSON{Warnings: []records.StepWarning{{Field: "spec_min", Msg: "m"}}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"warnings":[{"field":"spec_min","msg":"m"}]`; !strings.Contains(string(b), want) {
		t.Errorf("stepResolvedJSON JSON %s missing %s", b, want)
	}
	var req stepResolveRequest
	if err := json.Unmarshal([]byte(`{"stored":{"3":{"min":"1","nom":"2","max":"3"}}}`), &req); err != nil {
		t.Fatal(err)
	}
	if got := req.Stored[3]; got.Min != "1" || got.Nom != "2" || got.Max != "3" {
		t.Errorf("stepResolveRequest.Stored[3] = %+v", got)
	}
}

// TestAPIStepsResolve_RecordAndFormTokens pins how APIStepsResolve maps the posted record/form onto the
// resolver context, through every record and form token (#524). FormID 0 and no RunQueries: no DB.
func TestAPIStepsResolve_RecordAndFormTokens(t *testing.T) {
	body := `{"steps":[{"id":1,"parameter":"{record.pn}|{record.pndesc}|{record.sn}|{record.type}|{form.id}|{form.pnid}|{form.pn}"}],` +
		`"record":{"pn":"PN-1","pndesc":"Desc-1","sn":"SN-9","type":"Re-Test"},"form":{"id":7,"pnid":3,"pn":"FORM-1"}}`
	rec := httptest.NewRecorder()
	closedDBHandler().APIStepsResolve(rec, httptest.NewRequest(http.MethodPost, "/api/steps/resolve", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var resp stepResolveResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if got, want := resp.Steps[1].Parameter, "PN-1|Desc-1|SN-9|Re-Test|7|3|FORM-1"; got != want {
		t.Errorf("parameter = %q, want %q", got, want)
	}
}
