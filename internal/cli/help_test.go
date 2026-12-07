package cli

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestTypoSuggestsTheCommandInAFewLines(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"devices", "lst"}, "alexa: unknown command \"devices lst\"\nDid you mean \"alexa devices list\"?\nRun alexa devices --help for its commands.\n"},
		{[]string{"grups", "list"}, "alexa: unknown command \"grups list\"\nDid you mean \"alexa groups list\"?\nRun alexa --help for the commands.\n"},
		{[]string{"groups", "list", "--jsn"}, "alexa: unknown flag --jsn\nDid you mean --json?\nRun alexa groups list --help for its flags.\n"},
		{[]string{"devices", "list", "--catgory", "LIGHT"}, "alexa: unknown flag --catgory\nDid you mean --category?\nRun alexa devices list --help for its flags.\n"},
		{[]string{"frobnicate"}, "alexa: unknown command \"frobnicate\"\nRun alexa --help for the commands.\n"},
	} {
		code, stdout, stderr := runRaw(tc.args...)
		if code != 2 || stdout != "" || stderr != tc.want || strings.Count(stderr, "\n") > 5 {
			t.Errorf("%v: code=%d stderr=%q", tc.args, code, stderr)
		}
	}
}

func TestNameNotFoundListsCloseNames(t *testing.T) {
	_, base := newFake(t)
	code, _, stderr := run(base, "groups", "rename", "kitchn", "Cook")
	if want := "alexa: no group matches \"kitchn\". Close names:\n  Kitchen\n"; code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
	code, _, stderr = run(base, "devices", "rename", "kitchen light", "x")
	if want := "alexa: no device matches \"kitchen light\". Close names:\n  Kitchen Echo\n  Kitchen Lamp\n"; code != 2 || stderr != want {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

func TestHelpTopicsAndCommandHelpExamples(t *testing.T) {
	code, stdout, _ := runRaw("help", "exit-codes")
	if code != 0 || !strings.HasPrefix(stdout, "0    success, including --dry-run\n1    request or API failure\n") {
		t.Errorf("exit-codes: code=%d stdout=%q", code, stdout)
	}
	code, stdout, _ = runRaw("groups", "add", "--help")
	if code != 0 || !strings.Contains(stdout, "\nExamples:\n  alexa groups add \"Living Room\" \"Floor Lamp\"\n") {
		t.Errorf("groups add --help: code=%d stdout=%q", code, stdout)
	}
	code, stdout, _ = runRaw("--help")
	if code != 0 || !strings.Contains(stdout, "  alexa help names       how <device>, <member> and <group> are matched\n") || strings.Contains(stdout, "__complete") {
		t.Errorf("--help: code=%d stdout=%q", code, stdout)
	}
	for _, line := range strings.Split(stdout, "\n") {
		if len([]rune(line)) > 80 {
			t.Errorf("top-level help line over 80 columns: %q", line)
		}
	}
}

func TestCompletionScriptsParse(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		bin, err := exec.LookPath(shell)
		if err != nil {
			t.Logf("%s not installed; skipped", shell)
			continue
		}
		code, script, _ := runRaw("completion", shell)
		cmd := exec.Command(bin, "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); code != 0 || err != nil {
			t.Errorf("%s -n: code=%d err=%v %s", shell, code, err, out)
		}
	}
	if code, _, stderr := runRaw("completion", "tcsh"); code != 2 || stderr != "alexa: completion supports bash, zsh and fish, not \"tcsh\"\n" {
		t.Errorf("tcsh: code=%d stderr=%q", code, stderr)
	}
}

func TestCompleteUsesTheCacheAndSendsNothing(t *testing.T) {
	clock(t)
	ac := newAccount(t)
	f, base := newFake(t)
	ac.run(base, "groups", "list")
	ac.run(base, "devices", "list", "--alexa")
	before := sent(f)
	for _, tc := range []struct {
		words []string
		want  string
	}{
		{[]string{"gr"}, "groups\n"},
		{[]string{"groups", ""}, "list\ncreate\nrename\nadd\nremove\nreplace\ndelete\n"},
		{[]string{"--base-url", base, "groups", "add", ""}, "Kitchen\nLiving Room\n"},
		{[]string{"--base-url", base, "groups", "add", "Kitchen", "k"}, "Kitchen Echo\n"},
		{[]string{"--base-url", base, "groups", "add", "'Liv"}, "Living Room\n"},
		{[]string{"groups", "list", "--js"}, "--json\n"},
		{[]string{"devices", "list", "-o", "j"}, "json\njsonl\n"},
		{[]string{"help", "ex"}, "exit-codes\n"},
	} {
		code, stdout, _ := ac.complete(tc.words...)
		if code != 0 || stdout != tc.want {
			t.Errorf("%q: code=%d stdout=%q", tc.words, code, stdout)
		}
	}
	if sent(f) != before {
		t.Errorf("completion sent %d requests", sent(f)-before)
	}
}

// complete runs alexa __complete words... as the shell scripts do.
func (ac *account) complete(words ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(append([]string{"__complete"}, words...), strings.NewReader(""), &out, &errb, func(k string) string { return ac.env[k] })
	return code, out.String(), errb.String()
}

func TestCompletionReadsNoCookieFile(t *testing.T) {
	ac := newAccount(t)
	// An unreadable cookie file makes every networked command fail; the
	// completion of names must not open it.
	path := ac.home + "/.config/alexa-cli/cookies.txt"
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := ac.complete("dev")
	if code != 0 || stdout != "devices\n" || stderr != "" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}
