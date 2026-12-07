package alexa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// DefaultUserAgent is a desktop Chrome user agent, matching what the Alexa
// web app sends.
const DefaultUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36"

// DefaultTimeout bounds one attempt of one request when Config.Timeout is 0.
const DefaultTimeout = 30 * time.Second

// Transport limits. A request also ends when Config.Timeout runs out.
const (
	dialTimeout           = 10 * time.Second
	tlsHandshakeTimeout   = 10 * time.Second
	responseHeaderTimeout = 20 * time.Second
)

// Retry policy for idempotent requests (GETs and GraphQL query documents).
const (
	maxAttempts   = 3
	maxRetryAfter = 10 * time.Second
)

// backoff is the upper bound of the jittered wait before attempt n+1.
var backoff = [...]time.Duration{300 * time.Millisecond, 1200 * time.Millisecond}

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
	// Verbose, when set, receives one timing line per request attempt and
	// the request body. Writes to it are serialized, so concurrent requests
	// never interleave within a line.
	Verbose io.Writer
	// Now defaults to time.Now; it decides which cookies have expired.
	Now func() time.Time
	// Timeout bounds each attempt of a request, including reading the
	// body. 0 means DefaultTimeout.
	Timeout time.Duration
	// ReadOnly makes every request that could change the account fail
	// before it is sent: any REST call other than GET and any GraphQL
	// document other than a query.
	ReadOnly bool
}

// Client sends requests to the Alexa web API. It never follows redirects,
// because a redirect means the session is no longer valid. It is safe for
// concurrent use.
type Client struct {
	domain    string
	baseURL   string
	userAgent string
	cookies   []Cookie
	timeout   time.Duration
	readOnly  bool
	held      atomic.Bool
	requests  atomic.Int64
	verboseMu sync.Mutex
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
	// retryAfter is the server's Retry-After, capped at maxRetryAfter; 0
	// when absent.
	retryAfter time.Duration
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

// Throttled reports whether Amazon refused the request for its rate, which
// it does with HTTP 200 and an error such as "Too many requests".
func (e *GraphQLError) Throttled() bool {
	for _, m := range e.Messages {
		m = strings.ToLower(m)
		if strings.Contains(m, "too many requests") || strings.Contains(m, "throttl") || strings.Contains(m, "rate exceeded") {
			return true
		}
	}
	return false
}

func (e *GraphQLError) Error() string {
	if len(e.Messages) == 0 {
		return fmt.Sprintf("graphql %s: response has no data", e.Operation)
	}
	return fmt.Sprintf("graphql %s: %s", e.Operation, strings.Join(e.Messages, "; "))
}

// ReadOnlyError is returned, before anything is sent, for a request that
// could change the account while the client is read-only or while writes
// are held.
type ReadOnlyError struct {
	Method, Path string
	// Held is true when writes were held for a confirmation that has not
	// happened, rather than refused by read-only mode.
	Held bool
}

func (e *ReadOnlyError) Error() string {
	if e.Held {
		return fmt.Sprintf("refusing to send %s %s before the command was confirmed", e.Method, e.Path)
	}
	return fmt.Sprintf("read-only mode: refusing to send %s %s", e.Method, e.Path)
}

// InterruptedError is returned when the caller's context is canceled, as by
// Ctrl-C, while a request is in flight or waiting to retry. It unwraps to
// context.Canceled.
type InterruptedError struct {
	Method, Path string
	// Write is true for a request that could change the account. Amazon
	// may or may not have applied it.
	Write bool
}

func (e *InterruptedError) Error() string {
	return fmt.Sprintf("%s %s: interrupted", e.Method, e.Path)
}

func (e *InterruptedError) Unwrap() error { return context.Canceled }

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
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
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
		timeout:   timeout,
		readOnly:  cfg.ReadOnly,
		verbose:   cfg.Verbose,
		http: &http.Client{
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext,
				ForceAttemptHTTP2:     true,
				MaxIdleConns:          10,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   tlsHandshakeTimeout,
				ResponseHeaderTimeout: responseHeaderTimeout,
				ExpectContinueTimeout: time.Second,
			},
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

// Requests is the number of HTTP request attempts sent so far.
func (c *Client) Requests() int { return int(c.requests.Load()) }

// HoldWrites makes every write fail before sending until ReleaseWrites is
// called. Commands that need confirmation hold writes until they have it.
func (c *Client) HoldWrites() { c.held.Store(true) }

// ReleaseWrites undoes HoldWrites. It does not lift read-only mode.
func (c *Client) ReleaseWrites() { c.held.Store(false) }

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

// logf writes one block to the verbose writer under its lock.
func (c *Client) logf(format string, a ...any) {
	if c.verbose == nil {
		return
	}
	c.verboseMu.Lock()
	defer c.verboseMu.Unlock()
	fmt.Fprintf(c.verbose, format, a...)
}

// do sends one request and returns the response body of a 2xx response.
// body is JSON-encoded when non-nil. Only an idempotent request is retried,
// and only a non-idempotent one is refused in read-only mode.
func (c *Client) do(ctx context.Context, method, path string, body any, idempotent bool) ([]byte, error) {
	return c.doAt(ctx, c.baseURL, method, path, body, idempotent)
}

// doAt is do against another base URL, such as the websiteApiUrl host.
func (c *Client) doAt(ctx context.Context, base, method, path string, body any, idempotent bool) ([]byte, error) {
	return c.send(ctx, base, method, path, body, idempotent, headers{})
}

// headers adjust one request. accept, when set, replaces the JSON Accept
// header. page marks a GET of a web page host other than the Alexa API,
// such as skills-store: it gets no Origin and no csrf header.
type headers struct {
	accept string
	page   bool
}

// send is doAt with adjusted headers.
func (c *Client) send(ctx context.Context, base, method, path string, body any, idempotent bool, h headers) ([]byte, error) {
	if !idempotent {
		if c.readOnly {
			return nil, &ReadOnlyError{Method: method, Path: path}
		}
		if c.held.Load() {
			return nil, &ReadOnlyError{Method: method, Path: path, Held: true}
		}
	}
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, fmt.Errorf("encoding request body: %w", err)
		}
	}
	attempts := 1
	if idempotent {
		attempts = maxAttempts
	}
	for n := 1; ; n++ {
		respBody, err := c.attempt(ctx, base, method, path, payload, n, attempts, h)
		if err == nil {
			return respBody, nil
		}
		if ctx.Err() != nil {
			return nil, &InterruptedError{Method: method, Path: path, Write: !idempotent}
		}
		if n >= attempts || !retryable(err) {
			return nil, err
		}
		wait := retryWait(n, err)
		c.logf("  retrying in %dms\n", wait.Milliseconds())
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return nil, &InterruptedError{Method: method, Path: path, Write: !idempotent}
		}
	}
}

// retryable reports whether a failed idempotent attempt is worth repeating:
// HTTP 429, 502, 503 or 504, a failed dial, or a reset connection. 3xx, 401
// and 403 never are.
func retryable(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		switch ae.Status {
		case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return true
		}
		return false
	}
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Op == "dial" {
		return true
	}
	return errors.Is(err, syscall.ECONNRESET)
}

// retryWait is the server's Retry-After when it sent one, otherwise a
// random wait up to the backoff bound for attempt n.
func retryWait(n int, err error) time.Duration {
	var ae *APIError
	if errors.As(err, &ae) && ae.retryAfter > 0 {
		return ae.retryAfter
	}
	bound := backoff[min(n, len(backoff))-1]
	return rand.N(bound) + time.Millisecond
}

// parseRetryAfter reads Retry-After in seconds or as an HTTP date, capped
// at maxRetryAfter. Anything else is 0.
func parseRetryAfter(v string, now time.Time) time.Duration {
	if v == "" {
		return 0
	}
	var d time.Duration
	if s, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
		d = time.Duration(s) * time.Second
	} else if t, err := http.ParseTime(v); err == nil {
		d = t.Sub(now)
	}
	if d < 0 {
		return 0
	}
	return min(d, maxRetryAfter)
}

// reqTrace records connection timings for the verbose line.
type reqTrace struct {
	mu     sync.Mutex
	start  time.Time
	conn   time.Duration
	ttfb   time.Duration
	reused bool
}

func (t *reqTrace) clientTrace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			t.mu.Lock()
			t.conn, t.reused = time.Since(t.start), info.Reused
			t.mu.Unlock()
		},
		GotFirstResponseByte: func() {
			t.mu.Lock()
			t.ttfb = time.Since(t.start)
			t.mu.Unlock()
		},
	}
}

// attempt sends the request once, bounded by the client timeout.
func (c *Client) attempt(ctx context.Context, base, method, path string, payload []byte, n, of int, h headers) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	reqURL := base + path
	if base != c.baseURL {
		// Messages and the verbose line name the whole URL for another host.
		path = reqURL
	}
	tr := &reqTrace{start: time.Now()}
	if c.verbose != nil {
		ctx = httptrace.WithClientTrace(ctx, tr.clientTrace())
	}
	req, err := http.NewRequestWithContext(ctx, method, reqURL, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("building request: %w", err)
	}
	origin := "https://alexa." + c.domain
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", firstNonEmpty(h.accept, "application/json; charset=UTF-8"))
	req.Header.Set("Accept-Language", "en-US")
	req.Header.Set("Referer", origin+"/spa/index.html")
	if !h.page {
		req.Header.Set("Content-Type", "application/json; charset=UTF-8")
		req.Header.Set("Origin", origin)
		if v := c.csrf(); v != "" {
			req.Header.Set("csrf", v)
		}
	}
	if h := c.cookieHeader(); h != "" {
		req.Header.Set("Cookie", h)
	}

	c.requests.Add(1)
	resp, err := c.http.Do(req)
	if err != nil {
		c.logf("%s %s -> failed total=%dms attempt=%d/%d\n%s", method, path, time.Since(tr.start).Milliseconds(), n, of, bodyLine(payload))
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil {
			return nil, fmt.Errorf("%s %s: no response within %s (--timeout)", method, path, c.timeout)
		}
		// net/http errors carry the URL but never headers, so no cookie leaks.
		return nil, fmt.Errorf("%s %s: %w", method, path, unwrapURLError(err))
	}
	defer resp.Body.Close()
	respBody, err := c.readBody(resp, method, path)
	if c.verbose != nil {
		tr.mu.Lock()
		proto := "h2"
		if resp.ProtoMajor != 2 {
			proto = fmt.Sprintf("http/%d.%d", resp.ProtoMajor, resp.ProtoMinor)
		}
		c.logf("%s %s -> %d %s reused=%t conn=%dms ttfb=%dms total=%dms body=%dB attempt=%d/%d\n%s",
			method, path, resp.StatusCode, proto, tr.reused, tr.conn.Milliseconds(), tr.ttfb.Milliseconds(),
			time.Since(tr.start).Milliseconds(), len(respBody), n, of, bodyLine(payload))
		tr.mu.Unlock()
	}
	if err != nil {
		return nil, err
	}
	return respBody, nil
}

func bodyLine(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}
	return fmt.Sprintf("  body: %s\n", payload)
}

// readBody checks the status and reads the body. The status decides before
// any body is read, so a broken body cannot hide an expired session. For a
// non-2xx response the returned bytes are the error snippet.
func (c *Client) readBody(resp *http.Response, method, path string) ([]byte, error) {
	if resp.StatusCode == http.StatusUnauthorized || (resp.StatusCode >= 300 && resp.StatusCode < 400) {
		return nil, &ErrSessionExpired{Domain: c.domain}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, errorBodyLimit))
		return snippet, &APIError{Method: method, Path: path, Status: resp.StatusCode, Body: string(snippet),
			retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return respBody, fmt.Errorf("%s %s: reading response: %w", method, path, err)
	}
	if len(respBody) > maxResponseBytes {
		return respBody, fmt.Errorf("%s %s: response is larger than the %d MiB limit", method, path, maxResponseBytes>>20)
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
// Only GET is retried, and only GET is allowed in read-only mode.
func (c *Client) REST(ctx context.Context, method, path string, body any) ([]byte, error) {
	return c.do(ctx, method, "/api"+path, body, method == http.MethodGet)
}

// isQuery reports whether a GraphQL document is a query (read-only) rather
// than a mutation or subscription.
func isQuery(document string) bool {
	d := strings.TrimSpace(document)
	return strings.HasPrefix(d, "{") || strings.HasPrefix(d, "query ") || strings.HasPrefix(d, "query{")
}

// GraphQL posts one document to /nexus/v1/graphql and returns the raw "data"
// object. Errors in the body, or null data, are a *GraphQLError even on
// HTTP 200. A query document is retried on transient failures and allowed
// in read-only mode; a mutation is neither.
func (c *Client) GraphQL(ctx context.Context, operation, document string, variables any) (json.RawMessage, error) {
	if variables == nil {
		variables = map[string]any{}
	}
	query := isQuery(document)
	for n := 1; ; n++ {
		data, err := c.graphQLOnce(ctx, operation, document, variables, query)
		var ge *GraphQLError
		// A throttled query is retried like an HTTP 429; the HTTP-level
		// retries in do() do not see it, because it arrives as HTTP 200.
		if !query || !errors.As(err, &ge) || !ge.Throttled() || n >= maxAttempts {
			if err != nil {
				return nil, err
			}
			return data, nil
		}
		wait := retryWait(n, err)
		c.logf("  %s throttled; retrying in %dms\n", operation, wait.Milliseconds())
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return nil, &InterruptedError{Method: http.MethodPost, Path: "/nexus/v1/graphql"}
		}
	}
}

func (c *Client) graphQLOnce(ctx context.Context, operation, document string, variables any, query bool) (json.RawMessage, error) {
	body, err := c.do(ctx, http.MethodPost, "/nexus/v1/graphql", struct {
		Query     string `json:"query"`
		Variables any    `json:"variables"`
	}{document, variables}, query)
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
	noData := len(resp.Data) == 0 || string(resp.Data) == "null"
	if len(resp.Errors) > 0 || noData {
		ge := &GraphQLError{Operation: operation}
		for _, e := range resp.Errors {
			ge.Messages = append(ge.Messages, e.Message)
		}
		if noData {
			return nil, ge
		}
		// Partial data comes back with the error, for queryPartial.
		return resp.Data, ge
	}
	return resp.Data, nil
}

// queryPartial sends a query document once, without the throttle retry,
// and returns whatever data Amazon sent along with any *GraphQLError, so a
// caller can keep the rows of a partly failed batch.
func (c *Client) queryPartial(ctx context.Context, operation, document string, variables any) (json.RawMessage, error) {
	return c.graphQLOnce(ctx, operation, document, variables, true)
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
