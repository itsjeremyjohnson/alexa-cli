package alexa

import (
	"context"
	"strings"
	"sync"
)

// Need names the inventories a command reads. Values combine with |.
type Need uint8

const (
	NeedEndpoints Need = 1 << iota
	NeedAlexaDevices
	NeedGroups

	// NeedDevices is what device-name resolution reads: both device lists.
	NeedDevices = NeedEndpoints | NeedAlexaDevices
)

// Home is the account's inventory: the lists a Loader has fetched.
type Home struct {
	Endpoints    []Endpoint
	AlexaDevices []AlexaDevice
	Groups       []Group
}

// Device is one physical device: a smart-home endpoint, an Alexa device, or
// both when the endpoint carries the Alexa device's serial number.
type Device struct {
	Endpoint *Endpoint
	Alexa    *AlexaDevice
}

// ID is the id commands show for the device: the endpoint id, else the
// serial number.
func (d Device) ID() string {
	if d.Endpoint != nil {
		return d.Endpoint.Key()
	}
	if d.Alexa != nil {
		return d.Alexa.SerialNumber
	}
	return ""
}

// Name is the endpoint name, else the Alexa-device name.
func (d Device) Name() string {
	if d.Endpoint != nil && d.Endpoint.Name != "" {
		return d.Endpoint.Name
	}
	if d.Alexa != nil {
		return d.Alexa.AccountName
	}
	return ""
}

// Serial is the device's serial number, or "".
func (d Device) Serial() string {
	if d.Alexa != nil {
		return d.Alexa.SerialNumber
	}
	if d.Endpoint != nil {
		return d.Endpoint.SerialNumber
	}
	return ""
}

// AlexaName is the Alexa-device name when it differs from Name, else "".
func (d Device) AlexaName() string {
	if d.Alexa == nil || d.Endpoint == nil || strings.EqualFold(d.Alexa.AccountName, d.Endpoint.Name) {
		return ""
	}
	return d.Alexa.AccountName
}

// aliases are every id that names the device: endpointId, id, applianceId
// and serial number, without repeats or empty values.
func (d Device) aliases() []string {
	var ids []string
	if e := d.Endpoint; e != nil {
		ids = append(ids, e.Key(), e.ID, e.ApplianceID)
	}
	if d.Alexa != nil {
		ids = append(ids, d.Alexa.SerialNumber)
	}
	return dedupe(ids)
}

func (d Device) names() []string {
	var ns []string
	if d.Endpoint != nil {
		ns = append(ns, d.Endpoint.Name)
	}
	if d.Alexa != nil {
		ns = append(ns, d.Alexa.AccountName)
	}
	return dedupe(ns)
}

// Devices joins the endpoint and Alexa-device lists: one Device per
// endpoint, linked to the Alexa device with its serial number, plus one per
// Alexa device that no endpoint carries.
func (h *Home) Devices() []Device {
	bySerial := map[string]*AlexaDevice{}
	for i := range h.AlexaDevices {
		a := &h.AlexaDevices[i]
		if _, dup := bySerial[a.SerialNumber]; a.SerialNumber != "" && !dup {
			bySerial[a.SerialNumber] = a
		}
	}
	linked := map[*AlexaDevice]bool{}
	out := make([]Device, 0, len(h.Endpoints)+len(h.AlexaDevices))
	for i := range h.Endpoints {
		e := &h.Endpoints[i]
		d := Device{Endpoint: e}
		if a := bySerial[e.SerialNumber]; e.SerialNumber != "" && a != nil {
			d.Alexa = a
			linked[a] = true
		}
		out = append(out, d)
	}
	for i := range h.AlexaDevices {
		if a := &h.AlexaDevices[i]; !linked[a] {
			out = append(out, Device{Alexa: a})
		}
	}
	return out
}

// Loader fetches inventories on demand and keeps them for the life of the
// process. It is safe for concurrent use.
type Loader struct {
	client *Client
	mu     sync.Mutex
	home   Home
	have   Need
}

// NewLoader returns a Loader that fetches with c.
func NewLoader(c *Client) *Loader { return &Loader{client: c} }

// Load returns a Home holding at least the inventories in need. Lists not
// fetched before are fetched concurrently; the first failure cancels the
// others and is returned.
func (l *Loader) Load(ctx context.Context, need Need) (*Home, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	missing := need &^ l.have
	if missing != 0 {
		if err := l.fetch(ctx, missing); err != nil {
			return nil, err
		}
		l.have |= missing
	}
	h := l.home
	return &h, nil
}

func (l *Loader) fetch(ctx context.Context, missing Need) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg       sync.WaitGroup
		once     sync.Once
		firstErr error
		eps      []Endpoint
		devs     []AlexaDevice
		groups   []Group
	)
	run := func(n Need, f func() error) {
		if missing&n == 0 {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f(); err != nil {
				once.Do(func() { firstErr = err; cancel() })
			}
		}()
	}
	run(NeedEndpoints, func() (err error) { eps, err = l.client.Endpoints(ctx); return })
	run(NeedAlexaDevices, func() (err error) { devs, _, err = l.client.AlexaDevices(ctx); return })
	run(NeedGroups, func() (err error) { groups, _, err = l.client.Groups(ctx); return })
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	if missing&NeedEndpoints != 0 {
		l.home.Endpoints = eps
	}
	if missing&NeedAlexaDevices != 0 {
		l.home.AlexaDevices = devs
	}
	if missing&NeedGroups != 0 {
		l.home.Groups = groups
	}
	return nil
}

// dedupe drops repeated and empty strings, keeping the first occurrence.
func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
