package cli

import (
	"strings"
	"testing"
)

const savedConfig = `{"echo":"Office Echo","routines":{
 "bedtime":["dnd on kitchen", ["off", "Coffee Plug"], "speak garage \"good night\""],
 "broken":["devices list --refresh"],
 "flags":["light lamp --brightness 40 --verbose"]}}`

func savedFake(t *testing.T) (*account, *fakeAlexa, string) {
	ac := newAccount(t)
	ac.writeConfig(t, savedConfig)
	f, base := voiceFake(t)
	f.rest["PUT /api/dnd/status"] = `{"deviceSerialNumber":"G090XX","deviceType":"A3S5BH2HU6VAYF","enabled":true}`
	f.graphql["setEndpointFeatures"] = `{"data":{"setEndpointFeatures":{"featureControlResponses":[
	 {"endpointId":"amzn1.alexa.endpoint.plug","featureName":"power","featureOperationName":"turnOff","code":"SUCCESS"}]}}}`
	return ac, f, base
}

func TestRunStoredRoutineDryRunPrintsEveryResolvedStepAndSendsNoChange(t *testing.T) {
	ac, f, base := savedFake(t)
	code, stdout, stderr := ac.run(base, "run", "bedtime", "--dry-run")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := "[1] dnd on kitchen\n" +
		"    Do Not Disturb on: \"Kitchen Echo\" (G090XX)\n" +
		"[2] off \"Coffee Plug\"\n" +
		"    Turn off: \"Coffee Plug\" (amzn1.alexa.endpoint.plug)\n" +
		`    setEndpointFeatures variables: {"setEndpointFeaturesInput":{"featureControlRequests":[{"endpointId":"amzn1.alexa.endpoint.plug","featureName":"power","featureOperationName":"turnOff"}]}}` + "\n" +
		"[3] speak garage \"good night\"\n" +
		"    Echo: \"Garage Echo\" (G0GARAGE)\n" +
		`    sequenceJson: {"@type":"com.amazon.alexa.behaviors.model.Sequence","startNode":{"@type":"com.amazon.alexa.behaviors.model.OpaquePayloadOperationNode",` +
		`"operationPayload":{"customerId":"CUST","deviceSerialNumber":"G0GARAGE","deviceType":"A4ZP7ZC4PI6TO","locale":"en-US","textToSpeak":"good night"},` +
		`"skillId":"amzn1.ask.1p.saysomething","type":"Alexa.Speak"}}` + "\n" +
		"Would apply 3 change(s).\nDry run: nothing was sent.\n"
	if stdout != want {
		t.Errorf("stdout =\n%s\nwant\n%s", stdout, want)
	}
	for _, r := range requestLog(f) {
		if strings.HasPrefix(r, "PUT ") || strings.HasPrefix(r, "POST /api") || r == "setEndpointFeatures" {
			t.Errorf("dry run sent %s", r)
		}
	}
}

func TestRunStoredRoutineAppliesTheStepsInOrder(t *testing.T) {
	ac, f, base := savedFake(t)
	code, _, stderr := ac.run(base, "run", "bedtime")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	var writes []string
	for _, r := range requestLog(f) {
		if r == "PUT /api/dnd/status" || r == "setEndpointFeatures" || r == "POST /api/behaviors/preview" {
			writes = append(writes, r)
		}
	}
	if got := strings.Join(writes, ","); got != "PUT /api/dnd/status,setEndpointFeatures,POST /api/behaviors/preview" {
		t.Errorf("writes = %s", got)
	}
}

func TestRunRefusesUnknownRoutinesAndBadSteps(t *testing.T) {
	ac, f, base := savedFake(t)
	for _, tc := range []struct{ name, want string }{
		{"nap", "no stored routine \"nap\" in " + ac.home + "/.config/alexa-cli/config.json; its routines are bedtime, broken, flags (see alexa routines saved)"},
		{"broken", "routine \"broken\" step 1: \"devices list --refresh\" is not a command a step can run; it takes "},
		{"flags", "routine \"flags\" step 1: --verbose is not allowed in a step"},
	} {
		code, _, stderr := ac.run(base, "run", tc.name)
		if code != 2 || !strings.HasPrefix(stderr, "alexa: "+tc.want) {
			t.Errorf("%s: code=%d stderr=%q", tc.name, code, stderr)
		}
	}
	if len(requestLog(f)) != 0 {
		t.Errorf("requests = %v", requestLog(f))
	}
}

func TestRoutinesSavedListsTheStepsWithoutARequest(t *testing.T) {
	ac := newAccount(t)
	ac.writeConfig(t, savedConfig)
	code, stdout, stderr := ac.run("http://127.0.0.1:1", "routines", "saved")
	want := "NAME     STEPS  COMMANDS\n" +
		"bedtime  3      dnd on kitchen; off \"Coffee Plug\"; speak garage \"good night\"\n" +
		"broken   1      devices list --refresh\n" +
		"flags    1      light lamp --brightness 40 --verbose\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=%q stderr=%s", code, stdout, stderr)
	}
}
