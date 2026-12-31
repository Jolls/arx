//go:build integration

package main

import (
	"net"
	"net/url"
	"os"
	"testing"

	arxdb "arx/internal/db"
)

// verify-full refuses the local container's self-signed certificate, with the message that
// says so, while the require DSN the suite runs on connects (#683).
func TestIntegration_VerifyFullRefusesSelfSigned(t *testing.T) {
	liveHandler(t) // vets ARX_TEST_DSN (ArxDev only, sentinel row)
	u, err := url.Parse(os.Getenv("ARX_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
		t.Skip("needs the local container's self-signed certificate")
	}
	q := u.Query()
	q.Set("sslmode", "verify-full")
	u.RawQuery = q.Encode()

	db, err := arxdb.Connect(u.String())
	if err == nil {
		db.Close()
		t.Fatal("connected with verify-full to a self-signed certificate")
	}
	if got := arxdb.ClassifyConnectError(err, "u"); got.Code != "db_tls_failed" || got.Message != arxdb.CertificateNotVerified {
		t.Errorf("classified as %s %q (%s), want db_tls_failed with the certificate message", got.Code, got.Message, got.Details)
	}
}
