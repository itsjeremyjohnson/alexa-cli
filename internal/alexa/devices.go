package alexa

import (
	"context"
	"encoding/json"
	"errors"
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
	// Enabled comes from legacyAppliance.isEnabled, else the top-level
	// isEnabled (null on every endpoint seen live). It is nil when neither
	// is a boolean.
	Enabled *bool
	// Reachability is legacyAppliance.applianceNetworkState.reachability,
	// such as "REACHABLE".
	Reachability string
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

type wireEndpoint struct {
	EndpointID         flexString `json:"endpointId"`
	ID                 flexString `json:"id"`
	FriendlyName       flexText   `json:"friendlyName"`
	FriendlyNameObject flexText   `json:"friendlyNameObject"`
	DisplayCategories  struct {
		All []struct {
			Value flexString `json:"value"`
		} `json:"all"`
	} `json:"displayCategories"`
	LegacyIdentifiers struct {
		DMSIdentifier struct {
			DeviceType         flexText `json:"deviceType"`
			DeviceSerialNumber flexText `json:"deviceSerialNumber"`
		} `json:"dmsIdentifier"`
	} `json:"legacyIdentifiers"`
	IsEnabled       optBool  `json:"isEnabled"`
	SerialNumber    flexText `json:"serialNumber"`
	LegacyAppliance struct {
		ApplianceID           flexString `json:"applianceId"`
		IsEnabled             optBool    `json:"isEnabled"`
		ApplianceNetworkState struct {
			Reachability flexString `json:"reachability"`
		} `json:"applianceNetworkState"`
	} `json:"legacyAppliance"`
}

func (w wireEndpoint) endpoint() Endpoint {
	e := Endpoint{
		EndpointID:   string(w.EndpointID),
		ID:           string(w.ID),
		Name:         string(w.FriendlyNameObject),
		Enabled:      w.LegacyAppliance.IsEnabled.ptr(),
		Reachability: string(w.LegacyAppliance.ApplianceNetworkState.Reachability),
		ApplianceID:  string(w.LegacyAppliance.ApplianceID),
		DeviceType:   string(w.LegacyIdentifiers.DMSIdentifier.DeviceType),
		// The current query returns serialNumber on the item; the older
		// dmsIdentifier form is read as a fallback.
		SerialNumber: string(w.SerialNumber),
	}
	if e.Name == "" {
		e.Name = string(w.FriendlyName)
	}
	if e.Enabled == nil {
		e.Enabled = w.IsEnabled.ptr()
	}
	if e.SerialNumber == "" {
		e.SerialNumber = string(w.LegacyIdentifiers.DMSIdentifier.DeviceSerialNumber)
	}
	for _, c := range w.DisplayCategories.All {
		if c.Value != "" {
			e.Categories = append(e.Categories, string(c.Value))
		}
	}
	return e
}

// decodeEndpoints reads the "data" object of a CustomerSmartHome response.
func decodeEndpoints(data json.RawMessage) ([]Endpoint, error) {
	var resp struct {
		Endpoints struct {
			Items []json.RawMessage `json:"items"`
		} `json:"endpoints"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("graphql CustomerSmartHome: unexpected response shape: %w", err)
	}
	out := make([]Endpoint, 0, len(resp.Endpoints.Items))
	for _, it := range resp.Endpoints.Items {
		var w wireEndpoint
		if err := decodeLenient(it, &w); err != nil {
			return nil, fmt.Errorf("graphql CustomerSmartHome: unexpected item shape: %w", err)
		}
		out = append(out, w.endpoint())
	}
	return out, nil
}

// Endpoints lists smart-home endpoints with the summary document, which
// carries every field Endpoint has. If Amazon rejects the summary with a
// GraphQL error other than throttling, it retries once with the full
// document.
func (c *Client) Endpoints(ctx context.Context) ([]Endpoint, error) {
	data, err := c.GraphQL(ctx, "CustomerSmartHome", queryEndpointsSummary, nil)
	var ge *GraphQLError
	if errors.As(err, &ge) && !ge.Throttled() {
		c.logf("  summary query refused (%v); retrying with the full query\n", err)
		eps, _, err := c.EndpointsFull(ctx)
		return eps, err
	}
	if err != nil {
		return nil, err
	}
	return decodeEndpoints(data)
}

// EndpointsFull lists smart-home endpoints with the full document the web
// app sends and returns the raw "data" object too, for --raw output.
func (c *Client) EndpointsFull(ctx context.Context) ([]Endpoint, json.RawMessage, error) {
	data, err := c.GraphQL(ctx, "CustomerSmartHome", queryEndpointsFull, nil)
	if err != nil {
		return nil, nil, err
	}
	eps, err := decodeEndpoints(data)
	if err != nil {
		return nil, data, err
	}
	return eps, data, nil
}

// AlexaDevice is an Echo, Fire TV or similar device from the REST list.
type AlexaDevice struct {
	AccountName            string
	SerialNumber           string
	DeviceType             string
	DeviceAccountID        string
	DeviceOwnerCustomerID  string
	DeviceFamily           string
	DeviceTypeFriendlyName string
	Language               string
	// Online is nil when the response has no boolean online field.
	Online *bool
	// ClusterMembers are the serial numbers of the Echos in a multi-room
	// speaker group (family WHA); empty for any other device.
	ClusterMembers []string `json:",omitempty"`
}

type wireAlexaDevice struct {
	AccountName            flexString   `json:"accountName"`
	SerialNumber           flexString   `json:"serialNumber"`
	DeviceType             flexString   `json:"deviceType"`
	DeviceAccountID        flexString   `json:"deviceAccountId"`
	DeviceOwnerCustomerID  flexString   `json:"deviceOwnerCustomerId"`
	DeviceFamily           flexString   `json:"deviceFamily"`
	DeviceTypeFriendlyName flexString   `json:"deviceTypeFriendlyName"`
	Language               flexString   `json:"language"`
	Online                 optBool      `json:"online"`
	ClusterMembers         []flexString `json:"clusterMembers"`
}

const alexaDevicesPath = "/devices-v2/device?cached=false"

// AlexaDevices lists Alexa devices and returns them with the raw body.
// The body is either a JSON array or an object with a "devices" array.
func (c *Client) AlexaDevices(ctx context.Context) ([]AlexaDevice, []byte, error) {
	body, err := c.REST(ctx, http.MethodGet, alexaDevicesPath, nil)
	if err != nil {
		return nil, nil, err
	}
	var list []json.RawMessage
	if json.Unmarshal(body, &list) != nil {
		var obj struct {
			Devices []json.RawMessage `json:"devices"`
		}
		if json.Unmarshal(body, &obj) != nil {
			return nil, body, fmt.Errorf("GET /api%s: response is not a device list", alexaDevicesPath)
		}
		list = obj.Devices
	}
	out := make([]AlexaDevice, 0, len(list))
	for _, raw := range list {
		var w wireAlexaDevice
		if err := decodeLenient(raw, &w); err != nil {
			return nil, body, fmt.Errorf("GET /api%s: unexpected device shape: %w", alexaDevicesPath, err)
		}
		out = append(out, AlexaDevice{
			AccountName:            string(w.AccountName),
			SerialNumber:           string(w.SerialNumber),
			DeviceType:             string(w.DeviceType),
			DeviceAccountID:        string(w.DeviceAccountID),
			DeviceOwnerCustomerID:  string(w.DeviceOwnerCustomerID),
			DeviceFamily:           string(w.DeviceFamily),
			DeviceTypeFriendlyName: string(w.DeviceTypeFriendlyName),
			Language:               string(w.Language),
			Online:                 w.Online.ptr(),
			ClusterMembers:         cluster(w.ClusterMembers),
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

// CheckGraphQL sends the smallest listDeviceGroups query, a POST with the
// csrf header, and reports whether it authenticated. It changes nothing.
func (c *Client) CheckGraphQL(ctx context.Context) error {
	_, err := c.GraphQL(ctx, "listDeviceGroups", queryAuthProbe, nil)
	return err
}

// WebsiteAPIURL returns websiteApiUrl from /api/endpoints with the raw body.
func (c *Client) WebsiteAPIURL(ctx context.Context) (string, []byte, error) {
	body, err := c.REST(ctx, http.MethodGet, "/endpoints", nil)
	if err != nil {
		return "", nil, err
	}
	var resp struct {
		WebsiteAPIURL flexString `json:"websiteApiUrl"`
	}
	if decodeLenient(body, &resp) != nil || resp.WebsiteAPIURL == "" {
		return "", body, fmt.Errorf("GET /api/endpoints: response has no websiteApiUrl")
	}
	return string(resp.WebsiteAPIURL), body, nil
}

func cluster(ms []flexString) []string {
	var out []string
	for _, m := range ms {
		if m != "" {
			out = append(out, string(m))
		}
	}
	return out
}
