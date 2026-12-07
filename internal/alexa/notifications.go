package alexa

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Notification is one alarm, reminder or timer.
type Notification struct {
	ID string
	// Type is Amazon's value, such as Alarm, MusicAlarm, Reminder or Timer.
	Type string
	// Status is ON, OFF or another value Amazon sends.
	Status string
	// Time is when the item goes off: alarmTime when Amazon sends it, else
	// originalDate and originalTime in the device's zone, else (for a
	// running timer) now plus remainingTime. It is zero when none is known.
	Time time.Time
	// Local is true when Time came from originalDate and originalTime,
	// which carry no zone; it is then shown as written.
	Local bool
	// Label is reminderLabel, alarmLabel or timerLabel.
	Label        string
	DeviceSerial string
	// DeviceName is the name Amazon sends with the item, which may be
	// older than the device list's.
	DeviceName string
	DeviceType string
	// Recurrence is recurringPattern, such as "P1D" or "XXXX-WD".
	Recurrence string
}

type wireNotification struct {
	ID                 flexString `json:"id"`
	Type               flexString `json:"type"`
	Status             flexString `json:"status"`
	AlarmTime          *float64   `json:"alarmTime"`
	OriginalDate       flexString `json:"originalDate"`
	OriginalTime       flexString `json:"originalTime"`
	RemainingTime      *float64   `json:"remainingTime"`
	ReminderLabel      flexString `json:"reminderLabel"`
	AlarmLabel         flexString `json:"alarmLabel"`
	DeviceName         flexString `json:"deviceName"`
	TimerLabel         flexString `json:"timerLabel"`
	DeviceSerialNumber flexString `json:"deviceSerialNumber"`
	DeviceType         flexString `json:"deviceType"`
	RecurringPattern   flexString `json:"recurringPattern"`
}

func (w wireNotification) notification(now time.Time) Notification {
	n := Notification{
		ID: string(w.ID), Type: string(w.Type), Status: string(w.Status),
		Label:        firstNonEmpty(string(w.ReminderLabel), string(w.AlarmLabel), string(w.TimerLabel)),
		DeviceSerial: string(w.DeviceSerialNumber), DeviceName: string(w.DeviceName),
		DeviceType: string(w.DeviceType), Recurrence: string(w.RecurringPattern),
	}
	switch {
	case w.AlarmTime != nil && *w.AlarmTime > 0:
		n.Time = time.UnixMilli(int64(*w.AlarmTime)).UTC()
	case w.OriginalDate != "" && w.OriginalTime != "":
		clock := string(w.OriginalTime)
		if i := strings.IndexByte(clock, '.'); i >= 0 {
			clock = clock[:i]
		}
		if t, err := time.Parse("2006-01-02 15:04:05", string(w.OriginalDate)+" "+clock); err == nil {
			n.Time, n.Local = t, true
		}
	case w.RemainingTime != nil && *w.RemainingTime > 0:
		n.Time = now.Add(time.Duration(*w.RemainingTime) * time.Millisecond).UTC()
	}
	return n
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// NotificationsPath is the list request, relative to the websiteApiUrl host.
const NotificationsPath = "/api/notifications?cached=true"

// Notifications lists alarms, reminders and timers with GET
// /api/notifications on the websiteApiUrl host that /api/endpoints names,
// as the Alexa app does. It returns the host used and the raw body too.
// The host must be the Amazon domain or one of its subdomains over https,
// or the client's own base URL, because the cookies go with the request.
func (c *Client) Notifications(ctx context.Context, now time.Time) ([]Notification, string, []byte, error) {
	site, _, err := c.WebsiteAPIURL(ctx)
	if err != nil {
		return nil, "", nil, err
	}
	base, err := c.apiHost(site)
	if err != nil {
		return nil, "", nil, err
	}
	body, err := c.doAt(ctx, base, http.MethodGet, NotificationsPath, nil, true)
	if err != nil {
		return nil, base, nil, err
	}
	var resp struct {
		Notifications []wireNotification `json:"notifications"`
	}
	if err := decodeLenient(body, &resp); err != nil {
		return nil, base, body, fmt.Errorf("GET %s%s: response is not JSON: %w", base, NotificationsPath, err)
	}
	out := make([]Notification, 0, len(resp.Notifications))
	for _, w := range resp.Notifications {
		out = append(out, w.notification(now))
	}
	return out, base, body, nil
}

// apiHost checks a host Amazon named before cookies are sent to it, and
// returns it as scheme://host.
func (c *Client) apiHost(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("websiteApiUrl %q is not a URL", raw)
	}
	base := u.Scheme + "://" + u.Host
	if base == c.baseURL {
		return base, nil
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "https" && (host == c.domain || strings.HasSuffix(host, "."+c.domain)) {
		return base, nil
	}
	return "", fmt.Errorf("websiteApiUrl %q is not an https host under %s; not sending the cookies there", raw, c.domain)
}
