package alexa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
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
