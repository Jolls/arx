package main

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	arxdb "arx/internal/db"
	"arx/internal/dbq"
	"arx/internal/settings"
)

func (h *Handler) logSQL(query string, args ...any) {
	if !h.cfg().DebugMode {
		return
	}
	log.Printf("[SQL] %s | args=%v", strings.Join(strings.Fields(query), " "), redactArgs(args))
}

// redactArgs masks what the debug log must never print: bcrypt hashes (#574), and every other
// argument of a statement that names a secret app_config key (#618).
func redactArgs(args []any) []any {
	isSecretKey := func(a any) bool {
		s, ok := a.(string)
		return ok && strings.HasPrefix(strings.ToLower(s), settings.SecretKeyPrefix)
	}
	hasSecret := slices.ContainsFunc(args, isSecretKey)
	out := make([]any, len(args))
	for i, a := range args {
		s, ok := a.(string)
		if hasSecret && !isSecretKey(a) || ok && (strings.HasPrefix(s, "$2a$") || strings.HasPrefix(s, "$2b$") || strings.HasPrefix(s, "$2y$")) {
			a = "[REDACTED]"
		}
		out[i] = a
	}
	return out
}

const slowQueryThreshold = 100 * time.Millisecond

// sqlStats accumulates per-request SQL stats. count is round trips on the critical path
// (what the user waits for), queries is every query issued, total is cumulative DB time
// across branches (can exceed wall-clock). opens, prepares and pings are connection opens,
// statement preparations and idle pings (#430), summed across branches and not part of
// count. A goroutine owns its sqlStats; parallel gives each branch a child and folds it in
// after Wait, so no lock.
type sqlStats struct {
	count    int
	queries  int
	total    time.Duration
	opens    int
	prepares int
	pings    int
}

// recordHiddenEvent attributes a pool event (connection open, statement prepare, idle ping)
// to the request's sqlStats, if one is in ctx. Registered with arxdb.SetObserver.
func recordHiddenEvent(ctx context.Context, e arxdb.Event) {
	st, ok := ctx.Value(ctxSQLStatsKey).(*sqlStats)
	if !ok {
		return
	}
	switch e {
	case arxdb.EventConnect:
		st.opens++
	case arxdb.EventPrepare:
		st.prepares++
	case arxdb.EventPing:
		st.pings++
	}
}

func init() { arxdb.SetObserver(recordHiddenEvent) }

// hiddenSummary formats the pool events for the [PROFILE] log line.
func (s *sqlStats) hiddenSummary() string {
	return fmt.Sprintf("%d opens, %d prepares, %d pings", s.opens, s.prepares, s.pings)
}

// recordRoundTrip attributes one DB round trip to the request's sqlStats (if the
// profiling middleware seeded one) and flags queries slower than the threshold.
// A no-op when no sqlStats is in ctx (i.e. DebugMode off), which gates all of this.
func recordRoundTrip(ctx context.Context, query string, elapsed time.Duration) {
	st, ok := ctx.Value(ctxSQLStatsKey).(*sqlStats)
	if !ok {
		return
	}
	st.count++
	st.queries++
	st.total += elapsed
	if elapsed >= slowQueryThreshold {
		log.Printf("[SLOW SQL] %s | %s", elapsed.Round(time.Millisecond),
			strings.Join(strings.Fields(query), " "))
	}
}

// timeQuery runs call, timing it into recordRoundTrip. Used for the single-value
// *sql.Row methods, which never return an error to check.
func timeQuery[T any](ctx context.Context, query string, call func() T) T {
	start := time.Now()
	result := call()
	recordRoundTrip(ctx, query, time.Since(start))
	return result
}

// timeQueryErr is timeQuery for the (result, error) DB methods.
func timeQueryErr[T any](ctx context.Context, query string, call func() (T, error)) (T, error) {
	start := time.Now()
	result, err := call()
	recordRoundTrip(ctx, query, time.Since(start))
	return result, err
}

// parallel runs independent read-only branches concurrently and waits for all of them
// (#426). It returns the first error in time; a failure does not cancel siblings. Each
// branch must use the ctx it is given, write only its own variables, and never run inside
// a transaction; assemble results after parallel returns. Nestable.
func parallel(ctx context.Context, branches ...func(context.Context) error) error {
	parent, _ := ctx.Value(ctxSQLStatsKey).(*sqlStats)
	children := make([]*sqlStats, len(branches))
	panics := make([]any, len(branches))
	var g errgroup.Group
	for i, branch := range branches {
		branchCtx := ctx
		if parent != nil {
			children[i] = &sqlStats{}
			branchCtx = context.WithValue(ctx, ctxSQLStatsKey, children[i])
		}
		g.Go(func() error {
			defer func() {
				if p := recover(); p != nil {
					log.Printf("parallel branch panic: %v\n%s", p, debug.Stack())
					panics[i] = p
				}
			}()
			return branch(branchCtx)
		})
	}
	err := g.Wait()
	for _, p := range panics {
		if p != nil {
			panic(p) // back on the handler goroutine, where net/http recovers it
		}
	}
	if parent != nil {
		longest := 0
		for _, c := range children {
			longest = max(longest, c.count)
			parent.queries += c.queries
			parent.total += c.total
			parent.opens += c.opens
			parent.prepares += c.prepares
			parent.pings += c.pings
		}
		parent.count += longest
	}
	return err
}

// pageErr prefixes a branch error with its user-facing message; nil stays nil.
func pageErr(prefix string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", prefix, err)
}

// loggedDB runs statements on a *sql.DB or *sql.Tx with [SQL] logging and round-trip timing;
// handlerDB and txLogger build on it (#581). PrepareContext is promoted, neither logged nor timed.
type loggedDB struct {
	dbq.DBTX
	logFn func(string, ...any)
}

func (d loggedDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	d.logFn(query, args...)
	return timeQueryErr(ctx, query, func() (sql.Result, error) { return d.DBTX.ExecContext(ctx, query, args...) })
}

func (d loggedDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	d.logFn(query, args...)
	return timeQueryErr(ctx, query, func() (*sql.Rows, error) { return d.DBTX.QueryContext(ctx, query, args...) })
}

func (d loggedDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	d.logFn(query, args...)
	return timeQuery(ctx, query, func() *sql.Row { return d.DBTX.QueryRowContext(ctx, query, args...) })
}

// logged wraps the current connection. Call it per statement: a Settings save can swap the connection.
func (h *Handler) logged() loggedDB { return loggedDB{h.st().conn.db, h.logSQL} }

func (h *Handler) queryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return h.logged().QueryContext(ctx, query, args...)
}

func (h *Handler) queryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return h.logged().QueryRowContext(ctx, query, args...)
}

// queryReadOnlyContext is queryContext on the read-only handle (falls back to
// the main one when none is configured). For admin-authored named queries (#290:
// no extra round trip, unlike a ReadOnly transaction).
func (h *Handler) queryReadOnlyContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	c := h.st().conn
	return loggedDB{cmp.Or(c.ro, c.db), h.logSQL}.QueryContext(ctx, query, args...)
}

func (h *Handler) execContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return h.logged().ExecContext(ctx, query, args...)
}

// txLogger is a transaction whose statements, COMMIT and ROLLBACK are logged. tx is a named field
// so that *sql.Tx's own statement methods can't bypass loggedDB.
type txLogger struct {
	loggedDB
	tx   *sql.Tx
	done bool // set by Commit/Rollback; a later Rollback is a silent no-op (no log, nil)
}

func (t *txLogger) Commit() error {
	t.done = true
	t.logFn("COMMIT")
	return t.tx.Commit()
}

func (t *txLogger) Rollback() error {
	if t.done {
		return nil
	}
	t.done = true
	t.logFn("ROLLBACK")
	return t.tx.Rollback()
}

func (h *Handler) beginTx(ctx context.Context) (*txLogger, error) {
	c := h.st().conn
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &txLogger{loggedDB: loggedDB{tx, h.logSQL}, tx: tx}, nil
}

// inTx begins a tx, runs fn, commits on nil and rolls back otherwise. fn builds its services over tx,
// so statement order and locks stay in the handler. fn's error is returned unwrapped. Never call it
// inside parallel().
func (h *Handler) inTx(ctx context.Context, fn func(tx *txLogger) error) error {
	tx, err := h.beginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// errTxAbort is what an inTx closure returns after it stores the response for an early exit in a
// local `abort` func. The caller writes that response once inTx has rolled back.
var errTxAbort = errors.New("transaction aborted")

// handlerDB is the dbq.DBTX the sqlc-generated queries run on outside a
// transaction (#190), routed through the same logging/timing wrappers; inside
// one, pass the *txLogger instead.
type handlerDB struct{ h *Handler }

func (d handlerDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return d.h.logged().ExecContext(ctx, query, args...)
}

func (d handlerDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return d.h.logged().QueryContext(ctx, query, args...)
}

func (d handlerDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return d.h.logged().QueryRowContext(ctx, query, args...)
}

func (d handlerDB) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return d.h.logged().PrepareContext(ctx, query)
}
