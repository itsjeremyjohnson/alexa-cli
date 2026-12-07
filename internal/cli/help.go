package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

// helpWidth is the column help text wraps at.
const helpWidth = 80

const signInHelp = `Sign in:
  1. Sign in at https://alexa.amazon.com (or https://alexa.<your domain>) in
     a browser.
  2. Open DevTools, Network tab, and reload. Right-click a request to the
     Alexa site and choose Copy as cURL (bash).
  3. macOS:  pbpaste | alexa cookies import
     Linux:  xclip -selection clipboard -o | alexa cookies import
  4. alexa auth status
  No browser extension is needed. The cookie file holds your whole Amazon
  session: it is written with mode 0600; keep it out of Git. Sessions expire;
  import again when a command reports the session expired (exit 4).
`

const cookiesHelp = `cookies import reads one request copied from the browser with Copy as cURL
(bash) on standard input. It takes cookies from -b/--cookie arguments and
Cookie headers, and uses a csrf header as the csrf cookie when there is no
csrf cookie. It makes no network request.

It writes a Netscape cookies.txt to --out FILE, else ALEXA_COOKIES_FILE, else
the --profile's cookie file, else ~/.config/alexa-cli/cookies.txt, creating
the directory with mode 0700 and the file with mode 0600. It prints the file,
the number of cookies and their names, never their values, and warns when
session-id or csrf is missing.
`

const cacheHelp = `Commands that take a device or group name read the lists from a cache
instead of asking Amazon each time. The cache is
$XDG_CACHE_HOME/alexa-cli/<domain>-<hash>.json (default ~/.cache/alexa-cli),
one file per cookie file and domain, mode 0600. It holds names, ids, serial
numbers and group members; never cookies or Amazon's raw responses.

Lists older than 10 minutes are fetched again. A name that matches nothing,
or more than one thing, in the cached lists is looked up once more in fresh
lists before the command fails. The destructive commands (devices forget,
devices deregister, groups replace, groups delete) always fetch fresh lists.
List commands always fetch, and refresh the cache. A successful change
updates the cached lists. --refresh skips reading the cache for one command;
ALEXA_CACHE=off turns it off. cache clear deletes this account's file.
`

// topics are the help pages that are not commands.
var topics = []struct{ name, summary, text string }{
	{"names", "how <device>, <member> and <group> are matched", namesHelp},
	{"auth", "signing in, csrf, profiles and session expiry", authHelp},
	{"exit-codes", "what each exit code means", exitCodesHelp},
	{"saved", "routines in the config file, for alexa run", ""},
}

const namesHelp = `<device>, <member> and <group> accept an id, the last 8 or more characters
of an id (what the default tables show), an exact name (any case), or a
unique part of a name. A device is a smart-home endpoint, an Alexa device
(Echo, Fire TV), or both when the endpoint carries the Alexa device's serial
number; it matches its endpoint id, appliance id, serial number, endpoint
name or Alexa-device name. An exact id beats a short id, which beats an exact
name, which beats a partial one. More than one match is an error that lists
the candidates, and no match lists up to 3 close names.

The destructive commands (devices forget, devices deregister, groups replace,
groups delete) accept only an exact id or an exact name (any case) for their
target, and groups replace also for its members; a partial name or short id
is refused and the names containing it are listed.

An <echo> argument, --on and --to take an Alexa device by the same rule,
matched against the Alexa device list only.

An id-shaped argument (amzn1.... or a UUID) that no list shows is used as
given.
`

const authHelp = `Commands that only GET (endpoints, auth status, routines list, devices list
--alexa) work without a csrf cookie; every other command that contacts Alexa
sends a POST or PUT and needs one. auth status shows whether one is present
and whether a POST authenticates. Cookie values of 8 bytes or more are
redacted from all output (best effort).

Profiles: ~/.config/alexa-cli/config.json can name accounts:
  {"default": "home",
   "profiles": {"home": {"domain": "amazon.com"},
                "uk": {"domain": "amazon.co.uk", "cookies": "~/uk.cookies.txt"}}}
--profile NAME or ALEXA_PROFILE picks one, else "default". A flag beats the
environment, which beats the profile, which beats the built-in default. A
profile without "cookies" uses ~/.config/alexa-cli/cookies-<name>.txt.

"echo" in a profile, or at the top level of the file, names the default Echo
for do, announce, routines run and skills open, such as
  {"echo": "Office Echo", "profiles": {"uk": {"echo": "Flat Echo"}}}

Every command that contacts Amazon warns on stderr when a session cookie
expires within 7 days, and when the cookie file is readable by other users.
Amazon may end a session before or after its cookies expire.

` + signInHelp

const exitCodesHelp = `0    success, including --dry-run
1    request or API failure
2    usage error: unknown command or flag, bad arguments, a name that matches
     nothing or several things, or a command refused by read-only mode
3    refused or cancelled: a destructive command without --yes, or a declined
     confirmation
4    authentication: the session expired (a redirect or HTTP 401), or the
     cookies or the csrf cookie a command needs are missing
130  interrupted (Ctrl-C)
`

// wrap breaks text into lines of at most width bytes at spaces. Lines after
// the first of each input line start with indent spaces. Paragraph breaks,
// existing line breaks and the spacing within the first segment (such as a
// padded column) are kept.
func wrap(text string, width, indent int) string {
	pad := strings.Repeat(" ", indent)
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, " ")
		lead := len(line) - len(strings.TrimLeft(line, " "))
		for len(line) > width {
			cut := strings.LastIndexByte(line[:width+1], ' ')
			if cut <= lead {
				// One word is longer than the line: break after it.
				next := strings.IndexByte(line[lead:], ' ')
				if next < 0 {
					break
				}
				cut = lead + next
			}
			out = append(out, strings.TrimRight(line[:cut], " "))
			line = pad + strings.TrimLeft(line[cut:], " ")
			lead = indent
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// flagHead is how a flag is written in help: "-o, --output FORMAT".
func flagHead(f flagSpec) string {
	head := "--" + f.Name
	if f.Short != "" {
		head = "-" + f.Short + ", " + head
	}
	if f.Value != "" {
		head += " " + f.Value
	}
	return head
}

// flagLines renders flag help, one flag per entry, wrapped at helpWidth.
func flagLines(fs []flagSpec) string {
	var b strings.Builder
	for _, f := range fs {
		head := flagHead(f)
		if len(head) > 22 {
			fmt.Fprintf(&b, "  %s\n%s\n", head, wrap(strings.Repeat(" ", 25)+f.Help, helpWidth, 25))
			continue
		}
		fmt.Fprintf(&b, "%s\n", wrap(fmt.Sprintf("  %-22s %s", head, f.Help), helpWidth, 25))
	}
	return b.String()
}

func globalFlagsHelp() string {
	return "Global flags:\n" + flagLines(globalFlags) + "  -h, --help             show help\n"
}

// helpText returns help for a topic, the command named by path, the command
// group named by path[0], or the top level when path is empty or unknown.
func helpText(path []string) string {
	if len(path) == 1 {
		for _, t := range topics {
			if path[0] == t.name {
				return t.text
			}
		}
	}
	if c, ok := findCommand(path); ok {
		return commandHelp(c)
	}
	var b strings.Builder
	group := ""
	if len(path) > 0 && isGroup(path[0]) {
		group = path[0]
	}
	if group == "" {
		b.WriteString(wrap("alexa manages the devices, rooms (groups) and routines of an Amazon Alexa account "+
			"through the Alexa web API. Unofficial: it may break when Amazon changes the API.", helpWidth, 0))
		b.WriteString("\n\nUsage: alexa <command> [arguments] [flags]\n\nCommands:\n")
	} else {
		fmt.Fprintf(&b, "Usage: alexa %s <subcommand> [arguments] [flags]\n\nSubcommands:\n", group)
	}
	for _, c := range commands {
		if c.Hidden || (group != "" && c.Path[0] != group) {
			continue
		}
		b.WriteString(wrap(fmt.Sprintf("  %-18s %s", c.name(), c.Summary), helpWidth, 21) + "\n")
	}
	if group == "" {
		b.WriteString("\nHelp topics:\n")
		for _, t := range topics {
			fmt.Fprintf(&b, "  alexa help %-11s %s\n", t.name, t.summary)
		}
		b.WriteString("\nRun alexa <command> --help for a command's flags and examples.\n\n" + signInHelp + "\n")
	} else {
		fmt.Fprintf(&b, "\nRun alexa %s <subcommand> --help for its flags and examples.\n\n", group)
		if group == "cookies" {
			b.WriteString(cookiesHelp + "\n" + signInHelp + "\n")
		}
	}
	b.WriteString(globalFlagsHelp())
	return b.String()
}

func isGroup(name string) bool {
	for _, c := range commands {
		if !c.Hidden && c.Path[0] == name {
			return true
		}
	}
	return false
}

// commandHelp is one command's help, generated from its spec.
func commandHelp(c command) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n%s\n", wrap("Usage: alexa "+c.usage(), helpWidth, 13), wrap(c.Summary, helpWidth, 0))
	if c.Long != "" {
		b.WriteString("\n" + wrap(strings.TrimRight(c.Long, "\n"), helpWidth, 0) + "\n")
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
	b.WriteString("\n" + globalFlagsHelp())
	return b.String()
}

// suggest returns the candidate closest to word within edit distance 2,
// or "".
func suggest(word string, cands []string) string {
	best, bestD := "", 3
	for _, c := range cands {
		if d := alexa.EditDistance(word, c); d < bestD {
			best, bestD = c, d
		}
	}
	return best
}

// unknownCommand reports a command line that names no command, with a
// suggestion when one is close.
func unknownCommand(w io.Writer, args []string) {
	fmt.Fprintf(w, "alexa: unknown command %q\n", strings.Join(args, " "))
	var paths []string
	byPath := map[string]bool{}
	for _, c := range commands {
		if c.Hidden || len(args) < len(c.Path) {
			continue
		}
		typed := strings.Join(args[:len(c.Path)], " ")
		if d := alexa.EditDistance(typed, c.name()); d <= 2 && !byPath[c.name()] {
			byPath[c.name()] = true
			paths = append(paths, c.name())
		}
	}
	sort.Slice(paths, func(i, j int) bool {
		return alexa.EditDistance(strings.Join(args[:len(strings.Fields(paths[i]))], " "), paths[i]) <
			alexa.EditDistance(strings.Join(args[:len(strings.Fields(paths[j]))], " "), paths[j])
	})
	if len(paths) > 0 {
		fmt.Fprintf(w, "Did you mean \"alexa %s\"?\n", paths[0])
	}
	if isGroup(args[0]) {
		fmt.Fprintf(w, "Run alexa %s --help for its commands.\n", args[0])
		return
	}
	fmt.Fprintln(w, "Run alexa --help for the commands.")
}

// unknownFlag reports a flag no command declares, suggesting one of the
// matched command's flags (or any flag when no command matched).
func unknownFlag(w io.Writer, name string, args []string) {
	fmt.Fprintf(w, "alexa: unknown flag --%s\n", name)
	cmd, ok := findCommand(args)
	var cands []string
	fs := globalFlags
	if ok {
		fs = append(append([]flagSpec(nil), globalFlags...), cmd.flags()...)
	} else {
		fs = nil
		for _, f := range flagsByName {
			fs = append(fs, f)
		}
	}
	for _, f := range fs {
		cands = append(cands, f.Name)
	}
	sort.Strings(cands)
	if s := suggest(name, cands); s != "" {
		fmt.Fprintf(w, "Did you mean --%s?\n", s)
	}
	if ok {
		fmt.Fprintf(w, "Run alexa %s --help for its flags.\n", cmd.name())
		return
	}
	fmt.Fprintln(w, "Run alexa --help for the flags.")
}
