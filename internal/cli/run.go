package cli

import (
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

// printJSON prints raw indented, with secrets removed. Invalid JSON is an
// error (exit 1) and prints nothing, so --json output is always valid JSON.
func (a *app) printJSON(raw []byte) error {
	out, err := redactJSON(raw, a.secrets)
	if err != nil {
		return err
	}
	out = append(out, '\n')
	_, err = a.stdout.Write(out)
	return err
}

// table prints aligned columns. Cells are redacted before alignment so the
// padding does not reveal a secret's length.
func (a *app) table(header []string, rows [][]string) {
	tw := tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(header, "\t"))
	for _, r := range rows {
		cells := make([]string, len(r))
		for i, c := range r {
			cells[i] = a.secrets.redact(c)
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	tw.Flush()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// confirm refuses a destructive action without --yes. It prints what would
// have happened and returns a usage error (exit 2).
func (a *app) confirm(action string) error {
	if a.opts.yes {
		return nil
	}
	fmt.Fprintf(a.info(), "Would %s.\n", action)
	return usagef("refusing without --yes; rerun with --yes to %s", action)
}

// done prints a write command's result: the raw mutation data with --json,
// otherwise msg.
func (a *app) done(raw []byte, msg string) error {
	if a.opts.json {
		if raw == nil {
			raw = []byte("{}")
		}
		return a.printJSON(raw)
	}
	fmt.Fprintln(a.stdout, msg)
	return nil
}

func runEndpoints(a *app, _ []string) error {
	u, body, err := a.client.WebsiteAPIURL(a.ctx)
	if err != nil {
		return err
	}
	if a.opts.json {
		return a.printJSON(body)
	}
	fmt.Fprintln(a.stdout, u)
	return nil
}

func runSessionCheck(a *app, _ []string) error {
	if err := a.client.CheckSession(a.ctx); err != nil {
		return err
	}
	if a.opts.json {
		return a.printJSON([]byte(`{"ok": true}`))
	}
	fmt.Fprintln(a.stdout, "session ok")
	return nil
}

func runDevicesList(a *app, _ []string) error {
	if a.opts.alexa {
		devs, body, err := a.client.AlexaDevices(a.ctx)
		if err != nil {
			return err
		}
		if a.opts.json {
			return a.printJSON(body)
		}
		rows := make([][]string, 0, len(devs))
		for _, d := range devs {
			rows = append(rows, []string{orDash(d.SerialNumber), orDash(d.AccountName), orDash(d.DeviceType)})
		}
		a.table([]string{"SERIAL", "NAME", "DEVICE TYPE"}, rows)
		return nil
	}
	eps, data, err := a.client.Endpoints(a.ctx)
	if err != nil {
		return err
	}
	if a.opts.json {
		return a.printJSON(data)
	}
	rows := make([][]string, 0, len(eps))
	for _, e := range eps {
		enabled := "-"
		if e.Enabled != nil {
			enabled = fmt.Sprint(*e.Enabled)
		}
		rows = append(rows, []string{orDash(e.Key()), orDash(e.Name), orDash(strings.Join(e.Categories, ",")),
			enabled, orDash(e.SerialNumber)})
	}
	// Appliance ids are left out: skill-backed ones run to hundreds of
	// characters. They remain in --json output and in name resolution.
	a.table([]string{"ENDPOINT ID", "NAME", "CATEGORIES", "ENABLED", "SERIAL"}, rows)
	return nil
}

func endpointCandidates(eps []alexa.Endpoint) []candidate {
	cs := make([]candidate, 0, len(eps))
	for _, e := range eps {
		cs = append(cs, candidate{ids: dedupe([]string{e.Key(), e.ID, e.ApplianceID}), name: e.Name})
	}
	return cs
}

// endpointResolver resolves device arguments to smart-home endpoints. It
// lists endpoints, and Alexa devices for the fallback, at most once each, and
// only when an argument is not an id.
type endpointResolver struct {
	a         *app
	mode      matchMode
	endpoints []alexa.Endpoint
	cands     []candidate
	devs      []alexa.AlexaDevice
	devsOK    bool
}

// In substring mode an id-shaped argument is used as given. In exact mode
// (destructive commands) it is checked against the list so an alias shared by
// two endpoints is refused; an id the list does not show is still used as
// given.
func (r *endpointResolver) resolve(arg string) (candidate, error) {
	if looksLikeID(arg) && r.mode == matchSubstring {
		return candidate{ids: []string{arg}}, nil
	}
	if r.cands == nil {
		eps, _, err := r.a.client.Endpoints(r.a.ctx)
		if err != nil {
			return candidate{}, err
		}
		r.endpoints = eps
		r.cands = endpointCandidates(eps)
	}
	c, err := resolve("device", arg, r.cands, r.mode)
	if nf := (*notFoundError)(nil); err == nil || !errors.As(err, &nf) {
		return c, err
	}
	c, err = r.viaAlexaDevice(arg, err)
	if nf := (*notFoundError)(nil); errors.As(err, &nf) && looksLikeID(arg) {
		return candidate{ids: []string{arg}}, nil
	}
	return c, err
}

// viaAlexaDevice is the fallback for an argument that names no endpoint: it
// matches the argument against the Alexa-device list (serial or name) and
// returns the endpoint carrying that device's serial number. Echo and Fire TV
// devices may be known to the user only by serial or Alexa-device name.
func (r *endpointResolver) viaAlexaDevice(arg string, notFound error) (candidate, error) {
	if !r.devsOK {
		devs, _, err := r.a.client.AlexaDevices(r.a.ctx)
		if err != nil {
			return candidate{}, err
		}
		r.devs, r.devsOK = devs, true
	}
	cs := make([]candidate, 0, len(r.devs))
	for _, d := range r.devs {
		cs = append(cs, candidate{ids: []string{d.SerialNumber}, name: d.AccountName})
	}
	dev, err := resolve("Alexa device", arg, cs, r.mode)
	if nf := (*notFoundError)(nil); errors.As(err, &nf) {
		return candidate{}, notFound
	} else if err != nil {
		return candidate{}, err
	}
	var matches []candidate
	for _, e := range r.endpoints {
		if e.SerialNumber != "" && e.SerialNumber == dev.id() {
			matches = append(matches, candidate{ids: []string{e.Key()}, name: e.Name,
				via: &viaAlexaDevice{name: dev.name, serial: dev.id()}})
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return candidate{}, usagef("%q is the Alexa device %q (%s) but no smart-home endpoint carries that serial number; run `alexa devices list` and pass an endpoint id",
			arg, dev.name, dev.id())
	}
	return candidate{}, usagef("%q is the Alexa device %q (%s), and %d endpoints carry that serial number; pass an endpoint id:\n%s",
		arg, dev.name, dev.id(), len(matches), listCandidates(matches))
}

func (a *app) resolveGroup(arg string, mode matchMode) (candidate, error) {
	if looksLikeID(arg) && mode == matchSubstring {
		return candidate{ids: []string{arg}}, nil
	}
	groups, _, err := a.client.Groups(a.ctx)
	if err != nil {
		return candidate{}, err
	}
	cs := make([]candidate, 0, len(groups))
	for _, g := range groups {
		cs = append(cs, candidate{ids: []string{g.ID}, name: g.Name})
	}
	c, err := resolve("group", arg, cs, mode)
	if nf := (*notFoundError)(nil); errors.As(err, &nf) && looksLikeID(arg) {
		return candidate{ids: []string{arg}}, nil
	}
	return c, err
}

// renameTarget is one possible target of devices rename: an Alexa device
// (renamed over REST) or a smart-home endpoint (renamed over GraphQL).
type renameTarget struct {
	dev *alexa.AlexaDevice
	ep  *alexa.Endpoint
}

func (t renameTarget) serial() string {
	if t.dev != nil {
		return t.dev.SerialNumber
	}
	return t.ep.SerialNumber
}

func (t renameTarget) cand() candidate {
	if t.dev != nil {
		return candidate{ids: []string{t.dev.SerialNumber}, name: t.dev.AccountName}
	}
	return candidate{ids: []string{t.ep.Key()}, name: t.ep.Name}
}

func (t renameTarget) describe() string {
	if t.dev != nil {
		return "Alexa device " + label(t.cand())
	}
	return "endpoint " + label(t.cand())
}

// collapse merges an Alexa device and an endpoint that carry the same serial
// number into one target, keeping the Alexa device (its REST rename is the
// one the app uses). The result keeps first-seen order.
func collapse(ts []renameTarget) []renameTarget {
	var out []renameTarget
	for _, t := range ts {
		merged := false
		for i, o := range out {
			if t.serial() != "" && t.serial() == o.serial() && (t.dev == nil) != (o.dev == nil) {
				if t.dev != nil {
					out[i] = t
				}
				merged = true
				break
			}
		}
		if !merged {
			out = append(out, t)
		}
	}
	return out
}

// pickRenameTarget applies the rename rule across both inventories: an exact
// match (endpoint id alias or name, Alexa-device serial or name) beats any
// partial one, and more than one distinct device at the same level is an
// error.
func pickRenameTarget(arg string, eps []alexa.Endpoint, devs []alexa.AlexaDevice) (renameTarget, error) {
	low := strings.ToLower(arg)
	var exact, partial []renameTarget
	for i := range eps {
		e := &eps[i]
		n := strings.ToLower(e.Name)
		isID := false
		for _, id := range []string{e.Key(), e.ID, e.ApplianceID} {
			if id != "" && id == arg {
				isID = true
			}
		}
		switch {
		case isID || (n != "" && n == low):
			exact = append(exact, renameTarget{ep: e})
		case n != "" && strings.Contains(n, low):
			partial = append(partial, renameTarget{ep: e})
		}
	}
	for i := range devs {
		d := &devs[i]
		n := strings.ToLower(d.AccountName)
		switch {
		case (d.SerialNumber != "" && d.SerialNumber == arg) || (n != "" && n == low):
			exact = append(exact, renameTarget{dev: d})
		case n != "" && strings.Contains(n, low):
			partial = append(partial, renameTarget{dev: d})
		}
	}
	list := func(ts []renameTarget) string {
		lines := make([]string, len(ts))
		for i, t := range ts {
			lines[i] = "  " + t.describe()
		}
		return strings.Join(lines, "\n")
	}
	if ts := collapse(exact); len(ts) == 1 {
		return ts[0], nil
	} else if len(ts) > 1 {
		return renameTarget{}, usagef("%q exactly names %d different devices; pass an endpoint id or a serial number:\n%s", arg, len(ts), list(ts))
	}
	if ts := collapse(partial); len(ts) == 1 {
		return ts[0], nil
	} else if len(ts) > 1 {
		return renameTarget{}, usagef("%q matches %d devices; use an id or a longer name:\n%s", arg, len(ts), list(ts))
	}
	return renameTarget{}, &notFoundError{usageError{fmt.Sprintf("no device matches %q", arg)}}
}

func runDevicesRename(a *app, args []string) error {
	arg, newName := args[0], args[1]
	// Both lists are always loaded, even for an id-shaped argument: an
	// Alexa device's serial number can look like a UUID.
	devs, _, err := a.client.AlexaDevices(a.ctx)
	if err != nil {
		return err
	}
	eps, _, err := a.client.Endpoints(a.ctx)
	if err != nil {
		return err
	}
	t, err := pickRenameTarget(arg, eps, devs)
	if nf := (*notFoundError)(nil); errors.As(err, &nf) && looksLikeID(arg) {
		// A valid endpoint id the list does not show is used as given.
		t, err = renameTarget{ep: &alexa.Endpoint{EndpointID: arg}}, nil
	}
	if err != nil {
		return err
	}
	if d := t.dev; d != nil {
		fmt.Fprintf(a.info(), "Renaming %s to %q with PUT /api/devices-v2/device/%s\n", t.describe(), newName, d.SerialNumber)
		body, err := a.client.RenameAlexaDevice(a.ctx, *d, newName)
		if err != nil {
			return err
		}
		return a.done(body, "Renamed.")
	}
	fmt.Fprintf(a.info(), "Renaming %s to %q with SetEndpointFriendlyName (experimental)\n", t.describe(), newName)
	data, err := a.client.SetEndpointFriendlyName(a.ctx, t.ep.Key(), newName)
	if err != nil {
		return err
	}
	return a.done(data, "Renamed.")
}

func runDevicesForget(a *app, args []string) error {
	c, err := (&endpointResolver{a: a, mode: matchExact}).resolve(args[0])
	if err != nil {
		return err
	}
	fmt.Fprintf(a.info(), "Target endpoint: %s\n", label(c))
	if err := a.confirm(fmt.Sprintf("forget endpoint %s (allowDmsBackedEndpoint=%t)", label(c), a.opts.allowDMS)); err != nil {
		return err
	}
	data, err := a.client.ForgetEndpoint(a.ctx, c.id(), a.opts.allowDMS)
	if err != nil {
		return err
	}
	return a.done(data, "Forgotten.")
}

func runDevicesDeregister(a *app, args []string) error {
	c, err := (&endpointResolver{a: a, mode: matchExact}).resolve(args[0])
	if err != nil {
		return err
	}
	fmt.Fprintf(a.info(), "Target endpoint: %s\n", label(c))
	action := fmt.Sprintf("deregister endpoint %s (hard to undo)", label(c))
	if a.opts.reason != nil {
		action = fmt.Sprintf("deregister endpoint %s with reason %q (hard to undo)", label(c), *a.opts.reason)
	}
	if err := a.confirm(action); err != nil {
		return err
	}
	data, err := a.client.DeregisterEndpoint(a.ctx, c.id(), a.opts.reason)
	if err != nil {
		return err
	}
	return a.done(data, "Deregistered.")
}

func runDevicesDiscover(a *app, _ []string) error {
	fmt.Fprintln(a.info(), "Starting device discovery (POST /api/phoenix/discovery)")
	if err := a.client.Discover(a.ctx); err != nil {
		return err
	}
	return a.done(nil, "Discovery started.")
}

func runGroupsList(a *app, _ []string) error {
	groups, data, err := a.client.Groups(a.ctx)
	if err != nil {
		return err
	}
	if a.opts.json {
		return a.printJSON(data)
	}
	rows := make([][]string, 0, len(groups))
	for _, g := range groups {
		names := make([]string, len(g.MemberNames))
		for i, n := range g.MemberNames {
			names[i] = orDash(n)
		}
		rows = append(rows, []string{orDash(g.ID), orDash(g.Name), fmt.Sprint(len(g.Members)),
			orDash(strings.Join(names, ", ")), orDash(strings.Join(g.Members, ","))})
	}
	a.table([]string{"GROUP ID", "NAME", "COUNT", "MEMBERS", "MEMBER IDS"}, rows)
	return nil
}

func runGroupsCreate(a *app, args []string) error {
	ids, labels, err := a.resolveMembers(args[1:], matchSubstring)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.info(), "Creating group %q\n", args[0])
	for _, l := range labels {
		fmt.Fprintf(a.info(), "Member: %s\n", l)
	}
	data, err := a.client.CreateGroup(a.ctx, args[0], ids)
	if err != nil {
		return err
	}
	return a.done(data, fmt.Sprintf("Created group %s.", alexa.CreatedGroupID(data)))
}

func runGroupsRename(a *app, args []string) error {
	g, err := a.resolveGroup(args[0], matchSubstring)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.info(), "Renaming group %s to %q\n", label(g), args[1])
	data, err := a.client.RenameGroup(a.ctx, g.id(), args[1])
	if err != nil {
		return err
	}
	return a.done(data, "Renamed.")
}

// resolveMembers resolves device arguments with the given matching mode,
// dropping repeats and keeping the first occurrence.
func (a *app) resolveMembers(args []string, mode matchMode) (ids, labels []string, err error) {
	r := &endpointResolver{a: a, mode: mode}
	seen := map[string]bool{}
	for _, m := range args {
		c, err := r.resolve(m)
		if err != nil {
			return nil, nil, err
		}
		if seen[c.id()] {
			continue
		}
		seen[c.id()] = true
		ids = append(ids, c.id())
		labels = append(labels, label(c))
	}
	return ids, labels, nil
}

// groupTarget resolves the group and member arguments of add, remove and
// replace, printing the resolved target. mode sets how both the group and
// the member arguments may be matched; replace uses matchExact because a
// wrong member silently drops every other device from the group.
func (a *app) groupTarget(verb string, args []string, mode matchMode) (candidate, []string, []string, error) {
	g, err := a.resolveGroup(args[0], mode)
	if err != nil {
		return candidate{}, nil, nil, err
	}
	ids, labels, err := a.resolveMembers(args[1:], mode)
	if err != nil {
		return candidate{}, nil, nil, err
	}
	fmt.Fprintf(a.info(), "Group: %s\n", label(g))
	if len(labels) == 0 {
		fmt.Fprintf(a.info(), "%s: (none)\n", verb)
	}
	for _, l := range labels {
		fmt.Fprintf(a.info(), "%s: %s\n", verb, l)
	}
	return g, ids, labels, nil
}

func runGroupsAdd(a *app, args []string) error {
	g, ids, _, err := a.groupTarget("Add", args, matchSubstring)
	if err != nil {
		return err
	}
	data, err := a.client.AddToGroup(a.ctx, g.id(), ids)
	if err != nil {
		return err
	}
	return a.done(data, fmt.Sprintf("Added %d device(s).", len(ids)))
}

func runGroupsRemove(a *app, args []string) error {
	g, ids, _, err := a.groupTarget("Remove", args, matchSubstring)
	if err != nil {
		return err
	}
	data, err := a.client.RemoveFromGroup(a.ctx, g.id(), ids)
	if err != nil {
		return err
	}
	return a.done(data, fmt.Sprintf("Removed %d device(s).", len(ids)))
}

func runGroupsReplace(a *app, args []string) error {
	g, ids, labels, err := a.groupTarget("Set member", args, matchExact)
	if err != nil {
		return err
	}
	action := fmt.Sprintf("replace all members of group %s with: %s", label(g), strings.Join(labels, ", "))
	if len(ids) == 0 {
		action = fmt.Sprintf("remove every member from group %s", label(g))
	}
	if err := a.confirm(action); err != nil {
		return err
	}
	data, err := a.client.ReplaceGroupMembers(a.ctx, g.id(), ids)
	if err != nil {
		return err
	}
	return a.done(data, fmt.Sprintf("Group now has %d member(s).", len(ids)))
}

func runGroupsDelete(a *app, args []string) error {
	g, err := a.resolveGroup(args[0], matchExact)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.info(), "Target group: %s\n", label(g))
	if err := a.confirm(fmt.Sprintf("delete group %s", label(g))); err != nil {
		return err
	}
	data, err := a.client.DeleteGroup(a.ctx, g.id())
	if err != nil {
		return err
	}
	return a.done(data, "Deleted.")
}

func runRoutinesList(a *app, _ []string) error {
	rs, body, err := a.client.Routines(a.ctx)
	if err != nil {
		return err
	}
	if len(rs) >= alexa.RoutinesPageLimit {
		fmt.Fprintf(a.stderr, "warning: Amazon returned %d routines, the most one request returns; the list may be incomplete\n", len(rs))
	}
	if a.opts.json {
		return a.printJSON(body)
	}
	rows := make([][]string, 0, len(rs))
	for _, r := range rs {
		rows = append(rows, []string{orDash(r.AutomationID), orDash(r.Status), orDash(r.Name), orDash(strings.Join(r.Triggers, "; "))})
	}
	a.table([]string{"AUTOMATION ID", "STATUS", "NAME", "TRIGGER"}, rows)
	return nil
}

func runRoutinesDelete(a *app, args []string) error {
	id := args[0]
	fmt.Fprintf(a.info(), "Target routine: %s\n", id)
	if err := a.confirm(fmt.Sprintf("delete routine %s (experimental)", id)); err != nil {
		return err
	}
	data, err := a.client.DeleteRoutine(a.ctx, id)
	if err != nil {
		return err
	}
	return a.done(data, "Deleted.")
}
