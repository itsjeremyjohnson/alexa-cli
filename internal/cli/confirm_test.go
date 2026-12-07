package cli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// writes counts the requests that could change the account: PUT, DELETE,
// and any POST other than a GraphQL query.
func writes(f *fakeAlexa) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		switch {
		case r.Method == http.MethodPut || r.Method == http.MethodDelete:
			n++
		case r.Method == http.MethodPost && !strings.Contains(r.Body, `"query":"query `):
			n++
		}
	}
	return n
}

func TestDryRunSendsNoWriteAndExits0(t *testing.T) {
	for _, args := range [][]string{
		{"devices", "rename", "kitchen echo", "Pantry"},
		{"devices", "rename", "coffee", "Espresso"},
		{"devices", "forget", "Coffee Plug"},
		{"devices", "deregister", "Coffee Plug", "--reason", "sold"},
		{"devices", "discover"},
		{"groups", "create", "Den", "coffee"},
		{"groups", "rename", "Kitchen", "Cook"},
		{"groups", "add", "amzn1.alexa.group.living", "amzn1.alexa.endpoint.plug"},
		{"groups", "remove", "Kitchen", "Kitchen Lamp"},
		{"groups", "replace", "Kitchen", "Coffee Plug"},
		{"groups", "delete", "Kitchen"},
		{"routines", "delete", "amzn1.alexa.automation.abc"},
	} {
		f, base := newFake(t)
		code, stdout, stderr := run(base, append(args, "--dry-run")...)
		if code != 0 || writes(f) != 0 || !strings.HasSuffix(stdout, "Dry run: nothing was sent.\n") {
			t.Errorf("%v: code=%d writes=%d stdout=%q stderr=%q", args, code, writes(f), stdout, stderr)
		}
	}
}

func TestDryRunFetchesCurrentStateEvenForIDs(t *testing.T) {
	f, base := newFake(t)
	code, stdout, _ := run(base, "groups", "add", "amzn1.alexa.group.kitchen", "amzn1.alexa.endpoint.plug", "--dry-run")
	want := "Group: \"Kitchen\" (amzn1.alexa.group.kitchen)\n" +
		"= \"Kitchen Lamp\" (amzn1.alexa.endpoint.lamp)\n" +
		"= amzn1.alexa.endpoint.echo\n" +
		"+ \"Coffee Plug\" (amzn1.alexa.endpoint.plug)\n" +
		"Would add 1 device(s) to group \"Kitchen\" (amzn1.alexa.group.kitchen).\n" +
		"Dry run: nothing was sent.\n"
	if code != 0 || stdout != want || listRequests(f, 0) != 3 {
		t.Errorf("code=%d lists=%d stdout=%q", code, listRequests(f, 0), stdout)
	}
}

func TestReplacePrintsTheMemberDiff(t *testing.T) {
	_, base := newFake(t)
	code, stdout, _ := run(base, "groups", "replace", "Kitchen", "Kitchen Lamp", "Coffee Plug", "--dry-run")
	want := "Group: \"Kitchen\" (amzn1.alexa.group.kitchen)\n" +
		"= \"Kitchen Lamp\" (amzn1.alexa.endpoint.lamp)\n" +
		"- amzn1.alexa.endpoint.echo\n" +
		"+ \"Coffee Plug\" (amzn1.alexa.endpoint.plug)\n" +
		"Would replace all members of group \"Kitchen\" (amzn1.alexa.group.kitchen) with: " +
		"\"Kitchen Lamp\" (amzn1.alexa.endpoint.lamp), \"Coffee Plug\" (amzn1.alexa.endpoint.plug).\n" +
		"Dry run: nothing was sent.\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
}

func TestRemovePrintsRemovedKeptAndNonMembers(t *testing.T) {
	_, base := newFake(t)
	code, stdout, _ := run(base, "groups", "remove", "Kitchen", "Kitchen Lamp", "Coffee Plug", "--dry-run")
	want := "Group: \"Kitchen\" (amzn1.alexa.group.kitchen)\n" +
		"- \"Kitchen Lamp\" (amzn1.alexa.endpoint.lamp)\n" +
		"= amzn1.alexa.endpoint.echo\n" +
		"  \"Coffee Plug\" (amzn1.alexa.endpoint.plug) is not a member\n" +
		"Would remove 2 device(s) from group \"Kitchen\" (amzn1.alexa.group.kitchen).\n" +
		"Dry run: nothing was sent.\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
}

func TestDryRunJSONIsAResultThatIsNotOK(t *testing.T) {
	_, base := newFake(t)
	code, stdout, _ := run(base, "groups", "delete", "Kitchen", "--dry-run", "-o", "jsonl")
	want := `{"schema":1,"action":"groups delete","target":{"id":"amzn1.alexa.group.kitchen","name":"Kitchen"},"ok":false,"dry_run":true}` + "\n"
	if code != 0 || stdout != want {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
}

func TestExitCodes(t *testing.T) {
	status := func(code int) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if code == http.StatusFound {
				w.Header().Set("Location", "https://www.amazon.com/ap/signin")
			}
			w.WriteHeader(code)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	for _, tc := range []struct {
		name string
		base string
		args []string
		want int
	}{
		{"redirect is authentication", status(http.StatusFound), []string{"endpoints"}, 4},
		{"401 is authentication", status(http.StatusUnauthorized), []string{"routines", "list"}, 4},
		{"500 is a failure", status(http.StatusInternalServerError), []string{"endpoints"}, 1},
		{"no --yes off a terminal is refused", status(http.StatusOK), []string{"routines", "delete", "amzn1.alexa.automation.x"}, 3},
		{"typo is usage", status(http.StatusOK), []string{"routines", "lst"}, 2},
	} {
		if code, _, stderr := run(tc.base, tc.args...); code != tc.want {
			t.Errorf("%s: code=%d, want %d; stderr=%q", tc.name, code, tc.want, stderr)
		}
	}
}

// runTTY runs with stdin and stderr treated as a terminal, typing input.
func runTTY(t *testing.T, base, input string, args ...string) (int, string, string) {
	t.Helper()
	var out bytes.Buffer
	var errb ttyBuffer
	in := &ttyReader{strings.NewReader(input)}
	old := isTerminal
	isTerminal = func(v any) bool {
		switch v.(type) {
		case *ttyBuffer, *ttyReader:
			return true
		}
		return false
	}
	t.Cleanup(func() { isTerminal = old })
	code := Run(append([]string{"--base-url", base, "--cookie", "csrf=tok"}, args...), in, &out, &errb, func(string) string { return "" })
	return code, out.String(), errb.String()
}

type ttyReader struct{ io.Reader }

func TestTerminalPromptConfirmsByTypingTheName(t *testing.T) {
	f, base := newFake(t)
	f.graphql["deleteDeviceGroup"] = `{"data":{"deleteDeviceGroup":{"deviceGroupId":"amzn1.alexa.group.living"}}}`
	code, stdout, stderr := runTTY(t, base, "Living Room\n", "groups", "delete", "living room")
	if code != 0 || f.find("deleteDeviceGroup") == nil || stdout != "Target group: \"Living Room\" (amzn1.alexa.group.living)\nDeleted.\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if want := "About to delete group \"Living Room\" (amzn1.alexa.group.living).\nType \"Living Room\" to confirm: "; stderr != want {
		t.Errorf("prompt = %q", stderr)
	}
}

func TestTerminalPromptWithOtherTextCancelsWithExit3(t *testing.T) {
	f, base := newFake(t)
	f.graphql["deleteDeviceGroup"] = `{"data":{"deleteDeviceGroup":{"deviceGroupId":"amzn1.alexa.group.living"}}}`
	code, _, stderr := runTTY(t, base, "living\n", "groups", "delete", "Living Room")
	if code != 3 || f.find("deleteDeviceGroup") != nil || !strings.HasSuffix(stderr, "alexa: cancelled; nothing was changed\n") {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

func TestForgetPromptTakesYes(t *testing.T) {
	for _, tc := range []struct {
		input string
		code  int
		sent  bool
	}{{"y\n", 0, true}, {"\n", 3, false}} {
		f, base := newFake(t)
		f.graphql["forgetEndpoint"] = `{"data":{"forgetEndpoint":{"endpointId":"amzn1.alexa.endpoint.plug"}}}`
		code, _, stderr := runTTY(t, base, tc.input, "devices", "forget", "Coffee Plug")
		if code != tc.code || (f.find("forgetEndpoint") != nil) != tc.sent ||
			!strings.HasPrefix(stderr, "Forget endpoint \"Coffee Plug\" (amzn1.alexa.endpoint.plug) (allowDmsBackedEndpoint=false)? [y/N] ") {
			t.Errorf("%q: code=%d stderr=%q", tc.input, code, stderr)
		}
	}
}

func TestNoPromptWithJSONOutput(t *testing.T) {
	f, base := newFake(t)
	code, stdout, _ := runTTY(t, base, "Kitchen\n", "groups", "delete", "Kitchen", "--json")
	if code != 3 || stdout != "" || f.find("deleteDeviceGroup") != nil {
		t.Errorf("code=%d stdout=%q", code, stdout)
	}
}

func TestDryRunRunsUnderReadOnlyMode(t *testing.T) {
	f, base := newFake(t)
	code, stdout, stderr := run(base, "groups", "delete", "Kitchen", "--dry-run", "--read-only")
	if code != 0 || writes(f) != 0 || !strings.HasSuffix(stdout, "Dry run: nothing was sent.\n") {
		t.Errorf("code=%d writes=%d stdout=%q stderr=%q", code, writes(f), stdout, stderr)
	}
}
