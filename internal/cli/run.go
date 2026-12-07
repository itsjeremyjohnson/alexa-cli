package cli

import (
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
		if a.client != nil {
			a.client.ReleaseWrites()
		}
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
	if a.opts.json {
		_, data, err := a.client.EndpointsFull(a.ctx)
		if err != nil {
			return err
		}
		return a.printJSON(data)
	}
	eps, err := a.client.Endpoints(a.ctx)
	if err != nil {
		return err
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

// needLists reports whether resolving args needs the lists: always in exact
// mode, and in substring mode unless every argument is id-shaped (those are
// used as given, with no request).
func needLists(mode alexa.Mode, args ...string) bool {
	if mode == alexa.MatchExact {
		return true
	}
	for _, arg := range args {
		if !alexa.LooksLikeID(arg) {
			return true
		}
	}
	return false
}

// endpointOf returns the endpoint half of a resolved device. An Alexa
// device that no endpoint carries cannot be a group member or be forgotten.
func endpointOf(arg string, d alexa.Device) (*alexa.Endpoint, error) {
	if d.Endpoint == nil {
		return nil, usagef("%q is the Alexa device %q (%s) but no smart-home endpoint carries that serial number; run `alexa devices list` and pass an endpoint id",
			arg, d.Alexa.AccountName, d.Alexa.SerialNumber)
	}
	return d.Endpoint, nil
}

// endpointLabel renders an endpoint target as `"name" (id)`, or just the id
// when the name is not known, followed by its Alexa device when that has a
// different name.
func endpointLabel(d alexa.Device) string {
	l := d.Endpoint.Key()
	if d.Endpoint.Name != "" {
		l = fmt.Sprintf("%q (%s)", d.Endpoint.Name, d.Endpoint.Key())
	}
	if n := d.AlexaName(); n != "" {
		l += fmt.Sprintf(", Alexa device %q (%s)", n, d.Alexa.SerialNumber)
	}
	return l
}

func groupLabel(g alexa.Group) string {
	if g.Name == "" {
		return g.ID
	}
	return fmt.Sprintf("%q (%s)", g.Name, g.ID)
}

// resolveEndpoint resolves one device argument that must be an endpoint.
func (a *app) resolveEndpoint(arg string, mode alexa.Mode) (alexa.Device, error) {
	var need alexa.Need
	if needLists(mode, arg) {
		need = alexa.NeedDevices
	}
	h, err := a.load(need)
	if err != nil {
		return alexa.Device{}, err
	}
	d, err := alexa.ResolveDevice(arg, h.Devices(), mode)
	if err != nil {
		return alexa.Device{}, err
	}
	if _, err := endpointOf(arg, d); err != nil {
		return alexa.Device{}, err
	}
	return d, nil
}

func runDevicesRename(a *app, args []string) error {
	arg, newName := args[0], args[1]
	// Both lists are always loaded, even for an id-shaped argument: an
	// Alexa device's serial number can look like a UUID.
	h, err := a.load(alexa.NeedDevices)
	if err != nil {
		return err
	}
	d, err := alexa.ResolveDevice(arg, h.Devices(), alexa.MatchSubstring)
	if err != nil {
		return err
	}
	// A device with an Alexa-device half is renamed with the REST call the
	// app uses; a plain endpoint with SetEndpointFriendlyName.
	if al := d.Alexa; al != nil {
		fmt.Fprintf(a.info(), "Renaming Alexa device %q (%s) to %q with PUT /api/devices-v2/device/%s\n",
			al.AccountName, al.SerialNumber, newName, al.SerialNumber)
		body, err := a.client.RenameAlexaDevice(a.ctx, *al, newName)
		if err != nil {
			return err
		}
		return a.done(body, "Renamed.")
	}
	fmt.Fprintf(a.info(), "Renaming endpoint %s to %q with SetEndpointFriendlyName (experimental)\n", endpointLabel(d), newName)
	data, err := a.client.SetEndpointFriendlyName(a.ctx, d.Endpoint.Key(), newName)
	if err != nil {
		return err
	}
	return a.done(data, "Renamed.")
}

func runDevicesForget(a *app, args []string) error {
	d, err := a.resolveEndpoint(args[0], alexa.MatchExact)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.info(), "Target endpoint: %s\n", endpointLabel(d))
	if err := a.confirm(fmt.Sprintf("forget endpoint %s (allowDmsBackedEndpoint=%t)", endpointLabel(d), a.opts.allowDMS)); err != nil {
		return err
	}
	data, err := a.client.ForgetEndpoint(a.ctx, d.Endpoint.Key(), a.opts.allowDMS)
	if err != nil {
		return err
	}
	return a.done(data, "Forgotten.")
}

func runDevicesDeregister(a *app, args []string) error {
	d, err := a.resolveEndpoint(args[0], alexa.MatchExact)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.info(), "Target endpoint: %s\n", endpointLabel(d))
	action := fmt.Sprintf("deregister endpoint %s (hard to undo)", endpointLabel(d))
	if a.opts.reason != nil {
		action = fmt.Sprintf("deregister endpoint %s with reason %q (hard to undo)", endpointLabel(d), *a.opts.reason)
	}
	if err := a.confirm(action); err != nil {
		return err
	}
	data, err := a.client.DeregisterEndpoint(a.ctx, d.Endpoint.Key(), a.opts.reason)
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

// groupTarget resolves a group argument and member arguments together. The
// lists both need are fetched concurrently in one load. mode sets how both
// may be matched; replace uses MatchExact because a wrong member silently
// drops every other device from the group.
func (a *app) groupTarget(group *string, members []string, mode alexa.Mode) (alexa.Group, []string, []string, error) {
	var need alexa.Need
	if group != nil && needLists(mode, *group) {
		need |= alexa.NeedGroups
	}
	if len(members) > 0 && needLists(mode, members...) {
		need |= alexa.NeedDevices
	}
	h, err := a.load(need)
	if err != nil {
		return alexa.Group{}, nil, nil, err
	}
	var g alexa.Group
	if group != nil {
		if g, err = alexa.ResolveGroup(*group, h.Groups, mode); err != nil {
			return alexa.Group{}, nil, nil, err
		}
	}
	devs := h.Devices()
	seen := map[string]bool{}
	var ids, labels []string
	for _, m := range members {
		d, err := alexa.ResolveDevice(m, devs, mode)
		if err != nil {
			return alexa.Group{}, nil, nil, err
		}
		e, err := endpointOf(m, d)
		if err != nil {
			return alexa.Group{}, nil, nil, err
		}
		if seen[e.Key()] {
			continue
		}
		seen[e.Key()] = true
		ids = append(ids, e.Key())
		labels = append(labels, endpointLabel(d))
	}
	return g, ids, labels, nil
}

func runGroupsCreate(a *app, args []string) error {
	_, ids, labels, err := a.groupTarget(nil, args[1:], alexa.MatchSubstring)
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
	g, _, _, err := a.groupTarget(&args[0], nil, alexa.MatchSubstring)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.info(), "Renaming group %s to %q\n", groupLabel(g), args[1])
	data, err := a.client.RenameGroup(a.ctx, g.ID, args[1])
	if err != nil {
		return err
	}
	return a.done(data, "Renamed.")
}

// groupMembers resolves the group and members of add, remove and replace
// and prints the resolved target.
func (a *app) groupMembers(verb string, args []string, mode alexa.Mode) (alexa.Group, []string, []string, error) {
	g, ids, labels, err := a.groupTarget(&args[0], args[1:], mode)
	if err != nil {
		return alexa.Group{}, nil, nil, err
	}
	fmt.Fprintf(a.info(), "Group: %s\n", groupLabel(g))
	if len(labels) == 0 {
		fmt.Fprintf(a.info(), "%s: (none)\n", verb)
	}
	for _, l := range labels {
		fmt.Fprintf(a.info(), "%s: %s\n", verb, l)
	}
	return g, ids, labels, nil
}

func runGroupsAdd(a *app, args []string) error {
	g, ids, _, err := a.groupMembers("Add", args, alexa.MatchSubstring)
	if err != nil {
		return err
	}
	data, err := a.client.AddToGroup(a.ctx, g.ID, ids)
	if err != nil {
		return err
	}
	return a.done(data, fmt.Sprintf("Added %d device(s).", len(ids)))
}

func runGroupsRemove(a *app, args []string) error {
	g, ids, _, err := a.groupMembers("Remove", args, alexa.MatchSubstring)
	if err != nil {
		return err
	}
	data, err := a.client.RemoveFromGroup(a.ctx, g.ID, ids)
	if err != nil {
		return err
	}
	return a.done(data, fmt.Sprintf("Removed %d device(s).", len(ids)))
}

func runGroupsReplace(a *app, args []string) error {
	g, ids, labels, err := a.groupMembers("Set member", args, alexa.MatchExact)
	if err != nil {
		return err
	}
	action := fmt.Sprintf("replace all members of group %s with: %s", groupLabel(g), strings.Join(labels, ", "))
	if len(ids) == 0 {
		action = fmt.Sprintf("remove every member from group %s", groupLabel(g))
	}
	if err := a.confirm(action); err != nil {
		return err
	}
	data, err := a.client.ReplaceGroupMembers(a.ctx, g.ID, ids)
	if err != nil {
		return err
	}
	return a.done(data, fmt.Sprintf("Group now has %d member(s).", len(ids)))
}

func runGroupsDelete(a *app, args []string) error {
	g, _, _, err := a.groupTarget(&args[0], nil, alexa.MatchExact)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.info(), "Target group: %s\n", groupLabel(g))
	if err := a.confirm(fmt.Sprintf("delete group %s", groupLabel(g))); err != nil {
		return err
	}
	data, err := a.client.DeleteGroup(a.ctx, g.ID)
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
