package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

// flagSpec declares one flag. The parser, the per-command check and the
// help text all read these.
type flagSpec struct {
	Name string // without the leading --
	// Value is the placeholder shown in help, such as "FILE"; "" marks a
	// boolean flag that takes no value.
	Value string
	Help  string
	set   func(o *options, v string) error
}

func boolFlag(name, help string, set func(o *options)) flagSpec {
	return flagSpec{Name: name, Help: help, set: func(o *options, _ string) error { set(o); return nil }}
}

func valueFlag(name, value, help string, set func(o *options, v string) error) flagSpec {
	return flagSpec{Name: name, Value: value, Help: help, set: set}
}

// globalFlags apply to every command.
var globalFlags = []flagSpec{
	valueFlag("domain", "DOMAIN", "Amazon domain (default amazon.com, env ALEXA_DOMAIN)",
		func(o *options, v string) error { o.domain = v; return nil }),
	valueFlag("base-url", "URL", "override https://alexa.<domain>; must be https under <domain>, or a loopback address",
		func(o *options, v string) error { o.baseURL = v; return nil }),
	valueFlag("cookies", "FILE", "Netscape cookies.txt (default: env ALEXA_COOKIES_FILE, else ~/.config/alexa-cli/cookies.txt)",
		func(o *options, v string) error { o.cookies = v; return nil }),
	valueFlag("cookie", "name=value", "add a cookie; repeatable",
		func(o *options, v string) error { o.cookieKV = append(o.cookieKV, v); return nil }),
	valueFlag("user-agent", "UA", "override the User-Agent header",
		func(o *options, v string) error { o.userAgent = v; return nil }),
	valueFlag("timeout", "DURATION", "give up on one request attempt after this long, such as 10s or 2m (default 30s)",
		func(o *options, v string) error {
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return usagef("--timeout needs a positive duration such as 30s, not %q", v)
			}
			o.timeout = d
			return nil
		}),
	boolFlag("json", "print JSON instead of text (always valid JSON)", func(o *options) { o.json = true }),
	boolFlag("verbose", "print one timing line per request, and a total, to stderr", func(o *options) { o.verbose = true }),
	boolFlag("read-only", "refuse any command that can change the account (also env ALEXA_READ_ONLY=1)", func(o *options) { o.readOnly = true }),
	boolFlag("version", "print the version and exit", func(o *options) { o.version = true }),
}

// flagYes is added to every command with Confirm.
var flagYes = boolFlag("yes", "confirm; without it the command prints what it would do and exits 2", func(o *options) { o.yes = true })

var (
	flagAlexa    = boolFlag("alexa", "list Echo, Fire TV and other Alexa devices instead of smart-home endpoints", func(o *options) { o.alexa = true })
	flagAllowDMS = boolFlag("allow-dms", "allow a DMS-backed device (Echo, Fire TV)", func(o *options) { o.allowDMS = true })
	flagReason   = valueFlag("reason", "TEXT", "send deregistrationReason; write --reason=--text for a value starting with --",
		func(o *options, v string) error { o.reason = &v; return nil })
	flagOut = valueFlag("out", "FILE", "file to write (default: env ALEXA_COOKIES_FILE, else ~/.config/alexa-cli/cookies.txt)",
		func(o *options, v string) error { o.out = v; return nil })
)

// command is one entry in the command table.
type command struct {
	Path []string
	// Args is the argument synopsis, such as "<group> [<member>...]".
	Args    string
	Summary string
	// Long is extra text for the command's own help.
	Long     string
	Examples []string
	Min, Max int // Max -1 for no limit
	// Flags are the command's own flags; --yes is added when Confirm.
	Flags []flagSpec
	// Needs bounds the inventories the command may load.
	Needs alexa.Need
	// Writes marks a command that can change the account. It needs a csrf
	// cookie.
	Writes bool
	// GETOnly reports whether this invocation sends nothing but GET
	// requests, so it needs no csrf cookie. nil means it sends POSTs:
	// GraphQL queries are POSTs too.
	GETOnly func(o *options) bool
	// Confirm marks a destructive command: it does nothing without --yes,
	// and the client refuses its writes until it has confirmed.
	Confirm bool
	// ReadOnly marks a command allowed under --read-only.
	ReadOnly bool
	// Local commands make no request and need no cookies.
	Local bool
	Run   func(a *app, args []string) error
}

func always(*options) bool { return true }

// needsCSRF is derived: every command that writes, and every command that
// sends a POST, needs the csrf cookie.
func (c command) needsCSRF(o *options) bool {
	if c.Local {
		return false
	}
	return c.Writes || c.GETOnly == nil || !c.GETOnly(o)
}

// flags returns the command's own flags, including the derived --yes.
func (c command) flags() []flagSpec {
	fs := append([]flagSpec(nil), c.Flags...)
	if c.Confirm {
		fs = append(fs, flagYes)
	}
	return fs
}

func (c command) name() string { return strings.Join(c.Path, " ") }

// usage is the synopsis line, generated from Args and the flag specs.
func (c command) usage() string {
	var b strings.Builder
	b.WriteString(c.name())
	if c.Args != "" {
		b.WriteString(" " + c.Args)
	}
	for _, f := range c.Flags {
		if f.Value == "" {
			fmt.Fprintf(&b, " [--%s]", f.Name)
		} else {
			fmt.Fprintf(&b, " [--%s %s]", f.Name, f.Value)
		}
	}
	if c.Confirm {
		b.WriteString(" --yes")
	}
	return b.String()
}

func (c command) checkArgs(args []string) error {
	if len(args) < c.Min {
		return usagef("missing arguments")
	}
	if c.Max >= 0 && len(args) > c.Max {
		return usagef("too many arguments")
	}
	return nil
}

func (c command) takesFlag(name string) bool {
	for _, f := range c.flags() {
		if f.Name == name {
			return true
		}
	}
	return false
}

func getOnlyWithAlexa(o *options) bool { return o.alexa }

var commands []command

// flagsByName holds every flag any command declares, for the parser.
var flagsByName = map[string]flagSpec{}

func init() {
	commands = []command{
		{Path: []string{"endpoints"}, Summary: "Print the regional API host (websiteApiUrl).",
			GETOnly: always, ReadOnly: true, Run: runEndpoints},
		{Path: []string{"session", "check"}, Summary: "Check the session (GET /api/endpoints must return websiteApiUrl).",
			GETOnly: always, ReadOnly: true, Run: runSessionCheck},
		{Path: []string{"devices", "list"}, Summary: "List smart-home endpoints; --alexa lists Echo and Fire TV devices instead.",
			Long:  "The table reads a trimmed CustomerSmartHome query. --json prints Amazon's full response.",
			Flags: []flagSpec{flagAlexa}, GETOnly: getOnlyWithAlexa, ReadOnly: true, Run: runDevicesList,
			Examples: []string{"alexa devices list", "alexa devices list --alexa --json"}},
		{Path: []string{"devices", "rename"}, Args: "<device> <new-name>", Min: 2, Max: 2,
			Summary: "Rename a device. Alexa devices use the REST call; other endpoints use SetEndpointFriendlyName (experimental).",
			Needs:   alexa.NeedDevices, Writes: true, Run: runDevicesRename,
			Examples: []string{`alexa devices rename "Kitchen Echo" "Kitchen"`}},
		{Path: []string{"devices", "forget"}, Args: "<endpoint>", Min: 1, Max: 1,
			Summary: "Forget an endpoint; --allow-dms is needed for Echo and Fire TV devices.",
			Flags:   []flagSpec{flagAllowDMS}, Needs: alexa.NeedDevices, Writes: true, Confirm: true, Run: runDevicesForget},
		{Path: []string{"devices", "deregister"}, Args: "<endpoint>", Min: 1, Max: 1,
			Summary: "Deregister a device (hard to undo; not confirmed against a live account).",
			Flags:   []flagSpec{flagReason}, Needs: alexa.NeedDevices, Writes: true, Confirm: true, Run: runDevicesDeregister},
		{Path: []string{"devices", "discover"}, Summary: "Start smart-home device discovery.",
			Writes: true, Run: runDevicesDiscover},
		{Path: []string{"groups", "list"}, Summary: "List groups (rooms) with their members.",
			ReadOnly: true, Run: runGroupsList},
		{Path: []string{"groups", "create"}, Args: "<name> [<member>...]", Min: 1, Max: -1,
			Summary: "Create a group, optionally with members.",
			Needs:   alexa.NeedDevices, Writes: true, Run: runGroupsCreate,
			Examples: []string{`alexa groups create "Living Room" lamp "tv"`}},
		{Path: []string{"groups", "rename"}, Args: "<group> <new-name>", Min: 2, Max: 2,
			Summary: "Rename a group.", Needs: alexa.NeedGroups, Writes: true, Run: runGroupsRename},
		{Path: []string{"groups", "add"}, Args: "<group> <member>...", Min: 2, Max: -1,
			Summary: "Add devices to a group.", Needs: alexa.NeedGroups | alexa.NeedDevices, Writes: true, Run: runGroupsAdd,
			Examples: []string{`alexa groups add "Living Room" "Floor Lamp"`}},
		{Path: []string{"groups", "remove"}, Args: "<group> <member>...", Min: 2, Max: -1,
			Summary: "Remove devices from a group.", Needs: alexa.NeedGroups | alexa.NeedDevices, Writes: true, Run: runGroupsRemove},
		{Path: []string{"groups", "replace"}, Args: "<group> [<member>...]", Min: 1, Max: -1,
			Summary: "Set a group's members exactly; no members empties it.",
			Needs:   alexa.NeedGroups | alexa.NeedDevices, Writes: true, Confirm: true, Run: runGroupsReplace},
		{Path: []string{"groups", "delete"}, Args: "<group>", Min: 1, Max: 1,
			Summary: "Delete a group (its devices stay on the account).",
			Needs:   alexa.NeedGroups, Writes: true, Confirm: true, Run: runGroupsDelete},
		{Path: []string{"routines", "list"}, Summary: "List routines with status and trigger.",
			GETOnly: always, ReadOnly: true, Run: runRoutinesList},
		{Path: []string{"routines", "delete"}, Args: "<automationId>", Min: 1, Max: 1,
			Summary: "Delete a routine (experimental).", Writes: true, Confirm: true, Run: runRoutinesDelete},
		{Path: []string{"cookies", "import"}, Summary: "Save the cookies from a request copied as cURL (read from stdin).",
			Long:  cookiesHelp,
			Flags: []flagSpec{flagOut}, Local: true, Run: runCookiesImport,
			Examples: []string{"pbpaste | alexa cookies import"}},
		{Path: []string{"version"}, Summary: "Print the version, commit, build date, Go version and platform.",
			Local: true, ReadOnly: true, Run: runVersion},
	}
	for _, f := range globalFlags {
		flagsByName[f.Name] = f
	}
	for _, c := range commands {
		for _, f := range c.flags() {
			flagsByName[f.Name] = f
		}
	}
}

func findCommand(args []string) (command, bool) {
	for _, c := range commands {
		if len(args) >= len(c.Path) && equal(args[:len(c.Path)], c.Path) {
			return c, true
		}
	}
	return command{}, false
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

const signInHelp = `Sign in:
  1. Sign in at https://alexa.amazon.com (or https://alexa.<your domain>) in
     a browser.
  2. Open DevTools, Network tab, and reload. Right-click a request to the
     Alexa site and choose Copy as cURL (bash).
  3. macOS:  pbpaste | alexa cookies import
     Linux:  xclip -selection clipboard -o | alexa cookies import
  4. alexa session check
  No browser extension is needed. The cookie file holds your whole Amazon
  session: it is written with mode 0600; keep it out of Git. Sessions expire;
  import again when a command reports the session expired.
`

const cookiesHelp = `cookies import reads one request copied from the browser with Copy as cURL
(bash) on standard input. It takes cookies from -b/--cookie arguments and
Cookie headers, and uses a csrf header as the csrf cookie when there is no
csrf cookie. It makes no network request.

It writes a Netscape cookies.txt to --out FILE, else ALEXA_COOKIES_FILE, else
~/.config/alexa-cli/cookies.txt, creating the directory with mode 0700 and the
file with mode 0600. It prints the file, the number of cookies and their names,
never their values, and warns when session-id or csrf is missing.
`

const notesHelp = `Flags go before or after the command. A flag the command does not take is a
usage error. A value flag never takes a following --flag as its value; write
--name=--value for a value starting with --.

Names: <device>, <member> and <group> accept an id, an exact name (any
case), or a unique part of a name. A device is a smart-home endpoint, an
Alexa device (Echo, Fire TV), or both when the endpoint carries the Alexa
device's serial number; it matches its endpoint id, appliance id, serial
number, endpoint name or Alexa-device name. An exact match anywhere beats a
partial one. The destructive commands (devices forget, devices deregister,
groups replace, groups delete) accept only an exact id or an exact name (any
case) for their target, and groups replace also for its members; a partial
name is refused and the names containing it are listed.

devices forget, devices deregister, groups replace, groups delete and
routines delete do nothing without --yes and print what they would do.

Experimental: the request shape of a command marked experimental has not
been confirmed against a live account. devices deregister is hard to undo.

Commands that only GET (endpoints, session check, routines list, devices
list --alexa) work without a csrf cookie; every other command that contacts
Alexa sends a POST or PUT and needs one. Cookie values of 8 bytes or more
are redacted from all output (best effort).

--read-only, or ALEXA_READ_ONLY=1, refuses every command that can change the
account (exit 2) before any request; only endpoints, session check, devices
list, groups list, routines list and version run.

Read requests (GETs and GraphQL queries) are retried up to 3 times on HTTP
429, 502, 503 or 504 and on connection failures. Writes are never retried.

Exit codes: 0 success, 1 request or API failure, 2 usage error,
130 interrupted (Ctrl-C).
`

// flagLines renders flag help, one flag per line, wrapping long help.
func flagLines(fs []flagSpec) string {
	var b strings.Builder
	for _, f := range fs {
		head := "--" + f.Name
		if f.Value != "" {
			head += " " + f.Value
		}
		fmt.Fprintf(&b, "  %-22s %s\n", head, f.Help)
	}
	return b.String()
}

// helpText returns help for the command named by path, the command group
// named by path[0], or the top level when path is empty or unknown.
func helpText(path []string) string {
	if c, ok := findCommand(path); ok {
		return commandHelp(c)
	}
	var b strings.Builder
	group := ""
	if len(path) > 0 {
		for _, c := range commands {
			if c.Path[0] == path[0] {
				group = path[0]
				break
			}
		}
	}
	if group == "" {
		b.WriteString("alexa manages the devices, rooms (groups) and routines of an Amazon Alexa account\nthrough the Alexa web API. Unofficial: it may break when Amazon changes the API.\n\nUsage: alexa <command> [arguments] [flags]\n\nCommands:\n")
	} else {
		fmt.Fprintf(&b, "Usage: alexa %s <subcommand> [arguments] [flags]\n\nSubcommands:\n", group)
	}
	for _, c := range commands {
		if group != "" && c.Path[0] != group {
			continue
		}
		fmt.Fprintf(&b, "  alexa %-52s %s\n", c.usage(), c.Summary)
	}
	b.WriteString("\nRun alexa help <command> for a command's flags and examples.\n\n")
	switch group {
	case "":
		b.WriteString(signInHelp + "\n")
	case "cookies":
		b.WriteString(cookiesHelp + "\n" + signInHelp + "\n")
	}
	b.WriteString("Global flags:\n" + flagLines(globalFlags) + "  -h, --help             show help\n\n" + notesHelp)
	return b.String()
}

// commandHelp is one command's help, generated from its spec.
func commandHelp(c command) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Usage: alexa %s\n\n%s\n", c.usage(), c.Summary)
	if c.Long != "" {
		b.WriteString("\n" + strings.TrimRight(c.Long, "\n") + "\n")
	}
	if fs := c.flags(); len(fs) > 0 {
		b.WriteString("\nFlags:\n" + flagLines(fs))
	}
	if len(c.Examples) > 0 {
		b.WriteString("\nExamples:\n")
		for _, e := range c.Examples {
			b.WriteString("  " + e + "\n")
		}
	}
	if c.Local && c.Path[0] == "cookies" {
		b.WriteString("\n" + signInHelp)
	}
	b.WriteString("\nGlobal flags:\n" + flagLines(globalFlags) + "  -h, --help             show help\n")
	return b.String()
}
