package main

import (
	"cmp"
	"context"
	"database/sql"
	"log"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	arxdb "arx/internal/db"
	"arx/internal/settings"
)

// observeSQL is called by pgx's tracer for every statement on the app's pools (#629): it logs the
// statement in debug mode and returns the func that records its round trip once its rows are read.
// begin/commit/rollback are logged, not counted: database/sql can roll back on a goroutine of its
// own after a cancelled request, and sqlStats has no lock.
func (h *Handler) observeSQL(ctx context.Context, query string, args []any) (end func()) {
	if h.cfg().DebugMode {
		log.Printf("[SQL] %s | args=%v", strings.Join(strings.Fields(query), " "), redactArgs(args))
	}
	if ctx.Value(ctxSQLStatsKey) == nil || query == "begin" || query == "commit" || query == "rollback" {
		return nil
	}
	start := time.Now()
	return func() { recordRoundTrip(ctx, query, time.Since(start)) }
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

// pageErr is serverErr for a branch error, prefix being its user-facing message; nil stays nil.
func pageErr(prefix string, err error) error {
	if err == nil {
		return nil
	}
	return serverErr(prefix, err)
}

// queryReadOnlyContext runs a query on the read-only handle (falls back to
// the main one when none is configured). For admin-authored named queries (#290:
// no extra round trip, unlike a ReadOnly transaction).
func (h *Handler) queryReadOnlyContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	c := h.connFor(ctx)
	return cmp.Or(c.ro, c.db).QueryContext(ctx, query, args...)
}

// withConn ties the statements run with the returned context to c's database. See connFor.
func withConn(ctx context.Context, c *dbConn) context.Context {
	return context.WithValue(ctx, ctxConnKey, c)
}

// connFor returns the connection for ctx's statements. That is the live one, unless Settings has switched
// to another database since withConn: then it is the old one, which connectAndSwap closes, so a save in
// progress fails instead of landing in the new database under another user (#640).
func (h *Handler) connFor(ctx context.Context) *dbConn {
	live := h.st().conn
	if c, ok := ctx.Value(ctxConnKey).(*dbConn); ok && !c.sameDatabase(live) {
		return c
	}
	return live
}

// databaseFor is database for ctx's statements.
func (h *Handler) databaseFor(ctx context.Context) *sql.DB {
	if c := h.connFor(ctx); c != nil {
		return c.db
	}
	return nil
}

// updateFromDB is update for state cached from ctx's database: it does nothing once Settings has
// switched to another one.
func (h *Handler) updateFromDB(ctx context.Context, fn func(s *runtimeState)) {
	h.update(func(s *runtimeState) {
		if h.connFor(ctx) == s.conn {
			fn(s)
		}
	})
}

// txLogger is the transaction inTx hands its closure. The tracer logs its statements, so it adds
// nothing to *sql.Tx.
type txLogger struct{ *sql.Tx }

func (h *Handler) beginTx(ctx context.Context) (*txLogger, error) {
	tx, err := h.databaseFor(ctx).BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &txLogger{tx}, nil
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

// handlerDB is the dbq.DBTX the sqlc-generated queries run on outside a
// transaction (#190); inside one, pass the *txLogger instead. It looks the connection up per
// statement, because a Settings save can swap it.
type handlerDB struct{ h *Handler }

func (d handlerDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return d.h.databaseFor(ctx).ExecContext(ctx, query, args...)
}

func (d handlerDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return d.h.databaseFor(ctx).QueryContext(ctx, query, args...)
}

func (d handlerDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return d.h.databaseFor(ctx).QueryRowContext(ctx, query, args...)
}

func (d handlerDB) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return d.h.databaseFor(ctx).PrepareContext(ctx, query)
}
