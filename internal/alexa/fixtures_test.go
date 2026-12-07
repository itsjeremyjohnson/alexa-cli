package alexa

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// The files in testdata are live responses from one account, anonymized by
// internal/tools/anonymize: endpoints_full.json and groups.json are the
// "data" objects of CustomerSmartHome and listDeviceGroups, and
// alexa_devices.json is the devices-v2 body. endpoints_summary.json is
// endpoints_full.json projected onto queryEndpointsSummary's selection,
// which is what Amazon returns for that document; regenerate it with
// go test ./internal/alexa -run TestSummaryFixture -update.

var update = flag.Bool("update", false, "rewrite testdata/endpoints_summary.json")

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// selection is a parsed GraphQL selection set: field name to sub-selection,
// nil for a leaf.
type selection map[string]selection

// parseSelection reads the selection set of a one-operation document. It
// skips arguments, which is all the documents in query.go need.
func parseSelection(t *testing.T, doc string) selection {
	t.Helper()
	tokRE := regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*|[{}()]|[^\sA-Za-z_{}()]+`)
	toks := tokRE.FindAllString(doc, -1)
	i := 0
	for i < len(toks) && toks[i] != "{" {
		i++
	}
	var set func() selection
	set = func() selection {
		i++ // {
		s := selection{}
		for i < len(toks) && toks[i] != "}" {
			name := toks[i]
			i++
			if i < len(toks) && toks[i] == "(" {
				for depth := 0; ; i++ {
					if toks[i] == "(" {
						depth++
					} else if toks[i] == ")" {
						if depth--; depth == 0 {
							i++
							break
						}
					}
				}
			}
			s[name] = nil
			if i < len(toks) && toks[i] == "{" {
				s[name] = set()
			}
		}
		i++ // }
		return s
	}
	return set()
}

// project keeps only the selected fields, as a GraphQL server does.
func project(v any, sel selection) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, sub := range sel {
			e, ok := t[k]
			if !ok {
				continue
			}
			if sub == nil {
				out[k] = e
			} else {
				out[k] = project(e, sub)
			}
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = project(e, sel)
		}
		return out
	}
	return v
}

func summaryOf(t *testing.T, full []byte) []byte {
	t.Helper()
	var v any
	dec := json.NewDecoder(bytes.NewReader(full))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(project(v, parseSelection(t, queryEndpointsSummary)))
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

func TestSummaryFixtureIsTheFullFixtureProjectedOntoTheSummaryQuery(t *testing.T) {
	want := summaryOf(t, readFixture(t, "endpoints_full.json"))
	if *update {
		if err := os.WriteFile(filepath.Join("testdata", "endpoints_summary.json"), want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := readFixture(t, "endpoints_summary.json"); !bytes.Equal(got, want) {
		t.Fatal("testdata/endpoints_summary.json is stale; run go test ./internal/alexa -run TestSummaryFixture -update")
	}
	if len(want) > 60<<10 {
		t.Errorf("summary fixture is %d bytes; the summary query should stay under 60 KB", len(want))
	}
}

// graphQLServer answers every GraphQL request with data.
func graphQLServer(t *testing.T, data []byte) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":`))
		w.Write(data)
		w.Write([]byte(`}`))
	}))
	t.Cleanup(srv.Close)
	return NewClient(Config{BaseURL: srv.URL, ExtraCookies: []Cookie{{Name: "csrf", Value: "1"}}})
}

func TestFullEndpointsFixtureDecodesEnabledAndReachability(t *testing.T) {
	eps, _, err := graphQLServer(t, readFixture(t, "endpoints_full.json")).EndpointsFull(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(eps) != 76 {
		t.Fatalf("got %d endpoints, want 76", len(eps))
	}
	enabled, reach, serials := map[bool]int{}, map[string]int{}, 0
	for _, e := range eps {
		if e.Enabled == nil {
			t.Fatalf("endpoint %s: Enabled is nil", e.Key())
		}
		enabled[*e.Enabled]++
		reach[e.Reachability]++
		if e.SerialNumber != "" {
			serials++
		}
	}
	if !reflect.DeepEqual(enabled, map[bool]int{true: 76}) || !reflect.DeepEqual(reach, map[string]int{"REACHABLE": 76}) || serials != 8 {
		t.Errorf("enabled=%v reachability=%v serials=%d", enabled, reach, serials)
	}
}

func TestSummaryAndFullFixturesDecodeToTheSameEndpoints(t *testing.T) {
	full, _, err := graphQLServer(t, readFixture(t, "endpoints_full.json")).EndpointsFull(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	summary, err := graphQLServer(t, readFixture(t, "endpoints_summary.json")).Endpoints(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(summary) != 76 || !reflect.DeepEqual(full, summary) {
		t.Errorf("summary decode differs from full decode (%d vs %d items)", len(summary), len(full))
	}
}

func TestAlexaDevicesFixtureDecodesOnlineAndFamily(t *testing.T) {
	body := readFixture(t, "alexa_devices.json")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	defer srv.Close()
	devs, _, err := NewClient(Config{BaseURL: srv.URL}).AlexaDevices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	online, family := map[bool]int{}, map[string]int{}
	for _, d := range devs {
		// language and deviceTypeFriendlyName are null on every live device.
		if d.Online == nil || d.DeviceOwnerCustomerID == "" || d.DeviceAccountID == "" || d.Language != "" || d.DeviceTypeFriendlyName != "" {
			t.Fatalf("device %s: online=%v owner=%q account=%q language=%q type=%q",
				d.SerialNumber, d.Online, d.DeviceOwnerCustomerID, d.DeviceAccountID, d.Language, d.DeviceTypeFriendlyName)
		}
		online[*d.Online]++
		family[d.DeviceFamily]++
	}
	if len(devs) != 14 || !reflect.DeepEqual(online, map[bool]int{true: 6, false: 8}) ||
		!reflect.DeepEqual(family, map[string]int{"ECHO": 7, "EERO": 3, "VOX": 2, "WHA": 1, "KNIGHT": 1}) {
		t.Errorf("devices=%d online=%v family=%v", len(devs), online, family)
	}
}

// TestFixturesHoldNoSourceString compares the fixtures with the dumps they
// were made from. The dumps are personal, so they are not in the repo:
// set ALEXA_ANON_SOURCE to the directory holding them to run it.
func TestFixturesHoldNoSourceString(t *testing.T) {
	dir := os.Getenv("ALEXA_ANON_SOURCE")
	if dir == "" {
		t.Skip("ALEXA_ANON_SOURCE is not set")
	}
	keep := regexp.MustCompile(`^([A-Z][A-Z_]*|[a-z]{2}-[A-Z]{2})$`)
	values := func(b []byte, keys bool) map[string]bool {
		var v any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		var walk func(any)
		walk = func(v any) {
			switch x := v.(type) {
			case map[string]any:
				for k, e := range x {
					if keys {
						out[k] = true
					}
					walk(e)
				}
			case []any:
				for _, e := range x {
					walk(e)
				}
			case string:
				out[x] = true
			}
		}
		walk(v)
		return out
	}
	for _, name := range []string{"endpoints_full.json", "alexa_devices.json", "groups.json"} {
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		srcValues := values(src, false)
		for s := range values(readFixture(t, name), true) {
			if s != "" && srcValues[s] && !keep.MatchString(s) && !strings.Contains(string(src), `"`+s+`":`) {
				t.Errorf("%s: a source value survived anonymization (%d bytes)", name, len(s))
			}
		}
	}
}
