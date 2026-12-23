package main

import (
	"context"
	"database/sql"
	"fmt"
)

// Statement helpers for tests. Production code goes through the domain services, or handlerDB.

func (h *Handler) queryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return h.logged().QueryContext(ctx, query, args...)
}

func (h *Handler) queryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return h.logged().QueryRowContext(ctx, query, args...)
}

func (h *Handler) execContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return h.logged().ExecContext(ctx, query, args...)
}

// hiddenSummary formats the pool events for the [PROFILE] log line.
func (s *sqlStats) hiddenSummary() string {
	return fmt.Sprintf("%d opens, %d prepares, %d pings", s.opens, s.prepares, s.pings)
}
