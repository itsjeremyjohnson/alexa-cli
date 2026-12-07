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
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

// Exit codes.
const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
	// exitInterrupted follows the shell convention for SIGINT (128+2).
	exitInterrupted = 130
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
	timeout   time.Duration
	json      bool
	verbose   bool
	readOnly  bool
	version   bool
	yes       bool
	alexa     bool
	allowDMS  bool
	reason    *string // nil unless --reason was given
	out       string  // cookies import: output file
	help      bool
	args      []string
	// seen lists the flags given, in order, for the per-command check.
	seen []string
}

// parseArgs accepts flags anywhere on the command line, so global flags can
// come before or after the subcommand. "--" ends flag parsing. Any flag a
// command declares is parsed here; whether the chosen command takes it is
// checked once the command is known.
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
		f, ok := flagsByName[name]
		if !ok {
			return o, usagef("unknown flag --%s", name)
		}
		o.seen = append(o.seen, name)
		if f.Value == "" {
			if hasVal {
				return o, usagef("flag --%s takes no value", name)
			}
		} else if !hasVal {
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
		if err := f.set(o, val); err != nil {
			return o, err
		}
	}
	return o, nil
}

// checkFlags refuses a flag the command does not take.
func checkFlags(o *options, cmd command) error {
	for _, name := range o.seen {
		if !isGlobalFlag(name) && !cmd.takesFlag(name) {
			return usagef("flag --%s does not apply to %s; see alexa help %s", name, cmd.name(), cmd.name())
		}
	}
	return nil
}

func isGlobalFlag(name string) bool {
	for _, f := range globalFlags {
		if f.Name == name {
			return true
		}
	}
	return false
}

// readOnlyEnv reports whether ALEXA_READ_ONLY turns on read-only mode.
func readOnlyEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0", "false", "no":
		return false
	}
	return true
}

// app holds what a command needs while running.
type app struct {
	opts    *options
	cmd     command
	secrets *secrets
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
	getenv  func(string) string
	client  *alexa.Client // nil for local commands
	loader  *alexa.Loader // nil for local commands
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

// load returns the inventories in need, fetched concurrently and at most
// once per run. need must be within the command's declared Needs.
func (a *app) load(need alexa.Need) (*alexa.Home, error) {
	if extra := need &^ a.cmd.Needs; extra != 0 {
		panic(fmt.Sprintf("command %s loads inventory %b it does not declare", a.cmd.name(), extra))
	}
	if need == 0 {
		return &alexa.Home{}, nil
	}
	return a.loader.Load(a.ctx, need)
}

// Run executes the command line argv and returns the process exit code.
// getenv supplies ALEXA_DOMAIN, ALEXA_COOKIES_FILE, ALEXA_READ_ONLY and HOME
// (for the default cookie file); stdin is read only by cookies import.
// SIGINT and SIGTERM cancel the requests in flight; the exit code is then
// 130.
//
// Everything written to stdout and stderr passes through a redactor that
// replaces the value of every cookie being sent (8 bytes or longer) with
// "[redacted]".
func Run(argv []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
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
	if opts.version && !opts.help {
		a := &app{opts: opts, secrets: sec, stdout: stdout, stderr: stderr, getenv: getenv, ctx: ctx}
		return report(stderr, runVersion(a, nil))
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
	if err := checkFlags(opts, cmd); err != nil {
		return report(stderr, err)
	}
	args := opts.args[len(cmd.Path):]
	if err := cmd.checkArgs(args); err != nil {
		fmt.Fprintf(stderr, "alexa: %v\nusage: alexa %s\n", err, cmd.usage())
		return exitUsage
	}
	readOnly := opts.readOnly || readOnlyEnv(getenv("ALEXA_READ_ONLY"))
	if readOnly && !cmd.ReadOnly {
		return report(stderr, usagef("read-only mode (--read-only or ALEXA_READ_ONLY): refusing %s, which can change the account", cmd.name()))
	}

	if cmd.Local {
		a := &app{opts: opts, cmd: cmd, secrets: sec, stdin: stdin, stdout: stdout, stderr: stderr, getenv: getenv, ctx: ctx}
		return report(stderr, cmd.Run(a, args))
	}
	client, err := newClient(opts, readOnly, stderr, getenv)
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
	if cmd.Confirm {
		client.HoldWrites()
	}
	a := &app{opts: opts, cmd: cmd, secrets: sec, stdin: stdin, stdout: stdout, stderr: stderr, getenv: getenv,
		client: client, loader: alexa.NewLoader(client), ctx: ctx}
	start := time.Now()
	err = cmd.Run(a, args)
	if opts.verbose {
		fmt.Fprintf(stderr, "total wall=%dms requests=%d\n", time.Since(start).Milliseconds(), client.Requests())
	}
	var ie *alexa.InterruptedError
	if errors.As(err, &ie) && ie.Write {
		fmt.Fprintf(stderr, "alexa: interrupted during %s %s; the change may or may not have reached Amazon; run alexa %s list to check\n",
			ie.Method, ie.Path, cmd.Path[0])
		return exitInterrupted
	}
	return report(stderr, err)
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
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(stderr, "alexa: interrupted")
		return exitInterrupted
	}
	fmt.Fprintf(stderr, "alexa: %v\n", err)
	var (
		ue *usageError
		re *alexa.ResolveError
		ro *alexa.ReadOnlyError
	)
	if errors.As(err, &ue) || errors.As(err, &re) || errors.As(err, &ro) {
		return exitUsage
	}
	return exitFail
}

func newClient(o *options, readOnly bool, stderr io.Writer, getenv func(string) string) (*alexa.Client, error) {
	cfg := alexa.Config{Domain: o.domain, BaseURL: o.baseURL, UserAgent: o.userAgent, Timeout: o.timeout, ReadOnly: readOnly}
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
