package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// Characterization tests for #512: pin the admin gates' exact deny responses and the
// user-admin toggles' self-guard / error / cache behaviour before they are refactored
// onto requireAdmin and toggleUser.

func TestRequireAdminMiddlewares_DenyResponse(t *testing.T) {
	cases := []struct {
		name     string
		wrap     func(*Handler) func(http.Handler) http.Handler
		wantCT   string
		wantBody string
	}{
		{"RequireAdmin", func(h *Handler) func(http.Handler) http.Handler { return h.RequireAdmin },
			"text/plain; charset=utf-8", "forbidden\n"},
		{"RequireAdminJSON", func(h *Handler) func(http.Handler) http.Handler { return h.RequireAdminJSON },
			"application/json", `{"error":"Only an admin can do this."}` + "\n"},
	}
	for _, c := range cases {
		for _, u := range []*User{nil, {ID: 1}, {ID: 1, IsAdmin: true}} {
			admin := u != nil && u.IsAdmin
			req := httptest.NewRequest(http.MethodPost, "/x", nil)
			if u != nil {
				req = req.WithContext(context.WithValue(req.Context(), ctxUserKey, u))
			}
			var reached bool
			rec := httptest.NewRecorder()
			c.wrap(testHandler())(sentinel(&reached)).ServeHTTP(rec, req)
			if reached != admin {
				t.Errorf("%s user=%+v: reached = %v, want %v", c.name, u, reached, admin)
			}
			if admin {
				if ct := rec.Header().Get("Content-Type"); ct != "" {
					t.Errorf("%s admin: Content-Type = %q, want none written by middleware", c.name, ct)
				}
				continue
			}
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s user=%+v: status = %d, want 403", c.name, u, rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); ct != c.wantCT {
				t.Errorf("%s user=%+v: Content-Type = %q, want %q", c.name, u, ct, c.wantCT)
			}
			if body := rec.Body.String(); body != c.wantBody {
				t.Errorf("%s user=%+v: body = %q, want %q", c.name, u, body, c.wantBody)
			}
		}
	}
}

// TestToggleUser_Behaviour: active/admin refuse the caller's own account before any DB call;
// approve/approve-records have no self-guard; a failed flip redirects with an error and
// leaves the cached user in place (invalidateUserCache runs only after a successful flip).
func TestToggleUser_Behaviour(t *testing.T) {
	const errLoc = "/settings?tab=users&error=could+not+update+user"
	cases := []struct {
		name    string
		fn      func(*Handler) http.HandlerFunc
		selfLoc string // Location when the target is the caller (closed DB)
	}{
		{"active", func(h *Handler) http.HandlerFunc { return h.SettingsUsersToggleActive },
			"/settings?tab=users&error=cannot+deactivate+your+own+account"},
		{"approve", func(h *Handler) http.HandlerFunc { return h.SettingsUsersToggleApprove }, errLoc},
		{"approve-records", func(h *Handler) http.HandlerFunc { return h.SettingsUsersToggleApproveRecords }, errLoc},
		{"admin", func(h *Handler) http.HandlerFunc { return h.SettingsUsersToggleAdmin },
			"/settings?tab=users&error=cannot+remove+your+own+admin+rights"},
	}
	caller := &User{ID: 5, IsAdmin: true}
	for _, c := range cases {
		for _, target := range []int{5, 6} {
			h := closedDBHandler()
			h.userCache[target] = &userCacheEntry{user: &User{ID: target}, expires: time.Now().Add(time.Minute)}
			req := httptest.NewRequest(http.MethodPost, "/settings/users/x/toggle", nil)
			req = req.WithContext(context.WithValue(req.Context(), ctxUserKey, caller))
			req.SetPathValue("userID", strconv.Itoa(target))
			rec := httptest.NewRecorder()
			c.fn(h)(rec, req)
			want := errLoc
			if target == caller.ID {
				want = c.selfLoc
			}
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
				t.Errorf("%s target=%d: %d %q, want 303 %q", c.name, target, rec.Code, rec.Header().Get("Location"), want)
			}
			if _, ok := h.userCache[target]; !ok {
				t.Errorf("%s target=%d: cache entry evicted on a refused/failed toggle", c.name, target)
			}
		}
	}
}
