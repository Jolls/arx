package main

import "testing"

// TestSupplierEditScriptHooks pins the ids and attributes the vendor edit page script reads (#571).
func TestSupplierEditScriptHooks(t *testing.T) {
	requireTemplate(t, "templates/suppliers/supplier_edit.html", `id="default_contact"`, `data-phone="{{.Phone1}}"`,
		`data-email="{{.Email}}"`, `data-city="{{.City}}"`, `id="contact-details" style="display:none;"`,
		`id="cd-phone"`, `id="cd-email"`, `id="cd-city"`)
}

// The vendor edit page opts in to its script by data-default-contact (#571).
func TestSupplierEditPageHooks(t *testing.T) {
	requireTemplate(t, "templates/suppliers/supplier_edit.html", `name="default_contact" class="form-select" data-default-contact>`,
		`<script src="/static/suppliers/default_contact.js?v={{.AppVersion}}"></script>`)
}

// The default contact details panel fills on load and on change, and hides on "None" (#571).
func TestSupplierDefaultContactScript(t *testing.T) {
	type panel struct{ Display, Phone, Email, City string }
	var got struct{ Loaded, Blank, None, Other, Again panel }
	runStaticJS(t, partsJSPrelude, []string{"static/suppliers/default_contact.js"}, `
var box = fakeEl('contact-details', {style: {display: 'none'}});
var phone = fakeEl('cd-phone'), email = fakeEl('cd-email'), city = fakeEl('cd-city');
var sel = {selectedIndex: 1, options: [{value: '', dataset: {}},
  {value: '2001', dataset: {phone: '555-0101', email: 'a@example.test', city: 'Dayton'}},
  {value: '2002', dataset: {phone: '', email: '', city: ''}}]};
sel.closest = function (s) { return s === '[data-default-contact]' ? sel : null; };
document.querySelector = function (s) { return s === '[data-default-contact]' ? sel : null; };
function snap() { return {Display: box.style.display, Phone: phone.textContent, Email: email.textContent, City: city.textContent}; }
function pick(i) { sel.selectedIndex = i; fire('change', ev(sel)); return snap(); }
fire('DOMContentLoaded');
var out = {Loaded: snap()};
out.Blank = pick(2);
out.None = pick(0);
fire('change', ev({closest: function () { return null; }}));
out.Other = snap();
out.Again = pick(1);
process.stdout.write(JSON.stringify(out));`, &got)

	full := panel{"", "555-0101", "a@example.test", "Dayton"}
	if got.Loaded != full || got.Again != full {
		t.Errorf("filled panel: on load %+v, after reselect %+v", got.Loaded, got.Again)
	}
	if got.Blank != (panel{"", "—", "—", "—"}) {
		t.Errorf("blank fields: %+v", got.Blank)
	}
	if got.None.Display != "none" || got.Other.Display != "none" {
		t.Errorf("no contact: %+v, after an unrelated change %+v", got.None, got.Other)
	}
}
