package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	arxbase "arx/internal/config"
	"arx/internal/parts"
)

// recordingDB is a fake database: every statement succeeds (one row changed, no rows read) and is recorded.
// A count reads as 0 and first runs onCount, if set.
type recordingDB struct {
	mu         sync.Mutex
	statements []string
	onCount    func()
}

func (d *recordingDB) record(s string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.statements = append(d.statements, s)
}

// take returns the statements recorded since the last call.
func (d *recordingDB) take() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.statements
	d.statements = nil
	return s
}

func (d *recordingDB) Connect(context.Context) (driver.Conn, error) { return recordingConn{d}, nil }
func (d *recordingDB) Driver() driver.Driver                        { return nil }

type recordingConn struct{ d *recordingDB }

func (c recordingConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c recordingConn) Close() error                        { return nil }
func (c recordingConn) Begin() (driver.Tx, error)           { c.d.record("BEGIN"); return c, nil }
func (c recordingConn) Commit() error                       { c.d.record("COMMIT"); return nil }
func (c recordingConn) Rollback() error                     { c.d.record("ROLLBACK"); return nil }

func (c recordingConn) ExecContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
	c.d.record(q)
	return driver.RowsAffected(1), nil
}

func (c recordingConn) QueryContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
	c.d.record(q)
	if !strings.Contains(strings.ToUpper(q), "COUNT(*)") {
		return &zeroRows{}, nil
	}
	if c.d.onCount != nil {
		c.d.onCount()
	}
	return &zeroRows{zeros: 1}, nil
}

// zeroRows is a one-column result of zeros rows holding 0.
type zeroRows struct{ zeros int }

func (r *zeroRows) Columns() []string { return []string{"c"} }
func (r *zeroRows) Close() error      { return nil }
func (r *zeroRows) Next(dest []driver.Value) error {
	if r.zeros == 0 {
		return io.EOF
	}
	r.zeros--
	dest[0] = int64(0)
	return nil
}

// saveDuringSwitch runs save as a signed-in admin's request, and has another admin save Settings with
// database newName after the request is signed in but before save starts. It returns save's response
// and the statements that reached the new connection from save.
func saveDuringSwitch(t *testing.T, newName string, save func(h *Handler, w http.ResponseWriter, r *http.Request)) (*httptest.ResponseRecorder, []string) {
	t.Helper()
	h := isolatedSettingsHandler(t, &arxbase.Config{DBServer: "db.example:5432", DBName: "ArxDev", DBUser: "arx", DBPassword: "pw"})
	captureLog(t)
	oldDB, newDB := &recordingDB{}, &recordingDB{}
	h.update(func(s *runtimeState) {
		s.conn = newDBConn(sql.OpenDB(oldDB), "postgres://arx:pw@db.example:5432/ArxDev?sslmode=require")
	})
	h.connectDB = func(string) (*sql.DB, error) { return sql.OpenDB(newDB), nil }
	t.Cleanup(h.CloseDB)

	admin := &User{ID: 1, Username: "alice", IsAdmin: true}
	h.userCache[1] = &userCacheEntry{user: admin, expires: time.Now().Add(time.Minute)}
	login := httptest.NewRecorder()
	h.saveSessionUser(login, httptest.NewRequest(http.MethodPost, "/login", nil), admin, h.dbTarget())
	signedIn := func(r *http.Request) *http.Request {
		for _, ck := range login.Result().Cookies() {
			r.AddCookie(ck)
		}
		return r
	}

	rec, reached := httptest.NewRecorder(), false
	h.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		h.RequireConnectionEditor(http.HandlerFunc(h.SettingsSave)).ServeHTTP(httptest.NewRecorder(),
			signedIn(postSettings(url.Values{"db_server": {"db.example:5432"}, "db_name": {newName}, "db_user": {"arx"}})))
		// What the app caches from the database must come from the new one.
		if len(newDB.take()) == 0 || len(oldDB.take()) != 0 {
			t.Error("the switch did not reload its cached values from the new database")
		}
		save(h, w, r)
	})).ServeHTTP(rec, signedIn(httptest.NewRequest(http.MethodPost, "/", nil)))
	if !reached {
		t.Fatalf("the save was refused at sign-in: %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	return rec, newDB.take()
}

var savesDuringSwitch = map[string]func(h *Handler, w http.ResponseWriter, r *http.Request){
	"transaction": func(h *Handler, w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("id", "5")
		h.LockForm(w, r)
	},
	"single statement": func(h *Handler, w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("userID", "7")
		h.SettingsUsersToggleAdmin(w, r)
	},
}

// A save in progress when Settings switches to another database must fail, not land in the new
// database under whoever has the same user id there (#640).
func TestSaveDuringDatabaseSwitch_Fails(t *testing.T) {
	for name, save := range savesDuringSwitch {
		t.Run(name, func(t *testing.T) {
			rec, statements := saveDuringSwitch(t, "ArxDev2", save)
			if len(statements) != 0 {
				t.Errorf("the save reached the new database: %q", statements)
			}
			if rec.Code != http.StatusInternalServerError && !strings.Contains(rec.Header().Get("Location"), "error=") {
				t.Errorf("response = %d, Location %q, want an error", rec.Code, rec.Header().Get("Location"))
			}
		})
	}
}

// Saving Settings without changing the database also replaces the connection. A save in progress then
// carries on over the new one.
func TestSaveDuringReconnect_Succeeds(t *testing.T) {
	for name, save := range savesDuringSwitch {
		t.Run(name, func(t *testing.T) {
			rec, statements := saveDuringSwitch(t, "ArxDev", save)
			if len(statements) == 0 {
				t.Error("the save did not reach the database")
			}
			if rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "error=") {
				t.Errorf("response = %d, Location %q, want a redirect without an error", rec.Code, rec.Header().Get("Location"))
			}
		})
	}
}

// A request from before the switch must not put the old database's values in what Arx caches from the
// new one (#640).
func TestSaveDuringDatabaseSwitch_KeepsCachedValues(t *testing.T) {
	saveDuringSwitch(t, "ArxDev2", func(h *Handler, w http.ResponseWriter, r *http.Request) {
		h.update(func(s *runtimeState) {
			s.companyLogo, s.cfg.DigiKeyClientID, s.partCategories = "new logo", "new id", []parts.Category{{Code: "NEW"}}
			s.dbConnError = ""
		})
		h.SettingsCompanyLogoRemove(w, r)
		h.reloadDBState(r.Context())
		if s := h.st(); s.companyLogo != "new logo" || s.cfg.DigiKeyClientID != "new id" || len(s.partCategories) != 1 || s.dbConnError != "" {
			t.Errorf("logo %q, DigiKey id %q, categories %v, connection error %q: want the new database's values",
				s.companyLogo, s.cfg.DigiKeyClientID, s.partCategories, s.dbConnError)
		}
	})
}

// The first login on an empty database creates an admin. If Settings switches database after the
// check that it is empty, that admin must not be created in the new one (#640).
func TestLoginPost_FirstAdminDuringDatabaseSwitch(t *testing.T) {
	h := isolatedSettingsHandler(t, &arxbase.Config{})
	captureLog(t)
	oldDB, newDB := &recordingDB{}, &recordingDB{}
	old := &dbConn{db: sql.OpenDB(oldDB), target: "old"}
	h.update(func(s *runtimeState) { s.conn = old })
	oldDB.onCount = func() {
		h.swapDatabase(func(s *runtimeState) { s.conn = &dbConn{db: sql.OpenDB(newDB), target: "new"} })
	}
	t.Cleanup(func() { old.close(); h.CloseDB() })

	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("username=eve&password=pw&display_name=Eve"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.LoginPost(httptest.NewRecorder(), req)
	if h.dbTarget() != "new" {
		t.Fatal("the database was not switched during the login")
	}
	if statements := newDB.take(); len(statements) != 0 {
		t.Errorf("the login reached the new database: %q", statements)
	}
}
