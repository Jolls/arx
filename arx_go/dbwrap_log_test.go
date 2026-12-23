package main

import (
	"context"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestObserveSQL_PrintsNonSecretArgs(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	buf := captureLog(t)
	h.observeSQL(context.Background(), "SELECT  *\n FROM part WHERE id = $1 AND name = $2", []any{7, "widget"})
	if want := "[SQL] SELECT * FROM part WHERE id = $1 AND name = $2 | args=[7 widget]"; !strings.Contains(buf.String(), want) {
		t.Errorf("log = %q, want it to contain %q", buf.String(), want)
	}
}

// #574: bcrypt hashes (CreateUser/SetUserPassword args) must not reach the debug log.
func TestObserveSQL_RedactsBcryptHash(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{string(hash), "$2b$10$" + strings.Repeat("b", 53), "$2y$10$" + strings.Repeat("y", 53)} {
		hd := txFakeHandler(t, "tx-fake")
		buf := captureLog(t)
		args := []any{h, 42}
		hd.observeSQL(context.Background(), "UPDATE users SET password_hash = $1 WHERE id = $2", args)
		logs := buf.String()
		if strings.Contains(logs, h) || !strings.Contains(logs, "args=[[REDACTED] 42]") {
			t.Errorf("hash %q: log = %q, want args=[[REDACTED] 42]", h[:4], logs)
		}
		if args[0] != h {
			t.Errorf("caller's args were mutated: %v", args[0])
		}
	}
}

const txFakeStmtErr = "txFake: no statements" // what every statement on the fake driver returns

// DebugMode is read per statement, so turning it off also silences an open transaction. Without
// sqlStats on the ctx (profileRequest adds it in debug mode only) nothing is timed either.
func TestObserveSQL_DebugOff(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	h.update(func(s *runtimeState) { s.cfg.DebugMode = false })
	buf := captureLog(t)
	if end := h.observeSQL(context.Background(), "SELECT 1", nil); end != nil {
		t.Error("statement is timed with no sqlStats on the ctx")
	}
	if buf.Len() != 0 {
		t.Errorf("log = %q, want nothing", buf.String())
	}
}

// begin, commit and rollback are logged but are not round trips in the stats.
func TestObserveSQL_CountsStatementsNotTxControl(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	buf := captureLog(t)
	ctx, st := withStats(context.Background())
	for _, q := range []string{"begin", "SELECT 1", "commit", "rollback"} {
		if end := h.observeSQL(ctx, q, nil); end != nil {
			end()
		}
	}
	if st.count != 1 || st.queries != 1 {
		t.Errorf("count = %d, queries = %d, want 1 and 1", st.count, st.queries)
	}
	if n := strings.Count(buf.String(), "[SQL] "); n != 4 {
		t.Errorf("%d statements logged, want 4: %q", n, buf.String())
	}
}

// A service built before a Settings connection swap must use the new connection.
func TestHandlerDB_UsesConnectionAfterSwap(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	captureLog(t)
	d := handlerDB{h}
	next := txFakeHandler(t, "tx-fake").database()
	old := h.database()
	h.update(func(s *runtimeState) { s.conn = &dbConn{db: next} })
	old.Close()
	if _, err := d.ExecContext(context.Background(), "SELECT 1"); err == nil || err.Error() != txFakeStmtErr {
		t.Errorf("err = %v, want %q from the new connection", err, txFakeStmtErr)
	}
}

func TestQueryReadOnly_PrefersReadOnlyHandle(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	captureLog(t)
	open, closed := h.database(), txFakeHandler(t, "tx-fake").database()
	closed.Close()
	for name, conn := range map[string]*dbConn{
		"ro set": {db: closed, ro: open},
		"ro nil": {db: open},
	} {
		h.update(func(s *runtimeState) { s.conn = conn })
		if _, err := h.queryReadOnlyContext(context.Background(), "SELECT 1"); err == nil || err.Error() != txFakeStmtErr {
			t.Errorf("%s: err = %v, want %q from the open handle", name, err, txFakeStmtErr)
		}
	}
}
