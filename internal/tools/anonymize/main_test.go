package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// strs collects every string, key or value, in a JSON document.
func strs(t *testing.T, doc string) map[string]bool {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	var walk func(any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			for k, e := range t {
				out[k] = true
				walk(e)
			}
		case []any:
			for _, e := range t {
				walk(e)
			}
		case string:
			out[t] = true
		}
	}
	walk(v)
	return out
}

const endpointsSource = `{"endpoints":{"items":[{"endpointId":"amzn1.alexa.endpoint.9f1c2d3e","friendlyName":"Jeremy's Office Lamp",
 "displayCategories":{"all":[{"value":"LIGHT"}]},"serialNumber":{"type":"S","value":{"text":"G0911W0123456789"}},
 "legacyAppliance":{"applianceId":"SKILL_abc123xyz","isEnabled":true,"applianceNetworkState":{"reachability":"REACHABLE"},
 "deduplicatedAliasesByEntityId":{"5d9a1c7e-1234-4abc-9def-0123456789ab":["Lamp"]}}}]}}`

const devicesSource = `[{"accountName":"Jeremy's Echo","serialNumber":"G0911W0123456789","language":"en-US","online":true,"deviceFamily":"ECHO"}]`

func TestAnonymizeReplacesEveryIdentifyingStringAndKeepsLinks(t *testing.T) {
	a := newAnonymizer()
	var outs []string
	for _, src := range []string{endpointsSource, devicesSource} {
		b, err := a.anonymize(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		outs = append(outs, string(b))
	}
	want0 := `{"endpoints":{"items":[{"displayCategories":{"all":[{"value":"LIGHT"}]},"endpointId":"amzn1.alexa.endpoint.anon-0001","friendlyName":"Name 2","legacyAppliance":{"applianceId":"s0003","applianceNetworkState":{"reachability":"REACHABLE"},"deduplicatedAliasesByEntityId":{"00000000-0000-4000-8000-000000000004":["s0005"]},"isEnabled":true},"serialNumber":{"type":"S","value":{"text":"SER00000006"}}}]}}` + "\n"
	want1 := `[{"accountName":"Name 7","deviceFamily":"ECHO","language":"en-US","online":true,"serialNumber":"SER00000006"}]` + "\n"
	if outs[0] != want0 {
		t.Errorf("endpoints =\n%s\nwant\n%s", outs[0], want0)
	}
	if outs[1] != want1 {
		t.Errorf("devices =\n%s\nwant\n%s", outs[1], want1)
	}
	src := strs(t, endpointsSource)
	for s := range strs(t, devicesSource) {
		src[s] = true
	}
	for _, out := range outs {
		for s := range strs(t, out) {
			if src[s] && !enumRE.MatchString(s) && !languageRE.MatchString(s) && !isKey(s) {
				t.Errorf("source string %q survived", s)
			}
		}
	}
}

// isKey reports the ordinary field names that are kept on purpose.
func isKey(s string) bool {
	return strings.Contains(endpointsSource+devicesSource, `"`+s+`":`) && !digitRE.MatchString(s)
}
