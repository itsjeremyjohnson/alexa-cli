package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/golden")

// routinesFixture is a routines body shaped like the behaviors API's.
const routinesFixture = `[
 {"automationId":"amzn1.alexa.automation.11111111-aaaa-bbbb-cccc-000000000001","name":"Good night","status":"ENABLED",
  "triggers":[{"type":"CustomUtterance","payload":{"utterances":["good night","bedtime"]}}]},
 {"automationId":"amzn1.alexa.automation.11111111-aaaa-bbbb-cccc-000000000002","name":"Sunrise","status":"DISABLED",
  "triggers":[{"type":"Schedule"}]}]`

// TestListOutputFormatsMatchGoldenFiles renders every list command in every
// format against the anonymized live fixtures. Run with -update to rewrite
// the files after reviewing the change.
func TestListOutputFormatsMatchGoldenFiles(t *testing.T) {
	lists := map[string][]string{
		"devices":       {"devices", "list"},
		"devices-all":   {"devices", "list", "--all"},
		"alexa-devices": {"devices", "list", "--alexa"},
		"groups":        {"groups", "list"},
		"routines":      {"routines", "list"},
	}
	for name, args := range lists {
		for _, format := range outputFormats {
			if name == "devices-all" && format != "table" {
				continue
			}
			t.Run(name+"-"+format, func(t *testing.T) {
				f, base := fixtureFake(t)
				f.rest["GET /api/behaviors/v2/automations?limit=1000"] = routinesFixture
				code, stdout, stderr := run(base, append(append([]string{}, args...), "-o", format)...)
				if code != 0 {
					t.Fatalf("code=%d stderr=%s", code, stderr)
				}
				switch format {
				case "json":
					if !json.Valid([]byte(stdout)) {
						t.Error("-o json is not valid JSON")
					}
				case "jsonl":
					for _, l := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
						if l != "" && !json.Valid([]byte(l)) {
							t.Errorf("jsonl line is not valid JSON: %s", l)
						}
					}
				}
				golden(t, filepath.Join("testdata", "golden", name+"."+format), stdout+"--- stderr\n"+stderr)
			})
		}
	}
}

func golden(t *testing.T, path, got string) {
	t.Helper()
	if *updateGolden {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/cli -run Golden -update)", err)
	}
	if got != string(want) {
		t.Errorf("%s differs:\n%s", path, got)
	}
}

func TestIDsFormatPrintsOneFullIDPerRecord(t *testing.T) {
	_, base := fixtureFake(t)
	// groups.json in internal/alexa/testdata holds 13 groups.
	code, stdout, _ := run(base, "groups", "list", "-o", "ids")
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if code != 0 || len(lines) != 13 || !strings.HasPrefix(lines[0], "amzn1.alexa.endpointGroup.anon-") {
		t.Errorf("code=%d lines=%d first=%q", code, len(lines), lines[0])
	}
	code, stdout, _ = run(base, "groups", "list", "-o", "jsonl")
	if n := strings.Count(stdout, "\n"); code != 0 || n != 13 {
		t.Errorf("jsonl: code=%d lines=%d", code, n)
	}
}

func TestWriteCommandJSONNamesTheResolvedTarget(t *testing.T) {
	f, base := newFake(t)
	f.graphql["updateDeviceGroupFriendlyName"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.kitchen"}}}}`
	code, stdout, stderr := run(base, "groups", "rename", "kitch", "Cook", "--json")
	want := "{\n  \"schema\": 1,\n  \"action\": \"groups rename\",\n  \"target\": {\n    \"id\": \"amzn1.alexa.group.kitchen\",\n" +
		"    \"name\": \"Kitchen\"\n  },\n  \"ok\": true\n}\n"
	if code != 0 || stdout != want || stderr != "Renaming group \"Kitchen\" (amzn1.alexa.group.kitchen) to \"Cook\"\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestFieldsSelectColumnsAndJSONKeys(t *testing.T) {
	_, base := newFake(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"devices", "list", "--fields", "enabled,name"}, "ENABLED  NAME\ntrue     Kitchen Lamp\nfalse    Coffee Plug\n-        Kitchen Echo\n"},
		{[]string{"devices", "list", "-o", "tsv", "--fields", "id,serial"},
			"id\tserial\namzn1.alexa.endpoint.lamp\t-\namzn1.alexa.endpoint.plug\t-\namzn1.alexa.endpoint.echo\tG090XX\n"},
		{[]string{"devices", "list", "-o", "jsonl", "--fields", "name,groups"},
			"{\"name\":\"Kitchen Lamp\",\"groups\":[\"Kitchen\"]}\n{\"name\":\"Coffee Plug\",\"groups\":[]}\n{\"name\":\"Kitchen Echo\",\"groups\":[\"Kitchen\"]}\n"},
	} {
		code, stdout, stderr := run(base, tc.args...)
		if code != 0 || stdout != tc.want {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", tc.args, code, stdout, stderr)
		}
	}
	code, _, stderr := run(base, "groups", "list", "--fields", "colour")
	if want := "alexa: --fields: groups list has no field \"colour\"; its fields are name, id, count, member_ids, members\n"; code != 2 || stderr != want {
		t.Errorf("unknown field: code=%d stderr=%q", code, stderr)
	}
}

func TestDevicesListFiltersAndHiddenTriggers(t *testing.T) {
	f, base := newFake(t)
	f.graphql["CustomerSmartHome"] = `{"data":{"endpoints":{"items":[
	 {"endpointId":"amzn1.alexa.endpoint.lamp","friendlyName":"Kitchen Lamp","displayCategories":{"all":[{"value":"LIGHT"}]}},
	 {"endpointId":"amzn1.alexa.endpoint.desk","friendlyName":"Desk Lamp","displayCategories":{"all":[{"value":"LIGHT"}]}},
	 {"endpointId":"amzn1.alexa.endpoint.plug","friendlyName":"Coffee Plug","displayCategories":{"all":[{"value":"SMARTPLUG"}]}},
	 {"endpointId":"amzn1.alexa.endpoint.scene1","friendlyName":"Movie Time","displayCategories":{"all":[{"value":"SCENE_TRIGGER"}]}},
	 {"endpointId":"amzn1.alexa.endpoint.act1","friendlyName":"Bedtime","displayCategories":{"all":[{"value":"ACTIVITY_TRIGGER"}]}}]}}}`
	f.rest["GET /api/devices-v2/device?cached=false"] = `[
	 {"accountName":"Office Echo","serialNumber":"G0OFFICE","deviceFamily":"ECHO","online":true},
	 {"accountName":"Garage Echo","serialNumber":"G0GARAGE","deviceFamily":"ECHO","online":false}]`
	for _, tc := range []struct {
		args           []string
		stdout, stderr string
	}{
		{[]string{"devices", "list", "--fields", "name"}, "NAME\nKitchen Lamp\nDesk Lamp\nCoffee Plug\n", "2 scene/activity triggers hidden; use --all\n"},
		{[]string{"devices", "list", "--fields", "name", "--all"}, "NAME\nKitchen Lamp\nDesk Lamp\nCoffee Plug\nMovie Time\nBedtime\n", ""},
		{[]string{"devices", "list", "--fields", "name", "--category", "light"}, "NAME\nKitchen Lamp\nDesk Lamp\n", ""},
		{[]string{"devices", "list", "--fields", "name", "--category", "scene_trigger"}, "NAME\nMovie Time\n", ""},
		{[]string{"devices", "list", "--fields", "name", "--name", "LAMP"}, "NAME\nKitchen Lamp\nDesk Lamp\n", ""},
		{[]string{"devices", "list", "--fields", "name", "--group", "kitchen"}, "NAME\nKitchen Lamp\n", ""},
		{[]string{"devices", "list", "--alexa"}, "NAME         FAMILY  ONLINE  ID\nOffice Echo  ECHO    true    G0OFFICE\nGarage Echo  ECHO    false   G0GARAGE\n", ""},
		{[]string{"devices", "list", "--alexa", "--offline", "-o", "ids"}, "G0GARAGE\n", ""},
	} {
		code, stdout, stderr := run(base, tc.args...)
		if code != 0 || stdout != tc.stdout || stderr != tc.stderr {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", tc.args, code, stdout, stderr)
		}
	}
	code, _, stderr := run(base, "devices", "list", "--offline")
	if code != 2 || stderr != "alexa: --offline needs --alexa: only Alexa devices report whether they are online\n" {
		t.Errorf("--offline without --alexa: code=%d stderr=%q", code, stderr)
	}
}

// ttyBuffer is a bytes.Buffer the tests treat as a terminal.
type ttyBuffer struct{ bytes.Buffer }

func asTerminal(t *testing.T) {
	t.Helper()
	old := isTerminal
	isTerminal = func(v any) bool { _, ok := v.(*ttyBuffer); return ok }
	t.Cleanup(func() { isTerminal = old })
}

func TestTerminalCutsTheLastColumnAndColorsStatus(t *testing.T) {
	asTerminal(t)
	_, base := newFake(t)
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"COLUMNS": "36"},
			"NAME          ID        ENABLED  CA…\n" +
				"Kitchen Lamp  int.lamp  \x1b[32mtrue\x1b[0m     LI…\n" +
				"Coffee Plug   int.plug  \x1b[31mfalse\x1b[0m    SM…\n" +
				"Kitchen Echo  int.echo  -        -\n"},
		{map[string]string{"COLUMNS": "36", "NO_COLOR": "1"},
			"NAME          ID        ENABLED  CA…\nKitchen Lamp  int.lamp  true     LI…\nCoffee Plug   int.plug  false    SM…\nKitchen Echo  int.echo  -        -\n"},
	} {
		var out ttyBuffer
		var errb bytes.Buffer
		code := Run([]string{"--base-url", base, "--cookie", "csrf=tok", "devices", "list"}, strings.NewReader(""), &out, &errb,
			func(k string) string { return tc.env[k] })
		if code != 0 || out.String() != tc.want {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", tc.env, code, out.String(), errb.String())
		}
	}
	// Piped, the same table is neither cut nor colored.
	if _, stdout, _ := run(base, "devices", "list"); !strings.Contains(stdout, "SMARTPLUG,OTHER\n") || strings.Contains(stdout, "\x1b") {
		t.Errorf("piped stdout = %q", stdout)
	}
}

func TestShortIDFromTheTableNamesTheGroup(t *testing.T) {
	f, base := newFake(t)
	f.graphql["updateDeviceGroupFriendlyName"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.living"}}}}`
	if code, _, stderr := run(base, "groups", "rename", "p.living", "Den"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "updateDeviceGroupFriendlyName"); got != `{"deviceGroupId":"amzn1.alexa.group.living","friendlyName":"Den"}` {
		t.Errorf("variables = %s", got)
	}
	// A destructive command does not accept the short form.
	code, _, stderr := run(base, "groups", "delete", "p.living", "--yes")
	if code != 2 || stderr != "alexa: no group matches \"p.living\"\n" {
		t.Errorf("delete: code=%d stderr=%q", code, stderr)
	}
}
