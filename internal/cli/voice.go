package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

// Voice commands: do, speak, announce, volume, routines run and skills.
// Each builds a sequence and posts it to /api/behaviors/preview. All of it
// is experimental, and a 2xx answer means Amazon accepted the sequence,
// not that the Echo carried it out.

const acceptedMsg = "Accepted by Amazon. The response does not confirm that the Echo carried it out."

var (
	flagOn = valueFlag("on", "ECHO", `the Echo to use (default: "echo" in the config file)`,
		func(o *options, v string) error { o.on = v; return nil })
	flagTo = valueFlag("to", "ECHO|GROUP", "announce on this Echo, speaker group or room; repeatable (default: the config's echo)",
		func(o *options, v string) error { o.to = append(o.to, v); return nil })
	flagAllAnnounce = boolFlag("all", "announce on every Echo that takes announcements", func(o *options) { o.all = true })
	flagSSML        = boolFlag("ssml", "the text is SSML and starts with <speak>", func(o *options) { o.ssml = true })
	flagVolume      = valueFlag("volume", "0-100", "set the volume first, in the same sequence",
		intFlag("volume", 0, 100, func(o *options, n int) { o.volume = &n }))
	flagVoice = boolFlag("voice", `open the skill by sending "open <invocation phrase>" as a voice command instead of launching it by id`,
		func(o *options) { o.voice = true })
)

// alexaOnly turns the Alexa device list into resolvable devices.
func alexaOnly(h *alexa.Home) []alexa.Device {
	out := make([]alexa.Device, len(h.AlexaDevices))
	for i := range h.AlexaDevices {
		out[i] = alexa.Device{Alexa: &h.AlexaDevices[i]}
	}
	return out
}

// resolveEcho resolves one Echo name or serial number in devs.
func resolveEcho(arg string, devs []alexa.Device) (alexa.AlexaDevice, error) {
	d, err := alexa.ResolveDevice(arg, devs, alexa.MatchSubstring)
	if err != nil {
		return alexa.AlexaDevice{}, err
	}
	if d.Alexa == nil {
		return alexa.AlexaDevice{}, &alexa.ResolveError{Msg: fmt.Sprintf("no Alexa device matches %q", arg), NotFound: true}
	}
	return *d.Alexa, nil
}

// resolveEchoes resolves Echo names against the Alexa device list.
func (a *app) resolveEchoes(args []string) ([]alexa.AlexaDevice, *alexa.Home, error) {
	var out []alexa.AlexaDevice
	h, err := a.withHome(alexa.NeedAlexaDevices, func(h *alexa.Home) error {
		out = nil
		devs := alexaOnly(h)
		for _, arg := range args {
			d, err := resolveEcho(arg, devs)
			if err != nil {
				return err
			}
			out = append(out, d)
		}
		return nil
	})
	return out, h, err
}

// echoArg is the Echo a voice command acts on: name when given, else the
// configured default.
func (a *app) echoArg(name string) (string, error) {
	if name != "" {
		return name, nil
	}
	if a.settings.echo != "" {
		return a.settings.echo, nil
	}
	return "", usagef(`name an Echo with --on, or set "echo" in ~/.config/alexa-cli/config.json (see alexa help auth)`)
}

// customerID is the first device owner's customer id, for an Echo that
// reports none and for announcements to every device.
func customerID(h *alexa.Home) string {
	for _, d := range h.AlexaDevices {
		if d.DeviceOwnerCustomerID != "" {
			return d.DeviceOwnerCustomerID
		}
	}
	return ""
}

// oneEcho resolves the Echo for do, speak, volume and skills open.
func (a *app) oneEcho(name string) (alexa.AlexaDevice, alexa.Target, *alexa.Home, error) {
	name, err := a.echoArg(name)
	if err != nil {
		return alexa.AlexaDevice{}, alexa.Target{}, nil, err
	}
	devs, h, err := a.resolveEchoes([]string{name})
	if err != nil {
		return alexa.AlexaDevice{}, alexa.Target{}, nil, err
	}
	return devs[0], a.client.TargetOf(devs[0], customerID(h)), h, nil
}

// sequenceStep plans one /api/behaviors/preview call. A dry run also
// prints the sequenceJson.
func (a *app) sequenceStep(action string, echoes []alexa.AlexaDevice, h *alexa.Home, nodes ...alexa.Node) (*step, error) {
	seq, err := alexa.Sequence(nodes...)
	if err != nil {
		return nil, err
	}
	refs := make([]refJSON, len(echoes))
	var lines []string
	for i, d := range echoes {
		refs[i] = refJSON{ID: d.SerialNumber, Name: d.AccountName}
		suffix := ""
		if i == 0 {
			suffix = cacheAge(h)
		}
		lines = append(lines, fmt.Sprintf("Echo: %s%s", memberLabel(d.SerialNumber, d.AccountName), suffix))
	}
	if a.opts.dryRun {
		lines = append(lines, "sequenceJson: "+seq)
	}
	target, members := writeTarget(refs, "devices")
	if len(refs) == 0 {
		target = refJSON{Name: "every device"}
	}
	return &step{target: target, members: members, lines: lines, action: action + " (experimental)",
		apply: func() ([]byte, string, error) {
			body, err := a.client.RunSequence(a.ctx, seq)
			if err != nil {
				return nil, "", err
			}
			return body, acceptedMsg, nil
		}}, nil
}

func usageOf(err error) error {
	if err == nil {
		return nil
	}
	return usagef("%v", err)
}

func planDo(a *app, args []string) (*step, error) {
	text := strings.Join(args, " ")
	d, t, h, err := a.oneEcho(a.opts.on)
	if err != nil {
		return nil, err
	}
	n, err := alexa.TextCommandNode(t, text)
	if err != nil {
		return nil, usageOf(err)
	}
	return a.sequenceStep(fmt.Sprintf("send %q to %s as a voice command", strings.ToLower(text), memberLabel(d.SerialNumber, d.AccountName)),
		[]alexa.AlexaDevice{d}, h, n)
}

// withVolume puts a volume node for each target before node, when
// --volume is set.
func (a *app) withVolume(ts []alexa.Target, node alexa.Node) ([]alexa.Node, error) {
	var nodes []alexa.Node
	if a.opts.volume != nil {
		for _, t := range ts {
			v, err := alexa.VolumeNode(t, *a.opts.volume)
			if err != nil {
				return nil, usageOf(err)
			}
			nodes = append(nodes, v)
		}
	}
	return append(nodes, node), nil
}

func planSpeak(a *app, args []string) (*step, error) {
	text := strings.Join(args[1:], " ")
	d, t, h, err := a.oneEcho(args[0])
	if err != nil {
		return nil, err
	}
	if d.DeviceFamily == "WHA" {
		return nil, usagef("%q is a multi-room speaker group, where Alexa.Speak does not work; use alexa announce --to %q", d.AccountName, args[0])
	}
	n, err := alexa.SpeakNode(t, text)
	if err != nil {
		return nil, usageOf(err)
	}
	nodes, err := a.withVolume([]alexa.Target{t}, n)
	if err != nil {
		return nil, err
	}
	return a.sequenceStep(fmt.Sprintf("speak %d character(s) on %s", len([]rune(text)), memberLabel(d.SerialNumber, d.AccountName)),
		[]alexa.AlexaDevice{d}, h, nodes...)
}

func planVolume(a *app, args []string) (*step, error) {
	var level int
	if _, err := fmt.Sscan(args[1], &level); err != nil || fmt.Sprint(level) != args[1] {
		return nil, usagef("the volume is a whole number from 0 to 100, not %q", args[1])
	}
	d, t, h, err := a.oneEcho(args[0])
	if err != nil {
		return nil, err
	}
	n, err := alexa.VolumeNode(t, level)
	if err != nil {
		return nil, usageOf(err)
	}
	return a.sequenceStep(fmt.Sprintf("set the volume of %s to %d", memberLabel(d.SerialNumber, d.AccountName), level),
		[]alexa.AlexaDevice{d}, h, n)
}

// announceTargets resolves --to: each name is an Alexa device, else a room
// (group) whose members include Echos. A multi-room speaker group (WHA)
// stands for its member Echos, as alexapy's process_targets does.
func (a *app) announceTargets(names []string) ([]alexa.AlexaDevice, *alexa.Home, error) {
	var out []alexa.AlexaDevice
	var rooms []string
	h, err := a.withHome(alexa.NeedAlexaDevices, func(h *alexa.Home) error {
		out, rooms = nil, nil
		devs := alexaOnly(h)
		for _, n := range names {
			d, err := resolveEcho(n, devs)
			var re *alexa.ResolveError
			if errors.As(err, &re) && re.NotFound {
				rooms = append(rooms, n)
				continue
			}
			if err != nil {
				return err
			}
			out = append(out, d)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if len(rooms) > 0 {
		hg, err := a.withHome(alexa.NeedDevices|alexa.NeedGroups, func(h *alexa.Home) error {
			for _, n := range rooms {
				g, err := alexa.ResolveGroup(n, h.Groups, alexa.MatchSubstring)
				if err != nil {
					// The name is neither; report it as an Echo.
					_, derr := resolveEcho(n, alexaOnly(h))
					if derr == nil {
						derr = err
					}
					return derr
				}
				members := map[string]bool{}
				for _, m := range g.Members {
					members[m] = true
				}
				found := false
				for _, d := range h.Devices() {
					if d.Endpoint != nil && d.Alexa != nil && (members[d.Endpoint.Key()] || members[d.Endpoint.ID]) {
						out = append(out, *d.Alexa)
						found = true
					}
				}
				if !found {
					return usagef("group %q has no Echo among its members", g.Name)
				}
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
		h = hg
	}
	bySerial := map[string]alexa.AlexaDevice{}
	for _, d := range h.AlexaDevices {
		bySerial[d.SerialNumber] = d
	}
	var expanded []alexa.AlexaDevice
	seen := map[string]bool{}
	for _, d := range out {
		group := []alexa.AlexaDevice{d}
		if d.DeviceFamily == "WHA" && len(d.ClusterMembers) > 0 {
			group = nil
			for _, s := range d.ClusterMembers {
				if m, ok := bySerial[s]; ok {
					group = append(group, m)
				}
			}
		}
		for _, m := range group {
			if !seen[m.SerialNumber] {
				seen[m.SerialNumber] = true
				expanded = append(expanded, m)
			}
		}
	}
	return expanded, h, nil
}

func planAnnounce(a *app, args []string) (*step, error) {
	o := a.opts
	text := strings.Join(args, " ")
	if o.all && len(o.to) > 0 {
		return nil, usagef("pass --to or --all, not both")
	}
	if o.all && o.volume != nil {
		return nil, usagef("--volume needs --to or the default Echo; it cannot set the volume of every device")
	}
	ann := alexa.Announcement{Text: text, SSML: o.ssml, Title: "Announcement", Locale: alexa.DefaultLocale(a.client.Domain())}
	var echoes []alexa.AlexaDevice
	var h *alexa.Home
	var err error
	if o.all {
		if h, err = a.load(alexa.NeedAlexaDevices); err != nil {
			return nil, err
		}
	} else {
		names := o.to
		if len(names) == 0 {
			name, err := a.echoArg("")
			if err != nil {
				return nil, usagef("name the Echos with --to, pass --all, or set \"echo\" in the config file")
			}
			names = []string{name}
		}
		if echoes, h, err = a.announceTargets(names); err != nil {
			return nil, err
		}
		ann.Devices = []alexa.Target{}
	}
	ann.CustomerID = customerID(h)
	var ts []alexa.Target
	for _, d := range echoes {
		t := a.client.TargetOf(d, ann.CustomerID)
		ts = append(ts, t)
		ann.Devices = append(ann.Devices, t)
	}
	if len(echoes) > 0 {
		ann.Locale = ts[0].Locale
	}
	n, err := alexa.AnnounceNode(ann)
	if err != nil {
		return nil, usageOf(err)
	}
	nodes, err := a.withVolume(ts, n)
	if err != nil {
		return nil, err
	}
	where := "every device that takes announcements"
	if !o.all {
		where = fmt.Sprintf("%d device(s)", len(echoes))
	}
	return a.sequenceStep("announce on "+where, echoes, h, nodes...)
}

func runRoutinesRun(a *app, args []string) (*result, error) {
	rs, _, err := a.client.Routines(a.ctx)
	if err != nil {
		return nil, err
	}
	r, err := alexa.ResolveRoutine(args[0], rs)
	if err != nil {
		return nil, err
	}
	var t *alexa.Target
	var echo *alexa.AlexaDevice
	if name := firstNonEmpty(a.opts.on, a.settings.echo); name != "" {
		d, tg, _, err := a.oneEcho(name)
		if err != nil {
			return nil, err
		}
		t, echo = &tg, &d
	}
	seq, types, err := alexa.RoutineSequence(r.Sequence, t)
	if errors.Is(err, alexa.ErrNeedsEcho) {
		return nil, usagef("routine %q acts on the Echo it was started from; name one with --on or set \"echo\" in the config file", r.Name)
	}
	if err != nil {
		return nil, fmt.Errorf("routine %q: %w", r.Name, err)
	}
	target := refJSON{ID: r.AutomationID, Name: r.Name}
	out := a.info()
	fmt.Fprintf(out, "Routine: %s\n", memberLabel(r.AutomationID, r.Name))
	fmt.Fprintf(out, "Actions: %s\n", orDash(strings.Join(types, ", ")))
	if echo != nil {
		fmt.Fprintf(out, "Echo: %s\n", memberLabel(echo.SerialNumber, echo.AccountName))
	}
	if a.opts.dryRun {
		fmt.Fprintf(out, "sequenceJson: %s\n", seq)
	}
	if ok, err := a.proceed(fmt.Sprintf("run routine %s with %d action(s) (experimental)", memberLabel(r.AutomationID, r.Name), len(types)), ""); !ok {
		return a.dry(target, nil, err)
	}
	body, err := a.client.RunSequence(a.ctx, seq)
	if err != nil {
		return nil, err
	}
	return a.written(target, nil, body, true, acceptedMsg), nil
}

// skillJSON is one skill from skills list.
type skillJSON struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Stage         *string  `json:"stage"`
	Types         []string `json:"types"`
	Invocation    *string  `json:"invocation"`
	Enabled       bool     `json:"enabled"`
	AccountLinked *bool    `json:"account_linked"`
	EnabledAt     *string  `json:"enabled_at"`
}

// skills reads the Your Skills page and redacts its csrf token from all
// output before anything is printed.
func (a *app) skills() (alexa.SkillsPage, error) {
	page, err := a.client.Skills(a.ctx)
	a.secrets.add(page.Secrets...)
	return page, err
}

func runSkillsList(a *app, _ []string) (*result, error) {
	page, err := a.skills()
	if err != nil {
		return nil, err
	}
	if a.opts.raw {
		return &result{Raw: page.Raw}, nil
	}
	res := &result{Kind: "skills", Columns: []column{
		{Key: "name", Header: "NAME"},
		{Key: "enabled", Header: "ENABLED", Status: true},
		{Key: "types", Header: "TYPE"},
		{Key: "invocation", Header: "INVOCATION"},
		{Key: "account_linked", Header: "LINKED", Wide: true},
		{Key: "stage", Header: "STAGE", Wide: true},
		{Key: "id", Header: "ID", Short: true},
	}}
	for _, s := range page.Skills {
		var at *string
		if !s.EnabledAt.IsZero() {
			v := s.EnabledAt.UTC().Format("2006-01-02T15:04:05Z")
			at = &v
		}
		res.Items = append(res.Items, skillJSON{ID: s.ID, Name: s.Name, Stage: nullable(s.Stage), Types: nonNil(s.Types),
			Invocation: nullable(s.Invocation), Enabled: s.Enabled, AccountLinked: s.AccountLinked, EnabledAt: at})
		res.Rows = append(res.Rows, []string{orDash(s.Name), fmt.Sprint(s.Enabled), orDash(strings.Join(s.Types, ",")),
			orDash(s.Invocation), boolCell(s.AccountLinked), orDash(s.Stage), orDash(s.ID)})
	}
	return res, nil
}

func planSkillsOpen(a *app, args []string) (*step, error) {
	d, t, h, err := a.oneEcho(a.opts.on)
	if err != nil {
		return nil, err
	}
	sk := alexa.Skill{ID: args[0], Enabled: true}
	if !alexa.IsSkillID(args[0]) || a.opts.voice {
		page, err := a.skills()
		if err != nil {
			return nil, err
		}
		if sk, err = alexa.ResolveSkill(args[0], page.Skills); err != nil {
			return nil, err
		}
	}
	if !sk.Enabled {
		return nil, usagef("skill %s is not enabled on this account; enable it in the Alexa app first", memberLabel(sk.ID, sk.Name))
	}
	label := memberLabel(sk.ID, sk.Name)
	if a.opts.voice {
		if sk.Invocation == "" {
			return nil, usagef("skill %s has no invocation phrase on the skills page; open it without --voice", label)
		}
		n, err := alexa.TextCommandNode(t, "open "+sk.Invocation)
		if err != nil {
			return nil, usageOf(err)
		}
		return a.sequenceStep(fmt.Sprintf("send %q to %s as a voice command", "open "+strings.ToLower(sk.Invocation),
			memberLabel(d.SerialNumber, d.AccountName)), []alexa.AlexaDevice{d}, h, n)
	}
	n, err := alexa.SkillLaunchNode(t, sk.ID)
	if err != nil {
		return nil, usageOf(err)
	}
	return a.sequenceStep(fmt.Sprintf("open skill %s on %s", label, memberLabel(d.SerialNumber, d.AccountName)),
		[]alexa.AlexaDevice{d}, h, n)
}
