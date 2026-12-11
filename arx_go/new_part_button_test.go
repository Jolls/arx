package main

import (
	"html/template"
	"strings"
	"testing"

	"arx/arx_go/models"
)

// newPartModalMarks are the quick-add modal's inputs, buttons and script (#503).
var newPartModalMarks = []string{
	`id="newPartNumber"`, `id="newPartDescription"`, `onclick="continueNewPart()"`,
	`function openNewPartModal()`, `function continueNewPart()`,
}

func newPartTemplate(t *testing.T, key string) *template.Template {
	t.Helper()
	tmpls, err := parseTemplates(templatesFS)
	if err != nil {
		t.Fatal(err)
	}
	tm := tmpls[key]
	if tm == nil {
		t.Fatalf("template %s not parsed", key)
	}
	return tm
}

func assertOneNewPartModal(t *testing.T, out string) {
	t.Helper()
	if n := strings.Count(out, `id="newPartModal"`); n != 1 {
		t.Errorf("want 1 newPartModal, got %d", n)
	}
	for _, want := range newPartModalMarks {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s", want)
		}
	}
}

func TestPartsIndex_NewPartModal(t *testing.T) {
	out := renderToString(t, newPartTemplate(t, "layout:parts/index.html"), "layout",
		coreLayoutFakeData(map[string]any{"ActiveTab": "parts"}))
	if !strings.Contains(out, `onclick="openNewPartModal()"`) {
		t.Error("Parts list lost its New Part button")
	}
	assertOneNewPartModal(t, out)
}

func TestNewPartForm_NoNewPartButton(t *testing.T) {
	out := renderToString(t, newPartTemplate(t, "layout:parts/part_edit.html"), "layout",
		coreLayoutFakeData(map[string]any{
			"ActiveTab": "parts", "ActiveDetailTab": "edit", "IsNew": true,
			"Part": models.Part{}, "Categories": []models.Category{},
		}))
	if !strings.Contains(out, "Create Part") {
		t.Fatal("New Part form did not render")
	}
	for _, unwanted := range []string{"openNewPartModal", "newPartModal", "Back to Parts List"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("New Part form should not contain %s", unwanted)
		}
	}
}

func TestPartDetailTabs_NewPartButton(t *testing.T) {
	tm := newPartTemplate(t, "layout:parts/part_detail.html")
	for back, data := range map[string]map[string]any{
		"Back to Parts List": {},
		"Back to PO 1":       {"NavBackURL": "/po/1", "NavBackLabel": "PO 1"},
	} {
		data["Part"] = models.Part{ID: 7}
		data["ActiveDetailTab"] = "summary"
		out := renderToString(t, tm, "part_detail_tabs", data)
		link := strings.Index(out, back)
		button := strings.Index(out, `onclick="openNewPartModal()"`)
		tabs := strings.Index(out, `class="detail-tabs"`)
		if link < 0 || button < link || tabs < button {
			t.Errorf("%s: want back link, then New Part, then tabs; got %d, %d, %d", back, link, button, tabs)
		}
	}
}

func TestPartDetailPage_NewPartModal(t *testing.T) {
	assertOneNewPartModal(t, renderUnitPage(t, "layout:parts/part_units.html", "manual"))
}
