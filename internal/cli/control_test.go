package cli

import (
	"strings"
	"testing"
)

func TestLightSendsPowerOnThenBrightnessAsAlexapyDoes(t *testing.T) {
	f, base := newFake(t)
	f.graphql["setEndpointFeatures"] = `{"data":{"setEndpointFeatures":{"featureControlResponses":[
	 {"endpointId":"amzn1.alexa.endpoint.lamp","featureName":"power","instance":null,"featureOperationName":"turnOn","code":"SUCCESS"},
	 {"endpointId":"amzn1.alexa.endpoint.lamp","featureName":"brightness","instance":null,"featureOperationName":"setBrightness","code":"SUCCESS"}],"errors":null}}}`
	code, stdout, stderr := run(base, "light", "Kitchen Lamp", "--brightness", "40")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := `{"setEndpointFeaturesInput":{"featureControlRequests":[` +
		`{"endpointId":"amzn1.alexa.endpoint.lamp","featureName":"power","featureOperationName":"turnOn"},` +
		`{"endpointId":"amzn1.alexa.endpoint.lamp","featureName":"brightness","featureOperationName":"setBrightness","payload":{"brightness":40}}]}}`
	if got := variables(t, f, "setEndpointFeatures"); got != want {
		t.Errorf("variables = %s", got)
	}
	if want := "Turn on with brightness 40%: \"Kitchen Lamp\" (amzn1.alexa.endpoint.lamp)\nAmazon acknowledged every request.\n"; stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestOnExitsOneAndNamesTheEndpointAmazonDidNotAcknowledge(t *testing.T) {
	f, base := newFake(t)
	f.graphql["setEndpointFeatures"] = `{"data":{"setEndpointFeatures":{"featureControlResponses":[
	 {"endpointId":"amzn1.alexa.endpoint.lamp","featureName":"power","featureOperationName":"turnOn","code":"SUCCESS"},
	 {"endpointId":"amzn1.alexa.endpoint.echo","featureName":"power","featureOperationName":"turnOn","code":"ENDPOINT_UNREACHABLE"}],"errors":[]}}}`
	// Kitchen is a group: its members are the lamp and the Echo.
	code, _, stderr := run(base, "on", "Kitchen")
	want := "alexa: Amazon did not acknowledge every request (some may have been applied; check with alexa state): " +
		"\"Kitchen Echo\" (amzn1.alexa.endpoint.echo) power turnOn: ENDPOINT_UNREACHABLE\n"
	if code != 1 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

func TestOffVerifyExitsOneWhenTheStateReadBackIsStillOn(t *testing.T) {
	old := verifyDelay
	verifyDelay = 0
	t.Cleanup(func() { verifyDelay = old })
	f, base := newFake(t)
	f.graphql["setEndpointFeatures"] = `{"data":{"setEndpointFeatures":{"featureControlResponses":[
	 {"endpointId":"amzn1.alexa.endpoint.plug","featureName":"power","featureOperationName":"turnOff","code":"SUCCESS"}]}}}`
	f.graphql["getEndpointFeatures"] = `{"data":{"listEndpoints":{"endpoints":[{"endpointId":"amzn1.alexa.endpoint.plug","features":[
	 {"name":"power","properties":[{"__typename":"Power","powerStateValue":"ON"}]}]}]}}}`
	code, _, stderr := run(base, "off", "coffee", "--verify")
	want := "alexa: the change was acknowledged, but --verify read back a different state (Amazon may lag; run alexa state): " +
		"\"Coffee Plug\" (amzn1.alexa.endpoint.plug) reports power ON, not OFF\n"
	if code != 1 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	f.graphql["getEndpointFeatures"] = strings.Replace(f.graphql["getEndpointFeatures"], `"ON"`, `"OFF"`, 1)
	if code, stdout, stderr := run(base, "off", "coffee", "--verify"); code != 0 ||
		!strings.HasSuffix(stdout, "verified: 1 endpoint(s) report the new state.\n") {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestOnDryRunPrintsTheVariablesAndSendsNoMutation(t *testing.T) {
	f, base := newFake(t)
	code, stdout, stderr := run(base, "on", "coffee", "--dry-run")
	want := "Turn on: \"Coffee Plug\" (amzn1.alexa.endpoint.plug)\n" +
		`setEndpointFeatures variables: {"setEndpointFeaturesInput":{"featureControlRequests":[{"endpointId":"amzn1.alexa.endpoint.plug","featureName":"power","featureOperationName":"turnOn"}]}}` + "\n" +
		"Would turn on 1 endpoint(s) (setEndpointFeatures, experimental).\nDry run: nothing was sent.\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=%q stderr=%s", code, stdout, stderr)
	}
	if f.find("setEndpointFeatures") != nil {
		t.Error("the mutation was sent")
	}
}

func TestLightRefusesColorWithKelvin(t *testing.T) {
	f, base := newFake(t)
	code, _, stderr := run(base, "light", "lamp", "--color", "blue", "--kelvin", "2700")
	if code != 2 || stderr != "alexa: --color and --kelvin cannot be combined\n" || len(requestLog(f)) != 0 {
		t.Errorf("code=%d stderr=%q requests=%v", code, stderr, requestLog(f))
	}
}

func TestDNDOnSendsThePutBodyAndChecksTheEcho(t *testing.T) {
	f, base := newFake(t)
	body := `{"deviceSerialNumber":"G090XX","deviceType":"A3S5BH2HU6VAYF","enabled":true}`
	f.rest["PUT /api/dnd/status"] = body
	code, stdout, stderr := run(base, "dnd", "on", "kitchen echo")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if req := f.find("PUT /api/dnd/status"); req == nil || req.Body != body {
		t.Errorf("request = %+v", req)
	}
	if want := "Do Not Disturb on: \"Kitchen Echo\" (G090XX)\nDo Not Disturb is on for 1 device(s); Amazon echoed each change.\n"; stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
	// Amazon answers without the state: the change is not confirmed.
	f.rest["PUT /api/dnd/status"] = `{}`
	code, _, stderr = run(base, "dnd", "off", "kitchen echo")
	want := "alexa: \"Kitchen Echo\" (G090XX): PUT /api/dnd/status for G090XX: Amazon did not echo the request (got {}), " +
		"so the change is not confirmed; changed: none; not sent: none\n"
	if code != 1 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

func TestDNDStatusListsTheDevicesAmazonReports(t *testing.T) {
	_, base := statusFake(t)
	code, stdout, stderr := run(base, "dnd")
	want := "NAME          DND    ID\nKitchen Echo  true   G090XX\nGarage Echo   false  G0OFF\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=%q stderr=%s", code, stdout, stderr)
	}
}
