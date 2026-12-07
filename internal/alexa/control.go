package alexa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// EndpointStateBatch is how many endpoints one getEndpointFeatures request
// asks for, as in alexapy (_ENDPOINT_STATE_BATCH_SIZE).
const EndpointStateBatch = 20

// Property is one reported value of one endpoint feature. Exactly one of
// the value fields is set, by Type.
type Property struct {
	// Feature and Instance are the feature's name and instance, such as
	// "power" or "temperatureSensor".
	Feature, Instance string
	// Type is the GraphQL __typename, such as Power or TemperatureSensor.
	Type string

	Power       string // ON or OFF
	Brightness  *float64
	Color       *Color
	Kelvin      *float64
	Temperature *Temperature
	Detection   string // DETECTED or NOT_DETECTED
	Toggle      string // ON or OFF
	Range       *float64

	// SampledAt and ChangedAt are zero when Amazon sent no time.
	SampledAt, ChangedAt time.Time
}

// Color is hue in degrees, saturation and brightness from 0 to 1.
type Color struct {
	Hue        float64 `json:"hue"`
	Saturation float64 `json:"saturation"`
	Brightness float64 `json:"brightness"`
}

// Temperature is a reading with its scale, such as FAHRENHEIT.
type Temperature struct {
	Value float64 `json:"value"`
	Scale string  `json:"scale"`
}

// EndpointState is the reported properties of one endpoint.
type EndpointState struct {
	EndpointID string
	Properties []Property
}

// States is what EndpointStates returns.
type States struct {
	Endpoints []EndpointState
	// Raw is a JSON array of each batch's "data" object, for --raw.
	Raw json.RawMessage
	// Warnings are GraphQL errors Amazon sent alongside usable data.
	Warnings []string
}

type wireStateEndpoint struct {
	EndpointID flexString `json:"endpointId"`
	Features   []struct {
		Name       flexString     `json:"name"`
		Instance   flexString     `json:"instance"`
		Properties []wireProperty `json:"properties"`
	} `json:"features"`
}

type wireProperty struct {
	Typename         flexString `json:"__typename"`
	PowerStateValue  flexString `json:"powerStateValue"`
	BrightnessValue  *float64   `json:"brightnessStateValue"`
	ColorStateValue  *Color     `json:"colorStateValue"`
	KelvinValue      *float64   `json:"colorTemperatureInKelvinStateValue"`
	DetectionValue   flexString `json:"detectionStateValue"`
	ToggleValue      flexString `json:"toggleStateValue"`
	TimeOfSample     flexString `json:"timeOfSample"`
	TimeOfLastChange flexString `json:"timeOfLastChange"`
	Value            *struct {
		Value *float64   `json:"value"`
		Scale flexString `json:"scale"`
	} `json:"value"`
	RangeValue *struct {
		Value *float64 `json:"value"`
	} `json:"rangeValue"`
}

func (w wireProperty) property(feature, instance string) Property {
	p := Property{Feature: feature, Instance: instance, Type: string(w.Typename),
		Power: string(w.PowerStateValue), Brightness: w.BrightnessValue, Color: w.ColorStateValue, Kelvin: w.KelvinValue,
		Detection: string(w.DetectionValue), Toggle: string(w.ToggleValue),
		SampledAt: parseTime(string(w.TimeOfSample)), ChangedAt: parseTime(string(w.TimeOfLastChange))}
	if w.Value != nil && w.Value.Value != nil {
		p.Temperature = &Temperature{Value: *w.Value.Value, Scale: string(w.Value.Scale)}
	}
	if w.RangeValue != nil {
		p.Range = w.RangeValue.Value
	}
	return p
}

// parseTime reads an RFC 3339 time or Unix milliseconds; anything else is
// the zero time.
func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil && ms > 0 {
		return time.UnixMilli(ms).UTC()
	}
	return time.Time{}
}

// EndpointStates reads the current state of the endpoints with the
// getEndpointFeatures query, EndpointStateBatch ids per request, one batch
// after another. Rows that come back with a GraphQL error are kept and the
// error becomes a warning. A throttled batch stops the reading, as in
// alexapy: the states read so far are returned with the error.
func (c *Client) EndpointStates(ctx context.Context, ids []string) (States, error) {
	var out States
	raws := []json.RawMessage{}
	done := func(err error) (States, error) {
		out.Raw, _ = json.Marshal(raws)
		return out, err
	}
	for start := 0; start < len(ids); start += EndpointStateBatch {
		batch := ids[start:min(start+EndpointStateBatch, len(ids))]
		data, err := c.queryPartial(ctx, "getEndpointFeatures", queryEndpointFeatures, map[string]any{"endpointIds": batch})
		var ge *GraphQLError
		if err != nil && !(errors.As(err, &ge) && data != nil) {
			return done(err)
		}
		raws = append(raws, data)
		var resp struct {
			ListEndpoints struct {
				Endpoints []wireStateEndpoint `json:"endpoints"`
			} `json:"listEndpoints"`
		}
		if err := decodeLenient(data, &resp); err != nil {
			return done(fmt.Errorf("graphql getEndpointFeatures: unexpected response shape: %w", err))
		}
		for _, e := range resp.ListEndpoints.Endpoints {
			st := EndpointState{EndpointID: string(e.EndpointID)}
			for _, f := range e.Features {
				for _, p := range f.Properties {
					st.Properties = append(st.Properties, p.property(string(f.Name), string(f.Instance)))
				}
			}
			out.Endpoints = append(out.Endpoints, st)
		}
		if ge != nil {
			if ge.Throttled() {
				return done(ge)
			}
			out.Warnings = append(out.Warnings, ge.Error())
		}
	}
	return done(nil)
}

// FeatureRequest is one operation of the setEndpointFeatures mutation.
// Its JSON is the featureControlRequests element alexapy sends.
type FeatureRequest struct {
	EndpointID           string         `json:"endpointId"`
	FeatureName          string         `json:"featureName"`
	FeatureOperationName string         `json:"featureOperationName"`
	Payload              map[string]any `json:"payload,omitempty"`
}

// PowerRequest turns an endpoint on or off.
func PowerRequest(endpointID string, on bool) FeatureRequest {
	op := "turnOff"
	if on {
		op = "turnOn"
	}
	return FeatureRequest{EndpointID: endpointID, FeatureName: "power", FeatureOperationName: op}
}

// BrightnessRequest sets brightness in percent.
func BrightnessRequest(endpointID string, percent int) FeatureRequest {
	return FeatureRequest{EndpointID: endpointID, FeatureName: "brightness", FeatureOperationName: "setBrightness",
		Payload: map[string]any{"brightness": percent}}
}

// ColorRequest sets a color: hue in degrees, saturation and brightness
// from 0 to 1.
func ColorRequest(endpointID string, c Color) FeatureRequest {
	return FeatureRequest{EndpointID: endpointID, FeatureName: "color", FeatureOperationName: "setColor",
		Payload: map[string]any{"color": c}}
}

// KelvinRequest sets the color temperature.
func KelvinRequest(endpointID string, kelvin int) FeatureRequest {
	return FeatureRequest{EndpointID: endpointID, FeatureName: "colorTemperature", FeatureOperationName: "setColorTemperature",
		Payload: map[string]any{"colorTemperatureInKelvin": kelvin}}
}

// FeatureFailure is one request Amazon did not acknowledge with SUCCESS.
type FeatureFailure struct {
	Request FeatureRequest
	// Code is Amazon's code for the request, or "" when no response row
	// matched it.
	Code string
}

// FeatureError is a setEndpointFeatures call that did not succeed for
// every request. Some requests may have been applied.
type FeatureError struct {
	Failed []FeatureFailure
	// Errors are the mutation's own errors[] rows, as "code: message".
	Errors []string
}

func (e *FeatureError) Error() string {
	var parts []string
	for _, f := range e.Failed {
		code := f.Code
		if code == "" {
			code = "no response for it"
		}
		parts = append(parts, fmt.Sprintf("%s %s %s: %s", f.Request.EndpointID, f.Request.FeatureName, f.Request.FeatureOperationName, code))
	}
	parts = append(parts, e.Errors...)
	return "setEndpointFeatures did not succeed for every request (some may have been applied): " + strings.Join(parts, "; ")
}

// SetFeatures sends the setEndpointFeatures mutation from alexapy. It
// succeeds only when the result has no errors and every request has exactly
// one featureControlResponses row with the same endpointId, featureName
// and featureOperationName and code SUCCESS, as alexapy's
// mutation_acknowledged requires. Anything else is a *FeatureError naming
// each request that failed. Experimental: the mutation comes from alexapy,
// not from Amazon documentation.
func (c *Client) SetFeatures(ctx context.Context, reqs []FeatureRequest) (json.RawMessage, error) {
	vars := map[string]any{"setEndpointFeaturesInput": map[string]any{"featureControlRequests": reqs}}
	data, err := c.GraphQL(ctx, "setEndpointFeatures", mutationSetEndpointFeatures, vars)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Result *struct {
			Responses []struct {
				EndpointID flexString `json:"endpointId"`
				Feature    flexString `json:"featureName"`
				Operation  flexString `json:"featureOperationName"`
				Code       flexString `json:"code"`
			} `json:"featureControlResponses"`
			Errors []struct {
				Code    flexString `json:"code"`
				Message flexString `json:"message"`
			} `json:"errors"`
		} `json:"setEndpointFeatures"`
	}
	if err := decodeLenient(data, &resp); err != nil || resp.Result == nil {
		return data, fmt.Errorf("graphql setEndpointFeatures: Amazon returned no result")
	}
	fe := &FeatureError{}
	for _, e := range resp.Result.Errors {
		fe.Errors = append(fe.Errors, strings.TrimPrefix(string(e.Code)+": "+string(e.Message), ": "))
	}
	for _, r := range reqs {
		ok, code := 0, ""
		for _, row := range resp.Result.Responses {
			if string(row.EndpointID) != r.EndpointID || string(row.Feature) != r.FeatureName || string(row.Operation) != r.FeatureOperationName {
				continue
			}
			if code = string(row.Code); code == "SUCCESS" {
				ok++
			}
		}
		if ok != 1 {
			if ok > 1 {
				code = "more than one SUCCESS row"
			}
			fe.Failed = append(fe.Failed, FeatureFailure{Request: r, Code: code})
		}
	}
	if len(fe.Failed) > 0 || len(fe.Errors) > 0 {
		return data, fe
	}
	return data, nil
}
