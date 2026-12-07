package cli

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// Stored routines: named step lists in the config file's "routines"
// section, run by alexa run. A step is a command line as you would type it
// after alexa, given as a JSON string ("speak Office \"hello\"") or as a
// JSON array of words (["light", "Desk", "--brightness", "40"]). It may
// carry the command's own flags, but no global flag and no --dry-run.

const savedHelp = "Stored routines live in the \"routines\" section of ~/.config/alexa-cli/config.json. " +
	"Each name maps to a list of steps; a step is a command line as you would type it after alexa, written " +
	"as a JSON string or as an array of words:\n\n" +
	`  {"echo": "Office Echo",
   "routines": {
     "bedtime": ["dnd on \"Bedroom Echo\"",
                 "off \"Floor Lamp\" Kitchen",
                 ["announce", "--to", "Upstairs", "Good night"]],
     "focus":   ["light Desk --brightness 80 --kelvin 4000", "dnd on --all"]}}` + "\n\n" +
	"A step can be any command alexa batch takes (%s), with that command's own flags. Global flags and " +
	"--dry-run are not allowed in a step: put --dry-run on alexa run. alexa run resolves every step before it " +
	"sends anything, prints the plan, then runs the steps in order and stops at the first failure. " +
	"alexa routines saved lists the stored routines."

// stepWords turns one stored step into words.
func stepWords(raw json.RawMessage) ([]string, error) {
	var line string
	if json.Unmarshal(raw, &line) == nil {
		return splitWords(line)
	}
	var words []string
	if err := json.Unmarshal(raw, &words); err != nil {
		return nil, usagef("a step must be a string or an array of strings, not %s", strings.TrimSpace(string(raw)))
	}
	return words, nil
}

// parseSteps parses a stored routine into batch lines with their own
// options. Errors name the routine and the step.
func (a *app) parseSteps(name string, raws []json.RawMessage) ([]batchLine, error) {
	if len(raws) == 0 {
		return nil, usagef("routine %q has no steps", name)
	}
	lines := make([]batchLine, 0, len(raws))
	for i, raw := range raws {
		n := i + 1
		words, err := stepWords(raw)
		if err != nil {
			return nil, usagef("routine %q step %d: %v", name, n, err)
		}
		if len(words) > 0 && words[0] == "alexa" {
			words = words[1:]
		}
		o, err := parseArgs(words)
		if err != nil {
			return nil, usagef("routine %q step %d: %v", name, n, err)
		}
		cmd, ok := findCommand(o.args)
		if !ok || cmd.Plan == nil {
			return nil, usagef("routine %q step %d: %q is not a command a step can run; it takes %s",
				name, n, strings.Join(words, " "), strings.Join(batchCommands(), ", "))
		}
		for _, f := range o.seen {
			if isGlobalFlag(f) || f == "dry-run" {
				return nil, usagef("routine %q step %d: --%s is not allowed in a step", name, n, f)
			}
		}
		if err := checkFlags(o, cmd); err != nil {
			return nil, usagef("routine %q step %d: %v", name, n, err)
		}
		args := o.args[len(cmd.Path):]
		if err := cmd.checkArgs(args); err != nil {
			return nil, usagef("routine %q step %d: %v; usage: %s", name, n, err, cmd.usage())
		}
		// Output and dry-run come from alexa run itself.
		o.output, o.json, o.raw, o.fields, o.dryRun = a.opts.output, a.opts.json, a.opts.raw, a.opts.fields, a.opts.dryRun
		lines = append(lines, batchLine{n: n, text: strings.Join(quoteWords(words), " "), cmd: cmd, args: args, opts: o})
	}
	return lines, nil
}

func (a *app) savedNames() []string {
	names := make([]string, 0, len(a.settings.routines))
	for n := range a.settings.routines {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func runSaved(a *app, args []string) (*result, error) {
	steps, ok := a.settings.routines[args[0]]
	if !ok {
		known := "it has no routines"
		if names := a.savedNames(); len(names) > 0 {
			known = "its routines are " + strings.Join(names, ", ")
		}
		return nil, usagef("no stored routine %q in %s; %s (see alexa routines saved)", args[0], orDash(a.settings.configPath), known)
	}
	lines, err := a.parseSteps(args[0], steps)
	if err != nil {
		return nil, err
	}
	return a.runLines(lines, "step")
}

// savedJSON is one stored routine.
type savedJSON struct {
	Name  string   `json:"name"`
	Steps []string `json:"steps"`
}

func runRoutinesSaved(a *app, _ []string) (*result, error) {
	res := &result{Kind: "routines", Columns: []column{
		{Key: "name", Header: "NAME"},
		{Key: "count", Header: "STEPS"},
		{Key: "steps", Header: "COMMANDS"},
	}}
	for _, name := range a.savedNames() {
		var steps []string
		for _, raw := range a.settings.routines[name] {
			words, err := stepWords(raw)
			if err != nil {
				steps = append(steps, "(invalid: "+strings.TrimSpace(string(raw))+")")
				continue
			}
			steps = append(steps, strings.Join(quoteWords(words), " "))
		}
		res.Items = append(res.Items, savedJSON{Name: name, Steps: nonNil(steps)})
		res.Rows = append(res.Rows, []string{name, strconv.Itoa(len(steps)), orDash(strings.Join(steps, "; "))})
	}
	if len(res.Items) == 0 {
		res.Footer = "no stored routines; see alexa help saved"
	}
	return res, nil
}

// quoteWords double-quotes a word that has a space, so a step reads as a
// command line.
func quoteWords(ws []string) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		if w == "" || strings.ContainsAny(w, " \t'\"") {
			w = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(w) + `"`
		}
		out[i] = w
	}
	return out
}
