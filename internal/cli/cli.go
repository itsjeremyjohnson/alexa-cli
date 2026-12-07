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

// Exit codes. They follow gh's numbering where they overlap.
const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
	// exitRefused: a destructive command without --yes, or a declined
	// confirmation.
	exitRefused = 3
	// exitAuth: the session expired, or cookies or csrf are missing.
	exitAuth = 4
	// exitInterrupted follows the shell convention for SIGINT (128+2).
	exitInterrupted = 130
)

// usageError marks a mistake in how the tool was called. It exits 2.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error { return &usageError{fmt.Sprintf(format, a...)} }

// unknownFlagError is a flag no command declares. Run reports it with a
// suggestion once the command is known.
type unknownFlagError struct{ name string }

func (e *unknownFlagError) Error() string { return "unknown flag --" + e.name }

type options struct {
	profile   string
	domain    string
	baseURL   string
	cookies   string
	cookieKV  []string
	userAgent string
	timeout   time.Duration
	json      bool
	output    string // -o; "" means table unless --json
	fields    []string
	raw       bool
	refresh   bool
	verbose   bool
	readOnly  bool
	version   bool
	yes       bool
	dryRun    bool
	alexa     bool
	allowDMS  bool
	all       bool
	category  string
	group     string
	name      string
	offline   bool
	notifType string  // notifications list --type
	device    string  // notifications list --device
	file      string  // batch -f
	reason    *string // nil unless --reason was given
	out       string  // cookies import: output file
	// Wave 4 control and voice flags.
	brightness *int     // light --brightness
	color      string   // light --color
	kelvin     *int     // light --kelvin
	verify     bool     // on, off, light --verify
	on         string   // do, routines run, skills open --on
	to         []string // announce --to
	ssml       bool     // announce --ssml
	volume     *int     // speak, announce --volume
	voice      bool     // skills open --voice
	help       bool
	args       []string
	// seen lists the flags given, in order, for the per-command check.
	seen []string
}

// parseArgs accepts flags anywhere on the command line, so global flags can
// come before or after the subcommand. "--" ends flag parsing. Any flag a
// command declares is parsed here; whether the chosen command takes it is
// checked once the command is known. A one-letter alias such as -o takes
// its value from the next argument or after "=". The first unknown flag is
// returned as an *unknownFlagError after the rest is parsed, so the
// command it was meant for is known.
func parseArgs(argv []string) (*options, error) {
	o := &options{}
	var unknown error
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
		var name, val string
		var hasVal bool
		switch {
		case strings.HasPrefix(a, "--") && len(a) > 2:
			name, val, hasVal = strings.Cut(a[2:], "=")
		case len(a) >= 2 && a[0] == '-' && shortFlags[a[1:2]] != "":
			name = shortFlags[a[1:2]]
			if rest := a[2:]; rest != "" {
				val, hasVal = strings.TrimPrefix(rest, "="), true
			}
		default:
			o.args = append(o.args, a)
			continue
		}
		f, ok := flagsByName[name]
		if !ok {
			if unknown == nil {
				unknown = &unknownFlagError{name}
			}
			continue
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
	return o, unknown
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
	opts     *options
	cmd      command
	settings settings
	secrets  *secrets
	stdin    io.Reader
	stdout   io.Writer
	stderr   io.Writer
	getenv   func(string) string
	// ttyIn, ttyOut and ttyErr report whether the original streams are
	// terminals.
	ttyIn, ttyOut, ttyErr bool
	client                *alexa.Client // nil for local commands
	loader                *alexa.Loader // nil for local commands
	// cookieFile is the cookie file read, "" when none was; cookieMod is
	// its modification time.
	cookieFile string
	cookieMod  time.Time
	ctx        context.Context
}

func (a *app) checkNeed(need alexa.Need) {
	if extra := need &^ a.cmd.Needs; extra != 0 {
		panic(fmt.Sprintf("command %s loads inventory %b it does not declare", a.cmd.name(), extra))
	}
}

// load returns the inventories in need, through the cache, fetched
// concurrently and at most once per run. need must be within the
// command's declared Needs.
func (a *app) load(need alexa.Need) (*alexa.Home, error) {
	a.checkNeed(need)
	if need == 0 {
		return &alexa.Home{}, nil
	}
	return a.loader.Load(a.ctx, need)
}

// refresh fetches the inventories in need from Amazon and updates the cache.
func (a *app) refresh(need alexa.Need) (*alexa.Home, error) {
	a.checkNeed(need)
	if need == 0 {
		return &alexa.Home{}, nil
	}
	return a.loader.Refresh(a.ctx, need)
}

// Run executes the command line argv and returns the process exit code.
// getenv supplies ALEXA_PROFILE, ALEXA_DOMAIN, ALEXA_COOKIES_FILE,
// ALEXA_READ_ONLY, ALEXA_CACHE, XDG_CACHE_HOME, COLUMNS, NO_COLOR and HOME;
// stdin is read by cookies import and by confirmation prompts. SIGINT and
// SIGTERM cancel the requests in flight; the exit code is then 130.
//
// Everything written to stdout and stderr passes through a redactor that
// replaces the value of every cookie being sent (8 bytes or longer) with
// "[redacted]".
func Run(argv []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ttyOut, ttyErr := isTerminal(stdout), isTerminal(stderr)
	sec := &secrets{}
	rout := &redactWriter{out: stdout, secrets: sec}
	rerr := &redactWriter{out: stderr, secrets: sec}
	defer rerr.Flush()
	defer rout.Flush()
	stdout, stderr = rout, rerr

	// Completion words are not a command line: they hold partial flags.
	if len(argv) > 0 && argv[0] == "__complete" {
		a := &app{opts: &options{}, stdout: stdout, stderr: stderr, getenv: getenv, secrets: sec, ctx: ctx}
		runComplete(a, argv[1:])
		return exitOK
	}

	opts, err := parseArgs(argv)
	if opts != nil {
		sec.set(earlySecrets(opts, getenv))
	}
	var uf *unknownFlagError
	if errors.As(err, &uf) {
		unknownFlag(stderr, uf.name, opts.args)
		return exitUsage
	}
	if err != nil {
		fmt.Fprintf(stderr, "alexa: %v\n", err)
		return exitUsage
	}
	a := &app{opts: opts, secrets: sec, stdin: stdin, stdout: stdout, stderr: stderr, getenv: getenv,
		ttyIn: isTerminal(stdin), ttyOut: ttyOut, ttyErr: ttyErr, ctx: ctx}
	if opts.version && !opts.help {
		a.cmd, _ = findCommand([]string{"version"})
		return a.finish(runVersion(a, nil))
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
	if !ok || cmd.Hidden {
		unknownCommand(stderr, opts.args)
		return exitUsage
	}
	a.cmd = cmd
	if err := checkFlags(opts, cmd); err != nil {
		return report(stderr, err)
	}
	if err := checkOutputFlags(opts); err != nil {
		return report(stderr, err)
	}
	args := opts.args[len(cmd.Path):]
	if err := cmd.checkArgs(args); err != nil {
		fmt.Fprintf(stderr, "alexa: %v\nusage: alexa %s\n", err, cmd.usage())
		return exitUsage
	}
	readOnly := opts.readOnly || readOnlyEnv(getenv("ALEXA_READ_ONLY"))
	// A dry run holds every write, so read-only mode allows it; the client
	// refuses writes in read-only mode as well.
	if readOnly && !cmd.ReadOnly && !opts.dryRun {
		return report(stderr, usagef("read-only mode (--read-only or ALEXA_READ_ONLY): refusing %s, which can change the account", cmd.name()))
	}
	if a.settings, err = resolveSettings(opts, getenv); err != nil {
		return report(stderr, err)
	}
	if cmd.Local {
		return a.finish(cmd.Run(a, args))
	}
	client, err := a.newClient(readOnly)
	if err != nil {
		return a.report(err)
	}
	sec.set(append(earlySecrets(opts, getenv), client.SecretValues()...))
	if !client.HasCookies() {
		return a.report(&authError{fmt.Sprintf("no usable cookies: every cookie was expired or for a domain other than %s. Sign in again:\n%s",
			client.Domain(), signInSteps(client.Domain(), a.settings))})
	}
	if cmd.needsCSRF(opts) && !client.HasCSRF() {
		return a.report(&authError{fmt.Sprintf("this command sends a POST or PUT to Alexa and needs a csrf cookie. Sign in again, copying a request from the Alexa site:\n%s",
			signInSteps(client.Domain(), a.settings))})
	}
	if cmd.Confirm || opts.dryRun {
		client.HoldWrites()
	}
	a.client = client
	cfg := alexa.LoaderConfig{TTL: cacheTTL, Now: now, ReadCache: !opts.refresh && !cmd.Confirm}
	if path := cachePath(getenv, a.settings, opts.baseURL); path != "" && a.cookieFile != "" {
		cfg.Cache = fileCache{path}
	}
	a.loader = alexa.NewLoader(client, cfg)
	a.warnExpiry()
	start := time.Now()
	res, err := cmd.Run(a, args)
	code := a.finish(res, err)
	if opts.verbose {
		fmt.Fprintf(stderr, "total wall=%dms requests=%d\n", time.Since(start).Milliseconds(), client.Requests())
	}
	return code
}

// finish renders a command's result, then reports its error. A result that
// comes with an error, such as auth status reporting a failed check, is
// printed first.
func (a *app) finish(res *result, err error) int {
	if res != nil {
		if rerr := a.render(res); rerr != nil && err == nil {
			err = rerr
		}
	}
	return a.report(err)
}

// report prints err and returns its exit code. An interrupted write also
// says the change may or may not have reached Amazon.
func (a *app) report(err error) int {
	var ie *alexa.InterruptedError
	if errors.As(err, &ie) && ie.Write {
		check := ""
		if c := checkCommand(a.cmd); c != "" {
			check = "; run " + c + " to check"
		}
		fmt.Fprintf(a.stderr, "alexa: interrupted during %s %s; the change may or may not have reached Amazon%s\n",
			ie.Method, ie.Path, check)
		return exitInterrupted
	}
	var se *alexa.ErrSessionExpired
	if errors.As(err, &se) {
		fmt.Fprintf(a.stderr, "alexa: session expired or invalid (Amazon answered with a redirect or HTTP 401). To sign in again:\n%s\n",
			signInSteps(se.Domain, a.settings))
		return exitAuth
	}
	return report(a.stderr, err)
}

// checkCommand is the read command that shows whether an interrupted
// write of cmd took effect, or "" when none does (a voice command).
func checkCommand(cmd command) string {
	switch cmd.Path[0] {
	case "devices", "groups":
		return "alexa " + cmd.Path[0] + " list"
	case "routines":
		if cmd.name() == "routines delete" {
			return "alexa routines list"
		}
	case "batch", "run":
		return "alexa devices list, alexa groups list, alexa state and alexa dnd status"
	case "on", "off", "light":
		return "alexa state"
	case "dnd":
		return "alexa dnd status"
	case "volume":
		return "alexa devices status"
	}
	return ""
}

// signInSteps are the exact steps to import a new session, without a
// final newline.
func signInSteps(domain string, s settings) string {
	return fmt.Sprintf(`  1. Sign in at https://alexa.%s in a browser.
  2. Open DevTools, Network tab, and reload. Right-click a request to the
     Alexa site and choose Copy as cURL (bash).
  3. pbpaste | alexa cookies import%s   (Linux: xclip -selection clipboard -o | ...)
  4. alexa auth status%s`, domain, s.profileFlag(), s.profileFlag())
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
	st, _ := resolveSettings(o, getenv)
	if path := st.cookiesPath; path != "" {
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

// wrappedUsage is a usage error that keeps its cause for errors.Is.
type wrappedUsage struct {
	usageError
	cause error
}

func (e *wrappedUsage) Unwrap() []error { return []error{&e.usageError, e.cause} }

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
		rf *refusedError
		ae *authError
		se *alexa.ErrSessionExpired
	)
	switch {
	case errors.As(err, &rf):
		return exitRefused
	case errors.As(err, &ae), errors.As(err, &se):
		return exitAuth
	case errors.As(err, &ue), errors.As(err, &re), errors.As(err, &ro):
		return exitUsage
	}
	return exitFail
}

// newClient builds the client from the settings, the cookie file and
// --cookie values. It warns when the cookie file is readable by other
// users.
func (a *app) newClient(readOnly bool) (*alexa.Client, error) {
	o := a.opts
	cfg := alexa.Config{Domain: a.settings.domain, BaseURL: o.baseURL, UserAgent: o.userAgent, Timeout: o.timeout,
		ReadOnly: readOnly, Now: now}
	if cfg.BaseURL != "" {
		if err := checkBaseURL(cfg.BaseURL, cfg.Domain); err != nil {
			return nil, err
		}
	}
	if o.verbose {
		cfg.Verbose = a.stderr
	}
	// A missing default or profile file is not an error by itself: --cookie
	// values may be enough. Any other problem with a chosen file is.
	path := a.settings.cookiesPath
	missingDefault := false
	if path != "" {
		f, err := os.Open(path)
		switch {
		case a.settings.cookiesDefault && errors.Is(err, os.ErrNotExist):
			missingDefault = true
		case err != nil:
			return nil, &wrappedUsage{usageError{fmt.Sprintf("cannot open cookies file: %v", err)}, err}
		default:
			defer f.Close()
			cs, err := alexa.ParseCookieFile(f)
			if err != nil {
				return nil, usagef("%v", err)
			}
			cfg.FileCookies = cs
			a.cookieFile = path
			if st, err := f.Stat(); err == nil {
				a.cookieMod = st.ModTime()
				cookieFileMode(path, st, func(msg string) { fmt.Fprintln(a.stderr, msg) })
			}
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
			return nil, &authError{fmt.Sprintf("no cookies: the cookie file %s does not exist; create it with alexa cookies import%s, or pass --cookies FILE, set ALEXA_COOKIES_FILE, or use --cookie name=value",
				path, a.settings.profileFlag())}
		}
		return nil, &authError{"no cookies: pass --cookies FILE, set ALEXA_COOKIES_FILE, or use --cookie name=value"}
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
