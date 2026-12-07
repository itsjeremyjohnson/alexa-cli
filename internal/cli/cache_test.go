package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// account is a HOME with a 0600 cookie file and its own cache directory.
type account struct {
	home string
	env  map[string]string
}

// accountCookies are the cookie values in every account's file; none may
// reach the cache.
var accountCookies = []string{"SESSION-VALUE-0123456789", "CSRF-VALUE-0123456789", "Atza|AT-MAIN-VALUE-0123456789"}

func newAccount(t *testing.T) *account {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "alexa-cli")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cookies := ".amazon.com\tTRUE\t/\tTRUE\t0\tsession-id\t" + accountCookies[0] + "\n" +
		".amazon.com\tTRUE\t/\tTRUE\t0\tcsrf\t" + accountCookies[1] + "\n" +
		".amazon.com\tTRUE\t/\tTRUE\t0\tat-main\t" + accountCookies[2] + "\n"
	if err := os.WriteFile(filepath.Join(dir, "cookies.txt"), []byte(cookies), 0o600); err != nil {
		t.Fatal(err)
	}
	return &account{home: home, env: map[string]string{"HOME": home}}
}

func (ac *account) run(base string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(append([]string{"--base-url", base}, args...), strings.NewReader(""), &out, &errb, func(k string) string { return ac.env[k] })
	return code, out.String(), errb.String()
}

// cacheFile is the account's one cache file, or "" when there is none.
func (ac *account) cacheFile(t *testing.T) string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(ac.home, ".cache", "alexa-cli", "*.json"))
	if len(m) > 1 {
		t.Fatalf("cache files: %v", m)
	}
	if len(m) == 0 {
		return ""
	}
	return m[0]
}

// clock sets the package clock to a fixed time and returns a function
// that moves it forward.
func clock(t *testing.T) func(time.Duration) {
	t.Helper()
	old := now
	cur := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	now = func() time.Time { return cur }
	t.Cleanup(func() { now = old })
	return func(d time.Duration) { cur = cur.Add(d) }
}

// listRequests counts the inventory requests the fake received since
// request number from.
func listRequests(f *fakeAlexa, from int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests[from:] {
		if isList(r) {
			n++
		}
	}
	return n
}

func sent(f *fakeAlexa) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func TestGroupsRenameWithinTheTTLUsesTheCacheAndAfterItFetches(t *testing.T) {
	advance := clock(t)
	ac := newAccount(t)
	f, base := newFake(t)
	f.graphql["updateDeviceGroupFriendlyName"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.kitchen"}}}}`
	if code, _, stderr := ac.run(base, "groups", "rename", "Kitchen", "Cook"); code != 0 || listRequests(f, 0) != 1 {
		t.Fatalf("first rename: code=%d lists=%d stderr=%s", code, listRequests(f, 0), stderr)
	}
	advance(3 * time.Minute)
	before := sent(f)
	// The cache holds the new name, so the old one no longer matches.
	code, stdout, stderr := ac.run(base, "groups", "rename", "Cook", "Kitchen")
	if code != 0 || listRequests(f, before) != 0 {
		t.Fatalf("second rename: code=%d lists=%d stderr=%s", code, listRequests(f, before), stderr)
	}
	if want := "Renaming group \"Cook\" (amzn1.alexa.group.kitchen) to \"Kitchen\" [cached 3m]\nRenamed.\n"; stdout != want {
		t.Errorf("stdout = %q", stdout)
	}
	advance(10 * time.Minute)
	before = sent(f)
	if code, _, stderr := ac.run(base, "groups", "rename", "Kitchen", "Cook"); code != 0 || listRequests(f, before) != 1 {
		t.Errorf("after the TTL: code=%d lists=%d stderr=%s", code, listRequests(f, before), stderr)
	}
}

func TestNameMissingFromTheCacheIsFetchedExactlyOnce(t *testing.T) {
	clock(t)
	ac := newAccount(t)
	f, base := newFake(t)
	if code, _, stderr := ac.run(base, "groups", "list"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	f.graphql["listDeviceGroups"] = `{"data":{"listDeviceGroups":{"deviceGroups":[
	 {"id":"amzn1.alexa.group.garage","friendlyName":{"value":{"text":"Garage"}},"memberDevices":{"items":[]}}]}}}`
	f.graphql["updateDeviceGroupFriendlyName"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.garage"}}}}`
	before := sent(f)
	code, _, stderr := ac.run(base, "groups", "rename", "Garage", "Shop")
	if code != 0 || listRequests(f, before) != 1 {
		t.Fatalf("code=%d lists=%d stderr=%s", code, listRequests(f, before), stderr)
	}
	if got := variables(t, f, "updateDeviceGroupFriendlyName"); got != `{"deviceGroupId":"amzn1.alexa.group.garage","friendlyName":"Shop"}` {
		t.Errorf("variables = %s", got)
	}
	// A name that is in neither list fails after that one fetch.
	before = sent(f)
	if code, _, _ := ac.run(base, "groups", "rename", "Attic", "Loft"); code != 2 || listRequests(f, before) != 1 {
		t.Errorf("unknown name: code=%d lists=%d", code, listRequests(f, before))
	}
}

func TestDestructiveCommandsFetchFreshListsDespiteTheCache(t *testing.T) {
	clock(t)
	ac := newAccount(t)
	f, base := newFake(t)
	f.graphql["forgetEndpoint"] = `{"data":{"forgetEndpoint":{"endpointId":"amzn1.alexa.endpoint.plug"}}}`
	f.graphql["deregisterEndpoint"] = `{"data":{"deregisterEndpoint":{"endpointId":"amzn1.alexa.endpoint.plug","error":null}}}`
	f.graphql["replaceDevicesInGroup"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.living"}}}}`
	f.graphql["deleteDeviceGroup"] = `{"data":{"deleteDeviceGroup":{"deviceGroupId":"amzn1.alexa.group.living"}}}`
	for _, tc := range []struct {
		args  []string
		lists int
	}{
		{[]string{"devices", "forget", "Coffee Plug", "--yes"}, 2},
		{[]string{"devices", "deregister", "Coffee Plug", "--yes"}, 2},
		{[]string{"groups", "replace", "Living Room", "Coffee Plug", "--yes"}, 3},
		{[]string{"groups", "delete", "Living Room", "--yes"}, 1},
	} {
		// Fill the cache with every list, then run the command.
		if code, _, stderr := ac.run(base, "groups", "add", "Living Room", "Kitchen Echo", "--dry-run"); code != 0 {
			t.Fatalf("fill: code=%d stderr=%s", code, stderr)
		}
		before := sent(f)
		if code, _, stderr := ac.run(base, tc.args...); code != 0 || listRequests(f, before) != tc.lists {
			t.Errorf("%v: code=%d lists=%d, want %d; stderr=%s", tc.args, code, listRequests(f, before), tc.lists, stderr)
		}
	}
}

func TestCacheFileIsPrivateAndHoldsNamesButNoCookie(t *testing.T) {
	clock(t)
	ac := newAccount(t)
	_, base := newFake(t)
	for _, args := range [][]string{{"groups", "list"}, {"devices", "list"}, {"devices", "list", "--alexa"}} {
		if code, _, stderr := ac.run(base, args...); code != 0 {
			t.Fatalf("%v: code=%d stderr=%s", args, code, stderr)
		}
	}
	path := ac.cacheFile(t)
	if path == "" {
		t.Fatal("no cache file was written")
	}
	if !strings.HasPrefix(filepath.Base(path), "amazon.com-") {
		t.Errorf("cache file name %s", filepath.Base(path))
	}
	if m := mode(t, path); m != 0o600 {
		t.Errorf("file mode %o", m)
	}
	if m := mode(t, filepath.Dir(path)); m != 0o700 {
		t.Errorf("directory mode %o", m)
	}
	body := readFile(t, path)
	for _, v := range accountCookies {
		if strings.Contains(body, v) {
			t.Errorf("cache holds cookie value %q", v)
		}
	}
	for _, name := range []string{"Living Room", "Coffee Plug", "G090XX"} {
		if !strings.Contains(body, name) {
			t.Errorf("cache lacks %q", name)
		}
	}
}

func TestRefreshCacheOffAndCacheClear(t *testing.T) {
	clock(t)
	ac := newAccount(t)
	f, base := newFake(t)
	f.graphql["updateDeviceGroupFriendlyName"] = `{"data":{"updateDeviceGroup":{"deviceGroup":{"id":"amzn1.alexa.group.kitchen"}}}}`
	ac.run(base, "groups", "list")
	before := sent(f)
	if code, _, _ := ac.run(base, "groups", "rename", "Kitchen", "Cook", "--refresh"); code != 0 || listRequests(f, before) != 1 {
		t.Errorf("--refresh: code=%d lists=%d", code, listRequests(f, before))
	}
	path := ac.cacheFile(t)
	code, stdout, _ := ac.run(base, "cache", "clear")
	if code != 0 || stdout != "Deleted "+path+".\n" || ac.cacheFile(t) != "" {
		t.Errorf("cache clear: code=%d stdout=%q", code, stdout)
	}
	ac.env["ALEXA_CACHE"] = "off"
	ac.run(base, "groups", "list")
	if p := ac.cacheFile(t); p != "" {
		t.Errorf("ALEXA_CACHE=off wrote %s", p)
	}
}
