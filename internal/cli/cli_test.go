package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// request is one call the fake Alexa server received.
type request struct {
	Method, Path, Operation string
	Body                    string
}

// fakeAlexa answers REST paths and GraphQL operations with canned bodies and
// records every request.
type fakeAlexa struct {
	mu       sync.Mutex
	requests []request
	rest     map[string]string // "METHOD /path" -> body
	graphql  map[string]string // operationName -> body
}

func (f *fakeAlexa) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	req := request{Method: r.Method, Path: r.URL.RequestURI(), Body: string(b)}
	var reply string
	if r.URL.Path == "/nexus/v1/graphql" {
		var q struct{ Query string }
		json.Unmarshal(b, &q)
		f := strings.Fields(q.Query)
		if len(f) > 1 {
			req.Operation = strings.SplitN(f[1], "(", 2)[0]
		}
	}
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	var ok bool
	if req.Operation != "" {
		reply, ok = f.graphql[req.Operation]
	} else {
		reply, ok = f.rest[r.Method+" "+req.Path]
	}
	if !ok {
		http.Error(w, "unexpected request", http.StatusNotFound)
		return
	}
	w.Write([]byte(reply))
}

func (f *fakeAlexa) find(op string) *request {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.requests {
		if f.requests[i].Operation == op || f.requests[i].Method+" "+f.requests[i].Path == op {
			return &f.requests[i]
		}
	}
	return nil
}

const groupsData = `{"data":{"listDeviceGroups":{"deviceGroups":[
 {"id":"amzn1.alexa.group.kitchen","friendlyName":{"value":{"text":"Kitchen"}},"memberDevices":{"items":[
   {"id":"amzn1.alexa.endpoint.lamp","friendlyNameObject":{"value":{"text":"Kitchen Lamp"}},"dmsIdentifier":null},
   {"id":"amzn1.alexa.endpoint.echo","friendlyNameObject":null,"dmsIdentifier":{"deviceType":"A3S5BH2HU6VAYF","dsn":"G090XX"}}]},
  "speakerConfiguration":null},
 {"id":"amzn1.alexa.group.living","friendlyName":{"value":{"text":"Living Room"}},"memberDevices":{"items":[]}}
]}}}`

const endpointsData = `{"data":{"endpoints":{"items":[
 {"endpointId":"amzn1.alexa.endpoint.lamp","id":"lamp","friendlyName":"Kitchen Lamp","displayCategories":{"all":[{"value":"LIGHT"}]},"isEnabled":true,"legacyAppliance":{"applianceId":"AAA_lamp"}},
 {"endpointId":"amzn1.alexa.endpoint.plug","id":"plug","friendlyNameObject":{"value":{"text":"Coffee Plug"}},"displayCategories":{"all":[{"value":"SMARTPLUG"},{"value":"OTHER"}]},"isEnabled":false},
 {"endpointId":"amzn1.alexa.endpoint.echo","friendlyName":"Kitchen Echo","isEnabled":null,"legacyIdentifiers":{"dmsIdentifier":{"deviceType":{"type":"t","value":{"text":"A3S5BH2HU6VAYF"}},"deviceSerialNumber":{"type":"s","value":{"text":"G090XX"}}}}}
]}}}`

const alexaDevices = `[{"accountName":"Kitchen Echo","serialNumber":"G090XX","deviceType":"A3S5BH2HU6VAYF","deviceAccountId":"ACC1","deviceOwnerCustomerId":"CUST"}]`

func newFake(t *testing.T) (*fakeAlexa, string) {
	t.Helper()
	f := &fakeAlexa{
		rest: map[string]string{
			"GET /api/devices-v2/device?cached=false": alexaDevices,
		},
		graphql: map[string]string{
			"listDeviceGroups":  groupsData,
			"CustomerSmartHome": endpointsData,
		},
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv.URL
}

func run(base string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	argv := append([]string{"--base-url", base, "--cookie", "csrf=tok"}, args...)
	code := Run(argv, strings.NewReader(""), &out, &errb, func(string) string { return "" })
	return code, out.String(), errb.String()
}

func TestResolveAcceptsIDExactNameAndUniqueSubstring(t *testing.T) {
	cands := []candidate{
		{ids: []string{"g1"}, name: "Kitchen"},
		{ids: []string{"g2"}, name: "Kitchen Nook"},
		{ids: []string{"g3"}, name: "Living Room"},
	}
	for arg, want := range map[string]string{"g2": "g2", "KITCHEN": "g1", "living": "g3", "nook": "g2"} {
		got, err := resolve("group", arg, cands, matchSubstring)
		if err != nil || got.id() != want {
			t.Errorf("resolve(%q) = %q, %v; want %q", arg, got.id(), err, want)
		}
	}
}

func TestResolveAmbiguousSubstringListsCandidates(t *testing.T) {
	cands := []candidate{{ids: []string{"g1"}, name: "Upstairs Bath"}, {ids: []string{"g2"}, name: "Downstairs Bath"}}
	_, err := resolve("group", "bath", cands, matchSubstring)
	want := "\"bath\" matches 2 groups; use an id or a longer name:\n  g1  Upstairs Bath\n  g2  Downstairs Bath"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
}

func TestGroupNotFoundIsUsageError(t *testing.T) {
	f, base := newFake(t)
	code, _, stderr := run(base, "groups", "rename", "garage", "Shop")
	if code != 2 || stderr != "alexa: no group matches \"garage\"\n" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if f.find("updateDeviceGroupFriendlyName") != nil {
		t.Error("rename was sent")
	}
}

func TestDeleteWithoutYesSendsNoMutationAndExits2(t *testing.T) {
	f, base := newFake(t)
	code, stdout, _ := run(base, "groups", "delete", "amzn1.alexa.group.kitchen")
	if code != 2 {
		t.Fatalf("code = %d", code)
	}
	if want := "Target group: \"Kitchen\" (amzn1.alexa.group.kitchen)\nWould delete group \"Kitchen\" (amzn1.alexa.group.kitchen).\n"; stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
	if f.find("deleteDeviceGroup") != nil {
		t.Error("deleteDeviceGroup was sent")
	}
}

func TestGroupsAddByNameSendsResolvedIDsOnce(t *testing.T) {
	f, base := newFake(t)
	f.graphql["addDevicesToGroup"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.living"}}}}`
	code, _, stderr := run(base, "groups", "add", "living", "coffee", "Kitchen Lamp", "COFFEE PLUG")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	req := f.find("addDevicesToGroup")
	if req == nil {
		t.Fatal("addDevicesToGroup not sent")
	}
	var body struct{ Variables json.RawMessage }
	json.Unmarshal([]byte(req.Body), &body)
	want := `{"deviceGroupId":"amzn1.alexa.group.living","memberDeviceIds":["amzn1.alexa.endpoint.plug","amzn1.alexa.endpoint.lamp"]}`
	if string(body.Variables) != want {
		t.Errorf("variables = %s", body.Variables)
	}
}

func TestRenameAlexaDeviceUsesRESTPutWithDeviceFields(t *testing.T) {
	f, base := newFake(t)
	f.rest["PUT /api/devices-v2/device/G090XX"] = `{}`
	code, stdout, stderr := run(base, "devices", "rename", "kitchen echo", "Pantry Echo")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	req := f.find("PUT /api/devices-v2/device/G090XX")
	if req == nil {
		t.Fatal("PUT not sent")
	}
	want := `{"accountName":"Pantry Echo","serialNumber":"G090XX","deviceAccountId":"ACC1","deviceType":"A3S5BH2HU6VAYF"}`
	if req.Body != want {
		t.Errorf("body = %s", req.Body)
	}
	if !strings.HasPrefix(stdout, `Renaming Alexa device "Kitchen Echo" (G090XX) to "Pantry Echo" with PUT /api/devices-v2/device/G090XX`) {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestRenamePlainEndpointUsesSetEndpointFriendlyName(t *testing.T) {
	f, base := newFake(t)
	f.graphql["SetEndpointFriendlyName"] = `{"data":{"setEndpointFriendlyName":{"endpoint":{"id":"plug"}}}}`
	code, _, stderr := run(base, "devices", "rename", "coffee", "Espresso Plug")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	req := f.find("SetEndpointFriendlyName")
	if req == nil {
		t.Fatal("SetEndpointFriendlyName not sent")
	}
	var body struct{ Variables json.RawMessage }
	json.Unmarshal([]byte(req.Body), &body)
	if want := `{"input":{"endpointId":"amzn1.alexa.endpoint.plug","friendlyName":"Espresso Plug"}}`; string(body.Variables) != want {
		t.Errorf("variables = %s", body.Variables)
	}
}

func TestDevicesListShowsEndpointTable(t *testing.T) {
	_, base := newFake(t)
	code, stdout, _ := run(base, "devices", "list")
	want := "" +
		"ENDPOINT ID                NAME          CATEGORIES       ENABLED  SERIAL\n" +
		"amzn1.alexa.endpoint.lamp  Kitchen Lamp  LIGHT            true     -\n" +
		"amzn1.alexa.endpoint.plug  Coffee Plug   SMARTPLUG,OTHER  false    -\n" +
		"amzn1.alexa.endpoint.echo  Kitchen Echo  -                -        G090XX\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=\n%s", code, stdout)
	}
}

func TestRoutinesListShowsUtteranceTrigger(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/behaviors/v2/automations?limit=1000"] = `[{"automationId":"amzn1.alexa.automation.abc","name":"Good night","status":"ENABLED",
	 "triggers":[{"type":"CustomUtterance","payload":{"utterances":["good night","bedtime"]}}],"sequence":{}}]`
	code, stdout, _ := run(base, "routines", "list")
	want := "" +
		"AUTOMATION ID               STATUS   NAME        TRIGGER\n" +
		"amzn1.alexa.automation.abc  ENABLED  Good night  CustomUtterance \"good night\" / \"bedtime\"\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=\n%s", code, stdout)
	}
}

func TestGroupsListJSONPrintsRawData(t *testing.T) {
	_, base := newFake(t)
	code, stdout, _ := run(base, "groups", "list", "--json")
	var got struct {
		ListDeviceGroups struct {
			DeviceGroups []struct{ ID string }
		}
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || code != 0 {
		t.Fatalf("code=%d err=%v stdout=%s", code, err, stdout)
	}
	if len(got.ListDeviceGroups.DeviceGroups) != 2 || got.ListDeviceGroups.DeviceGroups[1].ID != "amzn1.alexa.group.living" {
		t.Errorf("stdout = %s", stdout)
	}
}

func TestGlobalFlagsAfterSubcommandWork(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`
	var out bytes.Buffer
	code := Run([]string{"session", "check", "--cookie", "csrf=tok", "--base-url", base}, strings.NewReader(""), &out, io.Discard, func(string) string { return "" })
	if code != 0 || out.String() != "session ok\n" {
		t.Errorf("code=%d out=%q", code, out.String())
	}
}

// variables returns the "variables" object of the first GraphQL request for
// op, as sent.
func variables(t *testing.T, f *fakeAlexa, op string) string {
	t.Helper()
	req := f.find(op)
	if req == nil {
		t.Fatalf("%s not sent", op)
	}
	var body struct{ Variables json.RawMessage }
	if err := json.Unmarshal([]byte(req.Body), &body); err != nil {
		t.Fatal(err)
	}
	return string(body.Variables)
}

func TestDeregisterSendsEndpointIDWithoutReasonByDefault(t *testing.T) {
	f, base := newFake(t)
	f.graphql["deregisterEndpoint"] = `{"data":{"deregisterEndpoint":{"endpointId":"amzn1.alexa.endpoint.plug","error":null}}}`
	code, stdout, stderr := run(base, "devices", "deregister", "amzn1.alexa.endpoint.plug", "--yes")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "deregisterEndpoint"); got != `{"endpointId":"amzn1.alexa.endpoint.plug"}` {
		t.Errorf("variables = %s", got)
	}
	if want := "Target endpoint: \"Coffee Plug\" (amzn1.alexa.endpoint.plug)\nDeregistered.\n"; stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestDeregisterSendsReasonWhenGiven(t *testing.T) {
	f, base := newFake(t)
	f.graphql["deregisterEndpoint"] = `{"data":{"deregisterEndpoint":{"endpointId":"amzn1.alexa.endpoint.plug","error":null}}}`
	code, _, stderr := run(base, "devices", "deregister", "amzn1.alexa.endpoint.plug", "--reason", "sold", "--yes")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "deregisterEndpoint"); got != `{"deregistrationReason":"sold","endpointId":"amzn1.alexa.endpoint.plug"}` {
		t.Errorf("variables = %s", got)
	}
}

func TestDeregisterResultErrorCodeFailsWithItsMessage(t *testing.T) {
	f, base := newFake(t)
	f.graphql["deregisterEndpoint"] = `{"data":{"deregisterEndpoint":{"endpointId":null,"error":{"code":"NOT_ALLOWED","message":"Device cannot be deregistered"}}}}`
	code, _, stderr := run(base, "devices", "deregister", "amzn1.alexa.endpoint.plug", "--yes")
	if code != 1 || stderr != "alexa: deregisterEndpoint failed: NOT_ALLOWED: Device cannot be deregistered\n" {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

func TestForgetSendsAllowDMSFalseUnlessFlagGiven(t *testing.T) {
	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{nil, `{"allowDmsBackedEndpoint":false,"endpointId":"amzn1.alexa.endpoint.echo"}`},
		{[]string{"--allow-dms"}, `{"allowDmsBackedEndpoint":true,"endpointId":"amzn1.alexa.endpoint.echo"}`},
	} {
		f, base := newFake(t)
		f.graphql["forgetEndpoint"] = `{"data":{"forgetEndpoint":{"endpointId":"amzn1.alexa.endpoint.echo"}}}`
		args := append([]string{"devices", "forget", "amzn1.alexa.endpoint.echo", "--yes"}, tc.flags...)
		if code, _, stderr := run(base, args...); code != 0 {
			t.Fatalf("%v: code=%d stderr=%s", tc.flags, code, stderr)
		}
		if got := variables(t, f, "forgetEndpoint"); got != tc.want {
			t.Errorf("%v: variables = %s", tc.flags, got)
		}
	}
}

func TestGroupsListShowsMemberNames(t *testing.T) {
	_, base := newFake(t)
	code, stdout, _ := run(base, "groups", "list")
	want := "" +
		"GROUP ID                   NAME         COUNT  MEMBERS          MEMBER IDS\n" +
		"amzn1.alexa.group.kitchen  Kitchen      2      Kitchen Lamp, -  amzn1.alexa.endpoint.lamp,amzn1.alexa.endpoint.echo\n" +
		"amzn1.alexa.group.living   Living Room  0      -                -\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=\n%s", code, stdout)
	}
}

func TestGroupsCreateSendsResolvedMembers(t *testing.T) {
	f, base := newFake(t)
	f.graphql["createDeviceGroup"] = `{"data":{"createDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.play"}}}}`
	code, stdout, stderr := run(base, "groups", "create", "Play room", "coffee plug")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "createDeviceGroup"); got != `{"friendlyName":"Play room","memberDeviceIds":["amzn1.alexa.endpoint.plug"]}` {
		t.Errorf("variables = %s", got)
	}
	want := "Creating group \"Play room\"\nMember: \"Coffee Plug\" (amzn1.alexa.endpoint.plug)\nCreated group amzn1.alexa.group.play.\n"
	if stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestGroupsCreateWithoutMembersSendsEmptyList(t *testing.T) {
	f, base := newFake(t)
	f.graphql["createDeviceGroup"] = `{"data":{"createDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.play"}}}}`
	if code, _, stderr := run(base, "groups", "create", "Play room"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "createDeviceGroup"); got != `{"friendlyName":"Play room","memberDeviceIds":[]}` {
		t.Errorf("variables = %s", got)
	}
}

func TestGroupsDeleteRefusesUniqueSubstring(t *testing.T) {
	f, base := newFake(t)
	f.graphql["deleteDeviceGroup"] = `{"data":{"deleteDeviceGroup":{"deviceGroupId":"amzn1.alexa.group.living"}}}`
	code, _, stderr := run(base, "groups", "delete", "living", "--yes")
	want := "alexa: \"living\" is not an exact group id or name; this command needs one. Names containing it:\n  amzn1.alexa.group.living  Living Room\n"
	if code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if f.find("deleteDeviceGroup") != nil {
		t.Error("delete was sent")
	}
}

func TestGroupsDeleteAcceptsExactNameInAnyCase(t *testing.T) {
	f, base := newFake(t)
	f.graphql["deleteDeviceGroup"] = `{"data":{"deleteDeviceGroup":{"deviceGroupId":"amzn1.alexa.group.living"}}}`
	code, _, stderr := run(base, "groups", "delete", "LIVING ROOM", "--yes")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "deleteDeviceGroup"); got != `{"deviceGroupId":"amzn1.alexa.group.living"}` {
		t.Errorf("variables = %s", got)
	}
}

func TestRefusalWithJSONKeepsStdoutEmpty(t *testing.T) {
	_, base := newFake(t)
	code, stdout, stderr := run(base, "groups", "delete", "amzn1.alexa.group.kitchen", "--json")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "Would delete group \"Kitchen\" (amzn1.alexa.group.kitchen).\n") {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

// echoFake serves Alexa devices whose names differ from the endpoint names;
// the Echo's serial G090XX is carried by endpoint amzn1.alexa.endpoint.echo,
// and the Fire TV's serial by no endpoint.
func echoFake(t *testing.T) (*fakeAlexa, string) {
	f, base := newFake(t)
	f.rest["GET /api/devices-v2/device?cached=false"] = `{"devices":[
	 {"accountName":"Jeremy's Echo Dot","serialNumber":"G090XX","deviceType":"A3S5BH2HU6VAYF","deviceAccountId":"ACC1"},
	 {"accountName":"Bedroom Fire TV","serialNumber":"G0FIRE","deviceType":"A2LWARUGJLBYEW","deviceAccountId":"ACC2"}]}`
	f.graphql["deregisterEndpoint"] = `{"data":{"deregisterEndpoint":{"endpointId":"amzn1.alexa.endpoint.echo","error":null}}}`
	return f, base
}

func TestDeregisterBySerialUsesEndpointWithThatSerial(t *testing.T) {
	f, base := echoFake(t)
	code, stdout, stderr := run(base, "devices", "deregister", "G090XX", "--reason", "sold", "--yes")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "deregisterEndpoint"); got != `{"deregistrationReason":"sold","endpointId":"amzn1.alexa.endpoint.echo"}` {
		t.Errorf("variables = %s", got)
	}
	want := "Target endpoint: \"Kitchen Echo\" (amzn1.alexa.endpoint.echo), Alexa device \"Jeremy's Echo Dot\" (G090XX)\nDeregistered.\n"
	if stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestDeregisterByAlexaDeviceNameUsesEndpointWithItsSerial(t *testing.T) {
	f, base := echoFake(t)
	code, _, stderr := run(base, "devices", "deregister", "JEREMY'S ECHO DOT", "--yes")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "deregisterEndpoint"); got != `{"endpointId":"amzn1.alexa.endpoint.echo"}` {
		t.Errorf("variables = %s", got)
	}
}

func TestAlexaDeviceWithoutEndpointIsUsageErrorAndSendsNothing(t *testing.T) {
	f, base := echoFake(t)
	code, _, stderr := run(base, "devices", "deregister", "G0FIRE", "--yes")
	want := "alexa: \"G0FIRE\" is the Alexa device \"Bedroom Fire TV\" (G0FIRE) but no smart-home endpoint carries that serial number; run `alexa devices list` and pass an endpoint id\n"
	if code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if f.find("deregisterEndpoint") != nil {
		t.Error("deregisterEndpoint was sent")
	}
}

func TestPartialAlexaDeviceNameRefusedUnderExactMatching(t *testing.T) {
	f, base := echoFake(t)
	code, _, stderr := run(base, "devices", "deregister", "echo dot", "--yes")
	want := "alexa: \"echo dot\" is not an exact Alexa device id or name; this command needs one. Names containing it:\n  G090XX  Jeremy's Echo Dot\n"
	if code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if f.find("deregisterEndpoint") != nil {
		t.Error("deregisterEndpoint was sent")
	}
}
