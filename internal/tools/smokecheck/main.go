// Command smokecheck runs the read-only live smoke test: it runs an alexa
// binary's read commands against the real account with ALEXA_READ_ONLY=1,
// checks that each exits 0 and prints valid JSON with an id and a name on
// every record, and compares the record counts with the last run's. It
// prints only command names, counts and timings, never a name or id from
// the account. scripts/smoke.sh builds both binaries and runs it.
//
// It runs locally or from launchd, never in CI, so cookies never leave the
// machine.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Env is what every command runs with on top of the caller's environment.
var Env = []string{"ALEXA_READ_ONLY=1"}

// check is one smoke command. list names the array of records in its JSON
// output; "" means the output is one object checked by object.
type check struct {
	name   string
	args   []string
	list   string
	object func(map[string]any) error
}

var checks = []check{
	{name: "auth status", args: []string{"auth", "status", "--json"}, object: func(m map[string]any) error {
		for _, k := range []string{"ok", "read", "csrf", "write_auth"} {
			if m[k] != true {
				return fmt.Errorf("%s is not true", k)
			}
		}
		return nil
	}},
	{name: "endpoints", args: []string{"endpoints", "--json"}, object: func(m map[string]any) error {
		if s, _ := m["website_api_url"].(string); s == "" {
			return errors.New("website_api_url is empty")
		}
		return nil
	}},
	{name: "devices list", args: []string{"devices", "list", "--all", "--json"}, list: "devices"},
	{name: "devices list --alexa", args: []string{"devices", "list", "--alexa", "--json"}, list: "devices"},
	{name: "groups list", args: []string{"groups", "list", "--json"}, list: "groups"},
	{name: "routines list", args: []string{"routines", "list", "--json"}, list: "routines"},
	{name: "dnd status", args: []string{"dnd", "status", "--json"}, list: "dnd"},
	{name: "skills list", args: []string{"skills", "list", "--json"}, list: "skills"},
}

func main() {
	bin := flag.String("bin", "alexa", "the alexa binary to test")
	state := flag.String("state", defaultState(), "file holding the last run's counts")
	flag.Parse()
	if err := run(*bin, *state, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "smoke: FAIL:", err)
		os.Exit(1)
	}
}

func defaultState() string {
	if d := os.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, "alexa-cli", "smoke.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "alexa-cli", "smoke.json")
}

func run(bin, statePath string, out io.Writer) error {
	last := map[string]int{}
	if b, err := os.ReadFile(statePath); err == nil {
		json.Unmarshal(b, &last)
	}
	counts := map[string]int{}
	var failures []string
	start := time.Now()
	for _, c := range checks {
		t := time.Now()
		n, err := runCheck(bin, c)
		ms := time.Since(t).Milliseconds()
		if err == nil && c.list != "" && n == 0 && last[c.name] > 0 {
			err = fmt.Errorf("0 records, the last run had %d", last[c.name])
		}
		if err != nil {
			fmt.Fprintf(out, "FAIL %-22s %5dms  %v\n", c.name, ms, err)
			failures = append(failures, c.name)
			continue
		}
		if c.list != "" {
			counts[c.name] = n
			fmt.Fprintf(out, "ok   %-22s %5dms  %d records (last run %d)\n", c.name, ms, n, last[c.name])
		} else {
			fmt.Fprintf(out, "ok   %-22s %5dms\n", c.name, ms)
		}
	}
	fmt.Fprintf(out, "total %dms\n", time.Since(start).Milliseconds())
	if len(failures) > 0 {
		return fmt.Errorf("%s", strings.Join(failures, ", "))
	}
	if b, err := json.Marshal(counts); err == nil {
		os.MkdirAll(filepath.Dir(statePath), 0o700)
		os.WriteFile(statePath, b, 0o600)
	}
	return nil
}

// runCheck runs one command and returns its record count. Errors carry the
// exit code and the first line of stderr, cut short, never stdout.
func runCheck(bin string, c check) (int, error) {
	cmd := exec.Command(bin, c.args...)
	cmd.Env = append(os.Environ(), Env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		line, _, _ := strings.Cut(stderr.String(), "\n")
		if len(line) > 160 {
			line = line[:160] + "..."
		}
		return 0, fmt.Errorf("%v: %s", err, line)
	}
	return validate(stdout.Bytes(), c)
}

// validate checks one command's JSON output.
func validate(b []byte, c check) (int, error) {
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		return 0, fmt.Errorf("output is not a JSON object: %v", err)
	}
	if doc["schema"] != float64(1) {
		return 0, errors.New(`"schema" is not 1`)
	}
	if c.list == "" {
		return 0, c.object(doc)
	}
	items, ok := doc[c.list].([]any)
	if !ok {
		return 0, fmt.Errorf("no %q array", c.list)
	}
	for i, it := range items {
		m, _ := it.(map[string]any)
		id, _ := m["id"].(string)
		name, _ := m["name"].(string)
		if id == "" || name == "" {
			return 0, fmt.Errorf("record %d has an empty id or name", i)
		}
	}
	return len(items), nil
}
