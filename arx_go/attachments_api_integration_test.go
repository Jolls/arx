//go:build integration

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"arx/internal/docfiles"
)

// TestIntegration_APIPartAttachmentName exercises the attachment-name preview
// endpoint's happy path and part-not-found guard (#821).
func TestIntegration_APIPartAttachmentName(t *testing.T) {
	h := liveHandler(t)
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
		want := docfiles.BuildAttachmentFileName(partNumber, "B", "Integration Test Part", "Drawing", ".pdf")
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
	h := liveHandler(t)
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

		wantName := docfiles.BuildAttachmentFileName(partNumber, "B", "Integration Test Part", "Photo", ".png")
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

	t.Run("bad_json_body", func(t *testing.T) {
		docRoot := tempDocControlRoot(t, h)
		partID, _, cleanupPart := seedPart(t)
		defer cleanupPart()
		rec := postPaste(partID, `{`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400. body: %s", rec.Code, rec.Body.String())
		}
		if entries, _ := os.ReadDir(docRoot); len(entries) != 0 {
			t.Errorf("doc root has %d entries, want none", len(entries))
		}
	})

	t.Run("decode_before_part_lookup", func(t *testing.T) {
		tempDocControlRoot(t, h)
		rec := postPaste(999999999, `{"image_data":"not-a-data-url"}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400 (image decode precedes part load). body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("response_and_hash", func(t *testing.T) {
		tempDocControlRoot(t, h)
		partID, partNumber, cleanupPart := seedPart(t)
		defer cleanupPart()
		rec := postPaste(partID, fmt.Sprintf(`{"image_data":%q,"rev":"B"}`, tinyPNG))
		if got := strings.TrimSpace(rec.Body.String()); got != `{"ok":true}` {
			t.Fatalf("body = %q, want {\"ok\":true}", got)
		}
		_, data, err := decodePastedImage(tinyPNG)
		if err != nil {
			t.Fatal(err)
		}
		var fileName, hash, rev sql.NullString
		if err := h.queryRowContext(ctx,
			`SELECT file_name, hash, part_revision FROM part_attachment WHERE part_id=$1`, partID,
		).Scan(&fileName, &hash, &rev); err != nil {
			t.Fatalf("select attachment row: %v", err)
		}
		if want := "LOCAL:" + docfiles.BuildAttachmentFileName(partNumber, "B", "Integration Test Part", "Photo", ".png"); fileName.String != want {
			t.Errorf("file_name = %q, want %q", fileName.String, want)
		}
		if hash.String != docfiles.HashBytes(data) {
			t.Errorf("hash = %q, want %q", hash.String, docfiles.HashBytes(data))
		}
		if rev.String != "B" {
			t.Errorf("part_revision = %q, want B", rev.String)
		}
	})
}

// TestIntegration_APIPartPasteAttachmentReplace exercises the clipboard-paste-
// replace endpoint: happy path (old file deleted, new file written, row
// updated), the shared-old-file soft-warning path, and its guard clauses (#821).
func TestIntegration_APIPartPasteAttachmentReplace(t *testing.T) {
	h := liveHandler(t)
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
		h.APIPartPasteAttachmentReplace(rec, withPath(req, "id", strconv.Itoa(partID), "attID", strconv.Itoa(attID)))
		return rec
	}

	t.Run("happy_path", func(t *testing.T) {
		docRoot := tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		const oldName = "old-file.png"
		if _, err := docfiles.WriteInto(docRoot, oldName, []byte("old bytes")); err != nil {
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
		if _, err := docfiles.WriteInto(docRoot, sharedName, []byte("shared bytes")); err != nil {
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

	// The attachment load runs before the body decode, and the root check
	// before both; the shared paste helper must keep that order.
	t.Run("error_order", func(t *testing.T) {
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()

		orig := h.cfg().DocControlRoot
		h.cfg().DocControlRoot = ""
		rec := postReplace(partID, 999999999, `{`)
		h.cfg().DocControlRoot = orig
		if rec.Code != http.StatusBadRequest {
			t.Errorf("no root + missing attachment: status = %d, want 400. body: %s", rec.Code, rec.Body.String())
		}

		docRoot := tempDocControlRoot(t, h)
		rec = postReplace(partID, 999999999, `{`)
		if rec.Code != http.StatusNotFound {
			t.Errorf("missing attachment + bad JSON: status = %d, want 404. body: %s", rec.Code, rec.Body.String())
		}

		attID := seedAttachment(t, partID, "LOCAL:some-file.png")
		rec = postReplace(partID, attID, `{`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("bad JSON: status = %d, want 400. body: %s", rec.Code, rec.Body.String())
		}
		if entries, _ := os.ReadDir(docRoot); len(entries) != 0 {
			t.Errorf("doc root has %d entries, want none", len(entries))
		}
	})

	t.Run("response_and_hash", func(t *testing.T) {
		tempDocControlRoot(t, h)
		partID, cleanupPart := seedPart(t)
		defer cleanupPart()
		attID := seedAttachment(t, partID, "LOCAL:missing-old.png")
		rec := postReplace(partID, attID, fmt.Sprintf(`{"image_data":%q,"rev":"D"}`, tinyPNG))
		if got := strings.TrimSpace(rec.Body.String()); got != `{"ok":true}` {
			t.Fatalf("body = %q, want {\"ok\":true}", got)
		}
		_, data, err := decodePastedImage(tinyPNG)
		if err != nil {
			t.Fatal(err)
		}
		var hash sql.NullString
		if err := h.queryRowContext(ctx, `SELECT hash FROM part_attachment WHERE id=$1`, attID).Scan(&hash); err != nil {
			t.Fatalf("select attachment row: %v", err)
		}
		if hash.String != docfiles.HashBytes(data) {
			t.Errorf("hash = %q, want %q", hash.String, docfiles.HashBytes(data))
		}
	})
}

// TestIntegration_APIPartGenerateThumbnail exercises real end-to-end PDF-to-PNG
// thumbnail generation (PDFium runs as embedded WASM, no external binary
// needed) against a minimal hand-built one-page PDF: happy path, the #839
// re-run-in-place behavior, and every guard clause (#821).
func TestIntegration_APIPartGenerateThumbnail(t *testing.T) {
	h := liveHandler(t)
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
		h.APIPartGenerateThumbnail(rec, withPath(req, "id", strconv.Itoa(partID), "attID", strconv.Itoa(attID)))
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
		if _, err := docfiles.WriteInto(docRoot, pdfName, minimalPDF); err != nil {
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
