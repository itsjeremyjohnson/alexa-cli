package alexa

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const groupsBody = `{"data":{"listDeviceGroups":{"deviceGroups":[{"id":"g1","friendlyName":{"value":{"text":"Kitchen"}}}]}}}`

// statusServer answers with the next status in seq (the last one repeats)
// and counts hits.
func statusServer(t *testing.T, header http.Header, seq ...int) (*Client, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(hits.Add(1)) - 1
		status := seq[min(n, len(seq)-1)]
		for k, v := range header {
			w.Header()[k] = v
		}
		w.WriteHeader(status)
		if status == 200 {
			w.Write([]byte(groupsBody))
		}
	}))
	t.Cleanup(srv.Close)
	return NewClient(Config{BaseURL: srv.URL, ExtraCookies: []Cookie{{Name: "csrf", Value: "1"}}}), &hits
}

func TestQueryRetriesTransientFailuresUpToThreeAttempts(t *testing.T) {
	c, hits := statusServer(t, nil, 503, 503, 200)
	groups, _, err := c.Groups(context.Background())
	if err != nil || len(groups) != 1 || hits.Load() != 3 {
		t.Fatalf("groups=%v err=%v hits=%d", groups, err, hits.Load())
	}
}

func TestQueryGivesUpAfterThreeAttempts(t *testing.T) {
	c, hits := statusServer(t, nil, 502)
	_, _, err := c.Groups(context.Background())
	if err == nil || err.Error() != "POST /nexus/v1/graphql: HTTP 502" || hits.Load() != 3 {
		t.Fatalf("err=%v hits=%d", err, hits.Load())
	}
}

func TestMutationIsNeverRetried(t *testing.T) {
	c, hits := statusServer(t, nil, 503, 200)
	_, err := c.DeleteGroup(context.Background(), "g1")
	if err == nil || hits.Load() != 1 {
		t.Fatalf("err=%v hits=%d", err, hits.Load())
	}
}

func TestRESTWriteIsNeverRetried(t *testing.T) {
	c, hits := statusServer(t, nil, 503, 200)
	if err := c.Discover(context.Background()); err == nil || hits.Load() != 1 {
		t.Fatalf("err=%v hits=%d", err, hits.Load())
	}
}

func TestForbiddenAndUnauthorizedAreNotRetried(t *testing.T) {
	for _, status := range []int{401, 403} {
		c, hits := statusServer(t, nil, status, 200)
		if _, _, err := c.Groups(context.Background()); err == nil || hits.Load() != 1 {
			t.Errorf("%d: err=%v hits=%d", status, err, hits.Load())
		}
	}
}

func TestRetryAfterDelaysTheNextAttempt(t *testing.T) {
	c, hits := statusServer(t, http.Header{"Retry-After": {"1"}}, 429, 200)
	start := time.Now()
	if _, _, err := c.Groups(context.Background()); err != nil || hits.Load() != 2 {
		t.Fatalf("err=%v hits=%d", err, hits.Load())
	}
	if d := time.Since(start); d < time.Second {
		t.Errorf("second attempt after %v, want at least 1s", d)
	}
}

func TestRetryAfterIsCappedAtTenSeconds(t *testing.T) {
	now := time.Now()
	for v, want := range map[string]time.Duration{
		"1": time.Second, "3600": 10 * time.Second, "": 0, "soon": 0, "-5": 0,
		now.Add(5 * time.Second).UTC().Format(http.TimeFormat): 4 * time.Second,
	} {
		got := parseRetryAfter(v, now)
		if got != want && !(want == 4*time.Second && got > 4*time.Second && got <= 5*time.Second) {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestStalledServerFailsAtTheHeaderTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	c := NewClient(Config{BaseURL: srv.URL})
	tr := c.http.Transport.(*http.Transport)
	if tr.ResponseHeaderTimeout != 20*time.Second || tr.TLSHandshakeTimeout != 10*time.Second {
		t.Fatalf("header timeout %v, TLS timeout %v", tr.ResponseHeaderTimeout, tr.TLSHandshakeTimeout)
	}
	tr.ResponseHeaderTimeout = 200 * time.Millisecond // the 20s default, scaled down
	start := time.Now()
	err := c.CheckSession(context.Background())
	if err == nil || !strings.Contains(err.Error(), "timeout awaiting response headers") {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestTimeoutBoundsEachAttempt(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	c := NewClient(Config{BaseURL: srv.URL, Timeout: 100 * time.Millisecond})
	err := c.Discover(context.Background())
	if err == nil || err.Error() != "POST /api/phoenix/discovery: no response within 100ms (--timeout)" {
		t.Fatalf("err = %v", err)
	}
}

func TestCanceledContextIsAnInterruptedWrite(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		<-release
	}))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-arrived; cancel() }()
	_, err := NewClient(Config{BaseURL: srv.URL}).DeleteGroup(ctx, "g1")
	var ie *InterruptedError
	if !errors.As(err, &ie) || !ie.Write || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %#v", err)
	}
}

func TestReadOnlyClientRefusesWritesBeforeSending(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte(groupsBody))
	}))
	defer srv.Close()
	c := NewClient(Config{BaseURL: srv.URL, ReadOnly: true})
	_, err := c.DeleteGroup(context.Background(), "g1")
	if err == nil || err.Error() != "read-only mode: refusing to send POST /nexus/v1/graphql" {
		t.Errorf("mutation: err = %v", err)
	}
	if err := c.Discover(context.Background()); err == nil || err.Error() != "read-only mode: refusing to send POST /api/phoenix/discovery" {
		t.Errorf("REST POST: err = %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("sent %d requests", hits.Load())
	}
	if _, _, err := c.Groups(context.Background()); err != nil || hits.Load() != 1 {
		t.Errorf("query: err=%v hits=%d", err, hits.Load())
	}
}

func TestHeldWritesAreRefusedUntilReleased(t *testing.T) {
	c, hits := statusServer(t, nil, 200)
	c.HoldWrites()
	if _, err := c.RenameGroup(context.Background(), "g1", "x"); err == nil || hits.Load() != 0 {
		t.Fatalf("held: err=%v hits=%d", err, hits.Load())
	}
	c.ReleaseWrites()
	c.RenameGroup(context.Background(), "g1", "x")
	if hits.Load() != 1 {
		t.Fatalf("released: hits=%d", hits.Load())
	}
}

// syncBuffer is a bytes.Buffer safe for the client's concurrent writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestVerboseLineShowsProtocolReuseAndTimings(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(groupsBody))
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	var log syncBuffer
	c := NewClient(Config{BaseURL: srv.URL, Verbose: &log})
	c.http.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}
	for i := 0; i < 2; i++ {
		if _, _, err := c.Groups(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	lineRE := regexp.MustCompile(`(?m)^POST /nexus/v1/graphql -> 200 h2 reused=(true|false) conn=\d+ms ttfb=\d+ms total=\d+ms body=` +
		`\d+B attempt=1/3$`)
	lines := lineRE.FindAllStringSubmatch(log.String(), -1)
	if len(lines) != 2 || lines[1][1] != "true" {
		t.Fatalf("verbose log:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "body="+strconv.Itoa(len(groupsBody))+"B") || c.Requests() != 2 {
		t.Errorf("verbose log:\n%s requests=%d", log.String(), c.Requests())
	}
}

func TestSummaryQueryFallsBackToFullOnGraphQLError(t *testing.T) {
	var docs []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b bytes.Buffer
		b.ReadFrom(r.Body)
		mu.Lock()
		docs = append(docs, b.String())
		mu.Unlock()
		if !strings.Contains(b.String(), "applianceTypes") {
			w.Write([]byte(`{"data":null,"errors":[{"message":"Validation error: field not allowed"}]}`))
			return
		}
		w.Write([]byte(`{"data":{"endpoints":{"items":[{"endpointId":"amzn1.alexa.endpoint.lamp","friendlyName":"Lamp"}]}}}`))
	}))
	defer srv.Close()
	var log syncBuffer
	eps, err := NewClient(Config{BaseURL: srv.URL, Verbose: &log}).Endpoints(context.Background())
	if err != nil || len(eps) != 1 || eps[0].Name != "Lamp" {
		t.Fatalf("eps=%v err=%v", eps, err)
	}
	if len(docs) != 2 || strings.Contains(docs[0], "applianceTypes") || !strings.Contains(docs[1], "applianceTypes") {
		t.Errorf("documents sent: %d", len(docs))
	}
	if !strings.Contains(log.String(), "  summary query refused (graphql CustomerSmartHome: Validation error: field not allowed); retrying with the full query\n") {
		t.Errorf("verbose log:\n%s", log.String())
	}
}

// throttleServer answers GraphQL with Amazon's HTTP 200 rate-limit error
// for the first n requests, then with body; it records the documents.
func throttleServer(t *testing.T, n int, body string) (*Client, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var docs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b bytes.Buffer
		b.ReadFrom(r.Body)
		mu.Lock()
		docs = append(docs, b.String())
		k := len(docs)
		mu.Unlock()
		if k <= n {
			w.Write([]byte(`{"data":null,"errors":[{"message":"Too many requests"}]}`))
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return NewClient(Config{BaseURL: srv.URL}), &docs
}

func TestThrottledQueryIsRetriedAndNeverFallsBackToTheFullDocument(t *testing.T) {
	c, docs := throttleServer(t, 1, `{"data":{"endpoints":{"items":[{"endpointId":"amzn1.alexa.endpoint.lamp"}]}}}`)
	eps, err := c.Endpoints(context.Background())
	if err != nil || len(eps) != 1 || len(*docs) != 2 {
		t.Fatalf("eps=%v err=%v requests=%d", eps, err, len(*docs))
	}
	for _, d := range *docs {
		if strings.Contains(d, "applianceTypes") {
			t.Error("a throttled summary query fell back to the full document")
		}
	}
	c, docs = throttleServer(t, 5, "")
	_, err = c.Endpoints(context.Background())
	if err == nil || err.Error() != "graphql CustomerSmartHome: Too many requests" || len(*docs) != 3 {
		t.Fatalf("err=%v requests=%d", err, len(*docs))
	}
}

func TestThrottledMutationIsNotRetried(t *testing.T) {
	c, docs := throttleServer(t, 1, `{"data":{"deleteDeviceGroup":{"deviceGroupId":"g1"}}}`)
	if _, err := c.DeleteGroup(context.Background(), "g1"); err == nil || len(*docs) != 1 {
		t.Fatalf("err=%v requests=%d", err, len(*docs))
	}
}
