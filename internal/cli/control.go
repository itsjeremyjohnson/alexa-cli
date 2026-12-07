package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

// Smart-home control (on, off, light) and Do Not Disturb (dnd). All of it
// is experimental: the requests come from alexapy and alexa-remote2, not
// from Amazon documentation.

// verifyDelay is how long --verify waits before reading the state back,
// so Amazon's reported state has caught up.
var verifyDelay = 2 * time.Second

// colorNames are the names --color accepts, as hue in degrees and
// saturation; brightness is always 1.
var colorNames = map[string]alexa.Color{
	"red": {Hue: 0, Saturation: 1}, "orange": {Hue: 30, Saturation: 1}, "yellow": {Hue: 60, Saturation: 1},
	"green": {Hue: 120, Saturation: 1}, "cyan": {Hue: 180, Saturation: 1}, "blue": {Hue: 240, Saturation: 1},
	"purple": {Hue: 270, Saturation: 1}, "magenta": {Hue: 300, Saturation: 1}, "pink": {Hue: 330, Saturation: 0.5},
	"white": {Hue: 0, Saturation: 0},
}

func colorNameList() string {
	return "red, orange, yellow, green, cyan, blue, purple, magenta, pink, white"
}

// parseColor reads a color name or "H,S,B": hue 0 to 360, saturation and
// brightness 0 to 1.
func parseColor(v string) (alexa.Color, error) {
	if c, ok := colorNames[strings.ToLower(strings.TrimSpace(v))]; ok {
		c.Brightness = 1
		return c, nil
	}
	parts := strings.Split(v, ",")
	if len(parts) != 3 {
		return alexa.Color{}, usagef("--color takes a name (%s) or H,S,B such as 240,1,0.5, not %q", colorNameList(), v)
	}
	var f [3]float64
	for i, p := range parts {
		n, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return alexa.Color{}, usagef("--color %q: %q is not a number", v, p)
		}
		f[i] = n
	}
	if f[0] < 0 || f[0] > 360 || f[1] < 0 || f[1] > 1 || f[2] < 0 || f[2] > 1 {
		return alexa.Color{}, usagef("--color %q: hue is 0 to 360, saturation and brightness 0 to 1", v)
	}
	return alexa.Color{Hue: f[0], Saturation: f[1], Brightness: f[2]}, nil
}

func intFlag(name string, lo, hi int, set func(o *options, n int)) func(o *options, v string) error {
	return func(o *options, v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n < lo || n > hi {
			return usagef("--%s takes a whole number from %d to %d, not %q", name, lo, hi, v)
		}
		set(o, n)
		return nil
	}
}

var (
	flagBrightness = valueFlag("brightness", "1-100", "set brightness in percent",
		intFlag("brightness", 1, 100, func(o *options, n int) { o.brightness = &n }))
	flagColor = valueFlag("color", "NAME|H,S,B", "set a color: "+colorNameList()+", or hue 0-360, saturation and brightness 0-1",
		func(o *options, v string) error { o.color = v; return nil })
	flagKelvin = valueFlag("kelvin", "K", "set the color temperature, 1000 to 10000 (2700 is warm white)",
		intFlag("kelvin", 1000, 10000, func(o *options, n int) { o.kelvin = &n }))
	flagVerify = boolFlag("verify", "after the change, read the state back and exit 1 unless it matches",
		func(o *options) { o.verify = true })
	// flagAllEchos sets the same option as flagAll, with help for dnd.
	flagAllEchos = boolFlag("all", "every device that reports Do Not Disturb", func(o *options) { o.all = true })
)

// endpointRefs labels endpoints for output and messages.
func endpointRefs(eps []alexa.Endpoint) ([]refJSON, map[string]string) {
	refs := make([]refJSON, len(eps))
	names := map[string]string{}
	for i, e := range eps {
		refs[i] = refJSON{ID: e.Key(), Name: e.Name}
		names[e.Key()] = e.Name
	}
	return refs, names
}

// writeTarget is a write's target and members: the one target, or "N
// <kind>" with every target as a member.
func writeTarget(refs []refJSON, kind string) (refJSON, []refJSON) {
	if len(refs) == 1 {
		return refs[0], nil
	}
	return refJSON{Name: fmt.Sprintf("%d %s", len(refs), kind)}, refs
}

// featureStep plans one setEndpointFeatures call for the endpoints args
// name. Each endpoint gets a line "<verb>: <endpoint>", and the action is
// "<verb> N endpoint(s)<detail>". reqs builds the requests for one
// endpoint; wantPower is the power --verify expects.
func (a *app) featureStep(args []string, verb, detail string, reqs func(id string) []alexa.FeatureRequest, wantPower string) (*step, error) {
	eps, h, err := a.stateTargets(args)
	if err != nil {
		return nil, err
	}
	if len(eps) == 0 {
		return nil, usagef("no endpoint matches; see alexa devices list")
	}
	refs, names := endpointRefs(eps)
	var all []alexa.FeatureRequest
	var lines []string
	for i, e := range eps {
		all = append(all, reqs(e.Key())...)
		suffix := ""
		if i == 0 {
			suffix = cacheAge(h)
		}
		lines = append(lines, fmt.Sprintf("%s%s: %s%s", upperFirst(verb), detail, memberLabel(e.Key(), e.Name), suffix))
	}
	if a.opts.dryRun {
		vars, _ := json.Marshal(map[string]any{"setEndpointFeaturesInput": map[string]any{"featureControlRequests": all}})
		lines = append(lines, "setEndpointFeatures variables: "+string(vars))
	}
	target, members := writeTarget(refs, "endpoints")
	return &step{target: target, members: members, lines: lines,
		action: fmt.Sprintf("%s %d endpoint(s)%s (setEndpointFeatures, experimental)", verb, len(eps), detail),
		apply: func() ([]byte, string, error) {
			data, err := a.client.SetFeatures(a.ctx, all)
			if err != nil {
				return nil, "", namedFeatureError(err, names)
			}
			if !a.opts.verify {
				return data, "Amazon acknowledged every request.", nil
			}
			if err := a.verifyState(eps, wantPower, a.opts.brightness); err != nil {
				return nil, "", err
			}
			return data, fmt.Sprintf("Amazon acknowledged every request; verified: %d endpoint(s) report the new state.", len(eps)), nil
		}}, nil
}

// namedFeatureError rewrites a *alexa.FeatureError with endpoint names.
func namedFeatureError(err error, names map[string]string) error {
	var fe *alexa.FeatureError
	if !errors.As(err, &fe) {
		return err
	}
	var parts []string
	for _, f := range fe.Failed {
		code := f.Code
		if code == "" {
			code = "no response for it"
		}
		parts = append(parts, fmt.Sprintf("%s %s %s: %s", memberLabel(f.Request.EndpointID, names[f.Request.EndpointID]),
			f.Request.FeatureName, f.Request.FeatureOperationName, code))
	}
	parts = append(parts, fe.Errors...)
	return fmt.Errorf("Amazon did not acknowledge every request (some may have been applied; check with alexa state): %s",
		strings.Join(parts, "; "))
}

// verifyState waits verifyDelay, reads the endpoints' state and checks
// power and, when set, brightness.
func (a *app) verifyState(eps []alexa.Endpoint, power string, brightness *int) error {
	t := time.NewTimer(verifyDelay)
	select {
	case <-t.C:
	case <-a.ctx.Done():
		t.Stop()
		return a.ctx.Err()
	}
	ids := make([]string, len(eps))
	for i, e := range eps {
		ids[i] = e.Key()
	}
	st, err := a.client.EndpointStates(a.ctx, ids)
	if err != nil {
		return fmt.Errorf("the change was acknowledged, but reading the state back failed: %w", err)
	}
	byID := map[string]alexa.EndpointState{}
	for _, s := range st.Endpoints {
		byID[s.EndpointID] = s
	}
	var bad []string
	for _, e := range eps {
		j := stateOf(e, byID[e.Key()])
		if power != "" && (j.Power == nil || *j.Power != power) {
			bad = append(bad, fmt.Sprintf("%s reports power %s, not %s", memberLabel(e.Key(), e.Name), strOrDash(j.Power), power))
		}
		if brightness != nil && (j.Brightness == nil || int(*j.Brightness) != *brightness) {
			bad = append(bad, fmt.Sprintf("%s reports brightness %s, not %d%%", memberLabel(e.Key(), e.Name), numCell(j.Brightness, "%"), *brightness))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("the change was acknowledged, but --verify read back a different state (Amazon may lag; run alexa state): %s",
			strings.Join(bad, "; "))
	}
	return nil
}

func planOn(a *app, args []string) (*step, error) {
	return a.featureStep(args, "turn on", "", func(id string) []alexa.FeatureRequest {
		return []alexa.FeatureRequest{alexa.PowerRequest(id, true)}
	}, "ON")
}

func planOff(a *app, args []string) (*step, error) {
	return a.featureStep(args, "turn off", "", func(id string) []alexa.FeatureRequest {
		return []alexa.FeatureRequest{alexa.PowerRequest(id, false)}
	}, "OFF")
}

// planLight turns the light on and then applies the brightness, color or
// color temperature, as alexapy's set_light_state_gql does: it always sends
// power turnOn first, so dimming a light that is off also switches it on.
func planLight(a *app, args []string) (*step, error) {
	o := a.opts
	if o.brightness == nil && o.color == "" && o.kelvin == nil {
		return nil, usagef("light needs --brightness, --color or --kelvin; to switch power alone use alexa on or alexa off")
	}
	if o.color != "" && o.kelvin != nil {
		return nil, usagef("--color and --kelvin cannot be combined")
	}
	var color *alexa.Color
	if o.color != "" {
		c, err := parseColor(o.color)
		if err != nil {
			return nil, err
		}
		color = &c
	}
	var parts []string
	if o.brightness != nil {
		parts = append(parts, fmt.Sprintf("brightness %d%%", *o.brightness))
	}
	if color != nil {
		parts = append(parts, fmt.Sprintf("color %s", colorCell(color)))
	}
	if o.kelvin != nil {
		parts = append(parts, fmt.Sprintf("%dK", *o.kelvin))
	}
	return a.featureStep(args, "turn on", " with "+strings.Join(parts, ", "), func(id string) []alexa.FeatureRequest {
		reqs := []alexa.FeatureRequest{alexa.PowerRequest(id, true)}
		if o.brightness != nil {
			reqs = append(reqs, alexa.BrightnessRequest(id, *o.brightness))
		}
		if color != nil {
			reqs = append(reqs, alexa.ColorRequest(id, *color))
		}
		if o.kelvin != nil {
			reqs = append(reqs, alexa.KelvinRequest(id, *o.kelvin))
		}
		return reqs
	}, "ON")
}

// dndJSON is one device's Do Not Disturb state.
type dndJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	DND  bool   `json:"dnd"`
}

func runDNDStatus(a *app, _ []string) (*result, error) {
	dnd, err := a.client.DND(a.ctx)
	if err != nil {
		return nil, err
	}
	h, err := a.load(alexa.NeedAlexaDevices)
	if err != nil {
		return nil, err
	}
	res := &result{Kind: "dnd", Columns: []column{
		{Key: "name", Header: "NAME"},
		{Key: "dnd", Header: "DND", Status: true},
		{Key: "id", Header: "ID", Short: true},
	}}
	for _, d := range h.AlexaDevices {
		on, ok := dnd[d.SerialNumber]
		if !ok {
			continue
		}
		res.Items = append(res.Items, dndJSON{ID: d.SerialNumber, Name: d.AccountName, DND: on})
		res.Rows = append(res.Rows, []string{orDash(d.AccountName), fmt.Sprint(on), d.SerialNumber})
	}
	return res, nil
}

func planDNDOn(a *app, args []string) (*step, error)  { return a.planDND(args, true) }
func planDNDOff(a *app, args []string) (*step, error) { return a.planDND(args, false) }

func (a *app) planDND(args []string, on bool) (*step, error) {
	state := map[bool]string{true: "on", false: "off"}[on]
	if len(args) == 0 && !a.opts.all {
		return nil, usagef("name one or more Echos, or pass --all")
	}
	if len(args) > 0 && a.opts.all {
		return nil, usagef("pass Echo names or --all, not both")
	}
	var devs []alexa.AlexaDevice
	var h *alexa.Home
	var err error
	if a.opts.all {
		dnd, err := a.client.DND(a.ctx)
		if err != nil {
			return nil, err
		}
		if h, err = a.load(alexa.NeedAlexaDevices); err != nil {
			return nil, err
		}
		for _, d := range h.AlexaDevices {
			if _, ok := dnd[d.SerialNumber]; ok {
				devs = append(devs, d)
			}
		}
		if len(devs) == 0 {
			return nil, fmt.Errorf("no device reports Do Not Disturb")
		}
	} else if devs, h, err = a.resolveEchoes(args); err != nil {
		return nil, err
	}
	refs := make([]refJSON, len(devs))
	var lines []string
	for i, d := range devs {
		refs[i] = refJSON{ID: d.SerialNumber, Name: d.AccountName}
		suffix := ""
		if i == 0 {
			suffix = cacheAge(h)
		}
		lines = append(lines, fmt.Sprintf("Do Not Disturb %s: %s%s", state, memberLabel(d.SerialNumber, d.AccountName), suffix))
	}
	target, members := writeTarget(refs, "devices")
	return &step{target: target, members: members, lines: lines,
		action: fmt.Sprintf("turn Do Not Disturb %s for %d device(s) with PUT /api/dnd/status (experimental)", state, len(devs)),
		apply: func() ([]byte, string, error) {
			for i, d := range devs {
				if _, err := a.client.SetDND(a.ctx, d, on); err != nil {
					done := "none"
					if i > 0 {
						done = refNames(refs[:i])
					}
					return nil, "", fmt.Errorf("%s: %w; changed: %s; not sent: %s", memberLabel(d.SerialNumber, d.AccountName), err,
						done, orNone(refNames(refs[i+1:])))
				}
			}
			return nil, fmt.Sprintf("Do Not Disturb is %s for %d device(s); Amazon echoed each change.", state, len(devs)), nil
		}}, nil
}

func refNames(refs []refJSON) string {
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = memberLabel(r.ID, r.Name)
	}
	return strings.Join(names, ", ")
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
