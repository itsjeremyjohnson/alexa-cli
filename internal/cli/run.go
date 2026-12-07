package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

// JSON models. Their field names are the documented schema (schema 1):
// a list prints {"schema":1,"<kind>":[...]}, and a write prints a
// writeResult. Unknown values are null, never omitted.

type deviceJSON struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Categories   []string `json:"categories"`
	Enabled      *bool    `json:"enabled"`
	Online       *bool    `json:"online"`
	Reachability *string  `json:"reachability"`
	Serial       *string  `json:"serial"`
	Family       *string  `json:"family"`
	// Groups is null when the groups were not loaded (--alexa).
	Groups []string `json:"groups"`
}

type refJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type groupJSON struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Members []refJSON `json:"members"`
}

type routineJSON struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Triggers []string `json:"triggers"`
}

// writeResult is what every write command prints with -o json.
type writeResult struct {
	Schema  int       `json:"schema"`
	Action  string    `json:"action"`
	Target  refJSON   `json:"target"`
	Members []refJSON `json:"members,omitempty"`
	// OK is true when Amazon accepted the change; a dry run is never OK.
	OK     bool `json:"ok"`
	DryRun bool `json:"dry_run,omitempty"`
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// written is a write command's result. raw is the mutation data for --raw;
// ok false marks a dry run.
func (a *app) written(target refJSON, members []refJSON, raw []byte, ok bool, msg string) *result {
	w := writeResult{Schema: schemaVersion, Action: a.cmd.name(), Target: target, Members: members, OK: ok, DryRun: !ok}
	if !ok {
		msg = "Dry run: nothing was sent."
	}
	return &result{Object: w, Raw: raw, Message: msg,
		Columns: []column{{Key: "action", Header: "ACTION"}, {Key: "id", Header: "ID"}, {Key: "name", Header: "NAME"}, {Key: "ok", Header: "OK"}},
		Rows:    [][]string{{w.Action, target.ID, target.Name, fmt.Sprint(ok)}}}
}

// dry is the result of a write that did not go ahead: nothing on a refusal
// (err), else the dry-run result.
func (a *app) dry(target refJSON, members []refJSON, err error) (*result, error) {
	if err != nil {
		return nil, err
	}
	return a.written(target, members, nil, false, ""), nil
}

func runEndpoints(a *app, _ []string) (*result, error) {
	u, body, err := a.client.WebsiteAPIURL(a.ctx)
	if err != nil {
		return nil, err
	}
	return &result{
		Object: struct {
			Schema        int    `json:"schema"`
			WebsiteAPIURL string `json:"website_api_url"`
		}{schemaVersion, u},
		Raw: body, Message: u,
		Columns: []column{{Key: "website_api_url", Header: "WEBSITE API URL"}}, Rows: [][]string{{u}},
	}, nil
}

// authCookie reports whether a cookie carries the session: session-id, the
// at-* access tokens (at-main on amazon.com) and csrf.
func authCookie(name string) bool {
	return name == "session-id" || name == "csrf" || strings.HasPrefix(name, "at-")
}

// earliestExpiry is the soonest expiry among the auth cookies sent, with
// that cookie's name. ok is false when there is none with a fixed expiry.
func earliestExpiry(cs []alexa.CookieMeta) (t time.Time, name string, ok bool) {
	for _, c := range cs {
		if !authCookie(c.Name) || c.Expires == 0 {
			continue
		}
		if e := time.Unix(c.Expires, 0); !ok || e.Before(t) {
			t, name, ok = e, c.Name, true
		}
	}
	return t, name, ok
}

// expiryWarnWithin is how close an auth cookie's expiry must be for every
// networked command to warn.
const expiryWarnWithin = 7 * 24 * time.Hour

// warnExpiry prints one advisory line when an auth cookie expires within
// expiryWarnWithin.
func (a *app) warnExpiry() {
	t, name, ok := earliestExpiry(a.client.Cookies())
	if !ok || t.Sub(now()) > expiryWarnWithin {
		return
	}
	fmt.Fprintf(a.stderr, "warning: the %s cookie expires %s (%s); sign in again and run alexa cookies import%s before then (Amazon may end the session at another time)\n",
		name, inDays(t.Sub(now())), t.UTC().Format("2006-01-02 15:04 MST"), a.settings.profileFlag())
}

func inDays(d time.Duration) string {
	days := int(d.Hours() / 24)
	switch {
	case d < 24*time.Hour:
		return "within a day"
	case days == 1:
		return "in 1 day"
	}
	return fmt.Sprintf("in %d days", days)
}

type authStatusJSON struct {
	Schema         int     `json:"schema"`
	OK             bool    `json:"ok"`
	Profile        *string `json:"profile"`
	Domain         string  `json:"domain"`
	CookieFile     *string `json:"cookie_file"`
	CookieCount    int     `json:"cookie_count"`
	CSRF           bool    `json:"csrf"`
	ImportedAt     *string `json:"imported_at"`
	EarliestExpiry *string `json:"earliest_expiry"`
	Read           bool    `json:"read"`
	WriteAuth      bool    `json:"write_auth"`
}

func runAuthStatus(a *app, _ []string) (*result, error) {
	cookies := a.client.Cookies()
	st := authStatusJSON{Schema: schemaVersion, Profile: nullable(a.settings.profile), Domain: a.client.Domain(),
		CookieFile: nullable(a.cookieFile), CookieCount: len(cookies), CSRF: a.client.HasCSRF()}
	lines := [][2]string{
		{"Profile", orDash(a.settings.profile)},
		{"Domain", st.Domain},
		{"Cookie file", orDash(a.cookieFile)},
		{"Cookies", fmt.Sprintf("%d", len(cookies))},
	}
	if st.CSRF {
		lines = append(lines, [2]string{"csrf", "present"})
	} else {
		lines = append(lines, [2]string{"csrf", "missing; commands that POST will refuse to run"})
	}
	imported := "-"
	if !a.cookieMod.IsZero() {
		s := a.cookieMod.UTC().Format(time.RFC3339)
		st.ImportedAt = &s
		imported = fmt.Sprintf("%s (%s ago)", a.cookieMod.UTC().Format("2006-01-02 15:04 MST"), roughAge(now().Sub(a.cookieMod)))
	}
	lines = append(lines, [2]string{"Imported", imported})
	expiry := "no fixed expiry (session cookies)"
	if t, name, ok := earliestExpiry(cookies); ok {
		s := t.UTC().Format(time.RFC3339)
		st.EarliestExpiry = &s
		expiry = fmt.Sprintf("%s (%s), the %s cookie", t.UTC().Format("2006-01-02 15:04 MST"), inDays(t.Sub(now())), name)
	}
	lines = append(lines, [2]string{"Expires", expiry})

	var firstErr error
	if err := a.client.CheckSession(a.ctx); err != nil {
		firstErr = err
		lines = append(lines, [2]string{"Read", "failed"})
	} else {
		st.Read = true
		lines = append(lines, [2]string{"Read", "ok"})
	}
	switch {
	case !st.Read:
		lines = append(lines, [2]string{"Write-auth", "not checked"})
	case !st.CSRF:
		lines = append(lines, [2]string{"Write-auth", "not checked (no csrf cookie)"})
		firstErr = &authError{fmt.Sprintf("no csrf cookie; commands that POST will refuse to run. Sign in again:\n%s", signInSteps(st.Domain, a.settings))}
	default:
		if err := a.client.CheckGraphQL(a.ctx); err != nil {
			firstErr = err
			lines = append(lines, [2]string{"Write-auth", "failed"})
		} else {
			st.WriteAuth = true
			lines = append(lines, [2]string{"Write-auth", "ok"})
		}
	}
	st.OK = st.Read && st.WriteAuth
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%-12s %s", l[0]+":", l[1])
	}
	return &result{Object: st, Message: b.String(),
		Columns: []column{{Key: "ok", Header: "OK"}, {Key: "read", Header: "READ"}, {Key: "write_auth", Header: "WRITE-AUTH"}, {Key: "csrf", Header: "CSRF"}},
		Rows:    [][]string{{fmt.Sprint(st.OK), fmt.Sprint(st.Read), fmt.Sprint(st.WriteAuth), fmt.Sprint(st.CSRF)}},
	}, firstErr
}

func roughAge(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

// isTrigger reports whether an endpoint is a routine or scene shim rather
// than a device.
func isTrigger(e alexa.Endpoint) bool {
	for _, c := range e.Categories {
		if c == "SCENE_TRIGGER" || c == "ACTIVITY_TRIGGER" {
			return true
		}
	}
	return false
}

func hasCategory(e alexa.Endpoint, cat string) bool {
	for _, c := range e.Categories {
		if strings.EqualFold(c, cat) {
			return true
		}
	}
	return false
}

func runDevicesList(a *app, _ []string) (*result, error) {
	o := a.opts
	if o.raw && (o.all || o.category != "" || o.group != "" || o.name != "" || o.offline) {
		return nil, usagef("--raw prints Amazon's body as it is; filters do not apply to it")
	}
	if o.alexa {
		if o.category != "" || o.group != "" || o.all {
			return nil, usagef("--category, --group and --all apply to endpoints, not to --alexa")
		}
		return alexaDevicesList(a)
	}
	if o.offline {
		return nil, usagef("--offline needs --alexa: only Alexa devices report whether they are online")
	}
	if o.raw {
		eps, data, err := a.client.EndpointsFull(a.ctx)
		if err != nil {
			return nil, err
		}
		a.loader.Remember(alexa.NeedEndpoints, alexa.Home{Endpoints: eps})
		return &result{Raw: data}, nil
	}
	need := alexa.NeedEndpoints
	f := o.outputFormat()
	// The groups cost one more concurrent request, so they are fetched only
	// when the output shows them or a filter needs them.
	withGroups := f != "table" && f != "ids" || o.group != "" || containsString(o.fields, "groups")
	if withGroups {
		need |= alexa.NeedGroups
	}
	h, err := a.refresh(need)
	if err != nil {
		return nil, err
	}
	var inGroup map[string]bool
	if o.group != "" {
		g, err := alexa.ResolveGroup(o.group, h.Groups, alexa.MatchSubstring)
		if err != nil {
			return nil, err
		}
		inGroup = map[string]bool{}
		for _, m := range g.Members {
			inGroup[m] = true
		}
	}
	groupsOf := map[string][]string{}
	for _, g := range h.Groups {
		for _, m := range g.Members {
			groupsOf[m] = append(groupsOf[m], g.Name)
		}
	}
	res := &result{Kind: "devices", Columns: []column{
		{Key: "name", Header: "NAME"},
		{Key: "id", Header: "ID", Short: true},
		{Key: "kind", Header: "KIND", Wide: true},
		{Key: "enabled", Header: "ENABLED", Status: true},
		{Key: "reachability", Header: "REACHABILITY", Wide: true},
		{Key: "serial", Header: "SERIAL", Wide: true},
		{Key: "groups", Header: "GROUPS", Wide: true},
		{Key: "categories", Header: "CATEGORIES"},
	}}
	hidden := 0
	for _, e := range h.Endpoints {
		switch {
		case o.category != "" && !hasCategory(e, o.category):
			continue
		case o.name != "" && !strings.Contains(strings.ToLower(e.Name), strings.ToLower(o.name)):
			continue
		case inGroup != nil && !inGroup[e.Key()] && !inGroup[e.ID]:
			continue
		case !o.all && o.category == "" && isTrigger(e):
			hidden++
			continue
		}
		var groups []string
		if withGroups {
			groups = nonNil(append(groupsOf[e.Key()], groupsOf[e.ID]...))
			if e.ID == e.Key() {
				groups = nonNil(groupsOf[e.Key()])
			}
		}
		res.Items = append(res.Items, deviceJSON{ID: e.Key(), Name: e.Name, Kind: "endpoint", Categories: nonNil(e.Categories),
			Enabled: e.Enabled, Reachability: nullable(e.Reachability), Serial: nullable(e.SerialNumber), Groups: groups})
		groupCell := "-"
		if withGroups {
			groupCell = orDash(strings.Join(groups, ", "))
		}
		res.Rows = append(res.Rows, []string{orDash(e.Name), orDash(e.Key()), "endpoint", boolCell(e.Enabled),
			orDash(e.Reachability), orDash(e.SerialNumber), groupCell, orDash(strings.Join(e.Categories, ","))})
	}
	if hidden > 0 {
		res.Footer = fmt.Sprintf("%d scene/activity triggers hidden; use --all", hidden)
	}
	return res, nil
}

func alexaDevicesList(a *app) (*result, error) {
	var devs []alexa.AlexaDevice
	if a.opts.raw {
		d, body, err := a.client.AlexaDevices(a.ctx)
		if err != nil {
			return nil, err
		}
		a.loader.Remember(alexa.NeedAlexaDevices, alexa.Home{AlexaDevices: d})
		return &result{Raw: body}, nil
	}
	h, err := a.refresh(alexa.NeedAlexaDevices)
	if err != nil {
		return nil, err
	}
	devs = h.AlexaDevices
	res := &result{Kind: "devices", Columns: []column{
		{Key: "name", Header: "NAME"},
		{Key: "family", Header: "FAMILY"},
		{Key: "online", Header: "ONLINE", Status: true},
		{Key: "kind", Header: "KIND", Wide: true},
		{Key: "serial", Header: "SERIAL", Wide: true},
		{Key: "id", Header: "ID", Short: true},
	}}
	for _, d := range devs {
		if a.opts.name != "" && !strings.Contains(strings.ToLower(d.AccountName), strings.ToLower(a.opts.name)) {
			continue
		}
		if a.opts.offline && (d.Online == nil || *d.Online) {
			continue
		}
		res.Items = append(res.Items, deviceJSON{ID: d.SerialNumber, Name: d.AccountName, Kind: "alexa", Categories: []string{},
			Online: d.Online, Serial: nullable(d.SerialNumber), Family: nullable(d.DeviceFamily)})
		res.Rows = append(res.Rows, []string{orDash(d.AccountName), orDash(d.DeviceFamily), boolCell(d.Online), "alexa",
			orDash(d.SerialNumber), orDash(d.SerialNumber)})
	}
	return res, nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// needLists reports whether resolving args needs the lists: always in exact
// mode or a dry run, and in substring mode unless every argument is
// id-shaped (those are used as given, with no request).
func (a *app) needLists(mode alexa.Mode, args ...string) bool {
	if mode == alexa.MatchExact || a.opts.dryRun {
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

func memberLabel(id, name string) string {
	if name == "" {
		return id
	}
	return fmt.Sprintf("%q (%s)", name, id)
}

// withHome loads the lists in need, through the cache, and runs resolve on
// them. When resolve fails to match a name against cached lists, the lists
// are fetched again once and resolve runs again, so a device added since
// the cache was written is still found.
func (a *app) withHome(need alexa.Need, resolve func(h *alexa.Home) error) (*alexa.Home, error) {
	h, err := a.load(need)
	if err != nil {
		return nil, err
	}
	err = resolve(h)
	var re *alexa.ResolveError
	if errors.As(err, &re) && !h.CachedAt.IsZero() {
		if h, err = a.refresh(need); err != nil {
			return nil, err
		}
		err = resolve(h)
	}
	return h, err
}

// resolveEndpoint resolves one device argument that must be an endpoint.
func (a *app) resolveEndpoint(arg string, mode alexa.Mode) (alexa.Device, *alexa.Home, error) {
	var need alexa.Need
	if a.needLists(mode, arg) {
		need = alexa.NeedDevices
	}
	var d alexa.Device
	h, err := a.withHome(need, func(h *alexa.Home) (err error) {
		d, err = alexa.ResolveDevice(arg, h.Devices(), mode)
		return err
	})
	if err != nil {
		return alexa.Device{}, nil, err
	}
	if _, err := endpointOf(arg, d); err != nil {
		return alexa.Device{}, nil, err
	}
	return d, h, nil
}

// removeEndpoint drops an endpoint from the held and cached lists.
func removeEndpoint(key string) func(*alexa.Home) {
	return func(h *alexa.Home) {
		var out []alexa.Endpoint
		for _, e := range h.Endpoints {
			if e.Key() != key {
				out = append(out, e)
			}
		}
		h.Endpoints = out
	}
}

// step is one planned write: what was resolved, the lines that describe
// it, and the call that makes it. Planning sends no write, so a batch can
// plan every line before changing anything.
type step struct {
	target  refJSON
	members []refJSON
	// lines are printed before the change, such as the target and the
	// member diff.
	lines []string
	// action completes "Would <action>." and the confirmation prompt.
	action string
	// confirm is the text a destructive command asks the user to type.
	confirm string
	// apply sends the change, updates the held and cached lists, and
	// returns Amazon's data for --raw and the success message.
	apply func() (raw []byte, msg string, err error)
}

// planned turns a planner into a command's Run: plan, print the plan,
// confirm, apply.
func planned(plan func(a *app, args []string) (*step, error)) func(a *app, args []string) (*result, error) {
	return func(a *app, args []string) (*result, error) {
		s, err := plan(a, args)
		if err != nil {
			return nil, err
		}
		for _, l := range s.lines {
			fmt.Fprintln(a.info(), l)
		}
		if ok, err := a.proceed(s.action, s.confirm); !ok {
			return a.dry(s.target, s.members, err)
		}
		raw, msg, err := s.apply()
		if err != nil {
			return nil, err
		}
		return a.written(s.target, s.members, raw, true, msg), nil
	}
}

func planDevicesRename(a *app, args []string) (*step, error) {
	arg, newName := args[0], args[1]
	// Both lists are always loaded, even for an id-shaped argument: an
	// Alexa device's serial number can look like a UUID.
	var d alexa.Device
	h, err := a.withHome(alexa.NeedDevices, func(h *alexa.Home) (err error) {
		d, err = alexa.ResolveDevice(arg, h.Devices(), alexa.MatchSubstring)
		return err
	})
	if err != nil {
		return nil, err
	}
	target := refJSON{ID: d.ID(), Name: d.Name()}
	// A device with an Alexa-device half is renamed with the REST call the
	// app uses; a plain endpoint with SetEndpointFriendlyName.
	if al := d.Alexa; al != nil {
		return &step{target: target,
			lines: []string{fmt.Sprintf("Renaming Alexa device %q (%s) to %q with PUT /api/devices-v2/device/%s%s",
				al.AccountName, al.SerialNumber, newName, al.SerialNumber, cacheAge(h))},
			action: fmt.Sprintf("rename Alexa device %q to %q", al.AccountName, newName),
			apply: func() ([]byte, string, error) {
				body, err := a.client.RenameAlexaDevice(a.ctx, *al, newName)
				if err != nil {
					return nil, "", err
				}
				renameAlexaDevice(a, al.SerialNumber, newName)
				return body, "Renamed.", nil
			}}, nil
	}
	key := d.Endpoint.Key()
	return &step{target: target,
		lines:  []string{fmt.Sprintf("Renaming endpoint %s to %q with SetEndpointFriendlyName (experimental)%s", endpointLabel(d), newName, cacheAge(h))},
		action: fmt.Sprintf("rename endpoint %s to %q", endpointLabel(d), newName),
		apply: func() ([]byte, string, error) {
			data, err := a.client.SetEndpointFriendlyName(a.ctx, key, newName)
			if err != nil {
				return nil, "", err
			}
			a.loader.Update(alexa.NeedEndpoints, func(h *alexa.Home) {
				out := append([]alexa.Endpoint(nil), h.Endpoints...)
				for i := range out {
					if out[i].Key() == key {
						out[i].Name = newName
					}
				}
				h.Endpoints = out
			})
			return data, "Renamed.", nil
		}}, nil
}

// renameAlexaDevice records a successful Alexa-device rename in the held
// and cached lists.
func renameAlexaDevice(a *app, serial, newName string) {
	a.loader.Update(alexa.NeedAlexaDevices, func(h *alexa.Home) {
		out := append([]alexa.AlexaDevice(nil), h.AlexaDevices...)
		for i := range out {
			if out[i].SerialNumber == serial {
				out[i].AccountName = newName
			}
		}
		h.AlexaDevices = out
	})
	// Amazon may rename the linked endpoint too; fetch it next time.
	a.loader.Invalidate(alexa.NeedEndpoints)
}

func runDevicesForget(a *app, args []string) (*result, error) {
	d, h, err := a.resolveEndpoint(args[0], alexa.MatchExact)
	if err != nil {
		return nil, err
	}
	target := refJSON{ID: d.Endpoint.Key(), Name: d.Name()}
	fmt.Fprintf(a.info(), "Target endpoint: %s%s\n", endpointLabel(d), cacheAge(h))
	if ok, err := a.proceed(fmt.Sprintf("forget endpoint %s (allowDmsBackedEndpoint=%t)", endpointLabel(d), a.opts.allowDMS), ""); !ok {
		return a.dry(target, nil, err)
	}
	data, err := a.client.ForgetEndpoint(a.ctx, d.Endpoint.Key(), a.opts.allowDMS)
	if err != nil {
		return nil, err
	}
	a.loader.Update(alexa.NeedEndpoints, removeEndpoint(d.Endpoint.Key()))
	return a.written(target, nil, data, true, "Forgotten."), nil
}

func runDevicesDeregister(a *app, args []string) (*result, error) {
	d, h, err := a.resolveEndpoint(args[0], alexa.MatchExact)
	if err != nil {
		return nil, err
	}
	target := refJSON{ID: d.Endpoint.Key(), Name: d.Name()}
	fmt.Fprintf(a.info(), "Target endpoint: %s%s\n", endpointLabel(d), cacheAge(h))
	action := fmt.Sprintf("deregister endpoint %s (hard to undo)", endpointLabel(d))
	if a.opts.reason != nil {
		action = fmt.Sprintf("deregister endpoint %s with reason %q (hard to undo)", endpointLabel(d), *a.opts.reason)
	}
	if ok, err := a.proceed(action, firstNonEmpty(d.Name(), d.Endpoint.Key())); !ok {
		return a.dry(target, nil, err)
	}
	data, err := a.client.DeregisterEndpoint(a.ctx, d.Endpoint.Key(), a.opts.reason)
	if err != nil {
		return nil, err
	}
	a.loader.Update(alexa.NeedEndpoints, removeEndpoint(d.Endpoint.Key()))
	return a.written(target, nil, data, true, "Deregistered."), nil
}

func runDevicesDiscover(a *app, _ []string) (*result, error) {
	fmt.Fprintln(a.info(), "Starting device discovery (POST /api/phoenix/discovery)")
	if ok, err := a.proceed("start device discovery", ""); !ok {
		return a.written(refJSON{}, nil, nil, false, ""), err
	}
	if err := a.client.Discover(a.ctx); err != nil {
		return nil, err
	}
	a.loader.Invalidate(alexa.NeedEndpoints)
	return a.written(refJSON{}, nil, nil, true, "Discovery started."), nil
}

func runGroupsList(a *app, _ []string) (*result, error) {
	var groups []alexa.Group
	if a.opts.raw {
		gs, data, err := a.client.Groups(a.ctx)
		if err != nil {
			return nil, err
		}
		a.loader.Remember(alexa.NeedGroups, alexa.Home{Groups: gs})
		return &result{Raw: data}, nil
	}
	h, err := a.refresh(alexa.NeedGroups)
	if err != nil {
		return nil, err
	}
	groups = h.Groups
	res := &result{Kind: "groups", Columns: []column{
		{Key: "name", Header: "NAME"},
		{Key: "id", Header: "ID", Short: true},
		{Key: "count", Header: "COUNT"},
		{Key: "member_ids", Header: "MEMBER IDS", Wide: true},
		{Key: "members", Header: "MEMBERS"},
	}}
	for _, g := range groups {
		names := make([]string, len(g.MemberNames))
		members := make([]refJSON, len(g.Members))
		for i, n := range g.MemberNames {
			names[i] = orDash(n)
			members[i] = refJSON{ID: g.Members[i], Name: n}
		}
		res.Items = append(res.Items, groupJSON{ID: g.ID, Name: g.Name, Members: members})
		res.Rows = append(res.Rows, []string{orDash(g.Name), orDash(g.ID), fmt.Sprint(len(g.Members)),
			orDash(strings.Join(g.Members, ",")), orDash(strings.Join(names, ", "))})
	}
	return res, nil
}

// groupTarget resolves a group argument and member arguments together. The
// lists both need are fetched concurrently in one load. mode sets how both
// may be matched; replace uses MatchExact because a wrong member silently
// drops every other device from the group. known reports whether the
// group's current members came from a list.
type groupTarget struct {
	group   alexa.Group
	known   bool
	members []refJSON
	labels  []string
	home    *alexa.Home
}

func (a *app) groupTarget(group *string, members []string, mode alexa.Mode) (groupTarget, error) {
	var need alexa.Need
	if group != nil && a.needLists(mode, *group) {
		need |= alexa.NeedGroups
	}
	if len(members) > 0 && a.needLists(mode, members...) {
		need |= alexa.NeedDevices
	}
	var t groupTarget
	h, err := a.withHome(need, func(h *alexa.Home) error {
		t = groupTarget{known: need&alexa.NeedGroups != 0}
		if group != nil {
			g, err := alexa.ResolveGroup(*group, h.Groups, mode)
			if err != nil {
				return err
			}
			t.group = g
			found := false
			for _, x := range h.Groups {
				found = found || x.ID == g.ID
			}
			t.known = t.known && found
		}
		devs := h.Devices()
		seen := map[string]bool{}
		for _, m := range members {
			d, err := alexa.ResolveDevice(m, devs, mode)
			if err != nil {
				return err
			}
			e, err := endpointOf(m, d)
			if err != nil {
				return err
			}
			if seen[e.Key()] {
				continue
			}
			seen[e.Key()] = true
			t.members = append(t.members, refJSON{ID: e.Key(), Name: d.Name()})
			t.labels = append(t.labels, endpointLabel(d))
		}
		return nil
	})
	t.home = h
	return t, err
}

func planGroupsCreate(a *app, args []string) (*step, error) {
	t, err := a.groupTarget(nil, args[1:], alexa.MatchSubstring)
	if err != nil {
		return nil, err
	}
	s := &step{target: refJSON{Name: args[0]}, members: t.members,
		lines:  []string{fmt.Sprintf("Creating group %q%s", args[0], cacheAge(t.home))},
		action: fmt.Sprintf("create group %q with %d member(s)", args[0], len(t.members))}
	for _, l := range t.labels {
		s.lines = append(s.lines, "Member: "+l)
	}
	s.apply = func() ([]byte, string, error) {
		ids := memberIDs(t.members)
		data, err := a.client.CreateGroup(a.ctx, args[0], ids)
		if err != nil {
			return nil, "", err
		}
		s.target.ID = alexa.CreatedGroupID(data)
		names := make([]string, len(t.members))
		for i, m := range t.members {
			names[i] = m.Name
		}
		a.loader.Update(alexa.NeedGroups, func(h *alexa.Home) {
			h.Groups = append(append([]alexa.Group(nil), h.Groups...), alexa.Group{ID: s.target.ID, Name: args[0], Members: ids, MemberNames: names})
		})
		return data, fmt.Sprintf("Created group %s.", s.target.ID), nil
	}
	return s, nil
}

func memberIDs(ms []refJSON) []string {
	ids := make([]string, len(ms))
	for i, m := range ms {
		ids[i] = m.ID
	}
	return ids
}

// patchGroup applies f to the group with id in the held and cached lists.
func (a *app) patchGroup(id string, f func(g *alexa.Group)) {
	a.loader.Update(alexa.NeedGroups, func(h *alexa.Home) {
		out := append([]alexa.Group(nil), h.Groups...)
		for i := range out {
			if out[i].ID == id {
				f(&out[i])
			}
		}
		h.Groups = out
	})
}

func planGroupsRename(a *app, args []string) (*step, error) {
	t, err := a.groupTarget(&args[0], nil, alexa.MatchSubstring)
	if err != nil {
		return nil, err
	}
	g := t.group
	return &step{target: refJSON{ID: g.ID, Name: g.Name},
		lines:  []string{fmt.Sprintf("Renaming group %s to %q%s", groupLabel(g), args[1], cacheAge(t.home))},
		action: fmt.Sprintf("rename group %s to %q", groupLabel(g), args[1]),
		apply: func() ([]byte, string, error) {
			data, err := a.client.RenameGroup(a.ctx, g.ID, args[1])
			if err != nil {
				return nil, "", err
			}
			a.patchGroup(g.ID, func(g *alexa.Group) { g.Name = args[1] })
			return data, "Renamed.", nil
		}}, nil
}

// memberDiff prints how a group's members change: "+" for added, "-" for
// removed and "=" for kept, current members first. When the current
// members are not known (the group was given by id and not listed), only
// the given members are printed.
func memberDiff(t groupTarget, op string) []string {
	var lines []string
	given := map[string]bool{}
	for _, m := range t.members {
		given[m.ID] = true
	}
	current := map[string]bool{}
	if t.known {
		for i, id := range t.group.Members {
			current[id] = true
			mark := "="
			if given[id] && op == "remove" || !given[id] && op == "replace" {
				mark = "-"
			}
			lines = append(lines, mark+" "+memberLabel(id, t.group.MemberNames[i]))
		}
	}
	for i, m := range t.members {
		if current[m.ID] {
			continue
		}
		mark := "+"
		if op == "remove" {
			mark = "-"
			if t.known {
				lines = append(lines, "  "+t.labels[i]+" is not a member")
				continue
			}
		}
		lines = append(lines, mark+" "+t.labels[i])
	}
	return lines
}

// groupMembers resolves the group and members of add, remove and replace
// and returns the group line and the member diff.
func (a *app) groupMembers(op string, args []string, mode alexa.Mode) (groupTarget, []string, error) {
	t, err := a.groupTarget(&args[0], args[1:], mode)
	if err != nil {
		return t, nil, err
	}
	lines := append([]string{fmt.Sprintf("Group: %s%s", groupLabel(t.group), cacheAge(t.home))}, memberDiff(t, op)...)
	return t, lines, nil
}

func planGroupsAdd(a *app, args []string) (*step, error) {
	t, lines, err := a.groupMembers("add", args, alexa.MatchSubstring)
	if err != nil {
		return nil, err
	}
	return &step{target: refJSON{ID: t.group.ID, Name: t.group.Name}, members: t.members, lines: lines,
		action: fmt.Sprintf("add %d device(s) to group %s", len(t.members), groupLabel(t.group)),
		apply:  func() ([]byte, string, error) { return a.addToGroup(t) }}, nil
}

func (a *app) addToGroup(t groupTarget) ([]byte, string, error) {
	data, err := a.client.AddToGroup(a.ctx, t.group.ID, memberIDs(t.members))
	if err != nil {
		return nil, "", err
	}
	a.patchGroup(t.group.ID, func(g *alexa.Group) {
		have := map[string]bool{}
		for _, id := range g.Members {
			have[id] = true
		}
		ids, names := append([]string(nil), g.Members...), append([]string(nil), g.MemberNames...)
		for _, m := range t.members {
			if !have[m.ID] {
				ids, names = append(ids, m.ID), append(names, m.Name)
			}
		}
		g.Members, g.MemberNames = ids, names
	})
	return data, fmt.Sprintf("Added %d device(s).", len(t.members)), nil
}

func planGroupsRemove(a *app, args []string) (*step, error) {
	t, lines, err := a.groupMembers("remove", args, alexa.MatchSubstring)
	if err != nil {
		return nil, err
	}
	return &step{target: refJSON{ID: t.group.ID, Name: t.group.Name}, members: t.members, lines: lines,
		action: fmt.Sprintf("remove %d device(s) from group %s", len(t.members), groupLabel(t.group)),
		apply:  func() ([]byte, string, error) { return a.removeFromGroup(t) }}, nil
}

func (a *app) removeFromGroup(t groupTarget) ([]byte, string, error) {
	data, err := a.client.RemoveFromGroup(a.ctx, t.group.ID, memberIDs(t.members))
	if err != nil {
		return nil, "", err
	}
	drop := map[string]bool{}
	for _, m := range t.members {
		drop[m.ID] = true
	}
	a.patchGroup(t.group.ID, func(g *alexa.Group) {
		var ids, names []string
		for i, id := range g.Members {
			if !drop[id] {
				ids, names = append(ids, id), append(names, g.MemberNames[i])
			}
		}
		g.Members, g.MemberNames = ids, names
	})
	return data, fmt.Sprintf("Removed %d device(s).", len(t.members)), nil
}

func runGroupsReplace(a *app, args []string) (*result, error) {
	t, lines, err := a.groupMembers("replace", args, alexa.MatchExact)
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		fmt.Fprintln(a.info(), l)
	}
	g := t.group
	target := refJSON{ID: g.ID, Name: g.Name}
	action := fmt.Sprintf("replace all members of group %s with: %s", groupLabel(g), strings.Join(t.labels, ", "))
	if len(t.members) == 0 {
		action = fmt.Sprintf("remove every member from group %s", groupLabel(g))
	}
	if ok, err := a.proceed(action, firstNonEmpty(g.Name, g.ID)); !ok {
		return a.dry(target, t.members, err)
	}
	ids := memberIDs(t.members)
	data, err := a.client.ReplaceGroupMembers(a.ctx, g.ID, ids)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(t.members))
	for i, m := range t.members {
		names[i] = m.Name
	}
	a.patchGroup(g.ID, func(g *alexa.Group) { g.Members, g.MemberNames = ids, names })
	return a.written(target, t.members, data, true, fmt.Sprintf("Group now has %d member(s).", len(ids))), nil
}

func runGroupsDelete(a *app, args []string) (*result, error) {
	t, err := a.groupTarget(&args[0], nil, alexa.MatchExact)
	if err != nil {
		return nil, err
	}
	g := t.group
	target := refJSON{ID: g.ID, Name: g.Name}
	fmt.Fprintf(a.info(), "Target group: %s%s\n", groupLabel(g), cacheAge(t.home))
	if ok, err := a.proceed(fmt.Sprintf("delete group %s", groupLabel(g)), firstNonEmpty(g.Name, g.ID)); !ok {
		return a.dry(target, nil, err)
	}
	data, err := a.client.DeleteGroup(a.ctx, g.ID)
	if err != nil {
		return nil, err
	}
	a.loader.Update(alexa.NeedGroups, func(h *alexa.Home) {
		var out []alexa.Group
		for _, x := range h.Groups {
			if x.ID != g.ID {
				out = append(out, x)
			}
		}
		h.Groups = out
	})
	return a.written(target, nil, data, true, "Deleted."), nil
}

func runRoutinesList(a *app, _ []string) (*result, error) {
	rs, body, err := a.client.Routines(a.ctx)
	if err != nil {
		return nil, err
	}
	if len(rs) >= alexa.RoutinesPageLimit {
		fmt.Fprintf(a.stderr, "warning: Amazon returned %d routines, the most one request returns; the list may be incomplete\n", len(rs))
	}
	res := &result{Kind: "routines", Raw: body, Columns: []column{
		{Key: "name", Header: "NAME"},
		{Key: "status", Header: "STATUS", Status: true},
		{Key: "id", Header: "ID", Short: true},
		{Key: "triggers", Header: "TRIGGER"},
	}}
	for _, r := range rs {
		res.Items = append(res.Items, routineJSON{ID: r.AutomationID, Name: r.Name, Status: r.Status, Triggers: nonNil(r.Triggers)})
		res.Rows = append(res.Rows, []string{orDash(r.Name), orDash(r.Status), orDash(r.AutomationID), orDash(strings.Join(r.Triggers, "; "))})
	}
	return res, nil
}

func runRoutinesDelete(a *app, args []string) (*result, error) {
	id := args[0]
	target := refJSON{ID: id}
	fmt.Fprintf(a.info(), "Target routine: %s\n", id)
	if ok, err := a.proceed(fmt.Sprintf("delete routine %s (experimental)", id), id); !ok {
		return a.dry(target, nil, err)
	}
	data, err := a.client.DeleteRoutine(a.ctx, id)
	if err != nil {
		return nil, err
	}
	return a.written(target, nil, data, true, "Deleted."), nil
}

// cookieFileMode warns, as ssh does, when the cookie file can be read by
// other users.
func cookieFileMode(path string, st os.FileInfo, warn func(string)) {
	if m := st.Mode().Perm(); m&0o077 != 0 {
		warn(fmt.Sprintf("warning: %s is readable by other users (mode %04o); run chmod 600 %s", path, m, path))
	}
}
