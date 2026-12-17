//go:build integration

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"golang.org/x/crypto/bcrypt"

	arxbase "arx/internal/config"
	arxdb "arx/internal/db"
	"arx/internal/inventory"
	"arx/internal/parts"
	"arx/internal/records"
	"arx/internal/reports"
	"arx/internal/urlutil"
)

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
// a Handler plus a cleanup function that removes any rows created during the
// test.
func liveHandler(t *testing.T) (*Handler, func()) {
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

	cleanup := func() {
		h.CloseDB()
	}
	return h, cleanup
}

// withID sets the "id" path value on req.
func withID(req *http.Request, id int) *http.Request {
	req.SetPathValue("id", strconv.Itoa(id))
	return req
}

// withIDAndAttID sets the "id" and "attID" path values.
func withIDAndAttID(req *http.Request, id, attID int) *http.Request {
	req.SetPathValue("id", strconv.Itoa(id))
	req.SetPathValue("attID", strconv.Itoa(attID))
	return req
}

// withIDAndTestID sets the "id" and "testID" path values (used by ArchiveStep's
// POST /forms/{id}/tests/{testID}/archive route).
func withIDAndTestID(req *http.Request, id, testID int) *http.Request {
	req.SetPathValue("id", strconv.Itoa(id))
	req.SetPathValue("testID", strconv.Itoa(testID))
	return req
}

// withIDAndLotID sets the "id" and "lotID" path values.
func withIDAndLotID(req *http.Request, id, lotID int) *http.Request {
	req.SetPathValue("id", strconv.Itoa(id))
	req.SetPathValue("lotID", strconv.Itoa(lotID))
	return req
}

// withIDAndUnitID sets the "id" and "unitID" path values.
func withIDAndUnitID(req *http.Request, id, unitID int) *http.Request {
	req.SetPathValue("id", strconv.Itoa(id))
	req.SetPathValue("unitID", strconv.Itoa(unitID))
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
// ParseMultipartForm itself, mirroring what the RequireCsrfOnPost middleware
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

// assert302 fails the test if the recorder's status is not 302, printing the body.
func assert302(t *testing.T, label string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusFound {
		t.Fatalf("%s: got status %d, want 302. body: %s", label, rec.Code, rec.Body.String())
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

// seedCyclePair inserts a throwaway two-part BOM cycle (A's BOM contains B, B's
// BOM contains A) — a scenario the static seed data deliberately doesn't have —
// and returns both part IDs plus a cleanup func that deletes the bom and part
// rows. Shared by tests that need to prove path-scoped cycle detection actually
// trips instead of recursing forever.
func seedCyclePair(t *testing.T, h *Handler, ctx context.Context) (idA, idB int, cleanup func()) {
	t.Helper()
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)

	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number) VALUES ($1) RETURNING id`,
		"ITEST-CYCLE-A-"+suffix).Scan(&idA); err != nil {
		t.Fatalf("seed part A: %v", err)
	}
	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number) VALUES ($1) RETURNING id`,
		"ITEST-CYCLE-B-"+suffix).Scan(&idB); err != nil {
		t.Fatalf("seed part B: %v", err)
	}
	cleanup = func() {
		_, _ = h.execContext(ctx, `DELETE FROM bom WHERE parent_part_id IN ($1,$2)`, idA, idB)
		_, _ = h.execContext(ctx, `DELETE FROM part WHERE id IN ($1,$2)`, idA, idB)
	}

	if _, err := h.execContext(ctx,
		`INSERT INTO bom (parent_part_id, component_part_id, qty) VALUES ($1,$2,1)`, idA, idB); err != nil {
		cleanup()
		t.Fatalf("seed bom A->B: %v", err)
	}
	if _, err := h.execContext(ctx,
		`INSERT INTO bom (parent_part_id, component_part_id, qty) VALUES ($1,$2,1)`, idB, idA); err != nil {
		cleanup()
		t.Fatalf("seed bom B->A: %v", err)
	}
	return idA, idB, cleanup
}

// TestIntegration_PartLifecycle exercises the full part + attachment round-trip
// against the ArxDev database:
//
//  1. Create a part (identity INSERT with RETURNING id)
//  2. Update the part description
//  3. Add an attachment (triggers trg_FIL_part_count → PN.AttachmentCount = 1)
//  4. Soft-delete the attachment (trigger → PN.AttachmentCount = 0)
//  5. Hard-delete the test rows (cleanup)
func TestIntegration_PartLifecycle(t *testing.T) {
	h, baseCleanup := liveHandler(t)
	defer baseCleanup()

	ctx := context.Background()
	partNumber := "ITEST-" + strconv.FormatInt(time.Now().UnixNano(), 10)

	// ── 1. Create ─────────────────────────────────────────────────────────────
	createVals := url.Values{
		"part_number":    {partNumber},
		"revision":       {"A"},
		"description":    {"Integration Test Part"},
		"release_status": {"U"},
		"active":         {"1"},
	}
	rec := httptest.NewRecorder()
	h.PartsCreate(rec, postForm("/parts", createVals))
	assert302(t, "PartsCreate", rec)

	// Parse the new PNID from the redirect Location: /part/{id}/details
	loc := rec.Header().Get("Location")
	pnIDStr := strings.TrimSuffix(strings.TrimPrefix(loc, "/part/"), "/details")
	pnID, err := strconv.Atoi(pnIDStr)
	if err != nil || pnID == 0 {
		t.Fatalf("PartsCreate: could not parse PNID from Location %q: %v", loc, err)
	}

	// Register cleanup — hard-delete FIL rows then the PN row.
	defer func() {
		deletePartAttachments(ctx, h, pnID)
		_, _ = h.execContext(ctx,
			`DELETE FROM part WHERE id=$1`, pnID)
	}()

	// ── 2. Update ─────────────────────────────────────────────────────────────
	newDescription := "Updated Integration Test Part"
	updateVals := url.Values{
		"part_number":    {partNumber},
		"description":    {newDescription},
		"release_status": {"U"},
		"active":         {"1"},
	}
	rec = httptest.NewRecorder()
	h.PartUpdate(rec, withID(postForm(fmt.Sprintf("/part/%d", pnID), updateVals), pnID))
	assert302(t, "PartUpdate", rec)

	var gotDescription string
	err = h.queryRowContext(ctx,
		`SELECT description FROM part WHERE id=$1`, pnID,
	).Scan(&gotDescription)
	if err != nil {
		t.Fatalf("SELECT description after PartUpdate: %v", err)
	}
	if gotDescription != newDescription {
		t.Errorf("PartUpdate: description = %q, want %q", gotDescription, newDescription)
	}

	// ── 3. Attachment create + trigger check ───────────────────────────────────
	attVals := url.Values{
		"FILFileName": {"http://example.test/itest"},
		"FILPNRev":    {"A"},
		"category":    {"integration-test-category"},
	}
	rec = httptest.NewRecorder()
	h.PartAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/part/%d/attachments", pnID), attVals), pnID))
	assert302(t, "PartAttachmentCreate", rec)

	var filLinks int
	err = h.queryRowContext(ctx,
		`SELECT attachment_count FROM part WHERE id=$1`, pnID,
	).Scan(&filLinks)
	if err != nil {
		t.Fatalf("SELECT AttachmentCount after attach create: %v", err)
	}
	if filLinks != 1 {
		t.Errorf("AttachmentCount after attach create = %d, want 1", filLinks)
	}

	// Capture the new ID for the delete step.
	var filID int
	err = h.queryRowContext(ctx,
		`SELECT MAX(id) FROM part_attachment WHERE part_id=$1`, pnID,
	).Scan(&filID)
	if err != nil || filID == 0 {
		t.Fatalf("could not retrieve id after attach create: %v", err)
	}

	// Regression (#527): PartAttachmentCreate must persist the submitted
	// "category" form value, not an unrelated field.
	var attCategory string
	err = h.queryRowContext(ctx,
		`SELECT category FROM part_attachment WHERE id=$1`, filID,
	).Scan(&attCategory)
	if err != nil {
		t.Fatalf("SELECT category after attach create: %v", err)
	}
	if attCategory != "integration-test-category" {
		t.Errorf("attachment category after create = %q, want %q", attCategory, "integration-test-category")
	}

	// ── 4. Attachment soft-delete + trigger check ──────────────────────────────
	rec = httptest.NewRecorder()
	h.PartAttachmentDelete(rec, withIDAndAttID(
		postForm(fmt.Sprintf("/part/%d/attachments/%d/delete", pnID, filID), url.Values{}),
		pnID, filID,
	))
	assert302(t, "PartAttachmentDelete", rec)

	err = h.queryRowContext(ctx,
		`SELECT attachment_count FROM part WHERE id=$1`, pnID,
	).Scan(&filLinks)
	if err != nil {
		t.Fatalf("SELECT AttachmentCount after attach delete: %v", err)
	}
	if filLinks != 0 {
		t.Errorf("AttachmentCount after attach delete = %d, want 0", filLinks)
	}
}

// TestIntegration_AttachStepPassFail exercises the pf_type = "attach" pass/fail
// evaluation (#587) through the real SaveResults DB round-trip — no image file
// is ever written; a plain string standing in for a filename is posted as the
// result value, matching how the paste-image endpoint hands off to Save
// (it only writes a filename into the result_<testID> form field).
func TestIntegration_AttachStepPassFail(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	// form.part_number_id FKs part.id (#744), so the throwaway form needs a real part.
	var partID int
	partNumber := "ITEST-ASPF-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number, revision, description, release_status, is_active) VALUES ($1, 'A', 'Integration Test Part', 'U', TRUE) RETURNING id`,
		partNumber,
	).Scan(&partID); err != nil {
		t.Fatalf("seed part: %v", err)
	}

	var formID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1, '', FALSE, TRUE) RETURNING id`, partID,
	).Scan(&formID); err != nil {
		t.Fatalf("seed form: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx,
			`DELETE FROM result WHERE form_record_id IN (SELECT id FROM form_record WHERE form_id=$1)`, formID)
		_, _ = h.execContext(ctx,
			`DELETE FROM form_record WHERE form_id=$1`, formID)
		_, _ = h.execContext(ctx,
			`DELETE FROM form_row WHERE form_id=$1`, formID)
		_, _ = h.execContext(ctx,
			`DELETE FROM form WHERE id=$1`, formID)
		_, _ = h.execContext(ctx,
			`DELETE FROM part WHERE id=$1`, partID)
	}()

	var testID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_row (form_id, type, parameter, pf_type) VALUES ($1, 0, 'Screenshot/File Panel Photo', 'attach') RETURNING id`,
		formID,
	).Scan(&testID); err != nil {
		t.Fatalf("seed form_row: %v", err)
	}

	if _, err := h.execContext(ctx,
		`UPDATE form SET test_order=$1 WHERE id=$2`,
		strconv.Itoa(testID), formID); err != nil {
		t.Fatalf("set form test_order: %v", err)
	}

	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, serial_number, subject_part_number, subject_pn_description, test_order, record_type, is_locked, is_active) VALUES ($1, 'ITEST-587', '', '', $2, '', FALSE, TRUE) RETURNING id`,
		formID, strconv.Itoa(testID),
	).Scan(&recordID); err != nil {
		t.Fatalf("seed form_record: %v", err)
	}

	// ── Post a stand-in filename (no disk write) and confirm PASS ──────────────
	fakeFilename := "SN123_rID" + strconv.Itoa(recordID) + "_tID" + strconv.Itoa(testID) + "_20260101_000000.png"
	rec := httptest.NewRecorder()
	h.SaveResults(rec, withID(postForm(fmt.Sprintf("/records/%d/edit", recordID), url.Values{
		fmt.Sprintf("result_%d", testID): {fakeFilename},
	}), recordID))
	assertStatus(t, "SaveResults (attach, filled)", rec, http.StatusSeeOther)

	var result string
	var passFail sql.NullBool
	err := h.queryRowContext(ctx,
		`SELECT result, pass_fail FROM result WHERE form_record_id=$1 AND form_row_id=$2`,
		recordID, testID,
	).Scan(&result, &passFail)
	if err != nil {
		t.Fatalf("SELECT result/pass_fail after filled save: %v", err)
	}
	if result != fakeFilename {
		t.Errorf("result = %q, want %q", result, fakeFilename)
	}
	if !passFail.Valid || !passFail.Bool {
		t.Errorf("pass_fail after filled attach result = %v, want true (PASS)", passFail)
	}

	// ── Clear it and confirm MISSING (pass_fail NULL) ──────────────────────────
	rec = httptest.NewRecorder()
	h.SaveResults(rec, withID(postForm(fmt.Sprintf("/records/%d/edit", recordID), url.Values{
		fmt.Sprintf("result_%d", testID): {""},
	}), recordID))
	assertStatus(t, "SaveResults (attach, cleared)", rec, http.StatusSeeOther)

	err = h.queryRowContext(ctx,
		`SELECT result, pass_fail FROM result WHERE form_record_id=$1 AND form_row_id=$2`,
		recordID, testID,
	).Scan(&result, &passFail)
	if err != nil {
		t.Fatalf("SELECT result/pass_fail after clearing: %v", err)
	}
	if result != "" {
		t.Errorf("result after clearing = %q, want empty", result)
	}
	if passFail.Valid {
		t.Errorf("pass_fail after clearing attach result = %v, want NULL (MISSING)", passFail)
	}
}

// TestIntegration_PasteResultImageGuards exercises APIRecordPasteResultImage's
// DB-backed guard clauses (record not found, record locked) — both return
// before the handler ever touches the filesystem (no MkdirAll/write call is
// reached), so this test never writes an image file to disk.
func TestIntegration_PasteResultImageGuards(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	h.cfg().ImageRoot = t.TempDir() // non-empty so the ImageRoot-configured check passes; never written to

	// 1x1 transparent PNG, base64-encoded — small valid image_data payload.
	const tinyPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

	postPasteImage := func(recordID, testID int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost,
			fmt.Sprintf("/api/record/%d/step/%d/paste-image", recordID, testID),
			strings.NewReader(fmt.Sprintf(`{"image_data":%q}`, tinyPNG)))
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("id", strconv.Itoa(recordID))
		req.SetPathValue("tid", strconv.Itoa(testID))
		rec := httptest.NewRecorder()
		h.APIRecordPasteResultImage(rec, req)
		return rec
	}

	// ── Not found ───────────────────────────────────────────────────────────
	rec := postPasteImage(999999999, 1)
	if rec.Code != http.StatusNotFound {
		t.Errorf("paste-image on missing record: status = %d, want %d. body: %s",
			rec.Code, http.StatusNotFound, rec.Body.String())
	}

	// ── Locked record ───────────────────────────────────────────────────────
	// APIRecordPasteResultImage INNER JOINs to part via form.part_number_id, so
	// (unlike some other seeds in this file) a real part row is required here.
	var partID int
	partNumber := "ITEST-587-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number, revision, description, release_status, is_active) VALUES ($1, 'A', 'Integration Test Part', 'U', TRUE) RETURNING id`,
		partNumber,
	).Scan(&partID); err != nil {
		t.Fatalf("seed part: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx,
			`DELETE FROM part WHERE id=$1`, partID)
	}()

	var formID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1, '', FALSE, TRUE) RETURNING id`, partID,
	).Scan(&formID); err != nil {
		t.Fatalf("seed form: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx,
			`DELETE FROM form_record WHERE form_id=$1`, formID)
		_, _ = h.execContext(ctx,
			`DELETE FROM form WHERE id=$1`, formID)
	}()

	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, serial_number, subject_part_number, subject_pn_description, is_locked, is_active) VALUES ($1, 'ITEST-587-LOCKED', '', '', TRUE, TRUE) RETURNING id`, formID,
	).Scan(&recordID); err != nil {
		t.Fatalf("seed locked form_record: %v", err)
	}

	rec = postPasteImage(recordID, 1)
	if rec.Code != http.StatusConflict {
		t.Errorf("paste-image on locked record: status = %d, want %d. body: %s",
			rec.Code, http.StatusConflict, rec.Body.String())
	}
}

// TestIntegration_UpdatedAtSentinel guards against handler bugs that touch (or cascade an
// update onto) rows other than the one intended: seed_test_data.sql pins updated_at on every
// seeded row in these tables to a fixed sentinel instead of CURRENT_TIMESTAMP, so any drift here means
// something wrote to a row this test suite never asked to change.
func TestIntegration_UpdatedAtSentinel(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const sentinel = "2020-01-01T00:00:00"

	checks := []struct {
		table string
		idCol string
		ids   []int
	}{
		{"contact", "id", []int{2001, 2002, 2003, 2004, 2005}},
		{"users", "id", []int{8001, 8002}},
		{"form_row", "id", []int{6101, 6102, 6103, 6104, 6105, 6106, 6107, 6108}},
		{"form_record", "id", []int{7001, 7002, 7003, 7004, 7005}},
		{"result", "id", []int{
			7101, 7102, 7103, 7104, 7105, 7106, 7107, 7108,
			7109, 7110, 7111, 7112, 7113, 7114, 7115, 7116,
		}},
	}

	for _, c := range checks {
		for _, id := range c.ids {
			var got sql.NullTime
			err := h.queryRowContext(ctx,
				fmt.Sprintf(`SELECT updated_at FROM %s WHERE %s=$1`, c.table, c.idCol), id,
			).Scan(&got)
			if err != nil {
				t.Fatalf("SELECT updated_at FROM %s WHERE %s=%d: %v", c.table, c.idCol, id, err)
			}
			if !got.Valid || got.Time.UTC().Format("2006-01-02T15:04:05") != sentinel {
				t.Errorf("%s id %d: updated_at = %v, want sentinel %s (row was touched by something, "+
					"or ArxDev needs SQL/seed_test_data.sql re-run)",
					c.table, id, got, sentinel)
			}
		}
	}

	// app_config and named_queries key off setting_key/name, not id.
	var appConfigUpdated sql.NullTime
	if err := h.queryRowContext(ctx,
		`SELECT updated_at FROM app_config WHERE setting_key=$1`, "schema_version",
	).Scan(&appConfigUpdated); err != nil {
		t.Fatalf("SELECT updated_at FROM app_config: %v", err)
	}
	if !appConfigUpdated.Valid || appConfigUpdated.Time.UTC().Format("2006-01-02T15:04:05") != sentinel {
		t.Errorf("app_config schema_version: updated_at = %v, want sentinel %s (or ArxDev needs reseeding)",
			appConfigUpdated, sentinel)
	}

	var namedQueryUpdated sql.NullTime
	if err := h.queryRowContext(ctx,
		`SELECT updated_at FROM named_queries WHERE name=$1`, "fil_category_for_pn",
	).Scan(&namedQueryUpdated); err != nil {
		t.Fatalf("SELECT updated_at FROM named_queries: %v", err)
	}
	if !namedQueryUpdated.Valid || namedQueryUpdated.Time.UTC().Format("2006-01-02T15:04:05") != sentinel {
		t.Errorf("named_queries fil_category_for_pn: updated_at = %v, want sentinel %s (or ArxDev needs reseeding)",
			namedQueryUpdated, sentinel)
	}
}

// TestIntegration_UserPODefaults verifies userByID scans the per-user PO defaults
// columns (#463): admin (8001) is seeded with receiver 1003 + contact 2005; tester
// (8002) has none (NULL → 0). Guards the new SELECT/scan and the seed alignment.
// Read-only — no cleanup.
func TestIntegration_UserPODefaults(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	admin, err := h.userByID(ctx, 8001)
	if err != nil || admin == nil {
		t.Fatalf("userByID(8001): %v", err)
	}
	if admin.DefaultPOReceiverID != 1003 || admin.DefaultPOContactID != 2005 {
		t.Errorf("admin PO defaults = receiver %d / contact %d, want 1003 / 2005 (ArxDev may need reseeding)",
			admin.DefaultPOReceiverID, admin.DefaultPOContactID)
	}

	tester, err := h.userByID(ctx, 8002)
	if err != nil || tester == nil {
		t.Fatalf("userByID(8002): %v", err)
	}
	if tester.DefaultPOReceiverID != 0 || tester.DefaultPOContactID != 0 {
		t.Errorf("tester PO defaults = receiver %d / contact %d, want 0 / 0 (NULL columns)",
			tester.DefaultPOReceiverID, tester.DefaultPOContactID)
	}
}

// TestIntegration_ContactPOs verifies the contact→PO lookup (#597) against the
// pinned seed rows: contact 2001 (John Doe) is the supplier contact on PO 5003;
// contact 2005 (Pat Dock) is the receiver contact on both 5002 and 5003. Guards
// the role CASE and the supplier_contact_id OR receiver_contact_id predicate.
// Read-only — no cleanup.
func TestIntegration_ContactPOs(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	// Supplier-linked contact: exactly PO 5003, role "Supplier".
	sup := h.contactPOs(ctx, 2001)
	if len(sup) != 1 {
		t.Fatalf("contactPOs(2001): got %d rows, want 1 (ArxDev may need reseeding): %+v", len(sup), sup)
	}
	if sup[0].Number != "5003" || sup[0].Role != "Supplier" {
		t.Errorf("contactPOs(2001)[0]: got {Number:%q Role:%q}, want {5003 Supplier}", sup[0].Number, sup[0].Role)
	}

	// Receiver-linked contact: POs 5002 then 5003 (date_ordered DESC), both "Receiver".
	rec := h.contactPOs(ctx, 2005)
	if len(rec) != 2 {
		t.Fatalf("contactPOs(2005): got %d rows, want 2 (ArxDev may need reseeding): %+v", len(rec), rec)
	}
	wantNums := []string{"5002", "5003"}
	for i, p := range rec {
		if p.Number != wantNums[i] || p.Role != "Receiver" {
			t.Errorf("contactPOs(2005)[%d]: got {Number:%q Role:%q}, want {%s Receiver}", i, p.Number, p.Role, wantNums[i])
		}
	}
}

// TestIntegration_BuildCostConsolidation verifies the #466 qty-break build-cost
// calculation against the pinned seed BOM: part 3005 (Widget Assembly) uses screw
// 3002 directly (bom line 3901, qty 2) AND nests sub-assembly 3012 (bom line 3907,
// qty 1), which itself also directly uses screw 3002 (bom line 3908, qty 3). At a
// build qty of 300, the screw's two occurrences extend to 600 and 900 respectively
// — each individually below the 1000-pack tier (price rows 4203/4205) — but their
// consolidated demand of 1500 crosses into it. This is the entire point of
// aggregating before pricing: a per-occurrence rollup would never reach that tier.
// Read-only — buildCost does not write to the DB, so no cleanup.
func TestIntegration_BuildCostConsolidation(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	res, err := h.parts().BuildCost(ctx, 3005, d(300))
	if err != nil {
		t.Fatalf("buildCost(3005, 300): %v", err)
	}
	if res.Cycle {
		t.Fatal("buildCost(3005, 300): unexpected cycle")
	}

	byPN := map[string]parts.BuildCostLine{}
	for _, l := range res.Lines {
		byPN[l.PartNumber] = l
	}

	screw, ok := byPN["BUY-1001"]
	if !ok {
		t.Fatalf("buildCost(3005, 300): no consolidated line for BUY-1001 (ArxDev may need reseeding): %+v", res.Lines)
	}
	if !screw.QtyNeeded.Equal(d(1500)) {
		t.Errorf("BUY-1001 QtyNeeded = %v, want 1500 (600 direct + 900 via sub-assembly 3012)", screw.QtyNeeded)
	}
	if screw.Source != "price" || !screw.PackSize.Equal(d(1000)) || !screw.UnitPrice.Equal(d(0.03)) {
		t.Errorf("BUY-1001 tier = {Source:%q PackSize:%v UnitPrice:%v}, want {price 1000 0.03} — consolidated qty 1500 should cross into the 1000-pack tier",
			screw.Source, screw.PackSize, screw.UnitPrice)
	}
	if !screw.ExtCost.Equal(d(45)) {
		t.Errorf("BUY-1001 ExtCost = %v, want 45 (1500 * 0.03)", screw.ExtCost)
	}

	raw, ok := byPN["RAW-1001"]
	if !ok {
		t.Fatalf("buildCost(3005, 300): no consolidated line for RAW-1001: %+v", res.Lines)
	}
	if !raw.QtyNeeded.Equal(d(600)) || raw.Source != "price" || !raw.PackSize.Equal(d(10)) || !raw.UnitPrice.Equal(d(2.50)) {
		t.Errorf("RAW-1001 = {Qty:%v Source:%q Pack:%v Price:%v}, want {600 price 10 2.50}",
			raw.QtyNeeded, raw.Source, raw.PackSize, raw.UnitPrice)
	}

	// OPS labor (3006) has no default supplier, so it's always "missing" in this
	// mode — no current_cost fallback (decision 6b in the design plan).
	labor, ok := byPN["OPS-1001"]
	if !ok {
		t.Fatalf("buildCost(3005, 300): no consolidated line for OPS-1001: %+v", res.Lines)
	}
	if labor.Source != "missing" {
		t.Errorf("OPS-1001 Source = %q, want \"missing\" (no default supplier, no price fallback)", labor.Source)
	}
}

// TestIntegration_BuildCostBelowAllTiers exercises the "below every tier" fallback
// (decision #3 in the design plan) against the real seeded price rows, not just the
// pure pickTier unit test — proving aggregateLeafQty + buildCost actually wire the
// tier lookup correctly end to end. At a build qty of 0.001, screw 3002's
// consolidated demand (0.005) falls below its smallest tier (pack_size 1), and
// RAW-1001's demand (0.002) falls below its only tier (pack_size 10) — both must
// report "missing", not extrapolate or fall back to current_cost.
// Read-only — no cleanup.
func TestIntegration_BuildCostBelowAllTiers(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	res, err := h.parts().BuildCost(ctx, 3005, d(0.001))
	if err != nil {
		t.Fatalf("buildCost(3005, 0.001): %v", err)
	}
	if res.Cycle {
		t.Fatal("buildCost(3005, 0.001): unexpected cycle")
	}

	byPN := map[string]parts.BuildCostLine{}
	for _, l := range res.Lines {
		byPN[l.PartNumber] = l
	}

	for _, pn := range []string{"BUY-1001", "RAW-1001"} {
		line, ok := byPN[pn]
		if !ok {
			t.Fatalf("buildCost(3005, 0.001): no consolidated line for %s (ArxDev may need reseeding): %+v", pn, res.Lines)
		}
		if line.Source != "missing" {
			t.Errorf("%s Source = %q, want \"missing\" (aggregated qty %v is below every tier's pack_size)", pn, line.Source, line.QtyNeeded)
		}
		if !line.ExtCost.IsZero() {
			t.Errorf("%s ExtCost = %v, want 0 for a missing line", pn, line.ExtCost)
		}
	}
}

// TestIntegration_BuildCostCycleDetection creates a throwaway two-part cycle
// (A's BOM contains B, B's BOM contains A) — a scenario the static seed data
// deliberately doesn't have — and verifies aggregateLeafQty's path-scoped
// cycle detection actually trips instead of recursing forever.
func TestIntegration_BuildCostCycleDetection(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	idA, _, cyclesCleanup := seedCyclePair(t, h, ctx)
	defer cyclesCleanup()

	res, err := h.parts().BuildCost(ctx, idA, d(10))
	if err != nil {
		t.Fatalf("buildCost(cycle): %v", err)
	}
	if !res.Cycle {
		t.Error("buildCost(cycle): Cycle = false, want true for a self-referencing BOM")
	}
}

// TestIntegration_PartBuildCostHandler exercises the full HTTP handler (route
// param + query-string parsing + template render), not just the buildCost
// function directly — guarding against a wiring bug (e.g. wrong query key,
// template referencing a renamed field) that a function-level test can't catch.
// Uses the same pinned qty=300 scenario as TestIntegration_BuildCostConsolidation.
// Read-only — no cleanup.
func TestIntegration_PartBuildCostHandler(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	get := func(qty string) (int, string) {
		req := withID(httptest.NewRequest(http.MethodGet, "/part/3005/build-cost?qty="+qty, nil), 3005)
		rec := httptest.NewRecorder()
		h.PartBuildCost(rec, req)
		return rec.Code, rec.Body.String()
	}

	code, body := get("300")
	if code != http.StatusOK {
		t.Fatalf("PartBuildCost(qty=300): status %d, want 200", code)
	}
	for _, want := range []string{"BUY-1001", "1500", "0.0300", "45.0000", "RAW-1001", "600", "1545.0000", "Missing"} {
		if !strings.Contains(body, want) {
			t.Errorf("PartBuildCost(qty=300): body missing %q", want)
		}
	}

	for _, badQty := range []string{"0", "-5", "abc", ""} {
		_, body := get(badQty)
		if !strings.Contains(body, "Invalid build quantity") {
			t.Errorf("PartBuildCost(qty=%q): expected \"Invalid build quantity\" error, got body: %s", badQty, body)
		}
	}
}

// TestIntegration_BuildCostTierShiftsWithQty verifies a *different* qty picks a
// *different* tier for the same shared screw (3002): at qty=1, its consolidated
// demand is 2+3=5 (well below the 100 tier used at qty=300 in
// TestIntegration_BuildCostConsolidation), so it must price at the 1-unit tier
// (price row 4204, $0.10) instead. Guards against a tier rule that happens to
// work for one qty but is actually hardcoded or off-by-one.
// Read-only — no cleanup.
func TestIntegration_BuildCostTierShiftsWithQty(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	res, err := h.parts().BuildCost(ctx, 3005, d(1))
	if err != nil {
		t.Fatalf("buildCost(3005, 1): %v", err)
	}
	var screw *parts.BuildCostLine
	for i := range res.Lines {
		if res.Lines[i].PartNumber == "BUY-1001" {
			screw = &res.Lines[i]
		}
	}
	if screw == nil {
		t.Fatalf("buildCost(3005, 1): no consolidated line for BUY-1001 (ArxDev may need reseeding): %+v", res.Lines)
	}
	if !screw.QtyNeeded.Equal(d(5)) {
		t.Errorf("BUY-1001 QtyNeeded at qty=1 = %v, want 5 (2 direct + 3 via sub-assembly 3012)", screw.QtyNeeded)
	}
	if screw.Source != "price" || !screw.PackSize.Equal(d(1)) || !screw.UnitPrice.Equal(d(0.10)) {
		t.Errorf("BUY-1001 tier at qty=1 = {Source:%q PackSize:%v UnitPrice:%v}, want {price 1 0.10} — qty 5 should pick the 1-unit tier, not the 100 or 1000 tier used at higher build qtys",
			screw.Source, screw.PackSize, screw.UnitPrice)
	}
}

// TestIntegration_BuildCostDoesNotWriteRollup guards the read-only design decision
// (#7 in the design plan): running the qty-break build cost must never touch
// part.last_rollup_cost / last_rollup_at, since those columns feed the BOM tab,
// CSV export, and cost reporting under a qty=1 assumption. Runs buildCost at a
// qty (300) that would produce a very different number if it were mistakenly
// written back, then asserts the columns are byte-for-byte unchanged.
func TestIntegration_BuildCostDoesNotWriteRollup(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	readRollup := func(id int) (sql.NullFloat64, sql.NullTime) {
		var cost sql.NullFloat64
		var at sql.NullTime
		if err := h.queryRowContext(ctx,
			`SELECT last_rollup_cost, last_rollup_at FROM part WHERE id=$1`, id).Scan(&cost, &at); err != nil {
			t.Fatalf("read last_rollup_cost for part %d: %v", id, err)
		}
		return cost, at
	}

	// Check both the root (3005) and the nested sub-assembly (3012) it touches —
	// a naive "write back to every visited assembly" bug (copy-pasted from
	// rollupCost/PartRollupCost) would hit both.
	beforeCost5, beforeAt5 := readRollup(3005)
	beforeCost12, beforeAt12 := readRollup(3012)

	if _, err := h.parts().BuildCost(ctx, 3005, d(300)); err != nil {
		t.Fatalf("buildCost(3005, 300): %v", err)
	}

	afterCost5, afterAt5 := readRollup(3005)
	afterCost12, afterAt12 := readRollup(3012)

	if beforeCost5 != afterCost5 || beforeAt5 != afterAt5 {
		t.Errorf("part 3005 last_rollup_cost/at changed: before {%v %v}, after {%v %v} — buildCost must be read-only",
			beforeCost5, beforeAt5, afterCost5, afterAt5)
	}
	if beforeCost12 != afterCost12 || beforeAt12 != afterAt12 {
		t.Errorf("part 3012 last_rollup_cost/at changed: before {%v %v}, after {%v %v} — buildCost must be read-only",
			beforeCost12, beforeAt12, afterCost12, afterAt12)
	}
}

// TestIntegration_RollupCostNested covers both the flat-BOM case (3012, whose
// BOM has no sub-assemblies of its own) and the nested case (3005, which
// recurses into 3012) in one test against the static seed. Also exercises
// every leaf-cost fallback path: 3002's preferred_price is the MIN across all
// active price tiers for its default supplier (rollupCost's leaf-cost query is
// not qty-tier-aware, unlike buildCost — a legacy quirk, asserted here as
// documented behavior, not fixed), 3003/3007 fall back to current_cost (no
// price rows), and 3006 (labor, no default_supplier_id) also falls back to
// current_cost.
func TestIntegration_RollupCostNested(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	res12, err := h.parts().RollupCost(ctx, 3012, map[int]bool{}, map[int]parts.RollupResult{})
	if err != nil {
		t.Fatalf("rollupCost(3012): %v", err)
	}
	if res12.Cycle {
		t.Error("rollupCost(3012): cycle = true, want false")
	}
	assertFloatEqual(t, "rollupCost(3012) cost", res12.Cost.InexactFloat64(), 9.19)

	res5, err := h.parts().RollupCost(ctx, 3005, map[int]bool{}, map[int]parts.RollupResult{})
	if err != nil {
		t.Fatalf("rollupCost(3005): %v", err)
	}
	if res5.Cycle {
		t.Error("rollupCost(3005): cycle = true, want false")
	}
	assertFloatEqual(t, "rollupCost(3005) cost", res5.Cost.InexactFloat64(), 27.23)
}

// TestIntegration_RollupCostMemoization proves a shared memo map is reused
// rather than recomputed: pre-seeding memo[3012] with a sentinel value and
// rolling up 3005 (which references 3012 via line 3907) must return the
// sentinel unchanged instead of re-querying and recomputing 3012's real cost.
func TestIntegration_RollupCostMemoization(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	memo := map[int]parts.RollupResult{3012: {Cost: d(999), Cycle: false}}
	res, err := h.parts().RollupCost(ctx, 3005, map[int]bool{}, memo)
	if err != nil {
		t.Fatalf("rollupCost(3005) with poisoned memo: %v", err)
	}
	// 0.06 (screw) + 0.48 (o-ring) + 17.50 (labor) + 999 (poisoned 3012) = 1017.04
	assertFloatEqual(t, "rollupCost(3005) with poisoned memo[3012]=999 (memo entry must be reused, not recomputed)", res.Cost.InexactFloat64(), 1017.04)
}

// TestIntegration_RollupCostCycleDetection mirrors
// TestIntegration_BuildCostCycleDetection but exercises rollupCost directly.
func TestIntegration_RollupCostCycleDetection(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	idA, _, cleanupCycle := seedCyclePair(t, h, ctx)
	defer cleanupCycle()

	res, err := h.parts().RollupCost(ctx, idA, map[int]bool{}, map[int]parts.RollupResult{})
	if err != nil {
		t.Fatalf("rollupCost(cycle): %v", err)
	}
	if !res.Cycle {
		t.Error("rollupCost(cycle): cycle = false, want true for a self-referencing BOM")
	}
}

// TestIntegration_PartRollupCostHandler exercises the full HTTP handler
// (success path): computes the rollup for 3005 and asserts it writes
// last_rollup_cost/last_rollup_at back to every visited assembly (root 3005
// AND nested sub-assembly 3012) using one shared timestamp. Mutates static
// seed data — restores both parts' original values via defer.
func TestIntegration_PartRollupCostHandler(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	readRollup := func(id int) (sql.NullFloat64, sql.NullTime) {
		var cost sql.NullFloat64
		var at sql.NullTime
		if err := h.queryRowContext(ctx,
			`SELECT last_rollup_cost, last_rollup_at FROM part WHERE id=$1`, id).Scan(&cost, &at); err != nil {
			t.Fatalf("read last_rollup_cost for part %d: %v", id, err)
		}
		return cost, at
	}

	beforeCost5, beforeAt5 := readRollup(3005)
	beforeCost12, beforeAt12 := readRollup(3012)
	defer func() {
		if _, err := h.execContext(ctx,
			`UPDATE part SET last_rollup_cost=$1, last_rollup_at=$2 WHERE id=$3`,
			beforeCost5, beforeAt5, 3005); err != nil {
			t.Errorf("restore part 3005 last_rollup_cost/at: %v", err)
		}
		if _, err := h.execContext(ctx,
			`UPDATE part SET last_rollup_cost=$1, last_rollup_at=$2 WHERE id=$3`,
			beforeCost12, beforeAt12, 3012); err != nil {
			t.Errorf("restore part 3012 last_rollup_cost/at: %v", err)
		}
	}()

	req := withID(httptest.NewRequest(http.MethodPost, "/part/3005/rollup-cost", nil), 3005)
	rec := httptest.NewRecorder()
	h.PartRollupCost(rec, req)
	assertStatus(t, "PartRollupCost(3005)", rec, http.StatusSeeOther)

	afterCost5, afterAt5 := readRollup(3005)
	afterCost12, afterAt12 := readRollup(3012)

	if !afterCost5.Valid {
		t.Error("part 3005 last_rollup_cost after = NULL, want a value")
	} else {
		assertFloatEqual(t, "part 3005 last_rollup_cost after", afterCost5.Float64, 27.23)
	}
	if !afterCost12.Valid {
		t.Error("part 3012 last_rollup_cost after = NULL, want a value")
	} else {
		assertFloatEqual(t, "part 3012 last_rollup_cost after", afterCost12.Float64, 9.19)
	}
	if !afterAt5.Valid || !afterAt12.Valid {
		t.Fatalf("last_rollup_at not set: 3005=%v 3012=%v", afterAt5, afterAt12)
	}
	if afterAt5.Time != afterAt12.Time {
		t.Errorf("last_rollup_at differs between 3005 (%v) and 3012 (%v), want a single shared timestamp", afterAt5.Time, afterAt12.Time)
	}
	if afterAt5.Time.Equal(beforeAt5.Time) {
		t.Error("last_rollup_at for 3005 did not change")
	}
}

// TestIntegration_PartRollupCostHandlerCycleDoesNotWrite verifies the handler
// rejects a cyclic BOM without writing anything — the transaction must never
// commit when rollupCost reports a cycle.
func TestIntegration_PartRollupCostHandlerCycleDoesNotWrite(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	idA, idB, cleanupCycle := seedCyclePair(t, h, ctx)
	defer cleanupCycle()

	readRollup := func(id int) sql.NullFloat64 {
		var cost sql.NullFloat64
		if err := h.queryRowContext(ctx,
			`SELECT last_rollup_cost FROM part WHERE id=$1`, id).Scan(&cost); err != nil {
			t.Fatalf("read last_rollup_cost for part %d: %v", id, err)
		}
		return cost
	}

	req := withID(httptest.NewRequest(http.MethodPost, fmt.Sprintf("/part/%d/rollup-cost", idA), nil), idA)
	rec := httptest.NewRecorder()
	h.PartRollupCost(rec, req)

	if !strings.Contains(rec.Body.String(), "BOM contains a cycle") {
		t.Errorf("PartRollupCost(cycle): body = %q, want it to mention \"BOM contains a cycle\"", rec.Body.String())
	}

	if costA := readRollup(idA); costA.Valid {
		t.Errorf("part %d last_rollup_cost = %v after cycle rejection, want still NULL — transaction must not have committed", idA, costA)
	}
	if costB := readRollup(idB); costB.Valid {
		t.Errorf("part %d last_rollup_cost = %v after cycle rejection, want still NULL — transaction must not have committed", idB, costB)
	}
}

// TestIntegration_BuildCostNonAssemblyPart verifies calling build-cost on a part
// with no BOM (3004, MFG-1001, category MFG — BOM tab always applies for MFG but
// this part has zero BOM lines) returns zero consolidated lines rather than
// erroring — and that the handler renders the same "No BOM data found" message
// the BOM tab uses for the same case. (#675's category-tab gating blocks the BOM
// detail tab for BUY parts, so the part used here must be in a category where the
// BOM tab is always visible — see #689.)
func TestIntegration_BuildCostNonAssemblyPart(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	res, err := h.parts().BuildCost(ctx, 3004, d(10))
	if err != nil {
		t.Fatalf("buildCost(3004, 10): %v", err)
	}
	if len(res.Lines) != 0 {
		t.Errorf("buildCost(3004, 10): got %d lines, want 0 (3004 has no BOM)", len(res.Lines))
	}

	req := withID(httptest.NewRequest(http.MethodGet, "/part/3004/build-cost?qty=10", nil), 3004)
	rec := httptest.NewRecorder()
	h.PartBuildCost(rec, req)
	if !strings.Contains(rec.Body.String(), "No BOM data found") {
		t.Error("PartBuildCost(3004): expected \"No BOM data found\" message for a non-assembly part")
	}
}

// TestIntegration_BuildCostUIWiring is a lightweight content check on the two
// pieces of this feature a server-side Go test cannot otherwise observe: the
// spinner hookup and the clipboard-copy button. It doesn't prove the browser
// actually shows a spinner or writes to the OS clipboard (that needs a human /
// browser automation — see #514's resolution, which deliberately chose not to
// stand up browser automation for this project) — it only guards against the
// markup/script wiring silently breaking (e.g. a renamed function, a missing
// button id) between here and the next manual check.
func TestIntegration_BuildCostUIWiring(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	// BOM edit page: the qty form must call runBuildCost(this) on submit (spinner).
	editReq := withID(httptest.NewRequest(http.MethodGet, "/part/3005/bom/edit", nil), 3005)
	editRec := httptest.NewRecorder()
	h.PartBOMEdit(editRec, editReq)
	editBody := editRec.Body.String()
	for _, want := range []string{"Cost to Build", `onsubmit="runBuildCost(this)"`, "function runBuildCost"} {
		if !strings.Contains(editBody, want) {
			t.Errorf("PartBOMEdit: body missing %q", want)
		}
	}

	// BOM tab: Export CSV must live in the Expand/Collapse/Columns button row, not
	// the top back-button row (moved there because it exports this table).
	bomReq := withID(httptest.NewRequest(http.MethodGet, "/part/3005/bom", nil), 3005)
	bomRec := httptest.NewRecorder()
	h.PartBOM(bomRec, bomReq)
	bomBody := bomRec.Body.String()
	exportIdx := strings.Index(bomBody, "Export CSV")
	expandIdx := strings.Index(bomBody, "Expand All")
	backIdx := strings.Index(bomBody, "Back to")
	if exportIdx == -1 || expandIdx == -1 || backIdx == -1 {
		t.Fatalf("PartBOM: missing expected markers (export=%d expand=%d back=%d)", exportIdx, expandIdx, backIdx)
	}
	if !(backIdx < exportIdx && exportIdx < expandIdx) {
		t.Errorf("PartBOM: expected order Back(%d) < Export CSV(%d) < Expand All(%d) — Export CSV should sit in the table button row, after Back and before Expand All",
			backIdx, exportIdx, expandIdx)
	}

	// Build-cost results page: the copy button + TSV script must be present.
	costReq := withID(httptest.NewRequest(http.MethodGet, "/part/3005/build-cost?qty=300", nil), 3005)
	costRec := httptest.NewRecorder()
	h.PartBuildCost(costRec, costReq)
	costBody := costRec.Body.String()
	for _, want := range []string{`id="copy-build-cost"`, "Copy for Excel", "copyTableTSV("} {
		if !strings.Contains(costBody, want) {
			t.Errorf("PartBuildCost: body missing %q", want)
		}
	}
}

// simulatedRTT is the per-round-trip latency to the Azure-hosted ArxProd DB
// (CLAUDE.md latency principle, #290), used to turn a local round-trip count into
// a production-like wall-clock estimate.
const simulatedRTT = 80 * time.Millisecond

// TestIntegration_RouteRoundTrips profiles every GET route in routeBudgets (route_budget_test.go)
// against ArxDev. It logs SQL round-trip count, local timing and a simulated Azure latency
// (count x 80 ms) per route (#613, #361), and fails when a page exceeds its round-trip budget.
// Budgets are the measured count: raising one is a deliberate decision, lowering one locks in
// a win. "Round trips" means the critical path on a page that fans out (#426); the total
// queries are logged alongside, as is "hidden": connection opens, statement preparations and
// idle pings, which cost real round trips but are not queries, so they are logged, not
// budgeted (#430). TestRouteBudgetsCoverAllGETRoutes fails the build when a GET route has
// neither a row nor a documented exemption.
// Calls handlers directly with the seeded admin on the context (bypassing RequireAuth and CSRF),
// through a one-pattern mux so path values are set exactly as buildRouter sets them.
func TestIntegration_RouteRoundTrips(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	admin, err := h.userByID(context.Background(), seedAdminUserID)
	if err != nil {
		t.Fatalf("load seeded admin: %v", err)
	}

	for _, c := range routeBudgets(h) {
		start := time.Now()
		rec, st := getThroughMux(c.pattern, c.fn, c.target, admin)
		t.Logf("[PROFILE] %-28s %-44s %3d round trips (%d queries, budget %3d; hidden: %s)  local %8s  est. Azure %8s  (status %d)",
			c.name, c.target, st.count, st.queries, c.budget, st.hiddenSummary(), time.Since(start).Round(time.Millisecond),
			(time.Duration(st.count) * simulatedRTT).Round(time.Millisecond), rec.Code)

		wantStatus := c.status
		if wantStatus == 0 {
			wantStatus = http.StatusOK
		}
		if rec.Code != wantStatus {
			t.Errorf("%s: got status %d, want %d. body: %s", c.name, rec.Code, wantStatus, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), c.wantBody) {
			t.Errorf("%s: body missing expected marker %q", c.name, c.wantBody)
		}
		if st.count > c.budget {
			t.Errorf("%s: %d SQL round trips, budget %d (~%s at %s RTT) — see #361",
				c.name, st.count, c.budget, time.Duration(st.count)*simulatedRTT, simulatedRTT)
		}
	}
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

// TestIntegration_POUpdate_BlankNewLineNotSaved guards against a whitespace-only
// new PO line getting inserted: extractPolRows trims each field, so a row where
// every field is just spaces must still collapse to blank and be skipped, the
// same as a row with no input at all (#639).
func TestIntegration_POUpdate_BlankNewLineNotSaved(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx)
	defer poCleanup()

	before := countRows(t, h, ctx, fmt.Sprintf("po_line WHERE po_id=%d", poID))

	numID, err := strconv.Atoi(poNumber)
	if err != nil {
		t.Fatalf("PO number %q is not numeric: %v", poNumber, err)
	}
	rec := httptest.NewRecorder()
	h.POUpdate(rec, withID(postForm("/po/{id}", url.Values{
		"supplier_id":                 {"1001"},
		"new_pol[0][POLPNPartNumber]": {"   "},
		"new_pol[0][POLDesc]":         {"   "},
		"new_pol[0][VendorPN]":        {"   "},
		"new_pol[0][POLQty]":          {"   "},
		"new_pol[0][POLCost]":         {"   "},
	}), numID))
	assert302(t, "POUpdate blank line", rec)

	after := countRows(t, h, ctx, fmt.Sprintf("po_line WHERE po_id=%d", poID))
	if after != before {
		t.Errorf("po_line count for PO %d changed from %d to %d; whitespace-only new line should not be saved", poID, before, after)
	}
}

// TestIntegration_DashboardStaleWIPRecords verifies the Reports dashboard's
// Stale WIP Records card (#658, RPT-7) against the pinned seed data: record
// 7001 is unlocked (WIP) with created_at pinned to 2026-06-01, well past
// staleWIPThresholdDays, so it must be returned; the other seeded records are
// all locked and must not appear. Read-only — no cleanup.
func TestIntegration_DashboardStaleWIPRecords(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	items, err := h.dashboardStaleWIPRecords(ctx, 10)
	if err != nil {
		t.Fatalf("dashboardStaleWIPRecords: %v", err)
	}

	var found *dashboardStaleWIPItem
	for i := range items {
		if items[i].RecordID == 7001 {
			found = &items[i]
		}
		if items[i].RecordID != 7001 && items[i].RecordID >= 7001 && items[i].RecordID <= 7009 {
			t.Errorf("dashboardStaleWIPRecords: seeded locked record %d should not appear as stale WIP", items[i].RecordID)
		}
	}
	if found == nil {
		t.Fatalf("dashboardStaleWIPRecords: seed record 7001 not found (ArxDev may need reseeding): %+v", items)
	}
	if found.PartNumber != "FORM-1001" {
		t.Errorf("dashboardStaleWIPRecords: record 7001 PartNumber = %q, want FORM-1001 (the form's part, matching dashboardTopFailureModes/dashboardLowestYieldForms convention)", found.PartNumber)
	}
	if found.AgeDays < staleWIPThresholdDays {
		t.Errorf("dashboardStaleWIPRecords: record 7001 AgeDays = %d, want >= %d", found.AgeDays, staleWIPThresholdDays)
	}
}

// TestIntegration_DashboardPendingApprovalPOs verifies the Reports dashboard's
// POs Pending Approval card (#658, RPT-7) against the pinned seed data: PO
// 5009 sits in approval_status='pending' with a 'submitted' history event
// dated 2026-06-20, so it must be returned with a non-zero age. Read-only —
// no cleanup.
func TestIntegration_DashboardPendingApprovalPOs(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	items, err := h.dashboardPendingApprovalPOs(ctx, 10)
	if err != nil {
		t.Fatalf("dashboardPendingApprovalPOs: %v", err)
	}

	var found *dashboardPendingApprovalItem
	for i := range items {
		if items[i].Number == "5009" {
			found = &items[i]
		}
	}
	if found == nil {
		t.Fatalf("dashboardPendingApprovalPOs: seed PO 5009 not found (ArxDev may need reseeding): %+v", items)
	}
	if found.AgeDays <= 0 {
		t.Errorf("dashboardPendingApprovalPOs: PO 5009 AgeDays = %d, want > 0 (submitted 2026-06-20)", found.AgeDays)
	}
}

// TestIntegration_DashboardBelowReorderParts verifies the Reports dashboard's
// Below Reorder Point card (#273, INV-2) against the pinned seed data: part 3007
// has stock_on_hand 16 and reorder_min 25, so it must be returned. Read-only —
// no cleanup.
func TestIntegration_DashboardBelowReorderParts(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	items, err := h.reports().BelowReorderParts(ctx, 50)
	if err != nil {
		t.Fatalf("dashboardBelowReorderParts: %v", err)
	}

	var found *reports.BelowReorder
	for i := range items {
		if items[i].PartID == 3007 {
			found = &items[i]
		}
		if items[i].StockOnHand.GreaterThanOrEqual(items[i].ReorderMin) {
			t.Errorf("dashboardBelowReorderParts: part %d returned with on-hand %s >= min %s",
				items[i].PartID, items[i].StockOnHand, items[i].ReorderMin)
		}
	}
	if found == nil {
		t.Fatalf("dashboardBelowReorderParts: seed part 3007 not found (ArxDev may need reseeding): %+v", items)
	}
	if !found.StockOnHand.Equal(d(16)) || !found.ReorderMin.Equal(d(25)) {
		t.Errorf("dashboardBelowReorderParts: part 3007 = {on-hand %s, min %s}, want {16, 25} (ArxDev may need reseeding)",
			found.StockOnHand, found.ReorderMin)
	}
}

// TestIntegration_ReportsDashboard_RendersAllCards exercises ReportsDashboard's
// page-handler assembly — the actual page handler that assembles all dashboard
// cards and renders the template — which no test previously invoked, even
// though 3 of its underlying card queries are individually integration-tested
// (#816).
// TestIntegration_ReportsDashboard_RendersAllCards checks the shell (#435): every card's
// header (and the two inline counts' own header) renders on /reports itself. The eight
// slower cards' data now comes from their own fragment endpoints instead — see
// TestIntegration_ReportsDashboard_CardFragments.
func TestIntegration_ReportsDashboard_RendersAllCards(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := httptest.NewRecorder()
	h.ReportsDashboard(rec, httptest.NewRequest(http.MethodGet, "/reports", nil))

	assertStatus(t, "ReportsDashboard", rec, http.StatusOK)
	body := rec.Body.String()
	for _, want := range []string{
		"Open POs",
		"POs Received This Month",
		"Recent Activity",
		"Top Failing Steps",
		"Lowest Yield Forms",
		"Stale WIP Records",
		"POs Pending Approval",
		"Below Reorder Point",
		"Recent Lots",
		"Recent Builds",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("ReportsDashboard: body missing %q", want)
		}
	}
}

// TestIntegration_ReportsDashboard_CardFragments checks the eight lazy-loaded card
// endpoints (#435) each render their own data, which TestIntegration_ReportsDashboard_RendersAllCards
// no longer sees on /reports itself now that these cards are deferred.
func TestIntegration_ReportsDashboard_CardFragments(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	for _, c := range []struct {
		name string
		fn   func(http.ResponseWriter, *http.Request)
		want string
	}{
		{"recent-lots", h.ReportsDashboardRecentLots, "/part/3013/lots/8306"},
		{"recent-builds", h.ReportsDashboardRecentBuilds, "/popout/build/8203"},
	} {
		rec := httptest.NewRecorder()
		c.fn(rec, httptest.NewRequest(http.MethodGet, "/api/reports/dashboard/"+c.name, nil))
		assertStatus(t, "ReportsDashboard "+c.name, rec, http.StatusOK)
		if body := rec.Body.String(); !strings.Contains(body, c.want) {
			t.Errorf("ReportsDashboard %s: body missing %q", c.name, c.want)
		}
	}
}

// TestIntegration_TestDefinitionHistoryAudit exercises the audit path end to end:
// setting the arx.username session GUC lets the trg_form_row_history trigger
// read the acting user, so an UPDATE to a form_row row produces a snapshot
// attributed to that user. It drives the set_config + UPDATE through the tx
// wrapper (the same beginTx → setAuditUser → UPDATE order SaveFormDef/ArchiveStep
// use).
func TestIntegration_TestDefinitionHistoryAudit(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	// Seed a throwaway form + one step to mutate.
	// form.part_number_id FKs part.id (#744), so the throwaway form needs a real part.
	var partID int
	partNumber := "ITEST-TDHA-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number, revision, description, release_status, is_active) VALUES ($1, 'A', 'Integration Test Part', 'U', TRUE) RETURNING id`,
		partNumber,
	).Scan(&partID); err != nil {
		t.Fatalf("seed part: %v", err)
	}

	var formID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1, '', FALSE, TRUE) RETURNING id`, partID,
	).Scan(&formID); err != nil {
		t.Fatalf("seed form: %v", err)
	}
	var testID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_row (form_id, type, parameter) VALUES ($1, 0, 'Audit Seed') RETURNING id`,
		formID,
	).Scan(&testID); err != nil {
		t.Fatalf("seed form_row: %v", err)
	}
	defer func() {
		smokeExec(ctx, h, `DELETE FROM form_row_history WHERE form_row_id=$1`, testID)
		smokeExec(ctx, h, `DELETE FROM form_row WHERE id=$1`, testID)
		smokeExec(ctx, h, `DELETE FROM form WHERE id=$1`, formID)
		smokeExec(ctx, h, `DELETE FROM part WHERE id=$1`, partID)
	}()

	// Set the acting user, then UPDATE the step — both inside one tx, so the
	// trigger sees the user and fires. Mirrors SaveFormDef/ArchiveStep exactly.
	const actor = "itest-auditor"
	tx, err := h.beginTx(ctx)
	if err != nil {
		t.Fatalf("beginTx: %v", err)
	}
	if _, err := tx.ExecContext(ctx, "SELECT set_config('arx.username', $1, true)", actor); err != nil {
		tx.Rollback()
		t.Fatalf("SetAuditUser exec: %v", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE form_row SET parameter=$1 WHERE id=$2`, "Audit Changed", testID); err != nil {
		tx.Rollback()
		t.Fatalf("update step: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	// Exactly one snapshot row, holding the PRE-update value and attributed to actor.
	var count int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM form_row_history WHERE form_row_id=$1`, testID,
	).Scan(&count); err != nil {
		t.Fatalf("count history: %v", err)
	}
	if count != 1 {
		t.Fatalf("history rows for test %d = %d, want 1 (trigger should fire once per UPDATE)", testID, count)
	}

	var changedBy, snapParam string
	if err := h.queryRowContext(ctx,
		`SELECT changed_by, parameter FROM form_row_history WHERE form_row_id=$1`, testID,
	).Scan(&changedBy, &snapParam); err != nil {
		t.Fatalf("select history: %v", err)
	}
	if changedBy != actor {
		t.Errorf("history changed_by = %q, want %q (SetAuditUser → trigger attribution)", changedBy, actor)
	}
	if snapParam != "Audit Seed" {
		t.Errorf("history parameter = %q, want pre-update value %q", snapParam, "Audit Seed")
	}
}

// TestIntegration_BuildConsumesOnlyStockedComponents drives PartBuildCreate for
// the seeded ASM part 3005 and verifies the #675 consume/produce rules against a
// live DB: the build posts an inventory 'issue' for each inventory-tracked BOM
// component (screws 3002, o-ring 3003, sub-assembly 3012), SKIPS the non-stocked
// OPS labor line (3006), and posts a single 'receipt' for the output part — with
// part.stock_on_hand reflecting both sides. Cleans up every row it writes and
// recomputes the affected parts' cached balances from the ledger.
func TestIntegration_BuildConsumesOnlyStockedComponents(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const outputPart = 3005
	const buildQty = 3.0

	stockOf := func(id int) float64 {
		var s float64
		if err := h.queryRowContext(ctx,
			`SELECT stock_on_hand FROM part WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatalf("read stock_on_hand for %d: %v", id, err)
		}
		return s
	}
	before3005 := stockOf(outputPart)
	before3002 := stockOf(3002)
	before3006 := stockOf(3006)

	// Registered before the write so a mid-test failure still cleans up. buildID is
	// filled in after the POST; 0 means no build was created (nothing to undo).
	var buildID int
	defer func() {
		if buildID == 0 {
			return
		}
		note := fmt.Sprintf("Build #%d", buildID)
		_, _ = h.execContext(ctx, `DELETE FROM inventory_transaction WHERE note = $1`, note)
		_, _ = h.execContext(ctx, `DELETE FROM build WHERE id = $1`, buildID)
		for _, id := range []int{3002, 3003, 3006, 3012, outputPart} {
			_, _ = h.execContext(ctx,
				`UPDATE part SET stock_on_hand = (SELECT COALESCE(SUM(qty),0) FROM inventory_transaction WHERE part_id = $1) WHERE id = $1`,
				id)
		}
	}()

	// Component 3012 is lot-tracked (seed), so building it requires a lot pick even
	// though the output 3005 is not lot-tracked — the pick is recorded on the issue
	// row. 8302 is 3012's seed lot.
	req := withID(postForm("/part/3005/build", url.Values{"qty": {"3"}, "lot[3012]": {"8302"}}), outputPart)
	rec := httptest.NewRecorder()
	h.PartBuildCreate(rec, req)
	assert302(t, "PartBuildCreate", rec)

	// The new build is the highest-id row for this part (seed row 8201 is lower).
	if err := h.queryRowContext(ctx,
		`SELECT MAX(id) FROM build WHERE part_id = $1`, outputPart).Scan(&buildID); err != nil {
		t.Fatalf("find build id: %v", err)
	}
	note := fmt.Sprintf("Build #%d", buildID)

	// Collect the ledger rows this build posted, keyed by part.
	rows, err := h.queryContext(ctx,
		`SELECT part_id, txn_type, qty FROM inventory_transaction WHERE note = $1`, note)
	if err != nil {
		t.Fatalf("query build ledger rows: %v", err)
	}
	type txn struct {
		typ string
		qty float64
	}
	got := map[int]txn{}
	for rows.Next() {
		var pid int
		var tt string
		var q float64
		if err := rows.Scan(&pid, &tt, &q); err != nil {
			rows.Close()
			t.Fatalf("scan ledger row: %v", err)
		}
		if _, dup := got[pid]; dup {
			t.Errorf("part %d has more than one ledger row for this build", pid)
		}
		got[pid] = txn{tt, q}
	}
	rows.Close()

	// Stocked components: issued at (qty per assembly × build qty), negative.
	for pid, wantQty := range map[int]float64{3002: -2 * buildQty, 3003: -4 * buildQty, 3012: -1 * buildQty} {
		g, ok := got[pid]
		if !ok {
			t.Errorf("no ledger row for stocked component %d (ArxDev may need reseeding)", pid)
			continue
		}
		if g.typ != "issue" || g.qty != wantQty {
			t.Errorf("component %d: got {%s %v}, want {issue %v}", pid, g.typ, g.qty, wantQty)
		}
	}

	// The OPS labor line (category Inventory off) must be skipped entirely.
	if g, ok := got[3006]; ok {
		t.Errorf("OPS labor part 3006 should be skipped, but got a %s row of %v", g.typ, g.qty)
	}

	// Output part gets exactly one receipt.
	if g, ok := got[outputPart]; !ok {
		t.Errorf("no receipt row for output part %d", outputPart)
	} else if g.typ != "receipt" || g.qty != buildQty {
		t.Errorf("output %d: got {%s %v}, want {receipt %v}", outputPart, g.typ, g.qty, buildQty)
	}

	// stock_on_hand reflects both sides; the skipped OPS part is unchanged.
	if d := stockOf(outputPart) - before3005; d != buildQty {
		t.Errorf("output stock delta = %v, want %v", d, buildQty)
	}
	if d := stockOf(3002) - before3002; d != -2*buildQty {
		t.Errorf("component 3002 stock delta = %v, want %v", d, -2*buildQty)
	}
	if d := stockOf(3006) - before3006; d != 0 {
		t.Errorf("OPS 3006 stock delta = %v, want 0 (skipped)", d)
	}
}

// TestIntegration_BuildLotGenealogy exercises the #676 lot-control build path against
// a live DB. Building the lot-tracked sub-assembly 3012 (seed) must create an output
// lot linked from build.output_lot_id and write exactly one genealogy edge from
// the picked component lot (3007's seed lot 8301) to that output lot, with
// qty_consumed = bom qty × build qty. Cleans up every row it writes (genealogy edge,
// output lot, build, ledger rows) and recomputes the affected parts' cached balances.
func TestIntegration_BuildLotGenealogy(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const outputPart = 3012  // ASM-1002 sub-assembly, lot-tracked in seed
	const trackedComp = 3007 // RAW-1002 component, lot-tracked; seed lot 8301
	const compLot = 8301     // 3007's active seed lot
	const buildQty = 2.0

	var buildID, outputLotID int
	defer func() {
		if buildID == 0 {
			return
		}
		// Recover the output lot id if a mid-test failure skipped its capture, so the
		// row is still cleaned up. Delete order respects the FKs: genealogy and the
		// ledger rows (whose lot_id references the output lot) and the build (whose
		// output_lot_id references it) all go before the output lot itself.
		if outputLotID == 0 {
			_ = h.queryRowContext(ctx,
				`SELECT COALESCE(output_lot_id, 0) FROM build WHERE id = $1`, buildID).Scan(&outputLotID)
		}
		if outputLotID != 0 {
			_, _ = h.execContext(ctx, `DELETE FROM genealogy WHERE child_lot_id = $1`, outputLotID)
		}
		_, _ = h.execContext(ctx, `DELETE FROM inventory_transaction WHERE note = $1`, fmt.Sprintf("Build #%d", buildID))
		_, _ = h.execContext(ctx, `DELETE FROM build WHERE id = $1`, buildID)
		if outputLotID != 0 {
			_, _ = h.execContext(ctx, `DELETE FROM lot WHERE id = $1`, outputLotID)
		}
		for _, id := range []int{3001, trackedComp, 3002, outputPart} {
			_, _ = h.execContext(ctx,
				`UPDATE part SET stock_on_hand = (SELECT COALESCE(SUM(qty),0) FROM inventory_transaction WHERE part_id = $1) WHERE id = $1`,
				id)
		}
	}()

	req := withID(postForm("/part/3012/build", url.Values{
		"qty":                               {"2"},
		fmt.Sprintf("lot[%d]", trackedComp): {strconv.Itoa(compLot)},
	}), outputPart)
	rec := httptest.NewRecorder()
	h.PartBuildCreate(rec, req)
	assert302(t, "PartBuildCreate(3012)", rec)

	// New build is the highest-id build row for 3012 (seed has none for it).
	if err := h.queryRowContext(ctx,
		`SELECT MAX(id) FROM build WHERE part_id = $1`, outputPart).Scan(&buildID); err != nil {
		t.Fatalf("find build id: %v", err)
	}

	// build.output_lot_id must point at a lot of the output part.
	var lotPart int
	if err := h.queryRowContext(ctx,
		`SELECT b.output_lot_id, l.part_id FROM build b JOIN lot l ON b.output_lot_id = l.id WHERE b.id = $1`,
		buildID).Scan(&outputLotID, &lotPart); err != nil {
		t.Fatalf("build output lot not set (ArxDev may need the lot schema + reseed): %v", err)
	}
	if lotPart != outputPart {
		t.Errorf("output lot part_id = %d, want %d", lotPart, outputPart)
	}

	// Exactly one genealogy edge into the output lot, from the picked component lot.
	var n int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM genealogy WHERE child_lot_id = $1`, outputLotID).Scan(&n); err != nil {
		t.Fatalf("count genealogy: %v", err)
	}
	if n != 1 {
		t.Fatalf("genealogy edges into output lot = %d, want 1 (ArxDev may need reseeding)", n)
	}
	var parent int
	var qtyConsumed float64
	if err := h.queryRowContext(ctx,
		`SELECT parent_lot_id, qty_consumed FROM genealogy WHERE child_lot_id = $1`, outputLotID).Scan(&parent, &qtyConsumed); err != nil {
		t.Fatalf("read genealogy: %v", err)
	}
	if parent != compLot {
		t.Errorf("genealogy parent_lot_id = %d, want %d (3007's seed lot 8301)", parent, compLot)
	}
	if qtyConsumed != 1*buildQty { // bom line 3906: 1x 3007 per 3012
		t.Errorf("genealogy qty_consumed = %v, want %v", qtyConsumed, 1*buildQty)
	}

	// The output part still receives its produced stock, and the receipt row carries
	// the output lot (#676 lot-aware ledger).
	note := fmt.Sprintf("Build #%d", buildID)
	var recv float64
	var recvLot int
	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(SUM(qty),0), COALESCE(MAX(lot_id),0) FROM inventory_transaction WHERE note = $1 AND part_id = $2 AND txn_type = 'receipt'`,
		note, outputPart).Scan(&recv, &recvLot); err != nil {
		t.Fatalf("read receipt: %v", err)
	}
	if recv != buildQty {
		t.Errorf("output receipt qty = %v, want %v", recv, buildQty)
	}
	if recvLot != outputLotID {
		t.Errorf("output receipt lot_id = %d, want %d (the output lot)", recvLot, outputLotID)
	}

	// The lot-tracked component's issue row records the consumed lot (#676).
	var issueLot int
	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(MAX(lot_id),0) FROM inventory_transaction WHERE note = $1 AND part_id = $2 AND txn_type = 'issue'`,
		note, trackedComp).Scan(&issueLot); err != nil {
		t.Fatalf("read component issue: %v", err)
	}
	if issueLot != compLot {
		t.Errorf("component %d issue lot_id = %d, want %d (the consumed lot)", trackedComp, issueLot, compLot)
	}

	// The generalized genealogy walk (lot.go genealogyTrace) resolves the output lot
	// back to its raw vendor lot — the #676 "trace an output lot back to raw vendor
	// lots" acceptance criterion. Seed lot 8301 has a po_line_id, so it flags as vendor.
	ancestors, err := h.genealogyTrace(ctx, outputLotID, "lot", true)
	if err != nil {
		t.Fatalf("genealogyTrace ancestors: %v", err)
	}
	foundVendorLot := false
	for _, a := range ancestors {
		if a.NodeType == "lot" && a.ID == compLot {
			foundVendorLot = true
			if !a.IsVendorLot {
				t.Errorf("traced ancestor lot %d not flagged as a raw vendor lot", compLot)
			}
		}
	}
	if !foundVendorLot {
		t.Errorf("genealogyTrace(%d) ancestors did not resolve back to raw vendor lot %d", outputLotID, compLot)
	}
}

// TestIntegration_BuildReturnsToRecord exercises the "Build this unit" round-trip
// (#677): POSTing a build with a return_record links that WIP test record to the new
// build and its output lot, redirects back to the record's editor with ?built=1, and
// stamps the build's ledger rows with build_id.
func TestIntegration_BuildReturnsToRecord(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const outputPart = 3012  // ASM-1002, lot-tracked + has a BOM in seed
	const trackedComp = 3007 // lot-tracked component; seed lot 8301
	const compLot = 8301

	// Throwaway WIP record whose tested part is the buildable output part.
	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, is_locked, is_active) VALUES (6001, $1, $2, FALSE, TRUE) RETURNING id`,
		outputPart, smokeUniq("BRR")).Scan(&recordID); err != nil {
		t.Fatalf("seed record: %v", err)
	}

	var buildID, outputLotID int
	defer func() {
		// The record's FKs (lot_id/build_id) reference the build+lot, so it goes first.
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id = $1`, recordID)
		if buildID != 0 {
			note := fmt.Sprintf("Build #%d", buildID)
			if outputLotID == 0 {
				_ = h.queryRowContext(ctx,
					`SELECT COALESCE(output_lot_id,0) FROM build WHERE id = $1`, buildID).Scan(&outputLotID)
			}
			if outputLotID != 0 {
				smokeExec(ctx, h, `DELETE FROM genealogy WHERE child_lot_id = $1`, outputLotID)
			}
			smokeExec(ctx, h, `DELETE FROM inventory_transaction WHERE note = $1`, note)
			smokeExec(ctx, h, `DELETE FROM build WHERE id = $1`, buildID)
			if outputLotID != 0 {
				smokeExec(ctx, h, `DELETE FROM lot WHERE id = $1`, outputLotID)
			}
			for _, id := range []int{3001, trackedComp, 3002, outputPart} {
				smokeExec(ctx, h,
					`UPDATE part SET stock_on_hand = (SELECT COALESCE(SUM(qty),0) FROM inventory_transaction WHERE part_id = $1) WHERE id = $1`,
					id)
			}
		}
	}()

	req := withID(postForm(fmt.Sprintf("/part/%d/build", outputPart), url.Values{
		"qty":                               {"1"},
		"return_record":                     {strconv.Itoa(recordID)},
		fmt.Sprintf("lot[%d]", trackedComp): {strconv.Itoa(compLot)},
	}), outputPart)
	rec := httptest.NewRecorder()
	h.PartBuildCreate(rec, req)
	assert302(t, "PartBuildCreate(return_record)", rec)

	// Redirect lands back on the record's editor with the auto-restore marker.
	if loc := rec.Header().Get("Location"); loc != fmt.Sprintf("/records/%d/edit?built=1", recordID) {
		t.Errorf("redirect Location = %q, want /records/%d/edit?built=1", loc, recordID)
	}

	if err := h.queryRowContext(ctx,
		`SELECT MAX(id) FROM build WHERE part_id = $1`, outputPart).Scan(&buildID); err != nil {
		t.Fatalf("find build id: %v", err)
	}
	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(output_lot_id,0) FROM build WHERE id = $1`, buildID).Scan(&outputLotID); err != nil {
		t.Fatalf("read output lot: %v", err)
	}
	if outputLotID == 0 {
		t.Fatal("build produced no output lot (ArxDev may need lot schema + reseed)")
	}

	// The record is now linked to the build and its output lot.
	var gotLot, gotBuild int
	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(lot_id,0), COALESCE(build_id,0) FROM form_record WHERE id = $1`, recordID).
		Scan(&gotLot, &gotBuild); err != nil {
		t.Fatalf("read record linkage (ArxDev may need the #677 migration): %v", err)
	}
	if gotBuild != buildID {
		t.Errorf("record build_id = %d, want %d", gotBuild, buildID)
	}
	if gotLot != outputLotID {
		t.Errorf("record lot_id = %d, want %d (the output lot)", gotLot, outputLotID)
	}

	// The build's ledger rows carry build_id (#677) — the FK that replaces note-matching.
	var stamped, total int
	if err := h.queryRowContext(ctx,
		`SELECT SUM(CASE WHEN build_id = $1 THEN 1 ELSE 0 END), COUNT(*) FROM inventory_transaction WHERE note = $2`,
		buildID, fmt.Sprintf("Build #%d", buildID)).Scan(&stamped, &total); err != nil {
		t.Fatalf("read ledger build_id: %v", err)
	}
	if total == 0 || stamped != total {
		t.Errorf("ledger rows with build_id = %d/%d, want all %d stamped", stamped, total, total)
	}
}

// TestIntegration_RecordLinkageSave exercises saving lot/build linkage through the main
// record editor Save (#677): a valid lot/build for the record's part persists, and a
// selection belonging to a different part is rejected without altering the record.
func TestIntegration_RecordLinkageSave(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const testedPart = 3012 // ASM-1002; seed lot 8302 + build 8202 belong to it
	const goodLot = 8302
	const goodBuild = 8202
	const foreignLot = 8301 // belongs to part 3007, not 3012

	// The string columns are set non-NULL because SaveResults scans them as plain
	// strings (real records always carry these snapshots).
	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active) VALUES (6001, $1, $2, 'ASM-1002', 'Sub-Assembly', '', '', FALSE, TRUE) RETURNING id`,
		testedPart, smokeUniq("RLS")).Scan(&recordID); err != nil {
		t.Fatalf("seed record: %v", err)
	}
	defer smokeExec(ctx, h, `DELETE FROM form_record WHERE id = $1`, recordID)

	// Valid linkage for the record's own part → persisted by SaveResults.
	req := withID(postForm(fmt.Sprintf("/records/%d/edit", recordID), url.Values{
		"lot_id":   {strconv.Itoa(goodLot)},
		"build_id": {strconv.Itoa(goodBuild)},
	}), recordID)
	rec := httptest.NewRecorder()
	h.SaveResults(rec, req)
	assertStatus(t, "SaveResults(valid linkage)", rec, http.StatusSeeOther)

	var gotLot, gotBuild int
	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(lot_id,0), COALESCE(build_id,0) FROM form_record WHERE id = $1`, recordID).
		Scan(&gotLot, &gotBuild); err != nil {
		t.Fatalf("read linkage (ArxDev may need the #677 migration): %v", err)
	}
	if gotLot != goodLot || gotBuild != goodBuild {
		t.Fatalf("after save: lot_id=%d build_id=%d, want %d/%d", gotLot, gotBuild, goodLot, goodBuild)
	}

	// A lot belonging to a different part is rejected (400) and leaves the record intact.
	bad := withID(postForm(fmt.Sprintf("/records/%d/edit", recordID), url.Values{
		"lot_id": {strconv.Itoa(foreignLot)},
	}), recordID)
	badRec := httptest.NewRecorder()
	h.SaveResults(badRec, bad)
	assertStatus(t, "SaveResults(foreign lot)", badRec, http.StatusBadRequest)

	if err := h.queryRowContext(ctx,
		`SELECT COALESCE(lot_id,0) FROM form_record WHERE id = $1`, recordID).Scan(&gotLot); err != nil {
		t.Fatalf("re-read lot: %v", err)
	}
	if gotLot != goodLot {
		t.Errorf("rejected save changed lot_id to %d, want unchanged %d", gotLot, goodLot)
	}
}

// TestIntegration_SerialUnitCreationAndRetest verifies slice 8 (#745): saving a
// serial/lot_serial part's record mints a unit lazily with provenance from the
// picked lot/build, points the record at it via unit_id (leaving lot_id/build_id
// NULL per the Q8 FK-consistency invariant), and a retest — a second record with
// the same serial — re-links the SAME unit rather than creating a duplicate.
func TestIntegration_SerialUnitCreationAndRetest(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const testedPart = 3013 // ASM-1003, tracking_mode lot_serial in seed
	const provLot = 8306    // a lot of 3013
	const provBuild = 8203  // a build of 3013
	serial := smokeUniq("SN-IT")

	// Two records sharing one serial: the original test and a retest.
	mkRecord := func() int {
		var id int
		if err := h.queryRowContext(ctx,
			`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active) VALUES (6001, $1, $2, 'ASM-1003', 'Widget Deluxe Assembly', '', '', FALSE, TRUE) RETURNING id`,
			testedPart, serial).Scan(&id); err != nil {
			t.Fatalf("seed record: %v", err)
		}
		return id
	}
	rec1 := mkRecord()
	rec2 := mkRecord()
	var unitID int
	defer func() {
		// Records reference the unit via unit_id FK — delete them before the unit.
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id IN ($1,$2)`, rec1, rec2)
		if unitID != 0 {
			smokeExec(ctx, h, `DELETE FROM unit WHERE id = $1`, unitID)
		}
	}()

	save := func(recID int) {
		req := withID(postForm(fmt.Sprintf("/records/%d/edit", recID), url.Values{
			"lot_id":   {strconv.Itoa(provLot)},
			"build_id": {strconv.Itoa(provBuild)},
		}), recID)
		rr := httptest.NewRecorder()
		h.SaveResults(rr, req)
		assertStatus(t, "SaveResults(serial)", rr, http.StatusSeeOther)
	}
	save(rec1)

	// Record 1: unit_id set, lot_id/build_id NULL (Q8 — read through the unit).
	var gotUnit, gotLot, gotBuild sql.NullInt64
	if err := h.queryRowContext(ctx,
		`SELECT unit_id, lot_id, build_id FROM form_record WHERE id = $1`, rec1).
		Scan(&gotUnit, &gotLot, &gotBuild); err != nil {
		t.Fatalf("read record 1 (ArxDev may need reseed): %v", err)
	}
	if !gotUnit.Valid {
		t.Fatal("record 1 unit_id not set after serial save")
	}
	if gotLot.Valid || gotBuild.Valid {
		t.Errorf("record 1 lot_id/build_id should be NULL (Q8), got lot=%v build=%v", gotLot, gotBuild)
	}
	unitID = int(gotUnit.Int64)

	// The unit carries the provenance and the record's serial.
	var uLot, uBuild sql.NullInt64
	var uSerial string
	if err := h.queryRowContext(ctx,
		`SELECT lot_id, build_id, serial_number FROM unit WHERE id = $1`, unitID).
		Scan(&uLot, &uBuild, &uSerial); err != nil {
		t.Fatalf("read unit: %v", err)
	}
	if uSerial != serial {
		t.Errorf("unit serial = %q, want %q", uSerial, serial)
	}
	if int(uLot.Int64) != provLot || int(uBuild.Int64) != provBuild {
		t.Errorf("unit provenance lot=%v build=%v, want %d/%d", uLot, uBuild, provLot, provBuild)
	}

	// Retest (record 2, same serial): re-links the SAME unit, no duplicate row.
	save(rec2)
	var gotUnit2 sql.NullInt64
	if err := h.queryRowContext(ctx,
		`SELECT unit_id FROM form_record WHERE id = $1`, rec2).Scan(&gotUnit2); err != nil {
		t.Fatalf("read record 2: %v", err)
	}
	if int(gotUnit2.Int64) != unitID {
		t.Errorf("retest linked unit %d, want same unit %d", gotUnit2.Int64, unitID)
	}
	var unitCount int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM unit WHERE part_id = $1 AND serial_number = $2`, testedPart, serial).
		Scan(&unitCount); err != nil {
		t.Fatalf("count units: %v", err)
	}
	if unitCount != 1 {
		t.Errorf("unit count for (part,serial) = %d, want 1 (retest must not duplicate)", unitCount)
	}
}

// cleanupSerialRecords removes the records and unit that a saveSerialRecord test left for serial.
func cleanupSerialRecords(h *Handler, serial string) {
	ctx := context.Background()
	smokeExec(ctx, h, `DELETE FROM form_record WHERE part_id = 3013 AND serial_number = $1`, serial)
	smokeExec(ctx, h, `DELETE FROM unit WHERE part_id = 3013 AND serial_number = $1`, serial)
}

// saveSerialRecord inserts an unlinked record of 3013 (lot_serial) for serial, saves it with
// form, and returns the record id (#422). Callers defer cleanupSerialRecords(h, serial) after
// liveHandler's defer, so it runs while the DB is still open.
func saveSerialRecord(t *testing.T, h *Handler, serial string, form url.Values) int {
	t.Helper()
	ctx := context.Background()
	var recID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active) VALUES (6001, 3013, $1, 'ASM-1003', 'Widget Deluxe Assembly', '', '', FALSE, TRUE) RETURNING id`,
		serial).Scan(&recID); err != nil {
		t.Fatalf("seed record: %v", err)
	}
	rr := httptest.NewRecorder()
	h.SaveResults(rr, withID(postForm(fmt.Sprintf("/records/%d/edit", recID), form), recID))
	assertStatus(t, "SaveResults(serial)", rr, http.StatusSeeOther)
	return recID
}

// A hand-added unit with no provenance is enriched by the record's pick and becomes a test unit (#422).
func TestIntegration_SaveResults_FillsManualUnitProvenance(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	serial := smokeUniq("SN-422A")
	defer cleanupSerialRecords(h, serial)
	var unitID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO unit (part_id, serial_number, source) VALUES (3013, $1, 'manual') RETURNING id`, serial).Scan(&unitID); err != nil {
		t.Fatalf("seed unit: %v", err)
	}
	recID := saveSerialRecord(t, h, serial, url.Values{"build_id": {"8203"}})

	var recUnit, recLot, recBuild, uBuild sql.NullInt64
	var source string
	if err := h.queryRowContext(ctx, `SELECT unit_id, lot_id, build_id FROM form_record WHERE id = $1`, recID).Scan(&recUnit, &recLot, &recBuild); err != nil {
		t.Fatal(err)
	}
	if int(recUnit.Int64) != unitID || recLot.Valid || recBuild.Valid {
		t.Errorf("record unit/lot/build = %v/%v/%v; want %d/NULL/NULL", recUnit, recLot, recBuild, unitID)
	}
	if err := h.queryRowContext(ctx, `SELECT build_id, source FROM unit WHERE id = $1`, unitID).Scan(&uBuild, &source); err != nil {
		t.Fatal(err)
	}
	if uBuild.Int64 != 8203 || source != "test" {
		t.Errorf("unit build %v source %q; want 8203, test", uBuild, source)
	}
}

// A later save never overwrites a unit's existing build (#422).
func TestIntegration_SaveResults_KeepsExistingUnitProvenance(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	serial := smokeUniq("SN-422B")
	defer cleanupSerialRecords(h, serial)
	if _, err := h.inventory().CreateManualUnit(ctx, 3013, serial, nil, intPtr(8203)); err != nil {
		t.Fatalf("seed unit: %v", err)
	}
	otherBuild, err := h.inventory().CreateBuild(ctx, 3013, decimal.NewFromInt(1), time.Now(), "itest", "")
	if err != nil {
		t.Fatalf("seed second build: %v", err)
	}
	defer smokeExec(ctx, h, `DELETE FROM build WHERE id = $1`, otherBuild)
	saveSerialRecord(t, h, serial, url.Values{"build_id": {strconv.Itoa(otherBuild)}})

	var build sql.NullInt64
	if err := h.queryRowContext(ctx, `SELECT build_id FROM unit WHERE part_id = 3013 AND serial_number = $1`, serial).Scan(&build); err != nil {
		t.Fatal(err)
	}
	if build.Int64 != 8203 {
		t.Errorf("unit build = %v; want 8203 (unchanged)", build)
	}
}

// A record whose serial matches an existing unit links to it even with no lot/build picked (#422).
func TestIntegration_SaveResults_LinksExistingUnitWithoutPick(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	serial := smokeUniq("SN-422C")
	defer cleanupSerialRecords(h, serial)
	unitID, err := h.inventory().CreateManualUnit(ctx, 3013, serial, nil, intPtr(8203))
	if err != nil {
		t.Fatalf("seed unit: %v", err)
	}
	recID := saveSerialRecord(t, h, serial, url.Values{})

	var recUnit sql.NullInt64
	if err := h.queryRowContext(ctx, `SELECT unit_id FROM form_record WHERE id = $1`, recID).Scan(&recUnit); err != nil {
		t.Fatal(err)
	}
	if int(recUnit.Int64) != unitID {
		t.Errorf("record unit_id = %v; want %d", recUnit, unitID)
	}
	var source string
	if err := h.queryRowContext(ctx, `SELECT source FROM unit WHERE id = $1`, unitID).Scan(&source); err != nil {
		t.Fatal(err)
	}
	if source != "manual" {
		t.Errorf("source = %q; a no-pick link must leave it manual", source)
	}
}

// No existing unit and nothing picked still mints no unit (Q5 rule, #422).
func TestIntegration_SaveResults_NoUnitWithoutProvenance(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	serial := smokeUniq("SN-422D")
	defer cleanupSerialRecords(h, serial)
	recID := saveSerialRecord(t, h, serial, url.Values{})

	var recUnit sql.NullInt64
	var n int
	if err := h.queryRowContext(ctx, `SELECT unit_id FROM form_record WHERE id = $1`, recID).Scan(&recUnit); err != nil {
		t.Fatal(err)
	}
	if err := h.queryRowContext(ctx, `SELECT COUNT(*) FROM unit WHERE part_id = 3013 AND serial_number = $1`, serial).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if recUnit.Valid || n != 0 {
		t.Errorf("record unit_id %v, units %d; want NULL, 0", recUnit, n)
	}
}

// TestIntegration_SaveDoesNotDuplicateUnitOnSerialMismatch verifies #876: saving a
// serial/lot_serial record that's already linked to a unit reuses that unit via
// record.UnitID rather than re-deriving it from record.SerialNumber. Editing a
// unit's serial_number after linking (#799, Part → Units) desyncs it from the
// record's serial; before the fix, the next save of the record would silently
// mint a duplicate unit and repoint the record at it, orphaning the original.
func TestIntegration_SaveDoesNotDuplicateUnitOnSerialMismatch(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const testedPart = 3013 // ASM-1003, tracking_mode lot_serial in seed
	const provBuild = 8203  // a build of 3013
	origSerial := smokeUniq("SN-MISMATCH-ORIG")

	// Mint a unit directly (as SaveResults would) and a record linked to it.
	insertUnit := `INSERT INTO unit (part_id, build_id, serial_number, source) VALUES ($1, $2, $3, 'test') RETURNING id`
	var unitID int
	if err := h.queryRowContext(ctx, insertUnit, testedPart, provBuild, origSerial).Scan(&unitID); err != nil {
		t.Fatalf("seed unit: %v", err)
	}

	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active, unit_id) VALUES (6001, $1, $2, 'ASM-1003', 'Widget Deluxe Assembly', '', '', FALSE, TRUE, $3) RETURNING id`,
		testedPart, origSerial, unitID).Scan(&recordID); err != nil {
		t.Fatalf("seed record: %v", err)
	}
	defer func() {
		// Records reference the unit via unit_id FK — delete them before the unit(s).
		// unitID is deleted directly since its serial_number is renamed mid-test; also
		// sweep any duplicate unit the bug would have minted under the original serial.
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id = $1`, recordID)
		smokeExec(ctx, h, `DELETE FROM unit WHERE id = $1`, unitID)
		smokeExec(ctx, h, `DELETE FROM unit WHERE part_id = $1 AND serial_number = $2`, testedPart, origSerial)
	}()

	// Simulate #799: the unit's serial is corrected after linking, diverging it
	// from the (unchangeable) record.serial_number.
	if _, err := h.execContext(ctx, `UPDATE unit SET serial_number = $1 WHERE id = $2`,
		smokeUniq("SN-MISMATCH-RENAMED"), unitID); err != nil {
		t.Fatalf("rename unit serial: %v", err)
	}

	// Save the record with no changes — this alone must not touch unit linkage.
	req := withID(postForm(fmt.Sprintf("/records/%d/edit", recordID), url.Values{}), recordID)
	rec := httptest.NewRecorder()
	h.SaveResults(rec, req)
	assertStatus(t, "SaveResults(unit serial mismatch)", rec, http.StatusSeeOther)

	var gotUnit sql.NullInt64
	if err := h.queryRowContext(ctx,
		`SELECT unit_id FROM form_record WHERE id = $1`, recordID).Scan(&gotUnit); err != nil {
		t.Fatalf("read record: %v", err)
	}
	if !gotUnit.Valid || int(gotUnit.Int64) != unitID {
		t.Errorf("record unit_id = %v, want unchanged %d (reuse, not re-derive)", gotUnit, unitID)
	}

	var dupCount int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM unit WHERE part_id = $1 AND serial_number = $2`, testedPart, origSerial).
		Scan(&dupCount); err != nil {
		t.Fatalf("count units with original serial: %v", err)
	}
	if dupCount != 0 {
		t.Errorf("found %d unit row(s) still/newly carrying the original serial %q — save minted a duplicate unit", dupCount, origSerial)
	}
}

// TestIntegration_UnitGenealogyTrace verifies slice 9 (#746): the generalized walk
// resolves a serialized unit's mixed lot+unit ancestry from the genealogy edge table.
// Seed unit 8501 (top assembly 3013) has a unit parent (8503) and a lot parent (8301)
// via genealogy edges 8404/8405 — the walk must surface both, tagged by node type.
func TestIntegration_UnitGenealogyTrace(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const rootUnit = 8501 // serial of 3013, seeded with unit+lot parents
	const parentUnit = 8503
	const parentLot = 8301

	ancestors, err := h.genealogyTrace(ctx, rootUnit, "unit", true)
	if err != nil {
		t.Fatalf("genealogyTrace unit ancestors (ArxDev may need reseed): %v", err)
	}
	var sawUnitParent, sawLotParent bool
	for _, a := range ancestors {
		if a.NodeType == "unit" && a.ID == parentUnit {
			sawUnitParent = true
		}
		if a.NodeType == "lot" && a.ID == parentLot {
			sawLotParent = true
			if !a.IsVendorLot {
				t.Errorf("parent lot %d not flagged as vendor lot", parentLot)
			}
		}
	}
	if !sawUnitParent {
		t.Errorf("unit %d ancestry missing unit parent %d", rootUnit, parentUnit)
	}
	if !sawLotParent {
		t.Errorf("unit %d ancestry missing lot parent %d", rootUnit, parentLot)
	}
}

// TestIntegration_BuildAtTestTime verifies slice 10 (#747): saving a record with the
// inline build panel (build_panel=1) builds ONE unit of the part in the same
// transaction — consuming components, receiving output — and links the record to the
// resulting build via a minted unit (Q8: lot/build NULL on the record, carried on the
// unit). Part 3013 (lot_serial) consumes lot-tracked components 3012 (lot 8302) and
// 3007 (lot 8301) per its seed BOM.
func TestIntegration_BuildAtTestTime(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const testedPart = 3013
	const comp1, comp1Lot = 3012, 8302
	const comp2, comp2Lot = 3007, 8301
	const seedMaxBuild = 8203 // highest seeded build id for 3013
	serial := smokeUniq("BAT")

	var recordID, buildID, unitID, outputLotID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active) VALUES (6001, $1, $2, 'ASM-1003', 'Widget Deluxe Assembly', '', '', FALSE, TRUE) RETURNING id`,
		testedPart, serial).Scan(&recordID); err != nil {
		t.Fatalf("seed record: %v", err)
	}
	defer func() {
		// FK-ordered teardown: record (→unit) → unit → genealogy(→output lot) →
		// ledger(→build) → build → output lot; then restore consumed stock.
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id = $1`, recordID)
		if unitID != 0 {
			smokeExec(ctx, h, `DELETE FROM unit WHERE id = $1`, unitID)
		}
		if buildID != 0 {
			if outputLotID == 0 {
				_ = h.queryRowContext(ctx, `SELECT COALESCE(output_lot_id,0) FROM build WHERE id=$1`, buildID).Scan(&outputLotID)
			}
			if outputLotID != 0 {
				smokeExec(ctx, h, `DELETE FROM genealogy WHERE child_lot_id = $1`, outputLotID)
			}
			smokeExec(ctx, h, `DELETE FROM inventory_transaction WHERE note = $1`, fmt.Sprintf("Build #%d", buildID))
			smokeExec(ctx, h, `DELETE FROM build WHERE id = $1`, buildID)
			if outputLotID != 0 {
				smokeExec(ctx, h, `DELETE FROM lot WHERE id = $1`, outputLotID)
			}
		}
		for _, id := range []int{comp1, comp2, testedPart} {
			smokeExec(ctx, h,
				`UPDATE part SET stock_on_hand = (SELECT COALESCE(SUM(qty),0) FROM inventory_transaction WHERE part_id=$1) WHERE id=$1`, id)
		}
	}()

	req := withID(postForm(fmt.Sprintf("/records/%d/edit", recordID), url.Values{
		"build_panel":                 {"1"},
		fmt.Sprintf("lot[%d]", comp1): {strconv.Itoa(comp1Lot)},
		fmt.Sprintf("lot[%d]", comp2): {strconv.Itoa(comp2Lot)},
	}), recordID)
	rec := httptest.NewRecorder()
	h.SaveResults(rec, req)
	assertStatus(t, "SaveResults(build_panel)", rec, http.StatusSeeOther)

	if err := h.queryRowContext(ctx, `SELECT MAX(id) FROM build WHERE part_id=$1`, testedPart).Scan(&buildID); err != nil {
		t.Fatalf("find build (ArxDev may need reseed): %v", err)
	}
	if buildID <= seedMaxBuild {
		t.Fatalf("no new build created for %d (max id %d)", testedPart, buildID)
	}
	_ = h.queryRowContext(ctx, `SELECT COALESCE(output_lot_id,0) FROM build WHERE id=$1`, buildID).Scan(&outputLotID)

	// Record points at a minted unit; lot/build NULL on the record (Q8).
	var gotUnit, gotLot, gotBuild sql.NullInt64
	if err := h.queryRowContext(ctx, `SELECT unit_id, lot_id, build_id FROM form_record WHERE id=$1`, recordID).
		Scan(&gotUnit, &gotLot, &gotBuild); err != nil {
		t.Fatalf("read record: %v", err)
	}
	if !gotUnit.Valid {
		t.Fatal("record unit_id not set after build-at-test-time")
	}
	if gotLot.Valid || gotBuild.Valid {
		t.Errorf("record lot/build should be NULL (Q8), got lot=%v build=%v", gotLot, gotBuild)
	}
	unitID = int(gotUnit.Int64)

	// The minted unit carries the new build as provenance.
	var uBuild sql.NullInt64
	if err := h.queryRowContext(ctx, `SELECT build_id FROM unit WHERE id=$1`, unitID).Scan(&uBuild); err != nil {
		t.Fatalf("read unit: %v", err)
	}
	if int(uBuild.Int64) != buildID {
		t.Errorf("unit build_id=%v, want new build %d", uBuild, buildID)
	}

	// Both lot-tracked components were issued against the build.
	var issues int
	if err := h.queryRowContext(ctx, `SELECT COUNT(*) FROM inventory_transaction WHERE note=$1 AND qty < 0`,
		fmt.Sprintf("Build #%d", buildID)).Scan(&issues); err != nil {
		t.Fatalf("count issues: %v", err)
	}
	if issues < 2 {
		t.Errorf("component issues for build = %d, want >= 2 (3012 + 3007)", issues)
	}
}

// TestIntegration_ManualUnitCreate verifies #799: a unit can be created directly
// (no test record) with both lot_id and build_id blank — the case the now-dropped
// CK_unit_provenance CHECK used to reject — and reads back with source = 'manual'.
func TestIntegration_ManualUnitCreate(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const partID = 3005 // tracking_mode 'serial'
	serial := smokeUniq("SN-MANUAL")

	var unitID int
	defer func() {
		if unitID != 0 {
			smokeExec(ctx, h, `DELETE FROM unit WHERE id = $1`, unitID)
		}
	}()

	req := withID(postForm(fmt.Sprintf("/part/%d/units", partID), url.Values{
		"serial_number": {serial},
	}), partID)
	rec := httptest.NewRecorder()
	h.UnitCreate(rec, req)
	assertStatus(t, "UnitCreate(manual, no lot/build)", rec, http.StatusSeeOther)

	var lotID, buildID sql.NullInt64
	var source string
	if err := h.queryRowContext(ctx,
		`SELECT lot_id, build_id, source FROM unit WHERE part_id = $1 AND serial_number = $2`,
		partID, serial).Scan(&lotID, &buildID, &source); err != nil {
		t.Fatalf("read created unit (ArxDev may need reseed): %v", err)
	}
	if lotID.Valid || buildID.Valid {
		t.Errorf("manual unit lot_id/build_id should both be NULL, got lot=%v build=%v", lotID, buildID)
	}
	if source != "manual" {
		t.Errorf("manual unit source = %q, want %q", source, "manual")
	}
	if err := h.queryRowContext(ctx,
		`SELECT id FROM unit WHERE part_id = $1 AND serial_number = $2`, partID, serial).Scan(&unitID); err != nil {
		t.Fatalf("read created unit id: %v", err)
	}
}

// TestIntegration_ManualUnitDuplicateSerial verifies #799: creating a unit with a
// serial that already exists for the part surfaces the friendly duplicate message
// (the UQ_unit_serial string-match pattern), not a raw driver error.
func TestIntegration_ManualUnitDuplicateSerial(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	const partID = 3005
	const existingSerial = "SN-3005-001" // seed unit 8503's serial

	req := withID(postForm(fmt.Sprintf("/part/%d/units", partID), url.Values{
		"serial_number": {existingSerial},
	}), partID)
	rec := httptest.NewRecorder()
	h.UnitCreate(rec, req)
	if !strings.Contains(rec.Body.String(), "already exists") {
		t.Errorf("UnitCreate(duplicate serial): expected friendly duplicate message, got body: %s", rec.Body.String())
	}
	if strings.Contains(strings.ToLower(rec.Body.String()), "uq_unit_serial") {
		t.Errorf("UnitCreate(duplicate serial): leaked raw constraint name into response: %s", rec.Body.String())
	}
}

// TestIntegration_ManualUnitTestedCountUnaffected verifies #799: PartBuild's
// completeness numerator (TestedCount) is unchanged by adding a manual unit that
// names an existing build — a back-filled unit was never tested, so it must not
// inflate the "Tested" count. Build 8203 (part 3013, qty 1) already has seeded
// unit 8501 (source 'test') as its sole tested unit, so TestedCount is 1 before
// and after.
func TestIntegration_ManualUnitTestedCountUnaffected(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const partID = 3013
	const buildID = 8203

	buildPage := func() string {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/part/%d/build", partID), nil)
		rec := httptest.NewRecorder()
		h.PartBuild(rec, withID(req, partID))
		assertStatus(t, "PartBuild", rec, http.StatusOK)
		return rec.Body.String()
	}

	before := buildPage()
	if !strings.Contains(before, "1 / 1") {
		t.Fatalf("PartBuild(3013) before: expected tested count \"1 / 1\" for build %d, got body: %s", buildID, before)
	}

	serial := smokeUniq("SN-MANUAL-BUILD")
	insertUnit := `INSERT INTO unit (part_id, build_id, serial_number, source) VALUES ($1, $2, $3, 'manual') RETURNING id`
	var unitID int
	if err := h.queryRowContext(ctx, insertUnit, partID, buildID, serial).Scan(&unitID); err != nil {
		t.Fatalf("insert manual unit: %v", err)
	}
	defer smokeExec(ctx, h, `DELETE FROM unit WHERE id = $1`, unitID)

	after := buildPage()
	if strings.Contains(after, "2 / 1") {
		t.Errorf("PartBuild(3013) after adding manual unit: tested count inflated to \"2 / 1\", got body: %s", after)
	}
	if !strings.Contains(after, "1 / 1") {
		t.Errorf("PartBuild(3013) after adding manual unit: expected tested count still \"1 / 1\", got body: %s", after)
	}
}

// TestIntegration_UnitSerialLocked verifies #799's unitSerialLocked: true once any
// locked form_record points at the unit, false otherwise. Seed unit 8504 (manual,
// #799) has no form_record pointing at it at all, covering the false case; a
// temporary locked record is inserted against seed unit 8501 to cover the true
// case without disturbing the existing (unlocked) seed records 7013/7014 that
// also reference 8501.
func TestIntegration_UnitSerialLocked(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const lockedUnit = 8501
	const unlockedUnit = 8504 // manual unit, #799 — no records reference it

	var recID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, part_id, serial_number, subject_part_number, subject_pn_description, record_type, test_order, is_locked, is_active, unit_id) VALUES (6001, 3013, $1, 'ASM-1003', 'Widget Deluxe Assembly', '', '', TRUE, TRUE, $2) RETURNING id`,
		smokeUniq("SN-LOCK"), lockedUnit).Scan(&recID); err != nil {
		t.Fatalf("seed locked record (ArxDev may need reseed): %v", err)
	}
	defer smokeExec(ctx, h, `DELETE FROM form_record WHERE id = $1`, recID)

	locked, err := h.inventory().UnitSerialLocked(ctx, lockedUnit)
	if err != nil {
		t.Fatalf("unitSerialLocked(%d): %v", lockedUnit, err)
	}
	if !locked {
		t.Errorf("unitSerialLocked(%d) = false, want true (locked record %d points at it)", lockedUnit, recID)
	}

	unlocked, err := h.inventory().UnitSerialLocked(ctx, unlockedUnit)
	if err != nil {
		t.Fatalf("unitSerialLocked(%d): %v", unlockedUnit, err)
	}
	if unlocked {
		t.Errorf("unitSerialLocked(%d) = true, want false (no record references it)", unlockedUnit)
	}
}

// TestIntegration_LoginPost_ValidCredentials exercises LoginPost's normal-login
// success branch (issue #758) — bcrypt compare, session cookie set, redirect to
// the fallback landing route for a fresh user with no DefaultRoute. Every
// redirect in this codebase's handlers uses http.StatusSeeOther (303), not 302.
func TestIntegration_LoginPost_ValidCredentials(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	username := "itest-login-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	const password = "correct-horse-battery-staple"
	if err := h.createUser(ctx, username, "Integration Test User", password, false); err != nil {
		t.Fatalf("createUser: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM users WHERE username=$1`, username)
	}()

	rec := httptest.NewRecorder()
	h.LoginPost(rec, postForm("/login", url.Values{"username": {username}, "password": {password}}))
	assertStatus(t, "LoginPost(valid)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/parts" {
		t.Errorf("Location = %q, want /parts (fallback landing route)", loc)
	}
	if len(rec.Result().Cookies()) == 0 {
		t.Error("no session cookie set on successful login")
	}
}

// TestIntegration_LoginPost_InvalidPassword and TestIntegration_LoginPost_UnknownUsername
// both hit the same "invalid username or password" branch — a wrong password for
// a real user, and a username that doesn't exist at all.
func TestIntegration_LoginPost_InvalidPassword(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	username := "itest-login-badpw-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.createUser(ctx, username, "Integration Test User", "the-real-password", false); err != nil {
		t.Fatalf("createUser: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM users WHERE username=$1`, username)
	}()

	rec := httptest.NewRecorder()
	h.LoginPost(rec, postForm("/login", url.Values{"username": {username}, "password": {"wrong-password"}}))
	assertStatus(t, "LoginPost(wrong password)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/login?error=") {
		t.Errorf("Location = %q, want prefix /login?error=", loc)
	}
}

func TestIntegration_LoginPost_UnknownUsername(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := httptest.NewRecorder()
	h.LoginPost(rec, postForm("/login", url.Values{
		"username": {"itest-nonexistent-" + strconv.FormatInt(time.Now().UnixNano(), 10)},
		"password": {"whatever"},
	}))
	assertStatus(t, "LoginPost(unknown username)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/login?error=invalid+username+or+password" {
		t.Errorf("Location = %q, want /login?error=invalid+username+or+password", loc)
	}
}

// adminCtx returns req with the seeded admin user (8001) on the context, the
// same shape RequireAuth would inject after resolving the session.
func adminCtx(req *http.Request) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), ctxUserKey, &User{ID: 8001, Username: "admin", IsAdmin: true}))
}

// userCtxTZ returns req with a user carrying an explicit timezone on the context,
// so timezone-sensitive handlers (#847) are deterministic regardless of where the
// test process or the DB server thinks "today" is.
func userCtxTZ(req *http.Request, tz string) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), ctxUserKey,
		&User{ID: 8001, Username: "admin", IsAdmin: true, Timezone: tz}))
}

// withUserID sets the "userID" path value — the SettingsUsers* handlers read
// r.PathValue("userID"), unlike withID's "id" param used elsewhere in this file.
func withUserID(req *http.Request, id int) *http.Request {
	req.SetPathValue("userID", strconv.Itoa(id))
	return req
}

// TestIntegration_SettingsUsersCreate_Success/_MissingFields cover
// SettingsUsersCreate's two branches with a real admin in context.
func TestIntegration_SettingsUsersCreate_Success(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	username := "itest-create-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	rec := httptest.NewRecorder()
	h.SettingsUsersCreate(rec, adminCtx(postForm("/settings/users", url.Values{
		"username": {username}, "display_name": {"Integration Test User"}, "password": {"a-password"},
	})))
	assertStatus(t, "SettingsUsersCreate", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/settings?tab=users" {
		t.Errorf("Location = %q, want /settings?tab=users", loc)
	}

	var isAdmin bool
	if err := h.queryRowContext(ctx,
		`SELECT is_admin FROM users WHERE username=$1`, username,
	).Scan(&isAdmin); err != nil {
		t.Fatalf("SELECT after create: %v", err)
	}
	if isAdmin {
		t.Error("user created via SettingsUsersCreate has is_admin=1, want 0 (only bootstrap creates an admin)")
	}
	_, _ = h.execContext(ctx, `DELETE FROM users WHERE username=$1`, username)
}

func TestIntegration_SettingsUsersCreate_MissingFields(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	username := "itest-create-missing-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	rec := httptest.NewRecorder()
	h.SettingsUsersCreate(rec, adminCtx(postForm("/settings/users", url.Values{
		"username": {username}, "display_name": {"Integration Test User"}, "password": {""},
	})))
	assertStatus(t, "SettingsUsersCreate(missing password)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/settings?tab=users&error=all+fields+required" {
		t.Errorf("Location = %q, want /settings?tab=users&error=all+fields+required", loc)
	}

	var n int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM users WHERE username=$1`, username,
	).Scan(&n); err != nil {
		t.Fatalf("count after rejected create: %v", err)
	}
	if n != 0 {
		t.Errorf("row count for %q = %d, want 0 (no row should be inserted)", username, n)
	}
}

// TestIntegration_SettingsUsersResetPassword_Success/_EmptyPassword cover both
// branches of the password-reset handler.
func TestIntegration_SettingsUsersResetPassword_Success(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	username := "itest-resetpw-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.createUser(ctx, username, "Integration Test User", "old-password", false); err != nil {
		t.Fatalf("createUser: %v", err)
	}
	var userID int
	if err := h.queryRowContext(ctx,
		`SELECT id FROM users WHERE username=$1`, username,
	).Scan(&userID); err != nil {
		t.Fatalf("look up created user id: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM users WHERE id=$1`, userID)
	}()

	rec := httptest.NewRecorder()
	h.SettingsUsersResetPassword(rec, withUserID(adminCtx(postForm(
		fmt.Sprintf("/settings/users/%d/password", userID), url.Values{"password": {"new-password"}},
	)), userID))
	assertStatus(t, "SettingsUsersResetPassword", rec, http.StatusSeeOther)

	var hash string
	if err := h.queryRowContext(ctx,
		`SELECT password_hash FROM users WHERE id=$1`, userID,
	).Scan(&hash); err != nil {
		t.Fatalf("SELECT password_hash: %v", err)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte("new-password")) != nil {
		t.Error("password_hash does not match the new password after reset")
	}
}

func TestIntegration_SettingsUsersResetPassword_EmptyPassword(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	username := "itest-resetpw-empty-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.createUser(ctx, username, "Integration Test User", "old-password", false); err != nil {
		t.Fatalf("createUser: %v", err)
	}
	var userID int
	var beforeHash string
	if err := h.queryRowContext(ctx,
		`SELECT id, password_hash FROM users WHERE username=$1`, username,
	).Scan(&userID, &beforeHash); err != nil {
		t.Fatalf("look up created user: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM users WHERE id=$1`, userID)
	}()

	rec := httptest.NewRecorder()
	h.SettingsUsersResetPassword(rec, withUserID(adminCtx(postForm(
		fmt.Sprintf("/settings/users/%d/password", userID), url.Values{"password": {""}},
	)), userID))
	assertStatus(t, "SettingsUsersResetPassword(empty)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/settings?tab=users&error=password+required" {
		t.Errorf("Location = %q, want /settings?tab=users&error=password+required", loc)
	}

	var afterHash string
	if err := h.queryRowContext(ctx,
		`SELECT password_hash FROM users WHERE id=$1`, userID,
	).Scan(&afterHash); err != nil {
		t.Fatalf("SELECT password_hash after rejected reset: %v", err)
	}
	if afterHash != beforeHash {
		t.Error("password_hash changed despite empty password being rejected")
	}
}

// A password bcrypt refuses (over 72 bytes) gets the reset-failed redirect, not
// a bare 500, and leaves the hash alone (#513).
func TestIntegration_SettingsUsersResetPassword_TooLongPassword(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	username := "itest-resetpw-long-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.createUser(ctx, username, "Integration Test User", "old-password", false); err != nil {
		t.Fatalf("createUser: %v", err)
	}
	var userID int
	var beforeHash string
	if err := h.queryRowContext(ctx,
		`SELECT id, password_hash FROM users WHERE username=$1`, username,
	).Scan(&userID, &beforeHash); err != nil {
		t.Fatalf("look up created user: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM users WHERE id=$1`, userID)
	}()

	rec := httptest.NewRecorder()
	h.SettingsUsersResetPassword(rec, withUserID(adminCtx(postForm(
		fmt.Sprintf("/settings/users/%d/password", userID), url.Values{"password": {strings.Repeat("x", 73)}},
	)), userID))
	assertStatus(t, "SettingsUsersResetPassword(too long)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/settings?tab=users&error=could+not+reset+password" {
		t.Errorf("Location = %q, want /settings?tab=users&error=could+not+reset+password", loc)
	}

	var afterHash string
	if err := h.queryRowContext(ctx,
		`SELECT password_hash FROM users WHERE id=$1`, userID,
	).Scan(&afterHash); err != nil {
		t.Fatalf("SELECT password_hash after rejected reset: %v", err)
	}
	if afterHash != beforeHash {
		t.Error("password_hash changed despite the too-long password being rejected")
	}
}

// TestIntegration_SettingsUsersToggleActive_Success flips is_active both
// directions and confirms invalidateUserCache ran on each toggle.
func TestIntegration_SettingsUsersToggleActive_Success(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	username := "itest-toggleactive-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.createUser(ctx, username, "Integration Test User", "a-password", false); err != nil {
		t.Fatalf("createUser: %v", err)
	}
	var userID int
	if err := h.queryRowContext(ctx,
		`SELECT id FROM users WHERE username=$1`, username,
	).Scan(&userID); err != nil {
		t.Fatalf("look up created user id: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM users WHERE id=$1`, userID)
	}()

	readActive := func() bool {
		var active bool
		if err := h.queryRowContext(ctx,
			`SELECT is_active FROM users WHERE id=$1`, userID,
		).Scan(&active); err != nil {
			t.Fatalf("read is_active: %v", err)
		}
		return active
	}
	toggle := func() {
		h.userCache[userID] = &userCacheEntry{user: &User{ID: userID}, expires: time.Now().Add(time.Minute)}
		rec := httptest.NewRecorder()
		h.SettingsUsersToggleActive(rec, withUserID(adminCtx(postForm(
			fmt.Sprintf("/settings/users/%d/toggle-active", userID), url.Values{},
		)), userID))
		assertStatus(t, "SettingsUsersToggleActive", rec, http.StatusSeeOther)
		if _, ok := h.userCache[userID]; ok {
			t.Error("userCache entry still present after toggle; invalidateUserCache did not run")
		}
	}

	if !readActive() {
		t.Fatal("newly created user is_active = false, want true (DDL default)")
	}
	toggle()
	if readActive() {
		t.Error("is_active still true after first toggle, want false")
	}
	toggle()
	if !readActive() {
		t.Error("is_active still false after second toggle, want true")
	}
}

func TestIntegration_SettingsUsersToggleActive_CannotDeactivateSelf(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	var before bool
	if err := h.queryRowContext(ctx,
		`SELECT is_active FROM users WHERE id=8001`,
	).Scan(&before); err != nil {
		t.Fatalf("read admin is_active: %v", err)
	}

	rec := httptest.NewRecorder()
	h.SettingsUsersToggleActive(rec, withUserID(adminCtx(postForm(
		"/settings/users/8001/toggle-active", url.Values{},
	)), 8001))
	assertStatus(t, "SettingsUsersToggleActive(self)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/settings?tab=users&error=cannot+deactivate+your+own+account" {
		t.Errorf("Location = %q, want /settings?tab=users&error=cannot+deactivate+your+own+account", loc)
	}

	var after bool
	if err := h.queryRowContext(ctx,
		`SELECT is_active FROM users WHERE id=8001`,
	).Scan(&after); err != nil {
		t.Fatalf("re-read admin is_active: %v", err)
	}
	if after != before {
		t.Error("admin is_active changed despite the self-deactivate guard")
	}
}

// TestIntegration_SettingsUsersToggleApprove_Success and
// TestIntegration_SettingsUsersToggleApproveRecords_Success mirror ToggleActive's
// success shape for can_approve_po / can_approve_records (neither has a
// self-guard, unlike ToggleActive/ToggleAdmin).
func TestIntegration_SettingsUsersToggleApprove_Success(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	username := "itest-toggleapprove-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.createUser(ctx, username, "Integration Test User", "a-password", false); err != nil {
		t.Fatalf("createUser: %v", err)
	}
	var userID int
	if err := h.queryRowContext(ctx,
		`SELECT id FROM users WHERE username=$1`, username,
	).Scan(&userID); err != nil {
		t.Fatalf("look up created user id: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM users WHERE id=$1`, userID)
	}()

	rec := httptest.NewRecorder()
	h.SettingsUsersToggleApprove(rec, withUserID(adminCtx(postForm(
		fmt.Sprintf("/settings/users/%d/toggle-approve", userID), url.Values{},
	)), userID))
	assertStatus(t, "SettingsUsersToggleApprove", rec, http.StatusSeeOther)

	var canApprove bool
	if err := h.queryRowContext(ctx,
		`SELECT can_approve_po FROM users WHERE id=$1`, userID,
	).Scan(&canApprove); err != nil {
		t.Fatalf("read can_approve_po: %v", err)
	}
	if !canApprove {
		t.Error("can_approve_po still false after toggle, want true")
	}
}

func TestIntegration_SettingsUsersToggleApproveRecords_Success(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	username := "itest-toggleapproverec-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.createUser(ctx, username, "Integration Test User", "a-password", false); err != nil {
		t.Fatalf("createUser: %v", err)
	}
	var userID int
	if err := h.queryRowContext(ctx,
		`SELECT id FROM users WHERE username=$1`, username,
	).Scan(&userID); err != nil {
		t.Fatalf("look up created user id: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM users WHERE id=$1`, userID)
	}()

	rec := httptest.NewRecorder()
	h.SettingsUsersToggleApproveRecords(rec, withUserID(adminCtx(postForm(
		fmt.Sprintf("/settings/users/%d/toggle-approve-records", userID), url.Values{},
	)), userID))
	assertStatus(t, "SettingsUsersToggleApproveRecords", rec, http.StatusSeeOther)

	var canApprove bool
	if err := h.queryRowContext(ctx,
		`SELECT can_approve_records FROM users WHERE id=$1`, userID,
	).Scan(&canApprove); err != nil {
		t.Fatalf("read can_approve_records: %v", err)
	}
	if !canApprove {
		t.Error("can_approve_records still false after toggle, want true")
	}
}

func TestIntegration_SettingsUsersToggleAdmin_Success(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	username := "itest-toggleadmin-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.createUser(ctx, username, "Integration Test User", "a-password", false); err != nil {
		t.Fatalf("createUser: %v", err)
	}
	var userID int
	if err := h.queryRowContext(ctx,
		`SELECT id FROM users WHERE username=$1`, username,
	).Scan(&userID); err != nil {
		t.Fatalf("look up created user id: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM users WHERE id=$1`, userID)
	}()

	rec := httptest.NewRecorder()
	h.SettingsUsersToggleAdmin(rec, withUserID(adminCtx(postForm(
		fmt.Sprintf("/settings/users/%d/toggle-admin", userID), url.Values{},
	)), userID))
	assertStatus(t, "SettingsUsersToggleAdmin", rec, http.StatusSeeOther)

	var isAdmin bool
	if err := h.queryRowContext(ctx,
		`SELECT is_admin FROM users WHERE id=$1`, userID,
	).Scan(&isAdmin); err != nil {
		t.Fatalf("read is_admin: %v", err)
	}
	if !isAdmin {
		t.Error("is_admin still false after toggle, want true")
	}
}

func TestIntegration_SettingsUsersToggleAdmin_CannotRemoveOwnAdmin(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	var before bool
	if err := h.queryRowContext(ctx,
		`SELECT is_admin FROM users WHERE id=8001`,
	).Scan(&before); err != nil {
		t.Fatalf("read admin is_admin: %v", err)
	}

	rec := httptest.NewRecorder()
	h.SettingsUsersToggleAdmin(rec, withUserID(adminCtx(postForm(
		"/settings/users/8001/toggle-admin", url.Values{},
	)), 8001))
	assertStatus(t, "SettingsUsersToggleAdmin(self)", rec, http.StatusSeeOther)
	if loc := rec.Header().Get("Location"); loc != "/settings?tab=users&error=cannot+remove+your+own+admin+rights" {
		t.Errorf("Location = %q, want /settings?tab=users&error=cannot+remove+your+own+admin+rights", loc)
	}

	var after bool
	if err := h.queryRowContext(ctx,
		`SELECT is_admin FROM users WHERE id=8001`,
	).Scan(&after); err != nil {
		t.Fatalf("re-read admin is_admin: %v", err)
	}
	if after != before {
		t.Error("admin is_admin changed despite the self-remove guard")
	}
}

// TestIntegration_RunNamedQuery_SingleResult exercises the "single" result-type
// path against a self-created part + primary attachment fixture, rather than
// relying on seeded rows that could drift.
func TestIntegration_RunNamedQuery_SingleResult(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	pn := fmt.Sprintf("ITEST-807-%d", time.Now().UnixNano())
	var partID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number, description, is_active) VALUES ($1, $2, TRUE) RETURNING id`,
		pn, "807 test part",
	).Scan(&partID); err != nil {
		t.Fatalf("seed part: %v", err)
	}
	defer smokeExec(ctx, h, "DELETE FROM part WHERE id=$1", partID)

	var attID int
	insertAtt := `INSERT INTO part_attachment (part_id, file_name, category, sort_order, is_active) VALUES ($1, $2, $3, 1, TRUE) RETURNING id`
	if err := h.queryRowContext(ctx, insertAtt, partID, "drawing.pdf", "Drawing").Scan(&attID); err != nil {
		t.Fatalf("seed attachment: %v", err)
	}
	defer smokeExec(ctx, h, "DELETE FROM part_attachment WHERE id=$1", attID)

	if _, err := h.execContext(ctx,
		`UPDATE part SET primary_attachment_id=$1 WHERE id=$2`, attID, partID); err != nil {
		t.Fatalf("set primary attachment: %v", err)
	}
	// Clear primary_attachment_id before the attachment is deleted below (FK_part_primary_attachment,
	// #735) — deferred after the attachment-delete defer so it runs first (LIFO).
	defer smokeExec(ctx, h, "UPDATE part SET primary_attachment_id=NULL WHERE id=$1", partID)

	qr, err := h.runNamedQuery(ctx, fmt.Sprintf("query:pn_primary_attachment(@pn=%s)", pn))
	if err != nil {
		t.Fatalf("runNamedQuery: %v", err)
	}
	if qr.ResultType != "single" {
		t.Errorf("ResultType = %q, want single", qr.ResultType)
	}
	if len(qr.Rows) != 1 {
		t.Fatalf("Rows = %d, want 1", len(qr.Rows))
	}
	if qr.Rows[0].Value != "drawing.pdf" || qr.Rows[0].Label != "Drawing" {
		t.Errorf("row = %+v, want {Value:drawing.pdf Label:Drawing}", qr.Rows[0])
	}
}

// TestIntegration_RunNamedQuery_ListResult_MultiColumn exercises the "list"
// multi-row/2-column path against the seeded vendor_pns_for_pn named query and
// po_line fixtures (5501/5502/5505, part_number_snapshot RAW-1001).
func TestIntegration_RunNamedQuery_ListResult_MultiColumn(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	qr, err := h.runNamedQuery(ctx, "query:vendor_pns_for_pn(@pn=RAW-1001)")
	if err != nil {
		t.Fatalf("runNamedQuery: %v", err)
	}
	if qr.ResultType != "list" {
		t.Errorf("ResultType = %q, want list", qr.ResultType)
	}
	if len(qr.Rows) < 1 {
		t.Fatal("Rows is empty, want at least 1 (seeded po_line rows for RAW-1001)")
	}
	for _, row := range qr.Rows {
		if row.Value == row.Label {
			t.Errorf("row %+v: Value == Label, want distinct vendor_part_number/description columns", row)
		}
	}
}

// TestIntegration_RunNamedQuery_NoRowsIsNotError confirms zero matches is
// success (empty Rows), not an error.
func TestIntegration_RunNamedQuery_NoRowsIsNotError(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	qr, err := h.runNamedQuery(ctx, "query:parts_matching(@pattern=ZZZ-NO-MATCH-%)")
	if err != nil {
		t.Fatalf("runNamedQuery: %v", err)
	}
	if len(qr.Rows) != 0 {
		t.Errorf("Rows = %d, want 0", len(qr.Rows))
	}
}

// TestIntegration_RunNamedQuery_UnknownName confirms an unregistered name
// surfaces a "not found" error.
func TestIntegration_RunNamedQuery_UnknownName(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	_, err := h.runNamedQuery(ctx, "query:does_not_exist_xyz(@x=1)")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("err = %v, want error containing \"not found\"", err)
	}
}

// TestIntegration_RunNamedQuery_StaleSpecNomParamRename is the regression test
// for the production incident documented in
// migrate_max_subbatch_result_param_rename.sql (archive/release-0.7 tag): a named_queries
// row's stored SQL was renamed to a new param name, but a spec_nom usage string
// elsewhere still referenced the old name. parseQuerySpec builds its param map
// from the spec_nom text, not from named_queries.params, so this produces a
// runtime "Must declare the scalar variable" error rather than being caught at
// parse time. This test reproduces that failure mode directly against a
// throwaway named_queries row (not the real max_subbatch_result row).
func TestIntegration_RunNamedQuery_StaleSpecNomParamRename(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	name := fmt.Sprintf("itest_stale_param_%d", time.Now().UnixNano())
	if _, err := h.execContext(ctx,
		`INSERT INTO named_queries (name, sql, params, result_type, is_active) VALUES ($1, $2, $3, 'single', TRUE)`,
		name, "SELECT 1 AS val WHERE @new_param = @new_param", "new_param",
	); err != nil {
		t.Fatalf("seed named_queries row: %v", err)
	}
	defer smokeExec(ctx, h, "DELETE FROM named_queries WHERE name=$1", name)

	_, err := h.runNamedQuery(ctx, fmt.Sprintf("query:%s(@old_param=1)", name))
	if err == nil {
		t.Fatal("expected an error from the stale param-name mismatch, got nil")
	}
	if !strings.Contains(err.Error(), `column "new_param" does not exist`) {
		t.Errorf("err = %v, want an error containing `column \"new_param\" does not exist`", err)
	}
}

// TestIntegration_APINamedQuery_EndToEnd covers the HTTP handler wrapper's
// happy path against a seeded named query.
func TestIntegration_APINamedQuery_EndToEnd(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	req := httptest.NewRequest(http.MethodGet, "/api/named-query?spec="+url.QueryEscape("query:parts_matching(@pattern=RAW-%)"), nil)
	rec := httptest.NewRecorder()
	h.APINamedQuery(rec, req)

	assertStatus(t, "APINamedQuery", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"rows"`) {
		t.Errorf("body missing \"rows\" key: %s", rec.Body.String())
	}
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

// approverCtx injects an authorized-approver *User onto the request context,
// mirroring adminCtx above but with CanApprovePO set instead of IsAdmin.
func approverCtx(req *http.Request) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), ctxUserKey, &User{ID: 8001, Username: "admin", CanApprovePO: true}))
}

func TestIntegration_POStatusTransition_AllowedAndRejected(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx)
	defer poCleanup()
	numID, err := strconv.Atoi(poNumber)
	if err != nil {
		t.Fatalf("PO number %q not numeric: %v", poNumber, err)
	}

	// Rejected transition: draft -> sent must go through open first, and must
	// not write a history row or change status.
	histBefore := countRows(t, h, ctx, fmt.Sprintf("purchase_order_history WHERE po_id=%d", poID))
	rec := httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"sent"}}), numID))
	assertStatus(t, "draft->sent rejected", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "Cannot change status") {
		t.Errorf("draft->sent: expected rejection message in body, got: %s", rec.Body.String())
	}
	var statusAfterReject string
	if err := h.queryRowContext(ctx, "SELECT status FROM purchase_order WHERE ID=$1", poID).
		Scan(&statusAfterReject); err != nil {
		t.Fatalf("read status: %v", err)
	}
	if statusAfterReject != "draft" {
		t.Errorf("draft->sent rejected: status = %q, want unchanged draft", statusAfterReject)
	}
	histAfterReject := countRows(t, h, ctx, fmt.Sprintf("purchase_order_history WHERE po_id=%d", poID))
	if histAfterReject != histBefore {
		t.Errorf("draft->sent rejected: history rows = %d, want unchanged %d", histAfterReject, histBefore)
	}

	// Allowed transition: draft -> open.
	rec = httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"open"}}), numID))
	assert302(t, "draft->open", rec)

	var status string
	var isActive bool
	if err := h.queryRowContext(ctx,
		"SELECT status, is_active FROM purchase_order WHERE ID=$1", poID,
	).Scan(&status, &isActive); err != nil {
		t.Fatalf("read status: %v", err)
	}
	if status != "open" || !isActive {
		t.Errorf("draft->open: got status=%q is_active=%v, want open/true", status, isActive)
	}

	var fromStatus, toStatus, changedBy string
	if err := h.queryRowContext(ctx,
		`SELECT from_status, to_status, changed_by FROM purchase_order_history WHERE po_id=$1 AND event_type='status' ORDER BY id DESC LIMIT 1`,
		poID,
	).Scan(&fromStatus, &toStatus, &changedBy); err != nil {
		t.Fatalf("read history: %v", err)
	}
	if fromStatus != "draft" || toStatus != "open" || changedBy == "" {
		t.Errorf("history row = {from:%q to:%q by:%q}, want {draft open <non-empty>}", fromStatus, toStatus, changedBy)
	}

	// sent -> closed sets date_closed; closed -> open (reopen) clears it.
	setPOStatus(t, h, ctx, poID, "sent", "approved")
	rec = httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"closed"}}), numID))
	assert302(t, "sent->closed", rec)
	var dateClosed sql.NullTime
	if err := h.queryRowContext(ctx,
		"SELECT status, date_closed FROM purchase_order WHERE ID=$1", poID,
	).Scan(&status, &dateClosed); err != nil {
		t.Fatalf("read status: %v", err)
	}
	if status != "closed" || !dateClosed.Valid {
		t.Errorf("sent->closed: got status=%q date_closed.Valid=%v, want closed/true", status, dateClosed.Valid)
	}

	rec = httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"open"}}), numID))
	assert302(t, "closed->open reopen", rec)
	if err := h.queryRowContext(ctx,
		"SELECT status, date_closed FROM purchase_order WHERE ID=$1", poID,
	).Scan(&status, &dateClosed); err != nil {
		t.Fatalf("read status: %v", err)
	}
	if status != "open" || dateClosed.Valid {
		t.Errorf("closed->open reopen: got status=%q date_closed.Valid=%v, want open/false (cleared)", status, dateClosed.Valid)
	}
}

func TestIntegration_POStatusTransition_ApprovalGateForSent(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx)
	defer poCleanup()
	numID, _ := strconv.Atoi(poNumber)

	setPOStatus(t, h, ctx, poID, "open", "pending")

	rec := httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"sent"}}), numID))
	assertStatus(t, "open->sent without approval", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "must be approved") {
		t.Errorf("open->sent without approval: expected approval-gate message, got: %s", rec.Body.String())
	}
	var status string
	h.queryRowContext(ctx, "SELECT status FROM purchase_order WHERE ID=$1", poID).Scan(&status)
	if status != "open" {
		t.Errorf("open->sent without approval: status = %q, want unchanged open", status)
	}

	setPOStatus(t, h, ctx, poID, "open", "approved")
	rec = httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"sent"}}), numID))
	assert302(t, "open->sent with approval", rec)
}

func TestIntegration_POStatusTransition_CancelClearsApproval(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx)
	defer poCleanup()
	numID, _ := strconv.Atoi(poNumber)

	setPOStatus(t, h, ctx, poID, "open", "approved")
	rec := httptest.NewRecorder()
	h.POStatusTransition(rec, withID(postForm("/po/{id}/status", url.Values{"target": {"cancelled"}}), numID))
	assert302(t, "open->cancelled", rec)

	var status, approval string
	h.queryRowContext(ctx,
		"SELECT status, approval_status FROM purchase_order WHERE ID=$1", poID,
	).Scan(&status, &approval)
	if status != "cancelled" || approval != "not_submitted" {
		t.Errorf("cancel: got status=%q approval=%q, want cancelled/not_submitted", status, approval)
	}

	var resetAction string
	if err := h.queryRowContext(ctx,
		`SELECT action FROM purchase_order_history WHERE po_id=$1 AND event_type='approval' ORDER BY id DESC LIMIT 1`,
		poID,
	).Scan(&resetAction); err != nil {
		t.Fatalf("read reset history: %v", err)
	}
	if resetAction != "reset" {
		t.Errorf("cancel: last approval history action = %q, want reset", resetAction)
	}
}

func TestIntegration_POReceive_PartialThenFull(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx)
	defer poCleanup()
	numID, _ := strconv.Atoi(poNumber)

	lineID := seedPOLine(t, h, ctx, poID, 3001, "RAW-1001", 10, 2.50) // not lot-tracked
	defer smokeExec(ctx, h, "DELETE FROM inventory_transaction WHERE po_line_id=$1", lineID)
	// stock_on_hand is app-maintained, not reversed by deleting the ledger row above —
	// restore it explicitly so this test doesn't leak +10 onto part 3001.
	defer smokeExec(ctx, h, "UPDATE part SET stock_on_hand = stock_on_hand - 10 WHERE id = 3001")
	setPOStatus(t, h, ctx, poID, "sent", "approved")

	// Partial receipt: 4 of 10.
	rec := httptest.NewRecorder()
	h.POReceive(rec, withID(postForm("/po/{id}/receive", url.Values{
		fmt.Sprintf("recv[%d]", lineID): {"4"},
	}), numID))
	assert302(t, "partial receive", rec)

	var status string
	var receivedQty float64
	h.queryRowContext(ctx, "SELECT status FROM purchase_order WHERE ID=$1", poID).Scan(&status)
	h.queryRowContext(ctx, "SELECT received_qty FROM po_line WHERE id=$1", lineID).Scan(&receivedQty)
	if status != "partially_received" {
		t.Errorf("after partial receive: PO status = %q, want partially_received", status)
	}
	if receivedQty != 4 {
		t.Errorf("after partial receive: line received_qty = %v, want 4", receivedQty)
	}
	invAfterPartial := countRows(t, h, ctx, fmt.Sprintf("inventory_transaction WHERE po_line_id=%d", lineID))
	if invAfterPartial != 1 {
		t.Fatalf("after partial receive: inventory_transaction rows for line = %d, want 1", invAfterPartial)
	}
	var txnType, reference string
	var txnQty float64
	h.queryRowContext(ctx,
		`SELECT txn_type, qty, reference FROM inventory_transaction WHERE po_line_id=$1 ORDER BY id DESC LIMIT 1`,
		lineID,
	).Scan(&txnType, &txnQty, &reference)
	if txnType != "receipt" || txnQty != 4 || reference != poNumber {
		t.Errorf("inventory_transaction row = {type:%q qty:%v ref:%q}, want {receipt 4 %q}", txnType, txnQty, reference, poNumber)
	}

	// Full receipt: remaining 6 of 10 -> closed.
	rec = httptest.NewRecorder()
	h.POReceive(rec, withID(postForm("/po/{id}/receive", url.Values{
		fmt.Sprintf("recv[%d]", lineID): {"6"},
	}), numID))
	assert302(t, "final receive", rec)
	h.queryRowContext(ctx, "SELECT status FROM purchase_order WHERE ID=$1", poID).Scan(&status)
	h.queryRowContext(ctx, "SELECT received_qty FROM po_line WHERE id=$1", lineID).Scan(&receivedQty)
	if status != "closed" {
		t.Errorf("after full receive: PO status = %q, want closed", status)
	}
	if receivedQty != 10 {
		t.Errorf("after full receive: line received_qty = %v, want 10", receivedQty)
	}
	invAfterFull := countRows(t, h, ctx, fmt.Sprintf("inventory_transaction WHERE po_line_id=%d", lineID))
	if invAfterFull != 2 {
		t.Errorf("after full receive: inventory_transaction rows for line = %d, want 2", invAfterFull)
	}

	partialEvent := countRows(t, h, ctx, fmt.Sprintf(
		"purchase_order_history WHERE po_id=%d AND event_type='status' AND from_status='sent' AND to_status='partially_received'",
		poID))
	closedEvent := countRows(t, h, ctx, fmt.Sprintf(
		"purchase_order_history WHERE po_id=%d AND event_type='status' AND from_status='partially_received' AND to_status='closed'",
		poID))
	if partialEvent != 1 || closedEvent != 1 {
		t.Errorf("PO_history status events: sent->partially_received=%d, partially_received->closed=%d, want 1 each", partialEvent, closedEvent)
	}
}

func TestIntegration_POReceive_CreatesLotForLotTrackedPart(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx)
	defer poCleanup()
	numID, _ := strconv.Atoi(poNumber)

	lineID := seedPOLine(t, h, ctx, poID, 3007, "RAW-1002", 5, 4.10) // tracking_mode = 'lot'
	// stock_on_hand is app-maintained, not reversed by deleting the ledger row below —
	// restore it explicitly so this test doesn't leak +5 onto part 3007.
	defer smokeExec(ctx, h, "UPDATE part SET stock_on_hand = stock_on_hand - 5 WHERE id = 3007")
	defer smokeExec(ctx, h, "DELETE FROM lot WHERE po_line_id=$1", lineID)
	defer smokeExec(ctx, h, "DELETE FROM inventory_transaction WHERE po_line_id=$1", lineID)
	setPOStatus(t, h, ctx, poID, "sent", "approved")

	rec := httptest.NewRecorder()
	h.POReceive(rec, withID(postForm("/po/{id}/receive", url.Values{
		fmt.Sprintf("recv[%d]", lineID): {"5"},
		fmt.Sprintf("vlot[%d]", lineID): {"VENDOR-LOT-803"},
	}), numID))
	assert302(t, "lot-tracked receive", rec)

	var lotID int
	var lotDesc, vendorLot string
	var lotPOLineID sql.NullInt64
	if err := h.queryRowContext(ctx,
		`SELECT id, lot_description, vendor_lot_number, po_line_id FROM lot WHERE po_line_id=$1 ORDER BY id DESC LIMIT 1`,
		lineID,
	).Scan(&lotID, &lotDesc, &vendorLot, &lotPOLineID); err != nil {
		t.Fatalf("read created lot: %v", err)
	}
	wantDesc := "PO " + poNumber
	if lotDesc != wantDesc || vendorLot != "VENDOR-LOT-803" || !lotPOLineID.Valid || int(lotPOLineID.Int64) != lineID {
		t.Errorf("lot row = {desc:%q vendorLot:%q poLineID:%v}, want {%q VENDOR-LOT-803 %d}",
			lotDesc, vendorLot, lotPOLineID, wantDesc, lineID)
	}

	var invLotID sql.NullInt64
	h.queryRowContext(ctx,
		`SELECT lot_id FROM inventory_transaction WHERE po_line_id=$1 ORDER BY id DESC LIMIT 1`, lineID,
	).Scan(&invLotID)
	if !invLotID.Valid || int(invLotID.Int64) != lotID {
		t.Errorf("inventory_transaction.lot_id = %v, want %d", invLotID, lotID)
	}
}

func TestIntegration_POReceive_RejectsWrongStatus(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	_, poNumber, poCleanup := seedThrowawayPO(t, h, ctx) // status=draft
	defer poCleanup()
	numID, _ := strconv.Atoi(poNumber)

	rec := httptest.NewRecorder()
	h.POReceive(rec, withID(postForm("/po/{id}/receive", url.Values{"recv[1]": {"1"}}), numID))
	assertStatus(t, "receive on draft PO", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "Only a sent or partially-received PO") {
		t.Errorf("receive on draft PO: expected rejection message, got: %s", rec.Body.String())
	}
}

func TestIntegration_POApprovalAction_FullWorkflow(t *testing.T) {
	h, hcleanup := liveHandler(t)
	defer hcleanup()
	ctx := context.Background()

	poID, poNumber, poCleanup := seedThrowawayPO(t, h, ctx) // approval_status=not_submitted
	defer poCleanup()
	numID, _ := strconv.Atoi(poNumber)

	rec := httptest.NewRecorder()
	h.POApprovalAction(rec, withID(postForm("/po/{id}/approval", url.Values{"action": {"submit"}}), numID))
	assert302(t, "submit", rec)
	var approval string
	h.queryRowContext(ctx, "SELECT approval_status FROM purchase_order WHERE ID=$1", poID).Scan(&approval)
	if approval != "pending" {
		t.Errorf("after submit: approval_status = %q, want pending", approval)
	}

	// Reject without an authorized approver on the request context must be rejected.
	rec = httptest.NewRecorder()
	h.POApprovalAction(rec, withID(postForm("/po/{id}/approval", url.Values{"action": {"reject"}, "note": {"needs rework"}}), numID))
	assertStatus(t, "reject without approver", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "not authorized") {
		t.Errorf("reject without approver: expected authorization error, got: %s", rec.Body.String())
	}
	h.queryRowContext(ctx, "SELECT approval_status FROM purchase_order WHERE ID=$1", poID).Scan(&approval)
	if approval != "pending" {
		t.Errorf("after unauthorized reject: approval_status = %q, want unchanged pending", approval)
	}

	// Reject as an authorized approver.
	rec = httptest.NewRecorder()
	h.POApprovalAction(rec, approverCtx(withID(postForm("/po/{id}/approval",
		url.Values{"action": {"reject"}, "note": {"needs rework"}}), numID)))
	assert302(t, "reject as approver", rec)
	h.queryRowContext(ctx, "SELECT approval_status FROM purchase_order WHERE ID=$1", poID).Scan(&approval)
	if approval != "rejected" {
		t.Errorf("after reject: approval_status = %q, want rejected", approval)
	}
	var lastAction, lastNote string
	h.queryRowContext(ctx,
		`SELECT action, note FROM purchase_order_history WHERE po_id=$1 AND event_type='approval' ORDER BY id DESC LIMIT 1`,
		poID,
	).Scan(&lastAction, &lastNote)
	if lastAction != "rejected" || lastNote != "needs rework" {
		t.Errorf("history row = {action:%q note:%q}, want {rejected \"needs rework\"}", lastAction, lastNote)
	}

	// Resubmit after reject -> pending, then approve -> approved.
	rec = httptest.NewRecorder()
	h.POApprovalAction(rec, withID(postForm("/po/{id}/approval", url.Values{"action": {"submit"}}), numID))
	assert302(t, "resubmit after reject", rec)

	rec = httptest.NewRecorder()
	h.POApprovalAction(rec, approverCtx(withID(postForm("/po/{id}/approval", url.Values{"action": {"approve"}}), numID)))
	assert302(t, "approve as approver", rec)
	h.queryRowContext(ctx, "SELECT approval_status FROM purchase_order WHERE ID=$1", poID).Scan(&approval)
	if approval != "approved" {
		t.Errorf("after approve: approval_status = %q, want approved", approval)
	}
}

// withGroupParam sets the "group" path value — RFQCompare/RFQCompareSave key
// off "group", unlike withID's "id".
func withGroupParam(req *http.Request, group string) *http.Request {
	req.SetPathValue("group", group)
	return req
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

func TestIntegration_RFQNew_RendersRFQForm(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	req := httptest.NewRequest(http.MethodGet, "/rfqs/new", nil)
	rec := httptest.NewRecorder()
	h.RFQNew(rec, req)

	assertStatus(t, "RFQNew", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "New Request for Quotation") {
		t.Errorf("body missing RFQ marker text: %s", rec.Body.String())
	}
}

func TestIntegration_RFQAddSupplier_ClonesLinesBlanksSupplier(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	quoteID, quoteNumber := seedRFQQuote(t, h, ctx, 1001, 0, 10, 2.50)
	defer cleanupPO(ctx, h, quoteID)

	req := httptest.NewRequest(http.MethodGet, "/rfq/{id}/add-supplier", nil)
	req.SetPathValue("id", quoteNumber)

	rec := httptest.NewRecorder()
	h.RFQAddSupplier(rec, req)

	assertStatus(t, "RFQAddSupplier", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `value="RAW-1001"`) {
		t.Errorf("body missing cloned part number: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `value="1001"`) {
		t.Error("body still carries the source supplier_id (1001); expected it blanked")
	}
}

func TestIntegration_RFQCompare_BuildsGridWithBestMarkers(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	acmeID, _ := seedRFQQuote(t, h, ctx, 1001, 0, 10, 2.75)         // Acme, total 27.50
	defer cleanupPO(ctx, h, acmeID)
	pmcID, _ := seedRFQQuote(t, h, ctx, 1002, acmeID, 10, 2.40)     // Precision, total 24.00 (cheaper)
	defer cleanupPO(ctx, h, pmcID)

	req := withGroupParam(httptest.NewRequest(http.MethodGet, "/rfq/{group}/compare", nil), strconv.Itoa(acmeID))
	rec := httptest.NewRecorder()
	h.RFQCompare(rec, req)

	assertStatus(t, "RFQCompare", rec, http.StatusOK)
	body := rec.Body.String()
	if !strings.Contains(body, "Acme Fasteners") || !strings.Contains(body, "Precision Machining Co") {
		t.Errorf("body missing one of the two supplier names: %s", body)
	}
	if !strings.Contains(body, "Lowest") {
		t.Errorf("body missing the \"Lowest\" best-quote marker: %s", body)
	}
}

func TestIntegration_RFQCompareSave_PersistsCostAndRecomputesTotal(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	quoteID, _ := seedRFQQuote(t, h, ctx, 1001, 0, 10, 0) // unquoted line, cost 0
	defer cleanupPO(ctx, h, quoteID)

	var lineID int
	if err := h.queryRowContext(ctx,
		"SELECT id FROM po_line WHERE po_id=$1", quoteID,
	).Scan(&lineID); err != nil {
		t.Fatalf("look up seeded line id: %v", err)
	}

	rec := httptest.NewRecorder()
	h.RFQCompareSave(rec, withGroupParam(postForm("/rfq/{group}/compare", url.Values{
		fmt.Sprintf("cost_%d", lineID): {"3.25"},
		fmt.Sprintf("lead_%d", lineID): {"14"},
	}), strconv.Itoa(quoteID)))
	assert302(t, "RFQCompareSave", rec)
	if loc := rec.Header().Get("Location"); loc != fmt.Sprintf("/rfq/%d/compare", quoteID) {
		t.Errorf("Location = %q, want /rfq/%d/compare", loc, quoteID)
	}

	var unitCost float64
	var leadDays sql.NullInt64
	h.queryRowContext(ctx,
		"SELECT unit_cost, lead_time_days FROM po_line WHERE id=$1", lineID,
	).Scan(&unitCost, &leadDays)
	if unitCost != 3.25 {
		t.Errorf("unit_cost = %v, want 3.25", unitCost)
	}
	if !leadDays.Valid || leadDays.Int64 != 14 {
		t.Errorf("lead_time_days = %v, want 14", leadDays)
	}

	var totalCost float64
	h.queryRowContext(ctx,
		"SELECT total_cost FROM purchase_order WHERE ID=$1", quoteID,
	).Scan(&totalCost)
	if totalCost != 32.50 { // 10 qty * 3.25
		t.Errorf("total_cost = %v, want 32.50", totalCost)
	}
}

// withIDStr sets the "id" path value as a literal string — unlike withID,
// which only handles numeric PO numbers, RFQ quote numbers (e.g. "5010R1")
// aren't numeric.
func withIDStr(req *http.Request, id string) *http.Request {
	req.SetPathValue("id", id)
	return req
}

func TestIntegration_RFQConvert_AwardsWinnerAndCancelsSiblings(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	savedRoot := h.cfg().POFolderRoot
	h.cfg().POFolderRoot = ""
	defer func() { h.cfg().POFolderRoot = savedRoot }()

	acmeID, _ := seedRFQQuote(t, h, ctx, 1001, 0, 10, 2.75)             // Acme, total 27.50
	pmcID, pmcNumber := seedRFQQuote(t, h, ctx, 1002, acmeID, 10, 2.40) // Precision, total 24.00 (winner)
	base := rfqBaseNumber(pmcNumber)

	rec := httptest.NewRecorder()
	h.RFQConvert(rec, withIDStr(postForm("/rfq/{id}/convert", url.Values{}), pmcNumber))
	assert302(t, "RFQConvert", rec)
	if loc := rec.Header().Get("Location"); loc != "/po/"+base {
		t.Errorf("Location = %q, want /po/%s", loc, base)
	}

	var newID int
	if err := h.queryRowContext(ctx,
		"SELECT ID FROM purchase_order WHERE number=$1", base,
	).Scan(&newID); err != nil {
		t.Fatalf("look up converted PO: %v", err)
	}
	defer cleanupPO(ctx, h, newID)
	defer cleanupPO(ctx, h, acmeID)
	defer cleanupPO(ctx, h, pmcID)

	var newStatus string
	var newSupplierID sql.NullInt64
	var newGroupID sql.NullInt64
	h.queryRowContext(ctx,
		"SELECT status, supplier_id, rfq_group_id FROM purchase_order WHERE ID=$1", newID,
	).Scan(&newStatus, &newSupplierID, &newGroupID)
	if newStatus != "draft" {
		t.Errorf("new PO status = %q, want draft", newStatus)
	}
	if !newSupplierID.Valid || int(newSupplierID.Int64) != 1002 {
		t.Errorf("new PO supplier_id = %v, want 1002", newSupplierID)
	}
	if newGroupID.Valid {
		t.Errorf("new PO rfq_group_id = %v, want NULL", newGroupID)
	}
	newLines := countRows(t, h, ctx, fmt.Sprintf("po_line WHERE po_id=%d", newID))
	if newLines != 1 {
		t.Errorf("new PO line count = %d, want 1", newLines)
	}

	var pmcStatus, pmcActive string
	h.queryRowContext(ctx,
		"SELECT status, CAST(is_active AS VARCHAR) FROM purchase_order WHERE ID=$1", pmcID,
	).Scan(&pmcStatus, &pmcActive)
	if pmcStatus != "closed" {
		t.Errorf("awarded quote status = %q, want closed", pmcStatus)
	}

	var acmeStatus string
	h.queryRowContext(ctx,
		"SELECT status FROM purchase_order WHERE ID=$1", acmeID,
	).Scan(&acmeStatus)
	if acmeStatus != "cancelled" {
		t.Errorf("sibling quote status = %q, want cancelled", acmeStatus)
	}

	newPOHistory := countRows(t, h, ctx, fmt.Sprintf("purchase_order_history WHERE po_id=%d", newID))
	if newPOHistory != 1 {
		t.Errorf("new PO history rows = %d, want 1 (draft creation)", newPOHistory)
	}
	pmcHistory := countRows(t, h, ctx, fmt.Sprintf("purchase_order_history WHERE po_id=%d AND to_status='closed'", pmcID))
	if pmcHistory != 1 {
		t.Errorf("awarded quote history 'closed' rows = %d, want 1", pmcHistory)
	}
	acmeHistory := countRows(t, h, ctx, fmt.Sprintf("purchase_order_history WHERE po_id=%d AND to_status='cancelled'", acmeID))
	if acmeHistory != 1 {
		t.Errorf("sibling quote history 'cancelled' rows = %d, want 1", acmeHistory)
	}
}

func TestIntegration_RFQConvert_RejectsNonRFQStatus(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	_, poNumber, poCleanup := seedThrowawayPO(t, h, ctx) // status=draft, not an RFQ
	defer poCleanup()

	rec := httptest.NewRecorder()
	h.RFQConvert(rec, withIDStr(postForm("/rfq/{id}/convert", url.Values{}), poNumber))
	assertStatus(t, "RFQConvert on non-RFQ", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "Only an RFQ can be converted to a PO.") {
		t.Errorf("expected rejection message, got: %s", rec.Body.String())
	}
}

func TestIntegration_RFQConvert_RejectsWhenBaseNumberTaken(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	quoteID, quoteNumber := seedRFQQuote(t, h, ctx, 1001, 0, 10, 2.50)
	defer cleanupPO(ctx, h, quoteID)
	base := rfqBaseNumber(quoteNumber)

	// Manufacture the collision: insert a placeholder PO at the bare base number
	// the convert would try to claim.
	collisionID, _, collisionCleanup := seedThrowawayPO(t, h, ctx)
	defer collisionCleanup()
	if _, err := h.execContext(ctx,
		"UPDATE purchase_order SET number=$1 WHERE ID=$2", base, collisionID); err != nil {
		t.Fatalf("force collision PO number: %v", err)
	}

	rec := httptest.NewRecorder()
	h.RFQConvert(rec, withIDStr(postForm("/rfq/{id}/convert", url.Values{}), quoteNumber))
	assertStatus(t, "RFQConvert with base number taken", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "already in use") {
		t.Errorf("expected \"already in use\" rejection, got: %s", rec.Body.String())
	}
}

// Read-only — no cleanup. Covers PartUnits + unitsForPart + scanUnitRow + unitRowSelect.
func TestIntegration_PartUnitsHandler(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	// Success: 3013 (lot_serial) lists its seeded unit with part/lot join fields.
	req := withID(httptest.NewRequest(http.MethodGet, "/part/3013/units", nil), 3013)
	rec := httptest.NewRecorder()
	h.PartUnits(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PartUnits(3013): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"SN-3013-001", "ASM-1003", "8306"} {
		if !strings.Contains(body, want) {
			t.Errorf("PartUnits(3013): body missing %q", want)
		}
	}

	// Tab not applicable: 3004 is not serial/lot_serial tracked.
	req2 := withID(httptest.NewRequest(http.MethodGet, "/part/3004/units", nil), 3004)
	rec2 := httptest.NewRecorder()
	h.PartUnits(rec2, req2)
	if !strings.Contains(rec2.Body.String(), "does not apply") {
		t.Errorf("PartUnits(3004): expected tab-not-applicable error, got body: %s", rec2.Body.String())
	}
}

// Read-only — no cleanup. Covers PartUnitTrace + fetchUnitRow + genealogy wiring.
func TestIntegration_PartUnitTraceHandler(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	// Success: unit 8501 belongs to part 3013, has both lot 8306 and build 8203.
	req := withIDAndUnitID(httptest.NewRequest(http.MethodGet, "/part/3013/units/8501", nil), 3013, 8501)
	rec := httptest.NewRecorder()
	h.PartUnitTrace(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PartUnitTrace(3013,8501): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"SN-3013-001", "8306", "8203"} {
		if !strings.Contains(body, want) {
			t.Errorf("PartUnitTrace(3013,8501): body missing %q", want)
		}
	}

	// Invalid unitID: non-numeric route param.
	badReq := httptest.NewRequest(http.MethodGet, "/part/3013/units/abc", nil)
	badReq.SetPathValue("id", "3013")
	badReq.SetPathValue("unitID", "abc")
	badRec := httptest.NewRecorder()
	h.PartUnitTrace(badRec, badReq)
	if badRec.Code != http.StatusNotFound || !strings.Contains(badRec.Body.String(), "Page not found.") {
		t.Errorf("PartUnitTrace(3013,abc): status %d, want 404 \"Page not found.\", got body: %s", badRec.Code, badRec.Body.String())
	}

	// Unit belongs to a different part than the URL's {id}: 8502 is part 3007's unit,
	// requested under part 3013.
	wrongPartReq := withIDAndUnitID(httptest.NewRequest(http.MethodGet, "/part/3013/units/8502", nil), 3013, 8502)
	wrongPartRec := httptest.NewRecorder()
	h.PartUnitTrace(wrongPartRec, wrongPartReq)
	if !strings.Contains(wrongPartRec.Body.String(), "Unit not found for this part") {
		t.Errorf("PartUnitTrace(3013,8502): expected \"Unit not found for this part\", got body: %s", wrongPartRec.Body.String())
	}

	// Nonexistent unit id.
	missingReq := withIDAndUnitID(httptest.NewRequest(http.MethodGet, "/part/3013/units/999999", nil), 3013, 999999)
	missingRec := httptest.NewRecorder()
	h.PartUnitTrace(missingRec, missingReq)
	if !strings.Contains(missingRec.Body.String(), "Unit not found for this part") {
		t.Errorf("PartUnitTrace(3013,999999): expected \"Unit not found for this part\", got body: %s", missingRec.Body.String())
	}
}

// Read-only, uses seeded form 6001 (steps 6101-6108, step 6104 archived). No cleanup needed.
func TestIntegration_FormDef_RendersStepsAndArchivedToggle(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := httptest.NewRecorder()
	h.FormDef(rec, withID(httptest.NewRequest(http.MethodGet, "/forms/6001/def", nil), 6001))
	if rec.Code != http.StatusOK {
		t.Fatalf("FormDef(6001): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Show archived", "Insulation Resistance", "Output Voltage", "Current Draw"} {
		if !strings.Contains(body, want) {
			t.Errorf("FormDef(6001): body missing %q", want)
		}
	}
	// Step 6108's hide_formula is "{record.type}!=Re-Test"; with no record context the
	// {record.type} token stays unresolved, so the "!=" comparison (unresolved-token !=
	// "Re-Test") evaluates true and the step is hidden — unlike an "=" formula, where an
	// unresolved token can never match and the step stays shown. This asymmetry is
	// existing hide-formula behavior (see TestResolveStep_Hide), not something this test
	// should try to change.
	if strings.Contains(body, "Retest Voltage Check") {
		t.Errorf("FormDef(6001): body unexpectedly contains \"Retest Voltage Check\" (step 6108 should be hidden — unresolved \"!=\" token)")
	}
}

type defStepState struct {
	ID       int    `json:"id"`
	SpecMax  string `json:"spec_max"`
	Changed  bool   `json:"changed"`
	Archived bool   `json:"archived"`
	Existed  bool   `json:"existed"`
}

// defHistoryStep returns step stepID's state from FormDefHistory?<query> as a viewer in tz sees it,
// failing unless the step appears exactly once.
func defHistoryStep(t *testing.T, h *Handler, formID, stepID int, query, tz string) defStepState {
	t.Helper()
	rec := httptest.NewRecorder()
	h.FormDefHistory(rec, userCtxTZ(withID(httptest.NewRequest(http.MethodGet, "/x?"+query, nil), formID), tz))
	if rec.Code != http.StatusOK {
		t.Fatalf("FormDefHistory(%s): status %d, want 200", query, rec.Code)
	}
	var resp struct{ Steps []defStepState }
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	var got []defStepState
	for _, s := range resp.Steps {
		if s.ID == stepID {
			got = append(got, s)
		}
	}
	if len(got) != 1 {
		t.Fatalf("FormDefHistory(%s): step %d appears %d times, want once", query, stepID, len(got))
	}
	return got[0]
}

// A throwaway form's Ripple step saved twice today via raw UPDATEs (two form_row_history rows):
// FormDefHistory returns the end-of-day state (#478) — today shows the last save's value once (no
// duplicate rows), yesterday shows the value from before today's saves.
func TestIntegration_FormDefHistory_EndOfDayState(t *testing.T) {
	h, cleanup := liveHandler(t)
	t.Cleanup(cleanup)
	ctx := context.Background()
	f := recForm(t, h)

	// Two saves today (1 → 150 → 200), each in its own tx like separate SaveFormDef calls.
	// Each raw UPDATE triggers trg_form_row_history, snapshotting the OLD spec_max.
	// trg_form_row_history requires changed_by (NOT NULL), populated from arx.username —
	// a tx + setAuditUser is required, same as the production SaveFormDef/ArchiveStep path.
	for _, v := range []string{"150", "200"} {
		tx, err := h.beginTx(ctx)
		if err != nil {
			t.Fatalf("beginTx: %v", err)
		}
		records.New(tx).SetAuditUser(ctx, "itest")
		if _, err := tx.ExecContext(ctx,
			`UPDATE form_row SET spec_max=$1 WHERE id=$2`, v, f.s3); err != nil {
			tx.Rollback()
			t.Fatalf("update form_row: %v", err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatalf("commit form_row update: %v", err)
		}
	}

	// The trigger stamps changed_at with CURRENT_TIMESTAMP (a UTC instant). Ask for the day
	// that UTC "now" falls on *in the user's zone*, which is what a real user's browser
	// would request, and pin that zone on the request context (#847). Deriving the
	// expected day from time.Now().UTC() rather than the test host's local clock keeps
	// this deterministic no matter where the test runs.
	const testTZ = "America/Los_Angeles"
	loc, err := time.LoadLocation(testTZ)
	if err != nil {
		t.Fatalf("LoadLocation(%s): %v", testTZ, err)
	}
	today := time.Now().UTC().In(loc)
	if s := defHistoryStep(t, h, f.formID, f.s3, "at="+today.Format("2006-01-02"), testTZ); s.SpecMax != "200" || !s.Changed {
		t.Errorf("end of today: %+v, want spec_max 200 (last save wins) changed", s)
	}
	// No history yesterday (same zone), but today's saves came after it — end of yesterday is the
	// value from before today's first save, not the current one.
	if s := defHistoryStep(t, h, f.formID, f.s3, "at="+today.AddDate(0, 0, -1).Format("2006-01-02"), testTZ); s.SpecMax != "1" || s.Changed {
		t.Errorf("end of yesterday: %+v, want spec_max 1 (before today's saves) unchanged", s)
	}
}

// A throwaway form whose Ripple step was saved (1 → 150), released, then saved again (→ 200): FormDefHistory
// at the release instant (#481) returns the state as released, changed since `since`. History rows hold the
// pre-save values; the release instant carries microseconds like a real CURRENT_TIMESTAMP.
func TestIntegration_FormDefHistory_ReleaseState(t *testing.T) {
	h, cleanup := liveHandler(t)
	t.Cleanup(cleanup)
	f := recForm(t, h)
	repExec(t, h, `INSERT INTO form_row_history (form_row_id, changed_at, changed_by, spec_max)
		VALUES ($1,'2026-07-01 12:00+00','t','1'), ($1,'2026-07-03 12:00+00','t','150')`, f.s3)
	const lockStr = "2026-07-02T12:00:00.123456Z"
	repInsert(t, h, `INSERT INTO form_events (form_id, event_type, username, event_date) VALUES ($1,'locked','itest',$2::timestamptz) RETURNING id`,
		[]any{f.formID, lockStr}, `DELETE FROM form_events WHERE id=$1`)

	atRelease := func(since string) string { return url.Values{"at": {lockStr}, "since": {since}}.Encode() }
	if s := defHistoryStep(t, h, f.formID, f.s3, atRelease(""), "UTC"); s.SpecMax != "150" || !s.Changed {
		t.Errorf("at release, since start: %+v, want spec_max 150 changed", s)
	}
	if s := defHistoryStep(t, h, f.formID, f.s3, atRelease(lockStr), "UTC"); s.Changed {
		t.Errorf("at release, since release: %+v, want unchanged", s)
	}
}

// FormDefHistory never drops a step from the list: one created after the selected day, and one archived
// now with no history, are both returned with their current values (#484 adds flags, not filters).
func TestIntegration_FormDefHistory_ReturnsLaterAndArchivedSteps(t *testing.T) {
	h, cleanup := liveHandler(t)
	t.Cleanup(cleanup)
	f := recForm(t, h) // steps created now
	arch := repInsert(t, h, `INSERT INTO form_row (form_id, type, parameter, spec_max, archived) VALUES ($1,0,'Old','7',TRUE) RETURNING id`,
		[]any{f.formID}, `DELETE FROM form_row_history WHERE form_row_id=$1`, `DELETE FROM form_row WHERE id=$1`)
	if s := defHistoryStep(t, h, f.formID, f.s3, "at=2026-07-01", "UTC"); s.SpecMax != "1" || s.Changed {
		t.Errorf("later-created step: %+v, want spec_max 1 unchanged", s)
	}
	if s := defHistoryStep(t, h, f.formID, arch, "at=2026-07-01", "UTC"); s.SpecMax != "7" || s.Changed {
		t.Errorf("archived step: %+v, want spec_max 7 unchanged", s)
	}
}

// Each archive/unarchive writes one history row whose snapshot equals the unchanged definition — the
// property the #484 backfill uses to spot toggles.
func TestIntegration_ArchiveStep_WritesHistoryRowPerToggle(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	partID, formID, testID := seedThrowawayForm(t, h, ctx, "ITEST-AH")
	defer cleanupThrowawayForm(ctx, h, partID, formID, testID)

	for _, v := range []string{"1", "0"} {
		rec := httptest.NewRecorder()
		h.ArchiveStep(rec, adminCtx(withIDAndTestID(
			postForm(fmt.Sprintf("/forms/%d/tests/%d/archive", formID, testID), url.Values{"archived": {v}}),
			formID, testID)))
		assertStatus(t, "ArchiveStep "+v, rec, http.StatusSeeOther)
	}
	var n, same int
	if err := h.queryRowContext(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE parameter='Step' AND type=0 AND spec_max IS NULL)
		FROM form_row_history WHERE form_row_id=$1`, testID).Scan(&n, &same); err != nil {
		t.Fatalf("count history: %v", err)
	}
	if n != 2 || same != 2 {
		t.Errorf("history rows = %d (%d with unchanged snapshot), want 2 (2)", n, same)
	}
}

// Read-only on seeded form 6001: the DOM hooks the history JS relies on.
func TestIntegration_FormDef_ArchivedRowAndHistoryHooks(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	rec := httptest.NewRecorder()
	h.FormDef(rec, withID(httptest.NewRequest(http.MethodGet, "/forms/6001/def", nil), 6001))
	body := rec.Body.String()
	for _, want := range []string{`<tr data-step-id="6104" class="step-archived">`, `id="show-archived-toggle"`,
		`id="def-history-label"`, `def-timeline-now`} {
		if !strings.Contains(body, want) {
			t.Errorf("FormDef(6001): body missing %q", want)
		}
	}
}

// #484: the trigger records the pre-update archived flag — archive (was FALSE), unarchive (was TRUE),
// then a plain edit (was FALSE).
func TestIntegration_FormRowHistory_TriggerRecordsArchived(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	partID, formID, testID := seedThrowawayForm(t, h, ctx, "ITEST-HA")
	defer cleanupThrowawayForm(ctx, h, partID, formID, testID)

	for _, v := range []string{"1", "0", "0"} { // the repeat restore is a no-op: no history row
		rec := httptest.NewRecorder()
		h.ArchiveStep(rec, adminCtx(withIDAndTestID(
			postForm(fmt.Sprintf("/forms/%d/tests/%d/archive", formID, testID), url.Values{"archived": {v}}),
			formID, testID)))
		assertStatus(t, "ArchiveStep "+v, rec, http.StatusSeeOther)
	}
	tx, err := h.beginTx(ctx)
	if err != nil {
		t.Fatalf("beginTx: %v", err)
	}
	records.New(tx).SetAuditUser(ctx, "itest")
	if _, err := tx.ExecContext(ctx, `UPDATE form_row SET parameter='Step 2' WHERE id=$1`, testID); err != nil {
		tx.Rollback()
		t.Fatalf("update: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if got := historyArchived(t, handlerDB{h}, testID); fmt.Sprint(got) != "[false true false]" {
		t.Errorf("history archived = %v, want [false true false]", got)
	}
}

// historyArchived returns a step's form_row_history.archived values oldest first ("nil" for NULL).
func historyArchived(t *testing.T, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, stepID int) []string {
	t.Helper()
	rows, err := q.QueryContext(context.Background(),
		`SELECT archived FROM form_row_history WHERE form_row_id=$1 ORDER BY changed_at, id`, stepID)
	if err != nil {
		t.Fatalf("select history archived: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a sql.NullBool
		if err := rows.Scan(&a); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if a.Valid {
			out = append(out, strconv.FormatBool(a.Bool))
		} else {
			out = append(out, "nil")
		}
	}
	return out
}

// #484: FormDefHistory returns each step's archived state at the selected time (NULL history falls back to
// the live value) and whether it existed yet.
func TestIntegration_FormDefHistory_ArchivedAndExistedAtTime(t *testing.T) {
	h, cleanup := liveHandler(t)
	t.Cleanup(cleanup)
	f := recForm(t, h)
	step := func(archived bool, created any) int {
		return repInsert(t, h, `INSERT INTO form_row (form_id, type, parameter, spec_max, archived, created_at)
			VALUES ($1,0,'S','150',$2,$3::timestamptz) RETURNING id`, []any{f.formID, archived, created},
			`DELETE FROM form_row_history WHERE form_row_id=$1`, `DELETE FROM form_row WHERE id=$1`)
	}
	hist := func(id int, at string, archived any, specMax string) {
		repExec(t, h, `INSERT INTO form_row_history (form_row_id, changed_at, changed_by, spec_max, archived)
			VALUES ($1,$2::timestamptz,'t',$3,$4)`, id, at, specMax, archived)
	}
	at := func(id int, day string) defStepState { return defHistoryStep(t, h, f.formID, id, "at="+day, "UTC") }

	// E: edited 07-01 (spec_max 1 → 150), archived 07-03.
	e := step(true, "2026-06-01")
	hist(e, "2026-07-01 12:00+00", false, "1")
	hist(e, "2026-07-03 12:00+00", false, "150")
	for _, c := range []struct {
		day               string
		archived, changed bool
	}{{"2026-07-01", false, true}, {"2026-07-02", false, false}, {"2026-07-03", true, true}, {"2026-07-04", true, false}} {
		if s := at(e, c.day); s.Archived != c.archived || s.Changed != c.changed {
			t.Errorf("E at %s: %+v, want archived %v changed %v", c.day, s, c.archived, c.changed)
		}
	}
	// N: history written before the column existed (NULL) falls back to the live value.
	n := step(true, "2026-06-01")
	hist(n, "2026-07-03 12:00+00", nil, "150")
	if s := at(n, "2026-07-01"); !s.Archived {
		t.Errorf("N at 2026-07-01: %+v, want archived (live fallback)", s)
	}
	// X1: created 07-05, no history.
	x1 := step(false, "2026-07-05")
	if s := at(x1, "2026-07-01"); s.Existed {
		t.Errorf("X1 at 2026-07-01: %+v, want not existed", s)
	}
	if s := at(x1, "2026-07-06"); !s.Existed {
		t.Errorf("X1 at 2026-07-06: %+v, want existed", s)
	}
	// X2: NULL created_at counts as existing.
	if s := at(step(false, nil), "2026-07-01"); !s.Existed {
		t.Errorf("X2 (NULL created_at): %+v, want existed", s)
	}
	// X3: history before created_at (a load-time created_at) counts as existing.
	x3 := step(false, "2026-07-05")
	hist(x3, "2026-07-01 12:00+00", false, "150")
	if s := at(x3, "2026-07-02"); !s.Existed {
		t.Errorf("X3 (history before created_at): %+v, want existed", s)
	}
}

// migrationBody returns the goose body (between StatementBegin/End) of the migration whose name contains tag.
func migrationBody(t *testing.T, tag string) string {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(migrationDir, "*"+tag+"*.sql"))
	if len(matches) != 1 {
		t.Fatalf("migration *%s*.sql: found %d files, want 1", tag, len(matches))
	}
	b, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i, j := strings.Index(s, "-- +goose StatementBegin"), strings.LastIndex(s, "-- +goose StatementEnd")
	if i < 0 || j < i {
		t.Fatalf("%s: no goose statement block", matches[0])
	}
	return s[i+len("-- +goose StatementBegin") : j]
}

// #484: the migration's backfill infers archived on pre-existing (NULL) history rows by walking each step's
// archive toggles back from its live flag; steps whose walk ends archived keep NULL; set rows are untouched.
// Runs only the backfill statement (no DDL), in a transaction rolled back at the end, so the rest of the
// database's history is never written outside the migrate runner.
func TestIntegration_Migration484_BackfillArchived(t *testing.T) {
	h, cleanup := liveHandler(t)
	t.Cleanup(cleanup)
	ctx := context.Background()
	f := recForm(t, h)
	step := func(archived bool) int {
		return repInsert(t, h, `INSERT INTO form_row (form_id, parameter, archived) VALUES ($1,'B',$2) RETURNING id`,
			[]any{f.formID, archived}, `DELETE FROM form_row_history WHERE form_row_id=$1`, `DELETE FROM form_row WHERE id=$1`)
	}
	hist := func(id int, at, param string, archived any) {
		repExec(t, h, `INSERT INTO form_row_history (form_row_id, changed_at, changed_by, parameter, archived)
			VALUES ($1,$2::timestamptz,'t',$3,$4)`, id, at, param, archived)
	}
	// S1: edit A→B, archive, unarchive (all other columns NULL on both sides: NULL-safe compare).
	s1 := step(false)
	hist(s1, "2026-07-01 12:00+00", "A", nil)
	hist(s1, "2026-07-02 12:00+00", "B", nil)
	hist(s1, "2026-07-03 12:00+00", "B", nil)
	// S2: one toggle from a live FALSE — the walk starts the step archived, so it fails the self-check.
	s2 := step(false)
	hist(s2, "2026-07-01 12:00+00", "B", nil)
	// S3: a row already set keeps its value even where the walk disagrees.
	s3 := step(true)
	hist(s3, "2026-07-01 12:00+00", "B", true)
	// S4: unchanged snapshots from before archiving existed (#403) or from the VBA import aren't toggles.
	s4 := step(false)
	hist(s4, "2026-06-01 12:00+00", "B", nil)
	repExec(t, h, `INSERT INTO form_row_history (form_row_id, changed_at, changed_by, parameter)
		VALUES ($1,'2026-07-01 12:00+00','VBA_MIGRATION','B')`, s4)

	body := migrationBody(t, "_484_")
	i := strings.Index(body, "WITH s AS")
	if i < 0 {
		t.Fatal("migration 484: backfill statement not found")
	}
	tx, err := h.beginTx(ctx)
	if err != nil {
		t.Fatalf("beginTx: %v", err)
	}
	defer tx.Rollback()
	for run := 1; run <= 2; run++ {
		if _, err := tx.ExecContext(ctx, body[i:]); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		for _, c := range []struct {
			name string
			id   int
			want string
		}{{"S1", s1, "[false false true]"}, {"S2", s2, "[nil]"}, {"S3", s3, "[true]"}, {"S4", s4, "[false false]"}} {
			if got := historyArchived(t, tx, c.id); fmt.Sprint(got) != c.want {
				t.Errorf("run %d %s: archived = %v, want %s", run, c.name, got, c.want)
			}
		}
	}
	// The seed's one trigger-written history row (step 6103, never archived).
	if got := historyArchived(t, tx, 6103); fmt.Sprint(got) != "[false]" {
		t.Errorf("seed step 6103 history archived = %v, want [false]", got)
	}
}

// Read-only, uses seeded form 6001 (revision 1, one 'locked' form_events row by admin). No cleanup needed.
func TestIntegration_FormDef_ReleaseMarker(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := recGet(h.FormDef, "/forms/6001/def", 6001)
	if rec.Code != http.StatusOK {
		t.Fatalf("FormDef(6001): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"def-timeline-lock", "Released Rev 1 — admin — "} {
		if !strings.Contains(body, want) {
			t.Errorf("FormDef(6001): body missing %q", want)
		}
	}
}

// Read-only, uses seeded form 6001's 'locked' form_events row (6201). No cleanup needed. (#487)
func TestIntegration_FormDef_AuditLog(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := recGet(h.FormDef, "/forms/6001/def", 6001)
	if rec.Code != http.StatusOK {
		t.Fatalf("FormDef(6001): status %d, want 200", rec.Code)
	}
	log := auditLogSection(rec.Body.String())
	for _, want := range []string{"Audit log (1)", `badge bg-secondary">locked`, "<td>admin</td>", "Released revision 1"} {
		if !strings.Contains(log, want) {
			t.Errorf("FormDef(6001): audit log missing %q", want)
		}
	}
}

// auditLogSection returns the page from the audit-log collapse link on ("" when there is none), so
// assertions can't match markup elsewhere on the page.
func auditLogSection(body string) string {
	i := strings.Index(body, `href="#auditLog"`)
	if i < 0 {
		return ""
	}
	return body[i:]
}

// A throwaway form: no audit log until it has events; an unlock's comment shows there without adding a
// timeline point, and event types other than locked/unlocked stay out of the log. (#487)
func TestIntegration_FormDef_AuditLogUnlockComment(t *testing.T) {
	h, cleanup := liveHandler(t)
	t.Cleanup(cleanup)
	f := recForm(t, h)
	path := fmt.Sprintf("/forms/%d/def", f.formID)

	before := recGet(h.FormDef, path, f.formID).Body.String()
	if auditLogSection(before) != "" {
		t.Errorf("FormDef: audit log shown for a form with no form_events")
	}
	for _, typ := range []string{"unlocked", "archived"} {
		repInsert(t, h, `INSERT INTO form_events (form_id, event_type, username, event_date, comments) VALUES ($1,$2,'evuser',CURRENT_TIMESTAMP,'tolerance fix') RETURNING id`,
			[]any{f.formID, typ}, `DELETE FROM form_events WHERE id=$1`)
	}
	after := recGet(h.FormDef, path, f.formID).Body.String()
	log := auditLogSection(after)
	for _, want := range []string{"Audit log (1)", `badge bg-warning text-dark">unlocked`, "tolerance fix", "<td>evuser</td>"} {
		if !strings.Contains(log, want) {
			t.Errorf("FormDef: audit log missing %q", want)
		}
	}
	if strings.Contains(log, "archived</span>") {
		t.Errorf("FormDef: audit log lists an 'archived' event")
	}
	if b, a := strings.Count(before, "def-timeline-"), strings.Count(after, "def-timeline-"); a != b {
		t.Errorf("FormDef: def-timeline- count %d → %d after an unlock, want unchanged", b, a)
	}
}

// Read-only, uses seeded form 6001. No cleanup needed.
func TestIntegration_EditFormDef_ShowsRawUnsubstitutedValues(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := httptest.NewRecorder()
	h.EditFormDef(rec, withID(httptest.NewRequest(http.MethodGet, "/forms/6001/def/edit", nil), 6001))
	if rec.Code != http.StatusOK {
		t.Fatalf("EditFormDef(6001): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "query:recent_serial_numbers_for_form(@form_id={form.id})") {
		t.Errorf("EditFormDef(6001): body missing raw unresolved token for step 6107's spec_nom")
	}
	if !strings.Contains(body, "Show archived") {
		t.Errorf("EditFormDef(6001): body missing \"Show archived\"")
	}
}

// Seeds a throwaway part/form/two form_row steps; POSTs a change to stepA only (stepB's
// submitted values equal its original_* values, so it must be left untouched), plus a
// new row and a reordered step_order.
func TestIntegration_SaveFormDef_UpdatesStepSkipsUnchangedAndReordersWithNewRow(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	var partID int
	partNumber := "ITEST-SFD-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number, revision, description, release_status, is_active) VALUES ($1, 'A', 'Integration Test Part', 'U', TRUE) RETURNING id`,
		partNumber,
	).Scan(&partID); err != nil {
		t.Fatalf("seed part: %v", err)
	}

	var formID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1, '', FALSE, TRUE) RETURNING id`, partID,
	).Scan(&formID); err != nil {
		t.Fatalf("seed form: %v", err)
	}

	var stepAID, stepBID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_row (form_id, type, parameter) VALUES ($1, 0, 'Old A') RETURNING id`,
		formID,
	).Scan(&stepAID); err != nil {
		t.Fatalf("seed stepA: %v", err)
	}
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_row (form_id, type, parameter) VALUES ($1, 0, 'Keep B') RETURNING id`,
		formID,
	).Scan(&stepBID); err != nil {
		t.Fatalf("seed stepB: %v", err)
	}
	// Sentinel updated_at for stepB — must survive untouched (proves the skip branch).
	// trg_form_row_history requires changed_by (NOT NULL) from arx.username — set it via
	// a tx, same as the production SaveFormDef/ArchiveStep path.
	sentinelTx, err := h.beginTx(ctx)
	if err != nil {
		t.Fatalf("beginTx: %v", err)
	}
	records.New(sentinelTx).SetAuditUser(ctx, "itest")
	if _, err := sentinelTx.ExecContext(ctx,
		`UPDATE form_row SET updated_at='2020-01-01T00:00:00' WHERE id=$1`, stepBID); err != nil {
		sentinelTx.Rollback()
		t.Fatalf("set stepB sentinel updated_at: %v", err)
	}
	if err := sentinelTx.Commit(); err != nil {
		t.Fatalf("commit stepB sentinel update: %v", err)
	}
	if _, err := h.execContext(ctx,
		`UPDATE form SET test_order=$1 WHERE id=$2`,
		fmt.Sprintf("%d,%d", stepAID, stepBID), formID); err != nil {
		t.Fatalf("set form test_order: %v", err)
	}

	defer func() {
		smokeExec(ctx, h, `DELETE FROM form_row_history WHERE form_row_id IN (SELECT id FROM form_row WHERE form_id=$1)`, formID)
		smokeExec(ctx, h, `DELETE FROM form_row WHERE form_id=$1`, formID)
		smokeExec(ctx, h, `DELETE FROM form WHERE id=$1`, formID)
		smokeExec(ctx, h, `DELETE FROM part WHERE id=$1`, partID)
	}()

	vals := url.Values{
		fmt.Sprintf("original_parameter_%d", stepAID): {"anything-A-orig"},
		fmt.Sprintf("parameter_%d", stepAID):           {"Updated Parameter"},
		fmt.Sprintf("original_parameter_%d", stepBID):  {"same"},
		fmt.Sprintf("parameter_%d", stepBID):            {"same"},
		"step_order":               {fmt.Sprintf("%d,new_0,%d", stepBID, stepAID)},
		"new_row[0][type]":         {"0"},
		"new_row[0][parameter]":    {"New Step"},
	}
	rec := httptest.NewRecorder()
	h.SaveFormDef(rec, adminCtx(withID(postForm(fmt.Sprintf("/forms/%d/def/edit", formID), vals), formID)))
	assertStatus(t, "SaveFormDef", rec, http.StatusSeeOther)

	var gotParamA string
	if err := h.queryRowContext(ctx,
		`SELECT parameter FROM form_row WHERE id=$1`, stepAID,
	).Scan(&gotParamA); err != nil {
		t.Fatalf("select stepA: %v", err)
	}
	if gotParamA != "Updated Parameter" {
		t.Errorf("stepA.parameter = %q, want %q", gotParamA, "Updated Parameter")
	}

	var gotParamB, gotUpdatedAtB string
	if err := h.queryRowContext(ctx,
		`SELECT parameter, to_char(updated_at, 'YYYY-MM-DD HH24:MI:SS') FROM form_row WHERE id=$1`, stepBID,
	).Scan(&gotParamB, &gotUpdatedAtB); err != nil {
		t.Fatalf("select stepB: %v", err)
	}
	if gotParamB != "Keep B" {
		t.Errorf("stepB.parameter = %q, want unchanged %q", gotParamB, "Keep B")
	}
	if gotUpdatedAtB != "2020-01-01 00:00:00" {
		t.Errorf("stepB.updated_at = %q, want unchanged sentinel %q", gotUpdatedAtB, "2020-01-01 00:00:00")
	}

	var newStepID int
	if err := h.queryRowContext(ctx,
		`SELECT id FROM form_row WHERE form_id=$1 AND parameter='New Step'`, formID,
	).Scan(&newStepID); err != nil {
		t.Fatalf("select new step: %v", err)
	}

	var gotOrder string
	if err := h.queryRowContext(ctx,
		`SELECT test_order FROM form WHERE id=$1`, formID,
	).Scan(&gotOrder); err != nil {
		t.Fatalf("select form test_order: %v", err)
	}
	wantOrder := fmt.Sprintf("%d,%d,%d", stepBID, newStepID, stepAID)
	if gotOrder != wantOrder {
		t.Errorf("form.test_order = %q, want %q", gotOrder, wantOrder)
	}
}

// Seeds a throwaway part/form/form_row (archived=0), toggles archived on then off.
func TestIntegration_ArchiveStep_TogglesArchivedFlag(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	partID, formID, testID := seedThrowawayForm(t, h, ctx, "ITEST-AS")
	defer cleanupThrowawayForm(ctx, h, partID, formID, testID)

	rec := httptest.NewRecorder()
	h.ArchiveStep(rec, adminCtx(withIDAndTestID(
		postForm(fmt.Sprintf("/forms/%d/tests/%d/archive", formID, testID), url.Values{"archived": {"1"}}),
		formID, testID)))
	assertStatus(t, "ArchiveStep (archive)", rec, http.StatusSeeOther)
	if got := rec.Header().Get("Location"); got != fmt.Sprintf("/forms/%d/def/edit", formID) {
		t.Errorf("Location = %q, want %q", got, fmt.Sprintf("/forms/%d/def/edit", formID))
	}

	var archived bool
	if err := h.queryRowContext(ctx,
		`SELECT archived FROM form_row WHERE id=$1`, testID,
	).Scan(&archived); err != nil {
		t.Fatalf("select archived: %v", err)
	}
	if !archived {
		t.Errorf("archived = false after archive, want true")
	}

	rec2 := httptest.NewRecorder()
	h.ArchiveStep(rec2, adminCtx(withIDAndTestID(
		postForm(fmt.Sprintf("/forms/%d/tests/%d/archive", formID, testID), url.Values{"archived": {"0"}}),
		formID, testID)))
	assertStatus(t, "ArchiveStep (unarchive)", rec2, http.StatusSeeOther)

	if err := h.queryRowContext(ctx,
		`SELECT archived FROM form_row WHERE id=$1`, testID,
	).Scan(&archived); err != nil {
		t.Fatalf("select archived: %v", err)
	}
	if archived {
		t.Errorf("archived = true after unarchive, want false")
	}
}

// The key regression test #813 calls out: archiving a step must never alter a locked
// record's frozen test_order/form_revision snapshot.
func TestIntegration_ArchiveStep_DoesNotAlterLockedRecordSnapshot(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	partID, formID, testID := seedThrowawayForm(t, h, ctx, "ITEST-ASL")
	recordID := seedLockedFormRecord(t, h, ctx, formID, testID)
	defer func() {
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id=$1`, recordID)
		cleanupThrowawayForm(ctx, h, partID, formID, testID)
	}()

	var beforeOrder string
	var beforeRev sql.NullInt32
	if err := h.queryRowContext(ctx,
		`SELECT test_order, form_revision FROM form_record WHERE id=$1`, recordID,
	).Scan(&beforeOrder, &beforeRev); err != nil {
		t.Fatalf("select before: %v", err)
	}

	rec := httptest.NewRecorder()
	h.ArchiveStep(rec, adminCtx(withIDAndTestID(
		postForm(fmt.Sprintf("/forms/%d/tests/%d/archive", formID, testID), url.Values{"archived": {"1"}}),
		formID, testID)))
	assertStatus(t, "ArchiveStep", rec, http.StatusSeeOther)

	var afterOrder string
	var afterRev sql.NullInt32
	if err := h.queryRowContext(ctx,
		`SELECT test_order, form_revision FROM form_record WHERE id=$1`, recordID,
	).Scan(&afterOrder, &afterRev); err != nil {
		t.Fatalf("select after: %v", err)
	}
	if afterOrder != beforeOrder {
		t.Errorf("locked record test_order changed: before=%q after=%q", beforeOrder, afterOrder)
	}
	if afterRev != beforeRev {
		t.Errorf("locked record form_revision changed: before=%v after=%v", beforeRev, afterRev)
	}

	var archived bool
	if err := h.queryRowContext(ctx,
		`SELECT archived FROM form_row WHERE id=$1`, testID,
	).Scan(&archived); err != nil {
		t.Fatalf("select archived: %v", err)
	}
	if !archived {
		t.Errorf("archived = false, want true (sanity check the action ran)")
	}
}

// Same regression property as above, exercised via SaveFormDef instead of ArchiveStep.
func TestIntegration_SaveFormDef_DoesNotAlterLockedRecordSnapshot(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	partID, formID, testID := seedThrowawayForm(t, h, ctx, "ITEST-SFDL")
	recordID := seedLockedFormRecord(t, h, ctx, formID, testID)
	defer func() {
		smokeExec(ctx, h, `DELETE FROM form_record WHERE id=$1`, recordID)
		cleanupThrowawayForm(ctx, h, partID, formID, testID)
	}()

	var beforeOrder string
	var beforeRev sql.NullInt32
	if err := h.queryRowContext(ctx,
		`SELECT test_order, form_revision FROM form_record WHERE id=$1`, recordID,
	).Scan(&beforeOrder, &beforeRev); err != nil {
		t.Fatalf("select before: %v", err)
	}

	vals := url.Values{
		fmt.Sprintf("original_parameter_%d", testID): {"anything-orig"},
		fmt.Sprintf("parameter_%d", testID):           {"Updated Parameter"},
	}
	rec := httptest.NewRecorder()
	h.SaveFormDef(rec, adminCtx(withID(postForm(fmt.Sprintf("/forms/%d/def/edit", formID), vals), formID)))
	assertStatus(t, "SaveFormDef", rec, http.StatusSeeOther)

	var gotParam string
	if err := h.queryRowContext(ctx,
		`SELECT parameter FROM form_row WHERE id=$1`, testID,
	).Scan(&gotParam); err != nil {
		t.Fatalf("select step: %v", err)
	}
	if gotParam != "Updated Parameter" {
		t.Errorf("step.parameter = %q, want %q (sanity check the save happened)", gotParam, "Updated Parameter")
	}

	var afterOrder string
	var afterRev sql.NullInt32
	if err := h.queryRowContext(ctx,
		`SELECT test_order, form_revision FROM form_record WHERE id=$1`, recordID,
	).Scan(&afterOrder, &afterRev); err != nil {
		t.Fatalf("select after: %v", err)
	}
	if afterOrder != beforeOrder {
		t.Errorf("locked record test_order changed: before=%q after=%q", beforeOrder, afterOrder)
	}
	if afterRev != beforeRev {
		t.Errorf("locked record form_revision changed: before=%v after=%v", beforeRev, afterRev)
	}
}

// seedThrowawayForm creates a throwaway part + form + one data-row form_row (not
// archived), returning the ids. Shared by the ArchiveStep/SaveFormDef locked-snapshot
// tests above.
func seedThrowawayForm(t *testing.T, h *Handler, ctx context.Context, label string) (partID, formID, testID int) {
	t.Helper()
	partNumber := label + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number, revision, description, release_status, is_active) VALUES ($1, 'A', 'Integration Test Part', 'U', TRUE) RETURNING id`,
		partNumber,
	).Scan(&partID); err != nil {
		t.Fatalf("seed part: %v", err)
	}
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

// seedLockedFormRecord inserts one locked form_record under formID with a frozen
// test_order/form_revision snapshot, returning the new record id.
func seedLockedFormRecord(t *testing.T, h *Handler, ctx context.Context, formID, testID int) int {
	t.Helper()
	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, record_date, serial_number, is_active, is_locked, test_order, form_revision) VALUES ($1, '2026-07-01', '1', TRUE, TRUE, $2, 1) RETURNING id`,
		formID, strconv.Itoa(testID),
	).Scan(&recordID); err != nil {
		t.Fatalf("seed locked form_record: %v", err)
	}
	return recordID
}

// Read-only — no cleanup. Covers lotsForPart + scanLotRow + lotRowSelect + PartLots.
func TestIntegration_LotsForPart(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	lots, err := h.inventory().ListPartLots(ctx, 3007)
	if err != nil {
		t.Fatalf("lotsForPart(3007): %v", err)
	}
	if len(lots) != 2 {
		t.Fatalf("lotsForPart(3007): len = %d, want 2", len(lots))
	}
	// Newest first: 8303 (2026-05-22) before 8301 (2026-05-15).
	if lots[0].ID != 8303 || lots[1].ID != 8301 {
		t.Fatalf("lotsForPart(3007) order = [%d,%d], want [8303,8301]", lots[0].ID, lots[1].ID)
	}
	for _, lr := range lots {
		if lr.PartID != 3007 || lr.PartNumber != "RAW-1002" {
			t.Errorf("lot %d: PartID=%d PartNumber=%q, want 3007/RAW-1002", lr.ID, lr.PartID, lr.PartNumber)
		}
	}
	if lots[1].VendorLot != "SS304-LOT-0088" {
		t.Errorf("lot 8301.VendorLot = %q, want %q", lots[1].VendorLot, "SS304-LOT-0088")
	}
	if lots[1].LotDescription != "PO 5003" {
		t.Errorf("lot 8301.LotDescription = %q, want %q", lots[1].LotDescription, "PO 5003")
	}
	if lots[0].VendorLot != "" {
		t.Errorf("lot 8303.VendorLot = %q, want \"\" (NULL)", lots[0].VendorLot)
	}
	if lots[0].LotDescription != "Cycle count - unlabeled found lot" {
		t.Errorf("lot 8303.LotDescription = %q, want %q", lots[0].LotDescription, "Cycle count - unlabeled found lot")
	}

	empty, err := h.inventory().ListPartLots(ctx, 3099999)
	if err != nil {
		t.Fatalf("lotsForPart(no lots): %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("lotsForPart(no lots): len = %d, want 0", len(empty))
	}

	rec := httptest.NewRecorder()
	h.PartLots(rec, withID(httptest.NewRequest(http.MethodGet, "/part/3007/lots", nil), 3007))
	if rec.Code != http.StatusOK {
		t.Fatalf("PartLots(3007): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"8301", "8303", "RAW-1002"} {
		if !strings.Contains(body, want) {
			t.Errorf("PartLots(3007): body missing %q", want)
		}
	}

	rec2 := httptest.NewRecorder()
	h.PartLots(rec2, withID(httptest.NewRequest(http.MethodGet, "/part/3005/lots", nil), 3005))
	if !strings.Contains(rec2.Body.String(), "does not apply to") {
		t.Errorf("PartLots(3005, not lot-tracked): expected tab-not-applicable error, got body: %s", rec2.Body.String())
	}
}

// Read-only — no cleanup. Covers fetchLotRow directly.
func TestIntegration_FetchLotRow(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	lr, found, err := h.inventory().GetLot(ctx, 8301)
	if err != nil {
		t.Fatalf("fetchLotRow(8301): %v", err)
	}
	if !found {
		t.Fatalf("fetchLotRow(8301): found = false, want true")
	}
	if lr.PartID != 3007 || lr.LotNumber != "8301" || !lr.IsActive {
		t.Errorf("fetchLotRow(8301) = %+v, want PartID=3007 LotNumber=8301 IsActive=true", lr)
	}

	_, found2, err := h.inventory().GetLot(ctx, 999999999)
	if err != nil {
		t.Fatalf("fetchLotRow(nonexistent): %v", err)
	}
	if found2 {
		t.Errorf("fetchLotRow(nonexistent): found = true, want false")
	}
}

// The shared guard test — the ONE place lotBelongsToPart is exercised directly.
// PartLotTrace/LotEdit/LotUpdate and PartStockAdjust below reuse this guard's wiring
// without re-deriving its true/false logic.
func TestIntegration_LotBelongsToPart(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	var inactiveLotID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO lot (part_id, lot_number, lot_description, is_active) VALUES ($1, 'ITEST-INACTIVE', 'itest inactive lot', FALSE) RETURNING id`,
		3007,
	).Scan(&inactiveLotID); err != nil {
		t.Fatalf("seed inactive lot: %v", err)
	}
	defer smokeExec(ctx, h, `DELETE FROM lot WHERE id=$1`, inactiveLotID)

	tx, err := h.beginTx(ctx)
	if err != nil {
		t.Fatalf("beginTx: %v", err)
	}
	defer tx.Rollback()

	if ok, err := inventory.New(tx).LotBelongsToPart(ctx, 8301, 3007); err != nil || !ok {
		t.Errorf("lotBelongsToPart(8301,3007) = %v,%v, want true,nil", ok, err)
	}
	if ok, err := inventory.New(tx).LotBelongsToPart(ctx, 8301, 3012); err != nil || ok {
		t.Errorf("lotBelongsToPart(8301,3012) = %v,%v, want false,nil (wrong part)", ok, err)
	}
	if ok, err := inventory.New(tx).LotBelongsToPart(ctx, 999999999, 3007); err != nil || ok {
		t.Errorf("lotBelongsToPart(nonexistent,3007) = %v,%v, want false,nil", ok, err)
	}
	if ok, err := inventory.New(tx).LotBelongsToPart(ctx, inactiveLotID, 3007); err != nil || ok {
		t.Errorf("lotBelongsToPart(inactive,3007) = %v,%v, want false,nil (inactive)", ok, err)
	}
}

// Covers PartLotTrace + genealogy wiring for lots + the lot-not-found/wrong-part guards.
func TestIntegration_PartLotTrace(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := httptest.NewRecorder()
	h.PartLotTrace(rec, withIDAndLotID(httptest.NewRequest(http.MethodGet, "/part/3013/lots/8306", nil), 3013, 8306))
	if rec.Code != http.StatusOK {
		t.Fatalf("PartLotTrace(3013,8306): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"8302", "8303", "8301", "ASM-1002", "RAW-1002"} {
		if !strings.Contains(body, want) {
			t.Errorf("PartLotTrace(3013,8306): body missing %q", want)
		}
	}

	wrongPartRec := httptest.NewRecorder()
	h.PartLotTrace(wrongPartRec, withIDAndLotID(httptest.NewRequest(http.MethodGet, "/part/3012/lots/8301", nil), 3012, 8301))
	if !strings.Contains(wrongPartRec.Body.String(), "Lot not found for this part") {
		t.Errorf("PartLotTrace(3012,8301, wrong part): expected \"Lot not found for this part\", got body: %s", wrongPartRec.Body.String())
	}

	missingRec := httptest.NewRecorder()
	h.PartLotTrace(missingRec, withIDAndLotID(httptest.NewRequest(http.MethodGet, "/part/3007/lots/999999999", nil), 3007, 999999999))
	if !strings.Contains(missingRec.Body.String(), "Lot not found for this part") {
		t.Errorf("PartLotTrace(3007,999999999): expected \"Lot not found for this part\", got body: %s", missingRec.Body.String())
	}

	badReq := httptest.NewRequest(http.MethodGet, "/part/3007/lots/abc", nil)
	badReq.SetPathValue("id", "3007")
	badReq.SetPathValue("lotID", "abc")
	badRec := httptest.NewRecorder()
	h.PartLotTrace(badRec, badReq)
	if badRec.Code != http.StatusNotFound || !strings.Contains(badRec.Body.String(), "Page not found.") {
		t.Errorf("PartLotTrace(3007,abc): status %d, want 404 \"Page not found.\", got body: %s", badRec.Code, badRec.Body.String())
	}

	tabRec := httptest.NewRecorder()
	h.PartLotTrace(tabRec, withIDAndLotID(httptest.NewRequest(http.MethodGet, "/part/3005/lots/1", nil), 3005, 1))
	if !strings.Contains(tabRec.Body.String(), "does not apply to") {
		t.Errorf("PartLotTrace(3005, not lot-tracked): expected tab-not-applicable error, got body: %s", tabRec.Body.String())
	}
}

// Covers LotEdit (GET) and LotUpdate (POST) together — Update's happy path is verified
// by re-fetching the throwaway lot after the call.
func TestIntegration_LotEditAndUpdate(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	rec := httptest.NewRecorder()
	h.LotEdit(rec, withIDAndLotID(httptest.NewRequest(http.MethodGet, "/part/3007/lots/8301/edit", nil), 3007, 8301))
	if rec.Code != http.StatusOK {
		t.Fatalf("LotEdit(3007,8301): status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"8301", "PO 5003", "SS304-LOT-0088"} {
		if !strings.Contains(body, want) {
			t.Errorf("LotEdit(3007,8301): body missing %q", want)
		}
	}

	wrongPartRec := httptest.NewRecorder()
	h.LotEdit(wrongPartRec, withIDAndLotID(httptest.NewRequest(http.MethodGet, "/part/3012/lots/8301/edit", nil), 3012, 8301))
	if !strings.Contains(wrongPartRec.Body.String(), "Lot not found for this part") {
		t.Errorf("LotEdit(3012,8301, wrong part): expected \"Lot not found for this part\", got body: %s", wrongPartRec.Body.String())
	}

	// LotUpdate happy path — a throwaway lot, not one of the shared seed lots.
	var throwawayLotID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO lot (part_id, lot_number, lot_description, is_active) VALUES ($1, 'ITEST-LOTUPD', 'orig desc', TRUE) RETURNING id`,
		3007,
	).Scan(&throwawayLotID); err != nil {
		t.Fatalf("seed throwaway lot: %v", err)
	}
	defer smokeExec(ctx, h, `DELETE FROM lot WHERE id=$1`, throwawayLotID)

	updateRec := httptest.NewRecorder()
	h.LotUpdate(updateRec, withIDAndLotID(postForm(fmt.Sprintf("/part/3007/lots/%d", throwawayLotID), url.Values{
		"lot_description": {"new desc"}, "vendor_lot": {"NEWVENDOR123"},
	}), 3007, throwawayLotID))
	assert302(t, "LotUpdate", updateRec)

	var gotDesc, gotVendor string
	if err := h.queryRowContext(ctx,
		`SELECT lot_description, vendor_lot_number FROM lot WHERE id=$1`, throwawayLotID,
	).Scan(&gotDesc, &gotVendor); err != nil {
		t.Fatalf("select updated lot: %v", err)
	}
	if gotDesc != "new desc" || gotVendor != "NEWVENDOR123" {
		t.Errorf("lot after update: desc=%q vendor=%q, want %q/%q", gotDesc, gotVendor, "new desc", "NEWVENDOR123")
	}

	// Wrong-part guard: POST against the throwaway lot but under a different part id.
	wrongUpdateRec := httptest.NewRecorder()
	h.LotUpdate(wrongUpdateRec, withIDAndLotID(postForm(fmt.Sprintf("/part/3012/lots/%d", throwawayLotID), url.Values{
		"lot_description": {"hacked desc"}, "vendor_lot": {"HACKED"},
	}), 3012, throwawayLotID))
	if !strings.Contains(wrongUpdateRec.Body.String(), "Lot not found for this part") {
		t.Errorf("LotUpdate(wrong part): expected \"Lot not found for this part\", got body: %s", wrongUpdateRec.Body.String())
	}
	var afterDesc string
	if err := h.queryRowContext(ctx,
		`SELECT lot_description FROM lot WHERE id=$1`, throwawayLotID,
	).Scan(&afterDesc); err != nil {
		t.Fatalf("select lot after wrong-part update: %v", err)
	}
	if afterDesc != "new desc" {
		t.Errorf("lot_description after wrong-part update = %q, want unchanged %q (guard should block the write)", afterDesc, "new desc")
	}

	// Invalid lotID: non-numeric route param.
	badReq := postForm("/part/3007/lots/abc", url.Values{})
	badReq.SetPathValue("id", "3007")
	badReq.SetPathValue("lotID", "abc")
	badRec := httptest.NewRecorder()
	h.LotUpdate(badRec, badReq)
	if badRec.Code != http.StatusNotFound || !strings.Contains(badRec.Body.String(), "Page not found.") {
		t.Errorf("LotUpdate(abc): status %d, want 404 \"Page not found.\", got body: %s", badRec.Code, badRec.Body.String())
	}

	tabRec := httptest.NewRecorder()
	h.LotUpdate(tabRec, withIDAndLotID(postForm("/part/3005/lots/1", url.Values{}), 3005, 1))
	if !strings.Contains(tabRec.Body.String(), "does not apply to") {
		t.Errorf("LotUpdate(3005, not lot-tracked): expected tab-not-applicable error, got body: %s", tabRec.Body.String())
	}
}

// Read-only — no cleanup. Covers AllLots (page shell) and AllLotsRows (#411).
func TestIntegration_AllLots(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := httptest.NewRecorder()
	h.AllLots(rec, httptest.NewRequest(http.MethodGet, "/lots", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `data-rows-url="/api/lots/rows"`) {
		t.Fatalf("AllLots: status %d, want 200 with the rows table", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.AllLotsRows(rec, httptest.NewRequest(http.MethodGet, "/api/lots/rows", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("AllLotsRows: status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`"id":8301`, `"id":8302`, `"id":8303`, `"id":8306`, "RAW-1002", "ASM-1003"} {
		if !strings.Contains(body, want) {
			t.Errorf("AllLotsRows: body missing %q", want)
		}
	}
}

// Read-only — no cleanup. Covers AllUnitsRows and AllBuildsRows (#362, #411).
func TestIntegration_AllUnitsAndBuilds(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	for _, tc := range []struct {
		path    string
		handler http.HandlerFunc
		want    []string
	}{
		{"/api/units/rows", h.AllUnitsRows, []string{"SN-3013-001", "SN-3007-A1", "SN-3005-MANUAL-1"}},
		{"/api/builds/rows", h.AllBuildsRows, []string{`"id":8201`, `"id":8202`, `"id":8203`, "ASM-1003"}},
	} {
		rec := httptest.NewRecorder()
		tc.handler(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d, want 200", tc.path, rec.Code)
		}
		for _, want := range tc.want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s: body missing %q", tc.path, want)
			}
		}
	}
}

// Covers PartStockAdjust, reusing the lotBelongsToPart guard already proven above —
// only asserts the handler wires it correctly, not the guard's own true/false logic.
func TestIntegration_PartStockAdjust(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	// Non-lot-tracked happy path: part 3002 (BUY-1001) is never marked lot-tracked in
	// the seed, and BUY is a stockable category so ShowInventory()/partForWrite("transactions")
	// pass regardless of pre-existing ledger activity.
	const nonLotTrackedPart = 3002
	var stockBefore float64
	if err := h.queryRowContext(ctx,
		`SELECT stock_on_hand FROM part WHERE id=$1`, nonLotTrackedPart,
	).Scan(&stockBefore); err != nil {
		t.Fatalf("select stock_on_hand before: %v", err)
	}
	rec := httptest.NewRecorder()
	h.PartStockAdjust(rec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", nonLotTrackedPart), url.Values{
		"qty": {"5"}, "reason": {"itest count correction"}, "txn_date": {"2026-07-01"},
	}), nonLotTrackedPart))
	assert302(t, "PartStockAdjust (non-lot-tracked)", rec)

	var txnID int
	var stockAfter float64
	if err := h.queryRowContext(ctx,
		`SELECT stock_on_hand FROM part WHERE id=$1`, nonLotTrackedPart,
	).Scan(&stockAfter); err != nil {
		t.Fatalf("select stock_on_hand after: %v", err)
	}
	if stockAfter != stockBefore+5 {
		t.Errorf("stock_on_hand after = %v, want %v (before %v + 5)", stockAfter, stockBefore+5, stockBefore)
	}
	var qty float64
	var note string
	var lotIDNull sql.NullInt64
	if err := h.queryRowContext(ctx,
		`SELECT id, qty, note, lot_id FROM inventory_transaction WHERE part_id=$1 AND txn_type='adjustment' ORDER BY id DESC LIMIT 1`,
		nonLotTrackedPart,
	).Scan(&txnID, &qty, &note, &lotIDNull); err != nil {
		t.Fatalf("select new ledger row: %v", err)
	}
	defer func() {
		smokeExec(ctx, h, `DELETE FROM inventory_transaction WHERE id=$1`, txnID)
		smokeExec(ctx, h, `UPDATE part SET stock_on_hand=$1 WHERE id=$2`, stockBefore, nonLotTrackedPart)
	}()
	if qty != 5 || note != "itest count correction" || lotIDNull.Valid {
		t.Errorf("ledger row: qty=%v note=%q lot_id.Valid=%v, want 5/\"itest count correction\"/false", qty, note, lotIDNull.Valid)
	}

	// Missing/zero qty.
	zeroRec := httptest.NewRecorder()
	h.PartStockAdjust(zeroRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", nonLotTrackedPart), url.Values{
		"qty": {"0"}, "reason": {"x"},
	}), nonLotTrackedPart))
	if !strings.Contains(zeroRec.Body.String(), "Enter a non-zero quantity") {
		t.Errorf("PartStockAdjust(qty=0): expected \"Enter a non-zero quantity\", got body: %s", zeroRec.Body.String())
	}

	// Missing reason.
	noReasonRec := httptest.NewRecorder()
	h.PartStockAdjust(noReasonRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", nonLotTrackedPart), url.Values{
		"qty": {"5"},
	}), nonLotTrackedPart))
	if !strings.Contains(noReasonRec.Body.String(), "A reason is required") {
		t.Errorf("PartStockAdjust(no reason): expected \"A reason is required\", got body: %s", noReasonRec.Body.String())
	}

	// Lot-tracked, pick an existing active lot (3007, lot 8301).
	const lotTrackedPart = 3007
	var lotStockBefore float64
	if err := h.queryRowContext(ctx,
		`SELECT stock_on_hand FROM part WHERE id=$1`, lotTrackedPart,
	).Scan(&lotStockBefore); err != nil {
		t.Fatalf("select stock_on_hand before (lot-tracked): %v", err)
	}
	pickRec := httptest.NewRecorder()
	h.PartStockAdjust(pickRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", lotTrackedPart), url.Values{
		"qty": {"3"}, "reason": {"itest"}, "lot_id": {"8301"},
	}), lotTrackedPart))
	assert302(t, "PartStockAdjust (existing lot)", pickRec)

	var pickTxnID int
	var pickLotID int64
	var lotStockAfter float64
	if err := h.queryRowContext(ctx,
		`SELECT stock_on_hand FROM part WHERE id=$1`, lotTrackedPart,
	).Scan(&lotStockAfter); err != nil {
		t.Fatalf("select stock_on_hand after (lot-tracked): %v", err)
	}
	if lotStockAfter != lotStockBefore+3 {
		t.Errorf("stock_on_hand (lot-tracked) after = %v, want %v", lotStockAfter, lotStockBefore+3)
	}
	if err := h.queryRowContext(ctx,
		`SELECT id, lot_id FROM inventory_transaction WHERE part_id=$1 AND txn_type='adjustment' ORDER BY id DESC LIMIT 1`,
		lotTrackedPart,
	).Scan(&pickTxnID, &pickLotID); err != nil {
		t.Fatalf("select new ledger row (lot-tracked): %v", err)
	}
	defer func() {
		smokeExec(ctx, h, `DELETE FROM inventory_transaction WHERE id=$1`, pickTxnID)
		smokeExec(ctx, h, `UPDATE part SET stock_on_hand=$1 WHERE id=$2`, lotStockBefore, lotTrackedPart)
	}()
	if pickLotID != 8301 {
		t.Errorf("ledger row lot_id = %d, want 8301", pickLotID)
	}

	// Lot-tracked, lot belongs to a DIFFERENT part (guard from TestIntegration_LotBelongsToPart).
	wrongLotRec := httptest.NewRecorder()
	h.PartStockAdjust(wrongLotRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", lotTrackedPart), url.Values{
		"qty": {"3"}, "reason": {"itest"}, "lot_id": {"8302"},
	}), lotTrackedPart))
	if !strings.Contains(wrongLotRec.Body.String(), "Selected lot is not an active lot of this part") {
		t.Errorf("PartStockAdjust(wrong-part lot): expected guard message, got body: %s", wrongLotRec.Body.String())
	}
	var afterWrongLotStock float64
	if err := h.queryRowContext(ctx,
		`SELECT stock_on_hand FROM part WHERE id=$1`, lotTrackedPart,
	).Scan(&afterWrongLotStock); err != nil {
		t.Fatalf("select stock_on_hand after wrong-lot attempt: %v", err)
	}
	if afterWrongLotStock != lotStockAfter {
		t.Errorf("stock_on_hand changed after blocked wrong-lot adjustment: before=%v after=%v", lotStockAfter, afterWrongLotStock)
	}

	// Both lot_id and new_lot_number set.
	bothRec := httptest.NewRecorder()
	h.PartStockAdjust(bothRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", lotTrackedPart), url.Values{
		"qty": {"1"}, "reason": {"itest"}, "lot_id": {"8301"}, "new_lot_number": {"ITEST-BOTH"},
	}), lotTrackedPart))
	if !strings.Contains(bothRec.Body.String(), "Choose an existing lot or enter a new lot number, not both") {
		t.Errorf("PartStockAdjust(both lot_id+new_lot_number): expected guard message, got body: %s", bothRec.Body.String())
	}

	// Neither lot_id nor new_lot_number set.
	neitherRec := httptest.NewRecorder()
	h.PartStockAdjust(neitherRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", lotTrackedPart), url.Values{
		"qty": {"1"}, "reason": {"itest"},
	}), lotTrackedPart))
	if !strings.Contains(neitherRec.Body.String(), "select a lot or enter a new lot number") {
		t.Errorf("PartStockAdjust(no lot fields): expected guard message, got body: %s", neitherRec.Body.String())
	}

	// new_lot_number creates a brand-new lot inline.
	newLotNumber := "ITEST-NEWLOT-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	newLotRec := httptest.NewRecorder()
	h.PartStockAdjust(newLotRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", lotTrackedPart), url.Values{
		"qty": {"2"}, "reason": {"itest new lot"}, "new_lot_number": {newLotNumber},
	}), lotTrackedPart))
	assert302(t, "PartStockAdjust (new lot)", newLotRec)

	var newLotID int
	if err := h.queryRowContext(ctx,
		`SELECT id FROM lot WHERE part_id=$1 AND lot_number=$2`, lotTrackedPart, newLotNumber,
	).Scan(&newLotID); err != nil {
		t.Fatalf("select new lot: %v", err)
	}
	var newLotDesc string
	if err := h.queryRowContext(ctx,
		`SELECT lot_description FROM lot WHERE id=$1`, newLotID,
	).Scan(&newLotDesc); err != nil {
		t.Fatalf("select new lot description: %v", err)
	}
	if newLotDesc != "Manual entry" {
		t.Errorf("new lot description = %q, want %q", newLotDesc, "Manual entry")
	}
	var newLotTxnID int
	var newLotTxnLotID int64
	if err := h.queryRowContext(ctx,
		`SELECT id, lot_id FROM inventory_transaction WHERE part_id=$1 AND txn_type='adjustment' ORDER BY id DESC LIMIT 1`,
		lotTrackedPart,
	).Scan(&newLotTxnID, &newLotTxnLotID); err != nil {
		t.Fatalf("select new-lot ledger row: %v", err)
	}
	defer func() {
		smokeExec(ctx, h, `DELETE FROM inventory_transaction WHERE id=$1`, newLotTxnID)
		smokeExec(ctx, h, `DELETE FROM lot WHERE id=$1`, newLotID)
		smokeExec(ctx, h, `UPDATE part SET stock_on_hand=stock_on_hand-2 WHERE id=$1`, lotTrackedPart)
	}()
	if int(newLotTxnLotID) != newLotID {
		t.Errorf("new-lot ledger row lot_id = %d, want %d", newLotTxnLotID, newLotID)
	}

	// Invalid lot_id (non-numeric).
	invalidLotRec := httptest.NewRecorder()
	h.PartStockAdjust(invalidLotRec, withID(postForm(fmt.Sprintf("/part/%d/adjust-stock", lotTrackedPart), url.Values{
		"qty": {"1"}, "reason": {"itest"}, "lot_id": {"abc"},
	}), lotTrackedPart))
	if !strings.Contains(invalidLotRec.Body.String(), "Invalid lot selection") {
		t.Errorf("PartStockAdjust(invalid lot_id): expected \"Invalid lot selection\", got body: %s", invalidLotRec.Body.String())
	}
}

// TestIntegration_ResolveAttachmentFileInput exercises resolveAttachmentFileInput's
// manual-link, import, move, collision, link-existing, replace-in-place, and
// part-not-found branches (#809).

// seedThrowawayPart inserts a throwaway ITEST-prefixed part row (raw SQL, no
// handler round-trip) and returns its id, its part_number, and a cleanup that
// hard-deletes it. Shared by the #809/#821 attachment tests below, which all
// need a real part row but not the full PartsCreate handler flow that
// smoke_post_test.go's seedPart drives.
func seedThrowawayPart(t *testing.T, h *Handler, ctx context.Context, issue string) (id int, partNumber string, cleanup func()) {
	t.Helper()
	partNumber = "ITEST-" + issue + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := h.queryRowContext(ctx,
		`INSERT INTO part (part_number, revision, description, release_status, is_active) VALUES ($1, 'A', 'Integration Test Part', 'U', TRUE) RETURNING id`,
		partNumber,
	).Scan(&id); err != nil {
		t.Fatalf("seed part: %v", err)
	}
	return id, partNumber, func() {
		_, _ = h.execContext(ctx, `DELETE FROM part WHERE id=$1`, id)
	}
}

// seedThrowawayAttachment inserts a throwaway part_attachment row (via
// InsertReturningID)
// and returns its id and a cleanup that hard-deletes it. Shared by the
// #809/#821 attachment tests below.
func seedThrowawayAttachment(t *testing.T, h *Handler, ctx context.Context, partID int, fileName, category string) (id int, cleanup func()) {
	t.Helper()
	if err := h.queryRowContext(ctx, `INSERT INTO part_attachment (part_id, file_name, category, sort_order) VALUES ($1,$2,$3,1) RETURNING id`, partID, fileName, category).Scan(&id); err != nil {
		t.Fatalf("seed part_attachment: %v", err)
	}
	return id, func() {
		_, _ = h.execContext(ctx, `DELETE FROM part_attachment WHERE id=$1`, id)
	}
}

// deletePartAttachments hard-deletes every part_attachment row of a part. It clears
// the part's primary_attachment_id first: handler-created attachments now auto-set
// the primary (#121), and part.primary_attachment_id has a plain FK to the row.
func deletePartAttachments(ctx context.Context, h *Handler, partID int) {
	_, _ = h.execContext(ctx, `UPDATE part SET primary_attachment_id=NULL WHERE id=$1`, partID)
	_, _ = h.execContext(ctx, `DELETE FROM part_attachment WHERE part_id=$1`, partID)
}

// deleteAttachmentRow / deleteCompanyAttachmentRow hard-delete one attachment row,
// clearing any parent primary pointer at it first (see deletePartAttachments).
func deleteAttachmentRow(ctx context.Context, h *Handler, attID int) {
	_, _ = h.execContext(ctx, `UPDATE part SET primary_attachment_id=NULL WHERE primary_attachment_id=$1`, attID)
	_, _ = h.execContext(ctx, `DELETE FROM part_attachment WHERE id=$1`, attID)
}

func deleteCompanyAttachmentRow(ctx context.Context, h *Handler, attID int) {
	_, _ = h.execContext(ctx, `UPDATE company SET primary_attachment_id=NULL WHERE primary_attachment_id=$1`, attID)
	_, _ = h.execContext(ctx, `DELETE FROM company_attachment WHERE supplier_attachment_id=$1`, attID)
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

func TestIntegration_ResolveAttachmentFileInput(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	partID, partNumber, partCleanup := seedThrowawayPart(t, h, ctx, "809")
	defer partCleanup()
	wantName := buildAttachmentFileName(partNumber, "A", "Integration Test Part", "Datasheet", ".txt")

	t.Run("manual_filfilename_no_import", func(t *testing.T) {
		req := postForm("/x", url.Values{"FILFileName": {"http://example.com/foo.pdf"}})
		result := h.resolveAttachmentFileInput(ctx, req, 999999999, "A", "Datasheet", "", "", nil, true)
		if result.FileName != urlutil.NormalizeLink("http://example.com/foo.pdf") {
			t.Errorf("FileName = %q, want normalized manual link", result.FileName)
		}
		if result.Collision != nil || result.ErrMsg != "" {
			t.Errorf("unexpected side fields: %+v", result)
		}
	})

	t.Run("doc_control_root_not_configured", func(t *testing.T) {
		orig := h.cfg().DocControlRoot
		h.cfg().DocControlRoot = ""
		defer func() { h.cfg().DocControlRoot = orig }()
		req := postMultipart(t, "/x", url.Values{}, "upload_file", "path.txt", []byte("x"))
		upload := multipartUploadSource(attachmentUploads(req, "upload_file")[0])
		result := h.resolveAttachmentFileInput(ctx, req, partID, "A", "Datasheet", "", "", &upload, true)
		if result.ErrMsg != "DOC_CONTROL_ROOT is not configured; cannot import files." {
			t.Errorf("ErrMsg = %q", result.ErrMsg)
		}
	})

	t.Run("fresh_import_copy", func(t *testing.T) {
		docRoot := tempDocControlRoot(t, h)
		req := postMultipart(t, "/x", url.Values{}, "upload_file", "test.txt", []byte("hello world"))
		upload := multipartUploadSource(attachmentUploads(req, "upload_file")[0])
		result := h.resolveAttachmentFileInput(ctx, req, partID, "A", "Datasheet", "", "", &upload, true)
		if result.ErrMsg != "" {
			t.Fatalf("unexpected ErrMsg: %s", result.ErrMsg)
		}
		if result.FileName != "LOCAL:"+wantName {
			t.Errorf("FileName = %q, want %q", result.FileName, "LOCAL:"+wantName)
		}
		gotBytes, err := os.ReadFile(filepath.Join(docRoot, wantName))
		if err != nil {
			t.Fatalf("read copied file: %v", err)
		}
		if string(gotBytes) != "hello world" {
			t.Errorf("copied file contents = %q, want %q", gotBytes, "hello world")
		}
	})

	t.Run("import_collision", func(t *testing.T) {
		docRoot := tempDocControlRoot(t, h)
		if err := os.WriteFile(filepath.Join(docRoot, wantName), []byte("original bytes"), 0644); err != nil {
			t.Fatalf("pre-create target: %v", err)
		}
		req := postMultipart(t, "/x", url.Values{}, "upload_file", "test.txt", []byte("new bytes"))
		upload := multipartUploadSource(attachmentUploads(req, "upload_file")[0])
		result := h.resolveAttachmentFileInput(ctx, req, partID, "A", "Datasheet", "", "", &upload, true)
		if result.Collision == nil {
			t.Fatalf("expected Collision, got nil (result=%+v)", result)
		}
		if result.Collision["Name"] != wantName {
			t.Errorf("Collision = %+v, want Name=%q", result.Collision, wantName)
		}
		if result.FileName != "" {
			t.Errorf("expected empty FileName on collision, got %+v", result)
		}
		gotBytes, err := os.ReadFile(filepath.Join(docRoot, wantName))
		if err != nil {
			t.Fatalf("read target: %v", err)
		}
		if string(gotBytes) != "original bytes" {
			t.Errorf("target file was modified: got %q, want %q", gotBytes, "original bytes")
		}
	})

	t.Run("link_existing_skips_copy", func(t *testing.T) {
		docRoot := tempDocControlRoot(t, h)
		if err := os.WriteFile(filepath.Join(docRoot, wantName), []byte("hello"), 0644); err != nil {
			t.Fatalf("pre-create target: %v", err)
		}
		req := postForm("/x", url.Values{"link_existing": {"1"}, "link_name": {wantName}})
		result := h.resolveAttachmentFileInput(ctx, req, partID, "A", "Datasheet", "", "", nil, true)
		if result.FileName != "LOCAL:"+wantName {
			t.Errorf("FileName = %q, want %q", result.FileName, "LOCAL:"+wantName)
		}
		gotBytes, err := os.ReadFile(filepath.Join(docRoot, wantName))
		if err != nil || string(gotBytes) != "hello" {
			t.Errorf("linked file bytes changed: got %q err %v, want unchanged %q", gotBytes, err, "hello")
		}
	})

	t.Run("link_existing_rejects_path_traversal", func(t *testing.T) {
		tempDocControlRoot(t, h)
		req := postForm("/x", url.Values{"link_existing": {"1"}, "link_name": {`..\..\evil.txt`}})
		result := h.resolveAttachmentFileInput(ctx, req, partID, "A", "Datasheet", "", "", nil, true)
		if result.ErrMsg == "" {
			t.Fatalf("expected ErrMsg for path-traversal link_name, got %+v", result)
		}
	})

	t.Run("replace_name_uses_replace_local_file", func(t *testing.T) {
		docRoot := tempDocControlRoot(t, h)
		if err := os.WriteFile(filepath.Join(docRoot, wantName), []byte("old bytes"), 0644); err != nil {
			t.Fatalf("pre-create target: %v", err)
		}
		req := postMultipart(t, "/x", url.Values{}, "upload_file", "test.txt", []byte("new bytes"))
		upload := multipartUploadSource(attachmentUploads(req, "upload_file")[0])
		result := h.resolveAttachmentFileInput(ctx, req, partID, "A", "Datasheet", "", wantName, &upload, true)
		if result.Collision != nil {
			t.Errorf("expected no Collision, got %+v", result.Collision)
		}
		if result.FileName != "LOCAL:"+wantName {
			t.Errorf("FileName = %q, want %q", result.FileName, "LOCAL:"+wantName)
		}
		gotBytes, err := os.ReadFile(filepath.Join(docRoot, wantName))
		if err != nil {
			t.Fatalf("read target: %v", err)
		}
		if string(gotBytes) != "new bytes" {
			t.Errorf("target file contents = %q, want %q (should be swapped in place)", gotBytes, "new bytes")
		}
	})

	t.Run("part_not_found", func(t *testing.T) {
		tempDocControlRoot(t, h)
		req := postMultipart(t, "/x", url.Values{}, "upload_file", "path.txt", []byte("x"))
		upload := multipartUploadSource(attachmentUploads(req, "upload_file")[0])
		result := h.resolveAttachmentFileInput(ctx, req, 999999999, "A", "Datasheet", "", "", &upload, true)
		if !strings.HasPrefix(result.ErrMsg, "Error loading part: ") {
			t.Errorf("ErrMsg = %q, want prefix %q", result.ErrMsg, "Error loading part: ")
		}
	})
}

// TestIntegration_AttachmentDuplicateHash exercises the #71 content-hash
// dedup flow end to end: hash populated on create, a duplicate link warned
// on (not saved) and dismissible via confirm_duplicate, soft-deleted rows
// excluded from comparison, a metadata-only edit leaving hash untouched, and
// part_attachment/company_attachment checked independently of each other.
func TestIntegration_AttachmentDuplicateHash(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	link := "http://example.test/dup-71-" + strconv.FormatInt(time.Now().UnixNano(), 10)

	partA, _, cleanupA := seedThrowawayPart(t, h, ctx, "71a")
	defer cleanupA()
	partB, _, cleanupB := seedThrowawayPart(t, h, ctx, "71b")
	defer cleanupB()
	partC, _, cleanupC := seedThrowawayPart(t, h, ctx, "71c")
	defer cleanupC()

	attVals := url.Values{"FILFileName": {link}, "FILPNRev": {"A"}, "category": {"itest-71"}}

	// 1. First create succeeds and gets a hash.
	rec := httptest.NewRecorder()
	h.PartAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/part/%d/attachments", partA), attVals), partA))
	assert302(t, "PartAttachmentCreate (first)", rec)

	var attIDA int
	if err := h.queryRowContext(ctx,
		`SELECT MAX(id) FROM part_attachment WHERE part_id=$1`, partA,
	).Scan(&attIDA); err != nil || attIDA == 0 {
		t.Fatalf("could not retrieve first attachment id: %v", err)
	}
	defer func() {
		deleteAttachmentRow(ctx, h, attIDA)
	}()

	var hashA sql.NullString
	if err := h.queryRowContext(ctx,
		`SELECT hash FROM part_attachment WHERE id=$1`, attIDA,
	).Scan(&hashA); err != nil {
		t.Fatalf("select hash: %v", err)
	}
	if !hashA.Valid || len(hashA.String) != 64 {
		t.Fatalf("hash after first create = %+v, want a 64-char hash", hashA)
	}

	// 2. company_attachment is checked independently of part_attachment: the
	// same link is not flagged there even while rowA is active.
	companyName := "ITEST-71-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	var companyID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO company (name, is_active) VALUES ($1,TRUE) RETURNING id`, companyName,
	).Scan(&companyID); err != nil {
		t.Fatalf("seed company: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM company WHERE id=$1`, companyID)
	}()

	rec = httptest.NewRecorder()
	h.SupplierAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/supplier/%d/attachments", companyID),
		url.Values{"file_path": {link}}), companyID))
	assert302(t, "SupplierAttachmentCreate (cross-table independence)", rec)

	var companyAttID int
	if err := h.queryRowContext(ctx,
		`SELECT MAX(supplier_attachment_id) FROM company_attachment WHERE supplier_id=$1`, companyID,
	).Scan(&companyAttID); err != nil || companyAttID == 0 {
		t.Fatalf("could not retrieve company attachment id: %v", err)
	}
	defer func() {
		deleteCompanyAttachmentRow(ctx, h, companyAttID)
	}()

	// 3. Same URL on a different part is flagged, not saved.
	rec = httptest.NewRecorder()
	h.PartAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/part/%d/attachments", partB), attVals), partB))
	assertStatus(t, "PartAttachmentCreate (duplicate)", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "identical to an attachment") {
		t.Errorf("expected duplicate-warning banner text, got body: %s", rec.Body.String())
	}
	var countB int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM part_attachment WHERE part_id=$1`, partB,
	).Scan(&countB); err != nil {
		t.Fatalf("count part B attachments: %v", err)
	}
	if countB != 0 {
		t.Errorf("part B attachment count = %d, want 0 (duplicate must not be saved)", countB)
	}

	// 4. Re-posting with confirm_duplicate=1 saves it, with the same hash.
	confirmVals := url.Values{"FILFileName": {link}, "FILPNRev": {"A"}, "category": {"itest-71"}, "confirm_duplicate": {"1"}}
	rec = httptest.NewRecorder()
	h.PartAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/part/%d/attachments", partB), confirmVals), partB))
	assert302(t, "PartAttachmentCreate (confirm_duplicate)", rec)

	var attIDB int
	var hashB sql.NullString
	if err := h.queryRowContext(ctx,
		`SELECT id, hash FROM part_attachment WHERE part_id=$1`, partB,
	).Scan(&attIDB, &hashB); err != nil {
		t.Fatalf("select part B attachment: %v", err)
	}
	defer func() {
		deleteAttachmentRow(ctx, h, attIDB)
	}()
	if hashB.String != hashA.String {
		t.Errorf("hash after confirm_duplicate = %q, want %q (same link)", hashB.String, hashA.String)
	}

	// 5. Soft-deleting every existing active row with this hash means a new
	// create with the same link is no longer flagged.
	if _, err := h.execContext(ctx,
		`UPDATE part_attachment SET is_active=FALSE WHERE id IN ($1,$2)`,
		attIDA, attIDB,
	); err != nil {
		t.Fatalf("soft-delete attIDA/attIDB: %v", err)
	}

	rec = httptest.NewRecorder()
	h.PartAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/part/%d/attachments", partC), attVals), partC))
	assert302(t, "PartAttachmentCreate (after soft-delete)", rec)

	var attIDC int
	if err := h.queryRowContext(ctx,
		`SELECT MAX(id) FROM part_attachment WHERE part_id=$1`, partC,
	).Scan(&attIDC); err != nil || attIDC == 0 {
		t.Fatalf("could not retrieve third attachment id: %v", err)
	}
	defer func() {
		deleteAttachmentRow(ctx, h, attIDC)
	}()

	// 6. A metadata-only edit (comment change, same link) leaves hash untouched.
	var hashCBefore sql.NullString
	if err := h.queryRowContext(ctx,
		`SELECT hash FROM part_attachment WHERE id=$1`, attIDC,
	).Scan(&hashCBefore); err != nil {
		t.Fatalf("select hash before update: %v", err)
	}

	rec = httptest.NewRecorder()
	h.PartAttachmentUpdate(rec, withIDAndAttID(postForm(fmt.Sprintf("/part/%d/attachments/%d", partC, attIDC),
		url.Values{"FILFileName": {link}, "FILPNRev": {"A"}, "category": {"itest-71"}, "comment": {"metadata only"}}),
		partC, attIDC))
	assert302(t, "PartAttachmentUpdate (metadata only)", rec)

	var hashCAfter sql.NullString
	if err := h.queryRowContext(ctx,
		`SELECT hash FROM part_attachment WHERE id=$1`, attIDC,
	).Scan(&hashCAfter); err != nil {
		t.Fatalf("select hash after update: %v", err)
	}
	if hashCAfter.String != hashCBefore.String {
		t.Errorf("hash changed after metadata-only edit: before %q, after %q", hashCBefore.String, hashCAfter.String)
	}

	// 7. Replacing a file's content in place — a re-upload that happens to
	// generate the same name as the current file (same part/rev/category/ext)
	// — must still recompute hash, even though the file_name column itself
	// doesn't change.
	partD, _, cleanupD := seedThrowawayPart(t, h, ctx, "71d")
	defer cleanupD()
	tempDocControlRoot(t, h)

	rec = httptest.NewRecorder()
	h.PartAttachmentCreate(rec, withID(postMultipart(t, fmt.Sprintf("/part/%d/attachments", partD),
		url.Values{"FILPNRev": {"A"}, "category": {"itest-71-inplace"}}, "upload_file", "orig.txt", []byte("original bytes")),
		partD))
	assert302(t, "PartAttachmentCreate (file, for in-place replace test)", rec)

	var attIDD int
	var hashDBefore sql.NullString
	if err := h.queryRowContext(ctx,
		`SELECT id, hash FROM part_attachment WHERE part_id=$1`, partD,
	).Scan(&attIDD, &hashDBefore); err != nil {
		t.Fatalf("select part D attachment: %v", err)
	}
	defer func() {
		deleteAttachmentRow(ctx, h, attIDD)
	}()

	rec = httptest.NewRecorder()
	h.PartAttachmentUpdate(rec, withIDAndAttID(postMultipart(t, fmt.Sprintf("/part/%d/attachments/%d", partD, attIDD),
		url.Values{"FILPNRev": {"A"}, "category": {"itest-71-inplace"}}, "upload_file", "new.txt", []byte("replaced bytes")),
		partD, attIDD))
	assert302(t, "PartAttachmentUpdate (in-place replace)", rec)

	var hashDAfter sql.NullString
	if err := h.queryRowContext(ctx,
		`SELECT hash FROM part_attachment WHERE id=$1`, attIDD,
	).Scan(&hashDAfter); err != nil {
		t.Fatalf("select hash after in-place replace: %v", err)
	}
	wantHash := hashBytes([]byte("replaced bytes"))
	if hashDAfter.String != wantHash {
		t.Errorf("hash after in-place replace = %q, want %q (sha256 of new content, not %q)", hashDAfter.String, wantHash, hashDBefore.String)
	}
}

// TestIntegration_AttachmentCreateEmptyFileNameNoop exercises (#442): canceling
// a duplicate-hash warning on a manually-linked (non-imported) file/URL posts
// back with no FILFileName (the Cancel form has no discard_import field for
// that case), and PartAttachmentCreate must treat that as a no-op rather than
// inserting a blank attachment row.
func TestIntegration_AttachmentCreateEmptyFileNameNoop(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	partID, _, cleanupPart := seedThrowawayPart(t, h, ctx, "442")
	defer cleanupPart()

	var countBefore int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM part_attachment WHERE part_id=$1`, partID,
	).Scan(&countBefore); err != nil {
		t.Fatalf("count before: %v", err)
	}

	rec := httptest.NewRecorder()
	h.PartAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/part/%d/attachments", partID), url.Values{}), partID))
	assert302(t, "PartAttachmentCreate (empty FILFileName, cancel no-op)", rec)

	var countAfter int
	if err := h.queryRowContext(ctx,
		`SELECT COUNT(*) FROM part_attachment WHERE part_id=$1`, partID,
	).Scan(&countAfter); err != nil {
		t.Fatalf("count after: %v", err)
	}
	if countAfter != countBefore {
		t.Errorf("part_attachment count after empty-FILFileName post = %d, want %d (no row inserted)", countAfter, countBefore)
	}
}

// TestIntegration_DeleteAttachmentFileIfUnshared exercises the shared-attachment
// consolidation-on-delete check for both the part_attachment and company_attachment
// tables (#809) — in particular the orphan-risk case: a file still referenced by
// another active row must survive deletion of this row's reference to it.
func TestIntegration_DeleteAttachmentFileIfUnshared(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	seedPart := func(t *testing.T) (partID int, cleanup func()) {
		id, _, cl := seedThrowawayPart(t, h, ctx, "809")
		return id, cl
	}
	seedAttachment := func(t *testing.T, partID int, fileName string) (attID int, cleanup func()) {
		return seedThrowawayAttachment(t, h, ctx, partID, fileName, "Test")
	}

	t.Run("not_shared_removes_file", func(t *testing.T) {
		docRoot := t.TempDir()
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		const name = "unshared.txt"
		attID, cleanupAtt := seedAttachment(t, partID, "LOCAL:"+name)
		defer cleanupAtt()
		if err := os.WriteFile(filepath.Join(docRoot, name), []byte("x"), 0644); err != nil {
			t.Fatalf("write file: %v", err)
		}
		if err := deleteAttachmentFileIfUnshared(ctx, h.attachments().PartFileInUse, attID, "LOCAL:"+name, docRoot, name); err != nil {
			t.Fatalf("deleteAttachmentFileIfUnshared: %v", err)
		}
		if _, err := os.Stat(filepath.Join(docRoot, name)); !os.IsNotExist(err) {
			t.Errorf("expected file removed, stat err = %v", err)
		}
	})

	t.Run("shared_preserves_file", func(t *testing.T) {
		docRoot := t.TempDir()
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		const name = "shared.txt"
		att1, cleanup1 := seedAttachment(t, partID, "LOCAL:"+name)
		defer cleanup1()
		_, cleanup2 := seedAttachment(t, partID, "LOCAL:"+name)
		defer cleanup2()
		if err := os.WriteFile(filepath.Join(docRoot, name), []byte("x"), 0644); err != nil {
			t.Fatalf("write file: %v", err)
		}
		if err := deleteAttachmentFileIfUnshared(ctx, h.attachments().PartFileInUse, att1, "LOCAL:"+name, docRoot, name); err != nil {
			t.Fatalf("deleteAttachmentFileIfUnshared: %v", err)
		}
		if _, err := os.Stat(filepath.Join(docRoot, name)); err != nil {
			t.Errorf("expected file preserved (still shared), stat err = %v", err)
		}
	})

	t.Run("inactive_sharer_does_not_count", func(t *testing.T) {
		docRoot := t.TempDir()
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		const name = "inactive-sharer.txt"
		att1, cleanup1 := seedAttachment(t, partID, "LOCAL:"+name)
		defer cleanup1()
		att2, cleanup2 := seedAttachment(t, partID, "LOCAL:"+name)
		defer cleanup2()
		if _, err := h.execContext(ctx, `UPDATE part_attachment SET is_active=FALSE WHERE id=$1`, att2); err != nil {
			t.Fatalf("soft-delete second row: %v", err)
		}
		if err := os.WriteFile(filepath.Join(docRoot, name), []byte("x"), 0644); err != nil {
			t.Fatalf("write file: %v", err)
		}
		if err := deleteAttachmentFileIfUnshared(ctx, h.attachments().PartFileInUse, att1, "LOCAL:"+name, docRoot, name); err != nil {
			t.Fatalf("deleteAttachmentFileIfUnshared: %v", err)
		}
		if _, err := os.Stat(filepath.Join(docRoot, name)); !os.IsNotExist(err) {
			t.Errorf("expected file removed (inactive sharer shouldn't count), stat err = %v", err)
		}
	})

	t.Run("already_gone_file_not_error", func(t *testing.T) {
		docRoot := t.TempDir()
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		const name = "never-existed.txt"
		attID, cleanupAtt := seedAttachment(t, partID, "LOCAL:"+name)
		defer cleanupAtt()
		if err := deleteAttachmentFileIfUnshared(ctx, h.attachments().PartFileInUse, attID, "LOCAL:"+name, docRoot, name); err != nil {
			t.Errorf("expected nil error for already-gone file, got %v", err)
		}
	})

	t.Run("table_agnostic_supplier_side", func(t *testing.T) {
		docRoot := t.TempDir()
		supplierName := "ITEST-809-" + strconv.FormatInt(time.Now().UnixNano(), 10)
		var supplierID int
		if err := h.queryRowContext(ctx,
			`INSERT INTO company (name, is_active) VALUES ($1,TRUE) RETURNING id`, supplierName,
		).Scan(&supplierID); err != nil {
			t.Fatalf("seed company: %v", err)
		}
		const name = "supplier-file.txt"
		var attID int
		if err := h.queryRowContext(ctx,
			`INSERT INTO company_attachment (supplier_id, file_path) VALUES ($1,$2) RETURNING supplier_attachment_id`,
			supplierID, "LOCAL:"+name,
		).Scan(&attID); err != nil {
			t.Fatalf("seed company_attachment: %v", err)
		}
		defer func() {
			_, _ = h.execContext(ctx, `DELETE FROM company_attachment WHERE supplier_attachment_id=$1`, attID)
			_, _ = h.execContext(ctx, `DELETE FROM company WHERE id=$1`, supplierID)
		}()
		if err := os.WriteFile(filepath.Join(docRoot, name), []byte("x"), 0644); err != nil {
			t.Fatalf("write file: %v", err)
		}
		if err := deleteAttachmentFileIfUnshared(ctx, h.attachments().CompanyFileInUse, attID, "LOCAL:"+name, docRoot, name); err != nil {
			t.Fatalf("deleteAttachmentFileIfUnshared: %v", err)
		}
		if _, err := os.Stat(filepath.Join(docRoot, name)); !os.IsNotExist(err) {
			t.Errorf("expected file removed, stat err = %v", err)
		}
	})
}

// TestIntegration_SetPrimaryAttachment exercises SetPartPrimary / SetCompanyPrimary set/clear
// logic for both the part and supplier (company) primary-attachment pointer (#809).
func TestIntegration_SetPrimaryAttachment(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	t.Run("set_and_clear_on_part", func(t *testing.T) {
		partID, _, partCleanup := seedThrowawayPart(t, h, ctx, "809")
		defer partCleanup()
		attID, attCleanup := seedThrowawayAttachment(t, h, ctx, partID, "LOCAL:primary-test.txt", "Test")
		defer attCleanup()

		if err := h.attachments().SetPartPrimary(ctx, partID, &attID); err != nil {
			t.Fatalf("SetPartPrimary(set): %v", err)
		}
		var gotPrimary sql.NullInt64
		if err := h.queryRowContext(ctx, `SELECT primary_attachment_id FROM part WHERE id=$1`, partID).Scan(&gotPrimary); err != nil {
			t.Fatalf("select primary_attachment_id: %v", err)
		}
		if !gotPrimary.Valid || int(gotPrimary.Int64) != attID {
			t.Errorf("primary_attachment_id = %+v, want %d", gotPrimary, attID)
		}

		if err := h.attachments().SetPartPrimary(ctx, partID, nil); err != nil {
			t.Fatalf("SetPartPrimary(clear): %v", err)
		}
		if err := h.queryRowContext(ctx, `SELECT primary_attachment_id FROM part WHERE id=$1`, partID).Scan(&gotPrimary); err != nil {
			t.Fatalf("select primary_attachment_id after clear: %v", err)
		}
		if gotPrimary.Valid {
			t.Errorf("primary_attachment_id = %+v after clear, want NULL", gotPrimary)
		}
	})

	t.Run("set_on_supplier", func(t *testing.T) {
		supplierName := "ITEST-809-" + strconv.FormatInt(time.Now().UnixNano(), 10)
		var supplierID int
		if err := h.queryRowContext(ctx,
			`INSERT INTO company (name, is_active) VALUES ($1,TRUE) RETURNING id`, supplierName,
		).Scan(&supplierID); err != nil {
			t.Fatalf("seed company: %v", err)
		}
		var attID int
		defer func() {
			_, _ = h.execContext(ctx, `DELETE FROM company_attachment WHERE supplier_attachment_id=$1`, attID)
			_, _ = h.execContext(ctx, `DELETE FROM company WHERE id=$1`, supplierID)
		}()
		if err := h.queryRowContext(ctx,
			`INSERT INTO company_attachment (supplier_id, file_path) VALUES ($1,$2) RETURNING supplier_attachment_id`,
			supplierID, "LOCAL:supplier-primary-test.txt",
		).Scan(&attID); err != nil {
			t.Fatalf("seed company_attachment: %v", err)
		}

		if err := h.attachments().SetCompanyPrimary(ctx, supplierID, &attID); err != nil {
			t.Fatalf("SetCompanyPrimary: %v", err)
		}
		var gotPrimary sql.NullInt64
		if err := h.queryRowContext(ctx, `SELECT primary_attachment_id FROM company WHERE id=$1`, supplierID).Scan(&gotPrimary); err != nil {
			t.Fatalf("select primary_attachment_id: %v", err)
		}
		if !gotPrimary.Valid || int(gotPrimary.Int64) != attID {
			t.Errorf("primary_attachment_id = %+v, want %d", gotPrimary, attID)
		}
	})

	t.Run("noop_on_nonexistent_parent", func(t *testing.T) {
		if err := h.attachments().SetPartPrimary(ctx, 999999999, nil); err != nil {
			t.Errorf("expected nil error for nonexistent parentID, got %v", err)
		}
	})
}

// TestIntegration_AutoPrimaryAttachment covers #121: the first attachment on a part
// or supplier becomes its primary, later ones don't displace it, and deleting the
// primary promotes the next active attachment (or clears it when none remain).
func TestIntegration_AutoPrimaryAttachment(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	primaryOf := func(t *testing.T, table string, id int) sql.NullInt64 {
		t.Helper()
		var p sql.NullInt64
		if err := h.queryRowContext(ctx, fmt.Sprintf(`SELECT primary_attachment_id FROM %s WHERE id=$1`, table), id).Scan(&p); err != nil {
			t.Fatalf("select primary_attachment_id: %v", err)
		}
		return p
	}
	wantPrimary := func(t *testing.T, label, table string, id int, want int) {
		t.Helper()
		got := primaryOf(t, table, id)
		if want == 0 {
			if got.Valid {
				t.Errorf("%s: primary = %d, want NULL", label, got.Int64)
			}
			return
		}
		if !got.Valid || int(got.Int64) != want {
			t.Errorf("%s: primary = %+v, want %d", label, got, want)
		}
	}

	t.Run("part", func(t *testing.T) {
		partID, _, partCleanup := seedThrowawayPart(t, h, ctx, "121")
		defer partCleanup()
		defer deletePartAttachments(ctx, h, partID)

		insert := func(name, category string) int {
			t.Helper()
			sortOrder := 1
			if err := h.insertAttachmentRow(ctx, partID, name, "A", category, &sortOrder, "", nil, nil, ""); err != nil {
				t.Fatalf("insertAttachmentRow: %v", err)
			}
			var id int
			if err := h.queryRowContext(ctx, `SELECT MAX(id) FROM part_attachment WHERE part_id=$1`, partID).Scan(&id); err != nil {
				t.Fatalf("select new attachment id: %v", err)
			}
			return id
		}
		remove := func(attID int) {
			t.Helper()
			rec := httptest.NewRecorder()
			h.PartAttachmentDelete(rec, withIDAndAttID(
				postForm(fmt.Sprintf("/part/%d/attachments/%d/delete", partID, attID), url.Values{}), partID, attID))
			assert302(t, "PartAttachmentDelete", rec)
		}

		first := insert("LOCAL:auto-primary-1.txt", "Test")
		wantPrimary(t, "after first insert", "part", partID, first)

		second := insert("LOCAL:auto-primary-2.txt", "Test")
		wantPrimary(t, "after second insert", "part", partID, first)

		insert("LOCAL:auto-primary-thumb.png", thumbnailCategory)
		wantPrimary(t, "generated thumbnail does not displace", "part", partID, first)

		remove(first)
		wantPrimary(t, "after deleting primary", "part", partID, second)

		remove(second)
		wantPrimary(t, "only a generated thumbnail left", "part", partID, 0)
	})

	t.Run("supplier", func(t *testing.T) {
		var supplierID int
		if err := h.queryRowContext(ctx,
			`INSERT INTO company (name, is_active) VALUES ($1,TRUE) RETURNING id`,
			"ITEST-121-"+strconv.FormatInt(time.Now().UnixNano(), 10),
		).Scan(&supplierID); err != nil {
			t.Fatalf("seed company: %v", err)
		}
		defer func() {
			_, _ = h.execContext(ctx, `UPDATE company SET primary_attachment_id=NULL WHERE id=$1`, supplierID)
			_, _ = h.execContext(ctx, `DELETE FROM company_attachment WHERE supplier_id=$1`, supplierID)
			_, _ = h.execContext(ctx, `DELETE FROM company WHERE id=$1`, supplierID)
		}()

		insert := func(link string) int {
			t.Helper()
			rec := httptest.NewRecorder()
			h.SupplierAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/supplier/%d/attachments", supplierID),
				url.Values{"file_path": {link}}), supplierID))
			assert302(t, "SupplierAttachmentCreate", rec)
			var id int
			if err := h.queryRowContext(ctx,
				`SELECT MAX(supplier_attachment_id) FROM company_attachment WHERE supplier_id=$1`, supplierID).Scan(&id); err != nil {
				t.Fatalf("select new attachment id: %v", err)
			}
			return id
		}
		remove := func(attID int) {
			t.Helper()
			rec := httptest.NewRecorder()
			h.SupplierAttachmentDelete(rec, withIDAndAttID(
				postForm(fmt.Sprintf("/supplier/%d/attachments/%d/delete", supplierID, attID), url.Values{}), supplierID, attID))
			assert302(t, "SupplierAttachmentDelete", rec)
		}

		first := insert("LOCAL:auto-primary-supplier-1.txt")
		wantPrimary(t, "after first insert", "company", supplierID, first)

		second := insert("LOCAL:auto-primary-supplier-2.txt")
		wantPrimary(t, "after second insert", "company", supplierID, first)

		remove(first)
		wantPrimary(t, "after deleting primary", "company", supplierID, second)

		remove(second)
		wantPrimary(t, "no active attachments left", "company", supplierID, 0)
	})
}

// TestIntegration_APIPartAttachmentName exercises the attachment-name preview
// endpoint's happy path and part-not-found guard (#821).
func TestIntegration_APIPartAttachmentName(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	partID, partNumber, partCleanup := seedThrowawayPart(t, h, ctx, "821")
	defer partCleanup()

	t.Run("happy_path", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet,
			fmt.Sprintf("/api/part/%d/attachment-name?rev=B&category=Drawing&ext=.pdf", partID), nil)
		rec := httptest.NewRecorder()
		h.APIPartAttachmentName(rec, withID(req, partID))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		want := buildAttachmentFileName(partNumber, "B", "Integration Test Part", "Drawing", ".pdf")
		if body.Name != want {
			t.Errorf("name = %q, want %q", body.Name, want)
		}
	})

	t.Run("part_not_found", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/part/999999999/attachment-name", nil)
		rec := httptest.NewRecorder()
		h.APIPartAttachmentName(rec, withID(req, 999999999))
		if rec.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404. body: %s", rec.Code, rec.Body.String())
		}
	})
}

// TestIntegration_APIPartPasteAttachment exercises the clipboard-paste-as-new-
// attachment endpoint: happy path (file write + row insert), config guard,
// decode-error guard, part-not-found guard, and the non-numeric order_id
// leaving sort_order NULL (#821).
func TestIntegration_APIPartPasteAttachment(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const tinyPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

	// seedPart wraps seedThrowawayPart with an extra cleanup step: the
	// APIPartPasteAttachment calls below create their own part_attachment row
	// via the handler (not via seedThrowawayAttachment), so it must be swept up
	// by part_id alongside the part itself.
	seedPart := func(t *testing.T) (partID int, partNumber string, cleanup func()) {
		id, num, partCleanup := seedThrowawayPart(t, h, ctx, "821")
		return id, num, func() {
			deletePartAttachments(ctx, h, id)
			partCleanup()
		}
	}

	postPaste := func(partID int, jsonBody string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/part/%d/paste-attachment", partID), strings.NewReader(jsonBody))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.APIPartPasteAttachment(rec, withID(req, partID))
		return rec
	}

	t.Run("happy_path", func(t *testing.T) {
		tempDocControlRoot(t, h)
		partID, partNumber, cleanupPart := seedPart(t)
		defer cleanupPart()

		rec := postPaste(partID, fmt.Sprintf(`{"image_data":%q,"rev":"B","order_id":"3","comment":"note"}`, tinyPNG))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
		}
		var resp struct {
			OK bool `json:"ok"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK {
			t.Fatalf("response = %s, want ok:true", rec.Body.String())
		}

		wantName := buildAttachmentFileName(partNumber, "B", "Integration Test Part", "Photo", ".png")
		if _, err := os.Stat(filepath.Join(h.cfg().DocControlRoot, wantName)); err != nil {
			t.Fatalf("expected file at %s, stat err = %v", wantName, err)
		}

		var fileName, category, comment sql.NullString
		var sortOrder sql.NullInt64
		if err := h.queryRowContext(ctx,
			`SELECT file_name, category, comment, sort_order FROM part_attachment WHERE part_id=$1`, partID,
		).Scan(&fileName, &category, &comment, &sortOrder); err != nil {
			t.Fatalf("select attachment row: %v", err)
		}
		if fileName.String != "LOCAL:"+wantName {
			t.Errorf("file_name = %q, want %q", fileName.String, "LOCAL:"+wantName)
		}
		if category.String != "Photo" {
			t.Errorf("category = %q, want %q", category.String, "Photo")
		}
		if comment.String != "note" {
			t.Errorf("comment = %q, want %q", comment.String, "note")
		}
		if !sortOrder.Valid || sortOrder.Int64 != 3 {
			t.Errorf("sort_order = %+v, want 3", sortOrder)
		}
	})

	t.Run("doc_control_root_not_configured", func(t *testing.T) {
		orig := h.cfg().DocControlRoot
		h.cfg().DocControlRoot = ""
		defer func() { h.cfg().DocControlRoot = orig }()
		partID, _, cleanupPart := seedPart(t)
		defer cleanupPart()
		rec := postPaste(partID, fmt.Sprintf(`{"image_data":%q}`, tinyPNG))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400. body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("malformed_image_data", func(t *testing.T) {
		tempDocControlRoot(t, h)
		partID, _, cleanupPart := seedPart(t)
		defer cleanupPart()
		rec := postPaste(partID, `{"image_data":"not-a-data-url"}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400. body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("part_not_found", func(t *testing.T) {
		tempDocControlRoot(t, h)
		rec := postPaste(999999999, fmt.Sprintf(`{"image_data":%q}`, tinyPNG))
		if rec.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404. body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("non_numeric_order_id", func(t *testing.T) {
		tempDocControlRoot(t, h)
		partID, _, cleanupPart := seedPart(t)
		defer cleanupPart()
		rec := postPaste(partID, fmt.Sprintf(`{"image_data":%q,"order_id":"abc"}`, tinyPNG))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
		}
		var sortOrder sql.NullInt64
		if err := h.queryRowContext(ctx,
			`SELECT sort_order FROM part_attachment WHERE part_id=$1`, partID,
		).Scan(&sortOrder); err != nil {
			t.Fatalf("select attachment row: %v", err)
		}
		if sortOrder.Valid {
			t.Errorf("sort_order = %+v, want NULL", sortOrder)
		}
	})
}

// TestIntegration_APIPartPasteAttachmentReplace exercises the clipboard-paste-
// replace endpoint: happy path (old file deleted, new file written, row
// updated), the shared-old-file soft-warning path, and its guard clauses (#821).
func TestIntegration_APIPartPasteAttachmentReplace(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const tinyPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

	seedPart := func(t *testing.T) (partID int, cleanup func()) {
		id, _, partCleanup := seedThrowawayPart(t, h, ctx, "821")
		return id, func() {
			deletePartAttachments(ctx, h, id)
			partCleanup()
		}
	}
	seedAttachment := func(t *testing.T, partID int, fileName string) int {
		id, _ := seedThrowawayAttachment(t, h, ctx, partID, fileName, "Photo")
		return id
	}

	postReplace := func(partID, attID int, jsonBody string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost,
			fmt.Sprintf("/api/part/%d/attachments/%d/paste-attachment", partID, attID), strings.NewReader(jsonBody))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.APIPartPasteAttachmentReplace(rec, withIDAndAttID(req, partID, attID))
		return rec
	}

	t.Run("happy_path", func(t *testing.T) {
		docRoot := tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		const oldName = "old-file.png"
		if _, err := writeIntoDocControl(docRoot, oldName, []byte("old bytes")); err != nil {
			t.Fatalf("seed old file: %v", err)
		}
		attID := seedAttachment(t, partID, "LOCAL:"+oldName)

		rec := postReplace(partID, attID, fmt.Sprintf(`{"image_data":%q,"rev":"C","order_id":"2","comment":"new note"}`, tinyPNG))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "warning") {
			t.Errorf("unexpected warning in response: %s", rec.Body.String())
		}

		var fileName, category, comment, rev sql.NullString
		if err := h.queryRowContext(ctx,
			`SELECT file_name, category, comment, part_revision FROM part_attachment WHERE id=$1`, attID,
		).Scan(&fileName, &category, &comment, &rev); err != nil {
			t.Fatalf("select attachment row: %v", err)
		}
		if fileName.String == "LOCAL:"+oldName {
			t.Errorf("file_name unchanged, want updated")
		}
		if category.String != "Photo" || comment.String != "new note" || rev.String != "C" {
			t.Errorf("row = category=%q comment=%q rev=%q, want Photo/new note/C", category.String, comment.String, rev.String)
		}

		if _, err := os.Stat(filepath.Join(docRoot, oldName)); !os.IsNotExist(err) {
			t.Errorf("expected old file removed, stat err = %v", err)
		}
		newName := strings.TrimPrefix(fileName.String, "LOCAL:")
		if _, err := os.Stat(filepath.Join(docRoot, newName)); err != nil {
			t.Errorf("expected new file at %s, stat err = %v", newName, err)
		}
	})

	// deleteAttachmentFileIfUnshared treats "still shared" as success (nil error,
	// file left in place) — the response's "warning" key only fires when that
	// call returns an actual error (e.g. a permission failure removing the file),
	// which sharing is not. So a shared old file is a plain {"ok":true} response;
	// the file being preserved on disk is the meaningful assertion here.
	t.Run("shared_old_file_preserved", func(t *testing.T) {
		docRoot := tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		const sharedName = "shared-file.png"
		if _, err := writeIntoDocControl(docRoot, sharedName, []byte("shared bytes")); err != nil {
			t.Fatalf("seed shared file: %v", err)
		}
		attID := seedAttachment(t, partID, "LOCAL:"+sharedName)
		seedAttachment(t, partID, "LOCAL:"+sharedName) // second row sharing the same file

		rec := postReplace(partID, attID, fmt.Sprintf(`{"image_data":%q}`, tinyPNG))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "warning") {
			t.Errorf("unexpected warning in response: %s", rec.Body.String())
		}
		if _, err := os.Stat(filepath.Join(docRoot, sharedName)); err != nil {
			t.Errorf("expected shared old file preserved, stat err = %v", err)
		}
	})

	t.Run("invalid_attID", func(t *testing.T) {
		tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		req := httptest.NewRequest(http.MethodPost,
			fmt.Sprintf("/api/part/%d/attachments/abc/paste-attachment", partID),
			strings.NewReader(fmt.Sprintf(`{"image_data":%q}`, tinyPNG)))
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("id", strconv.Itoa(partID))
		req.SetPathValue("attID", "abc")
		rec := httptest.NewRecorder()
		h.APIPartPasteAttachmentReplace(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404. body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("doc_control_root_not_configured", func(t *testing.T) {
		orig := h.cfg().DocControlRoot
		h.cfg().DocControlRoot = ""
		defer func() { h.cfg().DocControlRoot = orig }()
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		rec := postReplace(partID, 1, fmt.Sprintf(`{"image_data":%q}`, tinyPNG))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400. body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("attachment_not_found", func(t *testing.T) {
		tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		rec := postReplace(partID, 999999999, fmt.Sprintf(`{"image_data":%q}`, tinyPNG))
		if rec.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404. body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("malformed_image_data", func(t *testing.T) {
		tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		attID := seedAttachment(t, partID, "LOCAL:some-file.png")
		rec := postReplace(partID, attID, `{"image_data":"not-a-data-url"}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400. body: %s", rec.Code, rec.Body.String())
		}
	})
}

// TestIntegration_APIPartGenerateThumbnail exercises real end-to-end PDF-to-PNG
// thumbnail generation (PDFium runs as embedded WASM, no external binary
// needed) against a minimal hand-built one-page PDF: happy path, the #839
// re-run-in-place behavior, and every guard clause (#821).
func TestIntegration_APIPartGenerateThumbnail(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	// Minimal valid one-page PDF (200x300pt MediaBox, no content stream). PDFium's
	// recovery parser rebuilds the object table by scanning for "N G obj" markers
	// when the (deliberately absent/invalid) xref can't be parsed directly.
	minimalPDF := []byte("%PDF-1.1\n" +
		"1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n" +
		"2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n" +
		"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 300]>>endobj\n" +
		"trailer<</Size 4/Root 1 0 R>>\nstartxref\n0\n%%EOF")

	seedPart := func(t *testing.T) (partID int, cleanup func()) {
		id, _, partCleanup := seedThrowawayPart(t, h, ctx, "821")
		return id, func() {
			deletePartAttachments(ctx, h, id)
			partCleanup()
		}
	}
	seedAttachment := func(t *testing.T, partID int, fileName, category string) int {
		id, _ := seedThrowawayAttachment(t, h, ctx, partID, fileName, category)
		return id
	}

	postThumbnail := func(partID, attID int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost,
			fmt.Sprintf("/api/part/%d/attachments/%d/generate-thumbnail", partID, attID), nil)
		rec := httptest.NewRecorder()
		h.APIPartGenerateThumbnail(rec, withIDAndAttID(req, partID, attID))
		return rec
	}

	type generatedRow struct {
		id       int
		fileName string
	}
	checkGenerated := func(t *testing.T, docRoot string, partID int, wantMaxPx map[string]int) map[string]generatedRow {
		t.Helper()
		rows, err := h.queryContext(ctx,
			`SELECT id, category, file_name FROM part_attachment WHERE part_id=$1 AND category IN ($2,$3) AND is_active=TRUE`,
			partID, previewCategory, thumbnailCategory)
		if err != nil {
			t.Fatalf("query generated rows: %v", err)
		}
		defer rows.Close()
		out := map[string]generatedRow{}
		for rows.Next() {
			var id int
			var category, fileName string
			if err := rows.Scan(&id, &category, &fileName); err != nil {
				t.Fatalf("scan generated row: %v", err)
			}
			out[category] = generatedRow{id, fileName}
		}
		for _, cat := range []string{previewCategory, thumbnailCategory} {
			row, ok := out[cat]
			if !ok {
				t.Fatalf("no %s row created", cat)
			}
			name := strings.TrimPrefix(row.fileName, "LOCAL:")
			f, err := os.Open(filepath.Join(docRoot, name))
			if err != nil {
				t.Fatalf("open %s file: %v", cat, err)
			}
			img, err := png.Decode(f)
			f.Close()
			if err != nil {
				t.Fatalf("decode %s image: %v", cat, err)
			}
			b := img.Bounds()
			longEdge := b.Dx()
			if b.Dy() > longEdge {
				longEdge = b.Dy()
			}
			if longEdge > wantMaxPx[cat] {
				t.Errorf("%s long edge = %d, want <= %d", cat, longEdge, wantMaxPx[cat])
			}
		}
		return out
	}

	t.Run("happy_path_and_rerun_in_place", func(t *testing.T) {
		docRoot := tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		const pdfName = "source.pdf"
		if _, err := writeIntoDocControl(docRoot, pdfName, minimalPDF); err != nil {
			t.Fatalf("seed pdf file: %v", err)
		}
		attID := seedAttachment(t, partID, "LOCAL:"+pdfName, "Drawing")

		rec := postThumbnail(partID, attID)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
		}
		wantMaxPx := map[string]int{previewCategory: 800, thumbnailCategory: 250}
		first := checkGenerated(t, docRoot, partID, wantMaxPx)

		// Re-run in place (#839): same two row ids reused, files overwritten with the same names.
		rec = postThumbnail(partID, attID)
		if rec.Code != http.StatusOK {
			t.Fatalf("second run status = %d, want 200. body: %s", rec.Code, rec.Body.String())
		}
		second := checkGenerated(t, docRoot, partID, wantMaxPx)
		for _, cat := range []string{previewCategory, thumbnailCategory} {
			if second[cat].id != first[cat].id {
				t.Errorf("%s: row id changed on re-run: %d -> %d, want same id reused", cat, first[cat].id, second[cat].id)
			}
			if second[cat].fileName != first[cat].fileName {
				t.Errorf("%s: file_name changed on re-run: %q -> %q, want same name reused", cat, first[cat].fileName, second[cat].fileName)
			}
		}
	})

	t.Run("invalid_attID", func(t *testing.T) {
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		req := httptest.NewRequest(http.MethodPost,
			fmt.Sprintf("/api/part/%d/attachments/abc/generate-thumbnail", partID), nil)
		req.SetPathValue("id", strconv.Itoa(partID))
		req.SetPathValue("attID", "abc")
		rec := httptest.NewRecorder()
		h.APIPartGenerateThumbnail(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404. body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("doc_control_root_not_configured", func(t *testing.T) {
		orig := h.cfg().DocControlRoot
		h.cfg().DocControlRoot = ""
		defer func() { h.cfg().DocControlRoot = orig }()
		rec := postThumbnail(1, 1)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400. body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("attachment_not_found", func(t *testing.T) {
		tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		rec := postThumbnail(partID, 999999999)
		if rec.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404. body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("source_not_local_pdf", func(t *testing.T) {
		tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()

		urlAttID := seedAttachment(t, partID, "https://example.com/spec.pdf", "Drawing")
		rec := postThumbnail(partID, urlAttID)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("URL source: status = %d, want 400. body: %s", rec.Code, rec.Body.String())
		}

		txtAttID := seedAttachment(t, partID, "LOCAL:notes.txt", "Drawing")
		rec = postThumbnail(partID, txtAttID)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("non-PDF local source: status = %d, want 400. body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("local_pdf_missing_on_disk", func(t *testing.T) {
		tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		attID := seedAttachment(t, partID, "LOCAL:missing.pdf", "Drawing")
		rec := postThumbnail(partID, attID)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500. body: %s", rec.Code, rec.Body.String())
		}
	})
}

// TestIntegration_SupplierPartCreate_DigiKeyImport exercises the #62 fix: a
// DigiKey-imported "Datasheet"/"Photo" is downloaded and copied into
// DOC_CONTROL_ROOT like any other attachment (LOCAL: file_name) instead of
// stored as a bare remote URL, and the "Generate thumbnail from photo"
// checkbox produces a Thumbnail row from the imported photo.
func TestIntegration_SupplierPartCreate_DigiKeyImport(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	const seedSupplierID = 1001 // "Acme Fasteners", seeded in seed_test_data.sql

	// A tiny real PNG so generateThumbnailFromPhoto's image.Decode succeeds; the
	// server path's ".jpg" extension is irrelevant to decoding (format is
	// sniffed from content) but still exercises the extension-from-URL naming
	// logic in applyDigiKeyImportExtras.
	var photoBuf bytes.Buffer
	if err := png.Encode(&photoBuf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatalf("encode test photo: %v", err)
	}
	photoBytes := photoBuf.Bytes()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/datasheet.pdf":
			w.Write([]byte("%PDF-1.4 fake datasheet"))
		case "/photo.jpg":
			w.Write(photoBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	// srv is on loopback, which the real download client refuses.
	origFileClient := digikeyFileHTTPClient
	digikeyFileHTTPClient = srv.Client()
	defer func() { digikeyFileHTTPClient = origFileClient }()

	docRoot := tempDocControlRoot(t, h)
	partID, partNumber, cleanupPart := seedThrowawayPart(t, h, ctx, "62")
	defer cleanupPart()
	defer func() {
		deletePartAttachments(ctx, h, partID)
		_, _ = h.execContext(ctx, `DELETE FROM supplier_part WHERE part_id=$1`, partID)
	}()

	form := url.Values{
		"supplier_id":           {strconv.Itoa(seedSupplierID)},
		"dk_import_datasheet":   {"1"},
		"dk_datasheet_url":      {srv.URL + "/datasheet.pdf"},
		"dk_import_photo":       {"1"},
		"dk_photo_url":          {srv.URL + "/photo.jpg"},
		"dk_generate_thumbnail": {"1"},
	}
	req := postForm(fmt.Sprintf("/part/%d/suppliers", partID), form)
	rec := httptest.NewRecorder()
	h.SupplierPartCreate(rec, withID(req, partID))
	assert302(t, "SupplierPartCreate", rec)

	rows, err := h.queryContext(ctx,
		`SELECT category, file_name FROM part_attachment WHERE part_id=$1 AND is_active=TRUE`,
		partID)
	if err != nil {
		t.Fatalf("query attachments: %v", err)
	}
	got := map[string]string{}
	for rows.Next() {
		var category, fileName sql.NullString
		if err := rows.Scan(&category, &fileName); err != nil {
			rows.Close()
			t.Fatalf("scan attachment: %v", err)
		}
		got[category.String] = fileName.String
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	rows.Close()

	const partDesc = "Integration Test Part"
	wantDatasheet := "LOCAL:" + buildAttachmentFileName(partNumber, "", partDesc, "Datasheet", ".pdf")
	wantPhoto := "LOCAL:" + buildAttachmentFileName(partNumber, "", partDesc, "Photo", ".jpg")
	wantThumb := "LOCAL:" + buildAttachmentFileName(partNumber, "", partDesc, thumbnailCategory, ".png")

	if got["Datasheet"] != wantDatasheet {
		t.Errorf("Datasheet file_name = %q, want %q", got["Datasheet"], wantDatasheet)
	}
	if got["Photo"] != wantPhoto {
		t.Errorf("Photo file_name = %q, want %q", got["Photo"], wantPhoto)
	}
	if got[thumbnailCategory] != wantThumb {
		t.Errorf("%s file_name = %q, want %q", thumbnailCategory, got[thumbnailCategory], wantThumb)
	}

	for label, want := range map[string]string{"Datasheet": wantDatasheet, "Photo": wantPhoto, thumbnailCategory: wantThumb} {
		name := strings.TrimPrefix(want, "LOCAL:")
		if _, err := os.Stat(filepath.Join(docRoot, name)); err != nil {
			t.Errorf("%s: expected file at %s, stat err = %v", label, name, err)
		}
	}
}

// TestIntegration_UpsertGeneratedAttachment exercises upsertGeneratedAttachment's
// find-or-create semantics directly, isolated from the PDF render pipeline (#821).
func TestIntegration_UpsertGeneratedAttachment(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	seedPart := func(t *testing.T) (partID int, cleanup func()) {
		id, _, partCleanup := seedThrowawayPart(t, h, ctx, "821")
		return id, func() {
			deletePartAttachments(ctx, h, id)
			partCleanup()
		}
	}
	seedAttachment := func(t *testing.T, partID int, fileName, category string) int {
		id, _ := seedThrowawayAttachment(t, h, ctx, partID, fileName, category)
		return id
	}

	t.Run("insert_path", func(t *testing.T) {
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()

		if err := h.upsertGeneratedAttachment(ctx, partID, "A", thumbnailCategory, "LOCAL:new.png", ""); err != nil {
			t.Fatalf("upsertGeneratedAttachment: %v", err)
		}
		var fileName string
		if err := h.queryRowContext(ctx,
			`SELECT file_name FROM part_attachment WHERE part_id=$1 AND category=$2`, partID, thumbnailCategory,
		).Scan(&fileName); err != nil {
			t.Fatalf("select inserted row: %v", err)
		}
		if fileName != "LOCAL:new.png" {
			t.Errorf("file_name = %q, want %q", fileName, "LOCAL:new.png")
		}
	})

	t.Run("update_path_not_shared", func(t *testing.T) {
		docRoot := tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		const oldName = "old-thumb.png"
		if _, err := writeIntoDocControl(docRoot, oldName, []byte("old")); err != nil {
			t.Fatalf("seed old file: %v", err)
		}
		attID := seedAttachment(t, partID, "LOCAL:"+oldName, thumbnailCategory)

		if err := h.upsertGeneratedAttachment(ctx, partID, "B", thumbnailCategory, "LOCAL:new-thumb.png", ""); err != nil {
			t.Fatalf("upsertGeneratedAttachment: %v", err)
		}
		var gotID int
		var fileName string
		if err := h.queryRowContext(ctx,
			`SELECT id, file_name FROM part_attachment WHERE part_id=$1 AND category=$2`, partID, thumbnailCategory,
		).Scan(&gotID, &fileName); err != nil {
			t.Fatalf("select updated row: %v", err)
		}
		if gotID != attID {
			t.Errorf("row id changed: got %d, want %d (same row updated in place)", gotID, attID)
		}
		if fileName != "LOCAL:new-thumb.png" {
			t.Errorf("file_name = %q, want %q", fileName, "LOCAL:new-thumb.png")
		}
		if _, err := os.Stat(filepath.Join(docRoot, oldName)); !os.IsNotExist(err) {
			t.Errorf("expected old file removed, stat err = %v", err)
		}
	})

	t.Run("update_path_shared_old_file_preserved", func(t *testing.T) {
		docRoot := tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		const sharedName = "shared-thumb.png"
		if _, err := writeIntoDocControl(docRoot, sharedName, []byte("shared")); err != nil {
			t.Fatalf("seed shared file: %v", err)
		}
		seedAttachment(t, partID, "LOCAL:"+sharedName, thumbnailCategory)
		seedAttachment(t, partID, "LOCAL:"+sharedName, "Photo") // unrelated row sharing the same filename

		if err := h.upsertGeneratedAttachment(ctx, partID, "C", thumbnailCategory, "LOCAL:fresh-thumb.png", ""); err != nil {
			t.Fatalf("upsertGeneratedAttachment: %v", err)
		}
		if _, err := os.Stat(filepath.Join(docRoot, sharedName)); err != nil {
			t.Errorf("expected shared old file preserved, stat err = %v", err)
		}
	})
}

// TestIntegration_PasteResultImageWrite covers APIRecordPasteResultImage's
// actual write path (filename returned, file written with correct bytes) and
// its decode-error guard, which TestIntegration_PasteResultImageGuards
// explicitly does not reach — that test only exercises the not-found/locked
// guards that return before any filesystem write (#821).
func TestIntegration_PasteResultImageWrite(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	h.cfg().ImageRoot = t.TempDir()

	const tinyPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

	partID, partNumber, partCleanup := seedThrowawayPart(t, h, ctx, "821")
	defer partCleanup()

	var formID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1, '', FALSE, TRUE) RETURNING id`, partID,
	).Scan(&formID); err != nil {
		t.Fatalf("seed form: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM form_record WHERE form_id=$1`, formID)
		_, _ = h.execContext(ctx, `DELETE FROM form WHERE id=$1`, formID)
	}()

	const serial = "ITEST-821-UNLOCKED"
	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, serial_number, subject_part_number, subject_pn_description, is_locked, is_active) VALUES ($1, $2, '', '', FALSE, TRUE) RETURNING id`, formID, serial,
	).Scan(&recordID); err != nil {
		t.Fatalf("seed unlocked form_record: %v", err)
	}

	postPasteImage := func(jsonBody string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost,
			fmt.Sprintf("/api/record/%d/step/1/paste-image", recordID),
			strings.NewReader(jsonBody))
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("id", strconv.Itoa(recordID))
		req.SetPathValue("tid", "1")
		rec := httptest.NewRecorder()
		h.APIRecordPasteResultImage(rec, req)
		return rec
	}

	t.Run("happy_path", func(t *testing.T) {
		rec := postPasteImage(fmt.Sprintf(`{"image_data":%q}`, tinyPNG))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
		}
		var resp struct {
			OK       bool   `json:"ok"`
			Filename string `json:"filename"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK {
			t.Fatalf("response = %s, want ok:true", rec.Body.String())
		}
		re := regexp.MustCompile(fmt.Sprintf(`^SN%s_rID%d_tID1_\d{8}_\d{6}\.png$`, serial, recordID))
		if !re.MatchString(resp.Filename) {
			t.Errorf("filename = %q, want to match %s", resp.Filename, re.String())
		}
		gotBytes, err := os.ReadFile(filepath.Join(h.cfg().ImageRoot, sanitizeFileNamePart(partNumber), resp.Filename))
		if err != nil {
			t.Fatalf("read written image: %v", err)
		}
		wantBytes, _ := base64.StdEncoding.DecodeString(strings.SplitN(tinyPNG, ",", 2)[1])
		if string(gotBytes) != string(wantBytes) {
			t.Errorf("written image bytes mismatch")
		}
	})

	t.Run("malformed_image_data", func(t *testing.T) {
		rec := postPasteImage(`{"image_data":"not-a-data-url"}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400. body: %s", rec.Code, rec.Body.String())
		}
	})
}

// TestIntegration_RecordEdit_AttachCellHasFileInput is a red test for #446:
// the record-edit page's attach-step cell must offer a file-browse input
// alongside "Grab from clipboard." Fails today — no such input exists in
// record_edit.html.
func TestIntegration_RecordEdit_AttachCellHasFileInput(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	partID, _, partCleanup := seedThrowawayPart(t, h, ctx, "446")
	defer partCleanup()

	var formID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1, '', FALSE, TRUE) RETURNING id`, partID,
	).Scan(&formID); err != nil {
		t.Fatalf("seed form: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM form_record WHERE form_id=$1`, formID)
		_, _ = h.execContext(ctx, `DELETE FROM form_row WHERE form_id=$1`, formID)
		_, _ = h.execContext(ctx, `DELETE FROM form WHERE id=$1`, formID)
	}()

	var testID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_row (form_id, type, parameter, pf_type) VALUES ($1, 0, 'Calibration Certificate', 'attach') RETURNING id`,
		formID,
	).Scan(&testID); err != nil {
		t.Fatalf("seed form_row: %v", err)
	}
	if _, err := h.execContext(ctx, `UPDATE form SET test_order=$1 WHERE id=$2`, strconv.Itoa(testID), formID); err != nil {
		t.Fatalf("set form test_order: %v", err)
	}

	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, serial_number, subject_part_number, subject_pn_description, test_order, record_type, is_locked, is_active) VALUES ($1, 'ITEST-446-EDIT', '', '', $2, '', FALSE, TRUE) RETURNING id`,
		formID, strconv.Itoa(testID),
	).Scan(&recordID); err != nil {
		t.Fatalf("seed form_record: %v", err)
	}

	rec := recGet(h.EditRecord, "/x", recordID)
	if rec.Code != http.StatusOK {
		t.Fatalf("edit: status %d, body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "data-attach-file-input") {
		t.Errorf("edit page for attach step missing data-attach-file-input")
	}
}

// TestIntegration_UploadResultFile_PDF is a red test for #446: posting a PDF
// via multipart to the new browse-upload endpoint must succeed and write the
// file to disk under the same naming scheme as the clipboard-paste path.
// Fails today — APIRecordUploadResultFile is a stub returning 404.
func TestIntegration_UploadResultFile_PDF(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	h.cfg().ImageRoot = t.TempDir()

	partID, partNumber, partCleanup := seedThrowawayPart(t, h, ctx, "446")
	defer partCleanup()

	var formID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1, '', FALSE, TRUE) RETURNING id`, partID,
	).Scan(&formID); err != nil {
		t.Fatalf("seed form: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM form_record WHERE form_id=$1`, formID)
		_, _ = h.execContext(ctx, `DELETE FROM form WHERE id=$1`, formID)
	}()

	const serial = "ITEST-446-UNLOCKED"
	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, serial_number, subject_part_number, subject_pn_description, is_locked, is_active) VALUES ($1, $2, '', '', FALSE, TRUE) RETURNING id`, formID, serial,
	).Scan(&recordID); err != nil {
		t.Fatalf("seed unlocked form_record: %v", err)
	}

	pdfBytes := []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF")
	req := postMultipart(t, fmt.Sprintf("/api/record/%d/step/1/upload-result-file", recordID), url.Values{}, "file", "cert.pdf", pdfBytes)
	req.SetPathValue("id", strconv.Itoa(recordID))
	req.SetPathValue("tid", "1")
	rec := httptest.NewRecorder()
	h.APIRecordUploadResultFile(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK       bool   `json:"ok"`
		Filename string `json:"filename"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK {
		t.Fatalf("response = %s, want ok:true", rec.Body.String())
	}
	re := regexp.MustCompile(fmt.Sprintf(`^SN%s_rID%d_tID1_\d{8}_\d{6}\.pdf$`, serial, recordID))
	if !re.MatchString(resp.Filename) {
		t.Errorf("filename = %q, want to match %s", resp.Filename, re.String())
	}
	gotBytes, err := os.ReadFile(filepath.Join(h.cfg().ImageRoot, sanitizeFileNamePart(partNumber), resp.Filename))
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if string(gotBytes) != string(pdfBytes) {
		t.Errorf("written file bytes mismatch")
	}
}

// TestIntegration_UploadResultFile_PNGViaBrowse is a red test for #446:
// confirms the four existing image types still work through the new browse
// endpoint, not just the clipboard-paste endpoint. Fails today —
// APIRecordUploadResultFile is a stub returning 404.
func TestIntegration_UploadResultFile_PNGViaBrowse(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	h.cfg().ImageRoot = t.TempDir()

	partID, _, partCleanup := seedThrowawayPart(t, h, ctx, "446")
	defer partCleanup()

	var formID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1, '', FALSE, TRUE) RETURNING id`, partID,
	).Scan(&formID); err != nil {
		t.Fatalf("seed form: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM form_record WHERE form_id=$1`, formID)
		_, _ = h.execContext(ctx, `DELETE FROM form WHERE id=$1`, formID)
	}()

	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, serial_number, subject_part_number, subject_pn_description, is_locked, is_active) VALUES ($1, 'ITEST-446-PNG', '', '', FALSE, TRUE) RETURNING id`, formID,
	).Scan(&recordID); err != nil {
		t.Fatalf("seed unlocked form_record: %v", err)
	}

	tinyPNG, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	req := postMultipart(t, fmt.Sprintf("/api/record/%d/step/1/upload-result-file", recordID), url.Values{}, "file", "shot.png", tinyPNG)
	req.SetPathValue("id", strconv.Itoa(recordID))
	req.SetPathValue("tid", "1")
	rec := httptest.NewRecorder()
	h.APIRecordUploadResultFile(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK       bool   `json:"ok"`
		Filename string `json:"filename"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK {
		t.Fatalf("response = %s, want ok:true", rec.Body.String())
	}
	if !strings.HasSuffix(resp.Filename, ".png") {
		t.Errorf("filename = %q, want .png suffix", resp.Filename)
	}
}

// TestIntegration_UploadResultFile_RejectsUnsupportedType is a red test for
// #446: a file whose sniffed content isn't one of the allowed types must be
// rejected with 400. Fails today — APIRecordUploadResultFile is a stub
// returning 404, not the intended 400.
func TestIntegration_UploadResultFile_RejectsUnsupportedType(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	h.cfg().ImageRoot = t.TempDir()

	partID, _, partCleanup := seedThrowawayPart(t, h, ctx, "446")
	defer partCleanup()

	var formID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form (part_number_id, test_order, is_locked, is_active) VALUES ($1, '', FALSE, TRUE) RETURNING id`, partID,
	).Scan(&formID); err != nil {
		t.Fatalf("seed form: %v", err)
	}
	defer func() {
		_, _ = h.execContext(ctx, `DELETE FROM form_record WHERE form_id=$1`, formID)
		_, _ = h.execContext(ctx, `DELETE FROM form WHERE id=$1`, formID)
	}()

	var recordID int
	if err := h.queryRowContext(ctx,
		`INSERT INTO form_record (form_id, serial_number, subject_part_number, subject_pn_description, is_locked, is_active) VALUES ($1, 'ITEST-446-BADTYPE', '', '', FALSE, TRUE) RETURNING id`, formID,
	).Scan(&recordID); err != nil {
		t.Fatalf("seed unlocked form_record: %v", err)
	}

	req := postMultipart(t, fmt.Sprintf("/api/record/%d/step/1/upload-result-file", recordID), url.Values{}, "file", "notes.txt", []byte("plain text, not an allowed type"))
	req.SetPathValue("id", strconv.Itoa(recordID))
	req.SetPathValue("tid", "1")
	rec := httptest.NewRecorder()
	h.APIRecordUploadResultFile(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400. body: %s", rec.Code, rec.Body.String())
	}
}

// csvRowsContain reports whether rows contains a row exactly equal to want.
func csvRowsContain(rows [][]string, want []string) bool {
	for _, row := range rows {
		if len(row) != len(want) {
			continue
		}
		match := true
		for i := range row {
			if row[i] != want[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// TestIntegration_QuerySpendBySupplier verifies querySpendBySupplier's
// aggregation and descending sort against pinned seed po_line/purchase_order
// rows (#815).
func TestIntegration_QuerySpendBySupplier(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rows, err := h.reports().SpendBySupplier(context.Background(), reports.DateRange{})
	if err != nil {
		t.Fatalf("querySpendBySupplier: %v", err)
	}
	byName := map[string]float64{}
	var order []string
	for _, row := range rows {
		byName[row.SupplierName] = row.TotalSpend.InexactFloat64()
		order = append(order, row.SupplierName)
	}
	assertFloatEqual(t, "Acme Fasteners total spend", byName["Acme Fasteners"], 282.50)
	assertFloatEqual(t, "Precision Machining Co total spend", byName["Precision Machining Co"], 168.00) // incl. unlinked po_line 5513 (4 x 15.00, PO 5009)

	acmeIdx, precisionIdx := -1, -1
	for i, name := range order {
		if name == "Acme Fasteners" {
			acmeIdx = i
		}
		if name == "Precision Machining Co" {
			precisionIdx = i
		}
	}
	if acmeIdx == -1 || precisionIdx == -1 || acmeIdx > precisionIdx {
		t.Errorf("expected Acme Fasteners before Precision Machining Co in descending spend order, got %v", order)
	}
}

// TestIntegration_QuerySpendByPart verifies querySpendByPart's aggregation
// and descending sort against pinned seed po_line rows (#815).
func TestIntegration_QuerySpendByPart(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rows, err := h.reports().SpendByPart(context.Background(), reports.DateRange{})
	if err != nil {
		t.Fatalf("querySpendByPart: %v", err)
	}
	byPart := map[string]float64{}
	var order []string
	for _, row := range rows {
		byPart[row.PartNumber] = row.TotalSpend.InexactFloat64()
		order = append(order, row.PartNumber)
	}
	assertFloatEqual(t, "RAW-1002 total spend", byPart["RAW-1002"], 205.00)
	assertFloatEqual(t, "RAW-1001 total spend", byPart["RAW-1001"], 100.00)
	assertFloatEqual(t, "BUY-1001 total spend", byPart["BUY-1001"], 85.50)

	want := []string{"RAW-1002", "RAW-1001", "BUY-1001"}
	idx := map[string]int{}
	for i, name := range order {
		idx[name] = i
	}
	for i := 1; i < len(want); i++ {
		if idx[want[i-1]] >= idx[want[i]] {
			t.Errorf("expected %v in descending spend order, got %v", want, order)
			break
		}
	}
}

// TestIntegration_QueryOnTimeDelivery verifies queryOnTimeDelivery's on-time
// percentage and avg-days-late math against the one seed po_line row
// (5504, part of PO 5003/Acme Fasteners) that has lead_time_days,
// date_received, and its PO's date_ordered all set (#815). Requires ArxDev
// reseeded with the lead_time_days=50 addition to po_line 5504 in
// SQL/seed_test_data.sql — until reseeded this test fails against the old
// (lead_time_days IS NULL) row.
func TestIntegration_QueryOnTimeDelivery(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rows, err := h.reports().OnTimeDelivery(context.Background(), reports.DateRange{})
	if err != nil {
		t.Fatalf("queryOnTimeDelivery: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("len(rows) = %d, want 1 (rows=%+v)", len(rows), rows)
	}
	row := rows[0]
	if row.SupplierName != "Acme Fasteners" {
		t.Errorf("SupplierName = %q, want %q", row.SupplierName, "Acme Fasteners")
	}
	if row.TotalLines != 1 {
		t.Errorf("TotalLines = %d, want 1", row.TotalLines)
	}
	if row.OnTimeLines != 1 {
		t.Errorf("OnTimeLines = %d, want 1", row.OnTimeLines)
	}
	assertFloatEqual(t, "OnTimePct", row.OnTimePct, 100.0)
	assertFloatEqual(t, "AvgDaysLate", row.AvgDaysLate, -6.0)
}

// TestIntegration_QueryPOCycleTime verifies queryPOCycleTime's LEAD-paired
// stage-duration math against the seed purchase_order_history entry/exit pairs:
// draft 5002 (3d), 5003 (7d), 5004 (2d); open 5003 (44d), 5004 (10d) (#815, #312).
func TestIntegration_QueryPOCycleTime(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rows, err := h.reports().POCycleTime(context.Background(), reports.DateRange{})
	if err != nil {
		t.Fatalf("queryPOCycleTime: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2 (rows=%+v)", len(rows), rows)
	}
	for i, want := range []struct {
		stage string
		count int
		avg   float64
	}{{"draft", 3, 4.0}, {"open", 2, 27.0}} {
		if rows[i].Stage != want.stage {
			t.Errorf("rows[%d].Stage = %q, want %q", i, rows[i].Stage, want.stage)
		}
		if rows[i].PoCount != want.count {
			t.Errorf("%s PoCount = %d, want %d", want.stage, rows[i].PoCount, want.count)
		}
		assertFloatEqual(t, want.stage+" AvgDays", rows[i].AvgDays, want.avg)
	}
}

// TestIntegration_QueryDataQualityParts verifies the three data-quality gap
// queries against pinned seed part rows (#815).
func TestIntegration_QueryDataQualityParts(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	containsPN := func(rows []reports.DataQualityPart, pn string) bool {
		for _, r := range rows {
			if r.PartNumber == pn {
				return true
			}
		}
		return false
	}

	t.Run("no_attachments", func(t *testing.T) {
		rows, err := h.reports().PartsNoAttachments(ctx)
		if err != nil {
			t.Fatalf("queryPartsNoAttachments: %v", err)
		}
		for _, want := range []string{"BUY-1002", "BUY-1003", "ASM-1001", "ASM-1002", "ASM-1003"} {
			if !containsPN(rows, want) {
				t.Errorf("expected %s present, rows=%+v", want, rows)
			}
		}
		for _, notWant := range []string{"BUY-1001", "BUY-1004"} {
			if containsPN(rows, notWant) {
				t.Errorf("expected %s absent, rows=%+v", notWant, rows)
			}
		}
	})

	t.Run("missing_default_supplier", func(t *testing.T) {
		rows, err := h.reports().PartsMissingDefaultSupplier(ctx)
		if err != nil {
			t.Fatalf("queryPartsMissingDefaultSupplier: %v", err)
		}
		if len(rows) != 1 || rows[0].PartNumber != "BUY-1003" {
			t.Errorf("rows = %+v, want exactly one row for BUY-1003", rows)
		}
	})

	t.Run("stale_rollup", func(t *testing.T) {
		rows, err := h.reports().PartsStaleRollup(ctx)
		if err != nil {
			t.Fatalf("queryPartsStaleRollup: %v", err)
		}
		if !containsPN(rows, "RAW-1002") {
			t.Errorf("expected RAW-1002 present, rows=%+v", rows)
		}
		for _, notWant := range []string{"ASM-1001", "ASM-1002"} {
			if containsPN(rows, notWant) {
				t.Errorf("expected %s absent (has a rollup), rows=%+v", notWant, rows)
			}
		}
	})
}

// TestIntegration_ReportsHandlers_EndToEnd exercises ReportsSpend, ReportsOnTime,
// ReportsCycleTime, and ReportsDataQuality's page-handler assembly (query +
// template render), asserting a clean 200 with no renderError output (#815).
func TestIntegration_ReportsHandlers_EndToEnd(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	cases := []struct {
		name   string
		fn     http.HandlerFunc
		target string
	}{
		{"ReportsSpend", h.ReportsSpend, "/reports/spend?range=custom"},
		{"ReportsOnTime", h.ReportsOnTime, "/reports/on-time?range=custom"},
		{"ReportsCycleTime", h.ReportsCycleTime, "/reports/cycle-time?range=custom"},
		{"ReportsDataQuality", h.ReportsDataQuality, "/reports/data-quality"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, c.target, nil)
			rec := httptest.NewRecorder()
			c.fn(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "Error loading") {
				t.Errorf("response body contains an error: %s", rec.Body.String())
			}
		})
	}
}

// TestIntegration_ReportsSpendBySupplierExportCSV verifies the spend-by-supplier
// CSV export's header and a pinned data row (#815).
func TestIntegration_ReportsSpendBySupplierExportCSV(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	req := httptest.NewRequest(http.MethodGet, "/reports/spend/export-suppliers.csv?range=custom", nil)
	rec := httptest.NewRecorder()
	h.ReportsSpendBySupplierExportCSV(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(records) == 0 || !csvRowsContain(records[:1], []string{"Supplier", "Total Spend"}) {
		t.Fatalf("header row = %v, want [Supplier Total Spend]", records)
	}
	if !csvRowsContain(records[1:], []string{"Acme Fasteners", "282.50"}) {
		t.Errorf("rows = %v, want to contain [Acme Fasteners 282.50]", records[1:])
	}
}

// TestIntegration_ReportsSpendByPartExportCSV verifies the spend-by-part CSV
// export's header and a pinned data row (#815).
func TestIntegration_ReportsSpendByPartExportCSV(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	req := httptest.NewRequest(http.MethodGet, "/reports/spend/export-parts.csv?range=custom", nil)
	rec := httptest.NewRecorder()
	h.ReportsSpendByPartExportCSV(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(records) == 0 || !csvRowsContain(records[:1], []string{"Part Number", "Description", "Total Spend"}) {
		t.Fatalf("header row = %v, want [Part Number Name Total Spend]", records)
	}
	if !csvRowsContain(records[1:], []string{"RAW-1002", "Stainless Steel Bar Stock (Lot-Controlled)", "205.00"}) {
		t.Errorf("rows = %v, want to contain RAW-1002/Stainless Steel Bar Stock (Lot-Controlled)/205.00", records[1:])
	}
}

// TestIntegration_ReportsOnTimeExportCSV verifies the on-time delivery CSV
// export's header and pinned data row (#815). Requires the same ArxDev reseed
// as TestIntegration_QueryOnTimeDelivery.
func TestIntegration_ReportsOnTimeExportCSV(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	req := httptest.NewRequest(http.MethodGet, "/reports/on-time/export.csv?range=custom", nil)
	rec := httptest.NewRecorder()
	h.ReportsOnTimeExportCSV(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	wantHeader := []string{"Supplier", "Total Lines", "On-Time Lines", "On-Time %", "Avg Days Late"}
	if len(records) == 0 || !csvRowsContain(records[:1], wantHeader) {
		t.Fatalf("header row = %v, want %v", records, wantHeader)
	}
	if !csvRowsContain(records[1:], []string{"Acme Fasteners", "1", "1", "100.0", "-6.0"}) {
		t.Errorf("rows = %v, want to contain [Acme Fasteners 1 1 100.0 -6.0]", records[1:])
	}
}

// TestIntegration_ReportsCycleTimeExportCSV verifies the PO cycle time CSV
// export's header and pinned data row (#815).
func TestIntegration_ReportsCycleTimeExportCSV(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	req := httptest.NewRequest(http.MethodGet, "/reports/cycle-time/export.csv?range=custom", nil)
	rec := httptest.NewRecorder()
	h.ReportsCycleTimeExportCSV(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(records) == 0 || !csvRowsContain(records[:1], []string{"Stage", "PO Count", "Avg Days"}) {
		t.Fatalf("header row = %v, want [Stage PO Count Avg Days]", records)
	}
	if !csvRowsContain(records[1:], []string{"draft", "3", "4.0"}) {
		t.Errorf("rows = %v, want to contain [draft 3 4.0]", records[1:])
	}
}

// TestIntegration_ReportsDataQualityNoAttachmentsExportCSV verifies the
// missing-attachments CSV export's header and a pinned data row (#815).
func TestIntegration_ReportsDataQualityNoAttachmentsExportCSV(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	req := httptest.NewRequest(http.MethodGet, "/reports/data-quality/export-no-attachments.csv", nil)
	rec := httptest.NewRecorder()
	h.ReportsDataQualityNoAttachmentsExportCSV(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(records) == 0 || !csvRowsContain(records[:1], []string{"Part Number", "Description", "Category"}) {
		t.Fatalf("header row = %v, want [Part Number Name Category]", records)
	}
	found := false
	for _, row := range records[1:] {
		if len(row) > 0 && row[0] == "BUY-1002" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("rows = %v, want a row starting with BUY-1002", records[1:])
	}
}

// TestIntegration_ReportsDataQualityMissingSupplierExportCSV verifies the
// missing-default-supplier CSV export's header and its single data row (#815).
func TestIntegration_ReportsDataQualityMissingSupplierExportCSV(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	req := httptest.NewRequest(http.MethodGet, "/reports/data-quality/export-missing-supplier.csv", nil)
	rec := httptest.NewRecorder()
	h.ReportsDataQualityMissingSupplierExportCSV(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(records) == 0 || !csvRowsContain(records[:1], []string{"Part Number", "Description", "Category"}) {
		t.Fatalf("header row = %v, want [Part Number Name Category]", records)
	}
	dataRows := records[1:]
	if len(dataRows) != 1 || len(dataRows[0]) == 0 || dataRows[0][0] != "BUY-1003" {
		t.Errorf("data rows = %v, want exactly one row starting with BUY-1003", dataRows)
	}
}

// TestIntegration_ReportsDataQualityStaleRollupExportCSV verifies the
// no/stale-rollup CSV export's header and a pinned data row (#815).
func TestIntegration_ReportsDataQualityStaleRollupExportCSV(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	req := httptest.NewRequest(http.MethodGet, "/reports/data-quality/export-stale-rollup.csv", nil)
	rec := httptest.NewRecorder()
	h.ReportsDataQualityStaleRollupExportCSV(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", rec.Code, rec.Body.String())
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(records) == 0 || !csvRowsContain(records[:1], []string{"Part Number", "Description", "Category"}) {
		t.Fatalf("header row = %v, want [Part Number Name Category]", records)
	}
	found := false
	for _, row := range records[1:] {
		if len(row) > 0 && row[0] == "RAW-1002" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("rows = %v, want a row starting with RAW-1002", records[1:])
	}
}

// APISupplierPN autofills a PO line from seeded supplier_part 4002 (part 3002 /
// supplier 1002) and the smallest-pack active price tier (4204, pack_size 1).
func TestIntegration_APISupplierPN_ReturnsFirstByPreference(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := httptest.NewRecorder()
	h.APISupplierPN(rec, httptest.NewRequest(http.MethodGet, "/api/supplier-part?part_id=3002&supplier_id=1002", nil))
	assertStatus(t, "APISupplierPN", rec, http.StatusOK)
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v (body %s)", err, rec.Body.String())
	}
	if got["supplier_pn"] != "PMC-M3X8" || got["min_increment"] != float64(1000) || got["price_ea"] != 0.10 {
		t.Fatalf("got %v, want supplier_pn=PMC-M3X8 min_increment=1000 price_ea=0.1", got)
	}
}

// Every seeded named query runs cleanly on Postgres with string-bound args
// (incl. INTEGER/DATE comparisons), and the #28 edge cases hold: an extra
// unreferenced param is not bound, an empty/DMY-ambiguous record_date doesn't
// error in max_subbatch_result.
func TestIntegration_SeededNamedQueries_Postgres(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()

	cases := []struct {
		spec     string
		nonEmpty bool
	}{
		{"query:fil_category_for_pn(@pn=BUY-1001)", false},
		{"query:parts_matching(@pattern=RAW-%)", true},
		{"query:pos_for_pn(@pn=RAW-1001)", true},
		{"query:bom_pn_by_item(@pn=ASM-1001,@item=1)", true},
		{"query:pn_primary_attachment(@pn=BUY-1001)", true},
		{"query:form_primary_attachment(@pnid=3002)", true},
		{"query:recent_serial_numbers_for_form(@form_id=6001)", true},
		{"query:max_subbatch_result(@form_row_id=6103,@record_date=12/31/2099)", true},
		{"query:vendor_pns_for_pn(@pn=RAW-1001)", true},
		{"query:revision_for_pn(@pn=RAW-1001)", true},
		{"query:revision_for_pn(@pn=RAW-1001,@unused=1)", true},
		{"query:max_subbatch_result(@form_row_id=6103,@record_date=)", false},
	}
	for _, c := range cases {
		res, err := h.runNamedQuery(ctx, c.spec)
		if err != nil {
			t.Errorf("%s: %v", c.spec, err)
			continue
		}
		if c.nonEmpty && (len(res.Rows) == 0 || res.Values() == "") {
			t.Errorf("%s: got no rows/values, want non-empty", c.spec)
		}
	}

	// DateStyle independence: under DMY, CAST('01/13/2026' AS DATE) fails
	// (month 13). SET is per-session, so pin one connection.
	var sqlText string
	if err := h.queryRowContext(ctx, `SELECT sql FROM named_queries WHERE name = 'max_subbatch_result'`).Scan(&sqlText); err != nil {
		t.Fatalf("load max_subbatch_result: %v", err)
	}
	conn, err := h.DB().Conn(ctx)
	if err != nil {
		t.Fatalf("pin conn: %v", err)
	}
	defer conn.Close()
	defer conn.ExecContext(ctx, `RESET DateStyle`)
	if _, err := conn.ExecContext(ctx, `SET DateStyle = 'ISO, DMY'`); err != nil {
		t.Fatalf("set DateStyle: %v", err)
	}
	var maxResult sql.NullInt64
	if err := conn.QueryRowContext(ctx, arxdb.RewriteNamedParams(sqlText, []string{"form_row_id", "record_date"}),
		"6103", "01/13/2026").Scan(&maxResult); err != nil {
		t.Errorf("max_subbatch_result under DateStyle DMY: %v", err)
	}
}

// SettingsBackup's users.csv drops password_hash on Postgres, where
// rows.Columns() returns lowercase-folded names (#28).
func TestIntegration_SettingsBackup_UsersExcludesPasswordHash(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()

	rec := httptest.NewRecorder()
	h.SettingsBackup(rec, httptest.NewRequest(http.MethodGet, "/settings/backup", nil))
	assertStatus(t, "SettingsBackup", rec, http.StatusOK)
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	for _, f := range zr.File {
		if !strings.HasSuffix(f.Name, "users.csv") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open users.csv: %v", err)
		}
		header, err := csv.NewReader(rc).Read()
		rc.Close()
		if err != nil {
			t.Fatalf("read users.csv header: %v", err)
		}
		for _, col := range header {
			if strings.EqualFold(col, "password_hash") {
				t.Fatalf("users.csv header %v includes password_hash", header)
			}
		}
		return
	}
	t.Fatal("backup zip has no users.csv")
}

// TestIntegration_UtilitiesChecksRun runs every Settings → Utilities data-quality
// check against ArxDev and fails on any query error — these queries have no other
// live-DB coverage, so a malformed SQL string would otherwise only surface at runtime.
func TestIntegration_UtilitiesChecksRun(t *testing.T) {
	h, cleanup := liveHandler(t)
	defer cleanup()
	ctx := context.Background()
	for _, check := range []func(context.Context) (utilCheck, error){
		h.checkDeadLinks, h.checkSoftDeletedAttachmentPointers, h.checkPOActiveDrift,
	} {
		if c, err := check(ctx); err != nil {
			t.Errorf("%s: %v", c.Title, err)
		}
	}
}
