//go:build integration

package main

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	arxbase "arx/internal/config"
	arxdb "arx/internal/db"
)

// Seeding rule: seed through the handler (seedPart, seedSupplier: POST the real form) when the test is about the handler's side effects; seed by SQL (seedPartRow, seedThrowawayPart, ...) when it is only setup.

// arxDevSentinelPartID/Number/Description identify a fixed-ID row that only exists in
// the Arx test seed data (SQL/seed_test_data.sql), used to confirm ARX_TEST_DSN actually points at
// seeded test data rather than trusting the database name.
const (
	arxDevSentinelPartID          = 3005
	arxDevSentinelPartNum         = "ASM-1001"
	arxDevSentinelPartDescription = "Skyrunner Standard Drone (Serialized)"
)

// checkArxDevSentinel confirms h is connected to a database with Arx test seed
// data loaded — the database name isn't a reliable signal (it may just be
// called "arx"), so this checks content instead: a real production database
// won't have this part number under this fictional description.
func checkArxDevSentinel(ctx context.Context, h *Handler) error {
	var gotNum, gotDescription string
	err := h.queryRowContext(ctx,
		"SELECT part_number, description FROM part WHERE id = $1",
		arxDevSentinelPartID,
	).Scan(&gotNum, &gotDescription)
	if err != nil {
		return fmt.Errorf("integration tests must target a database with Arx test seed data loaded (sentinel part %d lookup failed: %v)", arxDevSentinelPartID, err)
	}
	if gotNum != arxDevSentinelPartNum || gotDescription != arxDevSentinelPartDescription {
		return fmt.Errorf("integration tests must target a database with Arx test seed data loaded (sentinel part %d = %q/%q, want %q/%q)",
			arxDevSentinelPartID, gotNum, gotDescription, arxDevSentinelPartNum, arxDevSentinelPartDescription)
	}
	return nil
}

// TestMain checks once, up front, that ARX_TEST_DSN (when set) points at a
// reachable database with Arx test seed data loaded, and aborts the whole run
// immediately if not — otherwise every one of the ~100+ tests below would
// independently redial and fail the same way via liveHandler, turning one bad
// credential into a very slow way to find that out.
func TestMain(m *testing.M) {
	dsn, err := integrationDSN()
	if err != nil {
		fmt.Fprintln(os.Stderr, "integration tests:", err)
		os.Exit(1)
	}
	if dsn != "" {
		if err := checkIntegrationTarget(dsn); err != nil {
			fmt.Fprintln(os.Stderr, "integration tests:", err)
			os.Exit(1)
		}
		// Export a config-derived DSN in-process so every test reads the same
		// target from ARX_TEST_DSN.
		os.Setenv("ARX_TEST_DSN", dsn)

		cfg := arxbase.Load("dev")
		cfg.TestMode = true

		database, err := arxdb.Connect(dsn)
		if err != nil {
			fmt.Fprintf(os.Stderr, "integration tests: db.Connect: %v\n", err)
			os.Exit(1)
		}
		h := New(database, cfg, templatesFS, nil)
		if err := h.loadTemplates(); err != nil {
			fmt.Fprintln(os.Stderr, "integration tests:", err)
			os.Exit(1)
		}
		if err := checkArxDevSentinel(context.Background(), h); err != nil {
			fmt.Fprintln(os.Stderr, "integration tests:", err)
			database.Close()
			os.Exit(1)
		}
		database.Close()
	}
	os.Exit(m.Run())
}

// liveHandler opens a real DB connection to the Arx test database and returns
// a Handler; the connection is closed by t.Cleanup when the test ends.
func liveHandler(t *testing.T) *Handler {
	t.Helper()
	dsn := os.Getenv("ARX_TEST_DSN")
	if dsn == "" {
		t.Skip("set ARX_TEST_DSN to run integration tests")
	}

	if err := checkIntegrationTarget(dsn); err != nil {
		t.Fatal(err)
	}

	cfg := arxbase.Load("dev")
	cfg.TestMode = true
	cfg.DebugMode = false // the developer's local.json may turn it on, and tests expect the plain messages (#660)

	database, err := arxdb.Connect(dsn)
	if err != nil {
		t.Fatalf("db.Connect: %v", err)
	}

	h := New(database, cfg, templatesFS, nil)
	h.update(func(s *runtimeState) { s.conn = newDBConn(database, dsn) })
	if err := h.loadTemplates(); err != nil {
		database.Close()
		t.Fatal(err)
	}

	if err := checkArxDevSentinel(context.Background(), h); err != nil {
		database.Close()
		t.Fatal(err)
	}

	h.loadPartCategories(context.Background())

	t.Cleanup(h.CloseDB)
	return h
}

// withPath sets path values on req from name/value pairs, e.g.
// withPath(req, "id", "3013", "lotID", "8306").
func withPath(req *http.Request, kv ...string) *http.Request {
	for i := 0; i+1 < len(kv); i += 2 {
		req.SetPathValue(kv[i], kv[i+1])
	}
	return req
}

// withID sets the "id" path value on req.
func withID(req *http.Request, id int) *http.Request {
	return withPath(req, "id", strconv.Itoa(id))
}

// withGroupParam sets the "group" path value — RFQCompare/RFQCompareSave key
// off "group", unlike withID's "id".
func withGroupParam(req *http.Request, group string) *http.Request {
	req.SetPathValue("group", group)
	return req
}

// withUserID sets the "userID" path value — the SettingsUsers* handlers read
// r.PathValue("userID"), unlike withID's "id" param used elsewhere in this file.
func withUserID(req *http.Request, id int) *http.Request {
	req.SetPathValue("userID", strconv.Itoa(id))
	return req
}

// postForm builds a POST request with URL-encoded form body.
func postForm(target string, vals url.Values) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(vals.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

// postMultipart builds a multipart/form-data POST request carrying vals plus,
// when fileField is non-empty, one uploaded file under that field. It calls
// ParseMultipartForm itself, mirroring what the parsePostBody middleware
// does ahead of every handler in production.
func postMultipart(t *testing.T, target string, vals url.Values, fileField, fileName string, fileBody []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, vs := range vals {
		for _, v := range vs {
			if err := mw.WriteField(k, v); err != nil {
				t.Fatalf("WriteField(%q): %v", k, err)
			}
		}
	}
	if fileField != "" {
		fw, err := mw.CreateFormFile(fileField, fileName)
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		if _, err := fw.Write(fileBody); err != nil {
			t.Fatalf("write file body: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, target, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if err := req.ParseMultipartForm(32 << 20); err != nil {
		t.Fatalf("ParseMultipartForm: %v", err)
	}
	return req
}

// multipartFile is one file part for postMultipartFiles.
type multipartFile struct {
	field, name string
	body        []byte
}

// postMultipartFiles is postMultipart with any number of file parts (#578).
func postMultipartFiles(t *testing.T, target string, vals url.Values, files []multipartFile) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, vs := range vals {
		for _, v := range vs {
			if err := mw.WriteField(k, v); err != nil {
				t.Fatalf("WriteField(%q): %v", k, err)
			}
		}
	}
	for _, f := range files {
		fw, err := mw.CreateFormFile(f.field, f.name)
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		if _, err := fw.Write(f.body); err != nil {
			t.Fatalf("write file body: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, target, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if err := req.ParseMultipartForm(32 << 20); err != nil {
		t.Fatalf("ParseMultipartForm: %v", err)
	}
	return req
}

// withUser returns req with u on the context, the same shape RequireAuth would
// inject after resolving the session.
func withUser(req *http.Request, u User) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), ctxUserKey, &u))
}

// adminCtx returns req with the seeded admin user (8001) on the context.
func adminCtx(req *http.Request) *http.Request {
	return withUser(req, User{ID: 8001, Username: "admin", IsAdmin: true})
}

// userCtxTZ returns req with a user carrying an explicit timezone on the context,
// so timezone-sensitive handlers (#847) are deterministic regardless of where the
// test process or the DB server thinks "today" is.
func userCtxTZ(req *http.Request, tz string) *http.Request {
	return withUser(req, User{ID: 8001, Username: "admin", IsAdmin: true, Timezone: tz})
}

// approverCtx injects an authorized-approver *User onto the request context,
// mirroring adminCtx above but with CanApprovePO set instead of IsAdmin.
func approverCtx(req *http.Request) *http.Request {
	return withUser(req, User{ID: 8001, Username: "admin", CanApprovePO: true})
}

// assert302 fails the test if the recorder's status is not 302, printing the body.
func assert302(t *testing.T, label string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusFound {
		t.Fatalf("%s: got status %d, want 302. body: %s", label, rec.Code, rec.Body.String())
	}
}

// assert302To is assert302 plus the redirect target.
func assert302To(t *testing.T, label string, rec *httptest.ResponseRecorder, wantLoc string) {
	t.Helper()
	assert302(t, label, rec)
	if loc := rec.Header().Get("Location"); loc != wantLoc {
		t.Errorf("%s: Location = %q, want %q", label, loc, wantLoc)
	}
}

// assertStatus fails the test if the recorder's status doesn't match want, printing the body.
func assertStatus(t *testing.T, label string, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("%s: got status %d, want %d. body: %s", label, rec.Code, want, rec.Body.String())
	}
}

// assertFloatEqual compares two floats with a small tolerance — rollupCost's
// running-total sum accumulates float64 rounding error (e.g. 27.229999999999997
// instead of 27.23) that an exact != comparison would wrongly flag as a bug.
func assertFloatEqual(t *testing.T, label string, got, want float64) {
	t.Helper()
	const epsilon = 0.0001
	diff := got - want
	if diff < 0 {
		diff = -diff
	}
	if diff > epsilon {
		t.Errorf("%s: got %v, want %v", label, got, want)
	}
}

// partSeed describes one part row. Cols maps any other part column to its value
// (nil inserts SQL NULL); columns not listed take the table default.
type partSeed struct {
	Number string
	Cols   map[string]any
}

// insertPart inserts one part row (columns in sorted order) and returns its id.
func insertPart(ctx context.Context, h *Handler, p partSeed) (int, error) {
	cols := make([]string, 0, len(p.Cols))
	for c := range p.Cols {
		cols = append(cols, c)
	}
	sort.Strings(cols)
	names, holders := "part_number", "$1"
	args := []any{p.Number}
	for i, c := range cols {
		names += ", " + c
		holders += ", $" + strconv.Itoa(i+2)
		args = append(args, p.Cols[c])
	}
	var id int
	err := h.queryRowContext(ctx, "INSERT INTO part ("+names+") VALUES ("+holders+") RETURNING id", args...).Scan(&id)
	return id, err
}

// seedPartRow is insertPart that fails the test on error.
func seedPartRow(t *testing.T, h *Handler, ctx context.Context, p partSeed) int {
	t.Helper()
	id, err := insertPart(ctx, h, p)
	if err != nil {
		t.Fatalf("seed part %s: %v", p.Number, err)
	}
	return id
}

// standardPart is the common throwaway row: rev A, "Integration Test Part", release_status U, active.
func standardPart(number string) partSeed {
	return partSeed{number, map[string]any{"revision": "A", "description": "Integration Test Part", "release_status": "U", "is_active": true}}
}

// seedUser creates a throwaway non-admin user (username = prefix + a unique
// suffix) through createUser, returns its id, and deletes it when the test ends.
func seedUser(t *testing.T, h *Handler, ctx context.Context, prefix, password string) (id int) {
	t.Helper()
	username := prefix + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.createUser(ctx, username, "Integration Test User", password, false); err != nil {
		t.Fatalf("createUser: %v", err)
	}
	if err := h.queryRowContext(ctx, `SELECT id FROM users WHERE username=$1`, username).Scan(&id); err != nil {
		t.Fatalf("look up created user id: %v", err)
	}
	t.Cleanup(func() { _, _ = h.execContext(ctx, `DELETE FROM users WHERE id=$1`, id) })
	return id
}

// seedThrowawayPart inserts a throwaway ITEST-prefixed part row (raw SQL, no
// handler round-trip) and returns its id, its part_number, and a cleanup that
// hard-deletes it. Shared by the #809/#821 attachment tests below, which all
// need a real part row but not the full PartsCreate handler flow that
// smoke_post_test.go's seedPart drives.
func seedThrowawayPart(t *testing.T, h *Handler, ctx context.Context, issue string) (id int, partNumber string, cleanup func()) {
	t.Helper()
	partNumber = "ITEST-" + issue + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	id = seedPartRow(t, h, ctx, standardPart(partNumber))
	return id, partNumber, func() {
		_, _ = h.execContext(ctx, `DELETE FROM part WHERE id=$1`, id)
	}
}

// deletePartAttachments hard-deletes every part_attachment row of a part. It clears
// the part's primary_attachment_id first: handler-created attachments now auto-set
// the primary (#121), and part.primary_attachment_id has a plain FK to the row.
func deletePartAttachments(ctx context.Context, h *Handler, partID int) {
	_, _ = h.execContext(ctx, `UPDATE part SET primary_attachment_id=NULL WHERE id=$1`, partID)
	_, _ = h.execContext(ctx, `DELETE FROM part_attachment WHERE part_id=$1`, partID)
}

// tempDocControlRoot points h.cfg().DocControlRoot at a fresh t.TempDir() and
// returns the path, so file-writing #809/#821 attachment tests never touch
// the real doc-control tree. No restore is needed: t.TempDir() is unique per
// call and every subtest that needs a non-empty DocControlRoot calls this
// (or sets its own value, e.g. "") before relying on it.
func tempDocControlRoot(t *testing.T, h *Handler) string {
	t.Helper()
	dir := t.TempDir()
	h.cfg().DocControlRoot = dir
	return dir
}

// seedThrowawayForm creates a throwaway part + form + one data-row form_row (not
// archived), returning the ids. Shared by the ArchiveStep/SaveFormDef locked-snapshot
// tests above.
func seedThrowawayForm(t *testing.T, h *Handler, ctx context.Context, label string) (partID, formID, testID int) {
	t.Helper()
	partNumber := label + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	partID = seedPartRow(t, h, ctx, standardPart(partNumber))
	if err := h.queryRowContext(ctx,
		`INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1, '', FALSE, TRUE) RETURNING id`, partID,
	).Scan(&formID); err != nil {
		t.Fatalf("seed form: %v", err)
	}
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_row (form_id, type, parameter, archived) VALUES ($1, 0, 'Step', FALSE) RETURNING id`,
		formID,
	).Scan(&testID); err != nil {
		t.Fatalf("seed form_row: %v", err)
	}
	if _, err := h.execContext(ctx,
		`UPDATE form SET test_order=$1 WHERE id=$2`, strconv.Itoa(testID), formID); err != nil {
		t.Fatalf("set form test_order: %v", err)
	}
	return partID, formID, testID
}

// cleanupThrowawayForm deletes the rows created by seedThrowawayForm, best-effort.
func cleanupThrowawayForm(ctx context.Context, h *Handler, partID, formID, testID int) {
	smokeExec(ctx, h, `DELETE FROM form_row_history WHERE form_row_id=$1`, testID)
	smokeExec(ctx, h, `DELETE FROM form_row WHERE id=$1`, testID)
	smokeExec(ctx, h, `DELETE FROM form WHERE id=$1`, formID)
	smokeExec(ctx, h, `DELETE FROM part WHERE id=$1`, partID)
}

// seedThrowawayPO creates its own PO via POCreate rather than reusing a shared
// seeded row, and returns its id, its (purely numeric) number, and a cleanup
// that hard-deletes it plus its child rows. POFolderRoot is blanked for the
// call so POCreate's createPOFolder no-ops instead of touching real disk.
func seedThrowawayPO(t *testing.T, h *Handler, ctx context.Context) (id int, number string, cleanup func()) {
	t.Helper()

	savedRoot := h.cfg().POFolderRoot
	h.cfg().POFolderRoot = ""
	defer func() { h.cfg().POFolderRoot = savedRoot }()

	rec := httptest.NewRecorder()
	h.POCreate(rec, postForm("/pos", url.Values{
		"supplier_id": {"1001"}, // seeded supplier Acme Fasteners
	}))
	loc := rec.Header().Get("Location")
	number = strings.TrimSuffix(strings.TrimPrefix(loc, "/po/"), "?suggest_links=1")
	if number == "" || number == loc {
		t.Fatalf("could not parse PO number from Location %q", loc)
	}

	if err := h.queryRowContext(ctx,
		"SELECT ID FROM purchase_order WHERE number=$1", number,
	).Scan(&id); err != nil {
		t.Fatalf("look up created PO id: %v", err)
	}

	cleanup = func() {
		smokeExec(ctx, h, "DELETE FROM po_line WHERE po_id=$1", id)
		smokeExec(ctx, h, "DELETE FROM purchase_order_history WHERE po_id=$1", id)
		smokeExec(ctx, h, "DELETE FROM purchase_order WHERE ID=$1", id)
	}
	return id, number, cleanup
}

// seedPOLine inserts one po_line row directly for a PO created via
// seedThrowawayPO and returns its new id.
func seedPOLine(t *testing.T, h *Handler, ctx context.Context, poID, partID int, partNumber string, qty, unitCost float64) int {
	t.Helper()
	var id int
	insert := `INSERT INTO po_line (po_id, part_number_snapshot, revision_snapshot, part_id, line_number, description, qty, unit_cost, received_qty) VALUES ($1, $2, 'A', $3, 1, 'test line', $4, $5, 0) RETURNING id`
	if err := h.queryRowContext(ctx, insert, poID, partNumber, partID, qty, unitCost).Scan(&id); err != nil {
		t.Fatalf("seedPOLine: %v", err)
	}
	return id
}

// setPOStatus force-sets a PO's status/approval_status directly for test
// setup, bypassing the audited transition path.
func setPOStatus(t *testing.T, h *Handler, ctx context.Context, poID int, status, approval string) {
	t.Helper()
	if _, err := h.execContext(ctx,
		"UPDATE purchase_order SET status=$1, approval_status=$2 WHERE ID=$3",
		status, approval, poID); err != nil {
		t.Fatalf("setPOStatus: %v", err)
	}
}

// seedRFQQuote creates one RFQ quote (a purchase_order with status 'rfq') for
// the given supplier, with one line for part 3001 (RAW-1001). groupID == 0
// creates the first quote in a new group; a non-zero groupID joins that
// existing group as an additional supplier's quote. Returns the new quote's
// PO id and number.
func seedRFQQuote(t *testing.T, h *Handler, ctx context.Context, supplierID, groupID int, qty, unitCost float64) (id int, number string) {
	t.Helper()
	savedRoot := h.cfg().POFolderRoot
	h.cfg().POFolderRoot = ""
	defer func() { h.cfg().POFolderRoot = savedRoot }()

	supplierName := "Acme Fasteners"
	if supplierID == 1002 {
		supplierName = "Precision Machining Co"
	}
	vals := url.Values{
		"rfq":                         {"1"},
		"supplier_id":                 {strconv.Itoa(supplierID)},
		"supplier_name":               {supplierName},
		"new_pol[0][POLItem]":         {"1"},
		"new_pol[0][POLPNPartNumber]": {"RAW-1001"},
		"new_pol[0][POLDesc]":         {"Aluminum Stock 6061"},
		"new_pol[0][POLQty]":          {fmt.Sprintf("%g", qty)},
		"new_pol[0][POLCost]":         {fmt.Sprintf("%g", unitCost)},
		"new_pol[0][POLPNID]":         {"3001"},
	}
	if groupID != 0 {
		vals.Set("rfq_group_id", strconv.Itoa(groupID))
	}

	rec := httptest.NewRecorder()
	h.POCreate(rec, postForm("/pos", vals))
	loc := rec.Header().Get("Location")
	number = strings.TrimSuffix(strings.TrimPrefix(loc, "/po/"), "?suggest_links=1")
	if number == "" || number == loc {
		t.Fatalf("could not parse RFQ quote number from Location %q", loc)
	}
	if err := h.queryRowContext(ctx,
		"SELECT ID FROM purchase_order WHERE number=$1", number,
	).Scan(&id); err != nil {
		t.Fatalf("look up created RFQ quote id: %v", err)
	}
	// The quote links its supplier to part 3001 if it had no link; seeded links have a part number.
	t.Cleanup(func() {
		smokeExec(ctx, h, "DELETE FROM supplier_part WHERE part_id=3001 AND supplier_id=$1 AND supplier_pn IS NULL AND preference IS NULL", supplierID)
	})
	return id, number
}

// cleanupPO deletes po_line/purchase_order_history/purchase_order rows for
// the given PO id — the same cleanup seedThrowawayPO uses, exposed here for
// tests that manage several PO ids directly (RFQ groups, converted POs).
func cleanupPO(ctx context.Context, h *Handler, id int) {
	smokeExec(ctx, h, "DELETE FROM po_line WHERE po_id=$1", id)
	smokeExec(ctx, h, "DELETE FROM purchase_order_history WHERE po_id=$1", id)
	smokeExec(ctx, h, "DELETE FROM purchase_order WHERE ID=$1", id)
}

var smokeSeq int64

// smokeUniq returns a collision-free token for unique part numbers / names.
func smokeUniq(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), atomic.AddInt64(&smokeSeq, 1))
}

func smokeExec(ctx context.Context, h *Handler, query string, args ...any) {
	_, _ = h.execContext(ctx, query, args...)
}

func countRows(t *testing.T, h *Handler, ctx context.Context, table string) int {
	t.Helper()
	var n int
	if err := h.queryRowContext(ctx,
		fmt.Sprintf("SELECT COUNT(*) FROM %s", table)).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// locID parses the numeric id out of a redirect Location like "/part/42".
func locID(t *testing.T, rec *httptest.ResponseRecorder, prefix string) int {
	t.Helper()
	loc := rec.Header().Get("Location")
	id, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(loc, prefix), "/details")) // part saves land on /part/{id}/details (#378)
	if err != nil || id == 0 {
		t.Fatalf("could not parse id from Location %q (prefix %q): %v", loc, prefix, err)
	}
	return id
}

// seedPart creates a part of the given category via PartsCreate and returns its
// id plus a cleanup that hard-deletes it.
func seedPart(t *testing.T, h *Handler, ctx context.Context, category string) (int, func()) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.PartsCreate(rec, postForm("/parts", url.Values{
		"part_number":    {smokeUniq("SMOKE-PN")},
		"revision":       {"A"},
		"description":    {"smoke part"},
		"category":       {category},
		"release_status": {"U"},
		"active":         {"1"},
	}))
	id := locID(t, rec, "/part/")
	return id, func() {
		smokeExec(ctx, h, "DELETE FROM part WHERE id=$1", id)
	}
}

// seedSupplier creates a company via SuppliersCreate and returns its id plus a
// cleanup. The same row doubles as a manufacturer for MfgPartCreate.
func seedSupplier(t *testing.T, h *Handler, ctx context.Context) (int, func()) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.SuppliersCreate(rec, postForm("/suppliers", url.Values{
		"name":            {smokeUniq("SMOKE-SUP")},
		"is_active":       {"1"},
		"is_supplier":     {"1"},
		"is_manufacturer": {"1"},
	}))
	id := locID(t, rec, "/supplier/")
	return id, func() {
		smokeExec(ctx, h, "DELETE FROM company WHERE id=$1", id)
	}
}
