package alexa

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const cookieFile = "# Netscape HTTP Cookie File\n" +
	"# This is a generated file! Do not edit.\n" +
	"\n" +
	".amazon.com\tTRUE\t/\tTRUE\t1900000000\tsession-id\t111-222\n" +
	"#HttpOnly_.amazon.com\tTRUE\t/\tTRUE\t1900000000\tat-main\tAtza|secret\n" +
	"alexa.amazon.com\tFALSE\t/\tFALSE\t0\tcsrf\t-12345\n" +
	".amazon.com\tTRUE\t/\tTRUE\t1000\told\tgone\n" +
	".amazon.co.uk\tTRUE\t/\tTRUE\t1900000000\tuk-cookie\tnope\n" +
	".notamazon.com\tTRUE\t/\tTRUE\t1900000000\tlookalike\tnope\n"

func fixedNow() time.Time { return time.Unix(1700000000, 0) }

func captureServer(t *testing.T, status int, body string) (*httptest.Server, *http.Header) {
	t.Helper()
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func fileClient(t *testing.T, base string) *Client {
	t.Helper()
	cs, err := ParseCookieFile(strings.NewReader(cookieFile))
	if err != nil {
		t.Fatal(err)
	}
	return NewClient(Config{BaseURL: base, FileCookies: cs, Now: fixedNow})
}

func TestCookieFileSendsOnlyLiveAmazonDomainCookies(t *testing.T) {
	srv, got := captureServer(t, 200, `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`)
	if err := fileClient(t, srv.URL).CheckSession(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := "session-id=111-222; at-main=Atza|secret; csrf=-12345"
	if c := got.Get("Cookie"); c != want {
		t.Errorf("Cookie header = %q, want %q", c, want)
	}
}

func TestRequestsCarryBrowserHeadersAndCSRF(t *testing.T) {
	srv, got := captureServer(t, 200, `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`)
	if err := fileClient(t, srv.URL).CheckSession(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"User-Agent":      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36",
		"Accept":          "application/json; charset=UTF-8",
		"Accept-Language": "en-US",
		"Content-Type":    "application/json; charset=UTF-8",
		"Referer":         "https://alexa.amazon.com/spa/index.html",
		"Origin":          "https://alexa.amazon.com",
		"Csrf":            "-12345",
	}
	for k, v := range want {
		if g := got.Get(k); g != v {
			t.Errorf("%s = %q, want %q", k, g, v)
		}
	}
}

func TestNoCSRFHeaderWithoutCSRFCookie(t *testing.T) {
	srv, got := captureServer(t, 200, `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`)
	c := NewClient(Config{BaseURL: srv.URL, ExtraCookies: []Cookie{{Name: "session-id", Value: "1"}}})
	if err := c.CheckSession(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := (*got)["Csrf"]; ok {
		t.Errorf("csrf header sent: %q", got.Get("csrf"))
	}
}

func TestGraphQLErrorsOnHTTP200AreAFailureWithServerMessage(t *testing.T) {
	srv, _ := captureServer(t, 200, `{"data":null,"errors":[{"message":"Validation error: unknown field"}]}`)
	_, _, err := fileClient(t, srv.URL).Groups(context.Background())
	if err == nil || err.Error() != "graphql listDeviceGroups: Validation error: unknown field" {
		t.Fatalf("err = %v", err)
	}
}

func TestUnauthorizedAndRedirectReportExpiredSessionWithoutSecrets(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{{"401", 401}, {"redirect", 302}} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status == 302 {
					http.Redirect(w, r, "/ap/signin?token=x", http.StatusFound)
					return
				}
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			err := fileClient(t, srv.URL).CheckSession(context.Background())
			var exp *ErrSessionExpired
			if !errors.As(err, &exp) {
				t.Fatalf("err = %v, want ErrSessionExpired", err)
			}
			want := "session expired or invalid; sign in at https://alexa.amazon.com in a browser and run alexa cookies import again"
			if err.Error() != want {
				t.Errorf("err = %q", err)
			}
			for _, secret := range []string{"Atza|secret", "-12345", "111-222"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("error contains cookie value %q", secret)
				}
			}
		})
	}
}

func TestCookieFileRejectsNonFiniteExpiry(t *testing.T) {
	for _, exp := range []string{"inf", "-Inf", "NaN", "1e300"} {
		_, err := ParseCookieFile(strings.NewReader(".amazon.com\tTRUE\t/\tTRUE\t" + exp + "\tsession-id\tvalue\n"))
		if err == nil || err.Error() != "cookies file line 1: expiry is not a valid Unix time" {
			t.Errorf("%s: err = %v", exp, err)
		}
	}
}
