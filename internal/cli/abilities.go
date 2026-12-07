package cli

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

// The read-only abilities: devices status, state and notifications list.

type statusJSON struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Family *string `json:"family"`
	Online *bool   `json:"online"`
	Volume *int    `json:"volume"`
	Muted  *bool   `json:"muted"`
	DND    *bool   `json:"dnd"`
}

func intCell(n *int) string {
	if n == nil {
		return "-"
	}
	return strconv.Itoa(*n)
}

func runDevicesStatus(a *app, _ []string) (*result, error) {
	a.checkNeed(alexa.NeedAlexaDevices)
	rep, err := a.loader.Status(a.ctx)
	if err != nil {
		return nil, err
	}
	if rep.VolumesErr != nil {
		fmt.Fprintf(a.stderr, "warning: the volume list failed, so VOLUME and MUTED show -: %v\n", rep.VolumesErr)
	}
	if rep.DNDErr != nil {
		fmt.Fprintf(a.stderr, "warning: the Do Not Disturb list failed, so DND shows -: %v\n", rep.DNDErr)
	}
	res := &result{Kind: "statuses", Columns: []column{
		{Key: "name", Header: "NAME"},
		{Key: "family", Header: "FAMILY"},
		{Key: "online", Header: "ONLINE", Status: true},
		{Key: "volume", Header: "VOLUME"},
		{Key: "muted", Header: "MUTED"},
		{Key: "dnd", Header: "DND"},
		{Key: "id", Header: "ID", Short: true},
	}}
	for _, s := range rep.Devices {
		d := s.Device
		if a.opts.name != "" && !strings.Contains(strings.ToLower(d.AccountName), strings.ToLower(a.opts.name)) {
			continue
		}
		if a.opts.offline && (d.Online == nil || *d.Online) {
			continue
		}
		res.Items = append(res.Items, statusJSON{ID: d.SerialNumber, Name: d.AccountName, Family: nullable(d.DeviceFamily),
			Online: d.Online, Volume: s.Volume, Muted: s.Muted, DND: s.DND})
		res.Rows = append(res.Rows, []string{orDash(d.AccountName), orDash(d.DeviceFamily), boolCell(d.Online),
			intCell(s.Volume), boolCell(s.Muted), boolCell(s.DND), orDash(d.SerialNumber)})
	}
	return res, nil
}

// stateJSON is one endpoint's reported state. A field is null when the
// endpoint does not report it.
type stateJSON struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Power       *string            `json:"power"`
	Brightness  *float64           `json:"brightness"`
	Color       *alexa.Color       `json:"color"`
	Kelvin      *float64           `json:"kelvin"`
	Temperature *alexa.Temperature `json:"temperature"`
	// Detection maps a detection feature ("contact" or "motion") to its
	// value, DETECTED or NOT_DETECTED.
	Detection map[string]string `json:"detection"`
	// Range maps a range instance, such as "fan.percentage", to its value.
	Range map[string]float64 `json:"range"`
	// Toggle maps a toggle instance, such as "night.mode", to ON or OFF.
	Toggle map[string]string `json:"toggle"`
	// SampledAt is the newest timeOfSample among the properties.
	SampledAt *string `json:"sampled_at"`
}

// stateTargets resolves the state command's arguments to endpoints. An
// argument that is exactly a group's id or name is that group's members;
// anything else is a device, or a group when no device matches it.
// No argument means every endpoint, without scene and activity triggers
// unless --category names them.
func (a *app) stateTargets(args []string) ([]alexa.Endpoint, *alexa.Home, error) {
	need := alexa.NeedEndpoints
	if len(args) > 0 {
		need = alexa.NeedDevices | alexa.NeedGroups
	}
	var out []alexa.Endpoint
	h, err := a.withHome(need, func(h *alexa.Home) error {
		out = nil
		if len(args) == 0 {
			for _, e := range h.Endpoints {
				if a.opts.category == "" && isTrigger(e) {
					continue
				}
				out = append(out, e)
			}
			return nil
		}
		byKey := map[string]alexa.Endpoint{}
		for _, e := range h.Endpoints {
			byKey[e.Key()] = e
			byKey[e.ID] = e
		}
		devs := h.Devices()
		for _, arg := range args {
			g, gerr := alexa.ResolveGroup(arg, h.Groups, alexa.MatchExact)
			if gerr == nil {
				for _, m := range g.Members {
					if e, ok := byKey[m]; ok {
						out = append(out, e)
					}
				}
				continue
			}
			d, err := alexa.ResolveDevice(arg, devs, alexa.MatchSubstring)
			var re *alexa.ResolveError
			if errors.As(err, &re) && re.NotFound {
				if g, gerr := alexa.ResolveGroup(arg, h.Groups, alexa.MatchSubstring); gerr == nil {
					for _, m := range g.Members {
						if e, ok := byKey[m]; ok {
							out = append(out, e)
						}
					}
					continue
				}
			}
			if err != nil {
				return err
			}
			e, err := endpointOf(arg, d)
			if err != nil {
				return err
			}
			out = append(out, *e)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	var kept []alexa.Endpoint
	seen := map[string]bool{}
	for _, e := range out {
		if seen[e.Key()] || a.opts.category != "" && !hasCategory(e, a.opts.category) {
			continue
		}
		seen[e.Key()] = true
		kept = append(kept, e)
	}
	return kept, h, nil
}

func runState(a *app, args []string) (*result, error) {
	eps, _, err := a.stateTargets(args)
	if err != nil {
		return nil, err
	}
	if len(eps) == 0 {
		return nil, usagef("no endpoint matches; see alexa devices list")
	}
	ids := make([]string, len(eps))
	for i, e := range eps {
		ids[i] = e.Key()
	}
	st, err := a.client.EndpointStates(a.ctx, ids)
	for _, w := range st.Warnings {
		fmt.Fprintf(a.stderr, "warning: %s\n", w)
	}
	if a.opts.raw {
		return &result{Raw: st.Raw}, err
	}
	byID := map[string]alexa.EndpointState{}
	for _, s := range st.Endpoints {
		byID[s.EndpointID] = s
	}
	now := now()
	res := &result{Kind: "states", Columns: []column{
		{Key: "name", Header: "NAME"},
		{Key: "power", Header: "POWER", Status: true},
		{Key: "brightness", Header: "BRIGHTNESS"},
		{Key: "color", Header: "COLOR"},
		{Key: "kelvin", Header: "KELVIN"},
		{Key: "temperature", Header: "TEMP"},
		{Key: "detection", Header: "DETECTION"},
		{Key: "age", Header: "AGE"},
		{Key: "id", Header: "ID", Short: true},
	}}
	missing := 0
	for _, e := range eps {
		s, ok := byID[e.Key()]
		if !ok {
			missing++
			continue
		}
		j := stateOf(e, s)
		var sampled time.Time
		if j.SampledAt != nil {
			sampled, _ = time.Parse(time.RFC3339, *j.SampledAt)
		}
		res.Items = append(res.Items, j)
		res.Rows = append(res.Rows, []string{orDash(e.Name), strOrDash(j.Power), numCell(j.Brightness, "%"),
			colorCell(j.Color), numCell(j.Kelvin, "K"), tempCell(j.Temperature), detectionCell(j.Detection),
			ageCell(sampled, now), e.Key()})
	}
	if missing > 0 && err == nil {
		res.Footer = fmt.Sprintf("%d endpoint(s) reported no state", missing)
	}
	return res, err
}

// stateOf flattens one endpoint's properties into its JSON record.
func stateOf(e alexa.Endpoint, s alexa.EndpointState) stateJSON {
	j := stateJSON{ID: e.Key(), Name: e.Name}
	var newest time.Time
	for _, p := range s.Properties {
		switch {
		case p.Power != "":
			v := p.Power
			j.Power = &v
		case p.Brightness != nil:
			j.Brightness = p.Brightness
		case p.Color != nil:
			j.Color = p.Color
		case p.Kelvin != nil:
			j.Kelvin = p.Kelvin
		case p.Temperature != nil:
			j.Temperature = p.Temperature
		case p.Detection != "":
			if j.Detection == nil {
				j.Detection = map[string]string{}
			}
			j.Detection[firstNonEmpty(p.Instance, strings.TrimSuffix(p.Feature, "Sensor"))] = p.Detection
		case p.Toggle != "":
			if j.Toggle == nil {
				j.Toggle = map[string]string{}
			}
			j.Toggle[firstNonEmpty(p.Instance, p.Feature)] = p.Toggle
		case p.Range != nil:
			if j.Range == nil {
				j.Range = map[string]float64{}
			}
			j.Range[firstNonEmpty(p.Instance, p.Feature)] = *p.Range
		}
		if p.SampledAt.After(newest) {
			newest = p.SampledAt
		}
	}
	if !newest.IsZero() {
		t := newest.UTC().Format(time.RFC3339)
		j.SampledAt = &t
	}
	return j
}

func strOrDash(s *string) string {
	if s == nil {
		return "-"
	}
	return *s
}

func numCell(f *float64, unit string) string {
	if f == nil {
		return "-"
	}
	return strconv.FormatFloat(*f, 'f', -1, 64) + unit
}

func colorCell(c *alexa.Color) string {
	if c == nil {
		return "-"
	}
	return fmt.Sprintf("h%.0f s%.2f b%.2f", c.Hue, c.Saturation, c.Brightness)
}

func tempCell(t *alexa.Temperature) string {
	if t == nil {
		return "-"
	}
	unit := t.Scale
	switch strings.ToUpper(unit) {
	case "FAHRENHEIT":
		unit = "°F"
	case "CELSIUS":
		unit = "°C"
	case "KELVIN":
		unit = "K"
	}
	return strconv.FormatFloat(t.Value, 'f', 1, 64) + unit
}

func detectionCell(m map[string]string) string {
	if len(m) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + m[k]
	}
	return strings.Join(parts, ",")
}

// ageCell renders how long ago t was, such as 45s, 12m, 3h or 2d.
func ageCell(t, now time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := now.Sub(t)
	switch {
	case d < 0:
		return "0s"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

type notificationJSON struct {
	ID         string  `json:"id"`
	Type       string  `json:"type"`
	Status     string  `json:"status"`
	Time       *string `json:"time"`
	Label      *string `json:"label"`
	Device     refJSON `json:"device"`
	Recurrence *string `json:"recurrence"`
}

// typeMatches reports whether Amazon's type is in the --type class:
// alarm (Alarm, MusicAlarm), reminder or timer.
func typeMatches(class, typ string) bool {
	return strings.Contains(strings.ToLower(typ), class)
}

func runNotificationsList(a *app, _ []string) (*result, error) {
	class := strings.ToLower(a.opts.notifType)
	switch class {
	case "", "alarm", "reminder", "timer":
	default:
		return nil, usagef("--type takes alarm, reminder or timer, not %q", a.opts.notifType)
	}
	if a.opts.raw && (class != "" || a.opts.device != "") {
		return nil, usagef("--raw prints Amazon's body as it is; filters do not apply to it")
	}
	var (
		ns   []alexa.Notification
		body []byte
		nerr error
		done = make(chan struct{})
	)
	go func() {
		defer close(done)
		ns, _, body, nerr = a.client.Notifications(a.ctx, now())
	}()
	// Device names come from the Alexa device list, through the cache.
	h, herr := a.load(alexa.NeedAlexaDevices)
	<-done
	if nerr != nil {
		return nil, nerr
	}
	if a.opts.raw {
		return &result{Raw: body}, nil
	}
	if herr != nil {
		return nil, herr
	}
	devs := make([]alexa.Device, len(h.AlexaDevices))
	names := map[string]string{}
	for i := range h.AlexaDevices {
		devs[i] = alexa.Device{Alexa: &h.AlexaDevices[i]}
		names[h.AlexaDevices[i].SerialNumber] = h.AlexaDevices[i].AccountName
	}
	only := ""
	if a.opts.device != "" {
		d, err := alexa.ResolveDevice(a.opts.device, devs, alexa.MatchSubstring)
		if err != nil {
			return nil, err
		}
		only = d.Serial()
	}
	res := &result{Kind: "notifications", Columns: []column{
		{Key: "type", Header: "TYPE"},
		{Key: "status", Header: "STATUS", Status: true},
		{Key: "time", Header: "TIME"},
		{Key: "recurrence", Header: "REPEAT"},
		{Key: "device", Header: "DEVICE"},
		{Key: "label", Header: "LABEL"},
		{Key: "id", Header: "ID", Wide: true},
	}}
	// Items that are on come first, each part soonest first.
	sort.SliceStable(ns, func(i, j int) bool {
		if on := ns[i].Status == "ON"; on != (ns[j].Status == "ON") {
			return on
		}
		return ns[i].Time.Before(ns[j].Time)
	})
	loc := now().Location()
	for _, n := range ns {
		if class != "" && !typeMatches(class, n.Type) || only != "" && n.DeviceSerial != only {
			continue
		}
		var when *string
		cell := "-"
		if !n.Time.IsZero() {
			s := n.Time.Format(time.RFC3339)
			cell = n.Time.In(loc).Format("2006-01-02 15:04 MST")
			if n.Local {
				s = n.Time.Format("2006-01-02T15:04:05")
				cell = n.Time.Format("2006-01-02 15:04")
			}
			when = &s
		}
		dev := refJSON{ID: n.DeviceSerial, Name: firstNonEmpty(names[n.DeviceSerial], n.DeviceName)}
		res.Items = append(res.Items, notificationJSON{ID: n.ID, Type: n.Type, Status: n.Status, Time: when,
			Label: nullable(n.Label), Device: dev, Recurrence: nullable(n.Recurrence)})
		res.Rows = append(res.Rows, []string{orDash(n.Type), orDash(n.Status), cell, orDash(n.Recurrence),
			orDash(firstNonEmpty(dev.Name, dev.ID)), orDash(n.Label), orDash(n.ID)})
	}
	return res, nil
}
