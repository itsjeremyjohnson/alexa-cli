// Package cli implements the alexa command line: flag parsing, name
// resolution, safety prompts and output.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

// Exit codes.
const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

// usageError marks a mistake in how the tool was called, including a missing
// --yes. It exits 2.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error { return &usageError{fmt.Sprintf(format, a...)} }

type options struct {
	domain    string
	baseURL   string
	cookies   string
	cookieKV  []string
	userAgent string
	json      bool
	verbose   bool
	yes       bool
	alexa     bool
	allowDMS  bool
	reason    *string // nil unless --reason was given
	out       string  // cookies import: output file
	help      bool
	args      []string
}

var valueFlags = map[string]bool{"domain": true, "base-url": true, "cookies": true, "cookie": true, "user-agent": true, "reason": true, "out": true}

// parseArgs accepts flags anywhere on the command line, so global flags can
// come before or after the subcommand. "--" ends flag parsing.
func parseArgs(argv []string) (*options, error) {
	o := &options{}
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if a == "--" {
			o.args = append(o.args, argv[i+1:]...)
			break
		}
		if a == "-h" || a == "--help" {
			o.help = true
			continue
		}
		if !strings.HasPrefix(a, "--") || len(a) == 2 {
			o.args = append(o.args, a)
			continue
		}
		name, val, hasVal := strings.Cut(a[2:], "=")
		if valueFlags[name] {
			if !hasVal {
				// "--" always ends flag parsing and is never a flag value;
				// use --name=-- to pass it literally.
				if i+1 >= len(argv) || argv[i+1] == "--" {
					return o, usagef("flag --%s needs a value", name)
				}
				// A following flag is a forgotten value, not the value: taking
				// it would also drop that flag, such as --yes.
				if next := argv[i+1]; strings.HasPrefix(next, "--") {
					return o, usagef("flag --%s needs a value; to pass a value starting with --, write --%s=VALUE", name, name)
				}
				i++
				val = argv[i]
			}
			switch name {
			case "domain":
				o.domain = val
			case "base-url":
				o.baseURL = val
			case "cookies":
				o.cookies = val
			case "cookie":
				o.cookieKV = append(o.cookieKV, val)
			case "user-agent":
				o.userAgent = val
			case "reason":
				o.reason = &val
			case "out":
				o.out = val
			}
			continue
		}
		if hasVal {
			return o, usagef("flag --%s takes no value", name)
		}
		switch name {
		case "json":
			o.json = true
		case "verbose":
			o.verbose = true
		case "yes":
			o.yes = true
		case "alexa":
			o.alexa = true
		case "allow-dms":
			o.allowDMS = true
		default:
			return o, usagef("unknown flag --%s", name)
		}
	}
	return o, nil
}

// app holds what a command needs while running.
type app struct {
	opts    *options
	secrets *secrets
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
	getenv  func(string) string
	client  *alexa.Client // nil for local commands
	ctx     context.Context
}

// info is where progress and target lines go: stdout normally, stderr with
// --json so stdout stays valid JSON.
func (a *app) info() io.Writer {
	if a.opts.json {
		return a.stderr
	}
	return a.stdout
}

// Run executes the command line argv and returns the process exit code.
// getenv supplies ALEXA_DOMAIN, ALEXA_COOKIES_FILE and HOME (for the default
// cookie file); stdin is read only by cookies import.
//
// Everything written to stdout and stderr passes through a redactor that
// replaces the value of every cookie being sent (8 bytes or longer) with
// "[redacted]".
func Run(argv []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	sec := &secrets{}
	rout := &redactWriter{out: stdout, secrets: sec}
	rerr := &redactWriter{out: stderr, secrets: sec}
	defer rerr.Flush()
	defer rout.Flush()
	stdout, stderr = rout, rerr

	opts, err := parseArgs(argv)
	if opts != nil {
		sec.set(earlySecrets(opts, getenv))
	}
	if err != nil {
		fmt.Fprintf(stderr, "alexa: %v\n", err)
		return exitUsage
	}
	cmd, ok := findCommand(opts.args)
	if opts.help || len(opts.args) == 0 || (opts.args[0] == "help") {
		path := opts.args
		if len(path) > 0 && path[0] == "help" {
			path = path[1:]
		}
		w, code := stdout, exitOK
		if !opts.help && len(opts.args) == 0 {
			w, code = stderr, exitUsage
		}
		fmt.Fprint(w, helpText(path))
		return code
	}
	if !ok {
		fmt.Fprintf(stderr, "alexa: unknown command %q\n\n%s", strings.Join(opts.args, " "), helpText(opts.args[:1]))
		return exitUsage
	}
	args := opts.args[len(cmd.path):]
	if err := cmd.checkArgs(args); err != nil {
		fmt.Fprintf(stderr, "alexa: %v\nusage: alexa %s\n", err, cmd.usage)
		return exitUsage
	}

	if cmd.local {
		a := &app{opts: opts, secrets: sec, stdin: stdin, stdout: stdout, stderr: stderr, getenv: getenv, ctx: context.Background()}
		return report(stderr, cmd.run(a, args))
	}
	client, err := newClient(opts, stderr, getenv)
	if err != nil {
		return report(stderr, err)
	}
	sec.set(append(earlySecrets(opts, getenv), client.SecretValues()...))
	if !client.HasCookies() {
		return report(stderr, usagef("no usable cookies: every cookie was expired or for a domain other than %s; sign in at https://alexa.%s in a browser and run alexa cookies import again",
			client.Domain(), client.Domain()))
	}
	if cmd.needsCSRF(opts) && !client.HasCSRF() {
		return report(stderr, usagef("this command sends a POST or PUT to Alexa and needs a csrf cookie; sign in at https://alexa.%s in a browser and run alexa cookies import again with a request copied from that site",
			client.Domain()))
	}
	a := &app{opts: opts, secrets: sec, stdin: stdin, stdout: stdout, stderr: stderr, getenv: getenv, client: client, ctx: context.Background()}
	return report(stderr, cmd.run(a, args))
}

// earlySecrets collects every cookie value known from the command line and
// the cookies file, before anything is printed. Read errors are ignored here;
// newClient reports them.
func earlySecrets(o *options, getenv func(string) string) []string {
	var vals []string
	for _, kv := range o.cookieKV {
		if _, v, ok := strings.Cut(kv, "="); ok {
			vals = append(vals, v)
		}
	}
	if path, _ := cookiesPath(o, getenv); path != "" {
		if f, err := os.Open(path); err == nil {
			cs, _ := alexa.ParseCookieFile(f)
			f.Close()
			for _, c := range cs {
				vals = append(vals, c.Value)
			}
		}
	}
	return vals
}

func readCookieFile(path string) ([]alexa.Cookie, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, &wrappedUsage{usageError{fmt.Sprintf("cannot open cookies file: %v", err)}, err}
	}
	defer f.Close()
	cs, err := alexa.ParseCookieFile(f)
	if err != nil {
		return nil, usagef("%v", err)
	}
	return cs, nil
}

// wrappedUsage is a usage error that keeps its cause for errors.Is.
type wrappedUsage struct {
	usageError
	cause error
}

func (e *wrappedUsage) Unwrap() []error { return []error{&e.usageError, e.cause} }

// cookiesPath picks the cookie file: --cookies, else ALEXA_COOKIES_FILE, else
// the default ~/.config/alexa-cli/cookies.txt (isDefault true). It returns ""
// when there is none, which only happens when HOME is unset.
func cookiesPath(o *options, getenv func(string) string) (path string, isDefault bool) {
	if o.cookies != "" {
		return o.cookies, false
	}
	if p := getenv("ALEXA_COOKIES_FILE"); p != "" {
		return p, false
	}
	p := defaultCookiesPath(getenv)
	return p, p != ""
}

func report(stderr io.Writer, err error) int {
	if err == nil {
		return exitOK
	}
	fmt.Fprintf(stderr, "alexa: %v\n", err)
	var ue *usageError
	if errors.As(err, &ue) {
		return exitUsage
	}
	return exitFail
}

func newClient(o *options, stderr io.Writer, getenv func(string) string) (*alexa.Client, error) {
	cfg := alexa.Config{Domain: o.domain, BaseURL: o.baseURL, UserAgent: o.userAgent}
	if cfg.Domain == "" {
		cfg.Domain = getenv("ALEXA_DOMAIN")
	}
	if cfg.BaseURL != "" {
		domain := cfg.Domain
		if domain == "" {
			domain = "amazon.com"
		}
		if err := checkBaseURL(cfg.BaseURL, domain); err != nil {
			return nil, err
		}
	}
	if o.verbose {
		cfg.Verbose = stderr
	}
	// A missing default file is not an error by itself: --cookie values may
	// be enough. Any other problem with a chosen file is.
	path, isDefault := cookiesPath(o, getenv)
	missingDefault := false
	if path != "" {
		cs, err := readCookieFile(path)
		switch {
		case isDefault && errors.Is(err, os.ErrNotExist):
			missingDefault = true
		case err != nil:
			return nil, err
		default:
			cfg.FileCookies = cs
		}
	}
	for _, kv := range o.cookieKV {
		name, val, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			return nil, usagef("--cookie expects name=value")
		}
		cfg.ExtraCookies = append(cfg.ExtraCookies, alexa.Cookie{Name: name, Value: val})
	}
	if len(cfg.FileCookies) == 0 && len(cfg.ExtraCookies) == 0 {
		if missingDefault {
			return nil, usagef("no cookies: the default cookie file %s does not exist; create it with alexa cookies import, or pass --cookies FILE, set ALEXA_COOKIES_FILE, or use --cookie name=value", path)
		}
		return nil, usagef("no cookies: pass --cookies FILE, set ALEXA_COOKIES_FILE, or use --cookie name=value")
	}
	return alexa.NewClient(cfg), nil
}

// checkBaseURL refuses a --base-url that would send the Amazon cookies
// somewhere other than the Amazon domain or this machine. Loopback hosts may
// use http, for a local test server or proxy; any other host needs https.
func checkBaseURL(raw, domain string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return usagef("--base-url must be an http or https URL")
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || isLoopbackIP(host) {
		return nil
	}
	if u.Scheme != "https" {
		return usagef("--base-url must use https unless the host is a loopback address")
	}
	domain = strings.ToLower(strings.Trim(domain, "."))
	if host != domain && !strings.HasSuffix(host, "."+domain) {
		return usagef("--base-url host %s is not alexa.%s, a subdomain of %s, or a loopback address; your Amazon cookies would be sent to it",
			host, domain, domain)
	}
	return nil
}

func isLoopbackIP(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
