// Package db provides a Postgres connection helper for Arx.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
)

// ReadOnlyStatementTimeoutMS bounds any statement run on a ReadOnly handle.
const ReadOnlyStatementTimeoutMS = 30000

// ReadOnlyDSN returns dsn with the runtime parameters that make every session
// default to read-only transactions and bound statement time. It overrides any
// value already present for those keys.
func ReadOnlyDSN(dsn string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		// url.Error embeds the full URL (password included); keep only the cause.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return "", fmt.Errorf("parse dsn: %w", err)
	}
	q := u.Query()
	q.Set("default_transaction_read_only", "on")
	q.Set("statement_timeout", strconv.Itoa(ReadOnlyStatementTimeoutMS))
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// OpenReadOnly returns a lazily-connecting handle for dsn whose sessions
// default to read-only transactions with a statement timeout, so the database
// itself refuses writes (including from functions called in a SELECT). No
// connection is made until first use. Used for admin-authored named queries.
func OpenReadOnly(dsn string) (*sql.DB, error) {
	roDSN, err := ReadOnlyDSN(dsn)
	if err != nil {
		return nil, err
	}
	cfg, err := connConfig(roDSN)
	if err != nil {
		return nil, err
	}
	database := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(sendTimesWithOffset))
	database.SetMaxOpenConns(2)
	return database, nil
}

// connConfig is dsn's connection config for both pools. QueryExecModeExec sends each query in one round
// trip; pgx's default first prepares it, once per connection (#645).
func connConfig(dsn string) (*pgx.ConnConfig, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	cfg.Tracer = eventTracer{}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	return cfg, nil
}

// sendTimesWithOffset makes conn send a time.Time as its own clock and offset. In QueryExecModeExec pgx
// doesn't know the parameter's type and converts to UTC, so 17:00 in Los Angeles would be stored in a DATE
// as the next day. Postgres reads the text sent here correctly as each type: DATE and TIMESTAMP ignore the
// offset, TIMESTAMPTZ applies it.
func sendTimesWithOffset(_ context.Context, conn *pgx.Conn) error {
	m := conn.TypeMap()
	m.RegisterType(&pgtype.Type{Name: "timestamptz", OID: pgtype.TimestamptzOID, Codec: offsetTimeCodec{&pgtype.TimestamptzCodec{}}})
	m.RegisterDefaultPgType(time.Time{}, "timestamptz")
	return nil
}

type offsetTimeCodec struct{ *pgtype.TimestamptzCodec }

func (c offsetTimeCodec) PlanEncode(m *pgtype.Map, oid uint32, format int16, value any) pgtype.EncodePlan {
	if _, ok := value.(time.Time); ok && format == pgtype.TextFormatCode {
		return offsetTimePlan{}
	}
	return c.TimestamptzCodec.PlanEncode(m, oid, format, value)
}

type offsetTimePlan struct{}

func (offsetTimePlan) Encode(value any, buf []byte) ([]byte, error) {
	return value.(time.Time).AppendFormat(buf, "2006-01-02 15:04:05.999999Z07:00:00"), nil
}

const (
	maxPoolConns      = 12 // covers the widest page fan-out (#426)
	connMaxIdleTime   = 15 * time.Minute
	pingIdleThreshold = 30 * time.Second
)

// Event is a database round trip that is not a query: invisible to the per-query count
// but paid by the user (#430).
type Event int

const (
	EventConnect Event = iota + 1 // new connection opened
	EventPing                     // idle liveness ping before reusing a connection
)

// SetObserver registers fn to be told, with the originating request's ctx, of each Event on
// pools built by Connect or OpenReadOnly. nil clears it. Safe for concurrent use.
func SetObserver(fn func(context.Context, Event)) {
	if fn == nil {
		observer.Store(nil)
		return
	}
	observer.Store(&fn)
}

var observer atomic.Pointer[func(context.Context, Event)]

func notify(ctx context.Context, e Event) {
	if fn := observer.Load(); fn != nil {
		(*fn)(ctx, e)
	}
}

// QueryObserver is called with the caller's ctx as a statement is sent (begin, commit and rollback
// included). The func it returns, if any, runs when the statement's result has been read.
type QueryObserver func(ctx context.Context, query string, args []any) (end func())

// SetQueryObserver registers fn for every statement on pools built by Connect or OpenReadOnly.
// Safe for concurrent use.
func SetQueryObserver(fn QueryObserver) { queryObserver.Store(&fn) }

var queryObserver atomic.Pointer[QueryObserver]

type queryEndKey struct{}

// eventTracer reports statements and connection opens; pings come from shouldPing.
type eventTracer struct{}

func (eventTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	fn := queryObserver.Load()
	if fn == nil {
		return ctx
	}
	args := d.Args
	if len(args) > 0 {
		if _, ok := args[0].(pgx.QueryResultFormatsByOID); ok { // option pgx's stdlib puts before a query's arguments
			args = args[1:]
		}
	}
	if end := (*fn)(ctx, d.SQL, args); end != nil {
		return context.WithValue(ctx, queryEndKey{}, end)
	}
	return ctx
}
func (eventTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if end, ok := ctx.Value(queryEndKey{}).(func()); ok {
		end()
	}
}
func (eventTracer) TraceConnectStart(ctx context.Context, _ pgx.TraceConnectStartData) context.Context {
	notify(ctx, EventConnect)
	return ctx
}
func (eventTracer) TraceConnectEnd(context.Context, pgx.TraceConnectEndData) {}

// shouldPing replaces pgx's default of pinging any connection idle over 1 s, which
// costs a round trip on nearly every page (#426). A connection that dies inside the
// threshold is noticed on its first query instead.
func shouldPing(ctx context.Context, p stdlib.ShouldPingParams) bool {
	if p.IdleDuration <= pingIdleThreshold {
		return false
	}
	notify(ctx, EventPing)
	return true
}

// openPool builds the main pool for dsn without connecting.
func openPool(dsn string) (*sql.DB, error) {
	cfg, err := connConfig(dsn)
	if err != nil {
		return nil, err
	}
	database := stdlib.OpenDB(*cfg, stdlib.OptionShouldPing(shouldPing), stdlib.OptionAfterConnect(sendTimesWithOffset))
	database.SetMaxOpenConns(maxPoolConns)
	database.SetMaxIdleConns(maxPoolConns)
	database.SetConnMaxIdleTime(connMaxIdleTime)
	return database, nil
}

// Connect opens and verifies a Postgres connection for dsn.
func Connect(dsn string) (*sql.DB, error) {
	database, err := openPool(dsn)
	if err != nil {
		return nil, err
	}
	if err := database.Ping(); err != nil {
		database.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	return database, nil
}
