package alexa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultUserAgent is a desktop Chrome user agent, matching what the Alexa
// web app sends.
const DefaultUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36"

// Config describes one Alexa web session.
type Config struct {
	// Domain is the Amazon domain, such as "amazon.com" or "amazon.co.uk".
	Domain string
	// BaseURL overrides https://alexa.<Domain>.
	BaseURL string
	// FileCookies are filtered by Domain and expiry before use.
	FileCookies []Cookie
	// ExtraCookies (from --cookie) are always sent and replace file cookies
	// of the same name.
	ExtraCookies []Cookie
	UserAgent    string
	// Verbose, when set, receives method, URL, status and request body.
	Verbose io.Writer
	// Now defaults to time.Now; it decides which cookies have expired.
	Now func() time.Time
}

// Client sends requests to the Alexa web API. It never follows redirects,
// because a redirect means the session is no longer valid.
type Client struct {
	domain    string
	baseURL   string
	userAgent string
	cookies   []Cookie
	verbose   io.Writer
	http      *http.Client
}

// ErrSessionExpired is returned for a 3xx or 401 response.
type ErrSessionExpired struct{ Domain string }

func (e *ErrSessionExpired) Error() string {
	return fmt.Sprintf("session expired or invalid; sign in at https://alexa.%s in a browser and run alexa cookies import again", e.Domain)
}

// APIError is a non-2xx HTTP response other than the expired-session cases.
type APIError struct {
	Method, Path string
	Status       int
	Body         string
}

func (e *APIError) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 500 {
		body = body[:500] + "..."
	}
	if body == "" {
		return fmt.Sprintf("%s %s: HTTP %d", e.Method, e.Path, e.Status)
	}
	return fmt.Sprintf("%s %s: HTTP %d: %s", e.Method, e.Path, e.Status, body)
}

// GraphQLError is an HTTP 200 GraphQL response with errors or null data.
type GraphQLError struct {
	Operation string
	Messages  []string
}

func (e *GraphQLError) Error() string {
	if len(e.Messages) == 0 {
		return fmt.Sprintf("graphql %s: response has no data", e.Operation)
	}
	return fmt.Sprintf("graphql %s: %s", e.Operation, strings.Join(e.Messages, "; "))
}

// NewClient builds a client from cfg.
func NewClient(cfg Config) *Client {
	domain := cfg.Domain
	if domain == "" {
		domain = "amazon.com"
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = "https://alexa." + domain
	}
	ua := cfg.UserAgent
	if ua == "" {
		ua = DefaultUserAgent
	}
	now := time.Now
	if cfg.Now != nil {
		now = cfg.Now
	}
	selected := selectCookies(cfg.FileCookies, domain, now())
	var cookies []Cookie
	for _, c := range selected {
		if !hasCookie(cfg.ExtraCookies, c.Name) {
			cookies = append(cookies, c)
		}
	}
	cookies = append(cookies, cfg.ExtraCookies...)
	return &Client{
		domain:    domain,
		baseURL:   base,
		userAgent: ua,
		cookies:   cookies,
		verbose:   cfg.Verbose,
		http: &http.Client{
			Timeout: 60 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func hasCookie(cs []Cookie, name string) bool {
	for _, c := range cs {
		if c.Name == name {
			return true
		}
	}
	return false
}

// Domain is the Amazon domain the client talks to, such as "amazon.com".
func (c *Client) Domain() string { return c.domain }

// HasCookies reports whether any cookie survived selection (domain and
// expiry) or was given directly.
func (c *Client) HasCookies() bool { return len(c.cookies) > 0 }

// HasCSRF reports whether a csrf cookie will be sent; write requests need it.
func (c *Client) HasCSRF() bool { return c.csrf() != "" }

// SecretValues returns the value of every cookie that will be sent, for
// redacting output. The csrf header value is among them.
func (c *Client) SecretValues() []string {
	out := make([]string, 0, len(c.cookies))
	for _, ck := range c.cookies {
		out = append(out, ck.Value)
	}
	return out
}

func (c *Client) cookieHeader() string {
	parts := make([]string, 0, len(c.cookies))
	for _, ck := range c.cookies {
		parts = append(parts, ck.Name+"="+ck.Value)
	}
	return strings.Join(parts, "; ")
}

func (c *Client) csrf() string {
	for _, ck := range c.cookies {
		if ck.Name == "csrf" {
			return ck.Value
		}
	}
	return ""
}

// do sends one request and returns the response body of a 2xx response.
// body is JSON-encoded when non-nil.
func (c *Client) do(ctx context.Context, method, path string, body any) ([]byte, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, fmt.Errorf("encoding request body: %w", err)
		}
	}
	url := c.baseURL + path
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("building request: %w", err)
	}
	origin := "https://alexa." + c.domain
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json; charset=UTF-8")
	req.Header.Set("Accept-Language", "en-US")
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("Referer", origin+"/spa/index.html")
	req.Header.Set("Origin", origin)
	if v := c.csrf(); v != "" {
		req.Header.Set("csrf", v)
	}
	if h := c.cookieHeader(); h != "" {
		req.Header.Set("Cookie", h)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		// net/http errors carry the URL but never headers, so no cookie leaks.
		return nil, fmt.Errorf("%s %s: %w", method, path, unwrapURLError(err))
	}
	defer resp.Body.Close()
	if c.verbose != nil {
		fmt.Fprintf(c.verbose, "%s %s -> %d\n", method, url, resp.StatusCode)
		if len(payload) > 0 {
			fmt.Fprintf(c.verbose, "  body: %s\n", payload)
		}
	}
	// The status decides before any body is read, so a broken body cannot
	// hide an expired session.
	if resp.StatusCode == http.StatusUnauthorized || (resp.StatusCode >= 300 && resp.StatusCode < 400) {
		return nil, &ErrSessionExpired{Domain: c.domain}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, errorBodyLimit))
		return nil, &APIError{Method: method, Path: path, Status: resp.StatusCode, Body: string(snippet)}
	}
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%s %s: reading response: %w", method, path, err)
	}
	if len(respBody) > maxResponseBytes {
		return nil, fmt.Errorf("%s %s: response is larger than the %d MiB limit", method, path, maxResponseBytes>>20)
	}
	return respBody, nil
}

const (
	// maxResponseBytes caps a 2xx body; a larger response is an error.
	maxResponseBytes = 64 << 20
	// errorBodyLimit is how much of a non-2xx body is kept for the message.
	errorBodyLimit = 4 << 10
)

func unwrapURLError(err error) error {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) {
		if inner := ue.Unwrap(); inner != nil {
			return inner
		}
	}
	return err
}

// REST sends a request to {base}/api{path} and returns the raw 2xx body.
func (c *Client) REST(ctx context.Context, method, path string, body any) ([]byte, error) {
	return c.do(ctx, method, "/api"+path, body)
}

// GraphQL posts one document to /nexus/v1/graphql and returns the raw "data"
// object. Errors in the body, or null data, are a *GraphQLError even on
// HTTP 200.
func (c *Client) GraphQL(ctx context.Context, operation, document string, variables any) (json.RawMessage, error) {
	if variables == nil {
		variables = map[string]any{}
	}
	body, err := c.do(ctx, http.MethodPost, "/nexus/v1/graphql", struct {
		Query     string `json:"query"`
		Variables any    `json:"variables"`
	}{document, variables})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("graphql %s: response is not JSON: %w", operation, err)
	}
	if len(resp.Errors) > 0 || len(resp.Data) == 0 || string(resp.Data) == "null" {
		ge := &GraphQLError{Operation: operation}
		for _, e := range resp.Errors {
			ge.Messages = append(ge.Messages, e.Message)
		}
		return nil, ge
	}
	return resp.Data, nil
}

// mutate runs a mutation and requires the string at resultPath (inside
// "data") to be non-empty, so an empty or null result is a failure rather
// than a silent success.
func (c *Client) mutate(ctx context.Context, operation, document string, variables any, resultPath ...string) (json.RawMessage, error) {
	data, err := c.GraphQL(ctx, operation, document, variables)
	if err != nil {
		return nil, err
	}
	if err := requireResult(operation, data, resultPath...); err != nil {
		return data, err
	}
	return data, nil
}

func requireResult(operation string, data json.RawMessage, resultPath ...string) error {
	var id string
	if json.Unmarshal(field(data, resultPath...), &id) != nil || id == "" {
		return fmt.Errorf("graphql %s: Amazon returned no result (%s is missing, empty or not a string)", operation, strings.Join(resultPath, "."))
	}
	return nil
}
