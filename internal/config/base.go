// Package config provides configuration types and helpers for Arx.
package config

import (
	"fmt"
	"net/url"
	"os"
)

// SessionCookieName is the single gorilla/sessions cookie name, so the
// single-origin app carries one session + CSRF token.
const SessionCookieName = "arx-session"

// ActiveDBName returns the database the app should connect to: the dev DB in
// test mode, otherwise the prod DB.
func (c *Config) ActiveDBName() string { return Pick(c.TestMode, c.TestDBName, c.DBName) }

// testOverride returns testVal when test mode is active and testVal is
// non-empty, otherwise prodVal. It centralizes the "a non-empty Test* field
// overrides its prod counterpart" rule shared by the active-profile resolvers.
func (c *Config) testOverride(testVal, prodVal string) string {
	if c.TestMode && testVal != "" {
		return testVal
	}
	return prodVal
}

// activeServer, activeUser, and activePassword resolve each connection field
// for the currently-selected profile.
func (c *Config) activeServer() string   { return c.testOverride(c.TestDBServer, c.DBServer) }
func (c *Config) activeUser() string     { return c.testOverride(c.TestDBUser, c.DBUser) }
func (c *Config) activePassword() string { return c.testOverride(c.TestDBPassword, c.DBPassword) }

// ActiveUser returns the DB login for the currently-selected profile.
func (c *Config) ActiveUser() string { return c.activeUser() }

// BuildDSN constructs a postgres:// connection string for the active profile
// from the config fields + a password. sslmode=require forces TLS and refuses a
// plaintext fallback (#757). (require encrypts but does not verify the server
// cert; #666 puts the DB on a separate box, so plaintext must never be silently
// used.)
func (c *Config) BuildDSN(password string) string {
	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(c.activeUser(), password),
		Host:     c.activeServer(),
		Path:     "/" + c.ActiveDBName(),
		RawQuery: url.Values{"sslmode": {"require"}}.Encode(),
	}
	return u.String()
}

// DSN returns a ready-to-use connection string using the active profile's
// stored password. Returns empty string if password or server is not configured.
func (c *Config) DSN() string {
	if c.activePassword() == "" || c.activeServer() == "" {
		return ""
	}
	return c.BuildDSN(c.activePassword())
}

// ConnectionSummary returns a non-sensitive description of the active DB target.
func (c *Config) ConnectionSummary() string {
	if c.activeServer() == "" {
		return "(not configured)"
	}
	name := c.ActiveDBName()
	if c.TestMode {
		name += " (TEST)"
	}
	return fmt.Sprintf("%s / %s", c.activeServer(), name)
}

// Pick returns testVal when test is true, otherwise prodVal.
func Pick(test bool, testVal, prodVal string) string {
	if test {
		return testVal
	}
	return prodVal
}

// GetEnv returns the value of key, or fallback if the variable is unset or empty.
func GetEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
