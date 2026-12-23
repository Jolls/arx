package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	arxbase "arx/internal/config"
)

// txFakeDriver is a database/sql driver whose only working operations are BEGIN/COMMIT/ROLLBACK.
type txFakeDriver struct {
	beginErr, commitErr error
	ended               []string // COMMITs and ROLLBACKs since the last txFakeHandler
}
type txFakeConn struct{ d *txFakeDriver }
type txFakeTx struct{ d *txFakeDriver }

func (d *txFakeDriver) Open(string) (driver.Conn, error) { return txFakeConn{d}, nil }
func (c txFakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("txFake: no statements")
}
func (c txFakeConn) Close() error { return nil }
func (c txFakeConn) Begin() (driver.Tx, error) {
	if c.d.beginErr != nil {
		return nil, c.d.beginErr
	}
	return txFakeTx{c.d}, nil
}
func (t txFakeTx) Commit() error   { t.d.ended = append(t.d.ended, "COMMIT"); return t.d.commitErr }
func (t txFakeTx) Rollback() error { t.d.ended = append(t.d.ended, "ROLLBACK"); return nil }

func init() {
	sql.Register("tx-fake", &txFakeDriver{})
	sql.Register("tx-fake-beginfail", &txFakeDriver{beginErr: errors.New("begin boom")})
	sql.Register("tx-fake-commitfail", &txFakeDriver{commitErr: errors.New("commit boom")})
}

// txFakeHandler builds a Handler on the named fake driver, debug logging on.
func txFakeHandler(t *testing.T, driverName string) *Handler {
	t.Helper()
	db, err := sql.Open(driverName, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.Driver().(*txFakeDriver).ended = nil
	cfg := &arxbase.Config{}
	cfg.SessionSecret, cfg.DebugMode = "test-secret", true
	return New(db, cfg, nil, nil)
}

// captureLog redirects the standard logger for the test and returns its buffer.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

// assertTxEnd checks the only COMMIT or ROLLBACK that reached the driver.
func assertTxEnd(t *testing.T, h *Handler, want string) {
	t.Helper()
	if got := h.database().Driver().(*txFakeDriver).ended; !slices.Equal(got, []string{want}) {
		t.Errorf("driver saw %v, want [%s]", got, want)
	}
}

func TestInTx_CommitsWhenFnReturnsNil(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	calls := 0
	err := h.inTx(context.Background(), func(tx *txLogger) error {
		calls++
		if tx == nil {
			t.Error("fn got a nil tx")
		}
		return nil
	})
	if err != nil {
		t.Errorf("inTx = %v, want nil", err)
	}
	if calls != 1 {
		t.Errorf("fn called %d times, want 1", calls)
	}
	assertTxEnd(t, h, "COMMIT")
}

func TestInTx_RollsBackWhenFnErrors(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	sentinel := errors.New("step failed")
	err := h.inTx(context.Background(), func(*txLogger) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Errorf("inTx = %v, want %v", err, sentinel)
	}
	assertTxEnd(t, h, "ROLLBACK")
}

func TestInTx_BeginErrorSkipsFn(t *testing.T) {
	h := txFakeHandler(t, "tx-fake-beginfail")
	called := false
	err := h.inTx(context.Background(), func(*txLogger) error { called = true; return nil })
	if err == nil || !strings.Contains(err.Error(), "begin boom") {
		t.Errorf("inTx = %v, want an error containing %q", err, "begin boom")
	}
	if called {
		t.Error("fn was called after BEGIN failed")
	}
}

func TestInTx_CommitErrorNoFalseRollback(t *testing.T) {
	h := txFakeHandler(t, "tx-fake-commitfail")
	err := h.inTx(context.Background(), func(*txLogger) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "commit boom") {
		t.Errorf("inTx = %v, want an error containing %q", err, "commit boom")
	}
	assertTxEnd(t, h, "COMMIT")
}

// TestTxBeginFailure_Responses pins what a handler renders when BEGIN fails. Since #509 a BEGIN
// failure shows the same response as a COMMIT failure.
func TestTxBeginFailure_Responses(t *testing.T) {
	h := txFakeHandler(t, "tx-fake-beginfail")
	captureLog(t)
	cases := []struct {
		name    string
		handler http.HandlerFunc
		path    map[string]string
		form    string
		want    string
	}{
		{"DuplicateRecord", h.DuplicateRecord, map[string]string{"id": "5"}, "", "commit error\n"},
		{"ResyncRecord", h.ResyncRecord, map[string]string{"id": "5"}, "", "resync error\n"},
		{"ArchiveStep", h.ArchiveStep, map[string]string{"id": "5", "testID": "7"}, "archived=1", "archive error\n"},
		{"LockForm", h.LockForm, map[string]string{"id": "5"}, "", "lock error\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(c.form))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			for k, v := range c.path {
				req.SetPathValue(k, v)
			}
			rec := httptest.NewRecorder()
			c.handler(rec, req)
			if rec.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want 500", rec.Code)
			}
			if got := rec.Body.String(); got != c.want {
				t.Errorf("body = %q, want %q", got, c.want)
			}
		})
	}
}

// TestTxScaffoldsUseInTx keeps every transaction in non-test code on h.inTx (#509): no hand-written
// commit flags, and beginTx is only defined and called in dbwrap.go (by inTx).
func TestTxScaffoldsUseInTx(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	beginTxCount := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			if strings.Contains(line, "committed := false") {
				t.Errorf("%s:%d: hand-written tx scaffold; use h.inTx", f, i+1)
			}
			if strings.Contains(line, "beginTx(") {
				if f != "dbwrap.go" {
					t.Errorf("%s:%d: beginTx outside dbwrap.go; use h.inTx", f, i+1)
				}
				beginTxCount++
			}
		}
	}
	if beginTxCount != 2 {
		t.Errorf("beginTx( appears %d times in non-test code, want 2 (definition + inTx)", beginTxCount)
	}
}

// A statement failing inside ResyncRecord's tx (here the claim: the fake driver runs none) rolls back
// and answers with the claim's 500 message (#524).
func TestResyncRecord_StatementErrorResponse(t *testing.T) {
	h := txFakeHandler(t, "tx-fake")
	captureLog(t)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", "5")
	rec := httptest.NewRecorder()
	h.ResyncRecord(rec, req)
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != "resync error\n" {
		t.Errorf("response = %d %q, want 500 %q", rec.Code, rec.Body.String(), "resync error\n")
	}
	assertTxEnd(t, h, "ROLLBACK")
}
