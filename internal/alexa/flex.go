package alexa

import (
	"encoding/json"
	"strconv"
)

// The live response shapes have not been observed, so the helpers in this
// file read a field by path and turn anything missing or oddly typed into an
// empty value instead of an error.

// field walks keys through nested JSON objects. A missing key or a non-object
// on the way yields nil.
func field(raw json.RawMessage, keys ...string) json.RawMessage {
	for _, k := range keys {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) != nil {
			return nil
		}
		raw = obj[k]
	}
	return raw
}

// str returns a JSON string, number or boolean as text; anything else is "".
func str(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	}
	return ""
}

// text reads a name given either as a plain string or as
// {"value":{"text":"..."}}.
func text(raw json.RawMessage) string {
	if s := str(raw); s != "" {
		return s
	}
	return str(field(raw, "value", "text"))
}

// boolOrNil returns a JSON boolean, or nil for null, a missing field or any
// other type.
func boolOrNil(raw json.RawMessage) *bool {
	var b bool
	if raw == nil || json.Unmarshal(raw, &b) != nil || string(raw) == "null" {
		return nil
	}
	return &b
}

// items returns the elements of a JSON array, or nil for anything else.
func items(raw json.RawMessage) []json.RawMessage {
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) != nil {
		return nil
	}
	return arr
}

// flexString decodes a string, number or boolean as text and anything else
// as "" without failing the surrounding decode.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	*f = flexString(str(b))
	return nil
}
