package cli

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// candidate is something a user can name on the command line.
type candidate struct {
	ids  []string // any of these matches exactly; ids[0] is the one used
	name string
	// via is set when the argument named an Alexa device that was mapped to
	// this endpoint by serial number.
	via *viaAlexaDevice
}

type viaAlexaDevice struct {
	name, serial string
}

func (c candidate) id() string {
	if len(c.ids) == 0 {
		return ""
	}
	return c.ids[0]
}

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// looksLikeID reports whether arg is an Amazon id (amzn1.… or a UUID). Such
// arguments are used as given, without listing anything first.
func looksLikeID(arg string) bool {
	return strings.HasPrefix(arg, "amzn1.") || uuidRE.MatchString(arg)
}

// matchMode says how much of a name an argument must give.
type matchMode int

const (
	// matchSubstring also accepts a unique case-insensitive part of a name.
	matchSubstring matchMode = iota
	// matchExact accepts only an exact id or an exact case-insensitive name.
	// Destructive commands use it so a short argument cannot hit the wrong
	// target.
	matchExact
)

// resolve picks the one candidate that arg names: an exact id, else an exact
// case-insensitive name, else (with matchSubstring) a unique case-insensitive
// name substring. Ambiguous and unmatched arguments are usage errors. kind
// ("device", "group") is used in messages.
func resolve(kind, arg string, cands []candidate, mode matchMode) (candidate, error) {
	var byID []candidate
	for _, c := range cands {
		for _, id := range c.ids {
			if id != "" && id == arg {
				byID = append(byID, c)
				break
			}
		}
	}
	switch {
	case len(byID) == 1:
		return byID[0], nil
	case len(byID) > 1:
		// Two endpoints can report the same alias, such as an appliance id.
		return candidate{}, usagef("id %q is shared by %d %ss; pass one of their own ids:\n%s",
			arg, len(byID), kind, listCandidates(byID))
	}
	low := strings.ToLower(arg)
	var exact, sub []candidate
	for _, c := range cands {
		n := strings.ToLower(c.name)
		if n == "" {
			continue
		}
		if n == low {
			exact = append(exact, c)
		} else if strings.Contains(n, low) {
			sub = append(sub, c)
		}
	}
	switch {
	case len(exact) == 1:
		return exact[0], nil
	case len(exact) > 1:
		return candidate{}, ambiguous(kind, arg, exact)
	case mode == matchExact && len(sub) > 0:
		return candidate{}, usagef("%q is not an exact %s id or name; this command needs one. Names containing it:\n%s",
			arg, kind, listCandidates(sub))
	case len(sub) == 1:
		return sub[0], nil
	case len(sub) > 1:
		return candidate{}, ambiguous(kind, arg, sub)
	}
	return candidate{}, &notFoundError{usageError{fmt.Sprintf("no %s matches %q", kind, arg)}}
}

// notFoundError is the usage error for an argument that matches nothing.
type notFoundError struct{ usageError }

func (e *notFoundError) Unwrap() error { return &e.usageError }

func ambiguous(kind, arg string, cs []candidate) error {
	return usagef("%q matches %d %ss; use an id or a longer name:\n%s", arg, len(cs), kind, listCandidates(cs))
}

func listCandidates(cs []candidate) string {
	lines := make([]string, 0, len(cs))
	for _, c := range cs {
		lines = append(lines, fmt.Sprintf("  %s  %s", c.id(), c.name))
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// dedupe drops repeated strings, keeping the first occurrence.
func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// label renders a target as `name (id)` or just the id when the name is not
// known.
func label(c candidate) string {
	l := c.id()
	if c.name != "" {
		l = fmt.Sprintf("%q (%s)", c.name, c.id())
	}
	if c.via != nil && !strings.EqualFold(c.via.name, c.name) {
		l += fmt.Sprintf(", Alexa device %q (%s)", c.via.name, c.via.serial)
	}
	return l
}
