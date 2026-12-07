package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// batchFake answers every write a batch can send.
func batchFake(t *testing.T) (*fakeAlexa, string) {
	f, base := newFake(t)
	f.rest["PUT /api/devices-v2/device/G090XX"] = `{}`
	f.graphql["SetEndpointFriendlyName"] = `{"data":{"setEndpointFriendlyName":{"endpoint":{"id":"plug"}}}}`
	f.graphql["updateDeviceGroupFriendlyName"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.kitchen"}}}}`
	f.graphql["addDevicesToGroup"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.living"}}}}`
	f.graphql["removeDeviceFromGroup"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.kitchen"}}}}`
	f.graphql["createDeviceGroup"] = `{"data":{"createDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.new"}}}}`
	return f, base
}

// tenLines is a batch of ten writes over every command a batch takes.
const tenLines = `# ten changes
devices rename "kitchen echo" "Pantry Echo"
devices rename coffee 'Espresso Plug'
groups rename Kitchen Galley
groups add living lamp
groups add living coffee
groups remove kitchen lamp

groups create Office lamp
groups create "Empty Room"
groups rename living "Family Room"
alexa groups add kitchen coffee
`

func batchRun(t *testing.T, base, input string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	argv := append([]string{"--base-url", base, "--cookie", "csrf=tok", "batch"}, args...)
	code := Run(argv, strings.NewReader(input), &out, &errb, func(string) string { return "" })
	return code, out.String(), errb.String()
}

// requestLog lists the fake's requests as operation names or "METHOD path".
func requestLog(f *fakeAlexa) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.requests {
		if r.Operation != "" {
			out = append(out, r.Operation)
		} else {
			out = append(out, r.Method+" "+r.Path)
		}
	}
	return out
}

func TestBatchLoadsEachListOnceThenSendsEveryWriteInOrder(t *testing.T) {
	f, base := batchFake(t)
	code, stdout, stderr := batchRun(t, base, tenLines)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	got := requestLog(f)
	reads := strings.Join(got[:3], ",")
	for _, l := range []string{"GET /api/devices-v2/device?cached=false", "CustomerSmartHome", "listDeviceGroups"} {
		if !strings.Contains(reads, l) {
			t.Errorf("first three requests %s lack %s", reads, l)
		}
	}
	writes := strings.Join(got[3:], "\n")
	want := "PUT /api/devices-v2/device/G090XX\nSetEndpointFriendlyName\nupdateDeviceGroupFriendlyName\n" +
		"addDevicesToGroup\naddDevicesToGroup\nremoveDeviceFromGroup\ncreateDeviceGroup\ncreateDeviceGroup\n" +
		"updateDeviceGroupFriendlyName\naddDevicesToGroup"
	if writes != want {
		t.Errorf("writes =\n%s", writes)
	}
	if !strings.HasSuffix(stdout, "Applied 10 change(s).\n") {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestBatchDryRunPrintsThePlanAndSendsNoWrite(t *testing.T) {
	f, base := batchFake(t)
	path := filepath.Join(t.TempDir(), "plan.txt")
	os.WriteFile(path, []byte("groups add living lamp\ndevices rename coffee Espresso\n"), 0o600)
	code, stdout, stderr := batchRun(t, base, "", "-f", path, "--dry-run")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if n := len(requestLog(f)); n != 3 {
		t.Errorf("requests = %v, want the three lists only", requestLog(f))
	}
	want := "[1] groups add living lamp\n" +
		"    Group: \"Living Room\" (amzn1.alexa.group.living)\n" +
		"    + \"Kitchen Lamp\" (amzn1.alexa.endpoint.lamp)\n" +
		"[2] devices rename coffee Espresso\n" +
		"    Renaming endpoint \"Coffee Plug\" (amzn1.alexa.endpoint.plug) to \"Espresso\" with SetEndpointFriendlyName (experimental)\n" +
		"Would apply 2 change(s).\n" +
		"Dry run: nothing was sent.\n"
	if stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestBatchWithAnUnknownNameOnLine7SendsNoWrite(t *testing.T) {
	f, base := batchFake(t)
	lines := strings.Split(strings.TrimSpace(tenLines), "\n")
	lines[6] = "groups add garage lamp" // input line 7
	code, _, stderr := batchRun(t, base, strings.Join(lines, "\n"))
	if want := "alexa: line 7: no group matches \"garage\"; nothing was sent\n"; code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if n := len(requestLog(f)); n != 3 {
		t.Errorf("requests = %v, want the three lists only", requestLog(f))
	}
}

func TestBatchStopsAtTheFirstFailedWriteAndNamesAppliedLines(t *testing.T) {
	f, base := batchFake(t)
	delete(f.graphql, "removeDeviceFromGroup")
	code, _, stderr := batchRun(t, base, "groups add living lamp\ngroups remove kitchen lamp\ngroups rename Kitchen Galley\n")
	if code != 1 || !strings.HasPrefix(stderr, "alexa: line 2 failed: ") ||
		!strings.HasSuffix(stderr, "; applied: line 1; not sent: line 3\n") {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if f.find("updateDeviceGroupFriendlyName") != nil {
		t.Error("line 3 was sent")
	}
}

func TestBatchRefusesCommandsItDoesNotTake(t *testing.T) {
	f, base := batchFake(t)
	code, _, stderr := batchRun(t, base, "groups add living lamp\ngroups delete Kitchen\n")
	want := "alexa: line 2: \"groups delete Kitchen\" is not a command a batch takes; it takes " +
		"devices rename, groups create, groups rename, groups add, groups remove, on, off, light, do, speak, announce, " +
		"volume, dnd on, dnd off, skills open\n"
	if code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	if len(requestLog(f)) != 0 {
		t.Errorf("requests = %v", requestLog(f))
	}
}
