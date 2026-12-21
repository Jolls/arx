package auth

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/crypto/bcrypt"
)

// Authenticate reports a DB failure as an error, not as bad credentials (#513).
// A closed pool fails every query without touching the network.
func TestAuthenticate_DBErrorReturnsError(t *testing.T) {
	db, err := sql.Open("pgx", "postgres://u@127.0.0.1:1/x")
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	u, err := New(db).Authenticate(context.Background(), "alice", "pw")
	if err == nil || u != nil {
		t.Errorf("Authenticate on a closed DB = %v, %v; want nil user and an error", u, err)
	}
}

// fakeDriver serves a fixed result set to every query, so Authenticate can run without a database.
type fakeDriver struct{ rows [][]driver.Value }

func (d fakeDriver) Open(string) (driver.Conn, error) { return fakeConn(d), nil }

type fakeConn fakeDriver

func (c fakeConn) Prepare(string) (driver.Stmt, error) { return fakeStmt(c), nil }
func (fakeConn) Close() error                          { return nil }
func (fakeConn) Begin() (driver.Tx, error)             { return nil, errors.New("fakeConn: no transactions") }

type fakeStmt fakeConn

func (fakeStmt) Close() error  { return nil }
func (fakeStmt) NumInput() int { return -1 }
func (fakeStmt) Exec([]driver.Value) (driver.Result, error) {
	return nil, errors.New("fakeStmt: no exec")
}
func (s fakeStmt) Query([]driver.Value) (driver.Rows, error) {
	return &fakeRows{rows: s.rows}, nil
}

// fakeRows has the columns of GetActiveUserByUsername.
type fakeRows struct {
	rows [][]driver.Value
	i    int
}

func (*fakeRows) Columns() []string {
	return []string{"id", "username", "display_name", "password_hash", "default_route", "session_epoch"}
}
func (*fakeRows) Close() error { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

var fakeDriverSeq atomic.Int64

// fakeService returns a Service whose every query yields rows.
func fakeService(t *testing.T, rows [][]driver.Value) *Service {
	t.Helper()
	name := fmt.Sprintf("fakeauth-%d", fakeDriverSeq.Add(1))
	sql.Register(name, fakeDriver{rows: rows})
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db)
}

// userRow is one GetActiveUserByUsername row whose password is "right".
func userRow(t *testing.T) [][]driver.Value {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("right"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return [][]driver.Value{{int64(7), "alice", "Alice A", string(hash), "/pos", int64(2)}}
}

func TestAuthenticate_NoRowReturnsNilNil(t *testing.T) {
	u, err := fakeService(t, nil).Authenticate(context.Background(), "nobody", "pw")
	if u != nil || err != nil {
		t.Errorf("Authenticate(unknown) = %v, %v; want nil, nil", u, err)
	}
}

func TestAuthenticate_WrongPasswordReturnsNilNil(t *testing.T) {
	u, err := fakeService(t, userRow(t)).Authenticate(context.Background(), "alice", "wrong")
	if u != nil || err != nil {
		t.Errorf("Authenticate(wrong password) = %v, %v; want nil, nil", u, err)
	}
}

func TestAuthenticate_SuccessReturnsLoginUser(t *testing.T) {
	u, err := fakeService(t, userRow(t)).Authenticate(context.Background(), "alice", "right")
	if err != nil || u == nil {
		t.Fatalf("Authenticate(right password) = %v, %v; want a user", u, err)
	}
	want := User{ID: 7, Username: "alice", DisplayName: "Alice A", DefaultRoute: "/pos", SessionEpoch: 2}
	if *u != want {
		t.Errorf("user = %+v, want %+v", *u, want)
	}
}

// stubCompare counts compareHash calls (delegating to the real compare) and records the last hash.
// Tests using it must not run in parallel.
func stubCompare(t *testing.T) (calls *int, lastHash *string) {
	t.Helper()
	orig := compareHash
	calls, lastHash = new(int), new(string)
	compareHash = func(hash, pw []byte) error {
		*calls++
		*lastHash = string(hash)
		return orig(hash, pw)
	}
	t.Cleanup(func() { compareHash = orig })
	return calls, lastHash
}

// An unknown or inactive username still pays for one bcrypt compare, against dummyHash (#575).
func TestAuthenticate_NoRowRunsDummyCompare(t *testing.T) {
	calls, lastHash := stubCompare(t)
	u, err := fakeService(t, nil).Authenticate(context.Background(), "nobody", "pw")
	if u != nil || err != nil {
		t.Errorf("Authenticate(unknown) = %v, %v; want nil, nil", u, err)
	}
	if *calls != 1 || *lastHash != dummyHash {
		t.Errorf("compare calls = %d (last hash %q), want 1 against dummyHash", *calls, *lastHash)
	}
}

func TestAuthenticate_KnownUserRunsOneCompare(t *testing.T) {
	calls, _ := stubCompare(t)
	fakeService(t, userRow(t)).Authenticate(context.Background(), "alice", "wrong")
	if *calls != 1 {
		t.Errorf("compare calls = %d, want 1", *calls)
	}
}

func TestDummyHashIsDefaultCost(t *testing.T) {
	if c, err := bcrypt.Cost([]byte(dummyHash)); err != nil || c != bcrypt.DefaultCost {
		t.Errorf("bcrypt.Cost(dummyHash) = %d, %v; want %d", c, err, bcrypt.DefaultCost)
	}
}
