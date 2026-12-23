package migrate

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// checkScratchServer refuses, before connecting, any dsn that can't be the SQL/compose.yml container:
// the integration tests create and drop databases. "db" is the container's name in the dev container.
// The error never includes dsn, since it carries the password.
func checkScratchServer(dsn string) error {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return errors.New("test DSN is not a valid connection string")
	}
	if !strings.EqualFold(cfg.Database, "ArxDev") {
		return fmt.Errorf("migration tests only run against ArxDev, not %q", cfg.Database)
	}
	hosts := []string{cfg.Host}
	for _, f := range cfg.Fallbacks {
		hosts = append(hosts, f.Host)
	}
	for _, host := range hosts {
		switch host {
		case "127.0.0.1", "::1", "localhost", "db":
		default:
			return fmt.Errorf("migration tests only run against a local or CI container, not %q", host)
		}
	}
	return nil
}

func TestCheckScratchServer(t *testing.T) {
	for _, c := range []struct {
		dsn string
		ok  bool
	}{
		{"postgres://u:s3cret@127.0.0.1:55432/ArxDev?sslmode=require", true},
		{"postgres://u:s3cret@localhost/arxdev", true},
		{"postgres://u:s3cret@[::1]:5432/ArxDev", true},
		{"postgres://u:s3cret@db:5432/ArxDev?sslmode=require", true},
		{"postgres://u:s3cret@arx.postgres.database.azure.com/ArxDev?sslmode=require", false},
		{"postgres://u:s3cret@127.0.0.1,remote.example/ArxDev?sslmode=require", false},
		{"postgres://u:s3cret@127.0.0.1/ArxDev?host=remote.example", false},
		{"postgres://u:s3cret@127.0.0.1/ArxProd", false},
		{"postgres://u:s3cret@127.0.0.1:notaport/ArxDev", false},
	} {
		err := checkScratchServer(c.dsn)
		if (err == nil) != c.ok {
			t.Errorf("checkScratchServer(%q) = %v, want ok = %v", c.dsn, err, c.ok)
		}
		if err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("checkScratchServer(%q) error leaks the password: %v", c.dsn, err)
		}
	}
}
