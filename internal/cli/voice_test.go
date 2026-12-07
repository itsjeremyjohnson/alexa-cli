package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// voiceFake serves three Echos and a multi-room speaker group of two of
// them, plus a room whose only Echo is the Kitchen Echo.
func voiceFake(t *testing.T) (*fakeAlexa, string) {
	f, base := newFake(t)
	f.rest["GET /api/devices-v2/device?cached=false"] = `{"devices":[
	 {"accountName":"Kitchen Echo","serialNumber":"G090XX","deviceType":"A3S5BH2HU6VAYF","deviceFamily":"ECHO","deviceOwnerCustomerId":"CUST","language":null,"clusterMembers":[]},
	 {"accountName":"Office Echo","serialNumber":"G0OFFICE","deviceType":"A4ZP7ZC4PI6TO","deviceFamily":"ECHO","deviceOwnerCustomerId":"CUST","language":"en-GB","clusterMembers":[]},
	 {"accountName":"Garage Echo","serialNumber":"G0GARAGE","deviceType":"A4ZP7ZC4PI6TO","deviceFamily":"ECHO","deviceOwnerCustomerId":"CUST","language":null,"clusterMembers":[]},
	 {"accountName":"Everywhere","serialNumber":"G0WHA","deviceType":"A3C9PE6TNYLTCH","deviceFamily":"WHA","deviceOwnerCustomerId":"CUST","clusterMembers":["G0OFFICE","G0GARAGE"]}]}`
	f.graphql["listDeviceGroups"] = `{"data":{"listDeviceGroups":{"deviceGroups":[
	 {"id":"amzn1.alexa.group.upstairs","friendlyName":{"value":{"text":"Upstairs"}},"memberDevices":{"items":[
	   {"id":"amzn1.alexa.endpoint.lamp","friendlyNameObject":{"value":{"text":"Kitchen Lamp"}}},
	   {"id":"amzn1.alexa.endpoint.echo","friendlyNameObject":null}]}}]}}}`
	f.rest["POST /api/behaviors/preview"] = ``
	return f, base
}

// sequenceSent is the sequenceJson of the one preview request, after
// checking the rest of the body.
func sequenceSent(t *testing.T, f *fakeAlexa) string {
	t.Helper()
	req := f.find("POST /api/behaviors/preview")
	if req == nil {
		t.Fatal("no sequence was posted")
	}
	var body struct {
		BehaviorID   string `json:"behaviorId"`
		SequenceJSON string `json:"sequenceJson"`
		Status       string `json:"status"`
	}
	if err := json.Unmarshal([]byte(req.Body), &body); err != nil || body.BehaviorID != "PREVIEW" || body.Status != "ENABLED" {
		t.Fatalf("body = %s", req.Body)
	}
	return body.SequenceJSON
}

const (
	seqHead = `{"@type":"com.amazon.alexa.behaviors.model.Sequence","startNode":`
	opHead  = `{"@type":"com.amazon.alexa.behaviors.model.OpaquePayloadOperationNode","operationPayload":`
)

func TestSpeakWithVolumeSendsVolumeThenSpeakInASerialNode(t *testing.T) {
	f, base := voiceFake(t)
	code, stdout, stderr := run(base, "speak", "office", "--volume", "30", "the  build", "finished")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := seqHead + `{"@type":"com.amazon.alexa.behaviors.model.SerialNode","nodesToExecute":[` +
		opHead + `{"customerId":"CUST","deviceSerialNumber":"G0OFFICE","deviceType":"A4ZP7ZC4PI6TO","locale":"en-GB","value":30},` +
		`"skillId":"amzn1.ask.1p.alexadevicecontrols","type":"Alexa.DeviceControls.Volume"},` +
		opHead + `{"customerId":"CUST","deviceSerialNumber":"G0OFFICE","deviceType":"A4ZP7ZC4PI6TO","locale":"en-GB","textToSpeak":"the build finished"},` +
		`"skillId":"amzn1.ask.1p.saysomething","type":"Alexa.Speak"}]}}`
	if got := sequenceSent(t, f); got != want {
		t.Errorf("sequenceJson =\n%s\nwant\n%s", got, want)
	}
	if want := "Echo: \"Office Echo\" (G0OFFICE)\nAccepted by Amazon. The response does not confirm that the Echo carried it out.\n"; stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestSpeakTakes250CharactersAndRefuses251(t *testing.T) {
	f, base := voiceFake(t)
	code, _, stderr := run(base, "speak", "office", strings.Repeat("a", 251))
	if code != 2 || stderr != "alexa: the text is 251 characters; Alexa.Speak takes at most 250\n" {
		t.Errorf("251: code=%d stderr=%q", code, stderr)
	}
	if f.find("POST /api/behaviors/preview") != nil {
		t.Fatal("251 characters were sent")
	}
	if code, _, stderr := run(base, "speak", "office", strings.Repeat("a", 250)); code != 0 {
		t.Errorf("250: code=%d stderr=%s", code, stderr)
	}
}

func TestSpeakDryRunPrintsTheSequenceAndOnlyReadsTheDeviceList(t *testing.T) {
	f, base := voiceFake(t)
	code, stdout, stderr := run(base, "speak", "garage", "hi", "--dry-run")
	seq := seqHead + opHead + `{"customerId":"CUST","deviceSerialNumber":"G0GARAGE","deviceType":"A4ZP7ZC4PI6TO","locale":"en-US","textToSpeak":"hi"},` +
		`"skillId":"amzn1.ask.1p.saysomething","type":"Alexa.Speak"}}`
	want := "Echo: \"Garage Echo\" (G0GARAGE)\nsequenceJson: " + seq + "\n" +
		"Would speak 2 character(s) on \"Garage Echo\" (G0GARAGE) (experimental).\nDry run: nothing was sent.\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=%q stderr=%s", code, stdout, stderr)
	}
	if got := strings.Join(requestLog(f), ","); got != "GET /api/devices-v2/device?cached=false" {
		t.Errorf("requests = %s", got)
	}
}

func TestSpeakRefusesAMultiRoomGroup(t *testing.T) {
	_, base := voiceFake(t)
	code, _, stderr := run(base, "speak", "everywhere", "hi")
	if want := "alexa: \"Everywhere\" is a multi-room speaker group, where Alexa.Speak does not work; use alexa announce --to \"everywhere\"\n"; code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

// writeConfig writes the account's config.json.
func (ac *account) writeConfig(t *testing.T, cfg string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(ac.home, ".config", "alexa-cli", "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDoSendsLowercasedTextToTheConfiguredEcho(t *testing.T) {
	ac := newAccount(t)
	ac.writeConfig(t, `{"echo":"Kitchen Echo"}`)
	f, base := voiceFake(t)
	code, _, stderr := ac.run(base, "do", "What", "time is it")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := seqHead + opHead + `{"customerId":"CUST","deviceSerialNumber":"G090XX","deviceType":"A3S5BH2HU6VAYF","locale":"en-US","text":"what time is it"},` +
		`"skillId":"amzn1.ask.1p.tellalexa","type":"Alexa.TextCommand"}}`
	if got := sequenceSent(t, f); got != want {
		t.Errorf("sequenceJson =\n%s\nwant\n%s", got, want)
	}
}

func TestDoWithoutAnEchoIsAUsageError(t *testing.T) {
	f, base := voiceFake(t)
	code, _, stderr := run(base, "do", "hello")
	if want := "alexa: name an Echo with --on, or set \"echo\" in ~/.config/alexa-cli/config.json (see alexa help auth)\n"; code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if len(requestLog(f)) != 0 {
		t.Errorf("requests = %v", requestLog(f))
	}
}

func TestAnnounceToASpeakerGroupAndARoomTargetsTheirEchos(t *testing.T) {
	f, base := voiceFake(t)
	code, _, stderr := run(base, "announce", "--to", "Everywhere", "--to", "Upstairs", "dinner <b>now</b>", "--ssml")
	if code != 2 || stderr != "alexa: SSML text must start with <speak>\n" {
		t.Errorf("ssml: code=%d stderr=%q", code, stderr)
	}
	code, _, stderr = run(base, "announce", "--to", "Everywhere", "--to", "Upstairs", "dinner", "is ready")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := seqHead + opHead + `{"content":[{"display":{"body":"dinner is ready","title":"Announcement"},"locale":"en-GB",` +
		`"speak":{"type":"text","value":"dinner is ready"}}],"customerId":"CUST","expireAfter":"PT5S","target":{"customerId":"CUST","devices":[` +
		`{"deviceSerialNumber":"G0OFFICE","deviceTypeId":"A4ZP7ZC4PI6TO"},` +
		`{"deviceSerialNumber":"G0GARAGE","deviceTypeId":"A4ZP7ZC4PI6TO"},` +
		`{"deviceSerialNumber":"G090XX","deviceTypeId":"A3S5BH2HU6VAYF"}]}},` +
		`"skillId":"amzn1.ask.1p.routines.messaging","type":"AlexaAnnouncement"}}`
	if got := sequenceSent(t, f); got != want {
		t.Errorf("sequenceJson =\n%s\nwant\n%s", got, want)
	}
}

func TestAnnounceAllLeavesOutTargetDevices(t *testing.T) {
	f, base := voiceFake(t)
	code, _, stderr := run(base, "announce", "--all", "--ssml", "<speak>hello</speak>")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := seqHead + opHead + `{"content":[{"display":{"body":"hello","title":"Announcement"},"locale":"en-US",` +
		`"speak":{"type":"ssml","value":"<speak>hello</speak>"}}],"customerId":"CUST","expireAfter":"PT5S","target":{"customerId":"CUST"}},` +
		`"skillId":"amzn1.ask.1p.routines.messaging","type":"AlexaAnnouncement"}}`
	if got := sequenceSent(t, f); got != want {
		t.Errorf("sequenceJson =\n%s\nwant\n%s", got, want)
	}
}

func TestVolumeSendsTheVolumeNode(t *testing.T) {
	f, base := voiceFake(t)
	if code, _, stderr := run(base, "volume", "garage", "101"); code != 2 || stderr != "alexa: volume 101 is not between 0 and 100\n" {
		t.Errorf("101: code=%d stderr=%q", code, stderr)
	}
	code, _, stderr := run(base, "volume", "garage", "0")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := seqHead + opHead + `{"customerId":"CUST","deviceSerialNumber":"G0GARAGE","deviceType":"A4ZP7ZC4PI6TO","locale":"en-US","value":0},` +
		`"skillId":"amzn1.ask.1p.alexadevicecontrols","type":"Alexa.DeviceControls.Volume"}}`
	if got := sequenceSent(t, f); got != want {
		t.Errorf("sequenceJson =\n%s\nwant\n%s", got, want)
	}
}

// routineFixture is a routine whose actions run on "the current Echo".
const routineFixture = `[{"automationId":"amzn1.alexa.automation.night","name":"Good night","status":"ENABLED",
 "triggers":[{"type":"CustomUtterance","payload":{"utterance":"lights out"}}],
 "sequence":{"@type":"com.amazon.alexa.behaviors.model.Sequence","sequenceId":"amzn1.alexa.sequence.night",
  "startNode":{"@type":"com.amazon.alexa.behaviors.model.SerialNode","nodesToExecute":[
   {"@type":"com.amazon.alexa.behaviors.model.OpaquePayloadOperationNode","type":"Alexa.Speak","skillId":"amzn1.ask.1p.saysomething",
    "operationPayload":{"deviceType":"ALEXA_CURRENT_DEVICE_TYPE","deviceSerialNumber":"ALEXA_CURRENT_DSN","locale":"ALEXA_CURRENT_LOCALE","customerId":"ALEXA_CUSTOMER_ID","textToSpeak":"good night"}}]}}}]`

func TestRoutinesRunReplacesThePlaceholdersWithTheEcho(t *testing.T) {
	f, base := voiceFake(t)
	f.rest["GET /api/behaviors/v2/automations?limit=1000"] = routineFixture
	code, stdout, stderr := run(base, "routines", "run", "LIGHTS OUT", "--on", "office")
	if code != 3 || f.find("POST /api/behaviors/preview") != nil {
		t.Fatalf("without --yes: code=%d stderr=%s", code, stderr)
	}
	if want := "Routine: \"Good night\" (amzn1.alexa.automation.night)\nActions: Alexa.Speak\nEcho: \"Office Echo\" (G0OFFICE)\n" +
		"Would run routine \"Good night\" (amzn1.alexa.automation.night) with 1 action(s) (experimental).\n"; stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
	code, _, stderr = run(base, "routines", "run", "good night", "--on", "office", "--yes")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := seqHead + `{"@type":"com.amazon.alexa.behaviors.model.SerialNode","nodesToExecute":[` +
		`{"@type":"com.amazon.alexa.behaviors.model.OpaquePayloadOperationNode","operationPayload":{"customerId":"CUST",` +
		`"deviceSerialNumber":"G0OFFICE","deviceType":"A4ZP7ZC4PI6TO","locale":"en-GB","textToSpeak":"good night"},` +
		`"skillId":"amzn1.ask.1p.saysomething","type":"Alexa.Speak"}]}}`
	if got := sequenceSent(t, f); got != want {
		t.Errorf("sequenceJson =\n%s\nwant\n%s", got, want)
	}
}

func TestRoutinesRunNeedsAnEchoForPlaceholders(t *testing.T) {
	f, base := voiceFake(t)
	f.rest["GET /api/behaviors/v2/automations?limit=1000"] = routineFixture
	code, _, stderr := run(base, "routines", "run", "Good night", "--yes")
	want := "alexa: routine \"Good night\" acts on the Echo it was started from; name one with --on or set \"echo\" in the config file\n"
	if code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

// skillsPage is a Your Skills page: one enabled skill, one listed but not
// enabled, and a tokenData block with a csrf token.
const skillsPage = `[{"block":"tokenData","contents":[{"id":"token","contents":{"csrfToken":"page-csrf-token-12345"}}]},
 {"block":"data","contents":[{"id":"skillsPageData","contents":{"products":[
  {"title":"Jeopardy!","productMetadata":{"skillId":"amzn1.ask.skill.jeopardy","stage":"live"},
   "productDetails":{"skillTypes":["CUSTOM"],"invocationPhrase":"jeopardy"},
   "entitlementInfo":{"entitlementStatus":"entitled","accountLinked":false,"enablementLastUpdatedTime":1733500000000}},
  {"title":"Old Dev Skill","productMetadata":{"skillId":"amzn1.echo-sdk-ams.app.old","stage":"development"},
   "productDetails":{"skillTypes":["CUSTOM","MUSIC"],"invocationPhrase":"old dev"},
   "entitlementInfo":{"entitlementStatus":"notEntitled","accountLinked":null}}]}}]}]`

func skillsFake(t *testing.T) (*fakeAlexa, string) {
	f, base := voiceFake(t)
	f.rest["GET /app/secure/your-skills-page?deviceType=app"] = skillsPage
	f.accept = map[string]string{"GET /app/secure/your-skills-page?deviceType=app": "application/vnd+amazon.uitoolkit+json;ns=1;fl=0"}
	return f, base
}

func TestSkillsListSendsTheUitoolkitAcceptAndRedactsThePageToken(t *testing.T) {
	_, base := skillsFake(t)
	code, stdout, stderr := run(base, "skills", "list", "-o", "json")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := `{"schema":1,"skills":[` +
		`{"id":"amzn1.ask.skill.jeopardy","name":"Jeopardy!","stage":"live","types":["CUSTOM"],"invocation":"jeopardy","enabled":true,"account_linked":false,"enabled_at":"2024-12-06T15:46:40Z"},` +
		`{"id":"amzn1.echo-sdk-ams.app.old","name":"Old Dev Skill","stage":"development","types":["CUSTOM","MUSIC"],"invocation":"old dev","enabled":false,"account_linked":null,"enabled_at":null}]}`
	if got := compactJSON(t, stdout); got != want {
		t.Errorf("stdout = %s\nwant     %s", got, want)
	}
	code, stdout, _ = run(base, "skills", "list", "--raw")
	if code != 0 || strings.Contains(stdout, "page-csrf-token-12345") || !strings.Contains(stdout, `"csrfToken": "[redacted]"`) {
		t.Errorf("--raw: code=%d stdout=%s", code, stdout)
	}
}

func TestSkillsOpenLaunchesAnEnabledSkillByName(t *testing.T) {
	f, base := skillsFake(t)
	code, _, stderr := run(base, "skills", "open", "old dev", "--on", "office")
	if want := "alexa: skill \"Old Dev Skill\" (amzn1.echo-sdk-ams.app.old) is not enabled on this account; enable it in the Alexa app first\n"; code != 2 || stderr != want {
		t.Errorf("not enabled: code=%d stderr=%q", code, stderr)
	}
	code, _, stderr = run(base, "skills", "open", "jeopardy", "--on", "office")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := seqHead + opHead + `{"connectionRequest":{"input":{},"uri":"connection://AMAZON.Launch/amzn1.ask.skill.jeopardy"},` +
		`"customerId":"CUST","locale":"en-GB","targetDevice":{"deviceSerialNumber":"G0OFFICE","deviceType":"A4ZP7ZC4PI6TO"}},` +
		`"skillId":"amzn1.ask.skill.jeopardy","type":"Alexa.Operation.SkillConnections.Launch"}}`
	if got := sequenceSent(t, f); got != want {
		t.Errorf("sequenceJson =\n%s\nwant\n%s", got, want)
	}
}

func TestSkillsOpenVoiceSendsOpenWithTheInvocationPhrase(t *testing.T) {
	f, base := skillsFake(t)
	code, _, stderr := run(base, "skills", "open", "Jeopardy!", "--on", "office", "--voice")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := sequenceSent(t, f); !strings.Contains(got, `"text":"open jeopardy"},"skillId":"amzn1.ask.1p.tellalexa"`) {
		t.Errorf("sequenceJson = %s", got)
	}
}
