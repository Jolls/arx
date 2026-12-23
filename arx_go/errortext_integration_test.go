//go:build integration

package main

import (
	"context"
	"database/sql"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// The database's own refusals reach the user as plain sentences (#626).

func TestIntegration_DuplicatePartNumberMessage(t *testing.T) {
	h := liveHandler(t)
	logs := captureLog(t)
	rec := wPost(h.PartsCreate, "/parts", url.Values{"part_number": {"ASM-1001"}, "category": {"BUY"}})
	assertStatus(t, "duplicate part number", rec, http.StatusOK)
	body := html.UnescapeString(rec.Body.String())
	wantBody(t, "duplicate part number", body, "Error creating part: that part number is already in use", `value="ASM-1001"`)
	if strings.Contains(body, "duplicate key") || strings.Contains(body, "uq_part_number") {
		t.Error("the page shows the database error")
	}
	if !strings.Contains(logs.String(), "uq_part_number_part_number") {
		t.Errorf("log misses the constraint name: %s", logs)
	}
}

func TestIntegration_DeletePriceInUseMessage(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	partID, del := seedPart(t, h, ctx, "BUY")
	defer del()
	var priceID int
	if err := h.queryRowContext(ctx, `INSERT INTO price (part_id, supplier_id, pack_size, is_active)
		SELECT $1, id, 1, false FROM company ORDER BY id LIMIT 1 RETURNING id`, partID).Scan(&priceID); err != nil {
		t.Fatal(err)
	}
	smokeExec(ctx, h, `UPDATE part SET price_id=$1 WHERE id=$2`, priceID, partID)
	defer func() {
		smokeExec(ctx, h, `UPDATE part SET price_id=NULL WHERE id=$1`, partID)
		smokeExec(ctx, h, `DELETE FROM price WHERE id=$1`, priceID)
	}()

	req := adminCtx(withPath(postForm("/", nil), "id", strconv.Itoa(partID), "priceID", strconv.Itoa(priceID)))
	rec := httptest.NewRecorder()
	h.PriceDelete(rec, req)
	assertStatus(t, "delete price in use", rec, http.StatusOK)
	body := html.UnescapeString(rec.Body.String())
	wantBody(t, "delete price in use", body, "Error deleting price: it is still in use elsewhere")
	if strings.Contains(body, "foreign key") {
		t.Error("the page shows the database error")
	}
}

// The reasons rely on Postgres's codes and message starts, so check them against the real server.
func TestIntegration_PlainReasonFromPostgres(t *testing.T) {
	h := liveHandler(t)
	ctx := context.Background()
	for _, c := range []struct{ query, want string }{
		{`INSERT INTO bom (parent_part_id, component_part_id, line_number) VALUES (999999999, 999999999, '1')`, "it refers to something that no longer exists"},
		{`INSERT INTO part (part_number) VALUES (NULL)`, "a required value is missing"},
		{`INSERT INTO part (part_number, release_status) VALUES ('x626', 'Z')`, "a value is outside the allowed range or choices"},
		{`INSERT INTO part (part_number) VALUES (repeat('x', 300))`, "some text is too long; shorten it and try again"},
		{`SELECT 'abc'::int`, reasonNumber},
		{`SELECT '2026-02-31'::date`, reasonNumber},
		{`SELECT '99999999999'::int`, "a number is too large"},
		{`SELECT no_such_column`, reasonUnknown},
		{`SELECT pg_terminate_backend(pg_backend_pid())`, reasonDBDown},
	} {
		if _, err := h.execContext(ctx, c.query); err == nil {
			t.Errorf("%s: no error", c.query)
		} else if got := plainReason(err); got != c.want {
			t.Errorf("%s: %q, want %q (from %v)", c.query, got, c.want, err)
		}
	}

	down, err := sql.Open("pgx", "postgres://someone:hunter2@127.0.0.1:1/x?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer down.Close()
	logs := captureLog(t)
	if got := h.userErr("Error saving", down.PingContext(ctx)); got != "Error saving: "+reasonDBDown {
		t.Errorf("unreachable server: %q", got)
	}
	if !strings.Contains(logs.String(), "127.0.0.1") || strings.Contains(logs.String(), "hunter2") {
		t.Errorf("log should name the server and not the password: %s", logs)
	}
}
