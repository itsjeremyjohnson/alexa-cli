package alexa

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

// Paths of the two speaker-state lists. Both are GETs that the Alexa web
// app and alexa-remote2 send; neither is documented by Amazon.
const (
	volumesPath = "/devices/deviceType/dsn/audio/v1/allDeviceVolumes"
	dndPath     = "/dnd/device-status-list"
)

// Volume is one device's speaker state from allDeviceVolumes.
type Volume struct {
	Serial string
	// Level is 0 to 100, nil when the response has no number.
	Level *int
	Muted *bool
}

// Volumes returns the speaker volume of every device that reports one,
// keyed by serial number.
func (c *Client) Volumes(ctx context.Context) (map[string]Volume, error) {
	body, err := c.REST(ctx, http.MethodGet, volumesPath, nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Volumes []struct {
			DSN    flexString `json:"dsn"`
			Volume *float64   `json:"speakerVolume"`
			Muted  optBool    `json:"speakerMuted"`
		} `json:"volumes"`
	}
	if err := decodeLenient(body, &resp); err != nil {
		return nil, fmt.Errorf("GET /api%s: response is not JSON: %w", volumesPath, err)
	}
	out := map[string]Volume{}
	for _, v := range resp.Volumes {
		vol := Volume{Serial: string(v.DSN), Muted: v.Muted.ptr()}
		if v.Volume != nil {
			n := int(*v.Volume)
			vol.Level = &n
		}
		if vol.Serial != "" {
			out[vol.Serial] = vol
		}
	}
	return out, nil
}

// DND returns whether Do Not Disturb is on for every device that reports
// it, keyed by serial number.
func (c *Client) DND(ctx context.Context) (map[string]bool, error) {
	body, err := c.REST(ctx, http.MethodGet, dndPath, nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		List []struct {
			Serial  flexString `json:"deviceSerialNumber"`
			Enabled optBool    `json:"enabled"`
		} `json:"doNotDisturbDeviceStatusList"`
	}
	if err := decodeLenient(body, &resp); err != nil {
		return nil, fmt.Errorf("GET /api%s: response is not JSON: %w", dndPath, err)
	}
	out := map[string]bool{}
	for _, d := range resp.List {
		if d.Serial != "" && d.Enabled.Set {
			out[string(d.Serial)] = d.Enabled.Val
		}
	}
	return out, nil
}

// DeviceStatus is one Alexa device with its speaker state. Volume, Muted
// and DND are nil when the device does not report them or their list
// failed.
type DeviceStatus struct {
	Device AlexaDevice
	Volume *int
	Muted  *bool
	DND    *bool
}

// StatusReport is what Loader.Status returns. VolumesErr and DNDErr hold
// the failure of the optional lists; the devices are still returned.
type StatusReport struct {
	Devices    []DeviceStatus
	VolumesErr error
	DNDErr     error
}

// Status fetches the Alexa devices (and stores them like Refresh), the
// volume list and the DND list concurrently, and joins them on serial
// number. Only a failure of the device list is returned as an error.
func (l *Loader) Status(ctx context.Context) (StatusReport, error) {
	var (
		wg   sync.WaitGroup
		h    *Home
		herr error
		vols map[string]Volume
		dnd  map[string]bool
		rep  StatusReport
	)
	wg.Add(3)
	go func() { defer wg.Done(); h, herr = l.Refresh(ctx, NeedAlexaDevices) }()
	go func() { defer wg.Done(); vols, rep.VolumesErr = l.client.Volumes(ctx) }()
	go func() { defer wg.Done(); dnd, rep.DNDErr = l.client.DND(ctx) }()
	wg.Wait()
	if herr != nil {
		return StatusReport{}, herr
	}
	for _, d := range h.AlexaDevices {
		s := DeviceStatus{Device: d}
		if v, ok := vols[d.SerialNumber]; ok {
			s.Volume, s.Muted = v.Level, v.Muted
		}
		if on, ok := dnd[d.SerialNumber]; ok {
			s.DND = &on
		}
		rep.Devices = append(rep.Devices, s)
	}
	return rep, nil
}

// SetDND turns Do Not Disturb on or off for an Alexa device with PUT
// /api/dnd/status, the call alexapy (set_dnd_state) and alexa-remote2
// (setDoNotDisturb) make. As in alexapy, it succeeds only when Amazon
// echoes the serial number, device type and state it was sent.
func (c *Client) SetDND(ctx context.Context, d AlexaDevice, enabled bool) ([]byte, error) {
	body := struct {
		DeviceSerialNumber string `json:"deviceSerialNumber"`
		DeviceType         string `json:"deviceType"`
		Enabled            bool   `json:"enabled"`
	}{d.SerialNumber, d.DeviceType, enabled}
	resp, err := c.REST(ctx, http.MethodPut, "/dnd/status", body)
	if err != nil {
		return nil, err
	}
	var echo struct {
		DeviceSerialNumber flexString `json:"deviceSerialNumber"`
		DeviceType         flexString `json:"deviceType"`
		Enabled            optBool    `json:"enabled"`
	}
	if decodeLenient(resp, &echo) != nil || string(echo.DeviceSerialNumber) != d.SerialNumber ||
		string(echo.DeviceType) != d.DeviceType || !echo.Enabled.Set || echo.Enabled.Val != enabled {
		return resp, fmt.Errorf("PUT /api/dnd/status for %s: Amazon did not echo the request (got %s), so the change is not confirmed",
			d.SerialNumber, snippet(resp))
	}
	return resp, nil
}

// snippet is a response body shortened for an error message.
func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "an empty body"
	}
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}
