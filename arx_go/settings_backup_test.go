package main

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"arx/internal/settings"

	arxbase "arx/internal/config"
)

// The DigiKey secret's storage key must stay under the prefix, or the backup
// exclusion silently stops covering it (#119).
func TestDigikeyClientSecretKeyIsPrefixed(t *testing.T) {
	if !strings.HasPrefix(digikeyClientSecretKey, settings.SecretKeyPrefix) {
		t.Errorf("digikeyClientSecretKey %q is not excluded from the backup", digikeyClientSecretKey)
	}
}

// A table that can't be read is logged and skipped; the rest are still attempted.
func TestSettingsBackupContinuesPastFailedTables(t *testing.T) {
	db, err := sql.Open("nop-driver", "")
	if err != nil {
		t.Fatal(err)
	}
	db.Close() // every query now fails
	h := New(db, &arxbase.Config{SessionSecret: "x"}, nil, nil)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	rec := httptest.NewRecorder()
	h.SettingsBackup(rec, httptest.NewRequest(http.MethodGet, "/settings/backup", nil))

	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("response is not a zip: %v", err)
	}
	if len(zr.File) != 0 {
		t.Errorf("zip has %d entries, want none", len(zr.File))
	}
	for _, table := range append([]string{settings.BackupUsers, settings.BackupAppConfig}, settings.BackupTables...) {
		if !strings.Contains(logged.String(), "error exporting "+table+":") {
			t.Errorf("log does not name %s", table)
		}
	}
}
