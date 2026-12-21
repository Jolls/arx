package main

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestLogSQL_PrintsNonSecretArgs(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	buf := captureLog(t)
	h.logSQL("SELECT  *\n FROM part WHERE id = $1 AND name = $2", 7, "widget")
	if want := "[SQL] SELECT * FROM part WHERE id = $1 AND name = $2 | args=[7 widget]"; !strings.Contains(buf.String(), want) {
		t.Errorf("log = %q, want it to contain %q", buf.String(), want)
	}
}

// #574: bcrypt hashes (CreateUser/SetUserPassword args) must not reach the debug log.
func TestLogSQL_RedactsBcryptHash(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{string(hash), "$2b$10$" + strings.Repeat("b", 53), "$2y$10$" + strings.Repeat("y", 53)} {
		hd := txFakeHandler(t, "tx-fake")
		buf := captureLog(t)
		args := []any{h, 42}
		hd.logSQL("UPDATE users SET password_hash = $1 WHERE id = $2", args...)
		logs := buf.String()
		if strings.Contains(logs, h) || !strings.Contains(logs, "args=[[REDACTED] 42]") {
			t.Errorf("hash %q: log = %q, want args=[[REDACTED] 42]", h[:4], logs)
		}
		if args[0] != h {
			t.Errorf("caller's args were mutated: %v", args[0])
		}
	}
}
