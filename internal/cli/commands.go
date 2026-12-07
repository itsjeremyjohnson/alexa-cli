package cli

import (
	"fmt"
	"strings"
)

type command struct {
	path    []string
	usage   string
	summary string
	minArgs int
	maxArgs int // -1 for no limit
	run     func(a *app, args []string) error
	// needsCSRF is false only for commands that send nothing but GET
	// requests. GraphQL queries are POSTs, and Alexa is expected to require
	// the csrf header on every POST.
	needsCSRF func(o *options) bool
	// local commands make no request and need no cookies.
	local bool
}

func getOnly(*options) bool            { return false }
func posts(*options) bool              { return true }
func postsUnlessAlexa(o *options) bool { return !o.alexa }

func (c command) checkArgs(args []string) error {
	if len(args) < c.minArgs {
		return usagef("missing arguments")
	}
	if c.maxArgs >= 0 && len(args) > c.maxArgs {
		return usagef("too many arguments")
	}
	return nil
}

var commands []command

func init() {
	commands = []command{
		{[]string{"endpoints"}, "endpoints", "Print the regional API host (websiteApiUrl).", 0, 0, runEndpoints, getOnly, false},
		{[]string{"session", "check"}, "session check", "Check the session (GET /api/endpoints must return websiteApiUrl).", 0, 0, runSessionCheck, getOnly, false},
		{[]string{"devices", "list"}, "devices list [--alexa]", "List smart-home endpoints; --alexa lists Echo and Fire TV devices instead.", 0, 0, runDevicesList, postsUnlessAlexa, false},
		{[]string{"devices", "rename"}, "devices rename <device> <new-name>", "Rename a device. Alexa devices use the REST call; other endpoints use SetEndpointFriendlyName (experimental).", 2, 2, runDevicesRename, posts, false},
		{[]string{"devices", "forget"}, "devices forget <endpoint> [--allow-dms] --yes", "Forget an endpoint; --allow-dms is needed for Echo and Fire TV devices.", 1, 1, runDevicesForget, posts, false},
		{[]string{"devices", "deregister"}, "devices deregister <endpoint> [--reason TEXT] --yes", "Deregister a device (hard to undo; not confirmed against a live account).", 1, 1, runDevicesDeregister, posts, false},
		{[]string{"devices", "discover"}, "devices discover", "Start smart-home device discovery.", 0, 0, runDevicesDiscover, posts, false},
		{[]string{"groups", "list"}, "groups list", "List groups (rooms) with their members.", 0, 0, runGroupsList, posts, false},
		{[]string{"groups", "create"}, "groups create <name> [<member>...]", "Create a group, optionally with members.", 1, -1, runGroupsCreate, posts, false},
		{[]string{"groups", "rename"}, "groups rename <group> <new-name>", "Rename a group.", 2, 2, runGroupsRename, posts, false},
		{[]string{"groups", "add"}, "groups add <group> <member>...", "Add devices to a group.", 2, -1, runGroupsAdd, posts, false},
		{[]string{"groups", "remove"}, "groups remove <group> <member>...", "Remove devices from a group.", 2, -1, runGroupsRemove, posts, false},
		{[]string{"groups", "replace"}, "groups replace <group> [<member>...] --yes", "Set a group's members exactly; no members empties it.", 1, -1, runGroupsReplace, posts, false},
		{[]string{"groups", "delete"}, "groups delete <group> --yes", "Delete a group (its devices stay on the account).", 1, 1, runGroupsDelete, posts, false},
		{[]string{"routines", "list"}, "routines list", "List routines with status and trigger.", 0, 0, runRoutinesList, getOnly, false},
		{[]string{"routines", "delete"}, "routines delete <automationId> --yes", "Delete a routine (experimental).", 1, 1, runRoutinesDelete, posts, false},
		{[]string{"cookies", "import"}, "cookies import [--out FILE]", "Save the cookies from a request copied as cURL (read from stdin).", 0, 0, runCookiesImport, getOnly, true},
	}
}

func findCommand(args []string) (command, bool) {
	for _, c := range commands {
		if len(args) >= len(c.path) && equal(args[:len(c.path)], c.path) {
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

const globalHelp = `Global flags (before or after the command):
  --domain DOMAIN      Amazon domain (default amazon.com, env ALEXA_DOMAIN)
  --base-url URL       override https://alexa.<domain>; must be https under
                       <domain>, or a loopback address
  --cookies FILE       Netscape cookies.txt (default: env ALEXA_COOKIES_FILE,
                       else ~/.config/alexa-cli/cookies.txt)
  --cookie name=value  add a cookie; repeatable
  --user-agent UA      override the User-Agent header
  --json               print JSON instead of text (always valid JSON)
  --verbose            print each request's method, URL, status and body to stderr
  --yes                confirm a destructive command
  --allow-dms          devices forget: allow a DMS-backed (Echo, Fire TV) device
  --reason TEXT        devices deregister: send deregistrationReason
                       (a value flag never takes a following --flag; write
                       --reason=--text for a value starting with --)
  --out FILE           cookies import: file to write
  -h, --help           show help

Names: <device>, <member> and <group> accept an id, an exact name (any
case), or a unique part of a name. The destructive commands (devices forget,
devices deregister, groups replace, groups delete) accept only an exact id or
an exact name (any case) for their target, and groups replace also for its
members; a partial name is refused and the names containing it are listed.

A <device> that matches no endpoint may also name an Alexa device (Echo,
Fire TV) by its serial number or Alexa-device name; the tool then uses the
endpoint with that serial number.

devices forget, devices deregister, groups replace, groups delete and
routines delete do nothing without --yes and print what they would do.

Experimental: the request shape of a command marked experimental has not
been confirmed against a live account. devices deregister is hard to undo.

Commands that only GET (endpoints, session check, routines list, devices
list --alexa) work without a csrf cookie; every other command that contacts
Alexa sends a POST or PUT and needs one. Cookie values of 8 bytes or more
are redacted from all output (best effort).

Exit codes: 0 success, 1 request or API failure, 2 usage error.
`

// helpText returns help for the command group named by path[0], or the
// top-level help when path is empty or unknown.
func helpText(path []string) string {
	var b strings.Builder
	group := ""
	if len(path) > 0 {
		for _, c := range commands {
			if c.path[0] == path[0] {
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
		if group != "" && c.path[0] != group {
			continue
		}
		fmt.Fprintf(&b, "  alexa %-52s %s\n", c.usage, c.summary)
	}
	b.WriteString("\n")
	switch group {
	case "":
		b.WriteString(signInHelp + "\n")
	case "cookies":
		b.WriteString(cookiesHelp + signInHelp + "\n")
	}
	b.WriteString(globalHelp)
	return b.String()
}
