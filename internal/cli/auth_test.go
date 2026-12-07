package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// cookieFile writes a cookie file with the given mode. Each line is
// name, expiry (Unix time, 0 for a session cookie).
func cookieFile(t *testing.T, mode os.FileMode, cookies ...string) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i+1 < len(cookies); i += 2 {
		fmt.Fprintf(&b, ".amazon.com\tTRUE\t/\tTRUE\t%s\t%s\tvalue-%s-0123456789\n", cookies[i+1], cookies[i], cookies[i])
	}
	path := filepath.Join(t.TempDir(), "cookies.txt")
	if err := os.WriteFile(path, []byte(b.String()), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func unix(t time.Time) string { return fmt.Sprint(t.Unix()) }

func runFile(base, path string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(append([]string{"--base-url", base, "--cookies", path}, args...), strings.NewReader(""), &out, &errb, func(string) string { return "" })
	return code, out.String(), errb.String()
}

func TestAuthStatusSummarizesTheCookieFile(t *testing.T) {
	clock(t) // 2026-12-07 12:00 UTC
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	path := cookieFile(t, 0o600,
		"session-id", unix(at.Add(20*24*time.Hour)),
		"at-main", unix(at.Add(3*24*time.Hour+time.Hour)),
		"csrf", "0",
		"ubid-main", unix(at.Add(time.Hour))) // not an auth cookie
	os.Chtimes(path, at.Add(-2*24*time.Hour), at.Add(-2*24*time.Hour))
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`
	code, stdout, stderr := runFile(base, path, "auth", "status")
	want := "Profile:     -\nDomain:      amazon.com\nCookie file: " + path + "\nCookies:     4\ncsrf:        present\n" +
		"Imported:    2026-12-05 12:00 UTC (2 days ago)\n" +
		"Expires:     2026-12-10 13:00 UTC (in 3 days), the at-main cookie\n" +
		"Read:        ok\nWrite-auth:  ok\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
	if wantErr := "warning: the at-main cookie expires in 3 days (2026-12-10 13:00 UTC); sign in again and run alexa cookies import before then (Amazon may end the session at another time)\n"; stderr != wantErr {
		t.Errorf("stderr = %q", stderr)
	}
	code, stdout, _ = runFile(base, path, "auth", "status", "--json", "--fields", "ok,read,csrf,imported_at,earliest_expiry")
	if want := "{\n  \"ok\": true,\n  \"read\": true,\n  \"csrf\": true,\n  \"imported_at\": \"2026-12-05T12:00:00Z\",\n  \"earliest_expiry\": \"2026-12-10T13:00:00Z\"\n}\n"; code != 0 || stdout != want {
		t.Errorf("json: code=%d stdout=%q", code, stdout)
	}
	if strings.Contains(stdout+stderr, "0123456789") {
		t.Error("a cookie value was printed")
	}
}

func TestExpiryWarningStartsSevenDaysOut(t *testing.T) {
	clock(t)
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`
	for _, tc := range []struct {
		left time.Duration
		warn bool
	}{{7*24*time.Hour - time.Minute, true}, {7*24*time.Hour + time.Minute, false}} {
		path := cookieFile(t, 0o600, "session-id", unix(at.Add(tc.left)), "csrf", "0")
		_, _, stderr := runFile(base, path, "endpoints")
		if strings.HasPrefix(stderr, "warning: the session-id cookie expires") != tc.warn {
			t.Errorf("%v left: stderr=%q", tc.left, stderr)
		}
	}
}

func TestCookieFileReadableByOthersIsWarnedAbout(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`
	for mode, want := range map[os.FileMode]string{0o644: "warning: %s is readable by other users (mode 0644); run chmod 600 %s\n", 0o600: ""} {
		path := cookieFile(t, mode, "session-id", "0", "csrf", "0")
		if want != "" {
			want = fmt.Sprintf(want, path, path)
		}
		code, _, stderr := runFile(base, path, "endpoints")
		if code != 0 || stderr != want {
			t.Errorf("mode %o: code=%d stderr=%q", mode, code, stderr)
		}
	}
}

func TestAuthStatusWithoutCSRFReportsAndExits4(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`
	path := cookieFile(t, 0o600, "session-id", "0")
	code, stdout, stderr := runFile(base, path, "auth", "status", "--fields", "ok,read,write_auth,csrf")
	if code != 4 || stdout != "OK     READ  WRITE-AUTH  CSRF\nfalse  true  false       false\n" ||
		!strings.HasPrefix(stderr, "alexa: no csrf cookie; commands that POST will refuse to run. Sign in again:\n") {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if f.find("listDeviceGroups") != nil {
		t.Error("the write-auth probe was sent without a csrf cookie")
	}
}
