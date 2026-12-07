package alexa

import (
	"context"
	"strings"
	"sync"
	"time"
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
	// CachedAt is the oldest fetch time among the lists that came from the
	// cache, and zero when every list was fetched in this run.
	CachedAt time.Time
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

// Cache keeps inventories between runs. Load returns an empty Snapshot when
// nothing usable is stored; Save failures are the cache's own business.
type Cache interface {
	Load() Snapshot
	Save(Snapshot)
}

// Snapshot is what a Cache holds: each list with the time it was fetched. A
// zero time marks a list that is absent.
type Snapshot struct {
	Endpoints      []Endpoint
	EndpointsAt    time.Time
	AlexaDevices   []AlexaDevice
	AlexaDevicesAt time.Time
	Groups         []Group
	GroupsAt       time.Time
}

// at returns the fetch-time field of list n.
func (s *Snapshot) at(n Need) *time.Time {
	switch n {
	case NeedEndpoints:
		return &s.EndpointsAt
	case NeedAlexaDevices:
		return &s.AlexaDevicesAt
	}
	return &s.GroupsAt
}

func (s *Snapshot) home() Home {
	return Home{Endpoints: s.Endpoints, AlexaDevices: s.AlexaDevices, Groups: s.Groups}
}

// copyList copies list n from src into dst.
func copyList(dst *Home, src Home, n Need) {
	switch n {
	case NeedEndpoints:
		dst.Endpoints = src.Endpoints
	case NeedAlexaDevices:
		dst.AlexaDevices = src.AlexaDevices
	case NeedGroups:
		dst.Groups = src.Groups
	}
}

func (s *Snapshot) set(n Need, src Home, at time.Time) {
	h := s.home()
	copyList(&h, src, n)
	s.Endpoints, s.AlexaDevices, s.Groups = h.Endpoints, h.AlexaDevices, h.Groups
	*s.at(n) = at
}

// allLists are the single inventories, in fetch order.
var allLists = [...]struct {
	need Need
	name string
}{{NeedEndpoints, "endpoints"}, {NeedAlexaDevices, "Alexa devices"}, {NeedGroups, "groups"}}

// LoaderConfig sets how a Loader uses a Cache.
type LoaderConfig struct {
	// Cache is nil for no cache.
	Cache Cache
	// ReadCache lets Load serve lists younger than TTL from the cache.
	// Fetched lists are written to the cache either way.
	ReadCache bool
	TTL       time.Duration
	// Now defaults to time.Now.
	Now func() time.Time
}

// Loader fetches inventories on demand and keeps them for the life of the
// process, reading and writing its Cache as configured. It is safe for
// concurrent use.
type Loader struct {
	client   *Client
	cfg      LoaderConfig
	mu       sync.Mutex
	home     Home
	have     Need
	cachedAt map[Need]time.Time // lists served from the cache
}

// NewLoader returns a Loader that fetches with c.
func NewLoader(c *Client, cfg LoaderConfig) *Loader {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Loader{client: c, cfg: cfg, cachedAt: map[Need]time.Time{}}
}

// Load returns a Home holding at least the inventories in need. Lists not
// held yet come from the cache when allowed and fresh, and are otherwise
// fetched concurrently and written to the cache; the first failure cancels
// the other fetches and is returned. Home.CachedAt tells whether any list
// came from the cache.
func (l *Loader) Load(ctx context.Context, need Need) (*Home, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	missing := need &^ l.have
	if missing != 0 && l.cfg.Cache != nil && l.cfg.ReadCache {
		snap := l.cfg.Cache.Load()
		now := l.cfg.Now()
		for _, ls := range allLists {
			at := *snap.at(ls.need)
			if missing&ls.need == 0 || at.IsZero() || at.After(now) || now.Sub(at) >= l.cfg.TTL {
				continue
			}
			copyList(&l.home, snap.home(), ls.need)
			l.cachedAt[ls.need] = at
			l.have |= ls.need
			missing &^= ls.need
			l.client.logf("cache: %s from the cache, fetched %s ago\n", ls.name, now.Sub(at).Round(time.Second))
		}
	}
	if missing != 0 {
		if err := l.fetch(ctx, missing); err != nil {
			return nil, err
		}
	}
	return l.view(need), nil
}

// Refresh fetches the inventories in need even when held or cached, and
// writes them to the cache.
func (l *Loader) Refresh(ctx context.Context, need Need) (*Home, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.fetch(ctx, need); err != nil {
		return nil, err
	}
	return l.view(need), nil
}

// Remember stores lists fetched outside the Loader, such as a list command's
// raw fetch, as if the Loader had fetched them.
func (l *Loader) Remember(need Need, h Home) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.store(need, h)
}

// Update applies a successful change to the held lists in need and to the
// cached copies, keeping their fetch times. f must replace slices rather
// than write into them.
func (l *Loader) Update(need Need, f func(*Home)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	h := l.home
	f(&h)
	for _, ls := range allLists {
		if need&ls.need != 0 && l.have&ls.need != 0 {
			copyList(&l.home, h, ls.need)
		}
	}
	if l.cfg.Cache == nil {
		return
	}
	snap := l.cfg.Cache.Load()
	sh := snap.home()
	f(&sh)
	for _, ls := range allLists {
		if at := *snap.at(ls.need); need&ls.need != 0 && !at.IsZero() {
			snap.set(ls.need, sh, at)
		}
	}
	l.cfg.Cache.Save(snap)
}

// Invalidate drops the lists in need from the Loader and the cache, so the
// next Load fetches them.
func (l *Loader) Invalidate(need Need) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.have &^= need
	if l.cfg.Cache == nil {
		return
	}
	snap := l.cfg.Cache.Load()
	for _, ls := range allLists {
		if need&ls.need != 0 {
			delete(l.cachedAt, ls.need)
			snap.set(ls.need, Home{}, time.Time{})
		}
	}
	l.cfg.Cache.Save(snap)
}

// view returns a copy of the held lists with CachedAt set to the oldest
// fetch time among those in need that came from the cache.
func (l *Loader) view(need Need) *Home {
	h := l.home
	h.CachedAt = time.Time{}
	for n, at := range l.cachedAt {
		if need&n != 0 && (h.CachedAt.IsZero() || at.Before(h.CachedAt)) {
			h.CachedAt = at
		}
	}
	return &h
}

// store holds fetched lists and writes them through to the cache.
func (l *Loader) store(need Need, h Home) {
	now := l.cfg.Now()
	var snap Snapshot
	if l.cfg.Cache != nil {
		snap = l.cfg.Cache.Load()
	}
	for _, ls := range allLists {
		if need&ls.need == 0 {
			continue
		}
		copyList(&l.home, h, ls.need)
		delete(l.cachedAt, ls.need)
		l.have |= ls.need
		snap.set(ls.need, h, now)
	}
	if l.cfg.Cache != nil {
		l.cfg.Cache.Save(snap)
	}
}

func (l *Loader) fetch(ctx context.Context, missing Need) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg       sync.WaitGroup
		once     sync.Once
		firstErr error
		got      Home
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
	run(NeedEndpoints, func() (err error) { got.Endpoints, err = l.client.Endpoints(ctx); return })
	run(NeedAlexaDevices, func() (err error) { got.AlexaDevices, _, err = l.client.AlexaDevices(ctx); return })
	run(NeedGroups, func() (err error) { got.Groups, _, err = l.client.Groups(ctx); return })
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	l.store(missing, got)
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
