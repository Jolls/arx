package main

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	arxbase "arx/internal/config"
	"arx/internal/usererr"
)

// A driver error reaches the log but neither a page nor a JSON response, except in debug mode (#626).
func TestDriverErrorHiddenFromUser(t *testing.T) {
	db, err := sql.Open("failing-driver", "")
	if err != nil {
		t.Fatal(err)
	}
	h := New(db, &arxbase.Config{SessionSecret: "test-secret"}, templatesFS, nil)
	if err := h.loadTemplates(); err != nil {
		t.Fatal(err)
	}
	const detail = "unable to open tcp connection with host 'sql-prod.internal:1433'"

	for _, c := range []struct {
		name string
		fn   http.HandlerFunc
		code int
		json bool
		msg  string
	}{
		{"page", h.ContactEdit, http.StatusOK, false, "Error loading contact: "},
		{"JSON", h.APISupplierContacts, http.StatusInternalServerError, true, "Error loading contacts: "},
	} {
		for _, debug := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/debug=%v", c.name, debug), func(t *testing.T) {
				h.cfg().DebugMode = debug
				logs := captureLog(t)
				req := httptest.NewRequest(http.MethodGet, "/x", nil)
				req.SetPathValue("id", "1")
				rec := httptest.NewRecorder()
				c.fn(rec, req)

				got := html.UnescapeString(rec.Body.String())
				if c.json {
					var body map[string]string
					if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
						t.Fatalf("not JSON: %v", err)
					}
					got = body["error"]
				}
				want, hidden := c.msg+reasonUnknown, "sql-prod.internal"
				if debug {
					want, hidden = c.msg+detail, reasonUnknown
				}
				if rec.Code != c.code || !strings.Contains(got, want) || strings.Contains(got, hidden) {
					t.Errorf("status %d, want %d with %q and without %q; got %q", rec.Code, c.code, want, hidden, got)
				}
				if !strings.Contains(logs.String(), c.msg+detail) {
					t.Errorf("log misses %q: %s", c.msg+detail, logs.String())
				}
			})
		}
	}
}

// Text written for the user is shown unchanged and not logged as a failure.
func TestValidationMessageUnchanged(t *testing.T) {
	h := attachHandler("", "")
	for _, c := range []struct {
		err  error
		want string
	}{
		{badRequest("Enter a positive build quantity."), "Enter a positive build quantity."},
		{loadErr("part", sql.ErrNoRows), "Part not found"},
		{serverErr("Error recording build", usererr.Errorf("selected lot is not an active lot of component %s", "P-1")),
			"Error recording build: selected lot is not an active lot of component P-1"},
		{serverErr("Error creating RFQs", serverErr("Error copying file", usererr.Errorf("invalid file name %q", ".."))),
			`Error creating RFQs: Error copying file: invalid file name ".."`},
	} {
		logs := captureLog(t)
		if got := h.userText(c.err); got != c.want || logs.Len() != 0 {
			t.Errorf("userText = %q (logged %q), want %q", got, logs, c.want)
		}
	}
}

func TestPlainReason(t *testing.T) {
	_, statErr := os.Stat(filepath.Join(t.TempDir(), "missing"))
	pg := func(code, constraint, msg string) error {
		return &pgconn.PgError{Code: code, ConstraintName: constraint, Message: msg}
	}
	for _, c := range []struct {
		err  error
		want string
	}{
		{pg("23505", "uq_purchase_order_number", ""), "that PO number is already in use"},
		{pg("23505", "uq_new_one", ""), "that value is already in use"},
		{pg("23503", "fk_x", `update or delete on table "part" violates foreign key constraint "fk_x" on table "bom"`), "it is still in use elsewhere"},
		{pg("23503", "fk_x", `insert or update on table "bom" violates foreign key constraint "fk_x"`), "it refers to something that no longer exists"},
		{pg("40P01", "", ""), "someone else was saving at the same time, please try again"},
		{pg("08006", "", ""), reasonDBDown},
		{pg("42703", "", `column "x" does not exist`), reasonUnknown},
		{fmt.Errorf("query: %w", driver.ErrBadConn), reasonDBDown},
		{statErr, "the file or folder was not found"},
		{http.ErrMissingFile, "no file was chosen"},
		{&usererr.Error{Msg: "DigiKey lookup failed", Err: errors.New("dial tcp 10.0.0.1:443")}, "DigiKey lookup failed"},
	} {
		if got, internal := splitErr(c.err); got != c.want || !internal {
			t.Errorf("splitErr(%v) = %q, %v; want %q, true", c.err, got, internal, c.want)
		}
	}
}

func TestStepErr(t *testing.T) {
	boom := errors.New("boom")
	if err := stepErr(nil); err != nil {
		t.Errorf("nil: got %v", err)
	}
	var se *statusErr
	if err := stepErr(fmt.Errorf("adding PO line: %w", boom)); !errors.As(err, &se) || se.Msg != "Error adding PO line" || !errors.Is(se.Err, boom) {
		t.Errorf("got %#v, want the step as Msg and boom as Err", err)
	}
}

// A signed-in user who can't edit the connection sees that a config file failed to load, not its path.
func TestSettings_LoadWarningsHidePathFromNonAdmin(t *testing.T) {
	h := isolatedSettingsHandler(t, &arxbase.Config{LocalLoadError: "open C:/secret/local.json: denied"})
	db, err := sql.Open("failing-driver", "")
	if err != nil {
		t.Fatal(err)
	}
	h.update(func(s *runtimeState) { s.conn = &dbConn{db: db} })
	req := httptest.NewRequest(http.MethodGet, "/settings", nil)
	if data := h.settingsData(httptest.NewRecorder(), req, nil); data["LocalLoadError"] != "it could not be read (details in the server log)" || data["SecretsLoadError"] != "" {
		t.Errorf("LocalLoadError = %q, SecretsLoadError = %q", data["LocalLoadError"], data["SecretsLoadError"])
	}
}

// rawErrText matches raw error text put into a message or response. Show it with userErr or userText,
// which log the detail instead (#626).
var rawErrText = regexp.MustCompile(`\+ *[\w.]+\.Error\(\)|(renderError|writeJSONError)\(.*\.Error\(\)|"Error": *[\w.]+\.Error\(\)`)

func TestNoRawErrorTextInResponses(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no Go files found (err %v)", err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "errors.go" { // statusErr.Error itself
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if rawErrText.MatchString(line) && !strings.Contains(line, "panic(") {
				t.Errorf("%s:%d: raw error text; use h.userErr or h.userText: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}
