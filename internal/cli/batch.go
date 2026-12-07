package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

const batchHelp = "Reads one command per line from -f FILE, or from standard input when -f is absent or is -. " +
	"A line is a command as you would type it after alexa, with the same quoting, such as " +
	`devices rename "Kitchen Echo" Kitchen. Blank lines and lines starting with # are skipped. ` +
	"A batch takes these commands: %s. Lines take no flags: put --dry-run on alexa batch.\n\n" +
	"The batch loads the device and group lists once, resolves every line and prints the whole plan before it " +
	"changes anything, so a name that matches nothing on any line stops the batch with no change sent. A line " +
	"is resolved against the lists as they were before the batch, so it cannot name a group created, or a " +
	"device renamed, earlier in the same batch. The changes are then sent one at a time over one connection, " +
	"and the first failure stops the batch: it prints which lines were applied and which were not sent, and " +
	"exits 1. Amazon throttles at about 50 requests a minute, so split a longer batch."

// batchCommands names the commands a batch takes, in table order.
func batchCommands() []string {
	var names []string
	for _, c := range commands {
		if c.Plan != nil {
			names = append(names, c.name())
		}
	}
	return names
}

// batchLine is one parsed line of a batch, or one step of a stored
// routine.
type batchLine struct {
	n    int // line number in the input, or step number
	text string
	cmd  command
	args []string
	// opts are the step's own flags; nil means the batch's options.
	opts *options
}

// splitWords splits a line as a POSIX shell would for plain words: blanks
// separate words, single quotes keep everything, double quotes keep
// everything but \" and \\, and a backslash outside quotes escapes the
// next character.
func splitWords(line string) ([]string, error) {
	var (
		words []string
		cur   strings.Builder
		in    bool // inside a word
		quote rune
	)
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case quote == '"':
			switch {
			case r == '"':
				quote = 0
			case r == '\\' && i+1 < len(rs) && (rs[i+1] == '"' || rs[i+1] == '\\'):
				i++
				cur.WriteRune(rs[i])
			default:
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == '\\' && i+1 < len(rs):
			i++
			cur.WriteRune(rs[i])
			in = true
		case r == ' ' || r == '\t':
			if in {
				words = append(words, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated %c quote", quote)
	}
	if in {
		words = append(words, cur.String())
	}
	return words, nil
}

// parseBatch reads the batch and checks every line's command and argument
// count. Errors name the line.
func parseBatch(r io.Reader) ([]batchLine, error) {
	var lines []batchLine
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for n := 1; sc.Scan(); n++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		words, err := splitWords(text)
		if err != nil {
			return nil, usagef("line %d: %v", n, err)
		}
		if len(words) > 0 && words[0] == "alexa" {
			words = words[1:]
		}
		var args []string
		for i, w := range words {
			if w == "--" {
				args = append(args, words[i+1:]...)
				break
			}
			if strings.HasPrefix(w, "-") && len(w) > 1 {
				return nil, usagef("line %d: lines take no flags (%s); put --dry-run on alexa batch, and write -- before a name that starts with -", n, w)
			}
			args = append(args, w)
		}
		cmd, ok := findCommand(args)
		if !ok || cmd.Plan == nil {
			return nil, usagef("line %d: %q is not a command a batch takes; it takes %s", n, text, strings.Join(batchCommands(), ", "))
		}
		args = args[len(cmd.Path):]
		if err := cmd.checkArgs(args); err != nil {
			return nil, usagef("line %d: %v; usage: %s", n, err, cmd.name()+" "+cmd.Args)
		}
		lines = append(lines, batchLine{n: n, text: text, cmd: cmd, args: args})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading the batch: %w", err)
	}
	if len(lines) == 0 {
		return nil, usagef("the batch has no commands")
	}
	return lines, nil
}

func runBatch(a *app, _ []string) (*result, error) {
	in := a.stdin
	switch f := a.opts.file; {
	case f != "" && f != "-":
		fh, err := os.Open(f)
		if err != nil {
			return nil, &wrappedUsage{usageError{fmt.Sprintf("cannot open the batch file: %v", err)}, err}
		}
		defer fh.Close()
		in = fh
	case f == "" && a.ttyIn:
		return nil, usagef("alexa batch reads commands from -f FILE or from standard input; see alexa batch --help")
	}
	lines, err := parseBatch(in)
	if err != nil {
		return nil, err
	}
	return a.runLines(lines, "line")
}

// runLines plans every line, prints the plan, and then applies the lines
// one at a time, stopping at the first failure. noun ("line" or "step")
// names a line in messages.
func (a *app) runLines(lines []batchLine, noun string) (*result, error) {
	// Every list any line may need, fetched together once.
	var need alexa.Need
	for _, l := range lines {
		need |= l.cmd.Needs
	}
	if _, err := a.load(need); err != nil {
		return nil, err
	}
	steps := make([]*step, len(lines))
	for i, l := range lines {
		sub := a
		if l.opts != nil {
			c := *a
			c.opts = l.opts
			sub = &c
		}
		s, err := l.cmd.Plan(sub, l.args)
		if err != nil {
			return nil, fmt.Errorf("%s %d: %w; nothing was sent", noun, l.n, err)
		}
		steps[i] = s
	}
	out := a.info()
	for i, s := range steps {
		fmt.Fprintf(out, "[%d] %s\n", lines[i].n, lines[i].text)
		for _, l := range s.lines {
			fmt.Fprintf(out, "    %s\n", l)
		}
	}
	res := &result{Kind: "results", Columns: []column{
		{Key: "line", Header: "LINE"},
		{Key: "action", Header: "ACTION"},
		{Key: "id", Header: "ID"},
		{Key: "name", Header: "NAME"},
		{Key: "ok", Header: "OK"},
	}}
	add := func(i int, s *step, ok bool) {
		w := batchResult{Line: lines[i].n, Action: lines[i].cmd.name(), Target: s.target, Members: s.members, OK: ok, DryRun: !ok}
		res.Items = append(res.Items, w)
		res.Rows = append(res.Rows, []string{fmt.Sprint(w.Line), w.Action, s.target.ID, s.target.Name, fmt.Sprint(ok)})
	}
	if a.opts.dryRun {
		fmt.Fprintf(out, "Would apply %d change(s).\n", len(steps))
		for i, s := range steps {
			add(i, s, false)
		}
		res.Message = "Dry run: nothing was sent."
		return res, nil
	}
	for i, s := range steps {
		_, msg, err := s.apply()
		if err != nil {
			var notSent string
			if i+1 < len(steps) {
				notSent = fmt.Sprintf("; not sent: %s", lineList(lines[i+1:], noun))
			}
			applied := "none"
			if i > 0 {
				applied = lineList(lines[:i], noun)
			}
			res.Message = fmt.Sprintf("Applied %d of %d change(s).", i, len(steps))
			return res, fmt.Errorf("%s %d failed: %w; applied: %s%s", noun, lines[i].n, err, applied, notSent)
		}
		fmt.Fprintf(out, "[%d] %s\n", lines[i].n, msg)
		add(i, s, true)
	}
	res.Message = fmt.Sprintf("Applied %d change(s).", len(steps))
	return res, nil
}

// batchResult is one line's write result: the writeResult fields, without
// the schema, plus the line number.
type batchResult struct {
	Line    int       `json:"line"`
	Action  string    `json:"action"`
	Target  refJSON   `json:"target"`
	Members []refJSON `json:"members,omitempty"`
	OK      bool      `json:"ok"`
	DryRun  bool      `json:"dry_run,omitempty"`
}

// lineList renders line numbers as "lines 1, 2, 3" or "line 4".
func lineList(ls []batchLine, noun string) string {
	nums := make([]string, len(ls))
	for i, l := range ls {
		nums[i] = fmt.Sprint(l.n)
	}
	if len(ls) == 1 {
		return noun + " " + nums[0]
	}
	return noun + "s " + strings.Join(nums, ", ")
}
