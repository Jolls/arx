package auth

import (
	"context"
	"database/sql"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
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
