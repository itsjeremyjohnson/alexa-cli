package alexa

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Mode says how much of a name an argument must give.
type Mode int

const (
	// MatchSubstring also accepts a unique case-insensitive part of a name.
	MatchSubstring Mode = iota
	// MatchExact accepts only an exact id or an exact case-insensitive name.
	// Destructive commands use it so a short argument cannot hit the wrong
	// target.
	MatchExact
)

// Candidate is something a user can name on the command line.
type Candidate struct {
	// IDs match exactly; IDs[0] is the one shown.
	IDs []string
	// Names match case-insensitively, whole or (with MatchSubstring) in part.
	Names []string
	// Label is shown after IDs[0] when an argument matches several.
	Label string
}

// ResolveError is a name that matched nothing, or more than one thing. It is
// a usage error.
type ResolveError struct {
	Msg string
	// NotFound is true when nothing matched.
	NotFound bool
}

func (e *ResolveError) Error() string { return e.Msg }

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// LooksLikeID reports whether arg is shaped like an Amazon id (amzn1.… or a
// UUID). Such an argument that names nothing in the lists is used as given.
func LooksLikeID(arg string) bool {
	return strings.HasPrefix(arg, "amzn1.") || uuidRE.MatchString(arg)
}

// Resolve returns the index of the one candidate that arg names. The rule,
// for every kind: an exact id beats an exact case-insensitive name, which
// beats (with MatchSubstring) a unique case-insensitive part of a name. More
// than one match at the deciding level, or no match, is a *ResolveError.
// kind ("device", "group") is used in messages.
func Resolve(kind, arg string, cands []Candidate, mode Mode) (int, error) {
	var byID []int
	for i, c := range cands {
		for _, id := range c.IDs {
			if id != "" && id == arg {
				byID = append(byID, i)
				break
			}
		}
	}
	switch {
	case len(byID) == 1:
		return byID[0], nil
	case len(byID) > 1:
		// Two endpoints can report the same alias, such as an appliance id.
		return -1, resolveErr("id %q is shared by %d %ss; pass one of their own ids:\n%s",
			arg, len(byID), kind, listCandidates(cands, byID))
	}
	// A short id, the last ShortIDLen or more characters of an id, is what
	// the default tables show.
	if mode == MatchSubstring && len(arg) >= ShortIDLen {
		var bySuffix []int
		for i, c := range cands {
			for _, id := range c.IDs {
				if len(id) > len(arg) && strings.HasSuffix(id, arg) {
					bySuffix = append(bySuffix, i)
					break
				}
			}
		}
		switch {
		case len(bySuffix) == 1:
			return bySuffix[0], nil
		case len(bySuffix) > 1:
			return -1, resolveErr("short id %q ends the ids of %d %ss; pass a full id:\n%s",
				arg, len(bySuffix), kind, listCandidates(cands, bySuffix))
		}
	}
	low := strings.ToLower(arg)
	var exact, sub []int
	for i, c := range cands {
		isExact, isSub := false, false
		for _, n := range c.Names {
			n = strings.ToLower(n)
			if n == "" {
				continue
			}
			if n == low {
				isExact = true
			} else if strings.Contains(n, low) {
				isSub = true
			}
		}
		if isExact {
			exact = append(exact, i)
		} else if isSub {
			sub = append(sub, i)
		}
	}
	switch {
	case len(exact) == 1:
		return exact[0], nil
	case len(exact) > 1:
		return -1, resolveErr("%q exactly names %d %ss; pass an id:\n%s", arg, len(exact), kind, listCandidates(cands, exact))
	case mode == MatchExact && len(sub) > 0:
		return -1, resolveErr("%q is not an exact %s id or name; this command needs one. Names containing it:\n%s",
			arg, kind, listCandidates(cands, sub))
	case len(sub) == 1:
		return sub[0], nil
	case len(sub) > 1:
		return -1, resolveErr("%q matches %d %ss; use an id or a longer name:\n%s", arg, len(sub), kind, listCandidates(cands, sub))
	}
	msg := fmt.Sprintf("no %s matches %q", kind, arg)
	if close := closeNames(arg, cands, 3); len(close) > 0 {
		msg += ". Close names:\n  " + strings.Join(close, "\n  ")
	}
	return -1, &ResolveError{Msg: msg, NotFound: true}
}

// ShortIDLen is how many trailing characters of an id the default tables
// show. Resolve accepts such a suffix as an id when it is unique.
const ShortIDLen = 8

// ShortID returns the last ShortIDLen characters of id.
func ShortID(id string) string {
	if len(id) <= ShortIDLen {
		return id
	}
	return id[len(id)-ShortIDLen:]
}

// closeNames returns up to max candidate names near arg: first those within
// a small edit distance, nearest first, then those sharing a word of three
// or more letters with it.
func closeNames(arg string, cands []Candidate, max int) []string {
	low := strings.ToLower(arg)
	limit := 2
	if n := len([]rune(low)) / 4; n > limit {
		limit = n
	}
	words := map[string]bool{}
	for _, w := range strings.Fields(low) {
		if len(w) >= 3 {
			words[w] = true
		}
	}
	type scored struct {
		name  string
		score int
	}
	var found []scored
	seen := map[string]bool{}
	for _, c := range cands {
		for _, n := range c.Names {
			ln := strings.ToLower(n)
			if n == "" || seen[ln] {
				continue
			}
			seen[ln] = true
			if d := EditDistance(low, ln); d <= limit {
				found = append(found, scored{n, d})
				continue
			}
			for _, w := range strings.Fields(ln) {
				if words[w] {
					found = append(found, scored{n, 1000})
					break
				}
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].score != found[j].score {
			return found[i].score < found[j].score
		}
		return found[i].name < found[j].name
	})
	var out []string
	for i := 0; i < len(found) && i < max; i++ {
		out = append(out, found[i].name)
	}
	return out
}

// EditDistance is the Levenshtein distance between a and b, counted in
// runes.
func EditDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

func resolveErr(format string, a ...any) error { return &ResolveError{Msg: fmt.Sprintf(format, a...)} }

func listCandidates(cands []Candidate, idx []int) string {
	lines := make([]string, 0, len(idx))
	for _, i := range idx {
		c := cands[i]
		id := ""
		if len(c.IDs) > 0 {
			id = c.IDs[0]
		}
		lines = append(lines, fmt.Sprintf("  %s  %s", id, c.Label))
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// DeviceCandidates turns joined devices into candidates. A device matches
// any of its ids (endpointId, id, applianceId, serial) and either name.
func DeviceCandidates(devs []Device) []Candidate {
	out := make([]Candidate, 0, len(devs))
	for _, d := range devs {
		label := d.Name()
		switch {
		case d.Endpoint == nil:
			label += " (Alexa device)"
		case d.AlexaName() != "":
			label += fmt.Sprintf(", Alexa device %q", d.AlexaName())
		}
		out = append(out, Candidate{IDs: append([]string{d.ID()}, d.aliases()...), Names: d.names(), Label: label})
	}
	return out
}

// ResolveDevice picks the device arg names in devs. An id-shaped argument
// that names no device is returned as an endpoint with that id, to be used
// as given.
func ResolveDevice(arg string, devs []Device, mode Mode) (Device, error) {
	i, err := Resolve("device", arg, DeviceCandidates(devs), mode)
	if err != nil {
		if re, ok := err.(*ResolveError); ok && re.NotFound && LooksLikeID(arg) {
			return Device{Endpoint: &Endpoint{EndpointID: arg}}, nil
		}
		return Device{}, err
	}
	return devs[i], nil
}

// ResolveGroup picks the group arg names in groups. An id-shaped argument
// that names no group is returned as a group with that id, to be used as
// given.
func ResolveGroup(arg string, groups []Group, mode Mode) (Group, error) {
	cands := make([]Candidate, 0, len(groups))
	for _, g := range groups {
		cands = append(cands, Candidate{IDs: []string{g.ID}, Names: []string{g.Name}, Label: g.Name})
	}
	i, err := Resolve("group", arg, cands, mode)
	if err != nil {
		if re, ok := err.(*ResolveError); ok && re.NotFound && LooksLikeID(arg) {
			return Group{ID: arg}, nil
		}
		return Group{}, err
	}
	return groups[i], nil
}
