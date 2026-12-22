//go:build integration

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"maps"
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
	"arx/internal/urlutil"
)

// partAttachmentRow is the stored state of one part_attachment row.
type partAttachmentRow struct {
	FileName, Category, Rev, Comment, Hash sql.NullString
	SortOrder, SupplierPartID, MfgPartID   sql.NullInt64
	IsActive                               bool
}

func loadPartAttachment(t *testing.T, h *Handler, ctx context.Context, attID int) partAttachmentRow {
	t.Helper()
	var a partAttachmentRow
	if err := h.queryRowContext(ctx,
		`SELECT file_name, category, part_revision, comment, hash, sort_order, supplier_part_id, mfg_part_id, is_active
		FROM part_attachment WHERE id=$1`, attID,
	).Scan(&a.FileName, &a.Category, &a.Rev, &a.Comment, &a.Hash, &a.SortOrder, &a.SupplierPartID, &a.MfgPartID, &a.IsActive); err != nil {
		t.Fatalf("load part_attachment %d: %v", attID, err)
	}
	return a
}

// createPartAttachment posts PartAttachmentCreate and returns the new row's id.
func createPartAttachment(t *testing.T, h *Handler, ctx context.Context, partID int, form url.Values) int {
	t.Helper()
	rec := httptest.NewRecorder()
	h.PartAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/part/%d/attachments", partID), form), partID))
	assert302(t, "PartAttachmentCreate", rec)
	var id int
	if err := h.queryRowContext(ctx,
		`SELECT MAX(id) FROM part_attachment WHERE part_id=$1`, partID).Scan(&id); err != nil {
		t.Fatalf("capture new attachment id: %v", err)
	}
	return id
}

func partPrimary(t *testing.T, h *Handler, ctx context.Context, partID int) int {
	t.Helper()
	var id sql.NullInt64
	if err := h.queryRowContext(ctx,
		`SELECT primary_attachment_id FROM part WHERE id=$1`, partID).Scan(&id); err != nil {
		t.Fatalf("select part primary: %v", err)
	}
	return int(id.Int64)
}

// TestIntegration_PartAttachmentVendorScope pins the vendor-scope round trip (#56):
// stored ids, the page's vendor name, fetchAttachmentsByVendor's keying, the
// rejections, a metadata-only update, and PartSetPrimaryAttachment (#220).
func TestIntegration_PartAttachmentVendorScope(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	partID, _, cleanupPart := seedThrowawayPart(t, h, ctx, "220att")
	defer cleanupPart()
	supplierID, cleanupSupplier := seedSupplier(t, h, ctx)
	defer cleanupSupplier()
	defer deleteSourcingRows(ctx, h, partID)
	spID, _ := seedSupplierPart(t, h, ctx, partID, supplierID)
	mpID, _ := seedMfgPart(t, h, ctx, partID, supplierID)
	defer deletePartAttachments(ctx, h, partID)

	var supplierName string
	if err := h.queryRowContext(ctx, `SELECT name FROM company WHERE id=$1`, supplierID).Scan(&supplierName); err != nil {
		t.Fatalf("select supplier name: %v", err)
	}

	form := func(link, scope, order string) url.Values {
		return url.Values{"FILFileName": {link}, "FILPNRev": {"A"}, "category": {"itest-220"},
			"comment": {"c1"}, "order_id": {order}, "vendor_scope": {scope}}
	}
	sAtt := createPartAttachment(t, h, ctx, partID, form("http://example.test/220-s-"+smokeUniq("x"), fmt.Sprintf("s:%d", spID), "3"))
	mAtt := createPartAttachment(t, h, ctx, partID, form("http://example.test/220-m-"+smokeUniq("x"), fmt.Sprintf("m:%d", mpID), ""))
	plainLink := "http://example.test/220-p-" + smokeUniq("x")
	pAtt := createPartAttachment(t, h, ctx, partID, form(plainLink, "", ""))

	s := loadPartAttachment(t, h, ctx, sAtt)
	if int(s.SupplierPartID.Int64) != spID || s.MfgPartID.Valid || s.SortOrder.Int64 != 3 || s.Comment.String != "c1" || s.Rev.String != "A" {
		t.Errorf("supplier-scoped row = %+v, want supplier_part_id %d, no mfg, sort 3, comment c1, rev A", s, spID)
	}
	m := loadPartAttachment(t, h, ctx, mAtt)
	if int(m.MfgPartID.Int64) != mpID || m.SupplierPartID.Valid || m.SortOrder.Valid {
		t.Errorf("mfg-scoped row = %+v, want mfg_part_id %d, no supplier, NULL sort", m, mpID)
	}
	p := loadPartAttachment(t, h, ctx, pAtt)
	if p.SupplierPartID.Valid || p.MfgPartID.Valid || len(p.Hash.String) != 64 {
		t.Errorf("part-level row = %+v, want no scope and a 64-char hash", p)
	}

	rec := httptest.NewRecorder()
	h.PartAttachments(rec, withID(httptest.NewRequest(http.MethodGet,
		fmt.Sprintf("/part/%d/attachments?edit=%d", partID, sAtt), nil), partID))
	assertStatus(t, "PartAttachments", rec, http.StatusOK)
	body := rec.Body.String()
	for _, want := range []string{supplierName, fmt.Sprintf(`value="s:%d" selected`, spID)} {
		if !strings.Contains(body, want) {
			t.Errorf("PartAttachments body missing %q", want)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	bySupplier := h.fetchAttachmentsByVendor(req, partID, supplierScopeCol)
	if len(bySupplier) != 1 || len(bySupplier[spID]) != 1 || bySupplier[spID][0].ID != sAtt || bySupplier[spID][0].Category != "itest-220" {
		t.Errorf("fetchAttachmentsByVendor(supplier) = %+v, want only att %d under %d", bySupplier, sAtt, spID)
	}
	byMfg := h.fetchAttachmentsByVendor(req, partID, mfgScopeCol)
	if len(byMfg) != 1 || len(byMfg[mpID]) != 1 || byMfg[mpID][0].ID != mAtt {
		t.Errorf("fetchAttachmentsByVendor(mfg) = %+v, want only att %d under %d", byMfg, mAtt, mpID)
	}

	// Seed supplier_part 4002 belongs to part 3002, not this part.
	for scope, want := range map[string]string{
		"s:4002": "not linked to this part",
		"x:1":    "invalid linked vendor selection",
		"s:abc":  "invalid linked vendor selection",
	} {
		rec := httptest.NewRecorder()
		h.PartAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/part/%d/attachments", partID),
			form("http://example.test/220-bad-"+smokeUniq("x"), scope, "")), partID))
		assertStatus(t, "PartAttachmentCreate "+scope, rec, http.StatusOK)
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("PartAttachmentCreate(%s): body missing %q", scope, want)
		}
	}

	// Metadata-only update: same link, so file_name and hash stay; the scope and sort order clear.
	rec = httptest.NewRecorder()
	h.PartAttachmentUpdate(rec, withPath(postForm(fmt.Sprintf("/part/%d/attachments/%d", partID, sAtt), url.Values{
		"FILFileName": {s.FileName.String}, "FILPNRev": {"B"}, "category": {"itest-220b"}, "comment": {"c2"},
		"order_id": {""}, "vendor_scope": {""},
	}), "id", strconv.Itoa(partID), "attID", strconv.Itoa(sAtt)))
	assert302(t, "PartAttachmentUpdate", rec)
	u := loadPartAttachment(t, h, ctx, sAtt)
	if u.FileName != s.FileName || u.Hash != s.Hash || u.Rev.String != "B" || u.Category.String != "itest-220b" ||
		u.Comment.String != "c2" || u.SortOrder.Valid || u.SupplierPartID.Valid || u.MfgPartID.Valid {
		t.Errorf("after metadata update = %+v, want same file/hash, rev B, category itest-220b, comment c2, NULL sort and scope", u)
	}

	setPrimary := func(filID string) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.PartSetPrimaryAttachment(rec, withID(postForm(fmt.Sprintf("/part/%d/primary", partID),
			url.Values{"filid": {filID}}), partID))
		assert302(t, "PartSetPrimaryAttachment", rec)
	}
	setPrimary(strconv.Itoa(pAtt))
	if got := partPrimary(t, h, ctx, partID); got != pAtt {
		t.Errorf("primary after set = %d, want %d", got, pAtt)
	}
	setPrimary("")
	if got := partPrimary(t, h, ctx, partID); got != 0 {
		t.Errorf("primary after clear = %d, want none", got)
	}
}

// TestIntegration_AttachmentWhereUsed pins the where-used page: a link shared by a
// part and a supplier lists both, and an inactive row is left out (#220).
func TestIntegration_AttachmentWhereUsed(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	link := "http://example.test/220-where-" + smokeUniq("x")
	partID, partNumber, cleanupPart := seedThrowawayPart(t, h, ctx, "220wu")
	defer cleanupPart()
	_, cleanupAtt := seedThrowawayAttachment(t, h, ctx, partID, link, "Test")
	defer cleanupAtt()
	goneID, goneNumber, cleanupGone := seedThrowawayPart(t, h, ctx, "220wu-gone")
	defer cleanupGone()
	goneAtt, cleanupGoneAtt := seedThrowawayAttachment(t, h, ctx, goneID, link, "Test")
	defer cleanupGoneAtt()
	smokeExec(ctx, h, `UPDATE part_attachment SET is_active=FALSE WHERE id=$1`, goneAtt)

	supplierID, cleanupSupplier := seedSupplier(t, h, ctx)
	defer cleanupSupplier()
	var companyAtt int
	if err := h.queryRowContext(ctx,
		`INSERT INTO company_attachment (supplier_id, file_path) VALUES ($1,$2) RETURNING supplier_attachment_id`,
		supplierID, link).Scan(&companyAtt); err != nil {
		t.Fatalf("seed company_attachment: %v", err)
	}
	defer deleteCompanyAttachmentRow(ctx, h, companyAtt)
	var supplierName string
	if err := h.queryRowContext(ctx, `SELECT name FROM company WHERE id=$1`, supplierID).Scan(&supplierName); err != nil {
		t.Fatalf("select supplier name: %v", err)
	}

	rec := httptest.NewRecorder()
	h.AttachmentWhereUsed(rec, httptest.NewRequest(http.MethodGet, "/attachments/where-used?file="+url.QueryEscape(link), nil))
	assertStatus(t, "AttachmentWhereUsed", rec, http.StatusOK)
	body := rec.Body.String()
	for _, want := range []string{partNumber, supplierName} {
		if !strings.Contains(body, want) {
			t.Errorf("where-used body missing %q", want)
		}
	}
	if strings.Contains(body, goneNumber) {
		t.Errorf("where-used lists inactive attachment's part %q", goneNumber)
	}
}

// TestIntegration_APIPartLocalAttachments pins the PO import picker's list: active
// LOCAL: files only, with their base names (#156, #220).
func TestIntegration_APIPartLocalAttachments(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	partID, _, cleanupPart := seedThrowawayPart(t, h, ctx, "220local")
	defer cleanupPart()
	defer deletePartAttachments(ctx, h, partID)
	fileAtt, _ := seedThrowawayAttachment(t, h, ctx, partID, `LOCAL:sub\drawing.pdf`, "Test")
	seedThrowawayAttachment(t, h, ctx, partID, "LOCAL:folder/", "Test")
	seedThrowawayAttachment(t, h, ctx, partID, "http://example.test/x.pdf", "Test")
	goneAtt, _ := seedThrowawayAttachment(t, h, ctx, partID, "LOCAL:gone.pdf", "Test")
	smokeExec(ctx, h, `UPDATE part_attachment SET is_active=FALSE WHERE id=$1`, goneAtt)

	rec := httptest.NewRecorder()
	h.APIPartLocalAttachments(rec, withID(httptest.NewRequest(http.MethodGet,
		fmt.Sprintf("/api/part/%d/local-attachments", partID), nil), partID))
	assertStatus(t, "APIPartLocalAttachments", rec, http.StatusOK)
	var got []struct {
		ID       int    `json:"id"`
		BaseName string `json:"base_name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v (body %s)", err, rec.Body.String())
	}
	if len(got) != 1 || got[0].ID != fileAtt || got[0].BaseName != "drawing.pdf" {
		t.Errorf("local attachments = %+v, want only [{%d drawing.pdf}]", got, fileAtt)
	}
}

// companyAttachmentRow is the stored state of one company_attachment row.
type companyAttachmentRow struct {
	FilePath    string
	Notes, Hash sql.NullString
	SortOrder   sql.NullInt64
	IsActive    bool
}

func loadCompanyAttachment(t *testing.T, h *Handler, ctx context.Context, attID int) companyAttachmentRow {
	t.Helper()
	var a companyAttachmentRow
	if err := h.queryRowContext(ctx,
		`SELECT file_path, notes, hash, sort_order, is_active FROM company_attachment WHERE supplier_attachment_id=$1`,
		attID,
	).Scan(&a.FilePath, &a.Notes, &a.Hash, &a.SortOrder, &a.IsActive); err != nil {
		t.Fatalf("load company_attachment %d: %v", attID, err)
	}
	return a
}

// createCompanyAttachment posts SupplierAttachmentCreate and returns the new row's id.
func createCompanyAttachment(t *testing.T, h *Handler, ctx context.Context, supplierID int, form url.Values) int {
	t.Helper()
	rec := httptest.NewRecorder()
	h.SupplierAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/supplier/%d/attachments", supplierID), form), supplierID))
	assert302To(t, "SupplierAttachmentCreate", rec, fmt.Sprintf("/supplier/%d/attachments", supplierID))
	var id int
	if err := h.queryRowContext(ctx,
		`SELECT MAX(supplier_attachment_id) FROM company_attachment WHERE supplier_id=$1`, supplierID).Scan(&id); err != nil {
		t.Fatalf("capture new company attachment id: %v", err)
	}
	return id
}

func updateCompanyAttachment(t *testing.T, h *Handler, supplierID, attID int, form url.Values) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.SupplierAttachmentUpdate(rec, withPath(postForm(
		fmt.Sprintf("/supplier/%d/attachments/%d", supplierID, attID), form), "id", strconv.Itoa(supplierID), "attID", strconv.Itoa(attID)))
	assert302To(t, "SupplierAttachmentUpdate", rec, fmt.Sprintf("/supplier/%d/attachments", supplierID))
}

// TestIntegration_SupplierAttachments_ListUpdateDelete pins the supplier attachment
// round trip: stored fields, the listing, a metadata-only update, a file change
// (new hash), SupplierSetPrimaryAttachment, and the soft delete (#220).
func TestIntegration_SupplierAttachments_ListUpdateDelete(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	supplierID, cleanupSupplier := seedSupplier(t, h, ctx)
	defer cleanupSupplier()
	defer func() {
		smokeExec(ctx, h, `UPDATE company SET primary_attachment_id=NULL WHERE id=$1`, supplierID)
		smokeExec(ctx, h, `DELETE FROM company_attachment WHERE supplier_id=$1`, supplierID)
	}()

	link := "http://example.test/220-sup-" + smokeUniq("x")
	attID := createCompanyAttachment(t, h, ctx, supplierID, url.Values{
		"file_path": {link}, "notes": {" note-220 "}, "sort_order": {"2"}})
	a := loadCompanyAttachment(t, h, ctx, attID)
	if a.FilePath != link || a.Notes.String != "note-220" || a.SortOrder.Int64 != 2 || a.Hash.String != docfiles.HashLinkString(link) || !a.IsActive {
		t.Errorf("created row = %+v, want link, trimmed notes, sort 2, link hash, active", a)
	}

	rec := httptest.NewRecorder()
	h.SupplierAttachments(rec, withID(httptest.NewRequest(http.MethodGet,
		fmt.Sprintf("/supplier/%d/attachments", supplierID), nil), supplierID))
	assertStatus(t, "SupplierAttachments", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "note-220") {
		t.Errorf("SupplierAttachments body missing the attachment's notes")
	}

	updateCompanyAttachment(t, h, supplierID, attID, url.Values{"file_path": {link}, "notes": {"note-2"}, "sort_order": {""}})
	u := loadCompanyAttachment(t, h, ctx, attID)
	if u.FilePath != link || u.Hash != a.Hash || u.Notes.String != "note-2" || u.SortOrder.Valid {
		t.Errorf("after metadata update = %+v, want same link/hash, notes note-2, NULL sort", u)
	}

	link2 := "http://example.test/220-sup2-" + smokeUniq("x")
	updateCompanyAttachment(t, h, supplierID, attID, url.Values{"file_path": {link2}, "notes": {"note-3"}, "sort_order": {"5"}})
	u = loadCompanyAttachment(t, h, ctx, attID)
	if u.FilePath != link2 || u.Hash.String != docfiles.HashLinkString(link2) || u.Notes.String != "note-3" || u.SortOrder.Int64 != 5 {
		t.Errorf("after file change = %+v, want link2, its hash, notes note-3, sort 5", u)
	}

	supplierPrimary := func() int {
		t.Helper()
		var id sql.NullInt64
		if err := h.queryRowContext(ctx,
			`SELECT primary_attachment_id FROM company WHERE id=$1`, supplierID).Scan(&id); err != nil {
			t.Fatalf("select supplier primary: %v", err)
		}
		return int(id.Int64)
	}
	setPrimary := func(v string) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.SupplierSetPrimaryAttachment(rec, withID(postForm(fmt.Sprintf("/supplier/%d/primary", supplierID),
			url.Values{"attachment_id": {v}}), supplierID))
		assert302To(t, "SupplierSetPrimaryAttachment", rec, fmt.Sprintf("/supplier/%d/attachments", supplierID))
	}
	setPrimary("")
	if got := supplierPrimary(); got != 0 {
		t.Errorf("primary after clear = %d, want none", got)
	}
	setPrimary(strconv.Itoa(attID))
	if got := supplierPrimary(); got != attID {
		t.Errorf("primary after set = %d, want %d", got, attID)
	}

	rec = httptest.NewRecorder()
	h.SupplierAttachmentDelete(rec, withPath(postForm(
		fmt.Sprintf("/supplier/%d/attachments/%d/delete", supplierID, attID), url.Values{}), "id", strconv.Itoa(supplierID), "attID", strconv.Itoa(attID)))
	assert302(t, "SupplierAttachmentDelete", rec)
	if loadCompanyAttachment(t, h, ctx, attID).IsActive {
		t.Errorf("attachment still active after delete")
	}
	if got := supplierPrimary(); got != 0 {
		t.Errorf("primary after deleting the only attachment = %d, want none", got)
	}
}

// TestIntegration_SupplierAttachmentUpdate_RemovesOldFileFromSupplierRoot: replacing
// a supplier attachment's LOCAL: file removes the old file from the supplier files
// root it lives in, never a same-named file under Doc Control (#220).
func TestIntegration_SupplierAttachmentUpdate_RemovesOldFileFromSupplierRoot(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	docRoot := tempDocControlRoot(t, h)
	supRoot := t.TempDir()
	prevSupRoot := h.cfg().SupplierFilesRoot
	h.cfg().SupplierFilesRoot = supRoot
	defer func() { h.cfg().SupplierFilesRoot = prevSupRoot }()

	// Unique content, so the file's hash can't match a leftover row and trip the duplicate warning.
	const name = "old-220.txt"
	content := []byte(smokeUniq("220-root"))
	for _, root := range []string{docRoot, supRoot} {
		if err := os.WriteFile(filepath.Join(root, name), content, 0644); err != nil {
			t.Fatalf("write %s: %v", root, err)
		}
	}

	supplierID, cleanupSupplier := seedSupplier(t, h, ctx)
	defer cleanupSupplier()
	defer func() {
		smokeExec(ctx, h, `UPDATE company SET primary_attachment_id=NULL WHERE id=$1`, supplierID)
		smokeExec(ctx, h, `DELETE FROM company_attachment WHERE supplier_id=$1`, supplierID)
	}()
	attID := createCompanyAttachment(t, h, ctx, supplierID, url.Values{"file_path": {"LOCAL:" + name}})

	updateCompanyAttachment(t, h, supplierID, attID, url.Values{"file_path": {"http://example.test/220-new-" + smokeUniq("x")}})

	if _, err := os.Stat(filepath.Join(supRoot, name)); !os.IsNotExist(err) {
		t.Errorf("old supplier file still present (stat err %v), want removed", err)
	}
	if _, err := os.Stat(filepath.Join(docRoot, name)); err != nil {
		t.Errorf("same-named Doc Control file was removed: %v", err)
	}
}

// sharedRootFixture: SupplierFilesRoot blank (so supplier files share Doc Control), one file,
// and a part attachment and a supplier attachment both linking it (#233).
func sharedRootFixture(t *testing.T, h *Handler, ctx context.Context) (path string, partID, partAtt, supplierID, supplierAtt int, cleanup func()) {
	t.Helper()
	docRoot := tempDocControlRoot(t, h)
	prev := h.cfg().SupplierFilesRoot
	h.cfg().SupplierFilesRoot = ""
	var cleanups []func()
	cleanup = func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}
	cleanups = append(cleanups, func() { h.cfg().SupplierFilesRoot = prev })

	const name = "foo-233.txt"
	path = filepath.Join(docRoot, name)
	if err := os.WriteFile(path, []byte(smokeUniq("233")), 0644); err != nil {
		t.Fatal(err)
	}
	partID, _, cleanupPart := seedThrowawayPart(t, h, ctx, "233")
	cleanups = append(cleanups, cleanupPart)
	partAtt, cleanupAtt := seedThrowawayAttachment(t, h, ctx, partID, "LOCAL:"+name, "Test")
	cleanups = append(cleanups, cleanupAtt)
	cleanups = append(cleanups, func() { smokeExec(ctx, h, `UPDATE part SET primary_attachment_id=NULL WHERE id=$1`, partID) })
	supplierID, cleanupSupplier := seedSupplier(t, h, ctx)
	cleanups = append(cleanups, cleanupSupplier)
	cleanups = append(cleanups, func() {
		smokeExec(ctx, h, `UPDATE company SET primary_attachment_id=NULL WHERE id=$1`, supplierID)
		smokeExec(ctx, h, `DELETE FROM company_attachment WHERE supplier_id=$1`, supplierID)
	})
	smokeExec(ctx, h, `INSERT INTO company_attachment (supplier_id, file_path, is_active) VALUES ($1,$2,TRUE)`, supplierID, "LOCAL:"+name)
	if err := h.queryRowContext(ctx, `SELECT MAX(supplier_attachment_id) FROM company_attachment WHERE supplier_id=$1`, supplierID).Scan(&supplierAtt); err != nil {
		t.Fatal(err)
	}
	return path, partID, partAtt, supplierID, supplierAtt, cleanup
}

func TestIntegration_SharedRoot_PartReplaceKeepsSupplierLinkedFile(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	path, partID, partAtt, _, _, done := sharedRootFixture(t, h, ctx)
	defer done()

	rec := httptest.NewRecorder()
	h.PartAttachmentUpdate(rec, withPath(postForm(fmt.Sprintf("/part/%d/attachments/%d", partID, partAtt), url.Values{
		"FILFileName": {"http://example.test/233-new-" + smokeUniq("x")}, "category": {"Test"},
	}), "id", strconv.Itoa(partID), "attID", strconv.Itoa(partAtt)))
	assert302(t, "PartAttachmentUpdate", rec)

	if _, err := os.Stat(path); err != nil {
		t.Errorf("file still linked by a supplier attachment was removed: %v", err)
	}
}

func TestIntegration_SharedRoot_SupplierReplaceKeepsPartLinkedFile(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	path, _, _, supplierID, supplierAtt, done := sharedRootFixture(t, h, ctx)
	defer done()

	updateCompanyAttachment(t, h, supplierID, supplierAtt, url.Values{"file_path": {"http://example.test/233-new-" + smokeUniq("x")}})

	if _, err := os.Stat(path); err != nil {
		t.Errorf("file still linked by a part attachment was removed: %v", err)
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

// TestIntegration_ResolveAttachmentFileInput exercises resolveAttachmentFileInput's
// manual-link, import, move, collision, link-existing, replace-in-place, and
// part-not-found branches (#809).

func TestIntegration_ResolveAttachmentFileInput(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	partID, partNumber, partCleanup := seedThrowawayPart(t, h, ctx, "809")
	defer partCleanup()
	wantName := docfiles.BuildAttachmentFileName(partNumber, "A", "Integration Test Part", "Datasheet", ".txt")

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
	h := liveHandler(t)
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
	h.PartAttachmentUpdate(rec, withPath(postForm(fmt.Sprintf("/part/%d/attachments/%d", partC, attIDC),
		url.Values{"FILFileName": {link}, "FILPNRev": {"A"}, "category": {"itest-71"}, "comment": {"metadata only"}}),
		"id", strconv.Itoa(partC), "attID", strconv.Itoa(attIDC)))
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
	h.PartAttachmentUpdate(rec, withPath(postMultipart(t, fmt.Sprintf("/part/%d/attachments/%d", partD, attIDD),
		url.Values{"FILPNRev": {"A"}, "category": {"itest-71-inplace"}}, "upload_file", "new.txt", []byte("replaced bytes")),
		"id", strconv.Itoa(partD), "attID", strconv.Itoa(attIDD)))
	assert302(t, "PartAttachmentUpdate (in-place replace)", rec)

	var hashDAfter sql.NullString
	if err := h.queryRowContext(ctx,
		`SELECT hash FROM part_attachment WHERE id=$1`, attIDD,
	).Scan(&hashDAfter); err != nil {
		t.Fatalf("select hash after in-place replace: %v", err)
	}
	wantHash := docfiles.HashBytes([]byte("replaced bytes"))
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
	h := liveHandler(t)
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

// TestIntegration_DiscardImportOnlyIssuedName exercises (#572): Cancel on a
// duplicate-hash warning deletes only an imported file the server issued for a
// warning. A forged discard_import naming another unlinked file under the root
// must leave it on disk, for both the part and supplier flows.
func TestIntegration_DiscardImportOnlyIssuedName(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	discardRe := regexp.MustCompile(`name="discard_import" value="([^"]+)"`)

	// run uploads one body three times through create, so two duplicate
	// warnings are open at once (as in two tabs), then posts a forged Cancel
	// and both real ones, carrying the session cookie throughout. It returns
	// the uploaded bytes.
	run := func(t *testing.T, root string, create http.HandlerFunc, target string, ownerID int, vals url.Values) []byte {
		body := []byte("itest-572-" + strconv.FormatInt(time.Now().UnixNano(), 10))
		var cookies []*http.Cookie
		do := func(req *http.Request) *httptest.ResponseRecorder {
			for _, c := range cookies {
				req.AddCookie(c)
			}
			rec := httptest.NewRecorder()
			create(rec, withID(req, ownerID))
			if cs := rec.Result().Cookies(); len(cs) > 0 {
				cookies = cs
			}
			return rec
		}
		upload := func(category string) *httptest.ResponseRecorder {
			v := url.Values{}
			maps.Copy(v, vals)
			if category != "" {
				v.Set("category", category) // part flow: a different generated name, so no import collision
			}
			return do(postMultipart(t, target, v, "upload_file", "a.txt", body))
		}
		pathOf := func(link string) string { return filepath.Join(root, urlutil.StripLocalPrefix(link)) }
		cancel := func(link string) {
			assert302(t, "Cancel "+link, do(postForm(target, url.Values{"discard_import": {link}})))
		}

		assert302(t, "first upload", upload(""))
		var issued []string
		for _, cat := range []string{"itest-572-dup1", "itest-572-dup2"} {
			rec := upload(cat)
			assertStatus(t, "duplicate upload", rec, http.StatusOK)
			m := discardRe.FindStringSubmatch(rec.Body.String())
			if m == nil {
				t.Fatalf("no discard_import field in warning page: %s", rec.Body.String())
			}
			issued = append(issued, html.UnescapeString(m[1]))
		}

		victim := filepath.Join(root, "victim.txt")
		if err := os.WriteFile(victim, []byte("keep"), 0644); err != nil {
			t.Fatal(err)
		}
		cancel("LOCAL:victim.txt")
		if _, err := os.Stat(victim); err != nil {
			t.Errorf("forged discard_import removed an unlinked file: %v", err)
		}
		for _, link := range issued {
			if _, err := os.Stat(pathOf(link)); err != nil {
				t.Errorf("forged discard_import removed pending import %s: %v", link, err)
			}
		}

		for _, link := range issued {
			cancel(link)
			if _, err := os.Stat(pathOf(link)); !os.IsNotExist(err) {
				t.Errorf("real Cancel left imported file %s, stat err = %v", link, err)
			}
		}
		return body
	}

	t.Run("part", func(t *testing.T) {
		root := tempDocControlRoot(t, h)
		partID, _, cleanup := seedThrowawayPart(t, h, ctx, "572")
		defer cleanup()
		defer deletePartAttachments(ctx, h, partID)
		target := fmt.Sprintf("/part/%d/attachments", partID)
		body := run(t, root, h.PartAttachmentCreate, target, partID,
			url.Values{"FILPNRev": {"A"}, "category": {"itest-572"}})

		// A dummy upload sent with link_existing=1 links a file already on
		// disk; its warning must not make that file discardable.
		const name = "linked-victim.txt"
		victim := filepath.Join(root, name)
		if err := os.WriteFile(victim, body, 0644); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		h.PartAttachmentCreate(rec, withID(postMultipart(t, target, url.Values{"FILPNRev": {"A"}, "category": {"itest-572-link"},
			"link_existing": {"1"}, "link_name": {name}}, "upload_file", "dummy.txt", []byte("dummy")), partID))
		assertStatus(t, "link_existing duplicate", rec, http.StatusOK)
		if discardRe.MatchString(rec.Body.String()) {
			t.Error("warning for a link_existing post offers discard_import")
		}
		req := postForm(target, url.Values{"discard_import": {"LOCAL:" + name}})
		for _, c := range rec.Result().Cookies() {
			req.AddCookie(c)
		}
		rec = httptest.NewRecorder()
		h.PartAttachmentCreate(rec, withID(req, partID))
		assert302(t, "Cancel link_existing", rec)
		if _, err := os.Stat(victim); err != nil {
			t.Errorf("Cancel after link_existing removed the linked file: %v", err)
		}
	})

	t.Run("supplier", func(t *testing.T) {
		root := t.TempDir()
		prev := h.cfg().SupplierFilesRoot
		h.cfg().SupplierFilesRoot = root
		defer func() { h.cfg().SupplierFilesRoot = prev }()
		var supplierID int
		if err := h.queryRowContext(ctx,
			`INSERT INTO company (name, is_active) VALUES ($1,TRUE) RETURNING id`,
			"ITEST-572-"+strconv.FormatInt(time.Now().UnixNano(), 10),
		).Scan(&supplierID); err != nil {
			t.Fatalf("seed company: %v", err)
		}
		defer func() {
			_, _ = h.execContext(ctx, `UPDATE company SET primary_attachment_id=NULL WHERE id=$1`, supplierID)
			_, _ = h.execContext(ctx, `DELETE FROM company_attachment WHERE supplier_id=$1`, supplierID)
			_, _ = h.execContext(ctx, `DELETE FROM company WHERE id=$1`, supplierID)
		}()
		run(t, root, h.SupplierAttachmentCreate, fmt.Sprintf("/supplier/%d/attachments", supplierID), supplierID, url.Values{})
	})
}

// TestIntegration_DeleteAttachmentFileIfUnshared exercises the shared-attachment
// consolidation-on-delete check for both the part_attachment and company_attachment
// tables (#809) — in particular the orphan-risk case: a file still referenced by
// another active row must survive deletion of this row's reference to it.
func TestIntegration_DeleteAttachmentFileIfUnshared(t *testing.T) {
	h := liveHandler(t)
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
	h := liveHandler(t)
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
			deleteCompanyAttachmentRow(ctx, h, attID)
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
	h := liveHandler(t)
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
			h.PartAttachmentDelete(rec, withPath(
				postForm(fmt.Sprintf("/part/%d/attachments/%d/delete", partID, attID), url.Values{}), "id", strconv.Itoa(partID), "attID", strconv.Itoa(attID)))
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
			h.SupplierAttachmentDelete(rec, withPath(
				postForm(fmt.Sprintf("/supplier/%d/attachments/%d/delete", supplierID, attID), url.Values{}), "id", strconv.Itoa(supplierID), "attID", strconv.Itoa(attID)))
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

// TestIntegration_UpsertGeneratedAttachment exercises upsertGeneratedAttachment's
// find-or-create semantics directly, isolated from the PDF render pipeline (#821).
func TestIntegration_UpsertGeneratedAttachment(t *testing.T) {
	h := liveHandler(t)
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
		if _, err := docfiles.WriteInto(docRoot, oldName, []byte("old")); err != nil {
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
		if _, err := docfiles.WriteInto(docRoot, sharedName, []byte("shared")); err != nil {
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

// TestIntegration_AttachmentBatchImport pins the multi-file import and its
// collision/resume state machine (#70) before importAttachmentBatch is
// flattened from recursion to a loop (#578).
func TestIntegration_AttachmentBatchImport(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	files := []multipartFile{
		{"upload_file", "a.pdf", []byte("%PDF-1.4 batch file a")},
		{"upload_file", "b.pdf", []byte("%PDF-1.4 batch file b")},
	}
	startVals := url.Values{"batch_category": {"Drawing", "Datasheet"}, "FILPNRev": {"A"}}

	setup := func(t *testing.T) (partID int, root, n1, n2 string) {
		root = tempDocControlRoot(t, h)
		id, num, cleanup := seedThrowawayPart(t, h, ctx, "578")
		t.Cleanup(func() {
			deletePartAttachments(ctx, h, id)
			cleanup()
		})
		n1 = docfiles.BuildAttachmentFileName(num, "A", "Integration Test Part", "Drawing", ".pdf")
		n2 = docfiles.BuildAttachmentFileName(num, "A", "Integration Test Part", "Datasheet", ".pdf")
		return id, root, n1, n2
	}
	post := func(t *testing.T, partID int, vals url.Values, fs []multipartFile) *httptest.ResponseRecorder {
		req := postMultipartFiles(t, fmt.Sprintf("/part/%d/attachments", partID), vals, fs)
		rec := httptest.NewRecorder()
		h.PartAttachmentCreate(rec, withID(req, partID))
		return rec
	}
	hidden := func(t *testing.T, body, name string) string {
		t.Helper()
		m := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("no hidden %s in page", name)
		}
		return html.UnescapeString(m[1])
	}
	rows := func(t *testing.T, partID int) []string {
		t.Helper()
		rs, err := h.queryContext(ctx, `SELECT file_name FROM part_attachment WHERE part_id=$1 ORDER BY id`, partID)
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Close()
		var out []string
		for rs.Next() {
			var s string
			if err := rs.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}
	precreate := func(t *testing.T, root, name string) {
		t.Helper()
		if _, err := docfiles.WriteInto(root, name, []byte("existing")); err != nil {
			t.Fatal(err)
		}
	}
	resumeVals := func(t *testing.T, body string, link bool, linkName string) url.Values {
		v := url.Values{
			"FILPNRev":    {"A"},
			"batch_dir":   {hidden(t, body, "batch_dir")},
			"batch_total": {hidden(t, body, "batch_total")},
		}
		if link {
			v.Set("batch_remaining", hidden(t, body, "batch_remaining"))
			v.Set("batch_categories", hidden(t, body, "batch_categories"))
			v.Set("link_existing", "1")
			v.Set("link_name", linkName)
		}
		return v
	}
	wantRows := func(t *testing.T, partID int, want ...string) {
		t.Helper()
		if got := rows(t, partID); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("rows = %q, want %q", got, want)
		}
	}
	wantGone := func(t *testing.T, dir string) {
		t.Helper()
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("batch dir %s still exists (err %v)", dir, err)
		}
	}

	t.Run("no_collision", func(t *testing.T) {
		partID, root, n1, n2 := setup(t)
		rec := post(t, partID, startVals, files)
		assert302(t, "batch import", rec)
		if loc := rec.Header().Get("Location"); loc != fmt.Sprintf("/part/%d/attachments", partID) {
			t.Errorf("Location = %q", loc)
		}
		wantRows(t, partID, "LOCAL:"+n1, "LOCAL:"+n2)
		for _, n := range []string{n1, n2} {
			if _, err := os.Stat(filepath.Join(root, n)); err != nil {
				t.Errorf("file %s not imported: %v", n, err)
			}
		}
		var emptyHashes int
		if err := h.queryRowContext(ctx, `SELECT COUNT(*) FROM part_attachment WHERE part_id=$1 AND COALESCE(hash,'')=''`, partID).Scan(&emptyHashes); err != nil {
			t.Fatal(err)
		}
		if emptyHashes != 0 {
			t.Errorf("%d rows without a hash", emptyHashes)
		}
	})

	t.Run("collision_first_then_link_existing", func(t *testing.T) {
		partID, root, n1, n2 := setup(t)
		precreate(t, root, n1)
		rec := post(t, partID, startVals, files)
		body := rec.Body.String()
		if !strings.Contains(body, "Importing file 1 of 2") {
			t.Fatalf("want collision page for file 1 of 2, got status %d", rec.Code)
		}
		if got := hidden(t, body, "batch_remaining"); got != "000.pdf,001.pdf" {
			t.Errorf("batch_remaining = %q", got)
		}
		if got := hidden(t, body, "batch_categories"); got != "Drawing,Datasheet" {
			t.Errorf("batch_categories = %q", got)
		}
		if got := hidden(t, body, "batch_total"); got != "2" {
			t.Errorf("batch_total = %q", got)
		}
		wantRows(t, partID)
		dir := hidden(t, body, "batch_dir")

		rec = post(t, partID, resumeVals(t, body, true, n1), nil)
		assert302(t, "resume link existing", rec)
		wantRows(t, partID, "LOCAL:"+n1, "LOCAL:"+n2)
		if b, _ := os.ReadFile(filepath.Join(root, n1)); string(b) != "existing" {
			t.Errorf("linked file was overwritten: %q", b)
		}
		wantGone(t, dir)
	})

	t.Run("collision_second_file", func(t *testing.T) {
		partID, root, n1, n2 := setup(t)
		precreate(t, root, n2)
		rec := post(t, partID, startVals, files)
		body := rec.Body.String()
		if !strings.Contains(body, "Importing file 2 of 2") {
			t.Fatalf("want collision page for file 2 of 2, got status %d", rec.Code)
		}
		if got := hidden(t, body, "batch_remaining"); got != "001.pdf" {
			t.Errorf("batch_remaining = %q", got)
		}
		if got := hidden(t, body, "batch_categories"); got != "Datasheet" {
			t.Errorf("batch_categories = %q", got)
		}
		wantRows(t, partID, "LOCAL:"+n1)
	})

	t.Run("resume_link_applies_to_first_file_only", func(t *testing.T) {
		partID, root, n1, n2 := setup(t)
		precreate(t, root, n1)
		precreate(t, root, n2)
		body := post(t, partID, startVals, files).Body.String()
		rec := post(t, partID, resumeVals(t, body, true, n1), nil)
		body = rec.Body.String()
		if !strings.Contains(body, "Importing file 2 of 2") {
			t.Fatalf("want a second collision page for file 2 of 2, got status %d", rec.Code)
		}
		if got := hidden(t, body, "batch_remaining"); got != "001.pdf" {
			t.Errorf("batch_remaining = %q", got)
		}
		wantRows(t, partID, "LOCAL:"+n1)
	})

	t.Run("cancel_resume", func(t *testing.T) {
		partID, root, n1, _ := setup(t)
		precreate(t, root, n1)
		body := post(t, partID, startVals, files).Body.String()
		dir := hidden(t, body, "batch_dir")
		rec := post(t, partID, resumeVals(t, body, false, ""), nil)
		assert302(t, "resume cancel", rec)
		wantRows(t, partID)
		wantGone(t, dir)
	})

	t.Run("expired_batch", func(t *testing.T) {
		partID, _, _, _ := setup(t)
		rec := post(t, partID, url.Values{"batch_dir": {filepath.Join(os.TempDir(), "not-a-batch")}, "batch_total": {"2"}}, nil)
		if !strings.Contains(rec.Body.String(), "expired or is invalid") {
			t.Errorf("want expired-batch error, got status %d", rec.Code)
		}
	})
}

// TestIntegration_CompanyAttachmentSupplierFK pins company_attachment.supplier_id as an
// enforced foreign key (#583): no attachment for a missing company, and no deleting a
// company out from under its attachments.
func TestIntegration_CompanyAttachmentSupplierFK(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()

	link := "LOCAL:" + smokeUniq("itest-583-orphan")
	defer smokeExec(ctx, h, `DELETE FROM company_attachment WHERE file_path=$1`, link)
	_, err := h.execContext(ctx, `INSERT INTO company_attachment (supplier_id, file_path) VALUES ($1,$2)`, 999999999, link)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "fk_company_attachment_company") {
		t.Errorf("insert for a missing company: err = %v, want fk_company_attachment_company violation", err)
	}

	supplierID, cleanupSupplier := seedSupplier(t, h, ctx)
	defer cleanupSupplier()
	defer smokeExec(ctx, h, `DELETE FROM company_attachment WHERE supplier_id=$1`, supplierID)
	if _, err := h.execContext(ctx, `INSERT INTO company_attachment (supplier_id, file_path) VALUES ($1,$2)`, supplierID, link); err != nil {
		t.Fatalf("seed company_attachment: %v", err)
	}
	_, err = h.execContext(ctx, `DELETE FROM company WHERE id=$1`, supplierID)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "fk_company_attachment_company") {
		t.Errorf("delete of a company with an attachment: err = %v, want fk_company_attachment_company violation", err)
	}
}

// A link posted to a supplier that does not exist is refused, not stored as an orphan (#583).
func TestIntegration_SupplierAttachmentCreate_UnknownSupplier(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	const unknown = 999999999

	link := "http://example.test/583-" + smokeUniq("x")
	defer smokeExec(ctx, h, `DELETE FROM company_attachment WHERE file_path=$1`, link)

	rec := httptest.NewRecorder()
	h.SupplierAttachmentCreate(rec, withID(postForm(fmt.Sprintf("/supplier/%d/attachments", unknown),
		url.Values{"file_path": {link}}), unknown))
	if !strings.Contains(rec.Body.String(), "Error adding attachment") {
		t.Errorf("status %d, body missing %q", rec.Code, "Error adding attachment")
	}
	var n int
	if err := h.queryRowContext(ctx, `SELECT COUNT(*) FROM company_attachment WHERE file_path=$1`, link).Scan(&n); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if n != 0 {
		t.Errorf("stored %d rows for a missing supplier, want 0", n)
	}
}
