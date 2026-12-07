package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// sampleCurl is a Copy as cURL (bash) request with cookies in -b, a Cookie
// header, --cookie with escaped double quotes, and an embedded '\” quote.
const sampleCurl = `curl 'https://alexa.amazon.com/api/endpoints' \
  -H 'accept: application/json; charset=UTF-8' \
  -b 'a=1; b=x|y=z; csrf=abc; f=it'\''s' \
  -H 'Cookie: d=4' \
  --cookie "e=\"q\"" \
  -H 'csrf: from-header' \
  --compressed
`

// fixedClock sets the import clock to 2026-12-07 00:00 UTC for one test.
func fixedClock(t *testing.T) {
	t.Helper()
	old := now
	now = func() time.Time { return time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { now = old })
}

func runImport(stdin io.Reader, env map[string]string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(append([]string{"cookies", "import"}, args...), stdin, &out, &errb, func(k string) string { return env[k] })
	return code, out.String(), errb.String()
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestImportWritesNetscapeFileAndPrintsNamesOnly(t *testing.T) {
	fixedClock(t)
	out := filepath.Join(t.TempDir(), "cookies.txt")
	code, stdout, stderr := runImport(strings.NewReader(sampleCurl), nil, "--out", out)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	// 2026-12-07 + 30 days = 2027-01-06 00:00 UTC = 1799193600.
	want := "# Netscape HTTP Cookie File\n" +
		"# Written by alexa cookies import. This file is a whole Amazon session; keep it private.\n" +
		".amazon.com\tTRUE\t/\tTRUE\t1799193600\ta\t1\n" +
		".amazon.com\tTRUE\t/\tTRUE\t1799193600\tb\tx|y=z\n" +
		".amazon.com\tTRUE\t/\tTRUE\t1799193600\tcsrf\tabc\n" +
		".amazon.com\tTRUE\t/\tTRUE\t1799193600\td\t4\n" +
		".amazon.com\tTRUE\t/\tTRUE\t1799193600\te\t\"q\"\n" +
		".amazon.com\tTRUE\t/\tTRUE\t1799193600\tf\tit's\n"
	if got := readFile(t, out); got != want {
		t.Errorf("file =\n%s", got)
	}
	if wantOut := "Wrote 6 cookies to " + out + "\nNames: a, b, csrf, d, e, f\n"; stdout != wantOut {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestImportUsesDomainFlag(t *testing.T) {
	fixedClock(t)
	out := filepath.Join(t.TempDir(), "cookies.txt")
	code, _, stderr := runImport(strings.NewReader(`curl 'https://alexa.amazon.co.uk/' -b 'session-id=1; csrf=2'`), nil, "--out", out, "--domain", "amazon.co.uk")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := "# Netscape HTTP Cookie File\n" +
		"# Written by alexa cookies import. This file is a whole Amazon session; keep it private.\n" +
		".amazon.co.uk\tTRUE\t/\tTRUE\t1799193600\tcsrf\t2\n" +
		".amazon.co.uk\tTRUE\t/\tTRUE\t1799193600\tsession-id\t1\n"
	if got := readFile(t, out); got != want {
		t.Errorf("file =\n%s", got)
	}
}

func TestImportCSRFHeaderBecomesCookieWhenNoCSRFCookie(t *testing.T) {
	fixedClock(t)
	out := filepath.Join(t.TempDir(), "cookies.txt")
	in := `curl 'https://alexa.amazon.com/' -H 'Cookie: session-id=1' -H 'CSRF: tok123'`
	code, stdout, stderr := runImport(strings.NewReader(in), nil, "--out", out)
	if code != 0 || stdout != "Wrote 2 cookies to "+out+"\nNames: csrf, session-id\n" || stderr != "" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if got := readFile(t, out); !strings.Contains(got, "\tcsrf\ttok123\n") {
		t.Errorf("file =\n%s", got)
	}
}

func TestImportFileIs0600AndNewDirectories0700WhateverTheUmask(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")
	old := syscall.Umask(0o277)
	defer syscall.Umask(old)
	out := filepath.Join(dir, "cookies.txt")
	if code, _, stderr := runImport(strings.NewReader(sampleCurl), nil, "--out", out); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if m := mode(t, out); m != 0o600 {
		t.Errorf("file mode = %o", m)
	}
	for _, d := range []string{dir, filepath.Dir(dir)} {
		if m := mode(t, d); m != 0o700 {
			t.Errorf("%s mode = %o", d, m)
		}
	}
}

func TestImportTightensExistingLooseFileTo0600(t *testing.T) {
	out := filepath.Join(t.TempDir(), "cookies.txt")
	if err := os.WriteFile(out, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chmod(out, 0o644)
	if code, _, stderr := runImport(strings.NewReader(sampleCurl), nil, "--out", out); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if m := mode(t, out); m != 0o600 {
		t.Errorf("file mode = %o", m)
	}
	if got := readFile(t, out); strings.Contains(got, "old") {
		t.Errorf("old content kept: %q", got)
	}
}

func TestImportOutputPathOrder(t *testing.T) {
	home := t.TempDir()
	envFile := filepath.Join(t.TempDir(), "env.txt")
	flagFile := filepath.Join(t.TempDir(), "flag.txt")
	defaultFile := filepath.Join(home, ".config", "alexa-cli", "cookies.txt")

	cases := []struct {
		name string
		env  map[string]string
		args []string
		want string
	}{
		{"--out beats the environment", map[string]string{"HOME": home, "ALEXA_COOKIES_FILE": envFile}, []string{"--out", flagFile}, flagFile},
		{"environment beats the default", map[string]string{"HOME": home, "ALEXA_COOKIES_FILE": envFile}, nil, envFile},
		{"default under HOME", map[string]string{"HOME": home}, nil, defaultFile},
	}
	for _, tc := range cases {
		code, stdout, stderr := runImport(strings.NewReader(sampleCurl), tc.env, tc.args...)
		if code != 0 || !strings.HasPrefix(stdout, "Wrote 6 cookies to "+tc.want+"\n") {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", tc.name, code, stdout, stderr)
		}
		if _, err := os.Stat(tc.want); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	if m := mode(t, filepath.Dir(defaultFile)); m != 0o700 {
		t.Errorf("default directory mode = %o", m)
	}
}

func TestImportWithoutCookiesFails(t *testing.T) {
	out := filepath.Join(t.TempDir(), "cookies.txt")
	code, stdout, stderr := runImport(strings.NewReader(`curl 'https://alexa.amazon.com/' -H 'accept: */*'`), nil, "--out", out)
	if code != 1 || stdout != "" || stderr != "alexa: no cookies in the input\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("file was written: %v", err)
	}
}

func TestImportFromTerminalIsUsageError(t *testing.T) {
	// /dev/null is a character device, as a terminal is; standard library
	// Go has no portable isatty, so a character device counts as a terminal.
	tty, err := os.Open(os.DevNull)
	if err != nil {
		t.Skip(err)
	}
	defer tty.Close()
	out := filepath.Join(t.TempDir(), "cookies.txt")
	code, _, stderr := runImport(tty, nil, "--out", out)
	want := "alexa: standard input is a terminal; pipe the copied request in, for example: pbpaste | alexa cookies import\n"
	if code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

func TestImportWarnsAboutMissingSessionIDAndCSRF(t *testing.T) {
	out := filepath.Join(t.TempDir(), "cookies.txt")
	code, stdout, stderr := runImport(strings.NewReader(`curl 'https://alexa.amazon.com/' -b 'ubid-main=1'`), nil, "--out", out)
	want := "warning: no session-id cookie; Amazon will probably not accept this session\n" +
		"warning: no csrf cookie; every command except endpoints, auth status, routines list and devices list --alexa will refuse to run\n"
	if code != 0 || stdout != "Wrote 1 cookies to "+out+"\nNames: ubid-main\n" || stderr != want {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestImportRedactsImportedValuesInItsOutput(t *testing.T) {
	// A cookie value that also appears as a cookie name shows that imported
	// values are registered as secrets before the names are printed.
	secret := "Atza-IMPORTED-SECRET"
	out := filepath.Join(t.TempDir(), "cookies.txt")
	in := "curl 'https://alexa.amazon.com/' -b '" + secret + "=" + secret + "; session-id=1; csrf=2'"
	code, stdout, stderr := runImport(strings.NewReader(in), nil, "--out", out)
	if code != 0 || stdout != "Wrote 3 cookies to "+out+"\nNames: [redacted], csrf, session-id\n" || strings.Contains(stdout+stderr, secret) {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestCommandsReadDefaultCookieFile(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "alexa-cli")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "cookies.txt"), []byte(".amazon.com\tTRUE\t/\tTRUE\t0\tsession-id\tdefault-session\n"), 0o600)
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`
	var out, errb bytes.Buffer
	code := Run([]string{"--base-url", base, "endpoints"}, strings.NewReader(""), &out, &errb,
		func(k string) string { return map[string]string{"HOME": home}[k] })
	if code != 0 || out.String() != "https://na-api-alexa.amazon.com\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, out.String(), errb.String())
	}
}

func TestMissingDefaultCookieFileIsNamedInError(t *testing.T) {
	home := t.TempDir()
	f, base := newFake(t)
	var out, errb bytes.Buffer
	code := Run([]string{"--base-url", base, "session", "check"}, strings.NewReader(""), &out, &errb,
		func(k string) string { return map[string]string{"HOME": home}[k] })
	want := "alexa: no cookies: the cookie file " + filepath.Join(home, ".config", "alexa-cli", "cookies.txt") +
		" does not exist; create it with alexa cookies import, or pass --cookies FILE, set ALEXA_COOKIES_FILE, or use --cookie name=value\n"
	if code != 4 || errb.String() != want {
		t.Errorf("code=%d stderr=%q", code, errb.String())
	}
	if len(f.requests) != 0 {
		t.Errorf("sent %d requests", len(f.requests))
	}
}

func TestUnreadableDefaultCookieFileIsAnError(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "alexa-cli")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "cookies.txt"), []byte(".amazon.com\tTRUE\t/\tTRUE\tsoon\tsession-id\tx\n"), 0o600)
	_, base := newFake(t)
	var out, errb bytes.Buffer
	code := Run([]string{"--base-url", base, "--cookie", "csrf=tok", "session", "check"}, strings.NewReader(""), &out, &errb,
		func(k string) string { return map[string]string{"HOME": home}[k] })
	if code != 2 || errb.String() != "alexa: cookies file line 1: expiry is not a number\n" {
		t.Errorf("code=%d stderr=%q", code, errb.String())
	}
}
