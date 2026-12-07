package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// statusFake serves two Echos: G090XX online and in both speaker lists,
// G0OFF offline and in neither.
func statusFake(t *testing.T) (*fakeAlexa, string) {
	f, base := newFake(t)
	f.rest["GET /api/devices-v2/device?cached=false"] = `{"devices":[
	 {"accountName":"Kitchen Echo","serialNumber":"G090XX","deviceType":"A3S5BH2HU6VAYF","deviceFamily":"ECHO","online":true},
	 {"accountName":"Garage Echo","serialNumber":"G0OFF","deviceType":"A3S5BH2HU6VAYF","deviceFamily":"ECHO","online":false}]}`
	f.rest["GET /api/devices/deviceType/dsn/audio/v1/allDeviceVolumes"] = `{"volumes":[
	 {"dsn":"G090XX","deviceType":"A3S5BH2HU6VAYF","speakerVolume":35,"speakerMuted":true,"alertVolume":null}]}`
	f.rest["GET /api/dnd/device-status-list"] = `{"doNotDisturbDeviceStatusList":[
	 {"deviceSerialNumber":"G090XX","deviceType":"A3S5BH2HU6VAYF","enabled":true},
	 {"deviceSerialNumber":"G0OFF","deviceType":"A3S5BH2HU6VAYF","enabled":false}]}`
	return f, base
}

func TestDevicesStatusJoinsVolumeMuteAndDNDOnSerial(t *testing.T) {
	_, base := statusFake(t)
	code, stdout, stderr := run(base, "devices", "status", "-o", "json")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := `{"schema":1,"statuses":[` +
		`{"id":"G090XX","name":"Kitchen Echo","family":"ECHO","online":true,"volume":35,"muted":true,"dnd":true},` +
		`{"id":"G0OFF","name":"Garage Echo","family":"ECHO","online":false,"volume":null,"muted":null,"dnd":false}]}`
	if got := compactJSON(t, stdout); got != want {
		t.Errorf("stdout = %s\nwant     %s", got, want)
	}
}

func TestDevicesStatusShowsDashesAndExits0WhenTheVolumeListFails(t *testing.T) {
	f, base := statusFake(t)
	delete(f.rest, "GET /api/devices/deviceType/dsn/audio/v1/allDeviceVolumes")
	code, stdout, stderr := run(base, "devices", "status", "--offline")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := "NAME         FAMILY  ONLINE  VOLUME  MUTED  DND    ID\n" +
		"Garage Echo  ECHO    false   -       -      false  G0OFF\n"
	if stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
	if !strings.HasPrefix(stderr, "warning: the volume list failed, so VOLUME and MUTED show -: ") ||
		!strings.Contains(stderr, "404") {
		t.Errorf("stderr = %q", stderr)
	}
}

// stateFixture is a getEndpointFeatures answer with every property type
// the query selects, plus a feature Amazon sends without a value.
const stateFixture = `{"data":{"listEndpoints":{"endpoints":[
 {"endpointId":"amzn1.alexa.endpoint.lamp","features":[
  {"name":"power","instance":null,"properties":[{"__typename":"Power","powerStateValue":"ON","timeOfSample":"2026-12-07T11:59:00Z","timeOfLastChange":"2026-12-07T10:00:00Z"}]},
  {"name":"brightness","instance":null,"properties":[{"__typename":"Brightness","brightnessStateValue":40,"timeOfSample":"2026-12-07T11:58:00Z","timeOfLastChange":"2026-12-07T10:00:00Z"}]},
  {"name":"color","instance":null,"properties":[{"__typename":"Color","colorStateValue":{"hue":120,"saturation":0.5,"brightness":0.4},"timeOfSample":null,"timeOfLastChange":null}]},
  {"name":"colorTemperature","instance":null,"properties":[{"__typename":"ColorTemperature","colorTemperatureInKelvinStateValue":2700,"timeOfSample":null,"timeOfLastChange":null}]},
  {"name":"connectivity","instance":null,"properties":[{"__typename":"Reachability"}]}]},
 {"endpointId":"amzn1.alexa.endpoint.plug","features":[
  {"name":"temperatureSensor","instance":null,"properties":[{"__typename":"TemperatureSensor","value":{"value":70.7,"scale":"FAHRENHEIT"},"timeOfSample":"2026-12-05T12:00:00Z","timeOfLastChange":"2026-12-05T12:00:00Z"}]},
  {"name":"motionSensor","instance":null,"properties":[{"__typename":"DetectionState","detectionStateValue":"DETECTED","timeOfSample":"2026-12-07T11:00:00Z","timeOfLastChange":"2026-12-07T11:00:00Z"}]},
  {"name":"range","instance":"fan.speed","properties":[{"__typename":"RangeValue","rangeValue":{"value":3},"timeOfSample":null,"timeOfLastChange":null}]},
  {"name":"toggle","instance":"night.mode","properties":[{"__typename":"ToggleState","toggleStateValue":"OFF","timeOfSample":null,"timeOfLastChange":null}]}]}
]}}}`

func TestStateSendsAlexapyQueryAndPrintsEachPropertyType(t *testing.T) {
	clock(t)
	f, base := newFake(t)
	f.graphql["getEndpointFeatures"] = stateFixture
	code, stdout, stderr := run(base, "state", "kitchen lamp", "coffee", "-o", "json")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	req := f.find("getEndpointFeatures")
	var body struct {
		Query     string
		Variables json.RawMessage
	}
	json.Unmarshal([]byte(req.Body), &body)
	copied, err := os.ReadFile("testdata/alexapy_endpoint_features.graphql")
	if err != nil {
		t.Fatal(err)
	}
	// The first line of the copy names where it came from.
	_, alexapy, _ := strings.Cut(string(copied), "\n")
	if body.Query != strings.TrimSpace(alexapy) {
		t.Errorf("query differs from alexapy's:\n%s", body.Query)
	}
	if want := `{"endpointIds":["amzn1.alexa.endpoint.lamp","amzn1.alexa.endpoint.plug"]}`; string(body.Variables) != want {
		t.Errorf("variables = %s", body.Variables)
	}
	want := `{"schema":1,"states":[` +
		`{"id":"amzn1.alexa.endpoint.lamp","name":"Kitchen Lamp","power":"ON","brightness":40,` +
		`"color":{"hue":120,"saturation":0.5,"brightness":0.4},"kelvin":2700,"temperature":null,` +
		`"detection":null,"range":null,"toggle":null,"sampled_at":"2026-12-07T11:59:00Z"},` +
		`{"id":"amzn1.alexa.endpoint.plug","name":"Coffee Plug","power":null,"brightness":null,"color":null,"kelvin":null,` +
		`"temperature":{"value":70.7,"scale":"FAHRENHEIT"},"detection":{"motion":"DETECTED"},"range":{"fan.speed":3},` +
		`"toggle":{"night.mode":"OFF"},"sampled_at":"2026-12-07T11:00:00Z"}]}`
	if got := compactJSON(t, stdout); got != want {
		t.Errorf("stdout = %s\nwant     %s", got, want)
	}
	code, stdout, _ = run(base, "state", "kitchen lamp", "coffee")
	wantTable := "NAME          POWER  BRIGHTNESS  COLOR             KELVIN  TEMP    DETECTION        AGE  ID\n" +
		"Kitchen Lamp  ON     40%         h120 s0.50 b0.40  2700K   -       -                1m   int.lamp\n" +
		"Coffee Plug   -      -           -                 -       70.7°F  motion=DETECTED  1h   int.plug\n"
	if code != 0 || stdout != wantTable {
		t.Errorf("code=%d table =\n%s", code, stdout)
	}
}

func TestStateOfAGroupReadsItsMembers(t *testing.T) {
	f, base := newFake(t)
	f.graphql["getEndpointFeatures"] = `{"data":{"listEndpoints":{"endpoints":[]}}}`
	run(base, "state", "Kitchen")
	if got := variables(t, f, "getEndpointFeatures"); got != `{"endpointIds":["amzn1.alexa.endpoint.lamp","amzn1.alexa.endpoint.echo"]}` {
		t.Errorf("variables = %s", got)
	}
}

// notificationsFixture has one item of each type Amazon sends.
const notificationsFixture = `{"notifications":[
 {"id":"n-timer","type":"Timer","status":"ON","remainingTime":90000,"timerLabel":"pasta","deviceSerialNumber":"G090XX","deviceName":"Old Name","deviceType":"A3S5BH2HU6VAYF"},
 {"id":"n-alarm","type":"Alarm","status":"ON","alarmTime":null,"originalDate":"2026-12-08","originalTime":"06:30:00.000","recurringPattern":"XXXX-WD","deviceSerialNumber":"G090XX"},
 {"id":"n-music","type":"MusicAlarm","status":"OFF","originalDate":"2026-12-09","originalTime":"07:00:00.000","deviceSerialNumber":"G0FIRE","deviceName":"Fire TV"},
 {"id":"n-rem","type":"Reminder","status":"ON","alarmTime":1796860800000,"reminderLabel":"take the bins out","deviceSerialNumber":"G0FIRE"}
]}`

func notificationsFake(t *testing.T) (*fakeAlexa, string) {
	f, base := echoFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"` + base + `"}`
	f.rest["GET /api/notifications?cached=true"] = notificationsFixture
	return f, base
}

func TestNotificationsListParsesAlarmsRemindersAndTimers(t *testing.T) {
	clock(t)
	_, base := notificationsFake(t)
	code, stdout, stderr := run(base, "notifications", "list", "-o", "json")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	want := `{"schema":1,"notifications":[` +
		`{"id":"n-timer","type":"Timer","status":"ON","time":"2026-12-07T12:01:30Z","label":"pasta","device":{"id":"G090XX","name":"Jeremy's Echo Dot"},"recurrence":null},` +
		`{"id":"n-alarm","type":"Alarm","status":"ON","time":"2026-12-08T06:30:00","label":null,"device":{"id":"G090XX","name":"Jeremy's Echo Dot"},"recurrence":"XXXX-WD"},` +
		`{"id":"n-rem","type":"Reminder","status":"ON","time":"2026-12-10T00:00:00Z","label":"take the bins out","device":{"id":"G0FIRE","name":"Bedroom Fire TV"},"recurrence":null},` +
		`{"id":"n-music","type":"MusicAlarm","status":"OFF","time":"2026-12-09T07:00:00","label":null,"device":{"id":"G0FIRE","name":"Bedroom Fire TV"},"recurrence":null}]}`
	if got := compactJSON(t, stdout); got != want {
		t.Errorf("stdout = %s\nwant     %s", got, want)
	}
}

func TestNotificationsListFiltersByTypeAndDevice(t *testing.T) {
	clock(t)
	_, base := notificationsFake(t)
	code, stdout, stderr := run(base, "notifications", "list", "--type", "alarm", "--device", "fire tv", "--fields", "id")
	if code != 0 || stdout != "ID\nn-music\n" {
		t.Errorf("code=%d stdout=%q stderr=%s", code, stdout, stderr)
	}
}

func TestNotificationsRefusesToSendCookiesToANonAmazonHost(t *testing.T) {
	f, base := notificationsFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"https://alexa.amazon.com.example.net"}`
	code, _, stderr := run(base, "notifications", "list")
	want := `alexa: websiteApiUrl "https://alexa.amazon.com.example.net" is not an https host under amazon.com; not sending the cookies there` + "\n"
	if code != 1 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if f.find("GET /api/notifications?cached=true") != nil {
		t.Error("notifications were requested")
	}
}

func compactJSON(t *testing.T, s string) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(s)); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	return b.String()
}
