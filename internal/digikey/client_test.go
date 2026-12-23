package digikey

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

// fakeDigiKey serves the token and product endpoints. expiresIn is the token
// lifetime it hands out; productStatus/retryAfter shape the product response
// (200 serves the fixture).
type fakeDigiKey struct {
	t             *testing.T
	tokenStatus   int
	expiresIn     int
	productStatus int
	retryAfter    string
	tokenCalls    int
}

func (f *fakeDigiKey) client(t *testing.T) *Client {
	fixture, err := os.ReadFile("testdata/digikey_productdetails.json")
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		f.tokenCalls++
		if r.FormValue("grant_type") != "client_credentials" || r.FormValue("client_id") != "id" || r.FormValue("client_secret") != "secret" {
			t.Errorf("token form = %v", r.Form)
		}
		if f.tokenStatus != 0 {
			w.WriteHeader(f.tokenStatus)
			return
		}
		fmt.Fprintf(w, `{"access_token":"tok-%d","expires_in":%d}`, f.tokenCalls, f.expiresIn)
	})
	mux.HandleFunc("GET /products/v4/search/{pn}/productdetails", func(w http.ResponseWriter, r *http.Request) {
		if want := fmt.Sprintf("Bearer tok-%d", f.tokenCalls); r.Header.Get("Authorization") != want {
			t.Errorf("Authorization = %q, want %q", r.Header.Get("Authorization"), want)
		}
		if r.Header.Get("X-DIGIKEY-Client-Id") != "id" {
			t.Errorf("X-DIGIKEY-Client-Id = %q", r.Header.Get("X-DIGIKEY-Client-Id"))
		}
		if f.retryAfter != "" {
			w.Header().Set("Retry-After", f.retryAfter)
		}
		if f.productStatus != http.StatusOK {
			w.WriteHeader(f.productStatus)
			return
		}
		w.Write(fixture)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Client{HTTP: &http.Client{Transport: toServer{srv}}}
}

// toServer sends each request to srv, keeping its path, so the client's fixed
// DigiKey URLs reach the fake.
type toServer struct{ srv *httptest.Server }

func (s toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	u, err := url.Parse(s.srv.URL)
	if err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = u.Scheme, u.Host
	return s.srv.Client().Transport.RoundTrip(r)
}

func TestProductCachesToken(t *testing.T) {
	f := &fakeDigiKey{t: t, expiresIn: 600, productStatus: http.StatusOK}
	c := f.client(t)
	for range 2 {
		got, err := c.Product(context.Background(), "id", "secret", "TEST-1096-1-ND")
		if err != nil {
			t.Fatalf("Product: %v", err)
		}
		if got.SupplierDesc != "CAP CER 0.1UF 50V X7R 0603" {
			t.Errorf("SupplierDesc = %q", got.SupplierDesc)
		}
	}
	if f.tokenCalls != 1 {
		t.Errorf("token requests = %d, want 1 (cached)", f.tokenCalls)
	}
}

// A token is refreshed 30 s before it expires, so one that lives 30 s or less is
// never reused.
func TestProductRefreshesExpiringToken(t *testing.T) {
	f := &fakeDigiKey{t: t, expiresIn: 30, productStatus: http.StatusOK}
	c := f.client(t)
	for range 2 {
		if _, err := c.Product(context.Background(), "id", "secret", "TEST-1096-1-ND"); err != nil {
			t.Fatalf("Product: %v", err)
		}
	}
	if f.tokenCalls != 2 {
		t.Errorf("token requests = %d, want 2", f.tokenCalls)
	}
}

func TestProductErrors(t *testing.T) {
	cases := []struct {
		name string
		fake fakeDigiKey
		want string
	}{
		{"auth rejected", fakeDigiKey{tokenStatus: http.StatusUnauthorized}, "DigiKey authentication failed (HTTP 401)"},
		{"not found", fakeDigiKey{productStatus: http.StatusNotFound}, `no DigiKey product found for "NOPE"`},
		{"rate limited with Retry-After", fakeDigiKey{productStatus: http.StatusTooManyRequests, retryAfter: "30"}, "retry after 30 seconds"},
		{"rate limited", fakeDigiKey{productStatus: http.StatusTooManyRequests}, "try again shortly"},
		{"server error", fakeDigiKey{productStatus: http.StatusInternalServerError}, "DigiKey lookup failed (HTTP 500)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := c.fake
			f.t, f.expiresIn = t, 600
			_, err := f.client(t).Product(context.Background(), "id", "secret", "NOPE")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// clientServing returns a client whose token and product calls run the given handlers.
func clientServing(t *testing.T, token, product http.HandlerFunc) *Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/oauth2/token", token)
	mux.HandleFunc("GET /products/v4/search/{pn}/productdetails", product)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Client{HTTP: &http.Client{Transport: toServer{srv}}}
}

func serveBody(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}
}

const goodToken = `{"access_token":"tok","expires_in":600}`

func TestProductErrorText(t *testing.T) {
	const (
		tokenParse   = "DigiKey authentication response could not be parsed: "
		productParse = "DigiKey response could not be parsed: "
	)
	ok := serveBody(200, goodToken)
	for _, c := range []struct {
		name           string
		token, product http.HandlerFunc
		want           string
	}{
		{"token not JSON", serveBody(200, "<html>"), nil, tokenParse + "invalid character '<'"},
		{"token trailing data", serveBody(200, goodToken+"x"), nil, tokenParse + "invalid character 'x'"},
		{"token empty body", serveBody(200, ""), nil, tokenParse + "unexpected end of JSON input"},
		{"token missing", serveBody(200, "{}"), nil, "DigiKey authentication response had no access token"},
		{"token 401 with HTML", serveBody(401, "<html>"), nil, "DigiKey authentication failed (HTTP 401)"},
		{"product not JSON", ok, serveBody(200, "<html>"), productParse + "invalid character '<'"},
		{"product trailing data", ok, serveBody(200, "{}x"), productParse + "invalid character 'x'"},
		{"product 500 with HTML", ok, serveBody(500, "<html>"), "DigiKey lookup failed (HTTP 500)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			product := c.product
			if product == nil {
				product = func(http.ResponseWriter, *http.Request) { t.Error("product called without a token") }
			}
			_, err := clientServing(t, c.token, product).Product(context.Background(), "id", "secret", "PN")
			if err == nil || !strings.HasPrefix(err.Error(), c.want) {
				t.Errorf("err = %v, want prefix %q", err, c.want)
			}
		})
	}
}

func TestProductRequestFailure(t *testing.T) {
	boom := errors.New("no network")
	for _, c := range []struct{ name, failPath, want string }{
		{"token", "/v1/oauth2/token", "DigiKey authentication request failed; check the network connection and try again: "},
		{"product", "/products/", "DigiKey lookup failed; check the network connection and try again: "},
	} {
		t.Run(c.name, func(t *testing.T) {
			client := clientServing(t, serveBody(200, goodToken), serveBody(200, "{}"))
			next := client.HTTP.Transport
			client.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Path, c.failPath) {
					return nil, boom
				}
				return next.RoundTrip(r)
			})
			_, err := client.Product(context.Background(), "id", "secret", "PN")
			if !errors.Is(err, boom) || !strings.HasPrefix(err.Error(), c.want) {
				t.Errorf("err = %v, want prefix %q wrapping the transport error", err, c.want)
			}
		})
	}
}

// A response cut off mid-body reports the read error, not a JSON syntax error (#581).
func TestProductTruncatedBody(t *testing.T) {
	cutOff := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		fmt.Fprint(w, `{"access_token":`)
	}
	for _, c := range []struct {
		name           string
		token, product http.HandlerFunc
		want           string
	}{
		{"token", cutOff, serveBody(200, "{}"), "DigiKey authentication response could not be parsed: "},
		{"product", serveBody(200, goodToken), cutOff, "DigiKey response could not be parsed: "},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := clientServing(t, c.token, c.product).Product(context.Background(), "id", "secret", "PN")
			if !errors.Is(err, io.ErrUnexpectedEOF) || !strings.HasPrefix(err.Error(), c.want) {
				t.Errorf("err = %v, want prefix %q wrapping io.ErrUnexpectedEOF", err, c.want)
			}
		})
	}
}
