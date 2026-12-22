package main

import "testing"

// The "What's new" banner starts hidden and whats-new.js decides whether to show it (#582).
func TestWhatsNewBanner(t *testing.T) {
	requireTemplate(t, "templates/shared/layout.html", `data-whats-new="{{.AppVersion}}"`, `src="/static/shared/whats-new.js?v={{.AppVersion}}"`)
	requireTemplate(t, "templates/settings/whats_new.html", `data-whats-new-page`)

	var got map[string]struct {
		Hidden bool
		Seen   string
	}
	runStaticJS(t, `
function load(version, seen, onPage, dismiss) {
  var hidden = true, click, store = {whats_new_seen: seen};
  var banner = {dataset: {whatsNew: version},
    classList: {add: function () { hidden = true; }, remove: function () { hidden = false; }},
    querySelector: function () { return {addEventListener: function (_, f) { click = f; }}; }};
  globalThis.localStorage = {getItem: function (k) { return store[k]; }, setItem: function (k, v) { store[k] = v; }};
  globalThis.document = {querySelector: function (s) { return s === '[data-whats-new]' ? banner : onPage ? {} : null; }};
  whatsNew();
  if (dismiss) click();
  return {Hidden: hidden, Seen: store.whats_new_seen || ''};
}
function whatsNew() {`+readStatic(t, "static/shared/whats-new.js")+`}`, nil, `
process.stdout.write(JSON.stringify({
  first: load('2', undefined), upgraded: load('2', '1'), seen: load('2', '2'),
  dismissed: load('2', '1', false, true), page: load('2', '1', true)}));`, &got)
	for name, want := range map[string]struct {
		hidden bool
		seen   string
	}{
		"first": {false, ""}, "upgraded": {false, "1"}, "seen": {true, "2"},
		"dismissed": {true, "2"}, "page": {true, "2"},
	} {
		if g := got[name]; g.Hidden != want.hidden || g.Seen != want.seen {
			t.Errorf("%s: hidden=%v seen=%q, want hidden=%v seen=%q", name, g.Hidden, g.Seen, want.hidden, want.seen)
		}
	}
}
