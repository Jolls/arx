//go:build integration

package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	arxdb "arx/internal/db"
)

// Write paths and gates neither suite reached (#627).

// The approval gate on printing (#267): only an approved PO prints; an RFQ needs no approval.
func TestIntegration_POPrintApprovalGate(t *testing.T) {
	h, f := lifecycleSetup(t)
	const refusal = "This PO must be approved before it can be printed."
	for _, c := range []struct {
		suffix, status, approval string
		printable                bool
	}{
		{"g1", "draft", "not_submitted", false},
		{"g2", "draft", "pending", false},
		{"g3", "draft", "rejected", false},
		{"g4", "draft", "approved", true},
		{"g5", "rfq", "not_submitted", true},
	} {
		num, _, _ := seedLifecyclePO(t, h, f, c.suffix, c.status, c.approval, "", lcLine{f.P1, 1})
		rec := httptest.NewRecorder()
		h.POPrint(rec, adminCtx(withPath(getReq("/po/x/print"), "id", num)))
		refused := strings.Contains(rec.Body.String(), refusal)
		printed := strings.Contains(rec.Body.String(), num+" PQ1</title>")
		if refused == c.printable || printed != c.printable {
			t.Errorf("%s/%s: refused = %v, document rendered = %v, want printable = %v", c.status, c.approval, refused, printed, c.printable)
		}
	}
}

// A build refused for its quantity moves no stock: no build and no ledger row.
func TestIntegration_PartBuildCreateBadQuantity(t *testing.T) {
	h := liveHandler(t)
	const asm = 3005 // seed ASM with a BOM
	counts := func() (builds, txns int) {
		t.Helper()
		wScan(t, h, `SELECT (SELECT COUNT(*) FROM build), (SELECT COUNT(*) FROM inventory_transaction)`, nil, &builds, &txns)
		return builds, txns
	}
	for _, qty := range []string{"0", "-2", "abc", ""} {
		builds, txns := counts()
		rec := httptest.NewRecorder()
		h.PartBuildCreate(rec, adminCtx(withID(postForm("/part/x/build", url.Values{"qty": {qty}, "lot[3012]": {"8302"}}), asm)))
		if !strings.Contains(rec.Body.String(), "Enter a positive build quantity.") {
			t.Errorf("qty %q: status %d, want the quantity refusal", qty, rec.Code)
		}
		if b, n := counts(); b != builds || n != txns {
			t.Errorf("qty %q: builds %d -> %d, ledger rows %d -> %d, want unchanged", qty, builds, b, txns, n)
		}
	}
}

// First run: with no active user, POST /login creates an admin and signs them in; once a user
// exists the same form cannot create another. A private schema stands in for an empty users table.
func TestIntegration_LoginPostFirstRunAdmin(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	schema := "itest627_" + strconv.Itoa(os.Getpid())
	if _, err := h.execContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Skipf("the test login cannot create a schema: %v", err)
	}
	t.Cleanup(func() { smokeExec(ctx, h, "DROP SCHEMA "+schema+" CASCADE") })
	if _, err := h.execContext(ctx, "CREATE TABLE "+schema+".users (LIKE public.users INCLUDING ALL)"); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(os.Getenv("ARX_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema+",public")
	u.RawQuery = q.Encode()
	db, err := arxdb.Connect(u.String())
	if err != nil {
		t.Fatal(err)
	}
	first := New(db, h.cfg(), templatesFS, nil)
	first.update(func(s *runtimeState) { s.conn = newDBConn(db, u.String()) })
	t.Cleanup(first.CloseDB) // runs before the schema is dropped

	login := func(vals url.Values) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		first.LoginPost(rec, postForm("/login", vals))
		return rec
	}
	users := func() (n int) {
		t.Helper()
		wScan(t, first, `SELECT COUNT(*) FROM users`, nil, &n)
		return n
	}

	rec := login(url.Values{"username": {"owner"}, "password": {"pw-627"}})
	if loc := rec.Header().Get("Location"); loc != "/login?error=all+fields+required" || users() != 0 {
		t.Fatalf("missing display name: Location %q, %d users, want the required-fields error and none", loc, users())
	}

	rec = login(url.Values{"username": {"owner"}, "password": {"pw-627"}, "display_name": {"Owner"}})
	if loc := rec.Header().Get("Location"); loc != "/parts" || len(rec.Result().Cookies()) == 0 {
		t.Errorf("first run: Location %q, %d cookies, want /parts and a session", loc, len(rec.Result().Cookies()))
	}
	var admin, approvePO, approveRecords bool
	var hash string
	wScan(t, first, `SELECT is_admin, can_approve_po, can_approve_records, password_hash FROM users WHERE username='owner'`,
		nil, &admin, &approvePO, &approveRecords, &hash)
	if !admin || approvePO || approveRecords || bcrypt.CompareHashAndPassword([]byte(hash), []byte("pw-627")) != nil {
		t.Errorf("first user: admin=%v approvePO=%v approveRecords=%v, want an admin only, with the password hashed", admin, approvePO, approveRecords)
	}

	rec = login(url.Values{"username": {"intruder"}, "password": {"pw"}, "display_name": {"Intruder"}})
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/login?error=invalid") || users() != 1 {
		t.Errorf("second setup attempt: Location %q, %d users, want a failed login and 1", loc, users())
	}
}

// PO and supplier folder uploads write into the entity's own folder, never over an existing file
// and never outside it.
func TestIntegration_FolderUploads(t *testing.T) {
	h, f := lifecycleSetup(t)
	num, _, _ := seedLifecyclePO(t, h, f, "up", "draft", "not_submitted", "")
	poRoot, supRoot := t.TempDir(), t.TempDir()
	savedPO, savedSup := h.cfg().POFolderRoot, h.cfg().SupplierFilesRoot
	h.cfg().POFolderRoot, h.cfg().SupplierFilesRoot = poRoot, supRoot
	defer func() { h.cfg().POFolderRoot, h.cfg().SupplierFilesRoot = savedPO, savedSup }()

	for _, c := range []struct {
		name, root, folder, id, url string
		top, sub                    http.HandlerFunc
	}{
		{"PO", poRoot, num + " PQ1", num, "/po/" + num, h.POFolderUpload, h.POFolderUploadSub},
		{"supplier", supRoot, "PQ1", strconv.Itoa(f.Co), "/supplier/" + strconv.Itoa(f.Co), h.SupplierFolderUpload, h.SupplierFolderUploadSub},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(c.root, c.folder)
			if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			upload := func(handler http.HandlerFunc, splat, file, body string) *httptest.ResponseRecorder {
				target := c.url + "/folder-upload"
				if splat != "" {
					target += "/" + splat
				}
				rec := httptest.NewRecorder()
				handler(rec, withPath(postMultipart(t, target, nil, "upload", file, []byte(body)), "id", c.id))
				return rec
			}
			content := func(path, want string) {
				t.Helper()
				if got, err := os.ReadFile(path); err != nil || string(got) != want {
					t.Errorf("%s = %q, %v, want %q", path, got, err, want)
				}
			}

			assert302To(t, "top upload", upload(c.top, "", "cert.txt", "first"), c.url+"/folder")
			content(filepath.Join(dir, "cert.txt"), "first")
			assertStatus(t, "same name again", upload(c.top, "", "cert.txt", "second"), http.StatusConflict)
			content(filepath.Join(dir, "cert.txt"), "first")
			assert302To(t, "subfolder upload", upload(c.sub, "sub", "cert.txt", "third"), c.url+"/folder/sub")
			content(filepath.Join(dir, "sub", "cert.txt"), "third")

			// ".." segments are dropped, so an upload aimed above the folder lands in it.
			assert302(t, "escape", upload(c.sub, "../..", "out.txt", "out"))
			content(filepath.Join(dir, "out.txt"), "out")
			for _, above := range []string{c.root, filepath.Dir(c.root)} {
				if _, err := os.Stat(filepath.Join(above, "out.txt")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("escaping upload reached %s: %v", above, err)
				}
			}
		})
	}
}

// A blank secret keeps the stored one; a blank client ID clears both (#106).
func TestIntegration_SettingsDigiKeySave(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	for _, key := range []string{digikeyClientIDKey, digikeyClientSecretKey} {
		var old string
		err := h.queryRowContext(ctx, `SELECT setting_value FROM app_config WHERE setting_key=$1`, key).Scan(&old)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if errors.Is(err, sql.ErrNoRows) {
				smokeExec(ctx, h, `DELETE FROM app_config WHERE setting_key=$1`, key)
			} else {
				smokeExec(ctx, h, `UPDATE app_config SET setting_value=$2 WHERE setting_key=$1`, key, old)
			}
		})
	}

	for _, c := range []struct{ name, id, secret, wantID, wantSecret string }{
		{"new pair", "id-1", "secret-1", "id-1", "secret-1"},
		{"blank secret", "id-2", "", "id-2", "secret-1"},
		{"blank ID", "", "secret-3", "", ""},
	} {
		rec := httptest.NewRecorder()
		h.SettingsDigiKeySave(rec, adminCtx(postForm("/settings/digikey", url.Values{
			"digikey_client_id": {c.id}, "digikey_client_secret": {c.secret}})))
		assert302(t, c.name, rec)
		id, secret := h.appConfigGetOr(ctx, digikeyClientIDKey, ""), h.appConfigGetOr(ctx, digikeyClientSecretKey, "")
		if id != c.wantID || secret != c.wantSecret {
			t.Errorf("%s: stored %q / %q, want %q / %q", c.name, id, secret, c.wantID, c.wantSecret)
		}
	}
}
