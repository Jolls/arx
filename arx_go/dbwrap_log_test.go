package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"arx/internal/dbq"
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

// loggedPath is one way a statement reaches the database; run returns the driver's error.
type loggedPath struct {
	name string
	run  func(ctx context.Context, query string, args ...any) error
}

// loggedPaths lists every logging path of h, with the transaction ones on tx.
func loggedPaths(h *Handler, tx *txLogger) []loggedPath {
	rows := func(f func(context.Context, string, ...any) (*sql.Rows, error)) func(context.Context, string, ...any) error {
		return func(ctx context.Context, q string, args ...any) error { _, err := f(ctx, q, args...); return err }
	}
	row := func(f func(context.Context, string, ...any) *sql.Row) func(context.Context, string, ...any) error {
		return func(ctx context.Context, q string, args ...any) error { return f(ctx, q, args...).Err() }
	}
	exec := func(f func(context.Context, string, ...any) (sql.Result, error)) func(context.Context, string, ...any) error {
		return func(ctx context.Context, q string, args ...any) error { _, err := f(ctx, q, args...); return err }
	}
	d := handlerDB{h}
	return []loggedPath{
		{"h.queryContext", rows(h.queryContext)},
		{"h.queryRowContext", row(h.queryRowContext)},
		{"h.execContext", exec(h.execContext)},
		{"h.queryReadOnlyContext", rows(h.queryReadOnlyContext)},
		{"handlerDB.QueryContext", rows(d.QueryContext)},
		{"handlerDB.QueryRowContext", row(d.QueryRowContext)},
		{"handlerDB.ExecContext", exec(d.ExecContext)},
		{"txLogger.QueryContext", rows(tx.QueryContext)},
		{"txLogger.QueryRowContext", row(tx.QueryRowContext)},
		{"txLogger.ExecContext", exec(tx.ExecContext)},
	}
}

const txFakeStmtErr = "txFake: no statements" // what every statement on the fake driver returns

func fakeTx(t *testing.T, h *Handler) *txLogger {
	t.Helper()
	tx, err := h.beginTx(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback() })
	return tx
}

// noLogFlags drops the timestamp so whole log lines can be compared.
func noLogFlags(t *testing.T) {
	t.Helper()
	prev := log.Flags()
	log.SetFlags(0)
	t.Cleanup(func() { log.SetFlags(prev) })
}

// Every path logs the same single line, masks bcrypt hashes (#574), returns the driver's error and
// counts one round trip (#581).
func TestLoggedPaths_SameLineAndRedaction(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	noLogFlags(t)
	hash := "$2a$10$" + strings.Repeat("a", 53)
	for _, p := range loggedPaths(h, fakeTx(t, h)) {
		t.Run(p.name, func(t *testing.T) {
			buf := captureLog(t)
			st := &sqlStats{}
			ctx := context.WithValue(context.Background(), ctxSQLStatsKey, st)
			err := p.run(ctx, "UPDATE  users\n SET password_hash = $1 WHERE id = $2", hash, 42)
			if err == nil || err.Error() != txFakeStmtErr {
				t.Errorf("err = %v, want %q", err, txFakeStmtErr)
			}
			if want := "[SQL] UPDATE users SET password_hash = $1 WHERE id = $2 | args=[[REDACTED] 42]\n"; buf.String() != want {
				t.Errorf("log = %q, want %q", buf.String(), want)
			}
			if st.count != 1 || st.queries != 1 {
				t.Errorf("count = %d, queries = %d, want 1 and 1", st.count, st.queries)
			}
		})
	}
}

// DebugMode is read per statement, so turning it off also silences an open transaction.
func TestLoggedPaths_DebugOffLogsNothing(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	tx := fakeTx(t, h)
	h.update(func(s *runtimeState) { s.cfg.DebugMode = false })
	buf := captureLog(t)
	for _, p := range loggedPaths(h, tx) {
		if err := p.run(context.Background(), "SELECT 1"); err == nil || err.Error() != txFakeStmtErr {
			t.Errorf("%s: err = %v, want %q", p.name, err, txFakeStmtErr)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Errorf("Commit: %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("log = %q, want nothing", buf.String())
	}
}

func TestInTx_LogSequence(t *testing.T) {
	const stmt = "[SQL] SELECT 1 | args=[]\n"
	sentinel := errors.New("step failed")
	for _, c := range []struct {
		name string
		ret  error
		want string
	}{
		{"commit", nil, stmt + "[SQL] COMMIT | args=[]\n"},
		{"rollback", sentinel, stmt + "[SQL] ROLLBACK | args=[]\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := txFakeHandler(t, "tx-fake")
			noLogFlags(t)
			buf := captureLog(t)
			st := &sqlStats{}
			ctx := context.WithValue(context.Background(), ctxSQLStatsKey, st)
			var tx *txLogger
			err := h.inTx(ctx, func(x *txLogger) error {
				tx = x
				tx.ExecContext(ctx, "SELECT 1")
				return c.ret
			})
			if err != c.ret {
				t.Errorf("inTx = %v, want %v", err, c.ret)
			}
			if err := tx.Rollback(); err != nil {
				t.Errorf("Rollback on a finished tx = %v, want nil", err)
			}
			if buf.String() != c.want {
				t.Errorf("log = %q, want %q", buf.String(), c.want)
			}
			if st.count != 1 { // COMMIT/ROLLBACK are logged but not counted
				t.Errorf("count = %d, want 1", st.count)
			}
		})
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

// Without a connection (nil *sql.DB) a statement is logged and then panics; callers check
// h.database() first.
func TestLoggedPaths_NoConnectionPanicsAfterLogging(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	tx := fakeTx(t, h)
	h.update(func(s *runtimeState) { s.conn = &dbConn{} })
	if h.database() != nil || !h.dbUnusable() {
		t.Fatal("handler still reports a connection")
	}
	for _, p := range loggedPaths(h, tx) {
		if strings.HasPrefix(p.name, "txLogger.") {
			continue
		}
		t.Run(p.name, func(t *testing.T) {
			buf := captureLog(t)
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
				if !strings.Contains(buf.String(), "[SQL] SELECT 1 | args=[]") {
					t.Errorf("log = %q, want the statement", buf.String())
				}
			}()
			p.run(context.Background(), "SELECT 1")
		})
	}
}

// PrepareContext is there for dbq.DBTX only: it reaches the driver and logs nothing.
func TestPrepareContext_NotLogged(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	tx := fakeTx(t, h)
	buf := captureLog(t)
	for name, db := range map[string]dbq.DBTX{"handlerDB": handlerDB{h}, "txLogger": tx} {
		if _, err := db.PrepareContext(context.Background(), "SELECT 1"); err == nil || err.Error() != txFakeStmtErr {
			t.Errorf("%s: err = %v, want %q", name, err, txFakeStmtErr)
		}
	}
	if buf.Len() != 0 {
		t.Errorf("log = %q, want nothing", buf.String())
	}
}
