package alexa

import (
	"encoding/json"
	"errors"
	"strconv"
)

// Responses are decoded into wire structs. Leaf fields use the lenient types
// below, so a leaf of an unexpected type reads as empty instead of failing
// the whole response. Only a missing or mistyped top-level container is an
// error.

// decodeLenient decodes one item into v. A field of the wrong JSON type is
// left empty rather than failing the item.
func decodeLenient(raw json.RawMessage, v any) error {
	err := json.Unmarshal(raw, v)
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		return nil
	}
	return err
}

// field walks keys through nested JSON objects. A missing key or a non-object
// on the way yields nil. It reads single values out of mutation results.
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

// flexString decodes a string, number or boolean as text and anything else
// as "" without failing the surrounding decode.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	*f = flexString(str(b))
	return nil
}

// flexText decodes a name given either as a plain string or as
// {"value":{"text":"..."}}; anything else is "".
type flexText string

func (f *flexText) UnmarshalJSON(b []byte) error {
	if s := str(b); s != "" {
		*f = flexText(s)
		return nil
	}
	var w wireText
	if json.Unmarshal(b, &w) == nil {
		*f = flexText(w.Value.Text)
	}
	return nil
}

// optBool decodes a JSON boolean. Null, a missing field and any other type
// leave Set false.
type optBool struct {
	Set, Val bool
}

func (o *optBool) UnmarshalJSON(b []byte) error {
	var v bool
	if string(b) != "null" && json.Unmarshal(b, &v) == nil {
		o.Set, o.Val = true, v
	}
	return nil
}

func (o optBool) ptr() *bool {
	if !o.Set {
		return nil
	}
	v := o.Val
	return &v
}
