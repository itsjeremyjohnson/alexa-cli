package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// isList reports whether a request fetches one of the inventories.
func isList(r request) bool {
	return r.Operation == "CustomerSmartHome" || r.Operation == "listDeviceGroups" ||
		r.Path == "/api/devices-v2/device?cached=false"
}

// barrier holds every list request until n of them have arrived, so a
// command that fetches its lists one after another never completes.
func barrier(t *testing.T, f *fakeAlexa, n int) {
	var mu sync.Mutex
	arrived := 0
	all := make(chan struct{})
	f.before = func(r request) {
		if !isList(r) {
			return
		}
		mu.Lock()
		if arrived++; arrived == n {
			close(all)
		}
		mu.Unlock()
		select {
		case <-all:
		case <-time.After(5 * time.Second):
			t.Errorf("%s %s%s waited 5s for the other list requests", r.Method, r.Path, r.Operation)
		}
	}
}

func TestRenameFetchesBothDeviceListsConcurrently(t *testing.T) {
	f, base := newFake(t)
	f.rest["PUT /api/devices-v2/device/G090XX"] = `{}`
	barrier(t, f, 2)
	if code, _, stderr := run(base, "devices", "rename", "kitchen echo", "Pantry Echo", "--verbose"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
}

func TestGroupsAddFetchesGroupsAndDevicesConcurrently(t *testing.T) {
	f, base := newFake(t)
	f.graphql["addDevicesToGroup"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.living"}}}}`
	barrier(t, f, 3)
	if code, _, stderr := run(base, "groups", "add", "living", "coffee", "--verbose"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if got := variables(t, f, "addDevicesToGroup"); got != `{"deviceGroupId":"amzn1.alexa.group.living","memberDeviceIds":["amzn1.alexa.endpoint.plug"]}` {
		t.Errorf("variables = %s", got)
	}
}

func TestRenameResolutionTakesOneRoundTripNotTwo(t *testing.T) {
	f, base := newFake(t)
	f.rest["PUT /api/devices-v2/device/G090XX"] = `{}`
	f.before = func(r request) {
		if isList(r) {
			time.Sleep(200 * time.Millisecond)
		}
	}
	start := time.Now()
	if code, _, stderr := run(base, "devices", "rename", "kitchen echo", "Pantry Echo"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	// Two 200 ms lists fetched one after the other take 400 ms or more.
	if d := time.Since(start); d >= 300*time.Millisecond {
		t.Errorf("rename took %v; the two lists were not fetched concurrently", d)
	}
}

func TestIDShapedArgumentsAreUsedWithoutListing(t *testing.T) {
	f, base := newFake(t)
	f.graphql["addDevicesToGroup"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.x"}}}}`
	if code, _, stderr := run(base, "groups", "add", "amzn1.alexa.group.x", "amzn1.alexa.endpoint.y"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if len(f.requests) != 1 {
		t.Errorf("sent %d requests, want only the mutation", len(f.requests))
	}
}

func TestTablesAndResolutionSendTheSummaryQueryAndJSONTheFull(t *testing.T) {
	for _, tc := range []struct {
		args []string
		full bool
	}{
		{[]string{"devices", "list"}, false},
		{[]string{"devices", "forget", "coffee plug"}, false},
		{[]string{"devices", "list", "--json"}, false},
		{[]string{"devices", "list", "--raw"}, true},
	} {
		f, base := newFake(t)
		run(base, tc.args...)
		req := f.find("CustomerSmartHome")
		if req == nil || isFullEndpointsQuery(req.Body) != tc.full {
			t.Errorf("%v: full query = %v, want %v", tc.args, req != nil && isFullEndpointsQuery(req.Body), tc.full)
		}
	}
}

// fixtureFake serves the anonymized live fixtures in internal/alexa/testdata.
func fixtureFake(t *testing.T) (*fakeAlexa, string) {
	t.Helper()
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "alexa", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	f, base := newFake(t)
	f.graphql["CustomerSmartHome"] = `{"data":` + read("endpoints_full.json") + `}`
	f.summary = `{"data":` + read("endpoints_summary.json") + `}`
	f.graphql["listDeviceGroups"] = `{"data":` + read("groups.json") + `}`
	f.rest["GET /api/devices-v2/device?cached=false"] = read("alexa_devices.json")
	return f, base
}

func TestDevicesListOnLiveShapedFixtureShowsEnabledOnEveryRow(t *testing.T) {
	_, base := fixtureFake(t)
	code, stdout, stderr := run(base, "devices", "list", "--all")
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if code != 0 || len(lines) != 77 {
		t.Fatalf("code=%d lines=%d stderr=%s", code, len(lines), stderr)
	}
	col := strings.Index(lines[0], "ENABLED")
	for _, l := range lines[1:] {
		if !strings.HasPrefix(l[col:], "true ") {
			t.Fatalf("row without ENABLED true: %q", l)
		}
	}
}

func TestDevicesListTableIsTheSameFromTheSummaryAndTheFullQuery(t *testing.T) {
	_, base := fixtureFake(t)
	_, fromSummary, _ := run(base, "devices", "list")
	f, base := fixtureFake(t)
	f.summary = `{"data":null,"errors":[{"message":"Validation error"}]}` // forces the full query
	code, fromFull, stderr := run(base, "devices", "list")
	if code != 0 || fromFull != fromSummary || len(fromFull) < 1000 {
		t.Fatalf("code=%d stderr=%s\nsummary:\n%s\nfull:\n%s", code, stderr, fromSummary, fromFull)
	}
	var full int
	for _, r := range f.requests {
		if r.Operation == "CustomerSmartHome" && isFullEndpointsQuery(r.Body) {
			full++
		}
	}
	if full != 1 {
		t.Errorf("full query sent %d times, want 1 (after the refused summary)", full)
	}
}

func TestFlagTheCommandDoesNotTakeIsAUsageError(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"routines", "list", "--allow-dms"}, "alexa: flag --allow-dms does not apply to routines list; see alexa help routines list\n"},
		{[]string{"session", "check", "--out", "x"}, "alexa: flag --out does not apply to session check; see alexa help session check\n"},
		{[]string{"groups", "add", "a", "b", "--yes"}, "alexa: flag --yes does not apply to groups add; see alexa help groups add\n"},
	} {
		f, base := newFake(t)
		code, _, stderr := run(base, tc.args...)
		if code != 2 || stderr != tc.want || len(f.requests) != 0 {
			t.Errorf("%v: code=%d stderr=%q requests=%d", tc.args, code, stderr, len(f.requests))
		}
	}
}

// destructive is the list of commands that must ask for --yes, kept here
// independently of the command table.
var destructive = map[string]bool{
	"devices forget": true, "devices deregister": true, "groups replace": true, "groups delete": true, "routines delete": true,
	"routines run": true,
}

func TestCommandTableSafetyMetadata(t *testing.T) {
	variants := []*options{{}, {alexa: true}, {json: true}}
	seen := map[string]bool{}
	for _, c := range commands {
		name := c.name()
		seen[name] = true
		if c.Writes {
			for _, o := range variants {
				if !c.needsCSRF(o) {
					t.Errorf("%s writes but runs without a csrf cookie for %+v", name, *o)
				}
			}
			if c.ReadOnly {
				t.Errorf("%s writes but is allowed under --read-only", name)
			}
		}
		if destructive[name] != c.Confirm {
			t.Errorf("%s: Confirm=%v, want %v", name, c.Confirm, destructive[name])
		}
		if c.Confirm && !c.takesFlag("yes") {
			t.Errorf("%s has Confirm but no --yes", name)
		}
	}
	for name := range destructive {
		if !seen[name] {
			t.Errorf("destructive command %s is missing from the table", name)
		}
	}
}

func TestEveryDeclaredFlagAppearsInItsCommandHelp(t *testing.T) {
	for _, c := range commands {
		if c.Hidden {
			continue
		}
		code, stdout, _ := runRaw(append(append([]string{}, c.Path...), "--help")...)
		if code != 0 || !strings.HasPrefix(stdout, "Usage: alexa "+c.name()) {
			t.Errorf("%s --help: code=%d\n%s", c.name(), code, stdout)
			continue
		}
		for _, line := range strings.Split(stdout, "\n") {
			if len([]rune(line)) > 80 {
				t.Errorf("%s help line is over 80 columns: %q", c.name(), line)
			}
		}
		// Help wraps at 80 columns; compare with whitespace collapsed.
		flat := strings.Join(strings.Fields(stdout), " ")
		for _, f := range append(c.flags(), globalFlags...) {
			want := strings.Join(strings.Fields(flagHead(f)+" "+f.Help), " ")
			if !strings.Contains(flat, want) {
				t.Errorf("%s help lacks %q", c.name(), want)
			}
		}
	}
}

func TestReadOnlyRefusesWritingCommandsBeforeAnyRequest(t *testing.T) {
	for _, tc := range []struct {
		args []string
		env  string
	}{
		{[]string{"groups", "delete", "Kitchen", "--yes"}, "1"},
		{[]string{"groups", "delete", "Kitchen", "--yes", "--read-only"}, ""},
		{[]string{"devices", "discover"}, "true"},
	} {
		f, base := newFake(t)
		var out, errb bytes.Buffer
		argv := append([]string{"--base-url", base, "--cookie", "csrf=tok"}, tc.args...)
		code := Run(argv, strings.NewReader(""), &out, &errb, func(k string) string {
			if k == "ALEXA_READ_ONLY" {
				return tc.env
			}
			return ""
		})
		want := fmt.Sprintf("alexa: read-only mode (--read-only or ALEXA_READ_ONLY): refusing %s %s, which can change the account\n", tc.args[0], tc.args[1])
		if code != 2 || errb.String() != want || len(f.requests) != 0 {
			t.Errorf("%v: code=%d stderr=%q requests=%d", tc.args, code, errb.String(), len(f.requests))
		}
	}
}

func TestReadOnlyAllowsListing(t *testing.T) {
	_, base := newFake(t)
	if code, _, stderr := run(base, "groups", "list", "--read-only"); code != 0 {
		t.Errorf("code=%d stderr=%s", code, stderr)
	}
}

func TestInvalidTimeoutIsAUsageError(t *testing.T) {
	code, _, stderr := runRaw("--timeout", "soon", "session", "check")
	if code != 2 || stderr != "alexa: --timeout needs a positive duration such as 30s, not \"soon\"\n" {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

func TestVerbosePrintsATimingLinePerRequestAndATotal(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`
	code, stdout, stderr := run(base, "endpoints", "--verbose", "--cookie", "at-main="+sessionSecret)
	re := regexp.MustCompile(`^GET /api/endpoints -> 200 http/1\.1 reused=false conn=\d+ms ttfb=\d+ms total=\d+ms body=51B attempt=1/3\ntotal wall=\d+ms requests=1\n$`)
	if code != 0 || stdout != "https://na-api-alexa.amazon.com\n" || !re.MatchString(stderr) {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestVerboseOffPrintsNothingExtra(t *testing.T) {
	f, base := newFake(t)
	f.rest["GET /api/endpoints"] = `{"websiteApiUrl":"https://na-api-alexa.amazon.com"}`
	if code, stdout, stderr := run(base, "endpoints"); code != 0 || stdout != "https://na-api-alexa.amazon.com\n" || stderr != "" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

// interruptWhen sends this process SIGINT once the fake receives a request
// matching match, and holds that request until the client gives up.
func interruptWhen(t *testing.T, f *fakeAlexa, match func(request) bool) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f.before = func(r request) {
		if match(r) {
			syscall.Kill(os.Getpid(), syscall.SIGINT)
			<-release
		}
	}
}

func TestInterruptedMutationExits130AndSaysToCheck(t *testing.T) {
	f, base := newFake(t)
	interruptWhen(t, f, func(r request) bool { return r.Operation == "deleteDeviceGroup" })
	code, _, stderr := run(base, "groups", "delete", "amzn1.alexa.group.kitchen", "--yes")
	want := "alexa: interrupted during POST /nexus/v1/graphql; the change may or may not have reached Amazon; run alexa groups list to check\n"
	if code != 130 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

func TestInterruptedListExits130(t *testing.T) {
	f, base := newFake(t)
	interruptWhen(t, f, func(r request) bool { return r.Operation == "listDeviceGroups" })
	code, stdout, stderr := run(base, "groups", "list")
	if code != 130 || stdout != "" || stderr != "alexa: interrupted\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestVersionPrintsTheLdflagsVersionAndBuildFields(t *testing.T) {
	old := Version
	Version = "v9.9.9"
	defer func() { Version = old }()
	for _, args := range [][]string{{"version"}, {"--version"}, {"groups", "list", "--version"}} {
		code, stdout, _ := runRaw(args...)
		if code != 0 || !regexp.MustCompile(`^alexa v9\.9\.9 \(.+, .+, go1\.\d+.*, \w+/\w+\)\n$`).MatchString(stdout) {
			t.Errorf("%v: code=%d stdout=%q", args, code, stdout)
		}
	}
	code, stdout, _ := runRaw("version", "--json")
	var v map[string]any
	if err := json.Unmarshal([]byte(stdout), &v); code != 0 || err != nil || v["version"] != "v9.9.9" || len(v) != 6 {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
}

func TestLdflagsVersionWinsOverBuildInfo(t *testing.T) {
	bi := &debug.BuildInfo{Main: debug.Module{Version: "v0.0.0-20261207064138-bee7c8d05f74+dirty"}, GoVersion: "go1.27.4",
		Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "bee7c8d05f74aaaa"}, {Key: "vcs.time", Value: "2026-12-07T06:41:38Z"}, {Key: "vcs.modified", Value: "true"}}}
	for ldflags, want := range map[string]string{
		"v1.2.3": "alexa v1.2.3 (bee7c8d+dirty, 2026-12-07T06:41:38Z, go1.27.4, ",
		"":       "alexa v0.0.0-20261207064138-bee7c8d05f74+dirty (bee7c8d+dirty, 2026-12-07T06:41:38Z, go1.27.4, ",
	} {
		if got := buildVersionInfo(ldflags, bi).String(); !strings.HasPrefix(got, want) {
			t.Errorf("ldflags %q: %q", ldflags, got)
		}
	}
}
