package alexa

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// Endpoint is one smart-home endpoint from the CustomerSmartHome query.
type Endpoint struct {
	EndpointID string
	ID         string
	Name       string
	Categories []string
	// Enabled is nil when the server sends null or no boolean.
	Enabled      *bool
	ApplianceID  string
	DeviceType   string
	SerialNumber string
}

// Key is the id used to address the endpoint in mutations: endpointId when
// present, otherwise id.
func (e Endpoint) Key() string {
	if e.EndpointID != "" {
		return e.EndpointID
	}
	return e.ID
}

// Endpoints runs CustomerSmartHome and returns the parsed items plus the raw
// "data" object for --json output.
func (c *Client) Endpoints(ctx context.Context) ([]Endpoint, json.RawMessage, error) {
	data, err := c.GraphQL(ctx, "CustomerSmartHome", queryCustomerSmartHome, nil)
	if err != nil {
		return nil, nil, err
	}
	var out []Endpoint
	for _, it := range items(field(data, "endpoints", "items")) {
		e := Endpoint{
			EndpointID:  str(field(it, "endpointId")),
			ID:          str(field(it, "id")),
			Name:        text(field(it, "friendlyNameObject")),
			Enabled:     boolOrNil(field(it, "isEnabled")),
			ApplianceID: str(field(it, "legacyAppliance", "applianceId")),
		}
		if e.Name == "" {
			e.Name = text(field(it, "friendlyName"))
		}
		for _, cat := range items(field(it, "displayCategories", "all")) {
			if v := str(field(cat, "value")); v != "" {
				e.Categories = append(e.Categories, v)
			}
		}
		dms := field(it, "legacyIdentifiers", "dmsIdentifier")
		e.DeviceType = text(field(dms, "deviceType"))
		// The current query returns serialNumber on the item; the older
		// dmsIdentifier form is read as a fallback.
		e.SerialNumber = text(field(it, "serialNumber"))
		if e.SerialNumber == "" {
			e.SerialNumber = text(field(dms, "deviceSerialNumber"))
		}
		out = append(out, e)
	}
	return out, data, nil
}

// AlexaDevice is an Echo, Fire TV or similar device from the REST list.
type AlexaDevice struct {
	AccountName           string
	SerialNumber          string
	DeviceType            string
	DeviceAccountID       string
	DeviceOwnerCustomerID string
}

// AlexaDevices lists Alexa devices and returns them with the raw body.
// The body is either a JSON array or an object with a "devices" array.
func (c *Client) AlexaDevices(ctx context.Context) ([]AlexaDevice, []byte, error) {
	body, err := c.REST(ctx, http.MethodGet, "/devices-v2/device?cached=false", nil)
	if err != nil {
		return nil, nil, err
	}
	list := items(body)
	if list == nil {
		list = items(field(body, "devices"))
	}
	var out []AlexaDevice
	for _, d := range list {
		out = append(out, AlexaDevice{
			AccountName:           str(field(d, "accountName")),
			SerialNumber:          str(field(d, "serialNumber")),
			DeviceType:            str(field(d, "deviceType")),
			DeviceAccountID:       str(field(d, "deviceAccountId")),
			DeviceOwnerCustomerID: str(field(d, "deviceOwnerCustomerId")),
		})
	}
	return out, body, nil
}

// RenameAlexaDevice renames an Alexa device with the REST call the web app
// uses. d must come from AlexaDevices.
func (c *Client) RenameAlexaDevice(ctx context.Context, d AlexaDevice, newName string) ([]byte, error) {
	body := struct {
		AccountName     string `json:"accountName"`
		SerialNumber    string `json:"serialNumber"`
		DeviceAccountID string `json:"deviceAccountId"`
		DeviceType      string `json:"deviceType"`
	}{newName, d.SerialNumber, d.DeviceAccountID, d.DeviceType}
	return c.REST(ctx, http.MethodPut, "/devices-v2/device/"+url.PathEscape(d.SerialNumber), body)
}

// SetEndpointFriendlyName renames a smart-home endpoint. Experimental: the
// input shape {endpointId, friendlyName} is a guess.
func (c *Client) SetEndpointFriendlyName(ctx context.Context, endpointID, name string) (json.RawMessage, error) {
	vars := map[string]any{"input": map[string]string{"endpointId": endpointID, "friendlyName": name}}
	return c.mutate(ctx, "SetEndpointFriendlyName", mutationSetEndpointFriendlyName, vars, "setEndpointFriendlyName", "endpoint", "id")
}

// ForgetEndpoint removes a smart-home endpoint from the account.
// allowDMS must be true for Echo and Fire TV devices, which are DMS-backed.
func (c *Client) ForgetEndpoint(ctx context.Context, endpointID string, allowDMS bool) (json.RawMessage, error) {
	return c.mutate(ctx, "forgetEndpoint", mutationForgetEndpoint,
		map[string]any{"endpointId": endpointID, "allowDmsBackedEndpoint": allowDMS}, "forgetEndpoint", "endpointId")
}

// DeregisterEndpoint deregisters a device; this is hard to undo. reason is
// sent as deregistrationReason only when non-nil. A non-null error.code in
// the result is returned as an error.
func (c *Client) DeregisterEndpoint(ctx context.Context, endpointID string, reason *string) (json.RawMessage, error) {
	vars := map[string]any{"endpointId": endpointID}
	if reason != nil {
		vars["deregistrationReason"] = *reason
	}
	data, err := c.GraphQL(ctx, "deregisterEndpoint", mutationDeregisterEndpoint, vars)
	if err != nil {
		return nil, err
	}
	code := field(data, "deregisterEndpoint", "error", "code")
	if len(code) > 0 && string(code) != "null" {
		msg := str(field(data, "deregisterEndpoint", "error", "message"))
		return data, fmt.Errorf("deregisterEndpoint failed: %s: %s", str(code), msg)
	}
	if err := requireResult("deregisterEndpoint", data, "deregisterEndpoint", "endpointId"); err != nil {
		return data, err
	}
	return data, nil
}

// Discover starts smart-home device discovery.
func (c *Client) Discover(ctx context.Context) error {
	_, err := c.REST(ctx, http.MethodPost, "/phoenix/discovery", nil)
	return err
}

// CheckSession checks the session with GET /api/endpoints: nil means HTTP 200
// with a non-empty websiteApiUrl. (/api/ping is not served on alexa.<domain>.)
func (c *Client) CheckSession(ctx context.Context) error {
	_, _, err := c.WebsiteAPIURL(ctx)
	return err
}

// WebsiteAPIURL returns websiteApiUrl from /api/endpoints with the raw body.
func (c *Client) WebsiteAPIURL(ctx context.Context) (string, []byte, error) {
	body, err := c.REST(ctx, http.MethodGet, "/endpoints", nil)
	if err != nil {
		return "", nil, err
	}
	u := str(field(body, "websiteApiUrl"))
	if u == "" {
		return "", body, fmt.Errorf("GET /api/endpoints: response has no websiteApiUrl")
	}
	return u, body, nil
}
