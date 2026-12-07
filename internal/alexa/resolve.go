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
	return -1, &ResolveError{Msg: fmt.Sprintf("no %s matches %q", kind, arg), NotFound: true}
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
