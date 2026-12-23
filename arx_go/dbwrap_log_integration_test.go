//go:build integration

package main

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"arx/internal/dbq"
	"arx/internal/settings"
)

// Every way a statement reaches Postgres logs one line, with the arguments masked as pgx receives
// them (#574, #618), and counts one round trip (#581, #629). The read-only pool is one of them.
func TestIntegration_SQLLog_OncePerStatementAndMasked(t *testing.T) {
	h := liveHandler(t)
	ctx, st := withStats(context.Background())
	tx, err := h.beginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	type run func(q string, args ...any) error
	viaQuery := func(f func(context.Context, string, ...any) (*sql.Rows, error)) run {
		return func(q string, args ...any) error {
			rows, err := f(ctx, q, args...)
			if err != nil {
				return err
			}
			return rows.Close()
		}
	}
	paths := map[string]run{"queryReadOnlyContext": viaQuery(h.queryReadOnlyContext)}
	for name, db := range map[string]dbq.DBTX{"handlerDB": handlerDB{h}, "tx": tx} {
		paths[name+".QueryContext"] = viaQuery(db.QueryContext)
		paths[name+".QueryRowContext"] = func(q string, args ...any) error {
			var a, b string
			return db.QueryRowContext(ctx, q, args...).Scan(&a, &b)
		}
		paths[name+".ExecContext"] = func(q string, args ...any) error {
			_, err := db.ExecContext(ctx, q, args...)
			return err
		}
	}

	hash := "$2a$10$" + strings.Repeat("a", 53)
	key := settings.SecretKeyPrefix + "digikey_client"
	for name, run := range paths {
		for _, c := range []struct {
			args []any
			want string
		}{
			{[]any{hash, "bob"}, "[[REDACTED] bob]"},
			{[]any{key, "dk-s3cret"}, "[" + key + " [REDACTED]]"},
		} {
			*st = sqlStats{}
			got := captureSQL(t, h, func() {
				if err := run("SELECT $1::text,\n $2::text FROM pg_sleep(0.002)", c.args...); err != nil {
					t.Errorf("%s: %v", name, err)
				}
			})
			if want := []string{"[SQL] SELECT $1::text, $2::text FROM pg_sleep(0.002) | args=" + c.want}; !slices.Equal(got, want) {
				t.Errorf("%s: log = %q, want %q", name, got, want)
			}
			if st.count != 1 || st.queries != 1 || st.total <= 0 {
				t.Errorf("%s: count = %d, queries = %d, total = %s, want 1, 1 and a duration", name, st.count, st.queries, st.total)
			}
		}
	}
}

// inTx logs begin, the statements and one commit or rollback; only the statements are counted.
func TestIntegration_SQLLog_TxSequence(t *testing.T) {
	h := liveHandler(t)
	failed := errors.New("step failed")
	for end, ret := range map[string]error{"commit": nil, "rollback": failed} {
		ctx, st := withStats(context.Background())
		got := captureSQL(t, h, func() {
			err := h.inTx(ctx, func(tx *txLogger) error {
				if _, err := tx.ExecContext(ctx, "SELECT 1"); err != nil {
					t.Error(err)
				}
				return ret
			})
			if err != ret {
				t.Errorf("inTx = %v, want %v", err, ret)
			}
		})
		if want := []string{"[SQL] begin | args=[]", "[SQL] SELECT 1 | args=[]", "[SQL] " + end + " | args=[]"}; !slices.Equal(got, want) {
			t.Errorf("log = %q, want %q", got, want)
		}
		if st.count != 1 {
			t.Errorf("%s: count = %d, want 1", end, st.count)
		}
	}
}
