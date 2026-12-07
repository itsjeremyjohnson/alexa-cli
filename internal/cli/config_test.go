package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// profileHome is a HOME whose config names two profiles. Every cookie file
// it mentions exists and holds cookies for each domain used below.
func profileHome(t *testing.T, config string) (home string, file func(name string) string) {
	t.Helper()
	home = t.TempDir()
	dir := filepath.Join(home, ".config", "alexa-cli")
	os.MkdirAll(dir, 0o700)
	if config != "" {
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var lines string
	for _, d := range []string{"amazon.com", "amazon.co.uk", "amazon.de"} {
		lines += "." + d + "\tTRUE\t/\tTRUE\t0\tcsrf\ttok\n"
	}
	file = func(name string) string {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err != nil {
			os.WriteFile(p, []byte(lines), 0o600)
		}
		return p
	}
	for _, n := range []string{"cookies.txt", "cookies-home.txt", "uk.txt", "env.txt", "flag.txt"} {
		file(n)
	}
	return home, file
}

const twoProfiles = `{"default":"home","profiles":{
  "home":{"domain":"amazon.de"},
  "uk":{"domain":"amazon.co.uk","cookies":"uk.txt"}},
  "routines":{"bedtime":[{"say":"good night"}]}}`

func TestProfilePrecedenceIsFlagThenEnvThenProfileThenDefault(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`
	for _, tc := range []struct {
		name   string
		config string
		env    map[string]string
		flags  []string
		// want is profile, domain and cookie file (relative to the config
		// directory) as auth status reports them.
		profile, domain, cookies string
	}{
		{"no config is today's behavior", "", nil, nil, "null", "amazon.com", "cookies.txt"},
		{"config default profile", twoProfiles, nil, nil, `"home"`, "amazon.de", "cookies-home.txt"},
		{"ALEXA_PROFILE beats the default", twoProfiles, map[string]string{"ALEXA_PROFILE": "uk"}, nil, `"uk"`, "amazon.co.uk", "uk.txt"},
		{"--profile beats ALEXA_PROFILE", twoProfiles, map[string]string{"ALEXA_PROFILE": "uk"}, []string{"--profile", "home"}, `"home"`, "amazon.de", "cookies-home.txt"},
		{"ALEXA_DOMAIN beats the profile", twoProfiles, map[string]string{"ALEXA_DOMAIN": "amazon.com"}, nil, `"home"`, "amazon.com", "cookies-home.txt"},
		{"--domain beats ALEXA_DOMAIN", twoProfiles, map[string]string{"ALEXA_DOMAIN": "amazon.com"}, []string{"--domain", "amazon.co.uk"}, `"home"`, "amazon.co.uk", "cookies-home.txt"},
		{"ALEXA_COOKIES_FILE beats the profile", twoProfiles, map[string]string{"ALEXA_PROFILE": "uk", "ALEXA_COOKIES_FILE": "env.txt"}, nil, `"uk"`, "amazon.co.uk", "env.txt"},
		{"--cookies beats ALEXA_COOKIES_FILE", twoProfiles, map[string]string{"ALEXA_COOKIES_FILE": "env.txt"}, []string{"--cookies", "flag.txt"}, `"home"`, "amazon.de", "flag.txt"},
	} {
		home, file := profileHome(t, tc.config)
		env := map[string]string{"HOME": home}
		for k, v := range tc.env {
			if k == "ALEXA_COOKIES_FILE" {
				v = file(v)
			}
			env[k] = v
		}
		flags := append([]string(nil), tc.flags...)
		for i, f := range flags {
			if i > 0 && flags[i-1] == "--cookies" {
				flags[i] = file(f)
			}
		}
		var out, errb bytes.Buffer
		argv := append([]string{"--base-url", base, "auth", "status", "-o", "jsonl", "--fields", "profile,domain,cookie_file"}, flags...)
		code := Run(argv, strings.NewReader(""), &out, &errb, func(k string) string { return env[k] })
		want := `{"profile":` + tc.profile + `,"domain":"` + tc.domain + `","cookie_file":"` + file(tc.cookies) + `"}` + "\n"
		if code != 0 || out.String() != want {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", tc.name, code, out.String(), errb.String())
		}
	}
}

func TestUnknownProfileIsAUsageError(t *testing.T) {
	home, _ := profileHome(t, twoProfiles)
	var out, errb bytes.Buffer
	code := Run([]string{"--profile", "work", "endpoints"}, strings.NewReader(""), &out, &errb,
		func(k string) string { return map[string]string{"HOME": home}[k] })
	want := "alexa: profile \"work\" (from --profile) is not in " + filepath.Join(home, ".config", "alexa-cli", "config.json") + "; its profiles are home, uk\n"
	if code != 2 || errb.String() != want {
		t.Errorf("code=%d stderr=%q", code, errb.String())
	}
}

func TestCookiesImportWritesTheProfilesFile(t *testing.T) {
	fixedClock(t)
	home, _ := profileHome(t, twoProfiles)
	env := map[string]string{"HOME": home}
	code, stdout, stderr := runImport(strings.NewReader(sampleCurl), env, "--profile", "uk")
	path := filepath.Join(home, ".config", "alexa-cli", "uk.txt")
	if code != 0 || stdout != "Wrote 6 cookies to "+path+"\nNames: a, b, csrf, d, e, f\nProfile: uk (amazon.co.uk)\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if got := readFile(t, path); !strings.Contains(got, ".amazon.co.uk\tTRUE\t/\tTRUE\t1799193600\tcsrf\tabc\n") {
		t.Errorf("file =\n%s", got)
	}
}
