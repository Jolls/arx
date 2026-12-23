package main

import (
	"context"
	"database/sql"
	"fmt"
)

// Statement helpers for tests. Production code goes through the domain services, or handlerDB.

func (h *Handler) queryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return handlerDB{h}.QueryContext(ctx, query, args...)
}

func (h *Handler) queryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return handlerDB{h}.QueryRowContext(ctx, query, args...)
}

func (h *Handler) execContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return handlerDB{h}.ExecContext(ctx, query, args...)
}

// hiddenSummary formats the pool events for the [PROFILE] log line.
func (s *sqlStats) hiddenSummary() string {
	return fmt.Sprintf("%d opens, %d prepares, %d pings", s.opens, s.prepares, s.pings)
}

// withStats puts a fresh sqlStats on ctx, as profileRequest does in debug mode.
func withStats(ctx context.Context) (context.Context, *sqlStats) {
	st := &sqlStats{}
	return context.WithValue(ctx, ctxSQLStatsKey, st), st
}
