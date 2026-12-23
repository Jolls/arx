package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The page stamp follows the user and the database, and the cookie follows the stamp (#648).
func TestPageSession(t *testing.T) {
	h := testHandler()
	stamp := func(u *User, target string, cookie *http.Cookie) (string, []*http.Cookie) {
		req := httptest.NewRequest(http.MethodGet, "/parts", nil)
		h.session(req).Values["db_target"] = target
		if u != nil {
			req = req.WithContext(context.WithValue(req.Context(), ctxUserKey, u))
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		return h.pageSession(rec, req), rec.Result().Cookies()
	}
	first, set := stamp(&User{ID: 1}, "dev", nil)
	if first == "" || len(set) != 1 || set[0].Name != pageCookieName || set[0].Value != first || set[0].HttpOnly {
		t.Fatalf("stamp %q, cookies %v; want one readable %s cookie with the stamp", first, set, pageCookieName)
	}
	if again, more := stamp(&User{ID: 1}, "dev", set[0]); again != first || len(more) != 0 {
		t.Errorf("same user and database: stamp %q, cookies %v; want %q and none", again, more, first)
	}
	for name, c := range map[string]struct {
		id     int
		target string
	}{"other user": {2, "dev"}, "other database": {1, "prod"}} {
		if got, now := stamp(&User{ID: c.id}, c.target, set[0]); got == first || len(now) != 1 || now[0].Value != got {
			t.Errorf("%s: stamp %q, cookies %v; want a new stamp in the cookie", name, got, now)
		}
	}
	if got, now := stamp(nil, "", nil); got != "" || len(now) != 0 {
		t.Errorf("signed out: stamp %q, cookies %v; want neither", got, now)
	}
}

// A page whose stamp isn't the cookie's is blocked when it gets the focus, and can't submit.
func TestStalePageScript(t *testing.T) {
	for _, page := range []string{"templates/shared/layout.html", "templates/pos/po_print.html"} {
		requireTemplate(t, page, `data-session="{{.PageSession}}"`, "/static/shared/stale_page.js")
	}
	var got struct {
		FreshStopped, FreshShown, FocusShown, SubmitStopped, DialogStopped bool
		Shows                                                              int
	}
	runStaticJS(t, pasteJSPrelude+`
var winL = {}, dialog = null, shows = 0;
window.addEventListener = function (t, f) { winL[t] = f; };
document.body = {dataset: {session: 'aaa'}, appendChild: function (d) { dialog = d; els['stale-page'] = d; }};
document.createElement = function () { return {querySelector: function () { return {addEventListener: function () {}}; },
  showModal: function () { this.open = true; shows++; }}; };
document.cookie = 'x=1; arx-page=aaa';
function send(type, inDialog) {
  var e = {stopped: false, target: {closest: function () { return inDialog ? dialog : null; }},
    preventDefault: function () {}, stopImmediatePropagation: function () { this.stopped = true; }};
  winL[type](e); return e.stopped;
}
`, []string{"static/shared/stale_page.js"}, `
var out = {FreshStopped: send('submit') || send('click')};
winL.focus(); out.FreshShown = shows > 0;
document.cookie = 'x=1; arx-page=bbb';
winL.focus(); out.FocusShown = shows === 1;
dialog.open = false; // closed with Escape
out.SubmitStopped = ['submit', 'click', 'change', 'drop', 'paste'].every(function (t) { return send(t); }) && dialog.open;
out.DialogStopped = send('click', true);
out.Shows = shows;
process.stdout.write(JSON.stringify(out));`, &got)
	if got.FreshStopped || got.FreshShown {
		t.Errorf("current page was blocked: %+v", got)
	}
	if !got.FocusShown || !got.SubmitStopped || got.DialogStopped || got.Shows != 2 {
		t.Errorf("stale page: %+v, want it blocked on focus and again on submit, with Reload clickable", got)
	}
}
