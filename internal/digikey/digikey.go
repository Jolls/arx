// Package digikey is the DigiKey Product Information API v4 client (#27, moved out of
// arx_go in #523): the OAuth2 token cache, the product lookup, and the public-only
// datasheet/photo download.
package digikey

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"arx/internal/usererr"
)

// Client-credentials
// OAuth2 against a shop-level app registration (developer.digikey.com); the
// client ID/secret are shop-wide, so they live in app_config (set once via
// Settings, shared by every user, #60) rather than .env, config/local.json,
// or the per-user secrets store.
//
// This is the app's first outbound HTTP call to a third party. It must fail
// soft: an offline shop, an expired token, or a 429 surfaces as an inline
// error on the Sourcing tab and never blocks the page or the Save button.

const (
	// Fixed, not configurable, so a request can only ever go to DigiKey (CodeQL
	// go/request-forgery); tests reach their fake server through the HTTP client.
	tokenURL   = "https://api.digikey.com/v1/oauth2/token"
	productURL = "https://api.digikey.com/products/v4/search/%s/productdetails"
	apiTimeout = 10 * time.Second

	// fileTimeout budgets a datasheet/photo download (#62) — longer than
	// apiTimeout since these are file downloads, not a JSON API round trip.
	fileTimeout  = 20 * time.Second
	FileMaxBytes = 25 << 20 // 25MB
)

// Client is the DigiKey API client. Its zero value is ready to use against DigiKey's
// production endpoints; tests point the HTTP clients at an httptest server.
// It holds the short-lived OAuth2 access token so a burst of lookups (e.g. several
// parts edited in a row) doesn't re-authenticate every time; the cache is guarded
// by its own mutex since it's shared across requests.
type Client struct {
	HTTP     *http.Client // API calls; nil means a client with apiTimeout
	FileHTTP *http.Client // FetchFile downloads; nil means the public-only client

	mu      sync.Mutex
	token   string
	expires time.Time
}

var defaultAPIHTTP = &http.Client{Timeout: apiTimeout}

// defaultFileHTTP fetches a datasheet/photo URL taken from the posted
// form, so it refuses non-public destinations (checked per dialed connection,
// covering redirects and DNS that resolves to an internal address) — the
// server would otherwise fetch internal-network URLs on a user's behalf and
// save the response as a downloadable attachment.
var defaultFileHTTP = &http.Client{Timeout: fileTimeout, Transport: publicOnlyTransport()}

func (c *Client) apiHTTP() *http.Client  { return cmp.Or(c.HTTP, defaultAPIHTTP) }
func (c *Client) fileHTTP() *http.Client { return cmp.Or(c.FileHTTP, defaultFileHTTP) }

func publicOnlyTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	// No proxy: through one, dialPublicOnly would only ever see the proxy's
	// address, not the download target's.
	t.Proxy = nil
	t.DialContext = (&net.Dialer{Control: dialPublicOnly}).DialContext
	return t
}

// nonPublicPrefixes covers the non-public ranges netip.Addr's Is* methods miss.
var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // "this network"
	netip.MustParsePrefix("100.64.0.0/10"), // CGNAT, incl. Tailscale
	netip.MustParsePrefix("64:ff9b::/96"),  // NAT64, maps onto IPv4
}

// dialPublicOnly is a net.Dialer Control hook; address is the resolved "ip:port".
func dialPublicOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() ||
		slices.ContainsFunc(nonPublicPrefixes, func(p netip.Prefix) bool { return p.Contains(ip) }) {
		return fmt.Errorf("refusing to download from non-public address %s", ip)
	}
	return nil
}

// FetchFile downloads a DigiKey-hosted datasheet/photo URL for local
// import (#62) so it can be copied into DOC_CONTROL_ROOT like every other
// attachment instead of being stored as a bare remote link. Capped at
// FileMaxBytes so a misbehaving response can't exhaust memory.
func (c *Client) FetchFile(ctx context.Context, fileURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, &usererr.Error{Msg: "the file address is not valid", Err: err}
	}
	resp, err := c.fileHTTP().Do(req)
	if err != nil {
		return nil, &usererr.Error{Msg: "the download failed; check the network connection and try again", Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, usererr.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, FileMaxBytes+1))
	if err != nil {
		return nil, &usererr.Error{Msg: "the download failed; check the network connection and try again", Err: err}
	}
	if len(data) > FileMaxBytes {
		return nil, usererr.Errorf("file exceeds %d byte limit", FileMaxBytes)
	}
	return data, nil
}

// PriceBreak is one quantity-break price point from StandardPricing.
// JSON tags let this same type serve as both the API response shape (the lookup API)
// and the shape decoded back out of the Add Supplier form's dk_prices_json
// hidden field (arx_go/sourcing.go), instead of three near-identical structs.
type PriceBreak struct {
	BreakQuantity float64 `json:"break_quantity"`
	UnitPrice     float64 `json:"unit_price"`
	TotalPrice    float64 `json:"total_price"`
}

// Result is the subset of a DigiKey ProductDetails response mapped to
// Arx's sourcing/pricing/attachment fields.
type Result struct {
	SupplierDesc  string
	MinIncrement  *float64
	LeadTime      string
	MfgPartNumber string
	MfgName       string
	Prices        []PriceBreak
	DatasheetURL  string
	PhotoURL      string
}

// productResponse mirrors the fields Arx uses from the v4
// ProductDetails endpoint. Unused fields (Parameters, Category, Series, …)
// are intentionally omitted — json.Unmarshal ignores keys we don't declare.
type productResponse struct {
	Product struct {
		Description struct {
			ProductDescription string `json:"ProductDescription"`
		} `json:"Description"`
		Manufacturer struct {
			Name string `json:"Name"`
		} `json:"Manufacturer"`
		ManufacturerProductNumber string `json:"ManufacturerProductNumber"`
		ManufacturerLeadWeeks     string `json:"ManufacturerLeadWeeks"`
		DatasheetURL              string `json:"DatasheetUrl"`
		PhotoURL                  string `json:"PhotoUrl"`
		ProductVariations         []struct {
			DigiKeyProductNumber string  `json:"DigiKeyProductNumber"`
			MinimumOrderQuantity float64 `json:"MinimumOrderQuantity"`
			StandardPricing      []struct {
				BreakQuantity float64 `json:"BreakQuantity"`
				UnitPrice     float64 `json:"UnitPrice"`
				TotalPrice    float64 `json:"TotalPrice"`
			} `json:"StandardPricing"`
		} `json:"ProductVariations"`
	} `json:"Product"`
}

// doJSON sends req and decodes a 200 response into out. The returned response's body is
// already read and closed; the response is nil when the request itself failed. For any
// other status out is untouched and err is nil, so the caller maps the status.
func (c *Client) doJSON(req *http.Request, out any) (*http.Response, error) {
	resp, err := c.apiHTTP().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return resp, nil
	}
	if err != nil {
		return resp, err
	}
	return resp, json.Unmarshal(body, out)
}

// Product looks up one product by DigiKey part number, authenticating with the shop's
// client ID/secret, and maps the response onto Arx's sourcing/pricing/attachment fields.
func (c *Client) Product(ctx context.Context, clientID, clientSecret, productNumber string) (*Result, error) {
	token, err := c.accessToken(ctx, clientID, clientSecret)
	if err != nil {
		return nil, err
	}

	reqURL := fmt.Sprintf(productURL, url.PathEscape(productNumber))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-DIGIKEY-Client-Id", clientID)
	req.Header.Set("Accept", "application/json")

	var parsed productResponse
	resp, err := c.doJSON(req, &parsed)
	if resp == nil {
		return nil, &usererr.Error{Msg: "DigiKey lookup failed; check the network connection and try again", Err: err}
	}

	switch resp.StatusCode {
	case http.StatusOK:
		// fall through
	case http.StatusNotFound:
		return nil, usererr.Errorf("no DigiKey product found for %q", productNumber)
	case http.StatusTooManyRequests:
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			return nil, usererr.Errorf("DigiKey rate limit reached; retry after %s seconds", ra)
		}
		return nil, usererr.Errorf("DigiKey rate limit reached; try again shortly")
	default:
		return nil, usererr.Errorf("DigiKey lookup failed (HTTP %d)", resp.StatusCode)
	}

	if err != nil {
		return nil, &usererr.Error{Msg: "DigiKey response could not be parsed", Err: err}
	}

	return mapProduct(&parsed, productNumber), nil
}

// normalizeURL adds an explicit https: scheme to the protocol-relative
// URLs ("//mm.digikey.com/...") the ProductDetails endpoint returns for
// DatasheetUrl/PhotoUrl — net/http rejects a schemeless URL outright.
func normalizeURL(u string) string {
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	return u
}

// mapProduct converts the raw API response into Arx's sourcing shape.
// A product can have multiple ProductVariations (e.g. cut-tape vs. reel,
// each with its own DigiKey product number, MOQ, and pricing) even though the
// endpoint is keyed to the single product number the user looked up — so the
// variation matching that requested number is used for MOQ/pricing; falls
// back to the first variation if none matches (e.g. requestedPN was a
// manufacturer part number rather than a DigiKey product number).
func mapProduct(parsed *productResponse, requestedPN string) *Result {
	p := parsed.Product
	out := &Result{
		SupplierDesc:  p.Description.ProductDescription,
		MfgPartNumber: p.ManufacturerProductNumber,
		MfgName:       p.Manufacturer.Name,
		DatasheetURL:  normalizeURL(p.DatasheetURL),
		PhotoURL:      normalizeURL(p.PhotoURL),
	}
	if weeks := strings.TrimSpace(p.ManufacturerLeadWeeks); weeks != "" {
		if n, err := strconv.Atoi(weeks); err == nil {
			plural := "s"
			if n == 1 {
				plural = ""
			}
			out.LeadTime = fmt.Sprintf("%d week%s", n, plural)
		}
	}
	if len(p.ProductVariations) > 0 {
		v := p.ProductVariations[0]
		for _, candidate := range p.ProductVariations {
			if strings.EqualFold(candidate.DigiKeyProductNumber, requestedPN) {
				v = candidate
				break
			}
		}
		if v.MinimumOrderQuantity > 0 {
			moq := v.MinimumOrderQuantity
			out.MinIncrement = &moq
		}
		for _, pr := range v.StandardPricing {
			out.Prices = append(out.Prices, PriceBreak{
				BreakQuantity: pr.BreakQuantity,
				UnitPrice:     pr.UnitPrice,
				TotalPrice:    pr.TotalPrice,
			})
		}
	}
	return out
}

// accessToken returns a cached, still-valid access token, or requests a
// new one via the client-credentials grant.
func (c *Client) accessToken(ctx context.Context, clientID, clientSecret string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.token != "" && time.Now().Before(c.expires) {
		return c.token, nil
	}

	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	resp, err := c.doJSON(req, &tok)
	if resp == nil {
		return "", &usererr.Error{Msg: "DigiKey authentication request failed; check the network connection and try again", Err: err}
	}
	if resp.StatusCode != http.StatusOK {
		return "", usererr.Errorf("DigiKey authentication failed (HTTP %d)", resp.StatusCode)
	}
	if err != nil {
		return "", &usererr.Error{Msg: "DigiKey authentication response could not be parsed", Err: err}
	}
	if tok.AccessToken == "" {
		return "", usererr.Errorf("DigiKey authentication response had no access token")
	}

	c.token = tok.AccessToken
	// Refresh a little early so a token doesn't expire mid-request.
	c.expires = time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second - 30*time.Second)
	return tok.AccessToken, nil
}
