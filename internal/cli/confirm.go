package cli

import (
	"bufio"
	"context"
	"fmt"
	"strings"
)

// refusedError is a write the user did not confirm: no --yes off a
// terminal, or a declined prompt. It exits 3.
type refusedError struct{ msg string }

func (e *refusedError) Error() string { return e.msg }

// authError is a missing or unusable session: no cookies, no csrf cookie
// for a command that needs one, or an auth probe that failed. It exits 4.
type authError struct{ msg string }

func (e *authError) Error() string { return e.msg }

// proceed decides whether a write goes ahead after its plan has been
// printed. With --dry-run it prints "Would <action>." and returns false.
// A destructive command (Confirm) then needs --yes; without it, on a
// terminal, it asks: the user types confirmText, or answers y when
// confirmText is "". Otherwise it prints "Would <action>." and refuses
// (exit 3). Only a confirmed command releases the client's held writes.
func (a *app) proceed(action, confirmText string) (bool, error) {
	if a.opts.dryRun {
		fmt.Fprintf(a.info(), "Would %s.\n", action)
		return false, nil
	}
	if !a.cmd.Confirm {
		return true, nil
	}
	if !a.opts.yes {
		if !a.canPrompt() {
			fmt.Fprintf(a.info(), "Would %s.\n", action)
			return false, &refusedError{"refusing without --yes; rerun with --yes to " + action}
		}
		ok, err := a.prompt(action, confirmText)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, &refusedError{"cancelled; nothing was changed"}
		}
	}
	if a.client != nil {
		a.client.ReleaseWrites()
	}
	return true, nil
}

// canPrompt reports whether a question can be asked: stdin and stderr are
// terminals and stdout is not carrying data for a program.
func (a *app) canPrompt() bool {
	return a.ttyIn && a.ttyErr && !a.opts.machine()
}

// prompt asks on stderr and reads one line from stdin. Ctrl-C while
// waiting interrupts the command.
func (a *app) prompt(action, confirmText string) (bool, error) {
	if confirmText == "" {
		fmt.Fprintf(a.stderr, "%s? [y/N] ", upperFirst(action))
	} else {
		fmt.Fprintf(a.stderr, "About to %s.\nType %q to confirm: ", action, confirmText)
	}
	if f, ok := a.stderr.(interface{ Flush() }); ok {
		f.Flush()
	}
	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(a.stdin).ReadString('\n')
		line <- strings.TrimSpace(s)
	}()
	var answer string
	select {
	case answer = <-line:
	case <-a.ctx.Done():
		fmt.Fprintln(a.stderr)
		return false, context.Canceled
	}
	if confirmText == "" {
		answer = strings.ToLower(answer)
		return answer == "y" || answer == "yes", nil
	}
	return answer == confirmText, nil
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
