// Package config provides configuration types and helpers for Arx.
package config

import (
	"net/url"
)

// SessionCookieName is the single gorilla/sessions cookie name, so the
// single-origin app carries one session.
const SessionCookieName = "arx-session"

// The TLS modes the app connects with (#683). Both encrypt; only verify-full also checks
// the server's certificate and host name.
const (
	SSLModeRequire    = "require"
	SSLModeVerifyFull = "verify-full"
)

// NormalizeSSLMode returns the mode a configured value means. Blank is require, what every
// install used before the setting existed. Anything unrecognized verifies, so a typo or
// "disable" can't weaken the connection.
func NormalizeSSLMode(mode string) string {
	if mode == "" || mode == SSLModeRequire {
		return SSLModeRequire
	}
	return SSLModeVerifyFull
}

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

// ActiveSSLMode returns the TLS mode for the currently-selected profile.
func (c *Config) ActiveSSLMode() string {
	return NormalizeSSLMode(c.testOverride(c.TestDBSSLMode, c.DBSSLMode))
}

// ActiveUser returns the DB login for the currently-selected profile.
func (c *Config) ActiveUser() string { return c.activeUser() }

// BuildDSN constructs a postgres:// connection string for the active profile
// from the config fields + a password. Both SSL modes force TLS and refuse a
// plaintext fallback (#757); verify-full also checks the server's certificate and
// host name (#683).
func (c *Config) BuildDSN(password string) string {
	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(c.activeUser(), password),
		Host:     c.activeServer(),
		Path:     "/" + c.ActiveDBName(),
		RawQuery: url.Values{"sslmode": {c.ActiveSSLMode()}}.Encode(),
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

// Pick returns testVal when test is true, otherwise prodVal.
func Pick(test bool, testVal, prodVal string) string {
	if test {
		return testVal
	}
	return prodVal
}
