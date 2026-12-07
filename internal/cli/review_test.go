package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runRaw(argv ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(argv, strings.NewReader(""), &out, &errb, func(string) string { return "" })
	return code, out.String(), errb.String()
}

func TestDoubleDashIsNeverAFlagValue(t *testing.T) {
	f, base := newFake(t)
	code, _, stderr := run(base, "devices", "deregister", "amzn1.alexa.endpoint.plug", "--reason", "--", "--yes")
	if code != 2 || stderr != "alexa: flag --reason needs a value\n" {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if len(f.requests) != 0 {
		t.Errorf("sent %d requests", len(f.requests))
	}
}

func TestReasonEqualsDoubleDashIsSentLiterally(t *testing.T) {
	f, base := newFake(t)
	f.graphql["deregisterEndpoint"] = `{"data":{"deregisterEndpoint":{"endpointId":"amzn1.alexa.endpoint.plug","error":null}}}`
	if code, _, stderr := run(base, "devices", "deregister", "amzn1.alexa.endpoint.plug", "--reason=--", "--yes"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "deregisterEndpoint"); got != `{"deregistrationReason":"--","endpointId":"amzn1.alexa.endpoint.plug"}` {
		t.Errorf("variables = %s", got)
	}
}

// renameFake serves endpoints and Alexa devices for the cross-inventory
// rename rule.
func renameFake(t *testing.T, endpoints, devices string) (*fakeAlexa, string) {
	f, base := newFake(t)
	f.graphql["CustomerSmartHome"] = `{"data":{"endpoints":{"items":` + endpoints + `}}}`
	f.rest["GET /api/devices-v2/device?cached=false"] = devices
	f.graphql["SetEndpointFriendlyName"] = `{"data":{"setEndpointFriendlyName":{"endpoint":{"id":"amzn1.alexa.endpoint.hall"}}}}`
	return f, base
}

func TestRenameExactEndpointNameBeatsPartialAlexaDeviceName(t *testing.T) {
	f, base := renameFake(t,
		`[{"endpointId":"amzn1.alexa.endpoint.hall","friendlyName":"Hall"}]`,
		`[{"accountName":"Hall Echo","serialNumber":"G0HALL","deviceType":"T","deviceAccountId":"A"}]`)
	code, stdout, stderr := run(base, "devices", "rename", "Hall", "New")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "SetEndpointFriendlyName"); got != `{"input":{"endpointId":"amzn1.alexa.endpoint.hall","friendlyName":"New"}}` {
		t.Errorf("variables = %s", got)
	}
	if f.find("PUT /api/devices-v2/device/G0HALL") != nil {
		t.Error("Alexa device was renamed")
	}
	if want := "Renaming endpoint \"Hall\" (amzn1.alexa.endpoint.hall) to \"New\" with SetEndpointFriendlyName (experimental)\nRenamed.\n"; stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestRenameExactMatchesOnTwoDifferentDevicesIsUsageError(t *testing.T) {
	f, base := renameFake(t,
		`[{"endpointId":"amzn1.alexa.endpoint.den","friendlyName":"Den"}]`,
		`[{"accountName":"den","serialNumber":"G0DEN","deviceType":"T","deviceAccountId":"A"}]`)
	code, _, stderr := run(base, "devices", "rename", "Den", "New")
	want := "alexa: \"Den\" exactly names 2 devices; pass an id:\n" +
		"  G0DEN  den (Alexa device)\n  amzn1.alexa.endpoint.den  Den\n"
	if code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if f.find("SetEndpointFriendlyName") != nil || f.find("PUT /api/devices-v2/device/G0DEN") != nil {
		t.Error("a rename was sent")
	}
}

func TestRenamePartialMatchInEachInventoryIsAmbiguous(t *testing.T) {
	f, base := renameFake(t,
		`[{"endpointId":"amzn1.alexa.endpoint.lamp","friendlyName":"Office Lamp"}]`,
		`[{"accountName":"Office Echo","serialNumber":"G0OFF","deviceType":"T","deviceAccountId":"A"}]`)
	code, _, stderr := run(base, "devices", "rename", "office", "New")
	want := "alexa: \"office\" matches 2 devices; use an id or a longer name:\n" +
		"  G0OFF  Office Echo (Alexa device)\n  amzn1.alexa.endpoint.lamp  Office Lamp\n"
	if code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if f.find("SetEndpointFriendlyName") != nil || f.find("PUT /api/devices-v2/device/G0OFF") != nil {
		t.Error("a rename was sent")
	}
}

func TestSharedIDAliasIsAmbiguous(t *testing.T) {
	f, base := newFake(t)
	f.graphql["CustomerSmartHome"] = `{"data":{"endpoints":{"items":[
	 {"endpointId":"amzn1.alexa.endpoint.a","friendlyName":"Lamp A","legacyAppliance":{"applianceId":"SHARED_APPLIANCE"}},
	 {"endpointId":"amzn1.alexa.endpoint.b","friendlyName":"Lamp B","legacyAppliance":{"applianceId":"SHARED_APPLIANCE"}}]}}}`
	code, _, stderr := run(base, "groups", "add", "amzn1.alexa.group.kitchen", "SHARED_APPLIANCE")
	want := "alexa: id \"SHARED_APPLIANCE\" is shared by 2 devices; pass one of their own ids:\n" +
		"  amzn1.alexa.endpoint.a  Lamp A\n  amzn1.alexa.endpoint.b  Lamp B\n"
	if code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if f.find("addDevicesToGroup") != nil {
		t.Error("addDevicesToGroup was sent")
	}
}

const sessionSecret = "Atza|SESSION-SECRET-0123456789"

func TestSecretValuesAreRedactedFromAllOutput(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		status int
		body   string
		code   int
		stdout string
		stderr string
	}{
		{"server error body", []string{"endpoints"}, 400, "bad cookie " + sessionSecret, 1,
			"", "alexa: GET /api/endpoints: HTTP 400: bad cookie [redacted]\n"},
		{"graphql error message", []string{"groups list"}, 200,
			`{"data":null,"errors":[{"message":"cookie ` + sessionSecret + ` rejected"}]}`, 1,
			"", "alexa: graphql listDeviceGroups: cookie [redacted] rejected\n"},
		{"table output", []string{"groups list"}, 200,
			`{"data":{"listDeviceGroups":{"deviceGroups":[{"id":"g1","friendlyName":{"value":{"text":"` + sessionSecret + `"}}}]}}}`, 0,
			"NAME        ID  COUNT  MEMBERS\n[redacted]  g1  0      -\n", ""},
		{"json output", []string{"groups list", "--json"}, 200,
			`{"data":{"listDeviceGroups":{"deviceGroups":[{"id":"g1","friendlyName":{"value":{"text":"` + sessionSecret + `"}}}]}}}`, 0,
			"{\n  \"schema\": 1,\n  \"groups\": [\n    {\n      \"id\": \"g1\",\n      \"name\": \"[redacted]\",\n      \"members\": []\n    }\n  ]\n}\n", ""},
		{"raw output", []string{"groups list", "--raw"}, 200,
			`{"data":{"listDeviceGroups":{"deviceGroups":[{"id":"g1","friendlyName":{"value":{"text":"` + sessionSecret + `"}}}]}}}`, 0,
			"{\n  \"listDeviceGroups\": {\n    \"deviceGroups\": [\n      {\n        \"id\": \"g1\",\n        \"friendlyName\": {\n          \"value\": {\n            \"text\": \"[redacted]\"\n          }\n        }\n      }\n    ]\n  }\n}\n", ""},
		{"jsonl output", []string{"groups list", "-o", "jsonl"}, 200,
			`{"data":{"listDeviceGroups":{"deviceGroups":[{"id":"g1","friendlyName":{"value":{"text":"` + sessionSecret + `"}}}]}}}`, 0,
			"{\"id\":\"g1\",\"name\":\"[redacted]\",\"members\":[]}\n", ""},
		{"tsv output", []string{"groups list", "-o", "tsv"}, 200,
			`{"data":{"listDeviceGroups":{"deviceGroups":[{"id":"g1","friendlyName":{"value":{"text":"` + sessionSecret + `"}}}]}}}`, 0,
			"name\tid\tcount\tmember_ids\tmembers\n[redacted]\tg1\t0\t-\t-\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			argv := append([]string{"--base-url", srv.URL, "--cookie", "at-main=" + sessionSecret, "--cookie", "csrf=tok"},
				strings.Fields(strings.Join(tc.args, " "))...)
			code, stdout, stderr := runRaw(argv...)
			if code != tc.code || stdout != tc.stdout || stderr != tc.stderr {
				t.Errorf("code=%d\nstdout=%q\nstderr=%q", code, stdout, stderr)
			}
		})
	}
}

// wantSignInSteps is what an authentication failure prints for amazon.com.
const wantSignInSteps = "  1. Sign in at https://alexa.amazon.com in a browser.\n" +
	"  2. Open DevTools, Network tab, and reload. Right-click a request to the\n" +
	"     Alexa site and choose Copy as cURL (bash).\n" +
	"  3. pbpaste | alexa cookies import   (Linux: xclip -selection clipboard -o | ...)\n" +
	"  4. alexa auth status\n"

// privateCopy copies a testdata file to a 0600 file, so the permission
// warning does not depend on how Git checked it out.
func privateCopy(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), filepath.Base(path))
	if err := os.WriteFile(out, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCookieFileWithNoUsableCookieExits4BeforeAnyRequest(t *testing.T) {
	f, base := newFake(t)
	code, _, stderr := runRaw("--base-url", base, "--cookies", privateCopy(t, "testdata/stale.cookies"), "routines", "list")
	want := "alexa: no usable cookies: every cookie was expired or for a domain other than amazon.com. Sign in again:\n" + wantSignInSteps
	if code != 4 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if len(f.requests) != 0 {
		t.Errorf("sent %d requests", len(f.requests))
	}
}

func TestPostingCommandWithoutCSRFExits4BeforeAnyRequest(t *testing.T) {
	for _, args := range [][]string{{"groups", "list"}, {"devices", "list"}, {"groups", "create", "Den"}} {
		f, base := newFake(t)
		code, _, stderr := runRaw(append([]string{"--base-url", base, "--cookie", "session-id=1"}, args...)...)
		want := "alexa: this command sends a POST or PUT to Alexa and needs a csrf cookie. Sign in again, copying a request from the Alexa site:\n" + wantSignInSteps
		if code != 4 || stderr != want {
			t.Errorf("%v: code=%d stderr=%q", args, code, stderr)
		}
		if len(f.requests) != 0 {
			t.Errorf("%v: sent %d requests", args, len(f.requests))
		}
	}
}

func TestGetOnlyCommandRunsWithoutCSRF(t *testing.T) {
	_, base := newFake(t)
	code, stdout, stderr := runRaw("--base-url", base, "--cookie", "session-id=1", "devices", "list", "--alexa")
	if want := "NAME          FAMILY  ONLINE  ID\nKitchen Echo  -       -       G090XX\n"; code != 0 || stdout != want {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestUnauthorizedWithTruncatedBodyExits4WithSignInSteps(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, "short")
	}))
	defer srv.Close()
	code, _, stderr := run(srv.URL, "endpoints")
	want := "alexa: session expired or invalid (Amazon answered with a redirect or HTTP 401). To sign in again:\n" + wantSignInSteps
	if code != 4 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

func TestJSONOutputOfInvalidBodyFailsWithoutPrinting(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/devices-v2/device?cached=false"] = "<html>not json</html>"
	code, stdout, stderr := run(base, "devices", "list", "--alexa", "--json")
	if code != 1 || stdout != "" || stderr != "alexa: GET /api/devices-v2/device?cached=false: response is not a device list\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestEndpointsJSONFailsWhenWebsiteAPIURLMissing(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"other":"x"}`
	code, stdout, stderr := run(base, "endpoints", "--json")
	if code != 1 || stdout != "" || stderr != "alexa: GET /api/endpoints: response has no websiteApiUrl\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestSessionCheckIsAnAliasOfAuthStatus(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`
	code, stdout, _ := run(base, "session", "check", "--json")
	want := "{\n  \"schema\": 1,\n  \"ok\": true,\n  \"profile\": null,\n  \"domain\": \"amazon.com\",\n  \"cookie_file\": null,\n" +
		"  \"cookie_count\": 1,\n  \"csrf\": true,\n  \"imported_at\": null,\n  \"earliest_expiry\": null,\n  \"read\": true,\n  \"write_auth\": true\n}\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
}

func TestMutationWithoutResultFails(t *testing.T) {
	for _, body := range []string{
		`{"data":{}}`,
		`{"data":{"createDeviceGroup":{"deviceGroup":{"id":null}}}}`,
	} {
		f, base := newFake(t)
		f.graphql["createDeviceGroup"] = body
		code, stdout, stderr := run(base, "groups", "create", "Den")
		want := "alexa: graphql createDeviceGroup: Amazon returned no result (createDeviceGroup.deviceGroup.id is missing, empty or not a string)\n"
		if code != 1 || stderr != want || strings.Contains(stdout, "Created") {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", body, code, stdout, stderr)
		}
	}
}

func TestDiscoverPrintsWhatItWillDoBeforeSending(t *testing.T) {
	f, base := newFake(t)
	f.rest["POST /api/phoenix/discovery"] = "{}"
	code, stdout, _ := run(base, "devices", "discover")
	if code != 0 || stdout != "Starting device discovery (POST /api/phoenix/discovery)\nDiscovery started.\n" {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
}

func TestDiscoverAnnouncesEvenWhenRequestFails(t *testing.T) {
	_, base := newFake(t) // no discovery reply: the fake answers 404
	code, stdout, _ := run(base, "devices", "discover")
	if code != 1 || stdout != "Starting device discovery (POST /api/phoenix/discovery)\n" {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
}

func TestOversizedResponseIsRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "[")
		chunk := strings.Repeat(" ", 1<<20)
		for i := 0; i < 64; i++ {
			io.WriteString(w, chunk)
		}
		io.WriteString(w, "]")
	}))
	defer srv.Close()
	code, stdout, stderr := run(srv.URL, "routines", "list")
	want := fmt.Sprintf("alexa: GET /api/behaviors/v2/automations?limit=1000: response is larger than the %d MiB limit\n", 64)
	if code != 1 || stdout != "" || stderr != want {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

const uuidSerial = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

func TestRenameUUIDShapedSerialUsesAlexaDeviceREST(t *testing.T) {
	f, base := renameFake(t,
		`[{"endpointId":"amzn1.alexa.endpoint.tv","friendlyName":"TV","legacyIdentifiers":{"dmsIdentifier":{"deviceSerialNumber":{"value":{"text":"`+uuidSerial+`"}}}}}]`,
		`[{"accountName":"Living Room TV","serialNumber":"`+uuidSerial+`","deviceType":"AFTT","deviceAccountId":"ACC9"}]`)
	f.rest["PUT /api/devices-v2/device/"+uuidSerial] = `{}`
	code, stdout, stderr := run(base, "devices", "rename", uuidSerial, "New")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	req := f.find("PUT /api/devices-v2/device/" + uuidSerial)
	if req == nil {
		t.Fatal("PUT not sent")
	}
	if want := `{"accountName":"New","serialNumber":"` + uuidSerial + `","deviceAccountId":"ACC9","deviceType":"AFTT"}`; req.Body != want {
		t.Errorf("body = %s", req.Body)
	}
	if f.find("SetEndpointFriendlyName") != nil {
		t.Error("SetEndpointFriendlyName was sent")
	}
	if want := "Renaming Alexa device \"Living Room TV\" (" + uuidSerial + ") to \"New\" with PUT /api/devices-v2/device/" + uuidSerial + "\nRenamed.\n"; stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestForgetRefusesUUIDShapedAliasSharedByTwoEndpoints(t *testing.T) {
	const shared = "11111111-2222-3333-4444-555555555555"
	f, base := newFake(t)
	f.graphql["CustomerSmartHome"] = `{"data":{"endpoints":{"items":[
	 {"endpointId":"amzn1.alexa.endpoint.a","friendlyName":"Lamp A","legacyAppliance":{"applianceId":"` + shared + `"}},
	 {"endpointId":"amzn1.alexa.endpoint.b","friendlyName":"Lamp B","legacyAppliance":{"applianceId":"` + shared + `"}}]}}}`
	f.graphql["forgetEndpoint"] = `{"data":{"forgetEndpoint":{"endpointId":"amzn1.alexa.endpoint.a"}}}`
	code, _, stderr := run(base, "devices", "forget", shared, "--yes")
	want := "alexa: id \"" + shared + "\" is shared by 2 devices; pass one of their own ids:\n" +
		"  amzn1.alexa.endpoint.a  Lamp A\n  amzn1.alexa.endpoint.b  Lamp B\n"
	if code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if f.find("forgetEndpoint") != nil {
		t.Error("forgetEndpoint was sent")
	}
}

func TestForgetUnlistedIDIsUsedAsGiven(t *testing.T) {
	f, base := newFake(t)
	f.graphql["forgetEndpoint"] = `{"data":{"forgetEndpoint":{"endpointId":"amzn1.alexa.endpoint.hidden"}}}`
	if code, _, stderr := run(base, "devices", "forget", "amzn1.alexa.endpoint.hidden", "--yes"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "forgetEndpoint"); got != `{"allowDmsBackedEndpoint":false,"endpointId":"amzn1.alexa.endpoint.hidden"}` {
		t.Errorf("variables = %s", got)
	}
}

func TestCookieValueIsRedactedEvenInEarlyErrors(t *testing.T) {
	code, stdout, stderr := runRaw("--cookie", "csrf=test-secret", "test-secret")
	if code != 2 || strings.Contains(stdout+stderr, "test-secret") || !strings.HasPrefix(stderr, "alexa: unknown command \"[redacted]\"\n") {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestCookieFileValueIsRedactedEvenInEarlyErrors(t *testing.T) {
	code, stdout, stderr := runRaw("--cookies", "testdata/stale.cookies", "expired-csrf-value")
	if code != 2 || strings.Contains(stdout+stderr, "expired-csrf-value") || !strings.HasPrefix(stderr, "alexa: unknown command \"[redacted]\"\n") {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestWhitespaceCookieValueDoesNotCorruptJSON(t *testing.T) {
	_, base := newFake(t)
	code, stdout, _ := run(base, "groups", "list", "--raw", "--cookie", "pad=        ")
	if code != 0 || !json.Valid([]byte(stdout)) {
		t.Fatalf("code=%d stdout=%q", code, stdout)
	}
	if !strings.Contains(stdout, "\n        \"memberDevices\": {\n          \"items\": [\n") || strings.Contains(stdout, "[redacted]") {
		t.Errorf("indentation changed: %q", stdout)
	}
}

func TestDeeplyNestedJSONFailsFastWithDepthMessage(t *testing.T) {
	f, base := newFake(t)
	// 1,000 levels deep, with about 2 MiB of leaves at the innermost level.
	body := strings.Repeat("[", 1000) + strings.Repeat("1,", 1<<20) + "1" + strings.Repeat("]", 1000)
	f.rest["GET /api/behaviors/v2/automations?limit=1000"] = body
	// The exact message proves the decoder stopped at the depth limit instead
	// of walking the leaves; a wall-clock bound would flake under -race.
	code, stdout, stderr := run(base, "routines", "list", "--raw")
	if code != 1 || stdout != "" || stderr != "alexa: response nests deeper than 32 levels; not printed as JSON\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestJSONIndentationStopsGrowingPastSixteenLevels(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/behaviors/v2/automations?limit=1000"] = strings.Repeat("[", 20) + "1" + strings.Repeat("]", 20)
	code, stdout, _ := run(base, "routines", "list", "--raw")
	if code != 0 || !json.Valid([]byte(stdout)) {
		t.Fatalf("code=%d stdout=%q", code, stdout)
	}
	if want := "\n" + strings.Repeat("  ", 16) + "1\n"; !strings.Contains(stdout, want) || strings.Contains(stdout, strings.Repeat("  ", 17)) {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestMutationResultMustBeAString(t *testing.T) {
	f, base := newFake(t)
	f.graphql["createDeviceGroup"] = `{"data":{"createDeviceGroup":{"deviceGroup":{"id":true}}}}`
	code, stdout, stderr := run(base, "groups", "create", "Den")
	want := "alexa: graphql createDeviceGroup: Amazon returned no result (createDeviceGroup.deviceGroup.id is missing, empty or not a string)\n"
	if code != 1 || stderr != want || strings.Contains(stdout, "Created") {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestSessionCheckFailsWithoutWebsiteAPIURL(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"other":"x"}`
	f.rest["GET /api/ping"] = "pong"
	code, stdout, stderr := run(base, "auth", "status", "--fields", "read,write_auth")
	if code != 1 || stdout != "READ   WRITE-AUTH\nfalse  false\n" || stderr != "alexa: GET /api/endpoints: response has no websiteApiUrl\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestSessionCheckOKUsesEndpointsNotPing(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`
	code, stdout, _ := run(base, "auth", "status")
	want := "Profile:     -\nDomain:      amazon.com\nCookie file: -\nCookies:     1\ncsrf:        present\nImported:    -\n" +
		"Expires:     no fixed expiry (session cookies)\nRead:        ok\nWrite-auth:  ok\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
	if f.find("GET /api/ping") != nil {
		t.Error("/api/ping was requested")
	}
}

func TestDevicesListOmitsLongApplianceIDButResolvesIt(t *testing.T) {
	long := "SKILL_" + strings.Repeat("eyJza2lsbElkIjoiYW16bjEuYXNr", 12)
	f, base := newFake(t)
	f.graphql["CustomerSmartHome"] = `{"data":{"endpoints":{"items":[
	 {"endpointId":"amzn1.alexa.endpoint.fan","friendlyName":"Fan","isEnabled":null,"legacyAppliance":{"applianceId":"` + long + `"}}]}}}`
	f.graphql["addDevicesToGroup"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.living"}}}}`
	code, stdout, _ := run(base, "devices", "list")
	want := "NAME  ID        ENABLED  CATEGORIES\nFan   oint.fan  -        -\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
	if code, _, stderr := run(base, "groups", "add", "Living Room", long); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "addDevicesToGroup"); got != `{"deviceGroupId":"amzn1.alexa.group.living","memberDeviceIds":["amzn1.alexa.endpoint.fan"]}` {
		t.Errorf("variables = %s", got)
	}
}

func TestRoutinesListEmptyBodyIsAnEmptyTable(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/behaviors/v2/automations?limit=1000"] = ""
	code, stdout, stderr := run(base, "routines", "list")
	if code != 0 || stdout != "NAME  STATUS  ID  TRIGGER\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestRoutinesListEmptyBodyIsEmptyJSONArray(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/behaviors/v2/automations?limit=1000"] = ""
	code, stdout, stderr := run(base, "routines", "list", "--json")
	if code != 0 || stdout != "{\n  \"schema\": 1,\n  \"routines\": []\n}\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestRoutinesListNonArrayBodyFails(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/behaviors/v2/automations?limit=1000"] = `{"automations":[]}`
	code, stdout, stderr := run(base, "routines", "list")
	if code != 1 || stdout != "" || stderr != "alexa: GET /api/behaviors/v2/automations?limit=1000: response is not a JSON array of routines\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestGroupsReplaceRefusesPartialMemberName(t *testing.T) {
	f, base := newFake(t)
	f.graphql["replaceDevicesInGroup"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.living"}}}}`
	code, _, stderr := run(base, "groups", "replace", "Living Room", "coffee", "--yes")
	want := "alexa: \"coffee\" is not an exact device id or name; this command needs one. Names containing it:\n" +
		"  amzn1.alexa.endpoint.plug  Coffee Plug\n"
	if code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if f.find("replaceDevicesInGroup") != nil {
		t.Error("replaceDevicesInGroup was sent")
	}
}

func TestBaseURLOutsideAmazonOrLoopbackIsRefusedBeforeAnyRequest(t *testing.T) {
	for _, tc := range []struct{ url, want string }{
		{"https://collector.example.net", "alexa: --base-url host collector.example.net is not alexa.amazon.com, a subdomain of amazon.com, or a loopback address; your Amazon cookies would be sent to it\n"},
		{"https://amazon.com.example.net", "alexa: --base-url host amazon.com.example.net is not alexa.amazon.com, a subdomain of amazon.com, or a loopback address; your Amazon cookies would be sent to it\n"},
		{"http://alexa.amazon.com", "alexa: --base-url must use https unless the host is a loopback address\n"},
		{"ftp://127.0.0.1", "alexa: --base-url must be an http or https URL\n"},
	} {
		code, stdout, stderr := runRaw("--base-url", tc.url, "--cookie", "csrf=tok", "session", "check")
		if code != 2 || stdout != "" || stderr != tc.want {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", tc.url, code, stdout, stderr)
		}
	}
}

func TestValueFlagDoesNotSwallowTheNextFlag(t *testing.T) {
	f, base := newFake(t)
	code, _, stderr := run(base, "devices", "deregister", "amzn1.alexa.endpoint.plug", "--reason", "--yes")
	want := "alexa: flag --reason needs a value; to pass a value starting with --, write --reason=VALUE\n"
	if code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if len(f.requests) != 0 {
		t.Errorf("sent %d requests", len(f.requests))
	}
}

func TestRoutinesListWarnsWhenThePageIsFull(t *testing.T) {
	f, base := newFake(t)
	items := make([]string, 1000)
	for i := range items {
		items[i] = fmt.Sprintf(`{"automationId":"r%d","name":"R%d","status":"ENABLED"}`, i, i)
	}
	f.rest["GET /api/behaviors/v2/automations?limit=1000"] = "[" + strings.Join(items, ",") + "]"
	code, stdout, stderr := run(base, "routines", "list", "--json")
	want := "warning: Amazon returned 1000 routines, the most one request returns; the list may be incomplete\n"
	if code != 0 || !json.Valid([]byte(stdout)) || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}
