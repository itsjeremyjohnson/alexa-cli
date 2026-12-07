package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

// flagSpec declares one flag. The parser, the per-command check, the help
// text and shell completion all read these.
type flagSpec struct {
	Name string // without the leading --
	// Short is a one-letter alias used with a single dash, such as "o".
	Short string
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

// outputFormats are the values -o takes.
var outputFormats = []string{"table", "wide", "json", "jsonl", "tsv", "ids"}

// globalFlags apply to every command.
var globalFlags = []flagSpec{
	valueFlag("profile", "NAME", "use this profile from ~/.config/alexa-cli/config.json (env ALEXA_PROFILE)",
		func(o *options, v string) error { o.profile = v; return nil }),
	valueFlag("domain", "DOMAIN", "Amazon domain (default amazon.com, env ALEXA_DOMAIN)",
		func(o *options, v string) error { o.domain = v; return nil }),
	valueFlag("base-url", "URL", "override https://alexa.<domain>; must be https under <domain>, or a loopback address",
		func(o *options, v string) error { o.baseURL = v; return nil }),
	valueFlag("cookies", "FILE", "Netscape cookies.txt (default: env ALEXA_COOKIES_FILE, the profile's file, else ~/.config/alexa-cli/cookies.txt)",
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
	{Name: "output", Short: "o", Value: "FORMAT", Help: "output format: " + strings.Join(outputFormats, ", ") + " (default table)",
		set: func(o *options, v string) error {
			for _, f := range outputFormats {
				if v == f {
					o.output = v
					return nil
				}
			}
			return usagef("-o takes one of %s, not %q", strings.Join(outputFormats, ", "), v)
		}},
	boolFlag("json", "same as -o json: the documented JSON schema, always valid JSON", func(o *options) { o.json = true }),
	valueFlag("fields", "LIST", "comma-separated columns to print, for table, wide, tsv and JSON output",
		func(o *options, v string) error {
			o.fields = nil
			for _, f := range strings.Split(v, ",") {
				if f = strings.ToLower(strings.TrimSpace(f)); f != "" {
					o.fields = append(o.fields, f)
				}
			}
			if len(o.fields) == 0 {
				return usagef("--fields needs at least one column name")
			}
			return nil
		}),
	boolFlag("refresh", "fetch every list from Amazon instead of using the cache", func(o *options) { o.refresh = true }),
	boolFlag("verbose", "print one timing line per request, and a total, to stderr", func(o *options) { o.verbose = true }),
	boolFlag("read-only", "refuse any command that can change the account (also env ALEXA_READ_ONLY=1)", func(o *options) { o.readOnly = true }),
	boolFlag("version", "print the version and exit", func(o *options) { o.version = true }),
}

// flagYes is added to every command with Confirm.
var flagYes = boolFlag("yes", "confirm; without it the command asks on a terminal, or prints what it would do and exits 3",
	func(o *options) { o.yes = true })

// flagDryRun is added to every command that Writes.
var flagDryRun = boolFlag("dry-run", "resolve the targets, print what would change and exit 0 without changing anything",
	func(o *options) { o.dryRun = true })

var (
	flagAlexa    = boolFlag("alexa", "list Echo, Fire TV and other Alexa devices instead of smart-home endpoints", func(o *options) { o.alexa = true })
	flagAllowDMS = boolFlag("allow-dms", "allow a DMS-backed device (Echo, Fire TV)", func(o *options) { o.allowDMS = true })
	flagReason   = valueFlag("reason", "TEXT", "send deregistrationReason; write --reason=--text for a value starting with --",
		func(o *options, v string) error { o.reason = &v; return nil })
	flagOut = valueFlag("out", "FILE", "file to write (default: env ALEXA_COOKIES_FILE, the profile's file, else ~/.config/alexa-cli/cookies.txt)",
		func(o *options, v string) error { o.out = v; return nil })
	flagRaw = boolFlag("raw", "print Amazon's response body unchanged instead of the documented schema",
		func(o *options) { o.raw = true })
	flagAll      = boolFlag("all", "include scene and activity trigger endpoints, which are hidden by default", func(o *options) { o.all = true })
	flagCategory = valueFlag("category", "NAME", "only endpoints with this display category, such as LIGHT (any case)",
		func(o *options, v string) error { o.category = v; return nil })
	flagGroup = valueFlag("group", "GROUP", "only endpoints in this group (id or name)",
		func(o *options, v string) error { o.group = v; return nil })
	flagName = valueFlag("name", "TEXT", "only devices whose name contains TEXT (any case)",
		func(o *options, v string) error { o.name = v; return nil })
	flagOffline = boolFlag("offline", "with --alexa, only devices that are offline", func(o *options) { o.offline = true })
	// flagOfflineStatus sets the same option as flagOffline, with help for
	// devices status.
	flagOfflineStatus = boolFlag("offline", "only devices that are offline", func(o *options) { o.offline = true })
	flagType          = valueFlag("type", "TYPE", "only alarm (including music alarms), reminder or timer",
		func(o *options, v string) error { o.notifType = v; return nil })
	flagFile = flagSpec{Name: "file", Short: "f", Value: "FILE", Help: "read the commands from FILE; - or no -f reads standard input",
		set: func(o *options, v string) error { o.file = v; return nil }}
	flagDevice = valueFlag("device", "DEVICE", "only items on this Echo (serial or name)",
		func(o *options, v string) error { o.device = v; return nil })
)

// command is one entry in the command table.
type command struct {
	Path []string
	// Args is the argument synopsis, such as "<group> [<member>...]".
	// Shell completion reads the names in it: <group> completes group
	// names, and <device>, <member> and <endpoint> complete device names.
	Args    string
	Summary string
	// Long is extra text for the command's own help.
	Long string
	// Examples are 1 to 3 command lines shown in the command's help.
	Examples []string
	Min, Max int // Max -1 for no limit
	// Flags are the command's own flags; --yes is added when Confirm and
	// --dry-run when Writes.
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
	// Confirm marks a destructive command: it needs --yes or a typed
	// confirmation, the client refuses its writes until it has one, and it
	// always resolves names from freshly fetched lists.
	Confirm bool
	// ReadOnly marks a command allowed under --read-only.
	ReadOnly bool
	// Local commands make no request and need no cookies.
	Local bool
	// Hidden commands are left out of help.
	Hidden bool
	Run    func(a *app, args []string) (*result, error)
	// Plan, when set, splits a write into planning and applying. Run is
	// derived from it, and alexa batch accepts the command.
	Plan func(a *app, args []string) (*step, error)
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

// flags returns the command's own flags, including the derived --dry-run
// and --yes.
func (c command) flags() []flagSpec {
	fs := append([]flagSpec(nil), c.Flags...)
	if c.Writes {
		fs = append(fs, flagDryRun)
	}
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
	for _, f := range c.flags() {
		switch {
		case f.Name == "yes":
			b.WriteString(" --yes")
		case f.Value == "":
			fmt.Fprintf(&b, " [--%s]", f.Name)
		default:
			fmt.Fprintf(&b, " [--%s %s]", f.Name, f.Value)
		}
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

// argKind names what positional argument i is, from Args: "group",
// "device" (for <device>, <member> and <endpoint>), or "" for anything else.
func (c command) argKind(i int) string {
	toks := strings.Fields(c.Args)
	if len(toks) == 0 {
		return ""
	}
	tok := ""
	switch {
	case i < len(toks):
		tok = toks[i]
	case strings.Contains(toks[len(toks)-1], "..."):
		tok = toks[len(toks)-1]
	}
	name := strings.Trim(tok, "[]<>.")
	if j := strings.Index(name, ">"); j >= 0 {
		name = name[:j]
	}
	switch name {
	case "group":
		return "group"
	case "device", "member", "endpoint":
		return "device"
	}
	return ""
}

func getOnlyWithAlexa(o *options) bool { return o.alexa }

var commands []command

// flagsByName holds every flag any command declares, for the parser.
var flagsByName = map[string]flagSpec{}

// shortFlags maps a one-letter alias to its flag name.
var shortFlags = map[string]string{}

func init() {
	commands = []command{
		{Path: []string{"endpoints"}, Summary: "Print the regional API host (websiteApiUrl).",
			Long:     "Sends GET /api/endpoints. -o json prints {\"schema\":1,\"website_api_url\":...}; --raw prints Amazon's body.",
			Examples: []string{"alexa endpoints"},
			Flags:    []flagSpec{flagRaw}, GETOnly: always, ReadOnly: true, Run: runEndpoints},
		{Path: []string{"auth", "status"}, Summary: "Show the profile, cookie file, csrf, cookie expiry, and whether reads and writes authenticate.",
			Long: "Prints the profile, domain, cookie file, cookie count, whether a csrf cookie is present, when the file was " +
				"written (its modification time), and the earliest expiry among the session-id, at-* and csrf cookies. It then " +
				"sends GET /api/endpoints (read) and, when a csrf cookie is present, a minimal listDeviceGroups query with the " +
				"csrf header (write-auth). It changes nothing. Exits 0 when both pass, 4 when the session is expired or has no csrf cookie.",
			Examples: []string{"alexa auth status", "alexa auth status --json"},
			GETOnly:  always, ReadOnly: true, Run: runAuthStatus},
		{Path: []string{"session", "check"}, Summary: "Same as auth status (kept for older scripts).",
			Long:     "An alias of alexa auth status.",
			Examples: []string{"alexa session check"},
			GETOnly:  always, ReadOnly: true, Run: runAuthStatus},
		{Path: []string{"devices", "list"}, Summary: "List smart-home endpoints; --alexa lists Echo and Fire TV devices instead.",
			Long: "The table shows NAME first and the last 8 characters of each id, which any command accepts in place of " +
				"the full id; -o wide shows full ids and more columns. Scene and activity trigger endpoints are hidden unless " +
				"you pass --all or --category. Filters run on this machine after the fetch. --raw prints Amazon's full " +
				"CustomerSmartHome response, or the devices-v2 body with --alexa.",
			Examples: []string{"alexa devices list --category LIGHT", "alexa devices list --alexa --offline", "alexa devices list --group Kitchen -o ids"},
			Flags:    []flagSpec{flagAlexa, flagAll, flagCategory, flagGroup, flagName, flagOffline, flagRaw},
			Needs:    alexa.NeedEndpoints | alexa.NeedAlexaDevices | alexa.NeedGroups,
			GETOnly:  getOnlyWithAlexa, ReadOnly: true, Run: runDevicesList},
		{Path: []string{"devices", "status"}, Summary: "Show each Echo's online state, volume, mute and Do Not Disturb in one table.",
			Long: "Sends three GETs at once: the Alexa device list (/api/devices-v2/device), the speaker volumes " +
				"(/api/devices/deviceType/dsn/audio/v1/allDeviceVolumes) and Do Not Disturb (/api/dnd/device-status-list), " +
				"and joins them on serial number. VOLUME, MUTED and DND are experimental: Amazon does not document those two " +
				"lists. When either fails, its cells show - and a warning names the error; the command still exits 0. " +
				"Needs no csrf cookie.",
			Examples: []string{"alexa devices status", "alexa devices status --offline", "alexa devices status -o json"},
			Flags:    []flagSpec{flagOfflineStatus, flagName},
			Needs:    alexa.NeedAlexaDevices, GETOnly: always, ReadOnly: true, Run: runDevicesStatus},
		{Path: []string{"devices", "rename"}, Args: "<device> <new-name>", Min: 2, Max: 2,
			Summary: "Rename a device. Alexa devices use the REST call; other endpoints use SetEndpointFriendlyName (experimental).",
			Long: "A device with an Alexa-device half (an Echo or Fire TV) is renamed with PUT /api/devices-v2/device/<serial>, " +
				"the call the Alexa app makes. Any other endpoint is renamed with SetEndpointFriendlyName, whose input shape " +
				"has not been confirmed against a live account.",
			Needs: alexa.NeedDevices, Writes: true, Flags: []flagSpec{flagRaw}, Plan: planDevicesRename,
			Examples: []string{`alexa devices rename "Kitchen Echo" "Kitchen"`, `alexa devices rename lamp "Floor Lamp" --dry-run`}},
		{Path: []string{"devices", "forget"}, Args: "<endpoint>", Min: 1, Max: 1,
			Summary: "Forget an endpoint; --allow-dms is needed for Echo and Fire TV devices.",
			Long: "The target must be an exact id or exact name. Without --yes it asks you to confirm on a terminal, " +
				"and otherwise prints what it would do and exits 3.",
			Examples: []string{`alexa devices forget "Old Plug" --dry-run`, `alexa devices forget "Old Plug" --yes`},
			Flags:    []flagSpec{flagAllowDMS, flagRaw}, Needs: alexa.NeedDevices, Writes: true, Confirm: true, Run: runDevicesForget},
		{Path: []string{"devices", "deregister"}, Args: "<endpoint>", Min: 1, Max: 1,
			Summary: "Deregister a device (hard to undo; not confirmed against a live account).",
			Long: "The target must be an exact id or exact name. Without --yes it asks you to type the device name on a " +
				"terminal, and otherwise prints what it would do and exits 3.",
			Examples: []string{`alexa devices deregister "Guest Echo" --reason sold --dry-run`},
			Flags:    []flagSpec{flagReason, flagRaw}, Needs: alexa.NeedDevices, Writes: true, Confirm: true, Run: runDevicesDeregister},
		{Path: []string{"devices", "discover"}, Summary: "Start smart-home device discovery.",
			Long:     "Sends POST /api/phoenix/discovery. New devices appear in devices list once discovery finishes.",
			Examples: []string{"alexa devices discover"},
			Writes:   true, Flags: []flagSpec{flagRaw}, Run: runDevicesDiscover},
		{Path: []string{"groups", "list"}, Summary: "List groups (rooms) with their members.",
			Long:     "The table shows NAME, the last 8 characters of the id, the member count and the member names; -o wide adds full ids and member ids.",
			Examples: []string{"alexa groups list", "alexa groups list -o jsonl"},
			Flags:    []flagSpec{flagRaw}, Needs: alexa.NeedGroups, ReadOnly: true, Run: runGroupsList},
		{Path: []string{"groups", "create"}, Args: "<name> [<member>...]", Min: 1, Max: -1,
			Summary: "Create a group, optionally with members.",
			Long:    "Members are device ids or names, matched as described in alexa help names.",
			Needs:   alexa.NeedDevices, Writes: true, Flags: []flagSpec{flagRaw}, Plan: planGroupsCreate,
			Examples: []string{`alexa groups create "Living Room" lamp "tv"`}},
		{Path: []string{"groups", "rename"}, Args: "<group> <new-name>", Min: 2, Max: 2,
			Summary: "Rename a group.", Long: "The group is an id or a name, matched as described in alexa help names.",
			Examples: []string{`alexa groups rename Den "Family Room"`},
			Needs:    alexa.NeedGroups, Writes: true, Flags: []flagSpec{flagRaw}, Plan: planGroupsRename},
		{Path: []string{"groups", "add"}, Args: "<group> <member>...", Min: 2, Max: -1,
			Summary: "Add devices to a group.",
			Long:    "Prints the member change as + added and = kept lines before sending it.",
			Needs:   alexa.NeedGroups | alexa.NeedDevices, Writes: true, Flags: []flagSpec{flagRaw}, Plan: planGroupsAdd,
			Examples: []string{`alexa groups add "Living Room" "Floor Lamp"`, `alexa groups add Kitchen lamp --dry-run`}},
		{Path: []string{"groups", "remove"}, Args: "<group> <member>...", Min: 2, Max: -1,
			Summary:  "Remove devices from a group.",
			Long:     "Prints the member change as - removed and = kept lines before sending it.",
			Examples: []string{`alexa groups remove Kitchen "Floor Lamp"`},
			Needs:    alexa.NeedGroups | alexa.NeedDevices, Writes: true, Flags: []flagSpec{flagRaw}, Plan: planGroupsRemove},
		{Path: []string{"groups", "replace"}, Args: "<group> [<member>...]", Min: 1, Max: -1,
			Summary: "Set a group's members exactly; no members empties it.",
			Long: "The group and every member must be an exact id or exact name, because one wrong member removes every " +
				"other device from the group. Prints the change as + added, - removed and = kept lines. Without --yes it " +
				"asks you to type the group name on a terminal, and otherwise exits 3.",
			Examples: []string{`alexa groups replace Kitchen "Kitchen Lamp" "Kitchen Echo" --dry-run`},
			Needs:    alexa.NeedGroups | alexa.NeedDevices, Writes: true, Confirm: true, Flags: []flagSpec{flagRaw}, Run: runGroupsReplace},
		{Path: []string{"groups", "delete"}, Args: "<group>", Min: 1, Max: 1,
			Summary: "Delete a group (its devices stay on the account).",
			Long: "The group must be an exact id or exact name. Without --yes it asks you to type the group name on a " +
				"terminal, and otherwise prints what it would do and exits 3.",
			Examples: []string{`alexa groups delete "Old Room" --dry-run`},
			Needs:    alexa.NeedGroups, Writes: true, Confirm: true, Flags: []flagSpec{flagRaw}, Run: runGroupsDelete},
		{Path: []string{"state"}, Args: "[<device|group>...]", Min: 0, Max: -1,
			Summary: "Read power, brightness, color, temperature, contact and motion state (experimental).",
			Long: "Sends the getEndpointFeatures query the Alexa app uses, 20 endpoints per request, and prints what each " +
				"endpoint reports with the age of the newest sample. An argument that is exactly a group's name or id " +
				"reads every member of the group; any other argument is a device, or a group when no device matches. " +
				"With no argument it reads every endpoint except scene and activity triggers, which takes one request " +
				"per 20 endpoints. If Amazon throttles a request, the command prints what it read and exits 1. " +
				"Experimental: the query comes from alexapy, not from Amazon documentation. It is a query, so it runs " +
				"under --read-only, but it is a POST and needs a csrf cookie.",
			Examples: []string{"alexa state", "alexa state --category TEMPERATURE_SENSOR -o json", `alexa state Kitchen "Floor Lamp"`},
			Flags:    []flagSpec{flagCategory, flagRaw},
			Needs:    alexa.NeedDevices | alexa.NeedGroups, ReadOnly: true, Run: runState},
		{Path: []string{"notifications", "list"}, Summary: "List alarms, reminders and timers on every Echo (experimental).",
			Long: "Sends GET /api/notifications to the regional API host that alexa endpoints prints, as the Alexa app does, " +
				"and shows each item's device by name. TIME is the next time an item goes off; alarms and reminders " +
				"without a zone show the device's local time. This tool cannot create or change alarms: Amazon's alarm " +
				"API needs an OAuth token that browser cookies do not provide. Needs no csrf cookie.",
			Examples: []string{"alexa notifications list", "alexa notifications list --type alarm", `alexa notifications list --device "Guest Echo" -o json`},
			Flags:    []flagSpec{flagType, flagDevice, flagRaw},
			Needs:    alexa.NeedAlexaDevices, GETOnly: always, ReadOnly: true, Run: runNotificationsList},
		{Path: []string{"routines", "list"}, Summary: "List routines with status and trigger.",
			Long:     "One request returns at most 1,000 routines; the command warns when it gets a full page.",
			Examples: []string{"alexa routines list", "alexa routines list --json"},
			Flags:    []flagSpec{flagRaw}, GETOnly: always, ReadOnly: true, Run: runRoutinesList},
		{Path: []string{"routines", "delete"}, Args: "<automationId>", Min: 1, Max: 1,
			Summary: "Delete a routine (experimental).",
			Long: "The request shape has not been confirmed against a live account. Without --yes it asks you to type " +
				"the id on a terminal, and otherwise prints what it would do and exits 3.",
			Examples: []string{"alexa routines delete amzn1.alexa.automation.example --dry-run"},
			Writes:   true, Confirm: true, Flags: []flagSpec{flagRaw}, Run: runRoutinesDelete},
		{Path: []string{"batch"}, Summary: "Run many renames and group changes from a file, planning every line before changing anything.",
			Examples: []string{"alexa batch -f renames.txt --dry-run", "alexa batch -f renames.txt", "printf 'groups add Kitchen lamp\\n' | alexa batch"},
			Flags:    []flagSpec{flagFile},
			Needs:    alexa.NeedDevices | alexa.NeedGroups, Writes: true, Run: runBatch},
		{Path: []string{"cookies", "import"}, Summary: "Save the cookies from a request copied as cURL (read from stdin).",
			Long:  cookiesHelp,
			Flags: []flagSpec{flagOut}, Local: true, Run: runCookiesImport,
			Examples: []string{"pbpaste | alexa cookies import", "pbpaste | alexa cookies import --profile uk"}},
		{Path: []string{"cache", "clear"}, Summary: "Delete this account's cached device and group lists.",
			Long:     cacheHelp,
			Examples: []string{"alexa cache clear"},
			Local:    true, ReadOnly: true, Run: runCacheClear},
		{Path: []string{"completion"}, Args: "<shell>", Min: 1, Max: 1,
			Summary: "Print a completion script for bash, zsh or fish.",
			Long: "The script completes commands and flags, and device and group names from the cache. Completion never " +
				"sends a request or reads the cookie file.",
			Examples: []string{"source <(alexa completion bash)", "alexa completion zsh > \"${fpath[1]}/_alexa\"", "alexa completion fish > ~/.config/fish/completions/alexa.fish"},
			Local:    true, ReadOnly: true, Run: runCompletion},
		{Path: []string{"__complete"}, Args: "[<word>...]", Min: 0, Max: -1, Summary: "Print completions for the shell scripts.",
			Local: true, ReadOnly: true, Hidden: true, Run: runComplete},
		{Path: []string{"version"}, Summary: "Print the version, commit, build date, Go version and platform.",
			Examples: []string{"alexa version", "alexa version --json"},
			Local:    true, ReadOnly: true, Run: runVersion},
	}
	for i := range commands {
		if c := &commands[i]; c.Plan != nil {
			c.Run = planned(c.Plan)
		}
	}
	if c, ok := findCommand([]string{"batch"}); ok {
		// The list of commands a batch takes comes from the table.
		i := 0
		for commands[i].name() != c.name() {
			i++
		}
		commands[i].Long = fmt.Sprintf(batchHelp, strings.Join(batchCommands(), ", "))
	}
	for _, f := range globalFlags {
		flagsByName[f.Name] = f
		if f.Short != "" {
			shortFlags[f.Short] = f.Name
		}
	}
	for _, c := range commands {
		for _, f := range c.flags() {
			flagsByName[f.Name] = f
			if f.Short != "" {
				shortFlags[f.Short] = f.Name
			}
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
