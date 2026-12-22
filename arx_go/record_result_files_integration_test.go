//go:build integration

package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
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

	"arx/internal/docfiles"
)

// TestIntegration_AttachStepPassFail exercises the pf_type = "attach" pass/fail
// evaluation (#587) through the real SaveResults DB round-trip — no image file
// is ever written; a plain string standing in for a filename is posted as the
// result value, matching how the paste-image endpoint hands off to Save
// (it only writes a filename into the result_<testID> form field).
func TestIntegration_AttachStepPassFail(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	// form.part_number_id FKs part.id (#744), so the throwaway form needs a real part.
	partNumber := "ITEST-ASPF-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	partID := seedPartRow(t, h, ctx, standardPart(partNumber))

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
	h := liveHandler(t)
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
	partNumber := "ITEST-587-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	partID := seedPartRow(t, h, ctx, standardPart(partNumber))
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

// TestIntegration_PasteResultImageWrite covers APIRecordPasteResultImage's
// actual write path (filename returned, file written with correct bytes) and
// its decode-error guard, which TestIntegration_PasteResultImageGuards
// explicitly does not reach — that test only exercises the not-found/locked
// guards that return before any filesystem write (#821).
func TestIntegration_PasteResultImageWrite(t *testing.T) {
	h := liveHandler(t)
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
		gotBytes, err := os.ReadFile(filepath.Join(h.cfg().ImageRoot, docfiles.SanitizeFileNamePart(partNumber), resp.Filename))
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
	h := liveHandler(t)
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
	h := liveHandler(t)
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
	gotBytes, err := os.ReadFile(filepath.Join(h.cfg().ImageRoot, docfiles.SanitizeFileNamePart(partNumber), resp.Filename))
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
	h := liveHandler(t)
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
	h := liveHandler(t)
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

// TestIntegration_RecordResultFileGuardOrder pins the guard order shared by
// APIRecordPasteResultImage and APIRecordUploadResultFile (#578): the
// IMAGE_ROOT check, then the record check, then the body/upload read.
func TestIntegration_RecordResultFileGuardOrder(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	h.cfg().ImageRoot = t.TempDir()

	partID, _, partCleanup := seedThrowawayPart(t, h, ctx, "578")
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
	seedRecord := func(serial string, locked bool) int {
		var id int
		if err := h.queryRowContext(ctx,
			`INSERT INTO form_record (form_id, serial_number, subject_part_number, subject_pn_description, is_locked, is_active) VALUES ($1, $2, '', '', $3, TRUE) RETURNING id`, formID, serial, locked,
		).Scan(&id); err != nil {
			t.Fatalf("seed form_record: %v", err)
		}
		return id
	}
	lockedID := seedRecord("ITEST-578-LOCKED", true)
	openID := seedRecord("ITEST-578-OPEN", false)

	paste := func(recordID int, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/record/%d/step/1/paste-image", recordID), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("id", strconv.Itoa(recordID))
		req.SetPathValue("tid", "1")
		rec := httptest.NewRecorder()
		h.APIRecordPasteResultImage(rec, req)
		return rec
	}
	upload := func(recordID int) *httptest.ResponseRecorder {
		req := postMultipart(t, fmt.Sprintf("/api/record/%d/step/1/upload-result-file", recordID), url.Values{"x": {"1"}}, "", "", nil)
		req.SetPathValue("id", strconv.Itoa(recordID))
		req.SetPathValue("tid", "1")
		rec := httptest.NewRecorder()
		h.APIRecordUploadResultFile(rec, req)
		return rec
	}
	wantErr := func(t *testing.T, rec *httptest.ResponseRecorder, status int, msg string) {
		t.Helper()
		if rec.Code != status {
			t.Errorf("status = %d, want %d. body: %s", rec.Code, status, rec.Body.String())
		}
		if msg != "" && !strings.Contains(rec.Body.String(), msg) {
			t.Errorf("body = %s, want it to contain %q", rec.Body.String(), msg)
		}
	}

	t.Run("no_image_root", func(t *testing.T) {
		orig := h.cfg().ImageRoot
		h.cfg().ImageRoot = ""
		defer func() { h.cfg().ImageRoot = orig }()
		wantErr(t, paste(lockedID, `{`), http.StatusBadRequest, "IMAGE_ROOT is not configured; cannot save pasted images.")
		wantErr(t, upload(lockedID), http.StatusBadRequest, "IMAGE_ROOT is not configured; cannot save uploaded files.")
	})
	t.Run("locked_before_body", func(t *testing.T) {
		wantErr(t, paste(lockedID, `{`), http.StatusConflict, "Record is locked")
		wantErr(t, upload(lockedID), http.StatusConflict, "Record is locked")
	})
	t.Run("missing_before_body", func(t *testing.T) {
		wantErr(t, paste(999999999, `{`), http.StatusNotFound, "Record not found")
		wantErr(t, upload(999999999), http.StatusNotFound, "Record not found")
	})
	t.Run("upload_without_file", func(t *testing.T) {
		wantErr(t, upload(openID), http.StatusBadRequest, "No file was uploaded.")
	})
}
